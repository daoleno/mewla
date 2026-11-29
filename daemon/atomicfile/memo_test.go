package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func stat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// A repeated save of the same content leaves the file alone: Write replaces
// the file through a rename, so an unchanged modification time proves nothing was written (the inode
// would not: the file system reuses inode numbers).
func TestMemoSkipsUnchangedContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var memo Memo
	wrote, err := memo.Write(path, []byte("one"), 0o600)
	if err != nil || !wrote {
		t.Fatalf("first write = %v, %v", wrote, err)
	}
	first := stat(t, path)
	for i := 0; i < 3; i++ {
		if wrote, err = memo.Write(path, []byte("one"), 0o600); err != nil || wrote {
			t.Fatalf("repeat write = %v, %v", wrote, err)
		}
	}
	if !stat(t, path).ModTime().Equal(first.ModTime()) {
		t.Fatal("unchanged content was written again")
	}
	if wrote, err = memo.Write(path, []byte("two"), 0o600); err != nil || !wrote {
		t.Fatalf("changed write = %v, %v", wrote, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "two" {
		t.Fatalf("content = %q", got)
	}
	// The content went back to what was saved earlier: it is still a change.
	if wrote, err = memo.Write(path, []byte("one"), 0o600); err != nil || !wrote {
		t.Fatalf("revert write = %v, %v", wrote, err)
	}
}

func TestMemoRewritesAFileThatWentAway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var memo Memo
	if _, err := memo.Write(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if wrote, err := memo.Write(path, []byte("one"), 0o600); err != nil || !wrote {
		t.Fatalf("write after removal = %v, %v", wrote, err)
	}
}

func TestMemoWritesFirstTimeEvenWhenFileHasSameContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	var memo Memo
	if wrote, err := memo.Write(path, []byte("one"), 0o600); err != nil || !wrote {
		t.Fatalf("first write = %v, %v", wrote, err)
	}
}
