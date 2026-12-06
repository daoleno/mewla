package applog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type safeBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}
func (b *safeBuf) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buf.String() }

var base = time.Date(2026, 3, 4, 17, 24, 43, 0, time.UTC)

func setup(t *testing.T, cfg Config) (*safeBuf, *clock) {
	t.Helper()
	out := &safeBuf{}
	c := &clock{t: base}
	cfg.Console = out
	cfg.Now = c.now
	Setup(cfg)
	t.Cleanup(func() { Setup(FromEnv(nil)) })
	return out, c
}

func TestTextLineIsAlignedAndPlain(t *testing.T) {
	out, _ := setup(t, Config{})
	Component("brain").Warn("durable Work change failed", Session("s-1"), Work("w-2"), Err(errors.New("disk full")))
	got := out.String()
	if !strings.HasSuffix(got, "\n") || strings.Count(got, "\n") != 1 {
		t.Fatalf("one line expected, got %q", got)
	}
	for _, want := range []string{"WARN ", "brain", "durable Work change failed", "session=s-1", "work=w-2", `err="disk full"`} {
		if !strings.Contains(got, want) {
			t.Errorf("line %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "\x1b[") {
		t.Errorf("no color expected without Color: %q", got)
	}
	if !strings.HasPrefix(got, base.Format("15:04:05")+" WARN  brain") {
		t.Errorf("time level component columns: %q", got)
	}
}

func TestColorOnlyWhenAsked(t *testing.T) {
	out, _ := setup(t, Config{Color: true})
	Component("server").Error("listen failed", Err(errors.New("address in use")))
	got := out.String()
	if !strings.Contains(got, "\x1b[1;31mERROR\x1b[0m") {
		t.Errorf("error level should be bold red: %q", got)
	}
	if strings.Contains(got, "{") {
		t.Errorf("console line must not be JSON: %q", got)
	}
}

func TestJSONLine(t *testing.T) {
	out, _ := setup(t, Config{ConsoleFormat: FormatJSON})
	Component("watcher").Info("agent found", Session("s-9"), slog.Int("count", 3))
	var m map[string]any
	if err := json.Unmarshal([]byte(out.String()), &m); err != nil {
		t.Fatalf("not json: %v: %q", err, out.String())
	}
	if m["level"] != "info" || m["component"] != "watcher" || m["msg"] != "agent found" || m["session"] != "s-9" || m["count"] != "3" {
		t.Errorf("fields: %v", m)
	}
	if _, ok := m["time"].(string); !ok {
		t.Errorf("time missing: %v", m)
	}
}

func TestDebugIsOffByDefaultAndOnWithLevel(t *testing.T) {
	out, _ := setup(t, Config{})
	Component("x").Debug("tick")
	if out.String() != "" {
		t.Fatalf("debug printed at info level: %q", out.String())
	}
	SetLevel(slog.LevelDebug)
	Component("x").Debug("tick")
	if !strings.Contains(out.String(), "DEBUG") {
		t.Fatalf("debug missing: %q", out.String())
	}
}

func TestComponentMadeBeforeSetupStillUsesTheLiveSink(t *testing.T) {
	early := Component("early")
	out, _ := setup(t, Config{NoTime: true})
	early.Info("hello")
	if !strings.Contains(out.String(), "early") || !strings.Contains(out.String(), "hello") {
		t.Fatalf("early logger bypassed Setup: %q", out.String())
	}
}

func TestJoinedErrorFoldsToOneLine(t *testing.T) {
	var errs []error
	for _, id := range []string{"rw-03b74bf15868d98964", "rw-0852abb148d16b2ef3", "rw-17948578a2526f06a1"} {
		errs = append(errs, fmt.Errorf("the program in this Session has ended: %s", id))
	}
	errs = append(errs, errors.New("host lane stalled"))
	out, _ := setup(t, Config{NoTime: true})
	Component("brain").Warn("reconciliation failed", Err(errors.Join(errs...)))
	got := out.String()
	if strings.Count(got, "\n") != 1 {
		t.Fatalf("one line expected: %q", got)
	}
	if !strings.Contains(got, "the program in this Session has ended: rw-03b74bf15868d98964 (and 2 more like it)") || !strings.Contains(got, "host lane stalled") {
		t.Errorf("fold: %q", got)
	}
}

func TestRepeatedLineIsCollapsedWithCount(t *testing.T) {
	out, c := setup(t, Config{NoTime: true, Window: time.Hour})
	l := Component("brain")
	for i := 0; i < 5; i++ {
		l.Warn("probe ambiguous", Session("s-1"))
		c.add(time.Second)
	}
	l.Warn("probe ambiguous", Session("s-2"))
	if n := strings.Count(out.String(), "probe ambiguous"); n != 2 {
		t.Fatalf("first of each distinct line only, got %d:\n%s", n, out.String())
	}
	Flush()
	if !strings.Contains(out.String(), "session=s-1  … ×4") {
		t.Fatalf("count line missing:\n%s", out.String())
	}
}

func TestRepeatCountFlushesOnTimerAndAfterWindowPrintsAgain(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true, Window: 40 * time.Millisecond})
	l := Component("push")
	l.Info("registered")
	l.Info("registered")
	l.Info("registered")
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(out.String(), "×2") {
		if time.Now().After(deadline) {
			t.Fatalf("timer never flushed the count:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSecretsAreNeverPrinted(t *testing.T) {
	secrets := []string{
		"abcd1234efgh5678",
		"sk-abcdefghijklmnopqrstuvwx",
		"xoxb-1234567890-abcdefghij",
		"ghp_abcdefghijklmnopqrstuvwxyz0123",
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	out, _ := setup(t, Config{NoTime: true})
	l := Component("auth")
	l.Info("request Authorization: Bearer "+secrets[0], slog.String("token", secrets[0]))
	l.Info("key " + secrets[1] + " and " + secrets[2] + " and " + secrets[3])
	l.Info("jwt "+secrets[4], slog.String("api_key", secrets[0]), slog.String("cookie", "a=b"))
	l.Info("hex "+secrets[5], Err(fmt.Errorf("dial https://u:hunter2pass@host/x?token=%s&ok=1 failed", secrets[0])))
	l.Info("open mewla://settings?p=AAAABBBBCCCC")
	log.Printf("legacy: password=%s", secrets[0])
	got := out.String()
	for _, secret := range append(secrets, "hunter2pass", "AAAABBBBCCCC", "a=b") {
		if strings.Contains(got, secret) {
			t.Errorf("secret %q leaked:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "ok=1") {
		t.Errorf("harmless query parameter lost:\n%s", got)
	}
}

func TestSecretKeyNames(t *testing.T) {
	for key, want := range map[string]bool{
		"token": true, "access_token": true, "Authorization": true, "password": true, "secret": true,
		"api_key": true, "key": true, "cookie": true, "client_secret": true,
		"token_count": false, "has_token": false, "session": false, "work": false, "err": false, "keyboard": false,
	} {
		if secretKey(key) != want {
			t.Errorf("secretKey(%q) = %v, want %v", key, !want, want)
		}
	}
}

func TestStdlibLogIsMappedToLevelAndComponent(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true})
	log.Printf("WARN watch: judgment failed: %v", errors.New("boom"))
	log.Printf("brain Work progress judged ($0.04)")
	log.Printf("push registered device=d1 live_state=true")
	log.Printf("ERROR calendar: save: %v", errors.New("disk"))
	log.Printf("plain line without a prefix")
	log.Print("two\nlines")
	want := []string{
		"WARN  watch      judgment failed: boom",
		"INFO  brain      Work progress judged ($0.04)",
		"INFO  push       registered device=d1 live_state=true",
		"ERROR calendar   save: disk",
		"INFO  daemon     plain line without a prefix",
		"INFO  daemon     two; lines",
	}
	got := out.String()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	if strings.Count(got, "\n") != 6 {
		t.Errorf("six lines expected:\n%s", got)
	}
}

func TestFileSinkIsPlainTextWithDate(t *testing.T) {
	file := &safeBuf{}
	out, _ := setup(t, Config{Color: true})
	AttachFile(file, true)
	Component("brain").Info("started")
	if !strings.Contains(file.String(), "2026-") || strings.Contains(file.String(), "\x1b[") {
		t.Errorf("file line: %q", file.String())
	}
	if !strings.Contains(out.String(), "started") {
		t.Errorf("console lost the line: %q", out.String())
	}
	AttachFile(file, false)
	Component("brain").Info("only in the file")
	if strings.Contains(out.String(), "only in the file") || !strings.Contains(file.String(), "only in the file") {
		t.Errorf("console must go quiet when the file takes over")
	}
}

func TestLongTextIsCut(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true})
	Component("x").Info("dump", slog.String("body", strings.Repeat("a", 5000)))
	if len(out.String()) > 2000 || !strings.Contains(out.String(), "…") {
		t.Errorf("value not cut: %d bytes", len(out.String()))
	}
}

func TestChangesLogsOncePerChange(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true})
	var c Changes
	l := Component("server")
	failing := func(ids ...string) error {
		var errs []error
		for _, id := range ids {
			errs = append(errs, fmt.Errorf("the program in this Session has ended: rw-%s", id))
		}
		return errors.Join(errs...)
	}
	for _, ids := range [][]string{{"aaaaaaaa11"}, {"bbbbbbbb22"}, {"cccccccc33"}} {
		c.Err(l, slog.LevelWarn, "reconcile", "reconciliation failed", failing(ids...))
	}
	if n := strings.Count(out.String(), "reconciliation failed"); n != 1 {
		t.Fatalf("same failure with new ids must log once, got %d:\n%s", n, out.String())
	}
	c.Err(l, slog.LevelWarn, "reconcile", "reconciliation failed", errors.New("disk full"))
	if n := strings.Count(out.String(), "reconciliation failed"); n != 2 {
		t.Fatalf("a different failure logs again, got %d", n)
	}
	if !c.Cleared("reconcile") || c.Cleared("reconcile") {
		t.Fatal("Cleared reports the first clear only")
	}
}

func TestFatalExitsWithTheCause(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true})
	code := -1
	exit = func(c int) { code = c }
	t.Cleanup(func() { exit = os.Exit })
	Fatal("mewla-relay", "cannot start", errors.New("port in use"))
	if code != 1 || !strings.Contains(out.String(), "ERROR mewla-relay") || !strings.Contains(out.String(), `err="port in use"`) {
		t.Fatalf("code %d, out %q", code, out.String())
	}
}

func TestCountIsWrittenBeforeTheNextOccurrenceWhenTheWindowEndedQuietly(t *testing.T) {
	out, c := setup(t, Config{NoTime: true, Window: time.Minute})
	l := Component("brain")
	l.Warn("probe ambiguous")
	c.add(10 * time.Second)
	l.Warn("probe ambiguous")
	l.Warn("probe ambiguous")
	c.add(2 * time.Minute) // the real timer has not run: fake clock only
	l.Warn("probe ambiguous")
	got := out.String()
	counted := strings.Index(got, "× 2")
	if counted < 0 {
		counted = strings.Index(got, "×2")
	}
	if counted < 0 || strings.Count(got, "probe ambiguous") != 3 {
		t.Fatalf("want first, ×2, then the new first line:\n%s", got)
	}
}

func TestFlagsNamedLikeSecretsStayReadable(t *testing.T) {
	out, _ := setup(t, Config{NoTime: true})
	Component("push").Info("registered device=d1 live_state=true token=true", slog.Bool("token_present", true))
	if !strings.Contains(out.String(), "token=true") || !strings.Contains(out.String(), "token_present=true") {
		t.Fatalf("flags were redacted: %q", out.String())
	}
}
