package phonedata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// A closed App keeps notifications until it hears of Off or Disconnect: it is asked to connect, once each time.
func TestAClosedPhoneIsAskedToHearOfOffAndDisconnect(t *testing.T) {
	var mu sync.Mutex
	woken := 0
	count := func() int { mu.Lock(); defer mu.Unlock(); return woken }
	opts := Options{Dir: t.TempDir(), Wake: func(device string) error {
		mu.Lock()
		defer mu.Unlock()
		if device == "phone-1" {
			woken++
		}
		return nil
	}}
	m, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	l, err := m.Attach(Hello{Version: Version, Device: "phone-1", Kinds: []KindState{health(1), {Kind: KindPhotos, Since: 1}}}, &fakePhone{})
	if err != nil {
		t.Fatal(err)
	}
	l.Detach()
	m.Enable(false)
	waitFor(t, func() bool { return count() == 1 })
	// The daemon starts again with the Extension still off: the phone knows, or hears it when it connects.
	if m, err = Open(opts); err != nil {
		t.Fatal(err)
	}
	m.Enable(false)
	time.Sleep(20 * time.Millisecond)
	if count() != 1 {
		t.Fatalf("woken %d times", count())
	}
	m.Drop()
	waitFor(t, func() bool { return count() == 2 })
}

// fakePhone is a phone that answers through handle.
type fakePhone struct {
	mu     sync.Mutex
	link   *Link
	asked  []healthArgs
	off    []string
	closed int
	knows  []string
	idle   bool // told that the Extension is off
	handle func(healthArgs) Result
	raw    func(Request) Result // any kind; instead of handle
}

func (p *fakePhone) Send(frame []byte) error {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(frame, &head)
	p.mu.Lock()
	defer p.mu.Unlock()
	if head.Type == TypeDisconnect {
		var d Disconnect
		_ = json.Unmarshal(frame, &d)
		p.off = append(p.off, d.Kinds...)
		return nil
	}
	if head.Type == TypeComputer {
		var c Computer
		_ = json.Unmarshal(frame, &c)
		p.knows, p.idle = c.Kinds, c.Off
		return nil
	}
	var r Request
	_ = json.Unmarshal(frame, &r)
	var result Result
	if p.raw != nil {
		p.mu.Unlock()
		result = p.raw(r)
		p.mu.Lock()
	} else {
		var args healthArgs
		_ = json.Unmarshal(r.Args, &args)
		p.asked = append(p.asked, args)
		if p.handle == nil {
			return nil
		}
		result = p.handle(args)
	}
	result.Type, result.ID = TypeResult, r.ID
	raw, _ := json.Marshal(result)
	go func() {
		// Asked in the moment between attaching and connect's return.
		for {
			p.mu.Lock()
			link := p.link
			p.mu.Unlock()
			if link != nil {
				_ = link.Receive(raw)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	return nil
}

func (p *fakePhone) Close(code int, _ string) { p.mu.Lock(); p.closed = code; p.mu.Unlock() }

func (p *fakePhone) turnedOff() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.off...)
}

type fixture struct {
	*testing.T
	m    *Manager
	dir  string
	now  time.Time
	wake func(string) error
}

func open(t *testing.T) *fixture {
	f := &fixture{T: t, dir: t.TempDir(), now: time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)}
	f.reopen()
	return f
}

func (f *fixture) reopen() {
	f.Helper()
	var err error
	f.m, err = Open(Options{Dir: f.dir, Now: func() time.Time { return f.now }, AnswerWait: 200 * time.Millisecond, WakeWait: 200 * time.Millisecond,
		Wake: func(device string) error {
			if f.wake == nil {
				return errors.New("no push")
			}
			return f.wake(device)
		}})
	if err != nil {
		f.Fatal(err)
	}
}

func health(at int64) KindState {
	return KindState{Kind: KindHealth, Since: at, Allowed: []string{"steps", "sleep"}, Background: true}
}

