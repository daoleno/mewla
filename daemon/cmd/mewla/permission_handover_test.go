package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/server"
)

const askedDescribed = `{"hook_event_name":"PermissionRequest","session_id":"s-1","tool_name":"Bash","tool_input":{"command":"git push origin main","description":"Push the release branch"}}`

type handedOver struct {
	mu     sync.Mutex
	asks   []server.PromptAsk
	bases  []string
	called int
}

func (h *handedOver) wire(s *agentEventService, running bool) {
	s.gate.noteAsk = func(_ string, ask server.PromptAsk) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.asks = append(h.asks, ask)
	}
	s.gate.brainAnswering = func() bool { return running }
	s.gate.handOver = func(_, basis string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.called++
		h.bases = append(h.bases, basis)
	}
}

func (h *handedOver) snapshot() ([]server.PromptAsk, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]server.PromptAsk(nil), h.asks...), append([]string(nil), h.bases...)
}

// The person reads what the call is for in the agent's own words, and Brain's
// reason when Brain hands it over; an answer by Brain tells nobody.
func TestTheGateSaysWhatIsAskedAndHandsOverWithBrainsReason(t *testing.T) {
	s, _ := gateService(t, true)
	heard := &handedOver{}
	heard.wire(s, true)
	done := start(s, askedDescribed)
	asked := pending(t, s, false, 1)[0]
	asks, bases := heard.snapshot()
	if len(asks) != 1 || asks[0].Tool != "Bash" || asks[0].Does != "Push the release branch" || len(bases) != 0 {
		t.Fatalf("asks=%+v bases=%q", asks, bases)
	}
	if resp := s.decide("%4", asked.ID, "escalate", answeredByOperator, "Pushing is outside the brief."); !resp.OK {
		t.Fatalf("escalate: %+v", resp)
	}
	if _, bases := heard.snapshot(); len(bases) != 1 || bases[0] != "Pushing is outside the brief." {
		t.Fatalf("handed over with %q", bases)
	}
	s.decide("%4", asked.ID, "deny", answeredByApp, "")
	<-done

	s2, _ := gateService(t, true)
	heard2 := &handedOver{}
	heard2.wire(s2, true)
	done2 := start(s2, askedDescribed)
	asked2 := pending(t, s2, false, 1)[0]
	s2.decide("%4", asked2.ID, "allow", answeredByOperator, "The brief says push.")
	<-done2
	if _, bases := heard2.snapshot(); len(bases) != 0 {
		t.Fatalf("a question Brain answered was handed over: %q", bases)
	}
}

func TestTheGateHandsOverWhenBrainIsSilentOrNotRunning(t *testing.T) {
	for name, running := range map[string]bool{"silent": true, "not running": false} {
		s, _ := gateService(t, true)
		if running {
			s.brainWait = 10 * time.Millisecond
		}
		heard := &handedOver{}
		heard.wire(s, running)
		done := start(s, askedDescribed)
		card := pending(t, s, true, 1)[0]
		waitUntil(t, name+": the hand over", func() bool { _, bases := heard.snapshot(); return len(bases) == 1 })
		if _, bases := heard.snapshot(); card.Route != routeUser || bases[0] != "" {
			t.Fatalf("%s: card=%+v bases=%q", name, card, bases)
		}
		s.decide("%4", card.ID, "deny", answeredByApp, "")
		<-done
	}
}

// A dialog no hook holds (a plan, a Codex approval) is escalated too, and no
// key is pressed for it.
func TestWorkerAnswerEscalatesAPromptNoHookHolds(t *testing.T) {
	app, fw := newPromptApp(&classifier.Prompt{ID: "plan1", Kind: classifier.PromptPlan})
	s, _ := gateService(t, true)
	heard := &handedOver{}
	heard.wire(s, true)
	app.agentEvents = s
	resp := app.HandleControlRequest(control.Request{Type: "worker_answer", WorkerID: "%4", PromptID: "plan1", PromptEscalate: true, ApprovalBasis: "The plan changes billing."})
	if !resp.OK {
		t.Fatalf("escalate: %+v", resp)
	}
	if _, bases := heard.snapshot(); strings.Join(bases, "|") != "The plan changes billing." || len(fw.pressed) != 0 {
		t.Fatalf("bases=%q pressed=%v", bases, fw.pressed)
	}
	gone := app.HandleControlRequest(control.Request{Type: "worker_answer", WorkerID: "%4", PromptID: "old", PromptEscalate: true})
	if gone.OK || gone.Error.Code != "prompt_gone" {
		t.Fatalf("a passed prompt: %+v", gone)
	}
}
