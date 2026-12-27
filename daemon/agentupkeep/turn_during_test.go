//go:build !windows

package agentupkeep

import (
	"context"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// A turn that begins while OpenCode is replaced is not cut: its service stays,
// and so does the version that goes with it, until the end of the turn.
func TestATurnThatBeginsDuringTheInstallRunsToItsEnd(t *testing.T) {
	for name, began := range map[string]hold{"a turn": turn, "a screen the new one does not go on beside": open} {
		t.Run(name, func(t *testing.T) {
			k, program, _ := opencodeHome(t)
			told, service, held, once := 0, "2.0.32", free, false
			k.opts.Updated = func() { told++ }
			k.outside = func(agentcopy.Copy, bool, string) hold { return held }
			k.stale = func(version string) bool { return newer(version, service) }
			k.align = func(_ context.Context, _ agentcopy.Copy, version string, _ []string) error {
				if held != free {
					t.Error("the service is restarted under it")
				}
				if !k.Installing() {
					t.Error("the service is restarted while Sessions may start")
				}
				service = version
				return nil
			}
			asks := k.version
			k.version = func(ctx context.Context, path string, env []string) (string, error) {
				version, err := asks(ctx, path, env)
				if path == program && version == "2.6.7" && !once {
					held, once = began, true // just as the file is in place
				}
				return version, err
			}
			k.Pass(context.Background())
			if got := k.status(); !got.Waiting || got.Open != (began == open) || got.Version != "2.0.32" || got.Reason != "" || saysNow(program) != "2.0.32" || service != "2.0.32" || told != 0 {
				t.Fatalf("the page shows %+v, now %s, its service on %s", got, saysNow(program), service)
			}
			if k.due() {
				t.Fatal("due while it goes on")
			}
			held = free
			if !k.due() {
				t.Fatal("not due at the end of it")
			}
			k.Pass(context.Background())
			if got := k.status(); got != (Status{ID: "opencode", Version: "2.6.7"}) || service != "2.6.7" || told != 1 {
				t.Fatalf("the page shows %+v, its service on %s", got, service)
			}
		})
	}
}

// The same when the daemon ended between the install and the service's restart.
func TestAnInstallThatWasCutOffDoesNotCutATurnEither(t *testing.T) {
	k, program, _ := opencodeHome(t)
	copy, err := k.resolve("opencode")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := keep((&opencodeInstaller{home: copy.Root, program: program}).Keeps())
	if err != nil {
		t.Fatal(err)
	}
	put(t, program+".new", says("", "2.6.7"), 0o755)
	if err := moveInto(program+".new", program); err != nil {
		t.Fatal(err)
	}
	cut := &installing{From: "2.0.32", To: "2.6.7", Copy: copy, Kept: kept, Finished: true, Succeeded: true}
	if err := cut.capture(); err != nil {
		t.Fatal(err)
	}
	_ = k.keepRecord(record{Version: "2.0.32", Installing: cut})
	k.outside = func(agentcopy.Copy, bool, string) hold { return turn }
	k.stale = func(version string) bool { return version == "2.6.7" }
	k.align = func(context.Context, agentcopy.Copy, string, []string) error {
		t.Error("the service is restarted under a turn")
		return nil
	}
	k.Pass(context.Background())
	if got := k.status(); !got.Waiting || got.Version != "2.0.32" || saysNow(program) != "2.0.32" || k.rec.Installing != nil {
		t.Fatalf("the page shows %+v, now %s", got, saysNow(program))
	}
}
