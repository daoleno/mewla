package work

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeConversationEventBody_MessagesUncappedToolsCapped(t *testing.T) {
	const suffix = "DISTINCT_MESSAGE_SUFFIX_OK"
	long := strings.Repeat("x", maxCodexConversationBody+400) + "\n4. **Verdict owner & effect**\n" + suffix

	for _, kind := range []string{"user_message", "assistant_message"} {
		got := normalizeConversationEventBody(kind, long)
		if strings.HasSuffix(got, "...") {
			t.Fatalf("%s body ends with silent ellipsis", kind)
		}
		if !strings.HasSuffix(got, suffix) {
			t.Fatalf("%s body lost suffix %q; tail=%q", kind, suffix, got[max(0, len(got)-80):])
		}
		if utf8.RuneCountInString(got) <= maxCodexConversationBody {
			t.Fatalf("%s runes = %d, want > %d", kind, utf8.RuneCountInString(got), maxCodexConversationBody)
		}
	}

	for _, kind := range []string{"tool", "command", "status", "patch", "web_search", "commentary"} {
		got := normalizeConversationEventBody(kind, long)
		if !strings.HasSuffix(got, "...") {
			t.Fatalf("%s body should stay payload-capped with ellipsis; got tail=%q", kind, got[max(0, len(got)-48):])
		}
		if utf8.RuneCountInString(got) > maxCodexConversationBody {
			t.Fatalf("%s runes = %d, want <= %d", kind, utf8.RuneCountInString(got), maxCodexConversationBody)
		}
		if strings.Contains(got, suffix) {
			t.Fatalf("%s body unexpectedly retained uncapped suffix", kind)
		}
	}
}
