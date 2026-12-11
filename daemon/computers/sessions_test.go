package computers_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// fakeLedger is an owner's Work ledger: it records what reaches it.
type fakeLedger struct {
	mu    sync.Mutex
	facts []watcher.TurnFact
	// hold, while set, keeps the next progress report from being answered
	// until it is closed: an owner that is connected but slow.
	hold chan struct{}
}

func (l *fakeLedger) Turn(sessionID string) (watcher.TurnSnapshot, bool, error) {
	return watcher.TurnSnapshot{SessionID: sessionID, TurnID: "turn:1"}, true, nil
}

func (l *fakeLedger) ApplyTurnFact(fact watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.facts = append(l.facts, fact)
	return watcher.TurnSnapshot{SessionID: fact.SessionID, TurnID: fact.TurnID}, true, nil
}

func (l *fakeLedger) ApplyDelegatedTurnProgress(fact watcher.TurnFact) (watcher.TurnProgressResult, error) {
	l.mu.Lock()
	hold := l.hold
	l.hold = nil
	l.mu.Unlock()
	if hold != nil {
		<-hold
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.facts = append(l.facts, fact)
	return watcher.TurnProgressResult{Owned: true, Matched: true, Turn: watcher.TurnSnapshot{SessionID: fact.SessionID, TurnID: fact.TurnID}}, nil
}

func (l *fakeLedger) summaries() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, fact := range l.facts {
		out = append(out, fact.SessionID+" "+fact.Summary)
	}
	return out
}

const lentSession = "mh-0123456789abcdef01234567"

// bind gives a test computer Workers across computers: a watcher with no
// session host, a fake ledger, and a spawn that only says what it started.
func bind(c *computer, started *[]string) *fakeLedger {
	ledger := &fakeLedger{}
	c.watcher = watcher.New(time.Second)
	c.manager.Bind(c.watcher, ledger, func(_ context.Context, from string, req computers.SpawnRequest) (computers.Spawned, error) {
		if req.Executor == "missing" {
			return computers.Spawned{}, computers.CodedError("executor_not_ready", "missing is not installed on %s", c.name)
		}
		*started = append(*started, from+" "+req.Cwd)
		return computers.Spawned{Session: lentSession, Name: req.Name, Command: "claude", Cwd: req.Cwd}, nil
	})
	return ledger
}

