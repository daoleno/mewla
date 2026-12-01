//go:build !windows

package computers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/computers"
)

// Re-review N3: the Mac's hello answers the computer that dialled it, not
// just the nonce. Studio, paired with the Mac and sitting at an address linux
// dials for the Mac, forwards linux's nonce in its own hello to the Mac and
// hands the Mac's answer back to linux: linux must not take studio for the Mac.
func TestARelayedHelloDoesNotPassForTheComputer(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	studio := newComputer(t, ctx, "studio")
	target, _ := url.Parse(mac.url())

	var mu sync.Mutex
	nonce := ""                              // linux's nonce, once it dialled
	answers := make(chan json.RawMessage, 4) // the Mac's hellos, answering that nonce for studio
	relayed := 0                             // answers the Mac gave studio over linux's nonce
	currentNonce := func() string { mu.Lock(); defer mu.Unlock(); return nonce }
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	// Studio's address for the Mac: the Mac itself, except that studio's
	// channel opens only once linux's nonce is known, and carries that nonce.
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/computer" {
			httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
			return
		}
		stolen := currentNonce()
		if stolen == "" {
			http.Error(w, "not yet", http.StatusBadGateway)
			return
		}
		header := http.Header{}
		header.Set("Authorization", r.Header.Get("Authorization"))
		upstream, _, err := websocket.DefaultDialer.Dial("ws://"+target.Host+"/computer", header)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		down, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer down.Close()
		var first map[string]json.RawMessage
		if down.ReadJSON(&first) != nil {
			return
		}
		var hello map[string]json.RawMessage
		_ = json.Unmarshal(first["hello"], &hello)
		hello["nonce"], _ = json.Marshal(stolen)
		first["hello"], _ = json.Marshal(hello)
		if upstream.WriteJSON(first) != nil {
			return
		}
		var reply map[string]json.RawMessage
		if upstream.ReadJSON(&reply) == nil && strings.Contains(string(reply["type"]), "hello") {
			mu.Lock()
			relayed++
			mu.Unlock()
			select {
			case answers <- reply["hello"]:
			default:
			}
		}
	}))
	defer relay.Close()

	// Linux's address for the Mac: studio's, which answers linux's hello with
	// the Mac's answer that studio obtained.
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/computer" {
			httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var first struct {
			Hello struct {
				Nonce string `json:"nonce"`
			} `json:"hello"`
		}
		if conn.ReadJSON(&first) != nil || first.Hello.Nonce == "" {
			return
		}
		mu.Lock()
		nonce = first.Hello.Nonce
		mu.Unlock()
		select {
		case answer := <-answers:
			_ = conn.WriteJSON(map[string]json.RawMessage{"type": json.RawMessage(`"hello"`), "hello": answer})
		case <-time.After(3 * time.Second):
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer impostor.Close()

	add := func(from *computer, address string) {
		t.Helper()
		invite := mac.do(computers.Request{Action: "invite"}).Invite
		if _, err := from.manager.Handle(ctx, computers.Request{Action: "add", Invite: invite, Name: "mac", URLs: []string{address}}); err != nil {
			t.Fatalf("%s add: %v", from.name, err)
		}
	}
	add(studio, relay.URL)
	add(linux, impostor.URL)

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if linux.peer("mac").Online {
			t.Fatal("linux took studio for the Mac: a relayed hello passed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if nonce == "" || relayed == 0 {
		t.Fatalf("the relay never ran: linux's nonce %q, the Mac's answers to studio %d", nonce, relayed)
	}
}
