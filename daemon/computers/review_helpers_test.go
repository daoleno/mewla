package computers_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
)

// sayYes is the person's yes to a and b working as one, on the phone: each
// computer is told it may work with the other.
func sayYes(t *testing.T, p phone, a, b *computer) {
	t.Helper()
	for _, pair := range [][2]*computer{{a, b}, {b, a}} {
		body, _ := json.Marshal(map[string]string{"expected_daemon_id": pair[1].auth.DaemonID()})
		status, raw := p.request(t, pair[0], http.MethodPost, "/computers/allow", "mewla-computer-admin:allow:POST:/computers/allow:sha256="+sha256Hex(body), body)
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			continue // a build without the question: nothing to say yes to
		}
		if status != http.StatusOK {
			t.Fatalf("yes on %s: %d %s", pair[0].name, status, raw)
		}
	}
}

// letUse is the person's one-way yes: user may use used. It is said on used
// only, as the app says it.
func letUse(t *testing.T, p phone, user, used *computer) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"expected_daemon_id": user.auth.DaemonID()})
	status, raw := p.request(t, used, http.MethodPost, "/computers/allow", "mewla-computer-admin:allow:POST:/computers/allow:sha256="+sha256Hex(body), body)
	if status != http.StatusOK {
		t.Fatalf("yes on %s: %d %s", used.name, status, raw)
	}
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
