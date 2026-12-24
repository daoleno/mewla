package sharedthread

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// over is v as it arrives on the other computer.
func over[T any](t *testing.T, v T) T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func row(id, body string) work.CodexConversationEvent {
	return work.CodexConversationEvent{ID: id, Kind: "assistant_message", Body: body}
}

func bodies(c work.CodexConversation) []string {
	out := []string{}
	for _, e := range c.Events {
		out = append(out, e.ID+"="+e.Body)
	}
	return out
}

// Whatever is lost, asked again, restarted or edited, the owner ends with the
// thread as it is there: every row once, in order.
func TestAnOwnerAlwaysEndsWithTheThreadAsItIs(t *testing.T) {
	for seed := int64(0); seed < 400; seed++ {
		r := rand.New(rand.NewSource(seed))
		log, mirror := NewLog(), &Mirror{}
		var events []work.CodexConversationEvent
		status := 0
		next := 0
		edit := func() {
			switch n := r.Intn(12); {
			case n < 4 || len(events) == 0:
				next++
				events = append(events, row(fmt.Sprint("e", next), strings.Repeat("字", r.Intn(3))))
			case n < 8: // the last row grows, as live text does
				events[len(events)-1].Body += fmt.Sprintf("词%d", r.Intn(100))
			case n == 8:
				events[r.Intn(len(events))].Body = "changed" + strings.Repeat("x", r.Intn(ReplyBytes/2))
			case n == 9: // the window slides
				events = events[1:]
			case n == 10: // a row comes in between
				next++
				i := r.Intn(len(events) + 1)
				events = append(events[:i:i], append([]work.CodexConversationEvent{row(fmt.Sprint("e", next), "between")}, events[i:]...)...)
			default:
				if r.Intn(4) == 0 && len(events) > 1 {
					events[0], events[1] = events[1], events[0]
				}
				status++
			}
			events = append([]work.CodexConversationEvent(nil), events...)
		}
		publish := func() {
			log.Update(work.CodexConversation{Available: true, SessionID: fmt.Sprint(status), Events: events})
		}
		ask := func(lost bool) {
			req := over(t, mirror.Next())
			reply := over(t, log.Answer(req))
			if lost {
				return
			}
			if _, err := mirror.Apply(req, reply); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
		}
		for step := 0; step < 80; step++ {
			for i := r.Intn(4); i > 0; i-- {
				edit()
			}
			publish()
			switch r.Intn(20) {
			case 0: // the running computer starts anew
				log = NewLog()
				publish()
			case 1: // the owner starts anew, from its file
				*mirror = over(t, *mirror)
			}
			ask(r.Intn(3) == 0)
		}
		for i := 0; log.Behind(mirror.Next()); i++ {
			if i > 200 {
				t.Fatalf("seed %d: never catches up, still wants %v", seed, mirror.Next())
			}
			ask(false)
		}
		got := mirror.Conversation()
		if !reflect.DeepEqual(bodies(got), bodies(work.CodexConversation{Events: events})) || got.SessionID != fmt.Sprint(status) {
			t.Fatalf("seed %d: the owner holds\n%v\nwant\n%v", seed, bodies(got), bodies(work.CodexConversation{Events: events}))
		}
	}
}

// A lost answer is asked for again with the same request and says the same.
func TestTextBeingWrittenTravelsAsItsNewEnd(t *testing.T) {
	log, mirror := NewLog(), &Mirror{}
	say := func(body string) {
		log.Update(work.CodexConversation{Events: []work.CodexConversationEvent{row("a", body)}})
	}
	long := strings.Repeat("一段很长的回复。", 400)
	say(long)
	req := mirror.Next()
	if _, err := mirror.Apply(req, log.Answer(req)); err != nil {
		t.Fatal(err)
	}
	say(long + "再加")
	say(long + "再加几个字")
	req = mirror.Next()
	lost, again := log.Answer(req), log.Answer(req)
	if !reflect.DeepEqual(lost, again) {
		t.Fatal("the same request was answered in two ways")
	}
	if again.Rows[0].Event.Body != "再加几个字" || again.Rows[0].BodyFrom != len(long) {
		t.Fatalf("sent %d bytes from %d", len(again.Rows[0].Event.Body), again.Rows[0].BodyFrom)
	}
	if _, err := mirror.Apply(req, again); err != nil {
		t.Fatal(err)
	}
	if got := mirror.Conversation().Events[0].Body; got != long+"再加几个字" {
		t.Fatal("the text came out wrong")
	}
	if log.Behind(mirror.Next()) {
		t.Fatal("still behind")
	}
}

// Opening a long thread brings its end first; a restart there sends only what
// the owner does not hold.
func TestALongThreadComesNewestFirstAndOnlyOnce(t *testing.T) {
	var events []work.CodexConversationEvent
	for i := 0; i < 240; i++ {
		events = append(events, row(fmt.Sprintf("e%03d", i), strings.Repeat("x", 1000)))
	}
	log, mirror := NewLog(), &Mirror{}
	log.Update(work.CodexConversation{Available: true, Events: events})
	replies, sent := 0, 0
	catchUp := func() {
		for log.Behind(mirror.Next()) {
			req := mirror.Next()
			reply := log.Answer(req)
			raw, _ := json.Marshal(reply)
			if len(raw) > 2*ReplyBytes {
				t.Fatalf("a reply of %d bytes", len(raw))
			}
			replies++
			sent += len(reply.Rows)
			if _, err := mirror.Apply(req, reply); err != nil {
				t.Fatal(err)
			}
			if held := mirror.Conversation().Events; held[len(held)-1].ID != "e239" {
				t.Fatalf("the newest row held is %s", held[len(held)-1].ID)
			}
		}
	}
	catchUp()
	if sent != 240 || replies > 8 {
		t.Fatalf("%d rows in %d replies", sent, replies)
	}
	log = NewLog()
	events[5].Body = "edited while away"
	log.Update(work.CodexConversation{Available: true, Events: events})
	sent = 0
	catchUp()
	if sent > 50 {
		t.Fatalf("a restart there sent %d rows again", sent)
	}
	if mirror.Conversation().Events[5].Body != "edited while away" {
		t.Fatal("the edit did not arrive")
	}
}
