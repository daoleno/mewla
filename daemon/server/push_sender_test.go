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

// appBrainSnapshots serves srv to one paired app and returns what it hears of
// brain_snapshot: each wait gives the frames that came until it was quiet for
// within.
func appBrainSnapshots(t *testing.T, svc *brain.Service) (*Server, func(within time.Duration) []string) {
	t.Helper()
	authManager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pairing, _ := authManager.IssuePairingToken(time.Minute)
	publicKey, privateKey, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := authManager.EnrollDevice(pairing.Value, authManager.DaemonID(), authManager.PublicKeyHex(), "device-app", "phone", hex.EncodeToString(publicKey)); err != nil {
		t.Fatal(err)
	}
	srv := New(authManager, watcher.New(time.Second), nil, nil, nil, nil, svc)
	httpServer := httptest.NewServer(http.HandlerFunc(srv.handleWS))
	t.Cleanup(httpServer.Close)
	header := http.Header{}
	header.Set("Authorization", calendarAuthHeader(privateKey, authManager.DaemonID(), "device-app", "mewla-connect"))
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http"), header)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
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
	quiet := func(within time.Duration) []string {
		var heard []string
		for {
			select {
			case raw, ok := <-frames:
				if !ok {
					return heard
				}
				heard = append(heard, raw)
			case <-time.After(within):
				return heard
			}
		}
	}
	if opened := quiet(time.Second); len(opened) == 0 {
		t.Fatal("no brain_snapshot on connect")
	}
	return srv, quiet
}

// workMoved is when a brain_snapshot (the frame, or the projection) says the
// Work last moved: what an open Work page reads its slip by, and reads the
// Work's detail again when it changes.
func workMoved(t *testing.T, snapshot []byte, workID string) string {
	t.Helper()
	var frame struct {
		Brain       *brain.Snapshot `json:"brain"`
		OpenWork    json.RawMessage `json:"open_work"`
		CurrentWork json.RawMessage `json:"current_work"`
	}
	if err := json.Unmarshal(snapshot, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Brain != nil {
		inner, _ := json.Marshal(frame.Brain)
		return workMoved(t, inner, workID)
	}
	for _, list := range []json.RawMessage{frame.OpenWork, frame.CurrentWork} {
		var works []struct {
			WorkID    string `json:"work_id"`
			UpdatedAt string `json:"updated_at"`
		}
		_ = json.Unmarshal(list, &works)
		for _, work := range works {
			if work.WorkID == workID {
				return work.UpdatedAt
			}
		}
	}
	return ""
}

func projectedMoved(t *testing.T, svc *brain.Service, workID string) string {
	t.Helper()
	snapshot, err := svc.ProjectionSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(snapshot)
	return workMoved(t, raw, workID)
}

func workerReport(workID string, n int) brain.WorkEvent {
	return brain.WorkEvent{
		WorkID: workID, Kind: "worker_progress", DedupeKey: fmt.Sprintf("report-%d", n),
		Summary: fmt.Sprintf("Result %d", n), Phase: "reporting", Attention: "done",
	}
}

// A burst of Work changes (a Work created and its Worker's reports; a stalled
// loop finds up to 32 waiting) is one brain_snapshot to each app, not one per
// change (on the owner's Brain each is 135 KB), and that one is the burst's
// last state.
func TestBrainWorkBurstIsOneSnapshot(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := brain.NewService(store, nil, nil)
	srv, quiet := appBrainSnapshots(t, svc)

	// The changes wait while the loop is busy (here: not yet running).
	item, err := store.CreateWork(brain.Work{Title: "Burst", Objective: "One snapshot for many changes.", Status: brain.WorkOpen, CompletionPolicy: brain.CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	created := projectedMoved(t, svc, item.ID)
	const reports = 11
	for i := 1; i <= reports; i++ {
		if _, _, err := svc.AppendWorkEvent(workerReport(item.ID, i)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.broadcastEvents(ctx)

	heard := quiet(time.Second)
	if len(heard) != 1 {
		t.Fatalf("%d brain_snapshots for one burst of %d Work changes", len(heard), reports+1)
	}
	moved := workMoved(t, []byte(heard[0]), item.ID)
	if moved == "" || moved == created || moved != projectedMoved(t, svc, item.ID) {
		t.Fatalf("the snapshot is not the burst's last state: moved %q, created %q, now %q", moved, created, projectedMoved(t, svc, item.ID))
	}
}

// What the notification is about reaches the app while Expo still holds the
// push: a Worker's result, as the Work's slip moving (an open Work page reads
// the result again on it), within a second.
func TestWorkerResultReachesTheAppWhilePushStalls(t *testing.T) {
	ledger, turnID := ledgerNotificationServer(t, "agent-result")
	workID, ok := ledger.brain.TurnWorkID("agent-result", turnID)
	if !ok || workID == "" {
		t.Fatalf("no Work for the turn")
	}
	srv, quiet := appBrainSnapshots(t, ledger.brain)
	pusher := &stalledPusher{started: make(chan string, 1), release: make(chan struct{})}
	defer close(pusher.release)
	srv.pusher = pusher
	srv.pushes = newPushSender()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.pushes.run(ctx)
	go srv.broadcastEvents(ctx)

	blocked := notificationTransition("agent-result", "running", "blocked")
	blocked.TurnID = turnID
	srv.maybeNotifyForSessionEvent(blocked)
	select {
	case <-pusher.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the push never started")
	}
	before := projectedMoved(t, ledger.brain, workID)
	if _, _, err := ledger.brain.AppendWorkEvent(workerReport(workID, 1)); err != nil {
		t.Fatal(err)
	}
	now := projectedMoved(t, ledger.brain, workID)
	for _, raw := range quiet(time.Second) {
		if workMoved(t, []byte(raw), workID) == now && now != before {
			return
		}
	}
	t.Fatalf("no brain_snapshot with the Worker's result while the push was held (moved %q -> %q)", before, now)
}
