package computers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/gorilla/websocket"
)

// A computer often has two addresses, a tailnet one and Mewla remote access,
// and either can be up and useless: on 12-23 the tailnet path to an office lost
// a third of its packets, calls took 8 s or no answer came, and the channel
// stayed on it, since it never ended. So the computer that dials watches how
// long the channel's pings take. When they are slow it measures the other
// addresses beside the one in use, and moves when one is at least twice as
// good. Now and then it measures them anyway, so that a path that got well is
// found again. The new channel is open before the old one is let go.
var (
	// slowPing is an answer that took too long; slowPings of them within
	// slowWindow, or one silence of slowSilence, make a path a bad one. That
	// only has the others measured, so it may be said early: the farthest relay
	// answers in 0.3 s when nothing is lost.
	slowPing    = 700 * time.Millisecond
	slowPings   = 3
	slowWindow  = 3 * time.Minute
	slowSilence = 20 * time.Second
	// A bad path is measured urgently, a good one at leisure.
	urgentProbes, urgentGap = 5, time.Second
	calmProbes, calmGap     = 20, 6 * time.Second
	probeLimit              = 5 * time.Second
	// lookEvery is how often the other addresses are measured while all is
	// well. One that was left as bad is dialed last and not measured for
	// badFor, twice as long each time it proves bad again, up to badMax; after
	// badForget without that it is like any other.
	lookEvery = 30 * time.Minute
	badFor    = 2 * time.Hour
	badMax    = 8 * time.Hour
	badForget = 7 * 24 * time.Hour
	// measureAgain is the wait after a bad path had no better one.
	measureAgain = 2 * time.Minute
	// idleWait is how long a move waits for the calls under way. A command
	// that runs is waited for to its end.
	idleWait   = 30 * time.Second
	drainWait  = 3 * time.Second // and then keeps new calls back for
	chooseTick = time.Second
)

// pace is how long a channel's pings took lately.
type pace struct {
	mu   sync.Mutex
	slow []time.Time // answers slower than slowPing, and when they came
	hush time.Time   // when a silence of slowSilence last ended
}

func (p *pace) took(d time.Duration, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d > slowPing {
		p.slow = append(p.slow, now)
	}
	if d >= slowSilence {
		p.hush = now
	}
	p.slow = slices.DeleteFunc(p.slow, func(at time.Time) bool { return now.Sub(at) > slowWindow })
}

// doubted: an answer was slow lately, so it is asked more often to find out.
func (p *pace) doubted(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.slow) > 0 && now.Sub(p.slow[len(p.slow)-1]) <= slowWindow
}

// bad reports whether the path is up but no good.
func (c *peerConn) bad(now time.Time) bool {
	waiting := c.unanswered(now)
	c.pace.mu.Lock()
	defer c.pace.mu.Unlock()
	n := 0
	for _, at := range c.pace.slow {
		if now.Sub(at) <= slowWindow {
			n++
		}
	}
	if waiting > slowPing {
		n++
	}
	return n >= slowPings || waiting >= slowSilence || !c.pace.hush.IsZero() && now.Sub(c.pace.hush) <= slowWindow
}

// move is a channel being opened on another address to take this one's place.
type move struct {
	done   chan struct{}
	ws     *websocket.Conn
	remote Hello
	url    string
}

var probeClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true},
	// Whoever answers there must not send this computer elsewhere.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// probe is how long base takes to answer one small request on a connection of
// its own; probeLimit when it does not. Nothing is said to it or believed of
// it: the dial that may follow proves who is there.
func probe(ctx context.Context, base string) time.Duration {
	ctx, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return probeLimit
	}
	started := time.Now()
	response, err := probeClient.Do(request)
	if err != nil {
		return probeLimit
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10)); err != nil || response.StatusCode != http.StatusOK {
		return probeLimit
	}
	return time.Since(started)
}

// measure probes every address n times, side by side, and answers for each the
// time four of five probes stayed under. It gives up once enough says so.
func measure(ctx context.Context, addresses []string, n int, gap time.Duration, enough func() bool) map[string]time.Duration {
	out := map[string]time.Duration{}
	var mu sync.Mutex
	var all sync.WaitGroup
	for _, address := range addresses {
		all.Add(1)
		go func() {
			defer all.Done()
			var took []time.Duration
			for i := 0; i < n && ctx.Err() == nil && !enough(); i++ {
				if i > 0 && !sleepCtx(ctx, gap) {
					return
				}
				took = append(took, probe(ctx, address))
			}
			if len(took) == n {
				slices.Sort(took)
				mu.Lock()
				out[address] = took[(4*n+4)/5-1]
				mu.Unlock()
			}
		}()
	}
	all.Wait()
	return out
}

// better is the address at least twice as good as using, or "".
func better(using string, took map[string]time.Duration) string {
	now, ok := took[using]
	best := ""
	for address, d := range took {
		if ok && address != using && d < probeLimit && 2*d < now && (best == "" || d < took[best]) {
			best = address
		}
	}
	return best
}

