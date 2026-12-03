package server

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"pgregory.net/rapid"
)

// Bug 3867e9979: a text file whose 512-byte sniff cut a multi-byte
// character in two read as invalid UTF-8 and was refused as "unsupported".
// Property: any NUL-free UTF-8 .txt file previews as text wherever the sniff
// boundary falls, and one that really ends inside a character does not.
func TestPropSessionFileUTF8CutBySniffIsText(t *testing.T) {
	dir := t.TempDir()
	run := 0
	alphabet := []rune{'a', ' ', '\n', 'é', 'ǅ', '界', '😀'}
	rapid.Check(t, func(t *rapid.T) {
		run++
		lead := rapid.IntRange(0, 520).Draw(t, "lead")
		if rapid.Bool().Draw(t, "nearCut") {
			lead = 512 - rapid.IntRange(1, 6).Draw(t, "back")
		}
		text := bytes.Repeat([]byte("x"), lead)
		text = append(text, rapid.StringOfN(rapid.SampledFrom(alphabet), 0, 40, -1).Draw(t, "text")...)
		name := "f" + strconv.Itoa(run) + ".txt"
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o644); err != nil {
			t.Fatal(err)
		}
		file, err := openSessionFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		file.file.Close()
		if file.kind != "text" {
			t.Fatalf("UTF-8 file of %d bytes previews as %q", len(text), file.kind)
		}

		// A file that ends inside a character is still not text.
		cut := append(append([]byte{}, text...), "界"[:rapid.IntRange(1, 2).Draw(t, "partial")]...)
		if len(cut) > 512 {
			return // the sniff never reaches the real end
		}
		if err := os.WriteFile(filepath.Join(dir, name), cut, 0o644); err != nil {
			t.Fatal(err)
		}
		file, err = openSessionFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		file.file.Close()
		if file.kind == "text" {
			t.Fatalf("file ending inside a character previews as text: %q", cut)
		}
	})
}
