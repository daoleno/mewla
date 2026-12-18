package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

// stalledPusher is Expo on a network that answers nothing: a Worker push
// returns only when the test lets it.
type stalledPusher struct {
	recordingNotificationPusher
	started chan string
	release chan struct{}
}

func (p *stalledPusher) NotifyWorker(kind string, notice push.WorkerNotice) error {
	p.started <- notice.WorkerID
	<-p.release
	return p.recordingNotificationPusher.NotifyWorker(kind, notice)
}

// A Worker's push is an HTTP call that may take Expo's full 10 s per device
// (12-18: exp.host "unexpected EOF" and Client.Timeout on the owner's
// daemon). Made on the event loop it held every update behind it, the Work
// and Brain changes of the very Worker it was about included: the phone said
// so while the apps still showed the Worker running. The loop decides; the
// sender sends.
func TestWorkerPushLeavesTheEventLoopFree(t *testing.T) {
	srv, turnID := ledgerNotificationServer(t, "agent-slow")
	pusher := &stalledPusher{started: make(chan string, 1), release: make(chan struct{})}
	srv.pusher = pusher
	srv.pushes = newPushSender()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.pushes.run(ctx)

	event := notificationTransition("agent-slow", "running", "blocked")
	event.TurnID = turnID
	decided := make(chan struct{})
	go func() {
		srv.maybeNotifyForSessionEvent(event)
		close(decided)
	}()
	select {
	case worker := <-pusher.started:
		if worker != "agent-slow" {
			t.Fatalf("push for %q", worker)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the push never started")
	}
	select {
	case <-decided:
	case <-time.After(time.Second):
		close(pusher.release)
		t.Fatal("the event loop waited for Expo to answer")
	}
	close(pusher.release)
	deadline := time.Now().Add(5 * time.Second)
	for len(pusher.snapshot()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if calls := pusher.snapshot(); len(calls) != 1 || calls[0].kind != "blocked" || calls[0].workerID != "agent-slow" {
		t.Fatalf("pushes %#v", calls)
	}
}

// A full backlog gives a notification up at once, and a blocked or failed one
// given up is not remembered as told: the same question pushes again.
func TestPushBacklogNeverWaits(t *testing.T) {
	srv := &Server{pushes: &pushSender{queue: make(chan pushJob)}}
	var failure error
	done := make(chan struct{})
	go func() {
		srv.sendPush(func() error { return nil }, func(err error) { failure = err })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sendPush waited for room")
	}
	if failure != errPushBacklog {
		t.Fatalf("failure %v", failure)
	}
}

// A burst of Work changes (a Work created writes several; a stalled loop finds
// up to 32 waiting) is one brain_snapshot to each app, not one per change: on
// the owner's Brain each is 135 KB, and the app remade Brain for every one.
func TestBrainWorkBurstIsOneSnapshot(t *testing.T) {
	authManager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pairing, _ := authManager.IssuePairingToken(time.Minute)
	publicKey, privateKey, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := authManager.EnrollDevice(pairing.Value, authManager.DaemonID(), authManager.PublicKeyHex(), "device-burst", "phone", hex.EncodeToString(publicKey)); err != nil {
		t.Fatal(err)
	}
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(authManager, watcher.New(time.Second), nil, nil, nil, nil, brain.NewService(store, nil, nil))
	httpServer := httptest.NewServer(http.HandlerFunc(srv.handleWS))
	defer httpServer.Close()
	header := http.Header{}
	header.Set("Authorization", calendarAuthHeader(privateKey, authManager.DaemonID(), "device-burst", "mewla-connect"))
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http"), header)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	frames := make(chan string, 256)
	go func() {
		defer close(frames)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var frame struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &frame) == nil && frame.Type == "brain_snapshot" {
				frames <- string(raw)
			}
		}
	}()
	// The snapshot the connection opens with; then it is quiet.
	quiet := func(within time.Duration) (count int, last string) {
		for {
			select {
			case raw, ok := <-frames:
				if !ok {
					return count, last
				}
				count, last = count+1, raw
			case <-time.After(within):
				return count, last
			}
		}
	}
	if opened, _ := quiet(time.Second); opened == 0 {
		t.Fatal("no brain_snapshot on connect")
	}

	// The changes wait while the loop is busy (here: not yet running).
	item, err := store.CreateWork(brain.Work{Title: "Burst 0", Objective: "One snapshot for many changes.", Status: brain.WorkOpen, CompletionPolicy: brain.CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	const changes = 12
	for i := 1; i < changes; i++ {
		title := fmt.Sprintf("Burst %d", i)
		if _, err := store.UpdateWork(item.ID, brain.WorkUpdate{Title: &title}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.broadcastEvents(ctx)

	snapshots, last := quiet(time.Second)
	if snapshots != 1 {
		t.Fatalf("%d brain_snapshots for one burst of %d Work changes", snapshots, changes)
	}
	if !strings.Contains(last, item.ID) {
		t.Fatalf("the snapshot lacks the Work: %.300s", last)
	}
}
