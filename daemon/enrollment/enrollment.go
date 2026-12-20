// Package enrollment lets a new browser in, by its person's word.
//
// A paired device (or the person at this computer) opens a short window:
// "Add a browser". Only while it is open may a browser ask, and a browser
// asks only when its person presses "Pair this browser". The browser shows a
// six-digit code that is sent nowhere else; the person types it on the device
// that opened the window, and that is the approval. Nothing is shown to any
// device that did not open the window, and the code never leaves the browser
// and this computer's check (security report 12-20: three stranger browsers
// were approved from unsolicited prompts whose right number could be told
// from the decoys).
//
// Everything is in memory: a restart closes the window and forgets requests.
package enrollment

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// WindowTTL is how long "Add a browser" stays open.
	WindowTTL = 5 * time.Minute
	// MaxPending is how many browsers may wait in one window.
	MaxPending = 4
	// MaxWrongCodes is how many wrong codes close the window.
	MaxWrongCodes = 5
	// CodeDigits is the code's length: one in a million per guess.
	CodeDigits = 6
	// keepDecided is how long a decided request still answers its browser.
	keepDecided = time.Hour
)

type Status string

const (
	Pending  Status = "pending"
	Approved Status = "approved"
	Denied   Status = "denied"
	Expired  Status = "expired"
)

