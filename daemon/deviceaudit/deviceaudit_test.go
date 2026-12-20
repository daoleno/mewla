package deviceaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppendReadAndRotate(t *testing.T) {
	dir := t.TempDir()
	if err := Append(dir, Entry{Event: PairRefused, IP: "203.0.113.9", UserAgent: strings.Repeat("x", 2000), Detail: "closed"}); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Entry{Event: Paired, DeviceID: "b1", Name: "Chrome on macOS"}); err != nil {
		t.Fatal(err)
	}
	all, err := Read(dir, "")
	if err != nil || len(all) != 2 || all[0].IP != "203.0.113.9" || len(all[0].UserAgent) != 512 || all[0].At.IsZero() {
		t.Fatalf("read %+v %v", all, err)
	}
	if one, _ := Read(dir, "b1"); len(one) != 1 || one[0].Name != "Chrome on macOS" {
		t.Fatalf("by device: %+v", one)
	}
	info, _ := os.Stat(filepath.Join(dir, FileName))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	// Past maxSize the file moves aside and both are still read.
	if err := os.WriteFile(filepath.Join(dir, FileName), append([]byte(strings.Repeat(" ", maxSize)), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Entry{Event: Revoked, DeviceID: "b1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName+".1")); err != nil {
		t.Fatal("no rotation")
	}
	if one, _ := Read(dir, "b1"); len(one) != 1 || one[0].Event != Revoked {
		t.Fatalf("after rotation: %+v", one)
	}
}

// Report 12-20 review: refused requests from anyone must not flush the record
// of pairings and revokes.
func TestRefusalsCannotRotateTheRecord(t *testing.T) {
	dir := t.TempDir()
	if err := Append(dir, Entry{Event: Paired, DeviceID: "b1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RefusedFileName), append([]byte(strings.Repeat(" ", maxSize)), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := Append(dir, Entry{Event: RefusedRequest, DeviceID: "fake"}); err != nil {
			t.Fatal(err)
		}
	}
	if kept, _ := Read(dir, "b1"); len(kept) != 1 {
		t.Fatalf("the pairing went with the refusals: %+v", kept)
	}
	if refused, _ := Read(dir, "fake"); len(refused) != 3 {
		t.Fatalf("refusals: %d", len(refused))
	}
}
