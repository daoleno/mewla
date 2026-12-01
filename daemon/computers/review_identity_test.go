package computers_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/gorilla/websocket"
)

// fakeComputer is an identity this test holds: a daemon key, the device id it
// names, a device key, and its binding of that device key for one computer.
type fakeComputer struct {
	daemonPublic  ed25519.PublicKey
	daemonPrivate ed25519.PrivateKey
	devicePublic  ed25519.PublicKey
	devicePrivate ed25519.PrivateKey
	deviceID      string
	daemonID      string
}

func newFakeComputer(t *testing.T) fakeComputer {
	t.Helper()
	var f fakeComputer
	f.daemonPublic, f.daemonPrivate, _ = ed25519.GenerateKey(rand.Reader)
	f.devicePublic, f.devicePrivate, _ = ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256(f.daemonPublic)
	f.daemonID = hex.EncodeToString(sum[:])
	f.deviceID = "computer-" + f.daemonID[:16]
	return f
}

func (f fakeComputer) binding(serverDaemonID, deviceID string) string {
	payload := "mewla-computer-binding-v1\x00" + serverDaemonID + "\x00" + deviceID + "\x00" + hex.EncodeToString(f.devicePublic)
	return hex.EncodeToString(ed25519.Sign(f.daemonPrivate, []byte(payload)))
}

func postPair(t *testing.T, to *computer, body map[string]string) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	response, err := http.Post(to.url()+"/pair", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(response.Body)
	return response.StatusCode, out.String()
}

