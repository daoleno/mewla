package link

import (
	"strings"
	"testing"
)

// The app signs off on the same bytes (client/core/link/addressPin.test.ts).
func TestTransportKeyBindingPayloadIsLineForLine(t *testing.T) {
	payload, err := TransportKeyBindingPayload(strings.Repeat("AA", 32), strings.Repeat("bb", 32), strings.Repeat("CC", 32), 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	want := "1\n" + strings.Repeat("aa", 32) + "\n" + strings.Repeat("bb", 32) + "\n" + strings.Repeat("cc", 32) + "\n1700000000000"
	if string(payload) != want {
		t.Fatalf("payload = %q", payload)
	}
	for _, bad := range []string{"", "cc", strings.Repeat("cc", 31) + "c\n", strings.Repeat("zz", 32)} {
		if _, err := TransportKeyBindingPayload(strings.Repeat("aa", 32), strings.Repeat("bb", 32), bad, 1); err == nil {
			t.Errorf("signed a transport key %q", bad)
		}
	}
}
