//go:build darwin && !screenfake

package screen

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// Each phone-shaped desktop is made by a process of its own. In one process the window server took the first layout
// and then, from some later one on, refused every other with 1001 (kCGErrorIllegalArgument) until the process
// ended: the new virtual display stayed out of the active list for seconds or for good, and whichever way the layout
// was undone in between (restore first, release first, twice, a longer gap, one pinned thread, a new serial number)
// made no difference (a MacBook, 11-30: the first layout of a fresh process worked every time, 12 of 12; a later one
// failed 14 of 15 once it had started to). A daemon is one process for weeks, so it made the owner's views fail
// after the first. The helper is this same program started with phoneLayoutEnv set: it makes the layout, says what
// it made on stdout, and holds it until its stdin ends (the daemon closed it, or died) or it is told to stop; then
// it undoes the layout and puts the windows back. The change is for the helper's app only, so killing the helper
// puts the desktop back too.

// phoneLayoutEnv is "WxH" for a process that is a phone layout helper, and nothing else, as the keeper's spec is.
const phoneLayoutEnv = "MEWLA_PHONE_LAYOUT"

var (
	// phoneLayoutStartWait is how long a helper has to lay the desktop out (a sleeping display is woken first).
	phoneLayoutStartWait = 30 * time.Second
	// phoneLayoutCloseWait is how long it has to put the desktop and the windows back before it is killed.
	phoneLayoutCloseWait = 20 * time.Second
)

// displaysSettleWait is how long a failed helper's layout may take to undo before the screen is shown as it is anyway.
var displaysSettleWait = 3 * time.Second

// settleDisplays waits, at most wait, for the window server to show the displays it showed before the helper
// started (want). A helper that dies part way leaves it undoing the layout for a moment (a macOS runner, 12-01:
// the main display at 1920x1080 and the dead helper's display still there for about 0.1 s), and a capture started
// in that moment keeps its size: the screen as it is came out stretched.
func settleDisplays(want []displayInfo, wait time.Duration) {
	if want == nil {
		return
	}
	deadline := time.Now().Add(wait)
	for {
		now, err := activeDisplays()
		if err != nil || sameDisplays(now, want) {
			return
		}
		if time.Now().After(deadline) {
			logger.Warn("the displays didn't settle after the layout helper failed", slog.Duration("wait", wait), slog.String("displays", describeDisplays()))
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// phoneHello is the helper's one line of news.
type phoneHello struct {
	ID      uint32   `json:"id,omitempty"`
	Mirrors []uint32 `json:"mirrors,omitempty"`
	Fitted  int      `json:"fitted,omitempty"`
	Error   string   `json:"error,omitempty"`
	Asleep  bool     `json:"asleep,omitempty"`
}

// phoneDisplay is a phone-shaped desktop made by a helper process, until Close.
type phoneDisplay struct {
	id      uint32
	mirrors []uint32
	fitted  int
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	done    chan struct{}
	once    sync.Once
	// before is what the window server showed before this layout, to wait for again once it has gone.
	before []displayInfo
}

// newPhoneDisplay has a helper make the desktop w x h points of the phone's view (each doubled) and every other
// display a mirror of it. An error leaves the desktop as it was.
func newPhoneDisplay(w, h int) (*phoneDisplay, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("the phone's view has no size")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// What the window server shows now, to wait for again should the helper fail part way.
	before, _ := activeDisplays()
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%dx%d", phoneLayoutEnv, w, h))
	cmd.Stderr = os.Stderr
	// Its own process group: the daemon's signals are not the helper's, which ends when its stdin does.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("couldn't start the layout helper: %w", err)
	}
	reader := bufio.NewReader(stdout)
	type answer struct {
		hello phoneHello
		err   error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := reader.ReadBytes('\n')
		var hello phoneHello
		if err == nil {
			err = json.Unmarshal(line, &hello)
		}
		got <- answer{hello, err}
	}()
	var hello phoneHello
	select {
	case a := <-got:
		if a.err != nil {
			stdin.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			settleDisplays(before, displaysSettleWait)
			return nil, fmt.Errorf("the layout helper ended without a layout: %w", a.err)
		}
		hello = a.hello
	case <-time.After(phoneLayoutStartWait):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		settleDisplays(before, displaysSettleWait)
		return nil, errors.New("the layout helper took too long")
	}
	if hello.Error != "" {
		stdin.Close()
		_ = cmd.Wait()
		settleDisplays(before, displaysSettleWait)
		if hello.Asleep {
			return nil, ErrShapeDisplayAsleep
		}
		return nil, errors.New(hello.Error)
	}
	p := &phoneDisplay{id: hello.ID, mirrors: hello.Mirrors, fitted: hello.Fitted, cmd: cmd, stdin: stdin, done: make(chan struct{}), before: before}
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// ID is the phone-shaped display's number, the one to capture.
func (p *phoneDisplay) ID() uint32 { return p.id }

// Close has the helper put the desktop and the windows back, and waits for it; one that doesn't is killed, which
// puts the desktop back (the layout was made for its app only) but not the windows.
func (p *phoneDisplay) Close() {
	p.once.Do(func() {
		_ = p.stdin.Close()
		select {
		case <-p.done:
		case <-time.After(phoneLayoutCloseWait):
			logger.Warn("the phone layout helper didn't put the desktop back, stopping it", slog.Duration("wait", phoneLayoutCloseWait))
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
}

// RunPhoneLayoutIfAsked runs this process as a phone layout helper when it was started as one, and says so; the
// caller then exits.
func RunPhoneLayoutIfAsked() bool {
	spec := os.Getenv(phoneLayoutEnv)
	if spec == "" {
		return false
	}
	_ = os.Unsetenv(phoneLayoutEnv)
	say := func(h phoneHello) { _ = json.NewEncoder(os.Stdout).Encode(h) }
	var w, h int
	if n, err := fmt.Sscanf(spec, "%dx%d", &w, &h); err != nil || n != 2 {
		say(phoneHello{Error: fmt.Sprintf("bad layout size %q", spec)})
		return true
	}
	layout, err := layOutPhone(w, h)
	if err != nil {
		say(phoneHello{Error: err.Error(), Asleep: errors.Is(err, ErrShapeDisplayAsleep)})
		return true
	}
	say(phoneHello{ID: layout.ID(), Mirrors: layout.mirrors, Fitted: layout.fitted})
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(ended)
	}()
	select {
	case <-ended:
	case <-stop:
	}
	layout.Close()
	return true
}