// A Worker started from one computer runs on the other, which checks the
// request itself; only the computer that started it can act on it there; its
// ledger facts reach the owner with the owner's id, wait in order while the
// owner cannot be told, and arrive when it is back.
func TestWorkerOnAnotherComputerBelongsToItsStarter(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	other := newComputer(t, ctx, "other")
	var started []string
	linuxLedger := bind(linux, &started)
	bind(mac, &started)
	bind(other, &started)
	p := pairPhone(t, linux, mac, other)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	connectWithPhone(t, p, other, mac)
	eventually(t, "channels up", func() bool { return linux.peer("mac").Online && other.peer("mac").Online })

	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "missing", Cwd: "/w"}); computers.ErrorCode(err) != "executor_not_ready" || !strings.Contains(err.Error(), "on mac") {
		t.Fatalf("spawn with an executor mac lacks = %v", err)
	}
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	if !computers.IsRemoteWorkerID(spawned.ID) || strings.ContainsAny(spawned.ID, ":.%@") || spawned.Computer != "mac" {
		t.Fatalf("spawned = %+v", spawned)
	}
	if len(started) != 1 || started[0] != "linux /w" {
		t.Fatalf("mac started %v", started)
	}
	if linux.manager.WorkerComputer(spawned.ID) != "mac" || mac.manager.LentOwner(lentSession) != "linux" {
		t.Fatalf("owner views: %q %q", linux.manager.WorkerComputer(spawned.ID), mac.manager.LentOwner(lentSession))
	}

	// Another computer paired with the Mac cannot reach linux's Worker there.
	var reply watcher.RemoteReply
	err = other.manager.CallComputer(callCtx, "mac", "worker.session", map[string]any{"id": spawned.ID, "method": watcher.RemoteCapture}, &reply)
	if err != nil || reply.Fault == nil || reply.Text != "" || !strings.Contains(reply.Fault.Message, "ended") {
		t.Fatalf("a third computer acting on linux's Worker = %+v, %v", reply, err)
	}
	// Nor write linux's ledger for it.
	err = other.manager.CallComputer(callCtx, "mac", "worker.ledger", map[string]any{"method": "apply_fact", "args": map[string]any{"session_id": spawned.ID}}, nil)
	if err == nil {
		t.Fatal("mac served a ledger call meant for the owner")
	}

	// The Mac's watcher reports progress for the Session it runs: linux's
	// ledger gets it under linux's id.
	router := mac.manager.LedgerRouter(&fakeLedger{})
	if _, err := router.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "one"}); err != nil {
		t.Fatal(err)
	}
	if got := linuxLedger.summaries(); len(got) != 1 || got[0] != spawned.ID+" one" {
		t.Fatalf("linux ledger = %v", got)
	}

	// The owner goes away: facts wait on the Mac, in order, and the Worker is
	// told so.
	mac.stop()
	eventually(t, "linux gone from mac", func() bool { return !mac.peer("linux").Online })
	result, err := router.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "two"})
	if err != nil || !strings.Contains(result.Notice, "not connected") || result.Turn.SessionID != lentSession {
		t.Fatalf("progress while away = %+v, %v", result, err)
	}
	if _, _, err := router.ApplyTurnFact(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "three"}); err != nil {
		t.Fatal(err)
	}
	if got := linuxLedger.summaries(); len(got) != 1 {
		t.Fatalf("facts reached linux while it was away: %v", got)
	}
	mac.restart()
	eventually(t, "facts delivered in order", func() bool {
		got := linuxLedger.summaries()
		return len(got) == 3 && got[1] == spawned.ID+" two" && got[2] == spawned.ID+" three"
	})

	// Removing linux on the Mac ends its door at once.
	if _, err := mac.auth.RevokeDevice(mac.peer("linux").DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := router.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "after removal"}); err == nil {
		// Queued for nobody is acceptable only if it never reaches linux.
		time.Sleep(200 * time.Millisecond)
	}
	if got := linuxLedger.summaries(); len(got) != 3 {
		t.Fatalf("a removed computer still got facts: %v", got)
	}
	if owner := mac.manager.LentOwner(lentSession); owner != "" {
		t.Fatalf("the Session still belongs to the removed %s", owner)
	}
	// The release is kept: a fresh start of the Mac's computers reads it so.
	reloaded, err := computers.NewManager(computers.Options{Auth: mac.auth, Version: "test", Name: "mac"})
	if err != nil {
		t.Fatal(err)
	}
	reloaded.Bind(watcher.New(time.Second), &fakeLedger{}, nil)
	if owner := reloaded.LentOwner(lentSession); owner != "" {
		t.Fatalf("after a restart the Session belongs to the removed %s again", owner)
	}
	// Paired again, linux gets nothing back of what was released.
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "joined again", func() bool { return linux.peer("mac").Online })
	if owner := mac.manager.LentOwner(lentSession); owner != "" {
		t.Fatalf("a re-pair gave the released Session back to %s", owner)
	}
}

// An owner that is connected but answers one report too late does not hold
// that Worker's later reports until the channel drops: what waits is told
// again while the channel stays up, in order.
func TestReportsAnOwnerAnsweredTooLateStillReachItWhileConnected(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	t.Cleanup(computers.ShortLedgerCalls(300 * time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	linuxLedger := bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	router := mac.manager.LedgerRouter(&fakeLedger{})

	release := make(chan struct{})
	linuxLedger.mu.Lock()
	linuxLedger.hold = release
	linuxLedger.mu.Unlock()
	result, err := router.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "one"})
	if err != nil || !strings.Contains(result.Notice, "slow to answer") {
		t.Fatalf("a report the owner answered too late = %+v, %v", result, err)
	}
	result, err = router.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "done"})
	if err != nil || result.Notice == "" {
		t.Fatalf("a report behind a waiting one = %+v, %v", result, err)
	}
	close(release)
	eventually(t, "the waiting reports reach linux, in order, with the channel up", func() bool {
		got := linuxLedger.summaries()
		return len(got) >= 2 && got[len(got)-1] == spawned.ID+" done" && got[len(got)-2] == spawned.ID+" one"
	})
	if !linux.peer("mac").Online || !mac.peer("linux").Online {
		t.Fatal("the channel dropped; the reports must arrive without that")
	}
}

