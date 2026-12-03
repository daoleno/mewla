package terminal

import (
	"bytes"
	"slices"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// Bug ecb4c254c: the host cuts its output anywhere, a character's bytes
// included, and each piece went to the App as JSON text, so a cut character
// arrived as U+FFFD. Property: for any text cut at any points, every piece
// the view sends is valid UTF-8, and the pieces plus what is still held are
// the text, byte for byte.
func TestPropHostOutputNeverSendsHalfACharacter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		text := []byte(rapid.String().Draw(t, "text"))
		cuts := rapid.SliceOfN(rapid.IntRange(0, len(text)), 0, 8).Draw(t, "cuts")
		var carry utf8Carry
		var sent []byte
		prev := 0
		for _, cut := range append(slices.Sorted(slices.Values(cuts)), len(text)) {
			if cut < prev {
				continue
			}
			piece := carry.push(text[prev:cut])
			if !utf8.Valid(piece) {
				t.Fatalf("sent half a character: %q (text %q)", piece, text)
			}
			sent = append(sent, piece...)
			prev = cut
		}
		if got := append(sent, carry.tail...); !bytes.Equal(got, text) {
			t.Fatalf("bytes not kept: got %q want %q", got, text)
		}
	})
}
