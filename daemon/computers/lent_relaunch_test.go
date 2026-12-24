package computers_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// relaunchLedger is a computer's Brain: as an owner it plans, as the computer
// that runs an agent it completes the launch.
type relaunchLedger struct {
	*fakeLedger
	name    string
	planned []watcher.AgentEnd
	told    int
}

func (l *relaunchLedger) PlanAgentRelaunch(end watcher.AgentEnd) (watcher.AgentRelaunchPlan, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.planned = append(l.planned, end)
	return watcher.AgentRelaunchPlan{
		Action: watcher.AgentEndRelaunch, Conversation: "conv-1", Attempt: 1, Name: "from " + l.name, Cwd: "/" + l.name,
		Command: "run-by-" + l.name, Env: map[string]string{"MEWLA_STATE_DIR": "/state/" + l.name},
		PrepareWorkspace: func(command, _ string, _ map[string]string) (string, error) { return command, nil },
	}, nil
}

func (l *relaunchLedger) RecordAgentRelaunch(watcher.AgentRelaunch) error { return nil }

func (l *relaunchLedger) ReportAgentEnd(watcher.AgentEnd, watcher.AgentRelaunchPlan) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.told++
	return true, nil
}

func (l *relaunchLedger) AgentRunner(launch string, _ watcher.AgentEnd) watcher.AgentRunner {
	return watcher.AgentRunner{Conversation: "announced on " + l.name + " for " + launch}
}

func (l *relaunchLedger) LaunchAgain(plan watcher.AgentRelaunchPlan, launch string, _ watcher.AgentEnd) watcher.AgentRelaunchPlan {
	plan.Command = launch + " --resume " + plan.Conversation
	plan.Env = map[string]string{"MEWLA_STATE_DIR": "/state/" + l.name}
	return plan
}

// The owner decides that an agent is started again; what is started is what
// the running computer launched, with its own environment and the owner's mark.
// While the owner is away the end waits for it, and a report is asked again
// rather than kept over and over.
func TestAnAgentRunForAnotherComputerIsStartedAgainAsItsOwn(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux, mac := newComputer(t, ctx, "linux"), newComputer(t, ctx, "mac")
	brains := map[string]*relaunchLedger{}
	for _, c := range []*computer{linux, mac} {
		brains[c.name] = &relaunchLedger{fakeLedger: &fakeLedger{}, name: c.name}
		c.watcher = watcher.New(time.Second)
		c.manager.Bind(c.watcher, brains[c.name], func(_ context.Context, _ string, req computers.SpawnRequest) (computers.Spawned, error) {
			return computers.Spawned{Session: lentSession, Name: req.Name, Command: "claude --session-id conv-1", Cwd: req.Cwd}, nil
		})
	}
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	spawned, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	router := mac.manager.LedgerRouter(brains["mac"]).(watcher.AgentRelaunchLedger)
	end := watcher.AgentEnd{SessionID: lentSession, Exit: watcher.SessionExit{Signal: "KILL", EndedAt: time.Now()}}

	plan, err := router.PlanAgentRelaunch(end)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Action != watcher.AgentEndRelaunch || plan.Command != "claude --session-id conv-1 --resume conv-1" || plan.Name != "w" || plan.Cwd != "/w" {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Env["MEWLA_STATE_DIR"] != "/state/mac" || plan.Env[computers.PeerCallerEnv] != computers.PeerCaller("linux") {
		t.Fatalf("environment = %v", plan.Env)
	}
	asked := brains["linux"].planned
	if len(asked) != 1 || asked[0].SessionID != spawned.ID || asked[0].Runner == nil || asked[0].Runner.Conversation != "announced on mac for claude --session-id conv-1" {
		t.Fatalf("linux was asked %+v", asked)
	}
	if len(brains["mac"].planned) != 0 {
		t.Fatal("the running computer planned for a Worker that is not its own")
	}
	if told, err := router.ReportAgentEnd(end, plan); err != nil || !told {
		t.Fatalf("report = %v, %v", told, err)
	}

	// The agent's own report still waits for a slow owner: nothing is decided
	// or told ahead of it.
	hold := make(chan struct{})
	brains["linux"].mu.Lock()
	brains["linux"].hold = hold
	brains["linux"].mu.Unlock()
	restore := computers.ShortLedgerCalls(300 * time.Millisecond)
	if _, err := mac.manager.LedgerRouter(brains["mac"]).ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: lentSession, TurnID: "turn:1", Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	restore()
	before := len(brains["linux"].planned)
	if plan, err = router.PlanAgentRelaunch(end); err != nil || plan.Action != watcher.AgentEndWait {
		t.Fatalf("with a report still waiting: %+v, %v", plan, err)
	}
	if told, err := router.ReportAgentEnd(end, plan); err != nil || told || len(brains["linux"].planned) != before {
		t.Fatalf("report ahead of a waiting one = %v, %v", told, err)
	}
	close(hold)
	eventually(t, "a plan once the report is in", func() bool {
		plan, err := router.PlanAgentRelaunch(end)
		return err == nil && plan.Action == watcher.AgentEndRelaunch
	})
	if got := brains["linux"].summaries(); len(got) == 0 || got[0] != spawned.ID+" done" {
		t.Fatalf("linux heard %v", got)
	}

	mac.stop()
	eventually(t, "linux gone from mac", func() bool { return !mac.peer("linux").Online })
	plan, err = router.PlanAgentRelaunch(end)
	if err != nil || plan.Action != watcher.AgentEndWait || !strings.Contains(plan.Line, "linux") {
		t.Fatalf("with the owner away: %+v, %v", plan, err)
	}
	for range 3 {
		if told, err := router.ReportAgentEnd(end, plan); err != nil || told {
			t.Fatalf("report with the owner away = %v, %v", told, err)
		}
	}
	mac.restart()
	eventually(t, "a plan once the owner is back", func() bool {
		plan, err := router.PlanAgentRelaunch(end)
		return err == nil && plan.Action == watcher.AgentEndRelaunch
	})
	if told := brains["linux"].told; told != 1 {
		t.Fatalf("the owner was told %d times", told)
	}
}
