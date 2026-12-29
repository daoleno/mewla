package phonedata

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

var logger = applog.Component("phonedata")

const (
	// answerWait bounds one question once the phone is there.
	answerWait = 25 * time.Second
	// wakeWait is how long a phone whose App is closed has to come back after the push.
	wakeWait  = 20 * time.Second
	stateFile = "phone-data.json"
)

// Options tune a Manager; the zero value is what the daemon runs, with Dir set.
type Options struct {
	Dir string
	// Wake asks the App on that paired device to connect (a data-only push); nil or an error means it cannot be asked.
	Wake func(device string) error
	// Phones lists the paired Android phones and what their Mewla can connect; nil: one that can connect everything.
	Phones     func() []Phone
	Now        func() time.Time
	AnswerWait time.Duration
	WakeWait   time.Duration
}

// Connected is one kind as this computer knows it.
type Connected struct {
	KindState
	Device   string `json:"device"`
	Model    string `json:"model"`
	Timezone string `json:"timezone,omitempty"`
}

type saved struct {
	Kinds map[string]Connected `json:"kinds"`
	// Dropped is when the person turned a kind off on this side: a phone that still names it connected it earlier.
	Dropped map[string]int64 `json:"dropped,omitempty"`
	// Off is the Extension switched off. Kept, so that a phone is not woken again for it at every start.
	Off bool `json:"off,omitempty"`
	// Refused is when the person said no to an offered kind (offer.go).
	Refused map[string]int64 `json:"refused,omitempty"`
	// Held is when Brain closed an offer that was not taken.
	Held   map[string]int64 `json:"held,omitempty"`
	Health *healthCopy      `json:"health,omitempty"`
}

// Manager keeps the phones' connections and what is connected.
type Manager struct {
	opts Options

	mu    sync.Mutex
	links map[string]*Link // by paired device
	// up is closed, and replaced, whenever a phone connects.
	up     chan struct{}
	nextID uint64
	state  saved
	// forgot counts the times copies were deleted: an answer on its way then is not kept.
	forgot int
	// spoke is the person's last message to Brain, heard the last time an agent was given other people's words, offered
	// when a kind was last let be offered (offer.go). After a start nothing is offered until the person writes.
	spoke, heard time.Time
	offered      map[string]time.Time
	onChange     func([]Connected)
}

