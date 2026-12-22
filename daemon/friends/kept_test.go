package friends

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
)

// keptService answers /feed and records the connection and Authorization of
// every request; while silent, a request on a connection used before gets no
// answer, as on one whose other end is gone.
type keptService struct {
	mu     sync.Mutex
	seen   []string
	auth   []string
	silent bool
	gone   chan struct{}
}

func (k *keptService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	used := false
	for _, from := range k.seen {
		used = used || from == r.RemoteAddr
	}
	k.seen = append(k.seen, r.RemoteAddr)
	k.auth = append(k.auth, r.Header.Get("Authorization"))
	hang := k.silent && used
	k.mu.Unlock()
	if hang {
		<-k.gone
		return
	}
	_, _ = w.Write([]byte(`{}`))
}

func TestReadsShareAConnectionAndLeaveOneThatWentSilent(t *testing.T) {
	service := &keptService{gone: make(chan struct{})}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(service.gone) })
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := keptSilence
	keptSilence = 100 * time.Millisecond
	t.Cleanup(func() { keptSilence = before })
	// Every call of the daemon builds its own client; the connection outlives them.
	read := func(method string) {
		t.Helper()
		fresh := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
		client := &Client{BaseURL: server.URL + MountPrefix, Auth: manager, HTTP: fresh, Kept: keptClient(t.Name(), &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second})}
		if _, err := client.DoRaw(context.Background(), method, "/feed", nil); err != nil {
			t.Fatal(err)
		}
	}
	read("GET")
	read("GET")
	if service.seen[0] != service.seen[1] {
		t.Fatalf("two reads used two connections: %v", service.seen)
	}
	// A write is never sent twice, so it does not use a connection that may be dead.
	read("POST")
	if service.seen[2] == service.seen[0] {
		t.Fatal("a write went over the kept connection")
	}
	service.mu.Lock()
	service.silent = true
	service.mu.Unlock()
	started := time.Now()
	read("GET")
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("a silent connection held the read for %s", took)
	}
	if n := len(service.seen); n != 5 || service.seen[3] != service.seen[0] || service.seen[4] == service.seen[0] || service.auth[3] == service.auth[4] {
		t.Fatalf("after the silence: %d requests, connections %v, the retry signed anew: %v", n, service.seen, service.auth[3] != service.auth[4])
	}
}
