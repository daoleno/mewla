package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/comics"
)

type fakeComics struct {
	setting comics.Setting
	made    []comics.Source
	deleted []string
}

func (f *fakeComics) Setting() comics.Setting { return f.setting }
func (f *fakeComics) Set(_ context.Context, on bool, pet string) error {
	f.setting = comics.Setting{Enabled: on, Pet: pet}
	return nil
}
func (f *fakeComics) SetPet(pet string) error { f.setting.Pet = pet; return nil }
func (f *fakeComics) Check(context.Context) string {
	return map[bool]string{true: "Connect Onlora in Extensions"}[f.setting.Enabled]
}
func (f *fakeComics) Left() string {
	return map[bool]string{false: "Onlora still allows comics"}[f.setting.Enabled]
}
func (f *fakeComics) Delete(id string) error {
	if f.deleted = append(f.deleted, id); id == "stuck" {
		return errors.New("This computer couldn’t delete it.")
	}
	return comics.ErrNotFound
}
func (f *fakeComics) Make(source comics.Source, _ string) (comics.View, error) {
	f.made = append(f.made, source)
	return comics.View{ID: "mc-1"}, nil
}
func (f *fakeComics) Next(string) (comics.View, error) { return comics.View{}, comics.ErrNotFound }
func (f *fakeComics) Change(string, int, string) (comics.View, error) {
	return comics.View{}, comics.ErrBusy
}
func (f *fakeComics) Undo(string, int) (comics.View, error)  { return comics.View{ID: "mc-1"}, nil }
func (f *fakeComics) Again(string, int) (comics.View, error) { return comics.View{ID: "mc-1"}, nil }
func (f *fakeComics) Draft(context.Context, string, int, bool) error {
	return errors.New("Friends is off.")
}

// Every comic request is signed over its body, the switch gates all of them,
// and a refusal is an answer in words, never a bare failure.
func TestComicsRequestsAreSignedAndGated(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	fake := &fakeComics{}
	s.SetComics(fake)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	request := func(method, purpose, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/comics", strings.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, purpose))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var view map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&view)
		return resp.StatusCode, view
	}
	post := func(body string) map[string]any {
		t.Helper()
		sum := sha256.Sum256([]byte(body))
		code, view := request(http.MethodPost, comicsPostPurpose+":sha256="+hex.EncodeToString(sum[:]), body)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", body, code, view)
		}
		return view
	}
	if code, view := request(http.MethodGet, comicsGetPurpose, ""); code != http.StatusOK || view["enabled"] != false || view["say"] != "Onlora still allows comics" {
		t.Fatalf("off until turned on: %d %v", code, view)
	}
	if view := post(`{"action":"make","text":"the box"}`); view["ok"] != false || len(fake.made) != 0 {
		t.Fatalf("made while off: %v", view)
	}
	// Deleting what is kept does not need the switch; one that is gone is deleted.
	if view := post(`{"action":"delete","id":"mc-1"}`); view["ok"] != true || len(fake.deleted) != 1 {
		t.Fatalf("delete: %v", view)
	}
	if view := post(`{"action":"delete","id":"stuck"}`); view["ok"] != false || view["error"] != "This computer couldn’t delete it." {
		t.Fatalf("delete: %v", view)
	}
	if view := post(`{"action":"set","enabled":true,"pet":"p13"}`); view["enabled"] != true || view["say"] != "Connect Onlora in Extensions" || fake.setting.Pet != "p13" {
		t.Fatalf("on: %v", view)
	}
	if view := post(`{"action":"pet","pet":"p05"}`); view["ok"] != true || fake.setting.Pet != "p05" {
		t.Fatalf("pet: %v", view)
	}
	if view := post(`{"action":"make","text":"the box","picture":"/a.png"}`); view["ok"] != true || view["id"] != "mc-1" || fake.made[0] != (comics.Source{Text: "the box", Picture: "/a.png"}) {
		t.Fatalf("made: %v %+v", view, fake.made)
	}
	for body, want := range map[string]string{
		`{"action":"next","id":"gone"}`:              "This comic is no longer on this computer.",
		`{"action":"change","id":"mc-1","text":"x"}`: comics.ErrBusy.Error(),
		`{"action":"friends","id":"mc-1","take":0}`:  "Friends is off.",
	} {
		if view := post(body); view["ok"] != false || view["error"] != want {
			t.Fatalf("%s: %v", body, view)
		}
	}
	sum := sha256.Sum256([]byte(`{"action":"undo","id":"mc-1"}`))
	if code, _ := request(http.MethodPost, comicsPostPurpose+":sha256="+hex.EncodeToString(sum[:]), `{"action":"next","id":"mc-1"}`); code != http.StatusUnauthorized {
		t.Fatalf("a body other than the signed one: %d", code)
	}
}
