package computers_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/gorilla/websocket"
)

// A film a Worker on another computer made plays and downloads through this
// one, whatever its size: it is read from there a piece at a time and never
// copied here. A page there shows, without the files beside it.
func TestAFilmOfAWorkerOnAnotherComputerStreams(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	letUse(t, p, linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online })

	const size = 60 << 20
	folder := t.TempDir()
	mark := []byte("THE-MIDDLE-OF-THE-FILM")
	film := filepath.Join(folder, "film.mp4")
	writeSparse := func() {
		file, err := os.Create(film)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.Write([]byte("\x00\x00\x00\x18ftypisom")); err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(size); err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteAt(mark, size/2); err != nil {
			t.Fatal(err)
		}
	}
	writeSparse()
	if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("<!doctype html><video src=film.mp4></video>"), 0o600); err != nil {
		t.Fatal(err)
	}

	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	spawned, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: folder, Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	// The run as linux records it, which its files open through.
	startedAt := time.Now().Add(-time.Minute).UnixMilli()
	runs, _ := json.Marshal(map[string]any{"runs": []map[string]any{{"worker_id": spawned.ID, "process_id": 7, "started_at_ms": startedAt, "cwd": folder}}})
	if err := os.WriteFile(filepath.Join(linux.auth.StorageDir(), "session-runs.json"), runs, 0o600); err != nil {
		t.Fatal(err)
	}

	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	signature := ed25519.Sign(p.key, auth.BuildSignaturePayload("mewla-connect", linux.auth.DaemonID(), p.id, timestamp, hex.EncodeToString(nonce)))
	header := http.Header{}
	header.Set("Authorization", auth.AuthorizationHeaderPrefix+"v1:"+p.id+":"+linux.auth.DaemonID()+":"+timestamp+":"+hex.EncodeToString(nonce)+":"+hex.EncodeToString(signature))
	ws, _, err := websocket.DefaultDialer.Dial("ws://"+linux.addr+"/ws", header)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	generationOf := func(name string) string {
		t.Helper()
		if err := ws.WriteJSON(map[string]any{"type": "session_file_metadata", "request_id": name, "worker_id": spawned.ID, "process_id": 7, "started_at": startedAt, "path": name}); err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			var message map[string]any
			if err := ws.ReadJSON(&message); err != nil {
				t.Fatalf("no metadata: %v", err)
			}
			if message["request_id"] == name {
				metadata, ok := message["metadata"].(map[string]any)
				if !ok || metadata["too_large"] != false {
					t.Fatalf("%s metadata = %v", name, message)
				}
				return metadata["generation"].(string)
			}
		}
	}
	signed := func(route, name, generation string) []byte {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"worker_id": spawned.ID, "process_id": 7, "started_at": startedAt, "path": name, "generation": generation})
		status, raw := p.request(t, linux, http.MethodPost, route, "mewla-session-file", body)
		if status != http.StatusOK {
			t.Fatalf("%s %s: status %d: %s", route, name, status, raw)
		}
		return raw
	}

	generation := generationOf("film.mp4")
	var capability struct {
		DeviceID    string `json:"device_id"`
		ExpiresAtMS int64  `json:"expires_at_ms"`
		GetSig      string `json:"get_signature"`
		HeadSig     string `json:"head_signature"`
	}
	_ = json.Unmarshal(signed("/session-file-capability", "film.mp4", generation), &capability)
	query := url.Values{"worker_id": {spawned.ID}, "process_id": {"7"}, "started_at": {strconv.FormatInt(startedAt, 10)}, "path": {"film.mp4"}, "generation": {generation},
		"file_cap_device": {capability.DeviceID}, "file_cap_expires": {strconv.FormatInt(capability.ExpiresAtMS, 10)}, "file_cap_get": {capability.GetSig}, "file_cap_head": {capability.HeadSig}}
	get := func(rangeHeader string) *http.Response {
		t.Helper()
		request, _ := http.NewRequest(http.MethodGet, linux.url()+"/session-file?"+query.Encode(), nil)
		if rangeHeader != "" {
			request.Header.Set("Range", rangeHeader)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	seek := get(fmt.Sprintf("bytes=%d-%d", size/2, size/2+len(mark)-1))
	got, _ := io.ReadAll(seek.Body)
	seek.Body.Close()
	if seek.StatusCode != http.StatusPartialContent || !bytes.Equal(got, mark) || seek.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("seek: status %d type %q body %q", seek.StatusCode, seek.Header.Get("Content-Type"), got)
	}
	local, err := os.ReadFile(film)
	if err != nil {
		t.Fatal(err)
	}
	whole := get("")
	sum := sha256.New()
	written, err := io.Copy(sum, whole.Body)
	whole.Body.Close()
	if want := sha256.Sum256(local); err != nil || written != size || !bytes.Equal(sum.Sum(nil), want[:]) {
		t.Fatalf("download: status %d, %d bytes, %v", whole.StatusCode, written, err)
	}
	// Nothing of the film was kept on this computer.
	_ = filepath.Walk(filepath.Join(linux.auth.StorageDir(), "computers", "files"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "film.mp4" {
			t.Fatalf("a copy of the film was kept: %s", path)
		}
		return nil
	})

	var grant struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(signed("/session-page-grant", "index.html", generationOf("index.html")), &grant)
	page := func(path string) (int, string) {
		t.Helper()
		response, err := http.Get(linux.url() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		return response.StatusCode, string(body)
	}
	if status, body := page(grant.Path); status != http.StatusOK || !strings.Contains(body, "<video src=film.mp4>") {
		t.Fatalf("page: status %d body %.200q", status, body)
	}
	beside := grant.Path[:strings.LastIndex(grant.Path, "/")+1] + "film.mp4"
	if status, body := page(beside); status != http.StatusForbidden || !strings.Contains(body, "on another computer") {
		t.Fatalf("beside the page: status %d body %.200q", status, body)
	}
}
