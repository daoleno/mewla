//go:build darwin && !screenfake

package screen

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// DisplayID is the made display's number, as a helper answers it.
func (v *virtualDisplay) DisplayID() uint32 { return v.ID }

// heldDisplay is the agent display as the daemon holds it: kept by a helper process (agentdisplayhelper.go), or, when
// none could start, made by the daemon itself (then it goes with the daemon, as before).
type heldDisplay struct {
	ID      uint32
	display madeDisplay
	// adopted: an earlier daemon's display, kept by its helper, perhaps with the windows the person's Chrome kept
	// on it for this daemon.
	adopted bool
}

func (h *heldDisplay) SetMode(w, hgt int, hz float64, hiDPI bool) error {
	return h.display.SetMode(w, hgt, hz, hiDPI)
}

// Close closes the display: nothing is on it any more.
func (h *heldDisplay) Close() { h.display.Close() }

// kept says whether the display outlives this daemon (a helper keeps it).
func (h *heldDisplay) kept() bool {
	_, ok := h.display.(*helperDisplay)
	return ok
}

// detach leaves a helper's display to the helper: the daemon goes, the display and its windows stay.
func (h *heldDisplay) detach() {
	if hd, ok := h.display.(*helperDisplay); ok {
		hd.Detach()
	}
}

// helperStartWait is how long a new helper has to make the display and listen.
var helperStartWait = 8 * time.Second

// heldAgentDisplay attaches to the agent display a helper keeps for the state directory dir (one an earlier daemon
// left, windows and all, or one started now), or makes the display here when no helper can be had.
func heldAgentDisplay(dir string) (*heldDisplay, error) {
	if dir != "" {
		socket := agentDisplaySocket(dir)
		hd, err := attachAgentDisplay(socket)
		if err == nil {
			logger.Info("took back the agent display a helper kept", slog.Uint64("display", uint64(hd.id)))
			return &heldDisplay{ID: hd.id, display: hd, adopted: true}, nil
		}
		if err := startAgentDisplayHelper(socket); err != nil {
			logger.Warn("couldn't start the agent display's helper, the display goes with this daemon", applog.Err(err))
		} else {
			for deadline := time.Now().Add(helperStartWait); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
				if hd, err := attachAgentDisplay(socket); err == nil {
					return &heldDisplay{ID: hd.id, display: hd}, nil
				}
			}
			logger.Warn("the agent display's helper didn't answer, the display goes with this daemon", slog.Duration("wait", helperStartWait))
		}
	}
	vd, err := newVirtualDisplayUpTo(agentDisplayName, agentDisplayProduct, agentDisplayW, agentDisplayH, agentDisplayMaxPixels, agentDisplayMaxPixels, 60, false)
	if err != nil {
		return nil, err
	}
	return &heldDisplay{ID: vd.ID, display: vd}, nil
}

// startAgentDisplayHelper starts this program as the agent display's helper, in a session of its own (no signal of
// the daemon's, and no end of its, reaches it), writing to a log beside the socket.
func startAgentDisplayHelper(socket string) error {
	if err := privateSocketDir(filepath.Dir(socket)); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := socket + ".log"
	spec, err := json.Marshal(agentDisplayHelperSpec{Socket: socket, LingerMS: agentDisplayHelperLinger.Milliseconds(), Log: logPath})
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), agentDisplayHelperEnv+"="+string(spec))
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("couldn't start the agent display's helper: %w", err)
	}
	go func() { _ = cmd.Wait() }() // reaped while this daemon lives; it outlives the daemon otherwise
	logger.Info("started the agent display's helper", slog.Int("pid", cmd.Process.Pid))
	return nil
}

// privateSocketDir makes the socket's directory, the user's own.
func privateSocketDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return fmt.Errorf("%s is not this user's directory", dir)
	}
	return os.Chmod(dir, 0o700)
}

// RunAgentDisplayHelperIfAsked runs this process as the agent display's helper when it was started as one, and says
// so; the caller then exits.
func RunAgentDisplayHelperIfAsked() bool {
	raw := os.Getenv(agentDisplayHelperEnv)
	if raw == "" {
		return false
	}
	_ = os.Unsetenv(agentDisplayHelperEnv)
	var spec agentDisplayHelperSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil || spec.Socket == "" {
		fmt.Fprintln(os.Stderr, "bad agent display helper spec")
		return true
	}
	if spec.Log != "" {
		if f, err := os.OpenFile(spec.Log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			os.Stdout, os.Stderr = f, f
		}
	}
	say := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
	}
	if err := runAgentDisplayHelper(spec, say); err != nil {
		say("ended: %v", err)
	}
	return true
}

func runAgentDisplayHelper(spec agentDisplayHelperSpec, say func(string, ...any)) error {
	// One helper a socket: a second (two daemons starting at once) leaves it to the first.
	lock, err := os.OpenFile(spec.Socket+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another helper keeps this display")
	}
	vd, err := newVirtualDisplayUpTo(agentDisplayName, agentDisplayProduct, agentDisplayW, agentDisplayH, agentDisplayMaxPixels, agentDisplayMaxPixels, 60, false)
	if err != nil {
		return err
	}
	listed := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, ok := listedDisplay(vd.ID); ok {
			listed = true
			break
		}
	}
	if !listed {
		vd.Close()
		return errors.New("the new display never appeared")
	}
	_ = os.Remove(spec.Socket)
	ln, err := net.Listen("unix", spec.Socket)
	if err != nil {
		vd.Close()
		return err
	}
	_ = os.Chmod(spec.Socket, 0o600)
	linger := time.Duration(spec.LingerMS) * time.Millisecond
	if linger <= 0 {
		linger = agentDisplayHelperLinger
	}
	say("keeping display %d (pid %d), linger %s", vd.ID, os.Getpid(), linger)
	serveAgentDisplay(ln, vd, linger)
	_ = os.Remove(spec.Socket)
	say("closed display %d", vd.ID)
	return nil
}
