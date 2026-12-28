package brain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A message about a card of the feed reaches Brain with the card; the person's
// bubble shows what they wrote, with the card's headline beside it.
func TestAMessageAboutAFeedCardShowsAsWritten(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	const words, body = "Is it out here too?", "The person asks about this card…\n<mewla_feed_card>\nKettle 4 is out\n</mewla_feed_card>\nIs it out here too?"
	scope := "brain-thread:" + threadID
	about := WorkInput{CardID: "fc-1", CardTitle: "Kettle 4 is out", Text: words}
	prepared, created, err := service.PrepareHostWorkInput("brain-host:@user-action", "chat-1", body, scope, about)
	if err != nil || !created {
		t.Fatalf("prepare: created=%v err=%v", created, err)
	}
	if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, "chat-1"); err != nil {
		t.Fatal(err)
	}
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatal(err)
	}
	rows := brainChatUserRows(t, service, threadID)
	if len(rows) != 1 || rows[0].body != words || rows[0].cardID != "fc-1" || rows[0].title != "Kettle 4 is out" || rows[0].workID != "" {
		t.Fatalf("user rows = %+v", rows)
	}
	// It is the person's own message, for whoever asks what they wrote.
	wrote, err := store.PersonsWords(time.Time{})
	if err != nil || len(wrote) != 1 || !strings.HasSuffix(wrote[0].Text, words) {
		t.Fatalf("%+v %v", wrote, err)
	}
}

// The judge of Works reads what the person wrote about a card, all of it, and
// nothing of the card: its words came from the web.
func TestTheJudgeReadsThePersonsWordsAboutAFeedCard(t *testing.T) {
	const words = "Can one buy it here?"
	body := "The person asks about this card of their feed." + FeedCardOpen + "WEBWORDS headline\n" + strings.Repeat("Words made from a web page. ", 12) + FeedCardClose + words
	raw, err := json.Marshal(map[string]string{"kind": "user_message", "body": body, "created_at": "2030-03-05T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if message, ok := personMessageOf(raw); !ok || message.Text != words {
		t.Errorf("%v %q", ok, message.Text)
	}
}
