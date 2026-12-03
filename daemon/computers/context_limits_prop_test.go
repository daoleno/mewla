package computers

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strconv"
	"testing"

	"pgregory.net/rapid"
)

// Bug 18c0e1119 (review fix 7): a brief folder another computer sends was
// held only to the sender's own limits, so a sender writing at any offset
// could fill this computer's disk. Property: for any run of brief-folder
// writes (any paths, offsets and sizes), the folder here never holds more
// than maxContextBytes, and a write it refuses changes nothing.
func TestPropBriefFolderHeldToThisComputersLimit(t *testing.T) {
	root := t.TempDir()
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		m := &Manager{dir: filepath.Join(root, strconv.Itoa(run))}
		m.state.Lent = map[string]lentSession{}
		peer := Peer{Key: "in:computer-0123456789abcdef", Name: "linux"}
		var dir string
		for range rapid.IntRange(1, 6).Draw(t, "writes") {
			offset := rapid.OneOf(
				rapid.Int64Range(0, 4096),
				rapid.Int64Range(maxContextBytes-4096, maxContextBytes+4096),
				rapid.Int64Range(0, 2*maxContextBytes),
			).Draw(t, "offset")
			put := contextPut{
				Token:  "0123456789abcdef",
				Name:   "brief",
				Path:   rapid.SampledFrom([]string{"a", "b", "sub/c"}).Draw(t, "path"),
				Offset: offset,
				Data:   make([]byte, rapid.IntRange(0, 4096).Draw(t, "size")),
			}
			raw, _ := json.Marshal(put)
			before := -1
			if dir != "" {
				before = int(propContextBytes(t, dir))
			}
			_, err := m.serveContextPut(context.Background(), peer, raw)
			if dir == "" {
				dir = filepath.Join(m.contextRoot(peer), put.Token, put.Name)
			}
			total := propContextBytes(t, dir)
			if total > maxContextBytes {
				t.Fatalf("after writing %d bytes at %d to %s, the brief folder holds %d bytes (limit %d)", len(put.Data), put.Offset, put.Path, total, int64(maxContextBytes))
			}
			if err != nil && before >= 0 && int(total) != before {
				t.Fatalf("a refused write (%v) changed the folder from %d to %d bytes", err, before, total)
			}
		}
	})
}

// propContextBytes is the files' apparent size in dir (0 when there is none).
func propContextBytes(t *rapid.T, dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
