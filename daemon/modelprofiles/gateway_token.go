package modelprofiles

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The machine gateway admits a request only with the machine's gateway token
// in GatewayTokenHeader. Being on loopback is not authentication: a VM or
// container whose port forward ends on the host's loopback (Lima usernet,
// ssh -L, docker/colima forwards, a reverse proxy) arrives from 127.0.0.1
// too, and the gateway attaches the person's stored Provider credentials to
// whatever it forwards.
//
// The token is one random value per state directory (gateway-token, 0600),
// projected into the clients the daemon points at the gateway: Codex's
// provider table (http_headers) and Claude Code's settings env
// (ANTHROPIC_CUSTOM_HEADERS). It has a header of its own, not Authorization:
// a native-passthrough connection forwards the client's own Authorization
// upstream, and the gateway strips this header from everything it forwards.
const (
	GatewayTokenHeader   = "X-Mewla-Gateway-Token"
	gatewayTokenFileName = "gateway-token"
	gatewayTokenBytes    = 32
)

// ErrGatewayToken marks a gateway token file the daemon cannot use as it is.
var ErrGatewayToken = errors.New("gateway token")

// GatewayToken is the machine gateway's shared secret and when it was made.
// CreatedAt bounds the grace for clients started before the token existed
// (gateway_peer.go).
type GatewayToken struct {
	Value     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
}

func (t GatewayToken) valid() bool {
	return len(t.Value) == 2*gatewayTokenBytes && !t.CreatedAt.IsZero()
}

// GatewayTokenPath is the token file in the gateway state directory.
func GatewayTokenPath(stateDir string) string {
	return filepath.Join(strings.TrimSpace(stateDir), gatewayTokenFileName)
}

// LoadOrCreateGatewayToken returns the state directory's gateway token,
// making one when there is none. A token file that is unreadable fails: the
// daemon never replaces a secret it cannot see (the clients already hold
// it). One that others may read, or whose content is not a token, is
// replaced: rotated reports why, so the caller can say so and re-project the
// clients.
func LoadOrCreateGatewayToken(stateDir string) (token GatewayToken, rotated string, err error) {
	path := GatewayTokenPath(stateDir)
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil && !info.Mode().IsRegular():
		return GatewayToken{}, "", fmt.Errorf("%w: %s is not a regular file", ErrGatewayToken, path)
	case statErr == nil:
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return GatewayToken{}, "", fmt.Errorf("%w: read %s: %v", ErrGatewayToken, path, readErr)
		}
		loaded, parseErr := parseGatewayToken(raw)
		switch {
		case parseErr != nil:
			rotated = "the token file was not a token (" + parseErr.Error() + ")"
		case runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0:
			// (Windows reports 0666 for any writable file: the ACL of the
			// state directory is what keeps it private there.)
			rotated = fmt.Sprintf("the token file was readable by others (mode %04o)", info.Mode().Perm())
		default:
			return loaded, "", nil
		}
	case errors.Is(statErr, fs.ErrNotExist):
		// First start with a token, or the file was removed: make one.
	default:
		return GatewayToken{}, "", fmt.Errorf("%w: stat %s: %v", ErrGatewayToken, path, statErr)
	}
	token, err = NewGatewayToken()
	if err != nil {
		return GatewayToken{}, "", err
	}
	if err := WriteGatewayToken(stateDir, token); err != nil {
		return GatewayToken{}, "", err
	}
	return token, rotated, nil
}

// NewGatewayToken makes a fresh random token.
func NewGatewayToken() (GatewayToken, error) {
	var buf [gatewayTokenBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return GatewayToken{}, fmt.Errorf("%w: random: %v", ErrGatewayToken, err)
	}
	return GatewayToken{Value: hex.EncodeToString(buf[:]), CreatedAt: time.Now().UTC()}, nil
}

// WriteGatewayToken replaces the token file atomically (0600). A running
// daemon picks the new token up and re-projects its clients within seconds.
func WriteGatewayToken(stateDir string, token GatewayToken) error {
	if !token.valid() {
		return fmt.Errorf("%w: refusing to write an invalid token", ErrGatewayToken)
	}
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		return fmt.Errorf("%w: state directory is required", ErrGatewayToken)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: create %s: %v", ErrGatewayToken, dir, err)
	}
	raw, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomicFile(GatewayTokenPath(dir), append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("%w: write: %v", ErrGatewayToken, err)
	}
	return nil
}

