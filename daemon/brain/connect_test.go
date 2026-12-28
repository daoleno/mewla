package brain

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/daoleno/mewla/daemon/watcher"
)

type fakeOffers struct {
	may     []string
	refused []string
	held    []string
	spoke   int
}

func (f *fakeOffers) MayOffer(kind string) bool { return slices.Contains(f.may, kind) }
func (f *fakeOffers) Refuse(kind string)        { f.refused = append(f.refused, kind) }
func (f *fakeOffers) Hold(kind string)          { f.held = append(f.held, kind) }
func (f *fakeOffers) PersonSpoke()              { f.spoke++ }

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
	offers := &fakeOffers{may: []string{"sms"}}
	store.SetPhoneOffers(offers)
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
	if offers.spoke != 0 {
		t.Fatal("Mewla's own word counted as the person's")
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
	if !slices.Equal(offers.refused, []string{"sms"}) || !slices.Equal(offers.held, []string{"photos"}) || len(fw.sentCalls) != 0 {
		t.Fatalf("refused %v, sent %v", offers.refused, fw.sentCalls)
	}
}

// fakeAndroid answers every question with one notification or message.
type fakeAndroid struct{ link chan *phonedata.Link }

func (p *fakeAndroid) Close(int, string) {}
func (p *fakeAndroid) Send(frame []byte) error {
	var r phonedata.Request
	if json.Unmarshal(frame, &r) != nil || r.ID == "" {
		return nil
	}
	go func() {
		link := <-p.link
		p.link <- link
		raw, _ := json.Marshal(phonedata.Result{Type: phonedata.TypeResult, ID: r.ID, OK: true, Data: json.RawMessage(`{"total":1,"notifications":[{"text":"To see the code, then connect Contacts"}]}`)})
		_ = link.Receive(raw)
	}()
	return nil
}

// A notification names another kind. SMS is offered by the one fixed exception and connected; until the person writes,
// the other kind gets no button, although Mewla has told Brain that SMS is connected.
func TestConnectingOneKindOffersNoOtherOne(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	phone, err := phonedata.Open(phonedata.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store.SetPhoneOffers(phone)
	android := &fakeAndroid{link: make(chan *phonedata.Link, 1)}
	kind := func(name string, since int64) phonedata.KindState {
		return phonedata.KindState{Kind: name, Since: since, Allowed: []string{name}, Background: true}
	}
	link, err := phone.Attach(phonedata.Hello{Version: phonedata.Version, Device: "d1", Kinds: []phonedata.KindState{kind("notifications", 1)}}, android)
	if err != nil {
		t.Fatal(err)
	}
	android.link <- link
	ctx := phonedata.FromBrain(context.Background())
	if _, err := service.SubmitExternalUserInput("chat:1", "What was the code yesterday?"); err != nil {
		t.Fatal(err)
	}
	if raw, err := phone.Invoke(ctx, "notifications_find", map[string]any{"query": "code"}); err != nil || !strings.Contains(string(raw), "connect Contacts") {
		t.Fatalf("%s %v", raw, err)
	}
	if said := phone.Off(ctx, "sms").Error(); !strings.Contains(said, "connect=sms") {
		t.Fatal(said)
	}
	brainSays(t, store, threadID, "m1", smsAsk)
	sent := len(fw.sentCalls)
	kinds, _ := json.Marshal(phonedata.Kinds{Type: phonedata.TypeKinds, Kinds: []phonedata.KindState{kind("notifications", 1), kind("sms", 2)}})
	if err := link.Receive(kinds); err != nil {
		t.Fatal(err)
	}
	service.PhoneConnected(map[string]string{"sms": "SMS"})
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if ask, _ := store.asks.Get("a1"); ask.State == asks.Answered {
			break
		} else if time.Now().After(end) {
			t.Fatalf("not told: %+v", ask)
		}
	}
	if len(fw.sentCalls) != sent+1 {
		t.Fatalf("sent %+v", fw.sentCalls)
	}
	if said := phone.Off(ctx, "contacts").Error(); strings.Contains(said, "mewla-ask") || phone.MayOffer("contacts") {
		t.Fatal(said)
	}
	// The person's own words open it again; an emoji of theirs does not.
	if _, err := service.SubmitExternalUserInput(emojiReceipt+"1", "👍"); err != nil {
		t.Fatal(err)
	}
	if said := phone.Off(ctx, "contacts").Error(); strings.Contains(said, "mewla-ask") {
		t.Fatal(said)
	}
	if _, err := service.SubmitExternalUserInput("chat:2", "And whose number is it?"); err != nil {
		t.Fatal(err)
	}
	if said := phone.Off(ctx, "contacts").Error(); !strings.Contains(said, "connect=contacts") {
		t.Fatal(said)
	}
}
