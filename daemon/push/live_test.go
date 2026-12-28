package push

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"testing"
)

func capture(t *testing.T, client *Client, reply string) *map[string]any {
	t.Helper()
	var sent map[string]any
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != expoPushURL {
			t.Fatalf("url = %s", request.URL)
		}
		body, _ := io.ReadAll(request.Body)
		sent = map[string]any{}
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatal(err)
		}
		return pushResponse(http.StatusOK, reply), nil
	})
	return &sent
}

func TestSendLiveIsDataOnlyHighPriorityAndStringly(t *testing.T) {
	client := New()
	client.SetRegistration("dev-1", "ExponentPushToken[abc]", "server-1")
	client.SetLiveCapable("dev-1", true)
	sent := capture(t, client, `{"data":{"status":"ok","id":"t1"}}`)

	err := client.SendLive(map[string]any{"payload": `{"kind":"running"}`, "epoch": "1000", "seq": 7})
	if err != nil {
		t.Fatal(err)
	}
	body := *sent
	for _, forbidden := range []string{"title", "body", "sound", "subtitle", "badge", "channelId"} {
		if _, ok := body[forbidden]; ok {
			t.Fatalf("a live push must be data-only, found %q", forbidden)
		}
	}
	if body["to"] != "ExponentPushToken[abc]" || body["priority"] != "high" || body["ttl"] != float64(120) {
		t.Fatalf("body = %v", body)
	}
	// iOS wakes the app for it; without content-available a data-only push never reaches a closed app.
	if body["contentAvailable"] != true {
		t.Fatalf("contentAvailable = %v, want true", body["contentAvailable"])
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %v", body["data"])
	}
	want := map[string]string{"mewla_live": "1", "server_ref": "server-1", "payload": `{"kind":"running"}`, "epoch": "1000", "seq": "7"}
	for key, value := range want {
		if data[key] != value {
			t.Fatalf("data[%q] = %v, want %q", key, data[key], value)
		}
	}
	for key, value := range data {
		if _, isString := value.(string); !isString {
			t.Fatalf("data[%q] is %T; FCM data values are strings", key, value)
		}
	}
}

func TestSendLiveIsGatedByTheDeviceCapability(t *testing.T) {
	client := New()
	calls := 0
	client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return pushResponse(http.StatusOK, `{"data":{"status":"ok"}}`), nil
	})
	if err := client.SendLive(map[string]any{"seq": "1"}); !errors.Is(err, ErrNoRegistration) {
		t.Fatalf("without a device: %v", err)
	}
	client.SetRegistration("dev-1", "tok", "server-1")
	if err := client.SendLive(map[string]any{"seq": "1"}); !errors.Is(err, ErrNotLiveCapable) {
		t.Fatalf("a device that never declared live state must get nothing: %v", err)
	}
	client.SetLiveCapable("dev-1", true)
	if err := client.SendLive(map[string]any{"seq": "1"}); err != nil {
		t.Fatal(err)
	}
	client.SetLiveCapable("dev-1", false) // re-registering without the flag turns it off
	if err := client.SendLive(map[string]any{"seq": "2"}); !errors.Is(err, ErrNotLiveCapable) {
		t.Fatalf("flag cleared: %v", err)
	}
	if calls != 1 {
		t.Fatalf("HTTP calls = %d, want 1", calls)
	}
}

func TestSendLiveDropsDeadTokenAndReportsCredentials(t *testing.T) {
	client := New()
	client.SetRegistration("dev-1", "tok", "server-1")
	client.SetLiveCapable("dev-1", true)
	capture(t, client, `{"data":{"status":"error","message":"gone","details":{"error":"DeviceNotRegistered"}}}`)
	if err := client.SendLive(map[string]any{"seq": "1"}); err == nil {
		t.Fatal("a rejected ticket is an error")
	}
	if client.HasToken() {
		t.Fatal("a dead token must be dropped")
	}

	client.SetRegistration("dev-1", "tok2", "server-1")
	capture(t, client, `{"data":{"status":"error","message":"no key","details":{"error":"InvalidCredentials"}}}`)
	if err := client.SendLive(map[string]any{"seq": "2"}); !errors.Is(err, ErrCredentials) {
		t.Fatalf("error = %v, want ErrCredentials", err)
	}
}

func TestSendLiveGoesOnlyToDevicesThatAskedAndSurvivesReRegistration(t *testing.T) {
	client := New()
	var tokens []string
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		var sent map[string]any
		_ = json.Unmarshal(body, &sent)
		tokens = append(tokens, sent["to"].(string))
		return pushResponse(http.StatusOK, `{"data":{"status":"ok"}}`), nil
	})
	client.SetRegistration("phone", "tok-phone", "s")
	client.SetRegistration("tablet", "tok-tablet", "s")
	client.SetLiveCapable("phone", true)
	// register_push reaches the live observer before the registration itself.
	client.SetRegistration("phone", "tok-phone", "s")
	if err := client.SendLive(map[string]any{"seq": "1"}); err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "tok-phone" {
		t.Fatalf("live went to %v, want only the phone", tokens)
	}
	client.ForgetDevice("phone")
	if err := client.SendLive(map[string]any{"seq": "2"}); !errors.Is(err, ErrNotLiveCapable) {
		t.Fatalf("a forgotten device keeps no live state: %v", err)
	}
}

func TestALiveRefreshGoesOnlyWhereTheCountsAreReadAndSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push.json")
	all := func(string) bool { return true }
	client := New()
	if err := client.Persist(path, all); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"plain", "read", "deaf"} {
		client.SetRegistration(id, "ExponentPushToken["+id+"]", "srv")
		client.SetLiveCapable(id, id != "deaf")
		client.SetLiveRefresh(id, id != "plain")
	}
	again := New()
	if err := again.Persist(path, all); err != nil {
		t.Fatal(err)
	}
	sent := capture(t, again, `{"data":{"status":"ok","id":"t1"}}`)
	if !again.LiveRefresh() || len(again.refreshTargets()) != 1 {
		t.Fatalf("targets = %d, want the one phone that shows live state and has a reader", len(again.refreshTargets()))
	}
	if err := again.SendLiveRefresh(map[string]any{"seq": 1}); err != nil {
		t.Fatal(err)
	}
	if to := (*sent)["to"]; to != "ExponentPushToken[read]" {
		t.Fatalf("to = %v", to)
	}
	again.SetLiveRefresh("read", false)
	if again.LiveRefresh() || !errors.Is(again.SendLiveRefresh(nil), ErrNotLiveCapable) {
		t.Fatal("taken back: nothing is said twice")
	}
}

func TestSendAskReachesOneDeviceAndSaysNothing(t *testing.T) {
	client := New()
	client.SetRegistration("dev-1", "ExponentPushToken[one]", "server-1")
	client.SetRegistration("dev-2", "ExponentPushToken[two]", "server-2")
	client.SetLiveCapable("dev-2", true)
	sent := capture(t, client, `{"data":{"status":"ok","id":"t1"}}`)
	// An app that takes no data-only pushes would never see it.
	if err := client.SendAsk("dev-1"); !errors.Is(err, ErrNotLiveCapable) {
		t.Fatalf("dev-1: %v", err)
	}
	if err := client.SendAsk("dev-2"); err != nil {
		t.Fatal(err)
	}
	body := *sent
	data, _ := body["data"].(map[string]any)
	if body["to"] != "ExponentPushToken[two]" || body["priority"] != "high" || len(data) != 2 || data["mewla_ask"] != "1" || data["server_ref"] != "server-2" {
		t.Fatalf("sent %v", body)
	}
}
