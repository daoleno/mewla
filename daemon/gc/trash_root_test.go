//go:build unix

package gc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// asRoot runs a command that may touch other users' files, without a
// password: sudo where it asks for none (CI), else a user namespace with
// this user's sub-ids.
func asRoot(t *testing.T, args ...string) {
	t.Helper()
	var said []string
	for _, as := range [][]string{{"sudo", "-n"}, {"unshare", "--map-root-user", "--map-auto"}} {
		out, err := exec.Command(as[0], append(as[1:], args...)...).CombinedOutput()
		if err == nil {
			return
		}
		said = append(said, as[0]+": "+err.Error()+" "+strings.TrimSpace(string(out)))
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("cannot make another user's files in CI: %v", said)
	}
	t.Skipf("needs sudo without a password or a user namespace: %v", said)
}

// A container that ran as root with a Session's scratch mounted leaves
// folders the daemon cannot delete (three such items held 24 GB and were
// reported every hour for weeks, 2026-12). The rest of the item goes, the
// left part is reported once with the command, and nothing is tried again
// until it is gone.
func TestAnItemWithAnotherUsersFilesIsDeletedButForThose(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root deletes everything")
	}
	root := t.TempDir()
	now := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
	dir := seedScratch(t, root, "abc")
	// Read before "sub" and after it, one of them closed to us, one empty.
	for _, name := range []string{"a-data", "z-data", "z-empty"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a-data/f", "z-data/f", "sub/theirs"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	item, err := Trash(root, KindScratch, dir, "u", "Session closed", now.Add(-TrashGrace-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(item.Path, name) }
	if err := os.Chmod(at("a-data"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Lstat(item.Path); err == nil {
			asRoot(t, "rm", "-rf", item.Path)
		}
	})
	asRoot(t, "chown", "-R", "1:1", at("a-data"), at("z-data"), at("z-empty"), at("sub/theirs"))

	deleted, needRoot, err := Finalize(root, now)
	if err != nil || len(deleted) != 0 || len(needRoot) != 1 {
		t.Fatalf("finalize = %+v, %+v, %v", deleted, needRoot, err)
	}
	if want := []string{at("a-data"), at("z-data")}; !slices.Equal(needRoot[0].NeedsRoot, want) {
		t.Fatalf("left = %q, want %q", needRoot[0].NeedsRoot, want)
	}
	if got, want := needRoot[0].RootCommand(), "sudo rm -rf '"+item.Path+"'"; got != want {
		t.Fatalf("command = %s, want %s", got, want)
	}
	if left, err := os.ReadDir(item.Path); err != nil || len(left) != 2 {
		t.Fatalf("left in the item: %v, %v", left, err)
	}
	if _, err := Restore(root, item.ID); err == nil || !strings.Contains(err.Error(), "sudo rm -rf") {
		t.Fatalf("restore of what is mostly deleted: %v", err)
	}

	// The next pass, a restarted daemon's too, neither tries nor says it.
	deleted, needRoot, err = Finalize(root, now.Add(time.Hour))
	if err != nil || len(deleted)+len(needRoot) != 0 {
		t.Fatalf("second pass = %+v, %+v, %v", deleted, needRoot, err)
	}

	// Once root deleted it, the record goes.
	asRoot(t, "rm", "-rf", item.Path)
	deleted, needRoot, err = Finalize(root, now.Add(2*time.Hour))
	if err != nil || len(deleted) != 1 || len(needRoot) != 0 {
		t.Fatalf("third pass = %+v, %+v, %v", deleted, needRoot, err)
	}
	if items, _ := List(root); len(items) != 0 {
		t.Fatalf("record kept: %+v", items)
	}
}