// slowAdmissions is an owner's ledger that answers an input's admission
// only after a while, as a busy Brain does.
type slowAdmissions struct {
	*fakeLedger
	after time.Duration
}

func (l slowAdmissions) PrepareInputAdmission(s watcher.InputAdmission) (watcher.InputAdmission, bool, error) {
	time.Sleep(l.after)
	return s, true, nil
}
func (l slowAdmissions) InputAdmission(string, string) (watcher.InputAdmission, bool, error) {
	return watcher.InputAdmission{}, false, nil
}
func (l slowAdmissions) PendingInputAdmissions(string) ([]watcher.InputAdmission, error) {
	return nil, nil
}
func (l slowAdmissions) ResolveInputAdmission(r watcher.InputAdmissionResolution) (watcher.InputAdmission, error) {
	return watcher.InputAdmission{SessionID: r.SessionID}, nil
}
func (l slowAdmissions) AbortInputAdmission(string, string, string, string) (watcher.InputAdmission, error) {
	return watcher.InputAdmission{}, nil
}

// An input handed to a Worker on another computer is not refused because its
// owner's Brain was busy for longer than a report may wait: the owner is
// waiting for that input, so its admission gets the longer wait.
func TestAnInputIsAdmittedWhenTheOwnerAnswersSlowly(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	t.Cleanup(computers.ShortLedgerCalls(300 * time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	linux.watcher = watcher.New(time.Second)
	linux.manager.Bind(linux.watcher, slowAdmissions{fakeLedger: &fakeLedger{}, after: 450 * time.Millisecond}, nil)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"}); err != nil {
		t.Fatal(err)
	}
	router := mac.manager.LedgerRouter(&fakeLedger{})
	admissions, ok := router.(watcher.InputAdmissionLedger)
	if !ok {
		t.Fatal("the router does not take admissions")
	}
	got, found, err := admissions.PrepareInputAdmission(watcher.InputAdmission{SessionID: lentSession, ProposedTurnID: "turn:2"})
	if err != nil || !found || got.ProposedTurnID != "turn:2" {
		t.Fatalf("a slowly answered admission = %+v %v, %v", got, found, err)
	}
}

// A computer's rules live on it: written here or from a paired computer,
// shown to the others, and handed to every Worker started there.
func TestAComputersRulesTravelWithIt(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })

	rules := "Ask before anything on the screen while I'm in a call."
	// Another computer cannot write them, nor a Worker through it.
	if _, err := linux.manager.Handle(ctx, computers.Request{Action: "rules", Computer: "mac", Rules: &rules}); err == nil {
		t.Fatal("linux wrote the Mac's rules")
	}
	if err := linux.manager.CallComputer(ctx, "mac", "rules.set", map[string]string{"text": rules}, nil); err == nil {
		t.Fatal("the Mac took rules from linux over the channel")
	}
	// The person writes them on the Mac.
	result, err := mac.manager.Handle(ctx, computers.Request{Action: "rules", Rules: &rules, Asker: "this computer's shell"})
	if err != nil || result.Rules == nil || *result.Rules != rules || !strings.Contains(result.RulesBy, "the person, in a terminal on this computer") {
		t.Fatalf("set the Mac's rules = %+v, %v", result, err)
	}
	eventually(t, "linux lists mac's rules and who wrote them", func() bool {
		peer := linux.peer("mac")
		return peer.Caps != nil && peer.Caps.Rules == rules && strings.HasPrefix(peer.Caps.RulesBy, "the person")
	})
	shown, err := linux.manager.Handle(ctx, computers.Request{Action: "rules", Computer: "mac"})
	if err != nil || *shown.Rules != rules {
		t.Fatalf("mac's rules as linux shows them = %+v, %v", shown, err)
	}
	spawned, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"})
	if err != nil || spawned.Rules != rules {
		t.Fatalf("a Worker started on mac got rules %q, %v", spawned.Rules, err)
	}
	brief := computers.WithRules("Do it.", spawned.Rules, spawned.RulesBy, spawned.Computer)
	if !strings.HasPrefix(brief, "Do it.\n\nRules of this computer (mac), written by the person, in a terminal on this computer") || !strings.HasSuffix(brief, rules) {
		t.Fatalf("brief = %q", brief)
	}

	long := strings.Repeat("x", computers.MaxRules+1)
	if _, err := mac.manager.Handle(ctx, computers.Request{Action: "rules", Rules: &long}); err == nil {
		t.Fatal("rules over the cap were kept")
	}
	empty := ""
	if _, err := mac.manager.Handle(ctx, computers.Request{Action: "rules", Rules: &empty}); err != nil || mac.manager.Rules() != "" {
		t.Fatalf("clear = %v, left %q", err, mac.manager.Rules())
	}
	eventually(t, "linux sees them cleared", func() bool {
		peer := linux.peer("mac")
		return peer.Caps != nil && peer.Caps.Rules == ""
	})
}