func (f *fixture) connect(device string, handle func(healthArgs) Result, kinds ...KindState) *fakePhone {
	f.Helper()
	p := &fakePhone{handle: handle}
	link, err := f.m.Attach(Hello{Type: TypeHello, Version: Version, Model: "Pixel 8", Timezone: "Asia/Shanghai", Kinds: kinds, Device: device}, p)
	if err != nil {
		f.Error(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.link = link
	return p
}

func (f *fixture) ask(args map[string]any) (*HealthAnswer, error) {
	f.Helper()
	raw, err := f.m.Invoke(context.Background(), "health", args)
	if err != nil {
		return nil, err
	}
	var a HealthAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		f.Fatal(err)
	}
	return &a, nil
}

// steps answers every asked day with n steps.
func steps(n string) func(healthArgs) Result {
	return func(a healthArgs) Result {
		return Result{OK: true, Data: json.RawMessage(`{"days":[{"date":"` + a.To + `","steps":` + n + `}],"sources":[{"kind":"steps","app":"Band","newest":"2026-03-10T08:00:00Z"}]}`)}
	}
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestAnAgentAsksThePhoneForDays(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("4000"), health(1))
	a, err := f.ask(map[string]any{"kinds": []any{"steps"}})
	if err != nil {
		t.Fatal(err)
	}
	// 09:00 UTC is already the evening of the same day in Shanghai: the phone's calendar counts, seven days by default.
	if got := p.asked[0]; got.From != "2026-03-04" || got.To != "2026-03-10" || got.Detail != "days" || len(got.Kinds) != 1 {
		t.Fatalf("asked %+v", got)
	}
	if a.FromCopy || a.Phone != "Pixel 8" || len(a.Days) != 1 || string(a.Days[0]["steps"]) != "4000" || a.Sources[0].App != "Band" {
		t.Fatalf("answer %+v", a)
	}
}

func TestTodayIsThePhonesToday(t *testing.T) {
	f := open(t)
	f.now = time.Date(2026, 3, 10, 20, 0, 0, 0, time.UTC) // already the 11th in Shanghai
	p := f.connect("d1", steps("1"), health(1))
	if _, err := f.ask(nil); err != nil {
		t.Fatal(err)
	}
	if p.asked[0].To != "2026-03-11" {
		t.Fatalf("asked to %s", p.asked[0].To)
	}
}

func TestRangesThatMakeNoSenseAreRefusedWithoutAskingThePhone(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("1"), health(1))
	for name, args := range map[string]map[string]any{
		"backwards":        {"from": "2026-03-05", "to": "2026-03-01"},
		"future":           {"from": "2026-04-01", "to": "2026-04-02"},
		"too long":         {"from": "2025-01-01"},
		"too many samples": {"from": "2026-03-01", "detail": "samples"},
		"no such day":      {"from": "2026-02-31"},
		"no such kind":     {"kinds": []any{"mood"}},
	} {
		if _, err := f.ask(args); code(err) != CodeBad {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(p.asked) != 0 {
		t.Fatalf("the phone was asked: %+v", p.asked)
	}
}

func TestAPhoneThatIsAwayIsWokenAndAnswers(t *testing.T) {
	f := open(t)
	f.connect("d1", nil, health(1)).link.Detach()
	woken := ""
	f.wake = func(device string) error {
		woken = device
		go f.connect("d1", steps("7"), health(1))
		return nil
	}
	a, err := f.ask(nil)
	if err != nil || a.FromCopy || woken != "d1" {
		t.Fatalf("%+v %v (woken %q)", a, err, woken)
	}
}

func TestAwayWithACopySaysSoAndWithoutOneIsHonest(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("4000"), health(1))
	if _, err := f.ask(map[string]any{"kinds": []any{"steps"}}); err != nil {
		t.Fatal(err)
	}
	p.link.Detach()
	f.now = f.now.Add(2 * time.Hour)
	a, err := f.ask(map[string]any{"kinds": []any{"steps"}})
	if err != nil || !a.FromCopy || string(a.Days[0]["copied_at"]) != `"2026-03-10T17:00:00+08:00"` || a.Why == "" || string(a.Days[0]["steps"]) != "4000" {
		t.Fatalf("%+v %v", a, err)
	}
	// Another kind, or other days, are not in the copy.
	for _, args := range []map[string]any{{"kinds": []any{"sleep"}}, {"from": "2026-02-01", "to": "2026-02-02"}} {
		if _, err := f.ask(args); code(err) != CodeAway || !strings.Contains(err.Error(), "no copy") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	// It outlives a restart, and is gone after a week whether or not anyone asks.
	f.reopen()
	if a, err := f.ask(nil); err != nil || !a.FromCopy {
		t.Fatalf("after a restart: %+v %v", a, err)
	}
	f.now = f.now.Add(healthKeep)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.m.Run(ctx)
	if raw := f.file(); strings.Contains(raw, "4000") {
		t.Fatalf("kept past its week: %s", raw)
	}
	if _, err := f.ask(nil); code(err) != CodeAway {
		t.Fatal(err)
	}
}

// daily answers each asked day it knows with that day's steps, and nothing for the others.
func daily(steps map[string]int) func(healthArgs) Result {
	return func(a healthArgs) Result {
		days := []map[string]any{}
		for date, n := range steps {
			if date >= a.From && date <= a.To {
				days = append(days, map[string]any{"date": date, "steps": n})
			}
		}
		raw, _ := json.Marshal(map[string]any{"days": days})
		return Result{OK: true, Data: raw}
	}
}

func TestACopyNamesWhatItDoesNotHold(t *testing.T) {
	f := open(t)
	p := f.connect("d1", daily(map[string]int{"2026-02-03": 1, "2026-03-08": 8, "2026-03-10": 10}), health(1))
	if _, err := f.ask(map[string]any{"kinds": []any{"steps"}, "from": "2026-03-08"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ask(map[string]any{"kinds": []any{"steps", "workouts"}, "from": "2026-02-01", "to": "2026-02-02"}); err != nil {
		t.Fatal(err)
	}
	p.link.Detach()
	a, err := f.ask(map[string]any{"kinds": []any{"steps", "workouts"}, "from": "2026-01-15"})
	if err != nil || !a.FromCopy {
		t.Fatalf("%+v %v", a, err)
	}
	want := []HealthGap{
		{From: "2026-01-15", To: "2026-01-31", Kinds: []string{"steps", "workouts"}},
		{From: "2026-02-03", To: "2026-03-07", Kinds: []string{"steps"}},
		{From: "2026-02-03", To: "2026-03-10", Kinds: []string{"workouts"}},
	}
	if !reflect.DeepEqual(a.NotCopied, want) {
		t.Fatalf("not copied %+v", a.NotCopied)
	}
	// The 9th was asked for and had nothing: that is known, so it is no gap, and no zero either.
	if len(a.Days) != 2 {
		t.Fatalf("days %+v", a.Days)
	}
}

func TestACopiedDaySaysWhenAndWhatWasStillGoingOn(t *testing.T) {
	f := open(t)
	p := f.connect("d1", daily(map[string]int{"2026-03-09": 9, "2026-03-10": 10}), health(1))
	if _, err := f.ask(map[string]any{"kinds": []any{"steps"}, "from": "2026-03-09"}); err != nil {
		t.Fatal(err)
	}
	p.link.Detach()
	f.now = f.now.Add(48 * time.Hour)
	a, err := f.ask(map[string]any{"kinds": []any{"steps"}, "from": "2026-03-09", "to": "2026-03-10"})
	if err != nil || len(a.Days) != 2 {
		t.Fatalf("%+v %v", a, err)
	}
	if a.Days[0]["unfinished"] != nil || string(a.Days[1]["unfinished"]) != `["steps"]` {
		t.Fatalf("%+v", a.Days)
	}
}

func TestWhatThePhoneCouldNotSayIsNoPartOfTheCopy(t *testing.T) {
	f := open(t)
	p := f.connect("d1", func(healthArgs) Result {
		return Result{OK: true, Data: json.RawMessage(`{"days":[{"date":"2026-03-09","steps":9},{"date":"2026-03-10","oxygen":{"avg":97}}],"earliest":"2026-03-08",
			"missing":[{"kind":"sleep","why":"not_allowed"},{"kind":"workouts","why":"no_data"},{"kind":"oxygen","why":"too_many"}]}`)}
	}, health(1))
	args := map[string]any{"kinds": []any{"steps", "sleep", "workouts", "oxygen"}, "from": "2026-03-07"}
	if _, err := f.ask(args); err != nil {
		t.Fatal(err)
	}
	p.link.Detach()
	a, err := f.ask(args)
	if err != nil {
		t.Fatal(err)
	}
	want := []HealthGap{
		{From: "2026-03-07", To: "2026-03-07", Kinds: []string{"steps", "workouts"}},
		{From: "2026-03-07", To: "2026-03-09", Kinds: []string{"oxygen"}},
		{From: "2026-03-07", To: "2026-03-10", Kinds: []string{"sleep"}},
		// None yet when the 10th was copied at five in the afternoon is not none.
		{From: "2026-03-10", To: "2026-03-10", Kinds: []string{"steps", "workouts"}},
	}
	if !reflect.DeepEqual(a.NotCopied, want) {
		t.Fatalf("not copied %+v", a.NotCopied)
	}
}

// The band's app last synced on the 7th at noon, and nothing shares sleep: true a day later too, when the phone is away.
func TestACopyStillSaysWhenTheBandLastSynced(t *testing.T) {
	f := open(t)
	p := f.connect("d1", func(a healthArgs) Result {
		if a.To < "2026-03-07" { // older days name an older record
			return Result{OK: true, Data: json.RawMessage(`{"days":[{"date":"2026-03-02","steps":7000}],"sources":[{"kind":"steps","app":"Band","newest":"2026-03-02T23:10:05+08:00"}]}`)}
		}
		return Result{OK: true, Data: json.RawMessage(`{"days":[{"date":"2026-03-06","steps":8000},{"date":"2026-03-07","steps":3000}],
			"sources":[{"kind":"steps","app":"Band","newest":"2026-03-07T12:00+08:00"}],"missing":[{"kind":"sleep","why":"no_data"}]}`)}
	}, health(1))
	week := map[string]any{"kinds": []any{"steps", "sleep"}, "from": "2026-03-04", "to": "2026-03-10"}
	live, err := f.ask(week)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ask(map[string]any{"kinds": []any{"steps"}, "from": "2026-03-01", "to": "2026-03-03"}); err != nil {
		t.Fatal(err)
	}
	p.link.Detach()
	f.now = f.now.Add(20 * time.Hour)
	a, err := f.ask(week)
	if err != nil || !a.FromCopy {
		t.Fatalf("%+v %v", a, err)
	}
	if !reflect.DeepEqual(a.Sources, live.Sources) || !reflect.DeepEqual(a.Missing, live.Missing) {
		t.Fatalf("sources %+v missing %+v", a.Sources, a.Missing)
	}
	// Days the phone had nothing for are an answer too, with the reason beside it.
	a, err = f.ask(map[string]any{"kinds": []any{"steps"}, "from": "2026-03-08", "to": "2026-03-09"})
	if err != nil || len(a.Days) != 0 || len(a.Missing) != 1 || !reflect.DeepEqual(a.Sources, live.Sources) {
		t.Fatalf("%+v %v", a, err)
	}
	f.now = f.now.Add(healthKeep)
	if f.m.Run(cancelled()); strings.Contains(f.file(), "Band") {
		t.Fatalf("kept past its week: %s", f.file())
	}
}

func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestNothingIsKeptOnceSwitchedOffAlsoMidAnswer(t *testing.T) {
	for name, off := range map[string]func(*Manager){"switched off": func(m *Manager) { m.Enable(false) }, "disconnected": func(m *Manager) { m.Drop() }} {
		f := open(t)
		f.connect("d1", func(a healthArgs) Result { off(f.m); return steps("4000")(a) }, health(1))
		if _, err := f.ask(nil); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(f.file(), "4000") {
			t.Fatalf("%s while the phone answered: %s", name, f.file())
		}
	}
}

func TestAnUnpairedPhonesConnectionEndsWithIt(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("1"), health(1))
	f.m.ForgetDevice("d1")
	raw, _ := json.Marshal(Kinds{Type: TypeKinds, Kinds: []KindState{health(1)}})
	_ = p.link.Receive(raw)
	if len(f.m.Connected()) != 0 || p.closed != CloseUnpaired {
		t.Fatalf("connected %+v, closed with %d", f.m.Connected(), p.closed)
	}
}

func (f *fixture) file() string {
	f.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, stateFile))
	if err != nil {
		f.Fatal(err)
	}
	return string(raw)
}

func TestTheCopyIsPrivateAndHoldsNoSamples(t *testing.T) {
	f := open(t)
	f.connect("d1", func(healthArgs) Result {
		return Result{OK: true, Data: json.RawMessage(`{"days":[{"date":"2026-03-10","steps":5}],"samples":{"heart_rate":[{"at":"x","avg":61.5}]}}`)}
	}, health(1))
	a, err := f.ask(map[string]any{"detail": "samples"})
	if err != nil || !strings.Contains(string(a.Samples), "61.5") {
		t.Fatalf("%+v %v", a, err)
	}
	if strings.Contains(f.file(), "61.5") {
		t.Fatal("samples were kept")
	}
	info, _ := os.Stat(filepath.Join(f.dir, stateFile))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestADayThatEmptiedOnThePhoneLeavesTheCopy(t *testing.T) {
	f := open(t)
	answer := steps("4000")
	p := f.connect("d1", func(a healthArgs) Result { return answer(a) }, health(1))
	_, _ = f.ask(nil)
	answer = func(healthArgs) Result { return Result{OK: true, Data: json.RawMessage(`{"days":[]}`)} }
	_, _ = f.ask(nil)
	p.link.Detach()
	if a, err := f.ask(nil); err != nil || len(a.Days) != 0 || strings.Contains(f.file(), "4000") {
		t.Fatalf("answered from a copy of what the person deleted: %+v %v", a, err)
	}
}

func TestRefusalsReachTheAgentInWords(t *testing.T) {
	for _, c := range []string{CodeTakenBack, CodeNotConnected, CodeUnsupported} {
		f := open(t)
		answer := steps("1")
		f.connect("d1", func(a healthArgs) Result { return answer(a) }, health(1))
		_, _ = f.ask(nil) // a copy that must not cover for a permission taken back
		answer = func(healthArgs) Result { return Result{Code: c} }
		if _, err := f.ask(nil); code(err) != c {
			t.Errorf("%s: %v", c, err)
		}
	}
	f := open(t)
	if _, err := f.ask(nil); code(err) != CodeNotConnected {
		t.Fatal(err)
	}
}

func TestOnlyWhileOpenFallsBackToTheCopy(t *testing.T) {
	f := open(t)
	answer := steps("9")
	f.connect("d1", func(a healthArgs) Result { return answer(a) }, health(1))
	_, _ = f.ask(nil)
	answer = func(healthArgs) Result { return Result{Code: CodeOpenApp} }
	a, err := f.ask(nil)
	if err != nil || !a.FromCopy || !strings.Contains(a.Why, "only while Mewla is open") {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestDisconnectOnThePhoneDeletesTheCopy(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("4000"), health(1))
	_, _ = f.ask(nil)
	var last []Connected
	f.m.OnChange(func(c []Connected) { last = c })
	if len(last) != 1 {
		t.Fatalf("told %+v at once", last)
	}
	raw, _ := json.Marshal(Kinds{Type: TypeKinds, Kinds: []KindState{}})
	if err := p.link.Receive(raw); err != nil {
		t.Fatal(err)
	}
	if len(last) != 0 || strings.Contains(f.file(), "4000") {
		t.Fatalf("still connected %+v, file %s", last, f.file())
	}
}

func TestTurnedOffHereStaysOffUntilThePersonConnectsAgain(t *testing.T) {
	f := open(t)
	p := f.connect("d1", steps("4000"), health(1000))
	_, _ = f.ask(nil)
	f.m.Drop()
	if len(f.m.Connected()) != 0 || strings.Contains(f.file(), "4000") {
		t.Fatalf("after Drop: %s", f.file())
	}
	waitFor(t, func() bool { return len(p.turnedOff()) == 1 })
	p.link.Detach()
	// The phone was away when it was told: it still names the kind, and is told again.
	p = f.connect("d1", steps("1"), health(1000))
	waitFor(t, func() bool { return len(p.turnedOff()) == 1 })
	if len(f.m.Connected()) != 0 {
		t.Fatal("a turned-off kind came back by itself")
	}
	// A new tap on Connect.
	f.connect("d1", steps("1"), health(f.now.UnixMilli()+1))
	if len(f.m.Connected()) != 1 {
		t.Fatal("connecting again did nothing")
	}
}

func TestTheNewestPhoneToConnectAKindHoldsIt(t *testing.T) {
	f := open(t)
	f.connect("old", steps("1"), health(10))
	_, _ = f.ask(nil)
	f.connect("new", steps("2"), health(20))
	if a, err := f.ask(nil); err != nil || string(a.Days[0]["steps"]) != "2" {
		t.Fatalf("%+v %v", a, err)
	}
	// The old one reconnecting does not take it back, nor does its leaving end it.
	f.connect("old", steps("1"), health(10))
	f.connect("old", steps("1"))
	if a, err := f.ask(nil); err != nil || string(a.Days[0]["steps"]) != "2" {
		t.Fatalf("%+v %v", a, err)
	}
	f.m.ForgetDevice("new")
	if len(f.m.Connected()) != 0 {
		t.Fatal("an unpaired phone still counts as connected")
	}
}

func TestANewerConnectionReplacesTheOldAndItsQuestionEnds(t *testing.T) {
	f := open(t)
	p := f.connect("d1", nil, health(1))
	done := make(chan error, 1)
	go func() { _, err := f.ask(nil); done <- err }()
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.asked) == 1 })
	f.connect("d1", steps("1"), health(1))
	if err := <-done; code(err) != CodeAway {
		t.Fatal(err)
	}
	if p.closed != CloseReplaced {
		t.Fatalf("closed with %d", p.closed)
	}
}