// ReadGatewayToken reads the token file without making or replacing one
// (for the CLI, which must not race the daemon).
func ReadGatewayToken(stateDir string) (GatewayToken, error) {
	path := GatewayTokenPath(stateDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		return GatewayToken{}, fmt.Errorf("%w: %v", ErrGatewayToken, err)
	}
	token, err := parseGatewayToken(raw)
	if err != nil {
		return GatewayToken{}, fmt.Errorf("%w: %s: %v", ErrGatewayToken, path, err)
	}
	return token, nil
}

func parseGatewayToken(raw []byte) (GatewayToken, error) {
	var token GatewayToken
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&token); err != nil {
		return GatewayToken{}, err
	}
	token.Value = strings.TrimSpace(token.Value)
	if _, err := hex.DecodeString(token.Value); err != nil || !token.valid() {
		return GatewayToken{}, errors.New("token or created_at missing or malformed")
	}
	return token, nil
}

// GatewayTokenHeaderLine is the header as Claude Code's
// ANTHROPIC_CUSTOM_HEADERS (and curl -H) take it.
func GatewayTokenHeaderLine(token string) string {
	return GatewayTokenHeader + ": " + token
}

// tokenMatches compares in constant time.
func tokenMatches(presented, want string) bool {
	if want == "" || presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(want)) == 1
}

// gatewayTokenRefusedMessage tells the program refused, and the person
// reading its error, what to do.
const gatewayTokenRefusedMessage = "Mewla's gateway refused this request: it has no valid " + GatewayTokenHeader +
	" header. Restart this program so it reads the header Mewla writes to ~/.codex/config.toml (Codex) or " +
	"~/.claude/settings.json (Claude Code); for a configuration you wrote yourself, `mewla providers gateway-token` prints the header to send."

// writeGatewayTokenRefused answers 403, not 401: Claude Code takes a 401 for
// an expired sign-in and retries it quietly for minutes, while it shows a 403
// at once with this message (measured with Claude Code 2.1.352; Codex 0.177
// shows either after the same few retries).
func writeGatewayTokenRefused(w http.ResponseWriter) {
	payload, _ := json.Marshal(map[string]any{"error": map[string]string{
		"type":    "gateway_token_invalid",
		"code":    "gateway_token_invalid",
		"message": gatewayTokenRefusedMessage,
	}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(payload)
}

func writeGatewayTokenMissing(w http.ResponseWriter) {
	payload, _ := json.Marshal(map[string]any{"error": map[string]string{
		"type":    "gateway_token_unavailable",
		"code":    "gateway_token_unavailable",
		"message": "Mewla's gateway has no token loaded, so it answers nothing. See the Mewla daemon log.",
	}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write(payload)
}

// admit lets a request through with the gateway token, or from an agent CLI
// started before the token existed (gateway_peer.go). Everything else gets
// a 403 that says what to do, and the daemon log says who was refused.
func (g *Gateway) admit(w http.ResponseWriter, req *http.Request) bool {
	token := g.Token()
	if token.Value == "" {
		writeGatewayTokenMissing(w)
		return false
	}
	presented := req.Header.Get(GatewayTokenHeader)
	if tokenMatches(presented, token.Value) {
		return true
	}
	peers, conn, err := requestPeers(req)
	if peer, ok := legacyGatewayPeer(peers, token); ok {
		if conn != nil {
			conn.logged.Do(func() {
				logger.Info("gateway let in a client started before its token; it sends the token once restarted",
					"pid", peer.PID, "name", strings.Join(peer.Names, "/"), "started", peer.Started.Format(time.RFC3339), "path", req.URL.Path)
			})
		}
		return true
	}
	if g.refusals.allow() {
		reason := "no token"
		if presented != "" {
			reason = "wrong token"
		}
		who := "unidentified process"
		if err == nil && len(peers) > 0 {
			who = fmt.Sprintf("pid %d (%s)", peers[0].PID, strings.Join(peers[0].Names, "/"))
		} else if err != nil {
			who = "unidentified process: " + err.Error()
		}
		logger.Warn("gateway refused a request without its token", "reason", reason, "peer", who, "remote", req.RemoteAddr, "path", req.URL.Path)
	}
	writeGatewayTokenRefused(w)
	return false
}

// refusalLog lets one refusal line through per minute (a client retrying in
// a loop would otherwise fill the log).
type refusalLog struct {
	mu   sync.Mutex
	last time.Time
}

func (r *refusalLog) allow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if now.Sub(r.last) < time.Minute {
		return false
	}
	r.last = now
	return true
}
