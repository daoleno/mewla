package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/agentstep"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// oneScreen is a Worker's display with a page half grey, or nothing once gone.
type oneScreen struct {
	Displays
	mu   sync.Mutex
	gone bool
}

func (o *oneScreen) Capability() error { return nil }
func (o *oneScreen) List() []vdisplay.Info {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.gone {
		return nil
	}
	return []vdisplay.Info{{ID: "mh-1", Browser: 1, Width: 64, Height: 40}}
}
func (o *oneScreen) View(string) (*vdisplay.Viewer, error) {
	return nil, errors.New("no view of it")
}

func (o *oneScreen) Glance(string) (*vdisplay.Viewer, error) {
	return &vdisplay.Viewer{
		Next: vdisplay.Pictures(func([]byte) ([]byte, int, int) {
			pix := make([]byte, 64*40*4)
			for i := range pix[:64*20*4] {
				pix[i] = 128
			}
			return pix, 64, 40
		}, make(chan struct{})),
		Close: func() {},
	}, nil
}

func TestDisplayPictureForTheChat(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	screen := &oneScreen{}
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetDisplays(screen)
	book := stills.New(t.TempDir(), screen)
	s.SetStills(book)
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	get := func(path string, signed bool, into any) int {
		t.Helper()
		req, _ := http.NewRequest("GET", h.URL+path, nil)
		if signed {
			req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, "mewla-display"))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if into != nil && resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode
	}
	if code := get("/display/picture?worker=mh-1", false, nil); code == http.StatusOK {
		t.Fatal("a picture was served to nobody known")
	}
	var picture struct {
		Seq           int64
		At            int64
		Width, Height int
		WebP          []byte
	}
	if code := get("/display/picture?worker=mh-1", true, &picture); code != http.StatusOK || picture.Width != 64 || picture.Height != 40 || picture.Seq == 0 || len(picture.WebP) == 0 {
		t.Fatalf("%d %+v", code, picture)
	}
	for path, want := range map[string]int{
		"/display/picture?worker=mh-1&fit=390x760@3": http.StatusOK,
		"/display/picture":                           http.StatusBadRequest,
		"/display/picture?worker=mh-1&after=x":       http.StatusBadRequest,
		"/display/picture?worker=mh-2":               http.StatusNotFound,
		"/display/picture?worker=mh-1&before=1000":   http.StatusNotFound,
	} {
		if code := get(path, true, nil); code != want {
			t.Errorf("%s answered %d, want %d", path, code, want)
		}
	}
	// The phone says its shape once; the computer keeps it for pages nobody watches.
	for body, want := range map[string]int{
		`{"action":"view","fit":"412x800@2.6"}`: http.StatusOK,
		`{"action":"view","fit":"wide"}`:        http.StatusBadRequest,
	} {
		req, _ := http.NewRequest("POST", h.URL+"/display", strings.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, "mewla-display"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s answered %d, want %d", body, resp.StatusCode, want)
		}
	}
	// The list says what the agent does and whose screens have pictures.
	book.Began("mh-1", agentstep.Step{Do: "click", What: "Sign in"})
	var list struct {
		Displays []vdisplay.Info
		Pictures bool
		Kept     []stills.Span
	}
	if code := get("/display", true, &list); code != http.StatusOK || !list.Pictures || list.Kept == nil || len(list.Displays) != 1 || list.Displays[0].Step == nil || list.Displays[0].Step.What != "Sign in" {
		t.Fatalf("%d %+v", code, list)
	}
}
