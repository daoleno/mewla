package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/feed"
)

type fakeFeed struct {
	view feed.View
	did  []string
}

func (f *fakeFeed) View() (feed.View, error) { return f.view, nil }
func (f *fakeFeed) Set(on bool) error        { f.view.Enabled = on; return nil }
func (f *fakeFeed) SetHour(hour string, on bool) error {
	f.did = append(f.did, fmt.Sprintf("%s %v", hour, on))
	return nil
}
func (f *fakeFeed) Again() error            { return feed.ErrOff }
func (f *fakeFeed) Seen(round string) error { f.did = append(f.did, "seen "+round); return nil }
func (f *fakeFeed) Read(cards []string) error {
	f.did = append(f.did, "read "+strings.Join(cards, " "))
	return nil
}
func (f *fakeFeed) Did(card, what string) error { f.did = append(f.did, what+" "+card); return nil }
func (f *fakeFeed) Say(text, instead string) error {
	if text+instead != "" {
		f.did = append(f.did, text+" for "+instead)
		return nil
	}
	return errors.New("Say what the feed should do differently.")
}
func (f *fakeFeed) Discuss(card, message string) (string, string, bool) {
	for _, round := range f.view.Rounds {
		for _, c := range round.Cards {
			if c.ID == card {
				return feed.Card{Headline: c.Headline, Why: c.Why, URL: c.URL}.Discuss(message), c.Headline, true
			}
		}
	}
	return "", "", false
}

func TestFeedRequestsAreSignedAndAnswerWithTheFeed(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	request := func(method, purpose, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/feed", strings.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, purpose))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var view map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&view)
		return resp.StatusCode, view
	}
	signed := func(body string) string {
		sum := sha256.Sum256([]byte(body))
		return feedPostPurpose + ":sha256=" + hex.EncodeToString(sum[:])
	}
	if code, _ := request(http.MethodGet, feedGetPurpose, ""); code != http.StatusServiceUnavailable {
		t.Fatalf("no feed: %d", code)
	}
	fake := &fakeFeed{view: feed.View{Rounds: []feed.RoundView{}}}
	s.SetFeed(fake)
	if code, view := request(http.MethodGet, feedGetPurpose, ""); code != http.StatusOK || view["enabled"] != false || len(view["rounds"].([]any)) != 0 {
		t.Fatalf("off: %d %v", code, view)
	}
	fake.view.Cost = &feed.CostView{Last: 0.45, Days: 1.2}
	if _, view := request(http.MethodGet, feedGetPurpose, ""); view["cost"].(map[string]any)["last_usd"] != 0.45 || view["cost"].(map[string]any)["days30_usd"] != 1.2 {
		t.Errorf("the cost: %v", view["cost"])
	}
	if code, _ := request(http.MethodPost, signed(`{"action":"seen"}`), `{"action":"set","enabled":true}`); code == http.StatusOK || fake.view.Enabled {
		t.Fatalf("a body that was not signed: %d", code)
	}
	deeds := 0
	s.SetPersonHook(func() { deeds++ })
	for body, want := range map[string]string{
		`{"action":"set","enabled":true}`:                  "",
		`{"action":"seen","round":"r1"}`:                   "",
		`{"action":"read","cards":["fc-1","fc-2"]}`:        "",
		`{"action":"card","card":"fc-1","did":"save"}`:     "",
		`{"action":"unsay","at":"More tea"}`:               "",
		`{"action":"say","text":"Less tea","at":"No tea"}`: "",
		`{"action":"again"}`:                               feed.ErrOff.Error(),
		`{"action":"say","text":""}`:                       "Say what the feed should do differently.",
	} {
		code, view := request(http.MethodPost, signed(body), body)
		if said, _ := view["error"].(string); code != http.StatusOK || said != want || view["ok"] != (want == "") {
			t.Errorf("%s: %d %v", body, code, view)
		}
		// A tap is answered without the stream.
		tap := strings.Contains(body, `"seen"`) || strings.Contains(body, `"read"`) || strings.Contains(body, `"card"`)
		if _, whole := view["rounds"]; whole == tap {
			t.Errorf("%s: %v", body, view)
		}
	}
	if _, _ = request(http.MethodGet, feedGetPurpose, ""); deeds != 6 {
		t.Errorf("%d of them are the person's: a round is told as seen by an app left open, and read by one", deeds)
	}
	if !fake.view.Enabled || len(fake.did) != 5 || !slices.Contains(fake.did, "read fc-1 fc-2") || !slices.Contains(fake.did, "Less tea for No tea") {
		t.Errorf("%+v", fake)
	}
	for _, body := range []string{`{"action":"set"}`, `{"action":"dance"}`, `{}`} {
		if code, _ := request(http.MethodPost, signed(body), body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
}

// A message sent with a card reaches Brain with the card as outside text, once,
// and is kept as the person's words about that card. A card that is gone leaves
// the message as it was written.
func TestAMessageAboutAFeedCardReachesBrainWithTheCard(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const hostID, threadID = "brain-host:@feed", "thread-feed"
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	fw := &brainServiceTestWatcher{
		sessions:  map[string]*classifier.Worker{hostID: {ID: hostID, Hidden: true, State: classifier.StateRunning, PaneAlive: true}},
		turnStore: store,
	}
	delivered := make(chan string, 4)
	srv := &Server{
		brain: brain.NewService(store, fw, nil),
		feed: &fakeFeed{view: feed.View{Rounds: []feed.RoundView{{Cards: []feed.CardView{
			{ID: "fc-1", Headline: "Kettle 4 is out", Why: "You asked for a kettle.", URL: "https://example.com/kettle"},
		}}}}},
		sendInputWithReceiptOverride: func(_, text, _ string) error { delivered <- text; return nil },
	}
	phone := openThinProxyTestSocket(t, srv)
	for _, sent := range []struct{ id, card, headline string }{{"about", "fc-1", "Kettle 4 is out"}, {"gone", "fc-9", ""}} {
		if err := phone.WriteJSON(clientMessage{Type: "send_input", RequestID: sent.id, WorkerID: hostID, Text: "Is it loud?",
			FeedCardID: sent.card, ConversationScopeKey: "brain-thread:" + threadID}); err != nil {
			t.Fatal(err)
		}
		if response := readThinProxyResponse(t, phone, 5*time.Second); response.Type != "input_sent" {
			t.Fatalf("%s: %+v", sent.id, response)
		}
		got := <-delivered
		if framed := strings.Contains(got, "<mewla_feed_card>\nKettle 4 is out"); framed != (sent.headline != "") || !strings.HasSuffix(got, "Is it loud?\n") {
			t.Errorf("%s: Brain got %q", sent.id, got)
		}
		admission, found, err := store.BrainInputAdmission(sent.id, threadID)
		if err != nil || !found || admission.CardTitle != sent.headline || (admission.CardID != "") != (sent.headline != "") {
			t.Errorf("%s: kept %+v %v", sent.id, admission, err)
		}
	}
}