// Request is one browser's ask. Code and secretHash never leave the package
// except Code to the browser that asked (Create).
type Request struct {
	ID              string     `json:"id"`
	DeviceID        string     `json:"device_id"`
	DeviceName      string     `json:"device_name"`
	Platform        string     `json:"platform"`
	Origin          string     `json:"origin"`
	DevicePublicKey string     `json:"device_public_key"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	Status          Status     `json:"status"`
	DecisionAt      *time.Time `json:"decision_at,omitempty"`
	ApprovedBy      string     `json:"approved_by,omitempty"`

	code       string
	secretHash string
	window     string
}

// Window is "Add a browser" while it is open.
type Window struct {
	ID        string    `json:"id"`
	OpenedBy  string    `json:"opened_by"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Manager struct {
	mu       sync.Mutex
	now      func() time.Time
	window   *Window
	wrong    int
	requests []Request
}

var (
	// ErrClosed: no "Add a browser" window is open; callers answer 403.
	ErrClosed = errors.New("pairing is closed: open Add a browser on a paired device")
	// ErrTooManyPending: the window's limit is reached; callers answer 429.
	ErrTooManyPending = errors.New("too many browsers are waiting")
	ErrWrongCode      = errors.New("that code doesn't match")
	ErrTooManyTries   = errors.New("too many wrong codes: pairing is closed")
)

// New forgets the requests an older version kept on disk: they were raised
// with no window, and none of them may be approved now.
func New(stateDir string) (*Manager, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("enrollment state directory is required")
	}
	if err := os.Remove(filepath.Join(stateDir, "pending-enrollments.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &Manager{now: time.Now}, nil
}

// Open opens "Add a browser" for WindowTTL, or keeps the open one open for
// WindowTTL more. by says who opened it.
func (m *Manager) Open(by string) (Window, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	m.expireLocked(now)
	if m.window == nil {
		id, err := randomHex(16)
		if err != nil {
			return Window{}, err
		}
		m.window = &Window{ID: id}
		m.wrong = 0
	}
	m.window.OpenedBy = strings.TrimSpace(by)
	m.window.ExpiresAt = now.Add(WindowTTL)
	for i := range m.requests {
		if m.requests[i].Status == Pending && m.requests[i].window == m.window.ID {
			m.requests[i].ExpiresAt = m.window.ExpiresAt
		}
	}
	return *m.window, nil
}

// Close closes the window: every browser still waiting in it is refused.
func (m *Manager) Close(by string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked(m.now().UTC(), by)
}

// Current is the open window, if any.
func (m *Manager) Current() (Window, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(m.now().UTC())
	if m.window == nil {
		return Window{}, false
	}
	return *m.window, true
}

// Create records a browser's ask while the window is open and returns the
// request, its status secret and the code only that browser shows.
func (m *Manager) Create(deviceID, deviceName, platform, origin, publicKey string) (Request, string, string, error) {
	deviceID, deviceName, platform, origin = strings.TrimSpace(deviceID), strings.TrimSpace(deviceName), strings.TrimSpace(platform), strings.TrimSpace(origin)
	publicKey = strings.ToLower(strings.TrimSpace(publicKey))
	if deviceID == "" || len(deviceID) > 128 || len(deviceName) > 128 || len(platform) > 64 || len(origin) > 512 {
		return Request{}, "", "", errors.New("invalid enrollment request")
	}
	if key, err := hex.DecodeString(publicKey); err != nil || len(key) != ed25519.PublicKeySize {
		return Request{}, "", "", errors.New("invalid device public key")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	m.expireLocked(now)
	if m.window == nil {
		return Request{}, "", "", ErrClosed
	}
	waiting := 0
	for _, item := range m.requests {
		if item.Status != Pending {
			continue
		}
		if item.DeviceID == deviceID {
			return Request{}, "", "", errors.New("enrollment already pending")
		}
		waiting++
	}
	if waiting >= MaxPending {
		return Request{}, "", "", ErrTooManyPending
	}
	id, err := randomHex(16)
	if err != nil {
		return Request{}, "", "", err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Request{}, "", "", err
	}
	code, err := m.freshCodeLocked()
	if err != nil {
		return Request{}, "", "", err
	}
	request := Request{ID: id, DeviceID: deviceID, DeviceName: deviceName, Platform: platform, Origin: origin, DevicePublicKey: publicKey, CreatedAt: now, ExpiresAt: m.window.ExpiresAt, Status: Pending, code: code, secretHash: hash(secret), window: m.window.ID}
	m.requests = append(m.requests, request)
	return request, hex.EncodeToString(secret), code, nil
}

// Pending lists the browsers waiting in the open window, oldest first. It
// carries no code: whoever reads it must still type what the browser shows.
func (m *Manager) Pending() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(m.now().UTC())
	pending := []Request{}
	for _, request := range m.requests {
		if request.Status == Pending {
			pending = append(pending, request)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].CreatedAt.Before(pending[j].CreatedAt) })
	return pending
}

// Status answers the browser that holds the request's secret.
func (m *Manager) Status(id, secret string) (Request, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(m.now().UTC())
	for _, request := range m.requests {
		if request.ID == strings.TrimSpace(id) && equalHash(request.secretHash, secret) {
			return request, true
		}
	}
	return Request{}, false
}

// Approve lets in the browser that shows code. The window then closes: one
// browser a window, and any other still waiting is refused. MaxWrongCodes
// wrong codes close it too.
func (m *Manager) Approve(code, approver string) (Request, error) {
	code = NormalizeCode(code)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	m.expireLocked(now)
	if m.window == nil {
		return Request{}, ErrClosed
	}
	match := -1
	for i, request := range m.requests {
		if request.Status == Pending && len(code) == CodeDigits && subtle.ConstantTimeCompare([]byte(request.code), []byte(code)) == 1 {
			match = i
		}
	}
	if match < 0 {
		m.wrong++
		if m.wrong >= MaxWrongCodes {
			m.closeLocked(now, approver)
			return Request{}, ErrTooManyTries
		}
		return Request{}, ErrWrongCode
	}
	m.requests[match].Status = Approved
	m.requests[match].ApprovedBy = strings.TrimSpace(approver)
	m.requests[match].DecisionAt = &now
	approved := m.requests[match]
	m.closeLocked(now, approver)
	return approved, nil
}

// NormalizeCode keeps the digits of what was typed ("123 456", "123-456").
func NormalizeCode(value string) string {
	var digits strings.Builder
	for _, character := range value {
		if character >= '0' && character <= '9' {
			digits.WriteRune(character)
		}
	}
	return digits.String()
}

// closeLocked closes the window and refuses who still waits in it.
func (m *Manager) closeLocked(now time.Time, by string) {
	for i := range m.requests {
		if m.requests[i].Status == Pending {
			m.requests[i].Status = Denied
			m.requests[i].ApprovedBy = strings.TrimSpace(by)
			m.requests[i].DecisionAt = &now
		}
	}
	m.window = nil
	m.wrong = 0
}

// expireLocked closes a window past its time, expires what waited in it and
// drops decided requests after keepDecided.
func (m *Manager) expireLocked(now time.Time) {
	if m.window != nil && !now.Before(m.window.ExpiresAt) {
		m.window = nil
		m.wrong = 0
	}
	kept := m.requests[:0]
	for _, request := range m.requests {
		if request.Status == Pending && (m.window == nil || request.window != m.window.ID || !now.Before(request.ExpiresAt)) {
			request.Status = Expired
			at := request.ExpiresAt
			if now.Before(at) {
				at = now
			}
			request.DecisionAt = &at
		}
		if request.Status != Pending && request.DecisionAt != nil && !now.Before(request.DecisionAt.Add(keepDecided)) {
			continue
		}
		kept = append(kept, request)
	}
	m.requests = kept
}

// freshCodeLocked draws a code no request kept here has had.
func (m *Manager) freshCodeLocked() (string, error) {
	for range 32 {
		raw := make([]byte, 8)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		code := fmt.Sprintf("%0*d", CodeDigits, binary.BigEndian.Uint64(raw)%1_000_000)
		used := false
		for _, request := range m.requests {
			if request.code == code {
				used = true
				break
			}
		}
		if !used {
			return code, nil
		}
	}
	return "", errors.New("could not draw a code")
}

func randomHex(n int) (string, error) {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func hash(secret []byte) string { sum := sha256.Sum256(secret); return hex.EncodeToString(sum[:]) }

func equalHash(stored, secret string) bool {
	raw, err := hex.DecodeString(strings.TrimSpace(secret))
	if err != nil || stored == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hash(raw)), []byte(stored)) == 1
}