// Open reads what is connected from dir.
func Open(opts Options) (*Manager, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.AnswerWait <= 0 {
		opts.AnswerWait = answerWait
	}
	if opts.WakeWait <= 0 {
		opts.WakeWait = wakeWait
	}
	m := &Manager{opts: opts, links: map[string]*Link{}, up: make(chan struct{}), offered: map[string]time.Time{}, heard: opts.Now()}
	raw, err := os.ReadFile(m.path())
	if err == nil {
		err = json.Unmarshal(raw, &m.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if m.state.Kinds == nil {
		m.state.Kinds = map[string]Connected{}
	}
	if m.state.Dropped == nil {
		m.state.Dropped = map[string]int64{}
	}
	if m.state.Refused == nil {
		m.state.Refused = map[string]int64{}
	}
	if m.state.Held == nil {
		m.state.Held = map[string]int64{}
	}
	return m, nil
}

func (m *Manager) path() string { return filepath.Join(m.opts.Dir, stateFile) }

func (m *Manager) saveLocked() error {
	raw, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(m.path(), raw, 0o600); err != nil {
		logger.Warn("phone data state could not be saved", applog.Err(err))
		return err
	}
	return nil
}

// OnChange is told what is connected, at once and whenever it changes. It is called without a lock held.
func (m *Manager) OnChange(f func([]Connected)) {
	m.mu.Lock()
	m.onChange = f
	list := m.connectedLocked()
	m.mu.Unlock()
	f(list)
}

func (m *Manager) connectedLocked() []Connected {
	list := make([]Connected, 0, len(m.state.Kinds))
	for _, c := range m.state.Kinds {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Kind < list[j].Kind })
	return list
}

// Connected lists what is connected.
func (m *Manager) Connected() []Connected {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connectedLocked()
}

// Link is one phone's connection. The server feeds it the phone's frames.
type Link struct {
	m       *Manager
	conn    Conn
	hello   Hello
	pending map[string]chan Result
	dead    bool
}

// Attach makes conn the connection of its paired device.
func (m *Manager) Attach(hello Hello, conn Conn) (*Link, error) {
	if hello.Version != Version {
		return nil, &Error{CodeUnsupported, "The Mewla app and this computer are too far apart in version; update the older one."}
	}
	l := &Link{m: m, conn: conn, hello: hello, pending: map[string]chan Result{}}
	m.mu.Lock()
	old := m.links[hello.Device]
	m.links[hello.Device] = l
	if old != nil {
		old.dropLocked()
	}
	stale, changed := m.takeKindsLocked(l, hello.Kinds)
	close(m.up)
	m.up = make(chan struct{})
	m.mu.Unlock()
	if old != nil {
		old.conn.Close(CloseReplaced, "A newer connection from this phone took this one's place.")
	}
	l.sayComputer()
	m.told(l, stale, changed)
	return l, nil
}

// takeKindsLocked records what the phone says is connected and returns the kinds it still names although the
// person turned them off here since.
func (m *Manager) takeKindsLocked(l *Link, kinds []KindState) (stale []string, changed bool) {
	device := l.hello.Device
	named := map[string]bool{}
	for _, k := range kinds {
		if _, known := tools[k.Kind]; !known {
			continue // a newer App's kind
		}
		if at, ok := m.state.Dropped[k.Kind]; ok && k.Since <= at {
			stale = append(stale, k.Kind)
			continue
		}
		named[k.Kind] = true
		was, ok := m.state.Kinds[k.Kind]
		if ok && was.Device != device && was.Since > k.Since {
			continue // connected on another phone after this one
		}
		next := Connected{KindState: k, Device: device, Model: l.hello.Model, Timezone: l.hello.Timezone}
		if ok && was.Device != device {
			m.forgetCopyLocked(k.Kind) // another phone's data
		}
		if !ok || !same(was, next) {
			m.state.Kinds[k.Kind] = next
			delete(m.state.Dropped, k.Kind)
			delete(m.state.Refused, k.Kind)
			delete(m.state.Held, k.Kind)
			changed = true
		}
	}
	for kind, was := range m.state.Kinds {
		if was.Device == device && !named[kind] {
			delete(m.state.Kinds, kind)
			m.forgetCopyLocked(kind)
			changed = true
		}
	}
	if changed {
		_ = m.saveLocked()
	}
	return stale, changed
}

func same(a, b Connected) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func (m *Manager) forgetCopyLocked(kind string) {
	m.forgot++
	if kind == KindHealth {
		m.state.Health = nil
	}
	if cameDirs[kind] != "" {
		m.forgetCame(kind)
	}
}

func (m *Manager) told(l *Link, stale []string, changed bool) {
	if len(stale) > 0 {
		sort.Strings(stale)
		l.send(Disconnect{Type: TypeDisconnect, Kinds: stale})
	}
	if !changed {
		return
	}
	m.mu.Lock()
	f, list := m.onChange, m.connectedLocked()
	m.mu.Unlock()
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Kind
	}
	logger.Info("phone data connected", slog.Any("kinds", names))
	if f != nil {
		f(list)
	}
}

