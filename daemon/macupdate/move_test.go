package macupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The successor's designated requirement as the fake codesign reads one.
func withSuccessorTeam(t *testing.T, team string) {
	t.Helper()
	previous := successorRequirement
	successorRequirement = "team " + team
	t.Cleanup(func() { successorRequirement = previous })
}

func TestTheOldAppTakesItsSuccessorsManifestAndNoOther(t *testing.T) {
	r := newRelease(t, LegacyID, "0.4.71", "0.4.72", []byte("archive"))
	r.publish(SuccessorID, "0.4.72")
	client := &Client{HTTP: r.server.Client(), Config: r.config}
	if got, err := client.Latest(context.Background(), "0.4.71"); err != nil || got == nil || got.Version != "0.4.72" {
		t.Fatalf("the old app refused its successor's release: %+v, %v", got, err)
	}
	r.publish("com.example.other", "0.4.72")
	if _, err := client.Latest(context.Background(), "0.4.71"); err == nil {
		t.Fatal("another app's manifest was accepted")
	}
	// The successor itself has no successor: an old id's manifest is not its own.
	moved := newRelease(t, LegacyID, "0.4.72", "0.4.73", []byte("archive"))
	moved.config.ID = SuccessorID
	if _, err := (&Client{HTTP: moved.server.Client(), Config: moved.config}).Latest(context.Background(), "0.4.72"); err == nil {
		t.Fatal("the moved app went back to the old id")
	}
}

func TestTheOldAppStagesItsSuccessorSignedByMewlasOwnTeamOnly(t *testing.T) {
	withSuccessorTeam(t, "OWNTEAM")
	for name, tc := range map[string]struct {
		installed, next, signer string
		code                    string
	}{
		"the successor, own team":            {installed: LegacyID, next: SuccessorID, signer: "OWNTEAM"},
		"the successor, another team":        {installed: LegacyID, next: SuccessorID, signer: "TEAM1", code: "signature"},
		"the successor, ad hoc":              {installed: LegacyID, next: SuccessorID, signer: "adhoc", code: "signature"},
		"a successor of another app":         {installed: "com.example.cat", next: SuccessorID, signer: "OWNTEAM", code: "wrong_app"},
		"the old id once moved":              {installed: SuccessorID, next: LegacyID, signer: "TEAM1", code: "wrong_app"},
		"the moved app's own next, own team": {installed: SuccessorID, next: SuccessorID, signer: "OWNTEAM"},
	} {
		t.Run(name, func(t *testing.T) {
			apps := t.TempDir()
			bundle := filepath.Join(apps, "Mewla.app")
			installedSigner := "TEAM1"
			if tc.installed == SuccessorID {
				installedSigner = "OWNTEAM"
			}
			writeApp(t, bundle, appFiles(tc.installed, "0.4.71", installedSigner))
			mac := &fakeMac{}
			staged, err := Stage(bundle, zipApp(t, appFiles(tc.next, "0.4.72", tc.signer)), "0.4.72", mac.run)
			if tc.code == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if want := tc.installed != tc.next; Moves(bundle, staged, mac.run) != want {
					t.Fatalf("Moves = %v, want %v", !want, want)
				}
				return
			}
			if got := RefusalCode(err); got != tc.code {
				t.Fatalf("refused as %q (%v), want %q", got, err, tc.code)
			}
		})
	}
}

// A move hands launchd's job over once the installer has ended and, put back,
// takes the new app's jobs back before the previous app returns.
func TestGuardHandsAMoveOverAndTakesItBack(t *testing.T) {
	var order []string
	hooks := func(g *Guard, f *guardFixture) {
		g.Marker.Move = true
		g.HandOver = func() error { order = append(order, "hand over"); return nil }
		g.TakeBack = func() error {
			// The moved app is still in place when its jobs are taken back.
			if _, err := os.Stat(f.rollback); err != nil {
				t.Error("the previous app was put back before the moved one stopped")
			}
			order = append(order, "take back")
			return nil
		}
		g.Restart = func() error { order = append(order, "restart"); return nil }
	}

	f, guard := newGuardFixture(t)
	hooks(&guard, f)
	guard.Healthy = func() error { return nil }
	if outcome := guard.Run(context.Background()); !outcome.Adopted || strings.Join(order, ",") != "hand over" {
		t.Fatalf("answered: %+v, %v", outcome, order)
	}

	order = nil
	f, guard = newGuardFixture(t)
	hooks(&guard, f)
	guard.Healthy = func() error { return errors.New("connection refused") }
	if outcome := guard.Run(context.Background()); outcome.Adopted || strings.Join(order, ",") != "hand over,take back,restart" {
		t.Fatalf("never answered: %+v, %v", outcome, order)
	}

	// An update of the same app never touches launchd's jobs.
	order = nil
	f, guard = newGuardFixture(t)
	hooks(&guard, f)
	guard.Marker.Move = false
	guard.Healthy = func() error { return errors.New("connection refused") }
	if guard.Run(context.Background()); strings.Join(order, ",") != "restart" {
		t.Fatalf("same app: %v", order)
	}
}
