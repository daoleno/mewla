package friendsvc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// People whose computer is on the near host's relay read pictures there, with
// the pictures' own address beside it, and only while the host answers.
func TestPicturesNearTheRelayAreHandedOutWhileTheyAnswer(t *testing.T) {
	h := newHarness(t)
	alice, bob := h.enabled("alice"), h.enabled("bob")
	account := h.accounts.accounts[alice.manager.PublicKeyHex()]
	account.Relay = "hk"
	h.accounts.accounts[alice.manager.PublicKeyHex()] = account
	account = h.accounts.accounts[bob.manager.PublicKeyHex()]
	account.Relay = "main"
	h.accounts.accounts[bob.manager.PublicKeyHex()] = account

	var broken atomic.Bool
	near := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() || r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(near.Close)
	h.service.config.Near = &NearPictures{Relay: "hk", BaseURL: near.URL + "/"}

	alice.postWith("a photo", alice.uploadOK("image", "image/jpeg", photoBytes(t, 800, 400), 0, 0, "").ID)
	poster := alice.uploadOK("poster", "image/jpeg", photoBytes(t, 720, 720), 0, 0, "")
	alice.postWith("a clip", alice.uploadOK("video", "video/mp4", mp4Bytes(5), 720, 720, poster.ID).ID)

	own := func(reader *user) {
		t.Helper()
		for _, item := range reader.feedMedia() {
			if !strings.HasPrefix(item.URL, h.media.PublicURL) || item.Fallback != "" ||
				item.Poster != nil && (!strings.HasPrefix(item.Poster.URL, h.media.PublicURL) || item.Poster.Fallback != "") {
				t.Fatalf("media = %+v %+v, want only the pictures' own address", item, item.Poster)
			}
		}
	}
	own(alice) // not probed yet

	watch := func(probes int) {
		t.Helper()
		for range probes {
			if h.service.config.Near.probe(context.Background()) == broken.Load() {
				t.Fatal("the probe does not say what the host answers")
			}
		}
	}
	watch(1)
	h.service.config.Near.up.Store(true)
	own(bob)
	seen := 0
	for _, item := range alice.feedMedia() {
		if item.Kind == "video" {
			if !strings.HasPrefix(item.URL, h.media.PublicURL) || item.Fallback != "" {
				t.Fatalf("a video is read at %s", item.URL)
			}
			item.URL, item.Fallback = item.Poster.URL, item.Poster.Fallback
		}
		key, ok := strings.CutPrefix(item.URL, near.URL+"/")
		if !ok || item.Fallback != h.media.URL(key) {
			t.Fatalf("a picture is read at %s, else %s", item.URL, item.Fallback)
		}
		if status, _, _ := h.get(item.Fallback); status != http.StatusOK {
			t.Fatalf("the fallback answered %d", status)
		}
		seen++
	}
	if seen != 2 {
		t.Fatalf("%d pictures", seen)
	}
	broken.Store(true)
	watch(2)
	h.service.config.Near.up.Store(false)
	own(alice)
}

func TestTheNearHostIsHandedOutOnlyAfterItAnswered(t *testing.T) {
	var asked atomic.Int64
	near := &NearPictures{Relay: "hk"}
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	near.BaseURL = server.URL
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { near.Watch(ctx); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); !near.up.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never up")
		}
	}
	cancel()
	<-done
	if asked.Load() == 0 || !near.up.Load() {
		t.Fatal("stopping the service is not an outage of the near host")
	}
	server.Close()
	if near.probe(context.Background()) {
		t.Fatal("a host that is gone counts as up")
	}
}
