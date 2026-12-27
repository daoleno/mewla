package push

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A withdraw shows nothing: a data-only push naming the notification to take
// back, waking an iOS app to do it.
func TestWithdrawWorkerSendsADataOnlyPush(t *testing.T) {
	client := New()
	client.SetRegistration("phone", "ExponentPushToken[x]", "ref")
	var sent map[string]any
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(request.Body)
		if err := json.Unmarshal(raw, &sent); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":{"status":"ok","id":"t"}}`))}, nil
	})
	if err := client.WithdrawWorker("mh-1"); err != nil {
		t.Fatal(err)
	}
	data, _ := sent["data"].(map[string]any)
	for _, shown := range []string{"title", "body", "sound", "channelId"} {
		if _, ok := sent[shown]; ok {
			t.Fatalf("a withdraw carries %s: %v", shown, sent)
		}
	}
	if sent["priority"] != "high" || sent["contentAvailable"] != true || data["mewla_withdraw"] != "worker:mh-1" || data["worker_id"] != "mh-1" {
		t.Fatalf("sent = %v", sent)
	}
	client.SetDevice("phone", "ios", true)
	if err := client.WithdrawWorker("mh-1"); err != nil {
		t.Fatal(err)
	}
	if sent["priority"] != "normal" {
		t.Fatalf("iOS priority = %v", sent["priority"])
	}
}

// What Brain told in Chat takes the item's alert off the phones, and their own
// alarm for it.
func TestWithdrawCalendarAlertNamesTheItem(t *testing.T) {
	client := New()
	client.SetRegistration("phone", "ExponentPushToken[x]", "ref")
	var sent struct {
		Title string            `json:"title"`
		Data  map[string]string `json:"data"`
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(request.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":{"status":"ok","id":"t"}}`))}, nil
	})
	if err := client.WithdrawCalendarAlert("item-1"); err != nil {
		t.Fatal(err)
	}
	if sent.Title != "" || sent.Data["mewla_withdraw"] != "calendar" || sent.Data["calendar_id"] != "item-1" || sent.Data["server_id"] != "ref" {
		t.Fatalf("sent = %+v", sent)
	}
}

// The blocked notification of a prompt is its sentence, shown whole.
func TestBlockedWorkerMessageShowsThePromptSentence(t *testing.T) {
	sentence := "Asks permission to run a command: " + strings.Repeat("check the thing ", 8) + "done."
	title, body := WorkerMessageText(KindWorkerBlocked, WorkerNotice{WorkerID: "w", Window: "Franklin", Summary: "Bash rm -rf x", Heading: "needs your OK", Sentence: sentence})
	if title != "Franklin needs your OK" || body != sentence {
		t.Fatalf("title=%q body=%q", title, body)
	}
}
