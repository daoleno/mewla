package enrollment

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/deviceaudit"
)

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newManager(t *testing.T) (*Manager, *clock) {
	t.Helper()
	manager, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{at: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	manager.now = c.now
	return manager, c
}

func key(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(public)
}

func ask(t *testing.T, m *Manager, device string) (Request, string, string) {
	t.Helper()
	request, secret, code, err := m.Create(Ask{DeviceID: device, DeviceName: "Mewla Web", Platform: "web", Origin: "https://studio.m.mewla.ai", PublicKey: key(t), IP: "203.0.113.9", Via: "remote access", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"})
	if err != nil {
		t.Fatal(err)
	}
	return request, secret, code
}

// Security report 12-20: a page load anywhere on the internet raised a prompt
// on every paired device. With no window open, nothing is recorded at all.
func TestNoRequestWhileTheWindowIsClosed(t *testing.T) {
	m, c := newManager(t)
	if _, _, _, err := m.Create(Ask{DeviceID: "b1", DeviceName: "x", Platform: "web", Origin: "https://a", PublicKey: key(t)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed window: err = %v, want ErrClosed", err)
	}
	if len(m.Pending()) != 0 {
		t.Fatal("a refused ask was kept")
	}
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	ask(t, m, "b1")
	c.at = c.at.Add(WindowTTL)
	if _, ok := m.Current(); ok {
		t.Fatal("the window outlived WindowTTL")
	}
	if _, _, _, err := m.Create(Ask{DeviceID: "b2", DeviceName: "x", Platform: "web", Origin: "https://a", PublicKey: key(t)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("expired window: err = %v, want ErrClosed", err)
	}
	if len(m.Pending()) != 0 {
		t.Fatal("a request outlived its window")
	}
}

// The code is the approval: only the typed code lets a browser in, it shows
// in no listing, and the window closes on the first approval.
func TestApproveByTypedCodeOnly(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	mine, secret, code := ask(t, m, "mine")
	stranger, strangerSecret, _ := ask(t, m, "stranger")
	if len(code) != CodeDigits || NormalizeCode(code) != code {
		t.Fatalf("code %q is not %d digits", code, CodeDigits)
	}
	wrong := "000000"
	if wrong == code {
		wrong = "000001"
	}
	if _, err := m.Approve(wrong, "phone-1"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong code: err = %v", err)
	}
	approved, err := m.Approve(code[:3]+" "+code[3:], "phone-1")
	if err != nil {
		t.Fatal(err)
	}
	if approved.ID != mine.ID || approved.Status != Approved || approved.ApprovedBy != "phone-1" {
		t.Fatalf("approved %+v, want mine", approved)
	}
	if got, ok := m.Status(mine.ID, secret); !ok || got.Status != Approved || got.DeviceName != "Chrome on macOS" {
		t.Fatalf("mine reads %v %v %q", got.Status, ok, got.DeviceName)
	}
	// The approval is told once.
	if _, ok := m.Status(mine.ID, secret); ok {
		t.Fatal("an approval was read twice")
	}
	if got, ok := m.Status(stranger.ID, strangerSecret); !ok || got.Status != Denied {
		t.Fatalf("the other browser in the window reads %v %v, want denied", got.Status, ok)
	}
	if _, ok := m.Current(); ok {
		t.Fatal("the window stayed open after an approval")
	}
	if _, err := m.Approve(code, "phone-1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("second approval: err = %v, want ErrClosed", err)
	}
}

func TestWrongCodesCloseTheWindow(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	request, secret, code := ask(t, m, "b1")
	wrong := "999999"
	if wrong == code {
		wrong = "999998"
	}
	for range MaxWrongCodes - 1 {
		if _, err := m.Approve(wrong, "phone-1"); !errors.Is(err, ErrWrongCode) {
			t.Fatal(err)
		}
	}
	if _, err := m.Approve(wrong, "phone-1"); !errors.Is(err, ErrTooManyTries) {
		t.Fatalf("last wrong code: err = %v", err)
	}
	if _, err := m.Approve(code, "phone-1"); !errors.Is(err, ErrClosed) {
		t.Fatalf("after too many tries: err = %v, want ErrClosed", err)
	}
	if got, _ := m.Status(request.ID, secret); got.Status != Denied {
		t.Fatalf("waiting browser reads %v, want denied", got.Status)
	}
}

func TestCloseRefusesWhoWaitsAndStatusNeedsTheSecret(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	request, secret, _ := ask(t, m, "b1")
	if _, ok := m.Status(request.ID, hex.EncodeToString(make([]byte, 32))); ok {
		t.Fatal("status answered without the request's secret")
	}
	m.Close("phone-1")
	if got, ok := m.Status(request.ID, secret); !ok || got.Status != Denied {
		t.Fatalf("after Deny: %v %v", got.Status, ok)
	}
	if len(m.Pending()) != 0 {
		t.Fatal("a refused browser still waits")
	}
}

func TestLimitsAndUniqueCodes(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for i := range MaxPending {
		_, _, code := ask(t, m, "b"+string(rune('a'+i)))
		if codes[code] {
			t.Fatalf("code %s drawn twice", code)
		}
		codes[code] = true
	}
	if _, _, _, err := m.Create(Ask{DeviceID: "one-more", DeviceName: "x", Platform: "web", Origin: "https://a", PublicKey: key(t)}); !errors.Is(err, ErrTooManyPending) {
		t.Fatalf("over the limit: err = %v", err)
	}
	if _, _, _, err := m.Create(Ask{DeviceID: "ba", DeviceName: "x", Platform: "web", Origin: "https://a", PublicKey: key(t)}); err == nil {
		t.Fatal("a device asked twice in one window")
	}
}

// An older version kept unsolicited requests on disk; none may be approved
// after the update.
func TestOldRequestsOnDiskAreForgotten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pending-enrollments.json")
	if err := os.WriteFile(path, []byte(`{"requests":[{"id":"x","number":"042","status":"pending"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old requests file kept: %v", err)
	}
	if len(m.Pending()) != 0 {
		t.Fatal("old requests came back")
	}
}

func TestReopeningExtendsTheWindowAndItsRequests(t *testing.T) {
	m, c := newManager(t)
	first, err := m.Open("phone-1")
	if err != nil {
		t.Fatal(err)
	}
	ask(t, m, "b1")
	c.at = c.at.Add(4 * time.Minute)
	again, err := m.Open("phone-1")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || !again.ExpiresAt.After(first.ExpiresAt) {
		t.Fatalf("reopen: %+v after %+v", again, first)
	}
	c.at = c.at.Add(2 * time.Minute)
	if len(m.Pending()) != 1 {
		t.Fatal("the request did not follow the extended window")
	}
}

func TestCodeNeverMarshals(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	_, _, code := ask(t, m, "b1")
	raw, err := json.Marshal(m.Pending())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), code) {
		t.Fatalf("listing carries the code: %s", raw)
	}
}

// Report 12-20 audit: refused asks left only an in-memory address and a
// revoke erased the rest. Every ask, refusal and decision is a line on disk,
// with where it came from.
func TestEveryAskAndDecisionIsAudited(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		m.Create(Ask{DeviceID: "scanner", Platform: "web", PublicKey: key(t), IP: "198.51.100.7", Via: "remote access", UserAgent: "Mozilla/5.0 (X11; Linux x86_64) HeadlessChrome/131.0.0.0 Safari/537.36"})
	}
	if _, err := m.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	_, _, code := ask(t, m, "mine")
	if _, err := m.Approve(code, "phone-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := deviceaudit.Read(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, entry := range entries {
		events = append(events, entry.Event+":"+entry.Detail)
	}
	want := "pair_refused:closed pair_window_open:until pair_asked: pair_approved: pair_window_shut:a browser was let in"
	got := strings.Join(events, " ")
	got = regexp.MustCompile(`until \S+`).ReplaceAllString(got, "until")
	if got != want {
		t.Fatalf("audit = %s\nwant    %s", got, want)
	}
	if entries[0].IP != "198.51.100.7" || entries[0].Name != "Headless Chrome on Linux" || entries[0].Via != "remote access" {
		t.Fatalf("refusal kept %+v", entries[0])
	}
	if entries[3].DeviceID != "mine" || entries[3].IP != "203.0.113.9" || entries[3].By != "phone-1" || entries[3].UserAgent == "" {
		t.Fatalf("approval kept %+v", entries[3])
	}
}
