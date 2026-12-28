package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/gorilla/websocket"
)

func dialPhoneData(t *testing.T, srv *httptest.Server, authorization string) (*websocket.Conn, *http.Response) {
	t.Helper()
	header := http.Header{}
	if authorization != "" {
		header.Set("Authorization", authorization)
	}
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+phoneDataPath, header)
	if err != nil {
		return nil, resp
	}
	t.Cleanup(func() { conn.Close() })
	return conn, resp
}

func TestAPairedPhoneAnswersOverItsOwnSignedConnection(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	m, err := phonedata.Open(phonedata.Options{Dir: t.TempDir(), AnswerWait: 5 * time.Second, WakeWait: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetPhoneData(m)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	sign := func(purpose string) string { return calendarAuthHeader(priv, a.DaemonID(), device, purpose) }

	// Unsigned, and signed for Phone use's socket: neither opens this one.
	for _, authorization := range []string{"", sign("mewla-phone-device")} {
		if conn, resp := dialPhoneData(t, srv, authorization); conn != nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("opened with %q", authorization)
		}
	}
	conn, _ := dialPhoneData(t, srv, sign(phoneDataPurpose))
	if conn == nil {
		t.Fatal("not opened")
	}
	hello := phonedata.Hello{Type: phonedata.TypeHello, Version: phonedata.Version, Model: "Pixel 8", Kinds: []phonedata.KindState{{Kind: phonedata.KindHealth, Since: 1}}}
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	go func() {
		var r phonedata.Request
		// What the computer says of itself comes first.
		if conn.ReadJSON(&r) == nil && r.Type == phonedata.TypeComputer && conn.ReadJSON(&r) == nil {
			_ = conn.WriteJSON(phonedata.Result{Type: phonedata.TypeResult, ID: r.ID, OK: true, Data: json.RawMessage(`{"days":[]}`)})
		}
	}()
	for deadline := time.Now().Add(3 * time.Second); len(m.Connected()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the phone's hello did not arrive")
		}
	}
	if c := m.Connected()[0]; c.Device != device {
		t.Fatalf("connected as %q, want the authenticated %q", c.Device, device)
	}
	if out, err := m.Invoke(context.Background(), "health", nil); err != nil || !strings.Contains(string(out), `"phone":"Pixel 8"`) {
		t.Fatalf("%s %v", out, err)
	}
	// Unpairing the phone ends what it connected.
	if _, err := a.RevokeDevice(device); err != nil {
		t.Fatal(err)
	}
	if len(m.Connected()) != 0 {
		t.Fatal("an unpaired phone is still connected")
	}
}

func TestAPhoneDataConnectionMustSayHelloFirst(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	m, _ := phonedata.Open(phonedata.Options{Dir: t.TempDir()})
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetPhoneData(m)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	conn, _ := dialPhoneData(t, srv, calendarAuthHeader(priv, a.DaemonID(), device, phoneDataPurpose))
	_ = conn.WriteJSON(map[string]string{"type": "kinds"})
	_, _, err := conn.ReadMessage()
	if !websocket.IsCloseError(err, phonedata.CloseProtocol) {
		t.Fatalf("ended with %v", err)
	}
}