// Two computers that each run a Worker for the other publish at once: one
// computer's watcher forwards its lent Session's events while it takes the
// other's events for its own Worker there. Neither waits on itself.
func TestTwoComputersEachRunningTheOthersWorkerKeepMoving(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	sayYes(t, p, linux, mac)
	eventually(t, "channels up", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	if _, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mac.manager.Spawn(ctx, "linux", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	// Each watcher publishes its lent Session the way its poll does: with
	// its event lock held, the event goes to the other computer.
	publish := func(c *computer, n int) {
		for i := 0; i < n; i++ {
			c.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession,
				Worker: &classifier.Worker{ID: lentSession, Name: fmt.Sprintf("w%d", i), State: classifier.StateRunning}})
		}
	}
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); publish(linux, 300) }()
		go func() { defer wg.Done(); publish(mac, 300) }()
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the two computers stopped: each waits on itself")
	}
	// What each published reached the other.
	eventually(t, "the last name arrives both ways", func() bool {
		for _, pair := range [][2]*computer{{linux, mac}, {mac, linux}} {
			found := false
			for _, worker := range pair[0].watcher.Workers() {
				if worker.Computer == pair[1].name && worker.Name == "w299" {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
}

// A start the owner gave up on (its answer never came) leaves a Worker the
// owner does not know: when the owner says so, it becomes the running
// computer's own Session.
func TestAWorkerItsOwnerDoesNotKnowBecomesThisComputersOwn(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	// The start reaches the Mac, but linux never records it (as when its
	// call timed out first).
	var spawned computers.Spawned
	if err := linux.manager.CallComputer(ctx, "mac", "worker.spawn", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}, &spawned); err != nil {
		t.Fatal(err)
	}
	if mac.manager.LentOwner(lentSession) != "linux" {
		t.Fatal("the Mac did not record the start")
	}
	mac.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession,
		Worker: &classifier.Worker{ID: lentSession, Name: "w", State: classifier.StateRunning}})
	eventually(t, "the Mac keeps it as its own", func() bool { return mac.manager.LentOwner(lentSession) == "" })
}

// Two computers of one name (a test daemon beside the real one): the name
// alone reaches neither; the start of an id reaches the one it names.
func TestOneNameForTwoComputersReachesNeither(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	real := newComputer(t, ctx, "mac")
	test := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(real, &started)
	bind(test, &started)
	p := pairPhone(t, linux, real, test)
	connectWithPhone(t, p, linux, real)
	letUse(t, p, linux, real)
	connectWithPhone(t, p, linux, test)
	online := func() int {
		n := 0
		for _, peer := range linux.do(computers.Request{Action: "list"}).Computers {
			if peer.Name == "mac" && peer.Online {
				n++
			}
		}
		return n
	}
	eventually(t, "both up", func() bool { return online() == 2 })
	if _, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err == nil || !strings.Contains(err.Error(), "more than one computer is named") {
		t.Fatalf("spawn on a shared name = %v", err)
	}
	if len(started) != 0 {
		t.Fatalf("started on %v", started)
	}
	if _, _, err := linux.manager.PeerKey(real.auth.DaemonID()); err != nil {
		t.Fatalf("the full id of one of two computers of one name = %v", err)
	}
	id := real.auth.DaemonID()[:12]
	spawned, err := linux.manager.Spawn(ctx, id, computers.SpawnRequest{Executor: "claude", Cwd: "/w"})
	if err != nil || len(started) != 1 || real.manager.LentOwner(lentSession) != "linux" || test.manager.LentOwner(lentSession) != "" {
		t.Fatalf("spawn by id = %+v, %v; real lent to %q, test lent to %q", spawned, err, real.manager.LentOwner(lentSession), test.manager.LentOwner(lentSession))
	}
	// One of them offline picks the other no more than before.
	test.stop()
	eventually(t, "one offline", func() bool { return online() == 1 })
	if _, err := linux.manager.Handle(ctx, computers.Request{Action: "run", Computer: "mac", Argv: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "more than one computer is named") {
		t.Fatalf("run on a shared name with one offline = %v", err)
	}
}

// A held approval of a Worker linux started on the Mac goes to linux's Brain
// and is answered from there; the Mac's own Brain is not told, and another
// computer cannot answer it.
func TestAHeldApprovalGoesToTheWorkersOwner(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	other := newComputer(t, ctx, "other")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	bind(other, &started)
	type told struct {
		worker, summary string
		details         map[string]any
	}
	tells := make(chan told, 4)
	decided := make(chan string, 4)
	for _, c := range []*computer{linux, mac, other} {
		name := c.name
		c.manager.SetApprovalHooks(computers.ApprovalHooks{
			Tell: func(worker, summary string, details map[string]any) error {
				tells <- told{name + ":" + worker, summary, details}
				return nil
			},
			Decide: func(session, approvalID, optionID, basis string) error {
				decided <- name + ":" + session + ":" + approvalID + ":" + optionID
				return nil
			},
			List: func(session string) any { return []map[string]string{{"id": "a1", "worker_id": session}} },
		})
	}
	p := pairPhone(t, linux, mac, other)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	connectWithPhone(t, p, other, mac)
	letUse(t, p, other, mac)
	eventually(t, "channels up", func() bool { return linux.peer("mac").Online && other.peer("mac").Online })
	spawned, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	lent, err := mac.manager.TellOwner(lentSession, "Waiting on a permission prompt: Bash rm", map[string]any{"worker_id": lentSession, "approval_id": "a1"})
	if !lent || err != nil {
		t.Fatalf("tell owner = %v, %v", lent, err)
	}
	select {
	case got := <-tells:
		if got.worker != "linux:"+spawned.ID || got.details["worker_id"] != spawned.ID || got.details["approval_id"] != "a1" {
			t.Fatalf("told %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("linux's Brain was not told")
	}
	if local, _ := linux.manager.TellOwner("mh-own", "x", nil); local {
		t.Fatal("a Session of linux's own was taken for a lent one")
	}
	remote, err := linux.manager.DecideRemote(spawned.ID, "a1", "allow", "the brief allows it")
	if !remote || err != nil {
		t.Fatalf("decide = %v, %v", remote, err)
	}
	if got := <-decided; got != "mac:"+lentSession+":a1:allow" {
		t.Fatalf("decided %q", got)
	}
	var held []map[string]string
	if remote, err := linux.manager.ApprovalsRemote(spawned.ID, &held); !remote || err != nil || len(held) != 1 || held[0]["worker_id"] != spawned.ID {
		t.Fatalf("approvals = %v, %v, %v", held, remote, err)
	}
	if err := other.manager.CallComputer(ctx, "mac", "worker.decide", map[string]string{"id": spawned.ID, "approval_id": "a1", "option_id": "allow"}, nil); err == nil {
		t.Fatal("another computer answered linux's Worker's approval")
	}
	select {
	case got := <-tells:
		t.Fatalf("someone else was told: %+v", got)
	case got := <-decided:
		t.Fatalf("someone else decided: %q", got)
	default:
	}
}
