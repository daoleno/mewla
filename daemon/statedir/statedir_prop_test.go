package statedir

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"pgregory.net/rapid"
)

// Bug 95fbf7b75: a MEWLA_STATE_ROOT reached through a symlink (macOS /tmp) was
// kept as written, and the private directories under it refuse a symlinked
// path, so the daemon would not start. Property: for any root reached through
// symlinks (at its start or in the middle), with any part not created yet,
// the relocated root names the same place and has no symlink in any part that
// exists.
func TestPropSetRootResolvesSymlinks(t *testing.T) {
	t.Cleanup(func() { SetRoot("") })
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := rapid.StringMatching(`[a-z0-9]{1,6}`)
	rapid.Check(t, func(t *rapid.T) {
		dir, err := os.MkdirTemp(base, "it")
		if err != nil {
			t.Fatal(err)
		}
		real := filepath.Join(dir, "real")
		if err := os.Mkdir(real, 0o700); err != nil {
			t.Fatal(err)
		}
		// written is the path as given; place is where it really is.
		written := filepath.Join(dir, "link")
		if err := os.Symlink(real, written); err != nil {
			t.Fatal(err)
		}
		place := real
		existing := rapid.SliceOfN(name, 0, 3).Draw(t, "existing")
		for i, part := range existing {
			if rapid.Bool().Draw(t, fmt.Sprintf("linked%d", i)) {
				// This part is a symlink to a directory beside the real tree.
				target := filepath.Join(dir, fmt.Sprintf("elsewhere%d", i))
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(place, part)); err != nil {
					t.Fatal(err)
				}
				place = target
			} else {
				place = filepath.Join(place, part)
				if err := os.Mkdir(place, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			written = filepath.Join(written, part)
		}
		missing := rapid.SliceOfN(name, 0, 3).Draw(t, "missing")
		for _, part := range missing {
			written = filepath.Join(written, part)
			place = filepath.Join(place, part)
		}

		SetRoot(written)
		got := Default("/nonexistent-home")
		if got != place {
			t.Fatalf("SetRoot(%q): root %q, want %q", written, got, place)
		}
		for at := got; at != filepath.Dir(at); at = filepath.Dir(at) {
			if resolved, err := filepath.EvalSymlinks(at); err == nil && resolved != at {
				t.Fatalf("SetRoot(%q): root %q goes through symlink %q", written, got, at)
			}
		}
	})
}
