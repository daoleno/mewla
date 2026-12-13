package screen

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"time"
)

// Backend is one platform's screen: what it can do, the permissions it needs,
// and live sessions that capture frames and inject input. newBackend picks
// the backend for this build; platforms without one report Unsupported.
type Backend interface {
	// Capability reports support and permission state without prompting.
	Capability(ctx context.Context) Capability
	// RequestPermissions asks the operating system for any missing
	// permission. It may show system prompts on this computer.
	RequestPermissions(ctx context.Context)
	// OpenSettings shows this computer's settings page for one permission.
	OpenSettings(ctx context.Context, permission string) error
	// Confirm asks the person at this computer whether a device may view
	// and control it. It returns false on deny, timeout or no answer.
	Confirm(ctx context.Context, device string) (bool, error)
	// Start begins capturing the main display.
	Start(ctx context.Context) (Session, error)
}

// ErrCaptureStopped means the system ended a running capture, as it does when
// the display goes to sleep.
var ErrCaptureStopped = errors.New("screen capture stopped")

// workerStarter is a backend whose sessions are each Worker's own, such as an
// agent display on Linux: an agent's session starts with StartFor, and a
// session that reads apps reads its own.
type workerStarter interface {
	StartFor(ctx context.Context, worker string) (Session, error)
}

// workerGate is a backend whose person-first rules are each Worker's: Begin
// refuses an action while the person holds or has stopped the Worker, and End
// gives what the person did meanwhile, to tell the agent.
type workerGate interface {
	Begin(worker string) error
	End(worker string) []string
}

// errLinuxViewerText says why a computer whose agents each have a display of
// their own (Linux) has no screen of the person's to view.
const errLinuxViewerText = "On Linux each agent has a display of its own; watch and stop it in Screen"

// appKeyer is a session that can send keys to one app, in front or not.
type appKeyer interface {
	KeyTo(pid int, keysym uint32, down bool) error
}

// displayHolder keeps the display on, which an agent's capture needs: a
// display that sleeps takes the capture with it.
type displayHolder interface{ HoldDisplay(on bool) }

// Capability is a backend's support and permission state.
type Capability struct {
	Supported   bool         `json:"supported"`
	Reason      string       `json:"reason,omitempty"`
	Permissions []Permission `json:"permissions,omitempty"`
}

// Ready reports whether every permission is granted.
func (c Capability) Ready() bool {
	if !c.Supported {
		return false
	}
	for _, p := range c.Permissions {
		if !p.Granted {
			return false
		}
	}
	return true
}

// Permission is one operating-system grant Screen needs.
type Permission struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Granted bool   `json:"granted"`
	// Guidance tells the person at the computer how to grant it.
	Guidance string `json:"guidance,omitempty"`
	// CanOpen means OpenSettings can show the right settings page.
	CanOpen bool `json:"can_open,omitempty"`
	// RestartRequired means the grant exists but takes effect only after
	// Mewla restarts.
	RestartRequired bool `json:"restart_required,omitempty"`
	// State is where the grant stands (PermissionGranted, PermissionOff,
	// PermissionMissing or PermissionRestart); empty where the system can't
	// tell (not a Mac).
	State string `json:"state,omitempty"`
	// RestartFor is why a PermissionRestart waits (restartReason): "grant",
	// given and in effect for a new process; "update", an update replaced the
	// app the host runs, so nothing reads right until Mewla starts again,
	// given or not. Empty for any other state.
	RestartFor string `json:"restart_for,omitempty"`
}

// A permission's state, as macOS holds it for Mewla.
const (
	// PermissionGranted: given and in effect.
	PermissionGranted = "granted"
	// PermissionOff: Mewla is in the permission's list, switched off (or
	// denied when macOS asked).
	PermissionOff = "off"
	// PermissionMissing: Mewla is not in the list for this identity: never
	// asked, its row removed with −, or a row left by another signature of
	// Mewla, which macOS ignores.
	PermissionMissing = "missing"
	// PermissionRestart: given, in effect only for a new Mewla process.
	PermissionRestart = "restart"
)

// hostReplaced: the process macOS charges Mewla's permissions to (Mewla for
// Mac's host) runs an app an update replaced, so no grant reads right until
// Mewla starts again (cmd/mewla app_host.go).
var hostReplaced atomic.Bool

