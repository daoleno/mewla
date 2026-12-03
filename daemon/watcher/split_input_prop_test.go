package watcher

import (
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// Bug fd035a826: a long literal input went to the pane in one send, which
// tmux refused for its length, so a long chat message never arrived.
// Property: for any text and any chunk size that fits a character, the
// chunks put together are the text, each is non-empty and at most the size,
// and none cuts a character of valid text.
func TestPropSplitStringByMaxBytesKeepsTextInBoundedWholeCharacterChunks(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.OneOf(
			rapid.String(),
			rapid.Map(rapid.SliceOf(rapid.Byte()), func(b []byte) string { return string(b) }),
		).Draw(t, "text")
		maxBytes := rapid.IntRange(utf8.UTFMax, 64).Draw(t, "max bytes")
		chunks := splitStringByMaxBytes(text, maxBytes)
		if got := strings.Join(chunks, ""); got != text {
			t.Fatalf("chunks %q put together are %q, want %q", chunks, got, text)
		}
		for _, chunk := range chunks {
			if chunk == "" || len(chunk) > maxBytes {
				t.Fatalf("chunk %q of %d bytes, max %d (text %q)", chunk, len(chunk), maxBytes, text)
			}
			if utf8.ValidString(text) && !utf8.ValidString(chunk) {
				t.Fatalf("chunk %q cuts a character (text %q)", chunk, text)
			}
		}
	})
}