// Receive handles one text frame from the phone. A frame this daemon does not know is ignored.
func (l *Link) Receive(frame []byte) error {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(frame, &head); err != nil {
		return err
	}
	switch head.Type {
	case TypeKinds:
		var k Kinds
		if err := json.Unmarshal(frame, &k); err != nil {
			return err
		}
		l.m.mu.Lock()
		if l.dead {
			l.m.mu.Unlock()
			return nil
		}
		stale, changed := l.m.takeKindsLocked(l, k.Kinds)
		l.m.mu.Unlock()
		l.m.told(l, stale, changed)
	case TypeResult:
		var r Result
		if err := json.Unmarshal(frame, &r); err != nil {
			return err
		}
		l.m.mu.Lock()
		if answer := l.pending[r.ID]; answer != nil {
			delete(l.pending, r.ID)
			answer <- r
		}
		l.m.mu.Unlock()
	}
	return nil
}

// Detach tells the manager the connection ended.
func (l *Link) Detach() {
	l.m.mu.Lock()
	defer l.m.mu.Unlock()
	l.dropLocked()
	if l.m.links[l.hello.Device] == l {
		delete(l.m.links, l.hello.Device)
	}
}

func (l *Link) dropLocked() {
	l.dead = true
	for id, answer := range l.pending {
		delete(l.pending, id)
		close(answer)
	}
}

func (l *Link) send(frame any) {
	raw, err := json.Marshal(frame)
	if err == nil {
		err = l.conn.Send(raw)
	}
	if err != nil {
		logger.Debug("phone data frame not sent", applog.Err(err))
	}
}

// Drop is the person turning kinds off on this side (all of them when none is named): the copy is deleted now and
// the phone lets go of its permission now, or when it next connects, which a closed App is asked to do.
func (m *Manager) Drop(kinds ...string) {
	m.mu.Lock()
	if len(kinds) == 0 {
		for kind := range m.state.Kinds {
			kinds = append(kinds, kind)
		}
	}
	links, away := map[*Link][]string{}, map[string]bool{}
	for _, kind := range kinds {
		was, ok := m.state.Kinds[kind]
		if !ok {
			continue
		}
		// Never before the tap it undoes, whichever clock runs ahead.
		m.state.Dropped[kind] = max(m.opts.Now().UnixMilli(), was.Since)
		delete(m.state.Kinds, kind)
		m.forgetCopyLocked(kind)
		if l := m.links[was.Device]; l != nil {
			links[l] = append(links[l], kind)
		} else {
			away[was.Device] = true
		}
	}
	_ = m.saveLocked()
	m.mu.Unlock()
	// Its caller may hold a lock of its own, and a phone on a bad network is slow to take a frame.
	for l, kinds := range links {
		go m.told(l, kinds, false)
	}
	m.wake(away)
}

// Enable follows the Extension's switch. Off deletes what this computer kept and leaves everything connected; the phones
// hear of it now, or when they next connect (a closed App is asked to), and stop keeping anything for this computer.
func (m *Manager) Enable(on bool) {
	m.mu.Lock()
	if m.state.Off == !on {
		m.mu.Unlock()
		return
	}
	m.state.Off = !on
	away := map[string]bool{}
	for kind, c := range m.state.Kinds {
		if !on {
			m.forgetCopyLocked(kind)
		}
		if m.links[c.Device] == nil {
			away[c.Device] = true
		}
	}
	_ = m.saveLocked()
	var links []*Link
	for _, l := range m.links {
		links = append(links, l)
	}
	m.mu.Unlock()
	// Its caller may hold a lock of its own, and a phone on a bad network is slow to take a frame.
	for _, l := range links {
		go l.sayComputer()
	}
	m.wake(away)
}

// wake asks the closed Apps on devices to connect, so that they hear what changed. One that cannot be asked hears it later.
func (m *Manager) wake(devices map[string]bool) {
	if m.opts.Wake == nil {
		return
	}
	for device := range devices {
		go func() { _ = m.opts.Wake(device) }()
	}
}

func (l *Link) sayComputer() {
	l.m.mu.Lock()
	off := l.m.state.Off
	l.m.mu.Unlock()
	l.send(Computer{Type: TypeComputer, Kinds: AllKinds(), Off: off})
}

