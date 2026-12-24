package codex

import (
	"fmt"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
)

// The answer of an attach and the notifications come on two channels: the
// answer, older, may be read last. It never puts back a sleep that is over,
// nor a level that was changed.
func TestAnAttachReadLateDoesNotPutASleepBack(t *testing.T) {
	at := t0.UnixMilli()
	item := func(method, id string, start int64, completed string) (string, string) {
		return method, fmt.Sprintf(`{"threadId":%q,"turnId":%q,"item":{"type":"sleep","id":%q,"durationMs":3600000,"startedAtMs":%d,"completedAtMs":%s}}`, thread, turn1, id, start, completed)
	}
	answer := raw(fmt.Sprintf(`{"thread":{"id":%q,"turns":[{"id":%q,"status":"inProgress","startedAt":%d,"items":[{"type":"sleep","id":"s1","durationMs":3600000,"startedAtMs":%d,"completedAtMs":null}]}]}}`, thread, turn1, t0.Unix(), at))
	for name, tc := range map[string]struct {
		told  func(m *Mapper) []agentevents.Event
		sleep string // the start of the sleep the turn is in at the end
	}{
		"read first": {func(*Mapper) []agentevents.Event { return nil }, "s1"},
		"it woke": {func(m *Mapper) []agentevents.Event {
			method, params := item("item/completed", "s1", at, fmt.Sprint(at+5000))
			return m.Notification(method, raw(params), t0)
		}, ""},
		"it woke and sleeps again": {func(m *Mapper) []agentevents.Event {
			method, params := item("item/completed", "s1", at, fmt.Sprint(at+5000))
			events := m.Notification(method, raw(params), t0)
			method, params = item("item/started", "s2", at+9000, "null")
			return append(events, m.Notification(method, raw(params), t0)...)
		}, "s2"},
	} {
		m := NewMapper("w")
		started(m)
		events := tc.told(m)
		m.SetEffort(PersistentEffort)
		events = append(events, m.Resumed(answer, t0)...)
		var last *agentevents.Sleep
		for _, e := range events {
			if e.Kind == agentevents.KindSleep {
				last = e.Sleep
			}
		}
		got := ""
		if last != nil {
			got = map[int64]string{at: "s1", at + 9000: "s2"}[last.Since.UnixMilli()]
		}
		if got != tc.sleep || m.Turn() != turn1 {
			t.Errorf("%s: in sleep %q of turn %q, want %q", name, got, m.Turn(), tc.sleep)
		}
	}

	m := NewMapper("w")
	started(m)
	m.Notification("thread/settings/updated", raw(`{"threadId":"`+thread+`","threadSettings":{"effort":"low"}}`), t0)
	m.SetEffort(PersistentEffort)
	for _, e := range m.Resumed(answer, t0) {
		if e.Sleep != nil && e.Sleep.Persistent {
			t.Error("the level the attach returned undid a later change")
		}
	}
}
