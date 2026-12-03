package codex

import (
	"fmt"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
	"pgregory.net/rapid"
)

// Bug d1aa984ea: Codex sends the last usage report again on thread/resume,
// and the Mapper opened that finished turn as running, so the Session read as
// working until its next turn ended. Property: over any stream of turns (each
// with a fresh id, its start delivered or not) mixed with late notifications
// of the turn that ended last and thread status changes, a turn is started at
// most once and never after it finished.
func TestPropCodexFinishedTurnNeverStartsAgain(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := NewMapper("%4")
		started(m)
		next, current, last := 0, "", ""
		startedOnce := map[string]bool{}
		finished := map[string]bool{}
		send := func(method, params string) {
			for _, e := range m.Notification(method, raw(params), t0) {
				if e.Kind != agentevents.KindTurnStarted {
					continue
				}
				if finished[e.TurnID] {
					t.Fatalf("%s %s started turn %q again after it finished", method, params, e.TurnID)
				}
				if startedOnce[e.TurnID] {
					t.Fatalf("%s %s started turn %q twice", method, params, e.TurnID)
				}
				startedOnce[e.TurnID] = true
			}
		}
		item := func(method, turn string) {
			send(method, fmt.Sprintf(`{"threadId":%q,"turnId":%q,"item":{"type":"agentMessage","id":"a"},"tokenUsage":{}}`, thread, turn))
		}
		lateMethods := []string{"thread/tokenUsage/updated", "item/completed", "item/started", "turn/diff/updated", "turn/plan/updated"}
		t.Repeat(map[string]func(*rapid.T){
			"turn": func(t *rapid.T) {
				if current != "" {
					t.Skip("a turn is running")
				}
				next++
				current = fmt.Sprintf("t%d", next)
				if rapid.Bool().Draw(t, "start delivered") {
					send("turn/started", fmt.Sprintf(`{"threadId":%q,"turn":{"id":%q}}`, thread, current))
				}
			},
			"item": func(t *rapid.T) {
				if current == "" {
					t.Skip("no turn")
				}
				item(rapid.SampledFrom(lateMethods).Draw(t, "method"), current)
			},
			"complete": func(t *rapid.T) {
				if current == "" {
					t.Skip("no turn")
				}
				send("turn/completed", fmt.Sprintf(`{"threadId":%q,"turn":{"id":%q,"status":"completed","error":null}}`, thread, current))
				finished[current], last, current = true, current, ""
			},
			"late": func(t *rapid.T) {
				if last == "" {
					t.Skip("nothing finished")
				}
				item(rapid.SampledFrom(lateMethods).Draw(t, "method"), last)
			},
			"status": func(t *rapid.T) {
				status := rapid.SampledFrom([]string{"active", "idle"}).Draw(t, "status")
				send("thread/status/changed", fmt.Sprintf(`{"threadId":%q,"status":{"type":%q}}`, thread, status))
			},
		})
	})
}