// ForgetDevice is a phone that is no longer paired: its connection and what it had connected end, and its copy is deleted.
func (m *Manager) ForgetDevice(device string) {
	m.mu.Lock()
	link := m.links[device]
	if link != nil {
		link.dropLocked()
		delete(m.links, device)
	}
	changed := false
	for kind, was := range m.state.Kinds {
		if was.Device == device {
			delete(m.state.Kinds, kind)
			m.forgetCopyLocked(kind)
			changed = true
		}
	}
	if changed {
		_ = m.saveLocked()
	}
	f, list := m.onChange, m.connectedLocked()
	m.mu.Unlock()
	if link != nil {
		link.conn.Close(CloseUnpaired, "This device is no longer paired.")
	}
	if changed && f != nil {
		f(list)
	}
}

// ask puts one question to the phone that connected kind, waking its App first when it is away.
func (m *Manager) ask(ctx context.Context, kind string, args any) (json.RawMessage, error) {
	return m.askFor(ctx, kind, args, m.opts.AnswerWait)
}

// askFor is ask with its own time for the answer: a person may have to give it.
func (m *Manager) askFor(ctx context.Context, kind string, args any, wait time.Duration) (json.RawMessage, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	l, err := m.reach(ctx, kind)
	if err != nil {
		return nil, err
	}
	answer := make(chan Result, 1)
	m.mu.Lock()
	if l.dead {
		m.mu.Unlock()
		return nil, errAway()
	}
	m.nextID++
	id := strconv.FormatUint(m.nextID, 10)
	l.pending[id] = answer
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(l.pending, id)
		m.mu.Unlock()
	}()
	l.send(Request{Type: TypeRequest, ID: id, Kind: kind, Args: raw})
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r, ok := <-answer:
		if !ok {
			return nil, errAway()
		}
		if !r.OK {
			return nil, refusal(r)
		}
		return r.Data, nil
	case <-timer.C:
		return nil, errAway()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func errAway() error {
	return &Error{CodeAway, "The phone is not reachable right now."}
}

func refusal(r Result) error {
	switch r.Code {
	case CodeAway:
		return errAway()
	case CodeNotConnected:
		return &Error{r.Code, "The person has not connected this on their phone: Mewla on the phone, Extensions, Phone."}
	case CodeTakenBack:
		return &Error{r.Code, "The phone no longer lets Mewla read this. The person can allow it again in Mewla on the phone: Extensions, Phone. Tell them; do not ask again yourself."}
	case CodeOpenApp:
		return &Error{r.Code, "The phone lets Mewla read this only while Mewla is open on it."}
	case CodeLocked:
		return &Error{r.Code, "The phone is locked and keeps this shut until it is unlocked."}
	case CodeUnsupported:
		return &Error{r.Code, "This phone does not offer this data."}
	}
	message := r.Error
	if message == "" {
		message = "the phone could not read this"
	}
	return &Error{CodeFailed, message}
}

// reach returns the connection of the phone that connected kind, asking its App to connect when there is none.
func (m *Manager) reach(ctx context.Context, kind string) (*Link, error) {
	deadline := time.NewTimer(m.opts.WakeWait)
	defer deadline.Stop()
	woken := false
	for {
		m.mu.Lock()
		c, ok := m.state.Kinds[kind]
		l, up := m.links[c.Device], m.up
		m.mu.Unlock()
		if !ok {
			return nil, refusal(Result{Code: CodeNotConnected})
		}
		if l != nil {
			return l, nil
		}
		if !woken {
			woken = true
			if m.opts.Wake == nil {
				return nil, errAway()
			}
			if err := m.opts.Wake(c.Device); err != nil {
				logger.Info("phone cannot be woken for its data", slog.String("kind", kind), applog.Err(err))
				return nil, errAway()
			}
		}
		select {
		case <-up:
		case <-deadline.C:
			return nil, errAway()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