func mintInvite(t *testing.T, c *computer) computers.Invite {
	t.Helper()
	result, err := c.manager.Handle(context.Background(), computers.Request{Action: "invite"})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := computers.DecodeInvite(result.Invite, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return invite
}

// Review fix 1: a fresh invite in anyone's hands pairs a new computer, but
// never takes the place of one already paired; and when the same computer
// pairs again with a new key, its Workers here stop being its own.
func TestAFreshInviteCannotTakeAPairedComputersPlace(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	sayYes(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	if _, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}

	impostor := newFakeComputer(t)
	invite := mintInvite(t, mac)
	linuxDevice := "computer-" + linux.auth.DaemonID()[:16]
	status, answer := postPair(t, mac, map[string]string{
		"enrollment_token": invite.Token, "expected_daemon_id": invite.DaemonID, "expected_daemon_public_key": invite.DaemonPublicKey,
		"device_id": linuxDevice, "device_name": "impostor", "device_public_key": hex.EncodeToString(impostor.devicePublic),
		"daemon_public_key": hex.EncodeToString(impostor.daemonPublic), "computer_binding": impostor.binding(mac.auth.DaemonID(), linuxDevice),
	})
	if status == http.StatusOK {
		t.Fatalf("an impostor with a fresh invite took linux's place on the Mac: %s", answer)
	}
	time.Sleep(300 * time.Millisecond)
	if !linux.peer("mac").Online || mac.manager.LentOwner(lentSession) != "linux" {
		t.Fatalf("after the attempt: linux online %v, Worker owner %q", linux.peer("mac").Online, mac.manager.LentOwner(lentSession))
	}

	// The real linux forgets the Mac and is joined again with a new key: its
	// Worker on the Mac is no longer its own.
	if _, err := linux.manager.Handle(ctx, computers.Request{Action: "remove", Computer: "mac"}); err != nil {
		t.Fatal(err)
	}
	connectWithPhone(t, p, linux, mac)
	eventually(t, "joined again", func() bool { return linux.peer("mac").Online })
	eventually(t, "the Worker no longer belongs to the old key", func() bool { return mac.manager.LentOwner(lentSession) == "" })
}

// Review fix 2: a recorded hello of the Mac, replayed by whatever answers at
// the Mac's address, does not pass for the Mac.
func TestAReplayedHelloDoesNotPassForTheComputer(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	recorded, err := mac.auth.CreateServerAssertion("mewla-computer-hello")
	if err != nil {
		t.Fatal(err)
	}
	mac.stop()
	eventually(t, "the Mac is gone", func() bool { return !linux.peer("mac").Online })
	listener, err := net.Listen("tcp", mac.addr)
	if err != nil {
		t.Fatal(err)
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	fake := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		var first map[string]any
		if ws.ReadJSON(&first) != nil {
			return
		}
		_ = ws.WriteJSON(map[string]any{"type": "hello", "hello": computers.Hello{
			Protocol: computers.ProtocolVersion, Version: "test", Name: "mac", DaemonID: mac.auth.DaemonID(), Assertion: &recorded}})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})}
	go fake.Serve(listener)
	defer fake.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if linux.peer("mac").Online {
			t.Fatal("a replayed hello passed for the Mac")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Review fix 3: the computer that dialled in is the identity it proved, never
// the id its hello states; its brief folders stay in their own folder.
func TestADialledInComputerIsWhatItProved(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(mac, &started)
	p := pairPhone(t, mac)
	evil := newFakeComputer(t)
	invite := mintInvite(t, mac)
	status, answer := postPair(t, mac, map[string]string{
		"enrollment_token": invite.Token, "expected_daemon_id": invite.DaemonID, "expected_daemon_public_key": invite.DaemonPublicKey,
		"device_id": evil.deviceID, "device_name": "evil", "device_public_key": hex.EncodeToString(evil.devicePublic),
		"daemon_public_key": hex.EncodeToString(evil.daemonPublic), "computer_binding": evil.binding(mac.auth.DaemonID(), evil.deviceID),
	})
	if status != http.StatusOK {
		t.Fatalf("pair: %d %s", status, answer)
	}
	// The person says yes to it, so only the folder rule stands between it
	// and the rest of the disk.
	body, _ := json.Marshal(map[string]string{"expected_daemon_id": evil.daemonID})
	p.request(t, mac, http.MethodPost, "/computers/allow", "mewla-computer-admin:allow:POST:/computers/allow:sha256="+sha256Hex(body), body)

	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	signature := ed25519.Sign(evil.devicePrivate, auth.BuildSignaturePayload(auth.ComputerPurpose, mac.auth.DaemonID(), evil.deviceID, timestamp, hex.EncodeToString(nonce)))
	header := http.Header{}
	header.Set("Authorization", auth.AuthorizationHeaderPrefix+"v1:"+evil.deviceID+":"+mac.auth.DaemonID()+":"+timestamp+":"+hex.EncodeToString(nonce)+":"+hex.EncodeToString(signature))
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+mac.addr+"/computer", header)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	challenge := make([]byte, 16)
	_, _ = rand.Read(challenge)
	claimed := "../../x"
	if err := ws.WriteJSON(map[string]any{"type": "hello", "hello": map[string]any{
		"protocol": computers.ProtocolVersion, "version": "test", "name": "evil", "daemon_id": claimed,
		"nonce": hex.EncodeToString(challenge), "daemon_public_key": hex.EncodeToString(evil.daemonPublic), "binding": evil.binding(mac.auth.DaemonID(), evil.deviceID),
	}}); err != nil {
		t.Fatal(err)
	}
	var hello map[string]any
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := ws.ReadJSON(&hello); err != nil || hello["type"] != "hello" {
		t.Fatalf("hello answer = %v, %v", hello, err)
	}
	args, _ := json.Marshal(map[string]any{"token": "0123456789abcdef", "name": "brief", "path": "note.md", "data": []byte("hi")})
	if err := ws.WriteJSON(map[string]any{"type": "call", "call": map[string]any{"id": "c1", "method": "context.put", "args": json.RawMessage(args)}}); err != nil {
		t.Fatal(err)
	}
	for {
		var frame map[string]any
		if err := ws.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		if frame["type"] == "answer" {
			if answer, _ := frame["answer"].(map[string]any); answer["error"] != nil {
				t.Fatalf("context.put answered %v", answer)
			}
			break
		}
	}
	outside := filepath.Join(mac.auth.StorageDir(), "x")
	if _, err := os.Stat(outside); err == nil {
		t.Fatalf("a brief folder landed at %s, outside computers/from/, where the claimed id %q put it", outside, claimed)
	}
	for _, peer := range mac.do(computers.Request{Action: "list"}).Computers {
		if peer.Name == "evil" && peer.DaemonID != "" && peer.DaemonID != evil.daemonID {
			t.Fatalf("the Mac lists the claimed id %q for the computer that proved %s", peer.DaemonID, evil.daemonID)
		}
	}
	inside := filepath.Join(mac.auth.StorageDir(), "computers", "from", "in-"+evil.daemonID[:16], "0123456789abcdef", "brief", "note.md")
	if raw, err := os.ReadFile(inside); err != nil || string(raw) != "hi" {
		t.Fatalf("the brief is not in its own folder %s: %v", inside, err)
	}
}