func TestQuestionsRunBesideEachOther(t *testing.T) {
	f := open(t)
	f.connect("d1", func(a healthArgs) Result {
		if a.Detail == "samples" {
			time.Sleep(5 * time.Millisecond) // one after another: four of them stay far under the wait of 200 ms
		}
		return steps("1")(a)
	}, health(1))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			args := map[string]any{}
			if i%2 == 0 {
				args["detail"] = "samples"
			}
			if _, err := f.ask(args); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestAKindThisDaemonDoesNotKnowIsIgnored(t *testing.T) {
	f := open(t)
	f.connect("d1", steps("1"), KindState{Kind: "dreams", Since: 1}, health(1))
	if c := f.m.Connected(); len(c) != 1 || c[0].Kind != KindHealth {
		t.Fatalf("%+v", c)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("did not happen in time")
}

// An App with more kinds than this computer says so on their rows: it has to hear which ones are known here.
func TestThePhoneIsToldWhatThisComputerKnows(t *testing.T) {
	p := open(t).connect("phone-1", nil, health(1))
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.Join(p.knows, " ") != strings.Join(AllKinds(), " ") {
		t.Fatalf("the phone heard %v", p.knows)
	}
}

// Off on the computer reaches the phone: at once on an open line, else when it next connects.
func TestThePhoneHearsThatTheExtensionIsOff(t *testing.T) {
	f := open(t)
	p := f.connect("phone-1", nil, health(1))
	idle := func(p *fakePhone) bool { p.mu.Lock(); defer p.mu.Unlock(); return p.idle }
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	if idle(p) {
		t.Fatal("off from the start")
	}
	f.m.Enable(false)
	until("the open line did not say off", func() bool { return idle(p) })
	if !idle(f.connect("phone-1", nil, health(1))) {
		t.Fatal("a later connection did not say off")
	}
	f.m.Enable(true)
	if idle(f.connect("phone-1", nil, health(1))) {
		t.Fatal("still off")
	}
}