// SetHostReplaced says the app's host runs a replaced app: every grant not
// read as given reads "restart" until Mewla starts again.
func SetHostReplaced(replaced bool) { hostReplaced.Store(replaced) }

// underReplacedHost is a grant's state under a replaced host: anything but
// given needs Mewla to start again before it can be read.
func underReplacedHost(state string, replaced bool) string {
	if replaced && state != PermissionGranted {
		return PermissionRestart
	}
	return state
}

// restartReason is why a grant reads PermissionRestart: base is where it
// stands for this process (permissionState), state what it reads after a
// replaced host (underReplacedHost). "grant" only where it was given before
// the host was considered; "update" where only the replaced host makes it wait,
// which says nothing of whether it is given.
func restartReason(base, state string) string {
	switch {
	case state != PermissionRestart:
		return ""
	case base == PermissionRestart:
		return "grant"
	default:
		return "update"
	}
}

// permissionState is where one grant stands: own is this process's answer,
// live a fresh process's (macOS keeps answering a process from the state it
// started with), listed whether macOS has a row for Mewla at all (true when it
// can't say), stale that this process saw the grant refused to it.
func permissionState(own, live, listed, stale bool) string {
	switch {
	case live && (stale || !own):
		return PermissionRestart
	case live:
		return PermissionGranted
	case listed:
		return PermissionOff
	default:
		return PermissionMissing
	}
}

// displayWoke is when this process last declared activity to wake a
// sleeping display, in Unix nanoseconds. For wakeDeclares after that, input
// may be the wake's, not a person's.
var (
	displayWoke  atomic.Int64
	wakeDeclares = 2 * time.Second
)

// Presence is what an agent needs to know about the person at the computer.
type Presence struct {
	// Locked means the screen is locked, or another user has the console.
	Locked bool
	// Input is when each kind of input a person makes last happened, an
	// agent's own included; zero when unknown. A touch that neither moves
	// the pointer nor clicks, such as a hand resting on a trackpad, and a
	// program declaring activity to wake the display, are not input.
	Input [inputKinds]time.Time
}

// InputKind is one kind of input a person makes.
type InputKind int

const (
	InputKey InputKind = iota
	InputClick
	InputPointer
	InputScroll
	inputKinds
)

func (k InputKind) String() string {
	return [...]string{"key press", "click", "pointer move", "scroll"}[k]
}

// presenceReporter is a backend that can tell. Without one, the screen
// counts as unlocked and nobody as at the computer.
type presenceReporter interface {
	Presence() Presence
}

// Session is one live capture of a display.
type Session interface {
	// Frame blocks until the screen differs from the frame numbered after
	// (0 for the first frame), then returns the newest frame. The image is
	// owned by the caller until the next call.
	Frame(ctx context.Context, after uint64) (Frame, error)
	// Pointer moves the pointer to framebuffer pixel (x, y) with the RFB
	// button mask (1 left, 2 middle, 4 right, 8/16 wheel up/down, 32/64
	// wheel left/right).
	Pointer(x, y int, buttons uint8) error
	// Key presses or releases an X11 keysym.
	Key(keysym uint32, down bool) error
	Close() error
}

// Frame is one captured screen in framebuffer pixels.
type Frame struct {
	Seq   uint64
	Image *image.RGBA
	// At is when the system produced this screen; zero when unknown.
	At time.Time
}

var (
	// ErrUnsupported means this computer has no Screen backend yet.
	ErrUnsupported = errors.New("Screen isn't available on this computer yet")
	// ErrPermissions means a required operating-system permission is missing.
	ErrPermissions = errors.New("Screen needs permissions on this computer")
)

// unsupportedBackend is the backend of every platform without one.
type unsupportedBackend struct{ reason string }

func (b unsupportedBackend) Capability(context.Context) Capability {
	return Capability{Reason: b.reason}
}
func (unsupportedBackend) RequestPermissions(context.Context)         {}
func (unsupportedBackend) OpenSettings(context.Context, string) error { return ErrUnsupported }
func (unsupportedBackend) Confirm(context.Context, string) (bool, error) {
	return false, ErrUnsupported
}
func (unsupportedBackend) Start(context.Context) (Session, error) { return nil, ErrUnsupported }
