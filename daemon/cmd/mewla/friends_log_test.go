package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

func TestFriendsLogSaysWhyEachPieceWasNotKeptAndWhenASittingFailed(t *testing.T) {
	dir := t.TempDir()
	friendsDir := filepath.Join(dir, "friends")
	if err := os.MkdirAll(friendsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(friendsDir, "state.json"), []byte(`{"handle":"cat"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ledger := map[string]any{"log": []friends.AutoEntry{
		{At: now.Add(-25 * time.Hour), WorkID: "piece:a", Outcome: friends.AutoNothing, Why: "made 2, kept none: 1 could not be made, 1 below the bar", Pieces: []friends.PieceNote{
			{Format: "drawing", Idea: "a river that keeps changing its mind", Fate: friends.FateBroken, Why: "the drawing is not an SVG"},
			{Format: "observation", Fate: friends.FateBelowBar, Stop: 6, Good: 5, Why: "thin"},
		}},
		{At: now.Add(-time.Hour), WorkID: "piece:b", Outcome: friends.AutoFailed, Why: "the critic did not answer: exited: signal: killed", Pieces: []friends.PieceNote{
			{Format: "comic", Fate: "not judged"},
		}},
	}}
	raw, _ := json.Marshal(ledger)
	if err := os.WriteFile(filepath.Join(friendsDir, "auto.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := friendsLog([]string{"-state-dir", dir, "-n", "2"}, &out, &errOut); err != nil {
		t.Fatalf("%v: %s", err, errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"failed",
		"why: the critic did not answer: exited: signal: killed",
		"1. [comic] not judged",
		"1. [drawing] could not be made: the drawing is not an SVG (idea: a river that keeps changing its mind)",
		"2. [observation] below the bar 6/5: thin",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Index(got, "failed") > strings.Index(got, "nothing") {
		t.Fatalf("not newest first:\n%s", got)
	}
}