// chooseLoop keeps an outbound channel on the better of its computer's
// addresses.
func (m *Manager) chooseLoop(ctx context.Context, key string, conn *peerConn) {
	daemonID, outbound := strings.CutPrefix(key, "out:")
	if !outbound || conn.url == "" {
		return
	}
	look := time.Now().Add(lookEvery)
	var urgent time.Time
	for sleepCtx(ctx, chooseTick) {
		now := time.Now()
		bad := conn.bad(now)
		if !(bad && now.After(urgent)) && !now.After(look) {
			continue
		}
		m.mu.Lock()
		peer, ok := m.outboundPeerLocked(daemonID)
		m.mu.Unlock()
		if !ok {
			return
		}
		look = now.Add(lookEvery)
		urls := peer.URLs
		if !bad {
			urls = m.withoutBad(key, conn.url, urls)
		}
		if len(urls) < 2 || peer.Prefer != "" {
			continue // the person chose, or there is no choice
		}
		n, gap := calmProbes, calmGap
		// A path that turns bad while it is measured at leisure is measured
		// again at once, urgently.
		enough := func() bool { return conn.bad(time.Now()) }
		if bad {
			n, gap, enough = urgentProbes, urgentGap, func() bool { return false }
		}
		took := measure(ctx, urls, n, gap, enough)
		to := better(conn.url, took)
		if bad {
			urgent = time.Now().Add(measureAgain)
		}
		if to == "" {
			m.stillBad(key, took)
			continue
		}
		if !m.quietMoment(ctx, conn) {
			continue
		}
		logger.Info("another way to a computer is better; moving to it", applog.Computer(peer.Name), "from", conn.url, "to", to,
			slog.Duration("took", took[conn.url].Round(time.Millisecond)), slog.Duration("takes", took[to].Round(time.Millisecond)), "was_bad", bad)
		if m.moveTo(ctx, key, conn, peer, to) {
			m.noteMove(key, conn.url, to, bad)
			return
		}
	}
}

// moveTo opens the channel on address and hands it to the outbound loop.
func (m *Manager) moveTo(ctx context.Context, key string, conn *peerConn, peer outboundPeer, address string) bool {
	next := &move{done: make(chan struct{})}
	// New calls wait for the new channel from here (connAfterRedial), and the
	// ones under way get a moment to end: the other computer lets the old
	// channel go as soon as it knows the new one. Its end is then no trouble
	// of the link.
	conn.move.Store(next)
	for since := time.Now(); time.Since(since) < drainWait; {
		if calls, _ := conn.underWay(); calls == 0 || !sleepCtx(ctx, 5*time.Millisecond) {
			break
		}
	}
	conn.retired.Store(true)
	m.mu.Lock()
	m.turned[key] = time.Now()
	m.mu.Unlock()
	peer.URLs = []string{address}
	ws, remote, url, err := dial(m.runContext(), peer, m.helloFor(key), m.opts.Auth, func(failed string) { m.noteAddrTrouble(key, failed) })
	next.ws, next.remote, next.url = ws, remote, url
	if err != nil {
		conn.retired.Store(false)
		conn.move.Store(nil)
		close(next.done)
		return false
	}
	close(next.done)
	conn.ws.Close()
	return true
}

func (m *Manager) runContext() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runCtx
}

// quietMoment waits until nothing crosses conn. It waits out a command however
// long it runs, anything else for idleWait.
func (m *Manager) quietMoment(ctx context.Context, conn *peerConn) bool {
	since := time.Now()
	for {
		calls, commands := conn.underWay()
		if calls == 0 || commands == 0 && time.Since(since) >= idleWait {
			return true
		}
		if !sleepCtx(ctx, 20*time.Millisecond) {
			return false
		}
	}
}

// badPath is an address that was left because it was bad.
type badPath struct {
	Times int       `json:"times"` // how often
	Left  time.Time `json:"left"`  // the last time
	Next  time.Time `json:"next"`  // not measured, and dialed last, before
}

func (b *badPath) wait(now time.Time) {
	b.Next = now.Add(min(badMax, badFor<<min(b.Times-1, 8)))
}

func (m *Manager) badLocked(key, address string, now time.Time) bool {
	b := m.state.BadPaths[key][address]
	return b != nil && now.Before(b.Next)
}

// withoutBad are the addresses worth a look: the one in use, and those not
// known to be bad lately.
func (m *Manager) withoutBad(key, using string, urls []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	return slices.DeleteFunc(slices.Clone(urls), func(address string) bool {
		return address != using && m.badLocked(key, address, now)
	})
}

// noteMove remembers, through a restart, that an address was left as bad. The
// one moved to is given its chance, whatever it was before.
func (m *Manager) noteMove(key, from, to string, bad bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, known := time.Now().UTC(), m.state.BadPaths[key]
	for address, b := range known {
		if now.Sub(b.Left) > badForget {
			delete(known, address)
		}
	}
	if b := known[to]; b != nil {
		b.Next = now
	}
	if bad {
		if known == nil {
			known = map[string]*badPath{}
		}
		if known[from] == nil {
			known[from] = &badPath{}
		}
		known[from].Times++
		known[from].Left = now
		known[from].wait(now)
		if m.state.BadPaths == nil {
			m.state.BadPaths = map[string]map[string]*badPath{}
		}
		m.state.BadPaths[key] = known
	}
	m.saveLocked()
}

// stillBad: these were measured again and are no better than what is in use.
func (m *Manager) stillBad(key string, took map[string]time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, changed := time.Now().UTC(), false
	for address := range took {
		if b := m.state.BadPaths[key][address]; b != nil && now.After(b.Next) {
			b.wait(now)
			changed = true
		}
	}
	if changed {
		m.saveLocked()
	}
}
