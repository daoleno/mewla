package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/screen"
)

type fakeQuickScreen struct {
	on      bool
	stopped int
	asked   []string
	glance  screen.Glance
	err     error
	acting  *QuickScreenActing
}

func (f *fakeQuickScreen) Enabled() bool { return f.on }
func (f *fakeQuickScreen) SetEnabled(on bool) (bool, error) {
	f.on = on
	return on, nil
}
func (f *fakeQuickScreen) Read(context.Context) (screen.Glance, error) { return f.glance, f.err }
func (f *fakeQuickScreen) Acting() *QuickScreenActing                  { return f.acting }
func (f *fakeQuickScreen) Stop()                                       { f.stopped++ }
func (f *fakeQuickScreen) Asked(worker, text string)                   { f.asked = append(f.asked, worker+": "+text) }

func TestQuickScreenSwitchStopAndRead(t *testing.T) {
	manager, privateKey, deviceID := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	srv.uploadStore.Dir = t.TempDir()
	srv.uploadDir = srv.uploadStore.Dir
	header := func(purpose string) string {
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		signature := ed25519.Sign(privateKey, auth.BuildSignaturePayload(purpose, manager.DaemonID(), deviceID, timestamp, hex.EncodeToString(nonce)))
		return auth.AuthorizationHeaderPrefix + "v1:" + deviceID + ":" + manager.DaemonID() + ":" + timestamp + ":" + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(signature)
	}
	bodyPurpose := func(prefix string, body []byte) string {
		sum := sha256.Sum256(body)
		return prefix + ":sha256=" + hex.EncodeToString(sum[:])
	}
	do := func(method, path, purpose, remote, host string, body []byte) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.RemoteAddr, request.Host = remote, host
		request.Header.Set("Authorization", header(purpose))
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, request)
		return response
	}
	const local, localHost = "127.0.0.1:50000", "127.0.0.1:7777"
	read := func(remote, host string) *httptest.ResponseRecorder {
		return do(http.MethodPost, "/quick-screen/read", bodyPurpose("mewla-quick-screen:POST:/quick-screen/read", nil), remote, host, nil)
	}

	// Not a Mac: no switch to show.
	if code := do(http.MethodGet, "/quick-screen", "mewla-quick-screen:GET:/quick-screen", local, localHost, nil).Code; code != http.StatusNotFound {
		t.Fatalf("without Screen in Quick Chat: %d", code)
	}
	quick := &fakeQuickScreen{glance: screen.Glance{App: "Safari", Window: "Rotating keys", URL: "https://docs.example.dev", Text: "Create the second key first."}}
	srv.SetQuickScreen(quick)

	// Off by default: nothing is read.
	if code := read(local, localHost).Code; code != http.StatusConflict {
		t.Fatalf("read while off: %d", code)
	}
	on := []byte(`{"enabled":true}`)
	if r := do(http.MethodPost, "/quick-screen", bodyPurpose("mewla-quick-screen:POST:/quick-screen", on), local, localHost, on); r.Code != http.StatusOK || !quick.on {
		t.Fatalf("turn on: %d %s", r.Code, r.Body)
	}

	// Only this computer's own app reads its screen: not a phone, not through a tunnel.
	if code := read("192.168.1.20:50000", "192.168.1.5:7777").Code; code != http.StatusForbidden {
		t.Fatalf("a phone on the LAN read the screen: %d", code)
	}
	if code := read(local, "mac.example.dev").Code; code != http.StatusForbidden {
		t.Fatalf("a tunnel to loopback read the screen: %d", code)
	}

	r := read(local, localHost)
	if r.Code != http.StatusOK {
		t.Fatalf("read: %d %s", r.Code, r.Body)
	}
	var got quickScreenRead
	if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.App != "Safari" || got.Window != "Rotating keys" || len(got.Attachments) != 1 {
		t.Fatalf("read = %+v", got)
	}
	file := got.Attachments[0]
	if file.Name != "Screen — Safari.md" || file.ContentType != "text/markdown" {
		t.Fatalf("attachment = %+v", file)
	}
	data, err := os.ReadFile(file.Path)
	if err != nil || !strings.Contains(string(data), "Create the second key first.") {
		t.Fatalf("the file Brain gets: %v %q", err, data)
	}
	if _, err := srv.uploadStore.Confine(file); err != nil {
		t.Fatalf("not a file a message may carry: %v", err)
	}

	// Dropped unsent (× or Quick Chat closed): the glance's file goes; another upload named in a drop stays.
	other, err := srv.uploadStore.Save(context.Background(), strings.NewReader("mine"), attachment.File{Name: "Screen — notes.md", ContentType: "text/markdown", Size: 4},
		attachment.Limits{FileBytes: 1 << 20, StoreBytes: 1 << 30, Retention: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	drop, _ := json.Marshal(map[string]any{"drop": []attachment.File{file, other}})
	if r := do(http.MethodPost, "/quick-screen", bodyPurpose("mewla-quick-screen:POST:/quick-screen", drop), local, localHost, drop); r.Code != http.StatusOK {
		t.Fatalf("drop: %d %s", r.Code, r.Body)
	}
	if _, err := os.Stat(file.Path); !os.IsNotExist(err) {
		t.Fatalf("the dropped glance is still on disk: %v", err)
	}
	if _, err := os.Stat(other.Path); err != nil {
		t.Fatalf("a drop removed an upload no glance made: %v", err)
	}

	// A thin window comes with its picture.
	quick.glance.Image = []byte("\x89PNG fake")
	if err := json.Unmarshal(read(local, localHost).Body.Bytes(), &got); err != nil || len(got.Attachments) != 2 || got.Attachments[1].ContentType != "image/png" {
		t.Fatalf("thin window: %+v %v", got, err)
	}
	// Only Mewla in front: nothing, and no error.
	quick.err = screen.ErrGlanceNothing
	if err := json.Unmarshal(read(local, localHost).Body.Bytes(), &got); err != nil || !got.Nothing || len(got.Attachments) != 0 {
		t.Fatalf("nothing in front: %+v %v", got, err)
	}

	// Brain on the screen, and the person's Stop.
	quick.acting = &QuickScreenActing{Since: time.Now()}
	var state quickScreenState
	_ = json.Unmarshal(do(http.MethodGet, "/quick-screen", "mewla-quick-screen:GET:/quick-screen", local, localHost, nil).Body.Bytes(), &state)
	if !state.Enabled || state.Acting == nil {
		t.Fatalf("state = %+v", state)
	}
	stop := []byte(`{"stop":true}`)
	if r := do(http.MethodPost, "/quick-screen", bodyPurpose("mewla-quick-screen:POST:/quick-screen", stop), "192.168.1.20:50000", "192.168.1.5:7777", stop); r.Code != http.StatusOK || quick.stopped != 1 {
		t.Fatalf("Stop (from any paired device): %d stopped=%d", r.Code, quick.stopped)
	}
	if r := do(http.MethodPost, "/quick-screen", bodyPurpose("mewla-quick-screen:POST:/quick-screen", []byte(`{}`)), local, localHost, stop); r.Code != http.StatusUnauthorized {
		t.Fatalf("body swapped under a signature: %d", r.Code)
	}
}

func TestQuickScreenUnsentReadingGoesAtTheNextStart(t *testing.T) {
	manager, privateKey, deviceID := sessionFileAuthFixture(t)
	dir := filepath.Join(t.TempDir(), "uploads")
	start := func() *Server {
		srv := New(manager, nil, nil, nil, nil, nil, nil)
		srv.uploadStore.Dir, srv.uploadDir = dir, dir
		srv.SetQuickScreen(&fakeQuickScreen{on: true, glance: screen.Glance{App: "Mail", Window: "Run failed", Text: "Some jobs were not successful"}})
		return srv
	}
	read := func(srv *Server) attachment.File {
		sum := sha256.Sum256(nil)
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		purpose := "mewla-quick-screen:POST:/quick-screen/read:sha256=" + hex.EncodeToString(sum[:])
		signature := ed25519.Sign(privateKey, auth.BuildSignaturePayload(purpose, manager.DaemonID(), deviceID, timestamp, hex.EncodeToString(nonce)))
		request := httptest.NewRequest(http.MethodPost, "/quick-screen/read", nil)
		request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:7777"
		request.Header.Set("Authorization", auth.AuthorizationHeaderPrefix+"v1:"+deviceID+":"+manager.DaemonID()+":"+timestamp+":"+hex.EncodeToString(nonce)+":"+hex.EncodeToString(signature))
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, request)
		var got quickScreenRead
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || len(got.Attachments) != 1 {
			t.Fatalf("read: %d %s", response.Code, response.Body)
		}
		return got.Attachments[0]
	}

	srv := start()
	sent, unsent := read(srv), read(srv)
	srv.glancesSent([]attachment.File{sent})

	// Mewla quit with Quick Chat open: the unsent reading is still on disk until the next start.
	start()
	if _, err := os.Stat(unsent.Path); !os.IsNotExist(err) {
		t.Fatalf("a reading left unsent survived a restart: %v", err)
	}
	if _, err := os.Stat(sent.Path); err != nil {
		t.Fatalf("a sent reading was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "quick-screen-unsent.json")); !os.IsNotExist(err) {
		t.Fatalf("the list of unsent readings stays after they went: %v", err)
	}
}
