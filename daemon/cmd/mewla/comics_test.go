package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/connections"
)

// Turning comics on is the person's yes to the two tools that draw them, on
// their Onlora account and on nothing else; turning them off takes those back.
func TestTheSwitchAllowsTheComicToolsAndNoOther(t *testing.T) {
	var asked []connections.Request
	tools := []connections.Match{{Name: "generate_image", Allowed: true}, {Name: "delete_project"}}
	handle := func(_ context.Context, q connections.Request) (connections.Response, error) {
		asked = append(asked, q)
		switch q.Action {
		case "list":
			return connections.Response{Accounts: []connections.Account{
				{ID: "gh", Integration: "github", Enabled: true, Status: "connected"},
				{ID: "off", Integration: "onlora", Enabled: false, Status: "connected"},
				{ID: "on", Integration: "onlora", Enabled: true, Status: "connected"},
			}}, nil
		case "describe":
			return connections.Response{Matches: tools}, nil
		case "updates":
			// Another tool changed at the same time: it waits for its own yes.
			tools = append(tools, connections.Match{Name: comics.Tools[0]}, connections.Match{Name: comics.Tools[1]}, connections.Match{Name: "publish_everything"})
			return connections.Response{}, nil
		case "policy":
			for i := range tools {
				if slices.Contains(q.Tools, tools[i].Name) {
					tools[i].Allowed = q.Allowed
				}
			}
			return connections.Response{}, nil
		}
		return connections.Response{}, errors.New("not asked for: " + q.Action)
	}
	maker := &comicMaker{stateDir: t.TempDir(), plugins: handle}
	if maker.Setting().Enabled {
		t.Fatal("on before anyone turned it on")
	}
	if err := maker.Set(t.Context(), true, "p13"); err != nil {
		t.Fatal(err)
	}
	if !maker.Ready(t.Context()) || maker.Setting() != (comics.Setting{Enabled: true, Pet: "p13"}) {
		t.Fatalf("not ready: %+v %+v", tools, maker.Setting())
	}
	for _, q := range asked {
		if strings.Contains(q.Action, "confirm") || strings.Contains(q.Action, "dismiss") || q.Action != "list" && q.ID != "on" {
			t.Fatalf("asked another account: %+v", q)
		}
		if q.Action == "policy" && (q.Tool != "" || !slices.Equal(q.Tools, comics.Tools) || q.Group != "") {
			t.Fatalf("changed more than the comic tools: %+v", q)
		}
	}
	if !tools[0].Allowed || tools[1].Allowed || tools[4].Allowed {
		t.Fatalf("another tool changed: %+v", tools)
	}
	if err := maker.Set(t.Context(), false, "p13"); err != nil {
		t.Fatal(err)
	}
	if maker.Ready(t.Context()) || !tools[0].Allowed {
		t.Fatalf("off left %+v", tools)
	}
}

// Without an account the switch still stands, and says it cannot draw.
func TestTheSwitchStandsWithoutAnAccount(t *testing.T) {
	maker := &comicMaker{stateDir: t.TempDir(), plugins: func(context.Context, connections.Request) (connections.Response, error) {
		return connections.Response{}, nil
	}}
	if err := maker.Set(t.Context(), true, ""); err != nil || !maker.Setting().Enabled || maker.Ready(t.Context()) {
		t.Fatalf("%v %+v", err, maker.Setting())
	}
}
