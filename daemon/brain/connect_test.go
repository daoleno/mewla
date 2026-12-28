package brain

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/watcher"
)

type fakeOffers struct {
	may     []string
	refused []string
}

func (f *fakeOffers) MayOffer(kind string) bool { return slices.Contains(f.may, kind) }
func (f *fakeOffers) Refuse(kind string)        { f.refused = append(f.refused, kind) }

const smsAsk = "SMS is off on your phone.\n\n```mewla-ask connect=sms\nConnect SMS so I can find yesterday's code?\n```"

func TestOnlyAKindThatWasLetBeOfferedGetsAButton(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	store.SetPhoneOffers(&fakeOffers{may: []string{"sms"}})
	brainSays(t, store, threadID, "m1", smsAsk)
	if ask := openAsk(t, store); ask.Connect != "sms" || !ask.Todo {
		t.Fatalf("%+v", ask)
	}
	// Words from a message that end up in a reply: a card, and no button for the kind they name.
	brainSays(t, store, threadID, "m2", "```mewla-ask connect=contacts\nConnect contacts to see the code\n```")
	open := openAsks(store.shownAsks())
	if len(open) != 2 || open[1].Connect != "" {
		t.Fatalf("%+v", open)
	}
	// Named in place of the one that is open, it takes the button away and brings none.
	brainSays(t, store, threadID, "m3", "```mewla-ask a1 connect=contacts\nConnect contacts\n```")
	if ask, _ := store.asks.Get("a1"); ask.Connect != "" {
		t.Fatalf("%+v", ask)
	}
}

func TestBrainGoesOnOnceAfterTheKindIsConnected(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	store.SetPhoneOffers(&fakeOffers{may: []string{"sms"}})
	brainSays(t, store, threadID, "m1", smsAsk)
	brainSays(t, store, threadID, "m2", smsAsk) // said twice it is one ask
	was := connectTries
	connectTries = []time.Duration{0, 10 * time.Millisecond}
	t.Cleanup(func() { connectTries = was })
	settle := func() {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			busy := false
			service.connecting.Range(func(any, any) bool { busy = true; return false })
			if !busy {
				return
			}
			if time.Now().After(end) {
				t.Fatal("still telling Brain")
			}
		}
	}

	service.PhoneConnected(map[string]string{"health": "Health"})
	settle()
	if openAsk(t, store); len(fw.sentCalls) != 0 {
		t.Fatal("another kind answered it")
	}
	// Brain cannot be reached: it stays asked.
	fw.sendErr = &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted}}
	service.PhoneConnected(map[string]string{"sms": "SMS"})
	settle()
	openAsk(t, store)
	fw.sendErr, fw.sentCalls = nil, nil
	for range 3 { // the phone says what is connected each time it connects
		service.PhoneConnected(map[string]string{"sms": "SMS"})
	}
	settle()
	service.PhoneConnected(map[string]string{"sms": "SMS"})
	settle()
	if len(fw.sentCalls) != 1 || !strings.HasSuffix(fw.sentCalls[0].text, "(ask a1)\nSMS is connected.") {
		t.Fatalf("sent %+v", fw.sentCalls)
	}
	if ask, _ := store.asks.Get("a1"); ask.State != asks.Answered {
		t.Fatalf("%+v", ask)
	}
}

func TestANoToAnOfferedKindIsKept(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	offers := &fakeOffers{may: []string{"sms", "photos"}}
	store.SetPhoneOffers(offers)
	brainSays(t, store, threadID, "m1", smsAsk)
	if _, err := service.DismissAsk("a1"); err != nil {
		t.Fatal(err)
	}
	// Said in Chat, Brain settles it.
	brainSays(t, store, threadID, "m2", strings.ReplaceAll(smsAsk, "sms", "photos"))
	brainSays(t, store, threadID, "m3", "```mewla-ask a2 settled\nNo\n```")
	brainSays(t, store, threadID, "m4", nemoAsk)
	if _, err := service.DismissAsk("a3"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(offers.refused, []string{"sms", "photos"}) || len(fw.sentCalls) != 0 {
		t.Fatalf("refused %v, sent %v", offers.refused, fw.sentCalls)
	}
}
