package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

func TestDisplayListStopAndViewer(t *testing.T) {
	requireVideo(t)
	if err := vdisplay.Capability(); err != nil {
		t.Skip(err)
	}
	a, priv, device := sessionFileAuthFixture(t)
	service := vdisplay.NewService("")
	defer service.Close()
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetDisplays(service)
	s.SetScreenLoopbackOnly(true)
	h := serveViewers(t, s.Handler())
	defer s.shutdownAuthenticatedClients()
	auth := func(purpose string) string { return calendarAuthHeader(priv, a.DaemonID(), device, purpose) }

	get, _ := http.NewRequest("GET", h.URL+"/display", nil)
	if resp, err := http.DefaultClient.Do(get); err != nil || resp.StatusCode == 200 {
		t.Fatalf("an unauthenticated list was served: %v", err)
	}
	if _, err := service.Act(context.Background(), "w1", vdisplay.Action{Action: "open", Command: []string{"xmessage", "-center", "hello"}}); err != nil {
		t.Fatal(err)
	}
	get, _ = http.NewRequest("GET", h.URL+"/display", nil)
	get.Header.Set("Authorization", auth("mewla-display"))
	resp, err := http.DefaultClient.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Displays  []vdisplay.Info `json:"displays"`
		Available bool            `json:"available"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listed)
	resp.Body.Close()
	if len(listed.Displays) != 1 || listed.Displays[0].ID != "w1" || !listed.Available {
		t.Fatalf("listed = %+v", listed)
	}

	// A viewer's click reaches the display and is told to the agent as a count.
	v := dialVideoViewer(t, "ws"+strings.TrimPrefix(h.URL, "http")+"/display/viewer?worker=w1", viewerIdentity(priv, a, device))
	v.next("ready")
	v.picture()
	v.send([]byte{5, 1, 0, 40, 0, 40})       // click
	v.send([]byte{4, 1, 0, 0, 0, 0, 0, 'q'}) // one key
	v.send([]byte{5, 0, 0, 40, 0, 40})       // release
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := service.Act(context.Background(), "w1", vdisplay.Action{Action: "screenshot"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(r.Text, "1 click") && strings.Contains(r.Text, "1 character typed (not shown to you)") {
			if strings.Contains(r.Text, "q") && strings.Contains(r.Text, "typed q") {
				t.Fatal("content leaked")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent was never told: %q", r.Text)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// A fit for a display with no browser window on it is answered: nothing to lay out.
	v.sendJSON(map[string]any{"type": "fit", "width": 412, "height": 760, "dpr": 2.625})
	var reflow struct {
		On bool `json:"on"`
	}
	if raw := v.next("reflow"); json.Unmarshal(raw, &reflow) != nil || reflow.On {
		t.Fatalf("reflow = %s", raw)
	}

	// The agent's pointer reaches whoever watches its page, no one else's, and only as a place on the page.
	s.AgentPointed("w2", "press", 0.1, 0.1)
	s.AgentPointed("w1", "press", 1.5, 0.1)
	s.AgentPointed("w1", "press", 0.5, 0.25)
	var point struct {
		Act  string `json:"act"`
		X, Y float64
	}
	if raw := v.next("pointer"); json.Unmarshal(raw, &point) != nil || point.Act != "press" || point.X != 0.5 || point.Y != 0.25 {
		t.Fatalf("pointer = %s", raw)
	}

	s.AgentField("w1", true)
	var field struct{ On bool }
	if raw := v.next("field"); json.Unmarshal(raw, &field) != nil || !field.On {
		t.Fatalf("field = %s", raw)
	}

	// Stop from the HTTP side holds the agent off.
	post := func(body string) int {
		req, _ := http.NewRequest("POST", h.URL+"/display", strings.NewReader(body))
		req.Header.Set("Authorization", auth("mewla-display"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	if status := post(`{"action":"delete","worker":"w1"}`); status != 400 {
		t.Fatalf("an unknown action was accepted: %d", status)
	}
	if status := post(`{"action":"halt","worker":"w1"}`); status != 200 {
		t.Fatalf("halt = %d", status)
	}
	if _, err := service.Act(context.Background(), "w1", vdisplay.Action{Action: "screenshot"}); err == nil || !strings.Contains(err.Error(), "stopped you") {
		t.Fatalf("err = %v", err)
	}
}

// A revoked device loses its view of an agent's display within seconds,
// though it sends nothing on the socket (trust is checked on the display
// viewer too, not only on the computer's own screen).
func TestARevokedDisplayViewerIsCutOff(t *testing.T) {
	requireVideo(t)
	if err := vdisplay.Capability(); err != nil {
		t.Skip(err)
	}
	a, priv, device := sessionFileAuthFixture(t)
	service := vdisplay.NewService("")
	defer service.Close()
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetDisplays(service)
	s.SetScreenLoopbackOnly(true)
	h := serveViewers(t, s.Handler())
	defer s.shutdownAuthenticatedClients()
	if _, err := service.Act(context.Background(), "w1", vdisplay.Action{Action: "open", Command: []string{"xmessage", "-center", "hello"}}); err != nil {
		t.Fatal(err)
	}
	v := dialVideoViewer(t, "ws"+strings.TrimPrefix(h.URL, "http")+"/display/viewer?worker=w1", viewerIdentity(priv, a, device))
	v.next("ready")
	v.picture()
	if _, err := a.RevokeDevice(device); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = v.closedWith()
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("cut off after %v", took)
	}
}
