//go:build darwin && !screenfake

package screen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/macapp"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The macOS backend captures the main display with ScreenCaptureKit and
// injects input with CGEvent, through purego so release builds stay
// cross-compiled without cgo. It needs Screen Recording and Accessibility.

func newBackend() Backend {
	return &macBackend{stale: map[string]bool{}, asked: map[string]time.Time{}, listedBefore: map[string]bool{}, display: keeper{command: keepDisplayCommand}}
}

// macBackend tracks permissions granted while Mewla runs that this process
// still can't use: macOS applies some grants only to a new process.
type macBackend struct {
	mu      sync.Mutex
	stale   map[string]bool
	guiding bool
	// asked is when this daemon made macOS's request for each permission
	// (settings_ask.go): macOS shows its dialog once, and a press again while it
	// is up opens nothing under it.
	asked map[string]time.Time
	// listedBefore is whether macOS listed Mewla for each permission before
	// RequestPermissions asked (guideOpens).
	listedBefore map[string]bool
	restart      func()
	display      keeper
	// agentDisp is the display agents' apps wait on (see parking.go).
	agentDisp agentDisplay
}

func (b *macBackend) HoldDisplay(on bool) { b.display.set(on) }

// SetRestart lets the backend restart Mewla once every grant is in place but
// this process can't use one yet.
func (b *macBackend) SetRestart(restart func()) {
	b.mu.Lock()
	b.restart = restart
	b.mu.Unlock()
}

const (
	permScreenRecording = "screen_recording"
	permAccessibility   = "accessibility"
)

// mac holds the system functions, loaded once.
var mac struct {
	once sync.Once
	err  error

	CGPreflightScreenCaptureAccess func() bool
	CGRequestScreenCaptureAccess   func() bool
	AXIsProcessTrusted             func() bool
	AXIsProcessTrustedWithOptions  func(options objc.ID) bool
	CGMainDisplayID                func() uint32
	CGDisplayIsAsleep              func(display uint32) bool

	CGEventSourceCreate             func(state int32) uintptr
	CGEventCreateMouseEvent         func(source uintptr, kind uint32, at cgPoint, button uint32) uintptr
	CGEventCreateKeyboardEvent      func(source uintptr, code uint16, down bool) uintptr
	CGEventCreateScrollWheelEvent2  func(source uintptr, units uint32, count uint32, wheel1, wheel2, wheel3 int32) uintptr
	CGEventSetFlags                 func(event uintptr, flags uint64)
	CGEventSetLocation              func(event uintptr, at cgPoint)
	CGEventSetIntegerValueField     func(event uintptr, field uint32, value int64)
	CGEventKeyboardSetUnicodeString func(event uintptr, length uint64, text *uint16)
	CGEventPost                     func(tap uint32, event uintptr)
	CFRelease                       func(ref uintptr)
	// TCCAccessPreflight (TCC.framework, private; nil when absent) tells a
	// row switched off (1) from no row at all (2), which the public checks
	// can't: 0 is granted.
	TCCAccessPreflight func(service objc.ID, options uintptr) int32

	CMSampleBufferGetImageBuffer func(sample uintptr) uintptr
	CVPixelBufferRetain          func(buffer uintptr) uintptr
	CVPixelBufferRelease         func(buffer uintptr)
	CVPixelBufferLockBaseAddress func(buffer uintptr, flags uint64) int32
	CVPixelBufferUnlockBase      func(buffer uintptr, flags uint64) int32
	CVPixelBufferGetBaseAddress  func(buffer uintptr) unsafe.Pointer
	CVPixelBufferGetBytesPerRow  func(buffer uintptr) uint64
	CVPixelBufferGetWidth        func(buffer uintptr) uint64
	CVPixelBufferGetHeight       func(buffer uintptr) uint64

	dispatchQueueCreate func(label string, attr uintptr) uintptr
	poolPush            func() uintptr
	poolPop             func(pool uintptr)
	// msgSendCMTime sends a selector whose one argument is a CMTime.
	msgSendCMTime func(id objc.ID, sel objc.SEL, value cmTime)
}

type cgPoint struct{ X, Y float64 }

type cmTime struct {
	Value     int64
	Timescale int32
	Flags     uint32
	Epoch     int64
}

// captureDisplayID is the display a session captures: the main one, unless
// an agent works on a display of its own.
var captureDisplayID = func() uint32 { return mac.CGMainDisplayID() }

func loadMac() error {
	mac.once.Do(func() { mac.err = loadMacFunctions() })
	return mac.err
}

func loadMacFunctions() error {
	open := func(path string) (uintptr, error) {
		lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return 0, fmt.Errorf("load %s: %w", path, err)
		}
		return lib, nil
	}
	const frameworks = "/System/Library/Frameworks/"
	libs := map[string]uintptr{}
	for _, path := range []string{
		frameworks + "CoreFoundation.framework/CoreFoundation",
		frameworks + "Foundation.framework/Foundation",
		frameworks + "CoreGraphics.framework/CoreGraphics",
		frameworks + "ApplicationServices.framework/ApplicationServices",
		frameworks + "CoreMedia.framework/CoreMedia",
		frameworks + "CoreVideo.framework/CoreVideo",
		frameworks + "ScreenCaptureKit.framework/ScreenCaptureKit",
		"/usr/lib/libSystem.B.dylib",
		"/usr/lib/libobjc.A.dylib",
	} {
		lib, err := open(path)
		if err != nil {
			return err
		}
		libs[path[strings.LastIndex(path, "/")+1:]] = lib
	}
	var missing []string
	bind := func(fn any, lib, name string) {
		if _, err := purego.Dlsym(libs[lib], name); err != nil {
			missing = append(missing, name)
			return
		}
		purego.RegisterLibFunc(fn, libs[lib], name)
	}
	bind(&mac.CGPreflightScreenCaptureAccess, "CoreGraphics", "CGPreflightScreenCaptureAccess")
	bind(&mac.CGRequestScreenCaptureAccess, "CoreGraphics", "CGRequestScreenCaptureAccess")
	bind(&mac.CGMainDisplayID, "CoreGraphics", "CGMainDisplayID")
	bind(&mac.CGDisplayIsAsleep, "CoreGraphics", "CGDisplayIsAsleep")
	bind(&mac.CGEventSourceCreate, "CoreGraphics", "CGEventSourceCreate")
	bind(&mac.CGEventCreateMouseEvent, "CoreGraphics", "CGEventCreateMouseEvent")
	bind(&mac.CGEventCreateKeyboardEvent, "CoreGraphics", "CGEventCreateKeyboardEvent")
	bind(&mac.CGEventCreateScrollWheelEvent2, "CoreGraphics", "CGEventCreateScrollWheelEvent2")
	bind(&mac.CGEventSetFlags, "CoreGraphics", "CGEventSetFlags")
	bind(&mac.CGEventSetLocation, "CoreGraphics", "CGEventSetLocation")
	bind(&mac.CGEventSetIntegerValueField, "CoreGraphics", "CGEventSetIntegerValueField")
	bind(&mac.CGEventKeyboardSetUnicodeString, "CoreGraphics", "CGEventKeyboardSetUnicodeString")
	bind(&mac.CGEventPost, "CoreGraphics", "CGEventPost")
	bind(&mac.AXIsProcessTrusted, "ApplicationServices", "AXIsProcessTrusted")
	bind(&mac.AXIsProcessTrustedWithOptions, "ApplicationServices", "AXIsProcessTrustedWithOptions")
	bind(&mac.CFRelease, "CoreFoundation", "CFRelease")
	bind(&mac.CMSampleBufferGetImageBuffer, "CoreMedia", "CMSampleBufferGetImageBuffer")
	bind(&mac.CVPixelBufferRetain, "CoreVideo", "CVPixelBufferRetain")
	bind(&mac.CVPixelBufferRelease, "CoreVideo", "CVPixelBufferRelease")
	bind(&mac.CVPixelBufferLockBaseAddress, "CoreVideo", "CVPixelBufferLockBaseAddress")
	bind(&mac.CVPixelBufferUnlockBase, "CoreVideo", "CVPixelBufferUnlockBaseAddress")
	bind(&mac.CVPixelBufferGetBaseAddress, "CoreVideo", "CVPixelBufferGetBaseAddress")
	bind(&mac.CVPixelBufferGetBytesPerRow, "CoreVideo", "CVPixelBufferGetBytesPerRow")
	bind(&mac.CVPixelBufferGetWidth, "CoreVideo", "CVPixelBufferGetWidth")
	bind(&mac.CVPixelBufferGetHeight, "CoreVideo", "CVPixelBufferGetHeight")
	bind(&mac.dispatchQueueCreate, "libSystem.B.dylib", "dispatch_queue_create")
	bind(&mac.poolPush, "libobjc.A.dylib", "objc_autoreleasePoolPush")
	bind(&mac.poolPop, "libobjc.A.dylib", "objc_autoreleasePoolPop")
	bind(&mac.msgSendCMTime, "libobjc.A.dylib", "objc_msgSend")
	if len(missing) > 0 {
		// CGEventCreateScrollWheelEvent2 and the capture-access functions
		// arrived in macOS 13 and earlier; anything older lacks them.
		return fmt.Errorf("this version of macOS lacks %s", strings.Join(missing, ", "))
	}
	// Optional: only the states it tells apart depend on it.
	if tcc, err := purego.Dlopen("/System/Library/PrivateFrameworks/TCC.framework/TCC", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
		if _, err := purego.Dlsym(tcc, "TCCAccessPreflight"); err == nil {
			purego.RegisterLibFunc(&mac.TCCAccessPreflight, tcc, "TCCAccessPreflight")
		}
	}
	if objc.GetClass("SCStream") == 0 {
		return errors.New("this version of macOS has no ScreenCaptureKit")
	}
	return nil
}

// withPool runs fn inside an autorelease pool, for Objective-C calls made
// from Go threads. A pool must be popped on the thread that pushed it, so the
// goroutine stays on one thread throughout.
func withPool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The first caller may come before anything loaded the functions (12-01:
	// the agent display's guard, right as the display is made, crashed on a
	// nil push).
	_ = loadMac()
	if mac.poolPush == nil || mac.poolPop == nil {
		fn()
		return
	}
	pool := mac.poolPush()
	defer mac.poolPop(pool)
	fn()
}

var (
	selAlloc    = objc.RegisterName("alloc")
	selNew      = objc.RegisterName("new")
	selRetain   = objc.RegisterName("retain")
	selRelease  = objc.RegisterName("release")
	selCount    = objc.RegisterName("count")
	selObjectAt = objc.RegisterName("objectAtIndex:")
)

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
}

func nsErrorText(err objc.ID) string {
	if err == 0 {
		return "unknown error"
	}
	desc := err.Send(objc.RegisterName("localizedDescription"))
	return objc.Send[string](desc, objc.RegisterName("UTF8String"))
}

// tccServices are the TCC services of the permissions.
var tccServices = map[string]string{
	permScreenRecording: "kTCCServiceScreenCapture",
	permAccessibility:   "kTCCServiceAccessibility",
}

// listedSuffix marks the keys of ProcessPermissions that say whether macOS
// has a row for Mewla at all ("accessibility:listed").
const listedSuffix = ":listed"

// ProcessPermissions reports this process's own view of each permission and
// whether macOS lists Mewla for it; `mewla screen preflight` prints it for the
// daemon.
func ProcessPermissions() map[string]bool {
	if loadMac() != nil {
		return nil
	}
	view := map[string]bool{
		permScreenRecording: mac.CGPreflightScreenCaptureAccess(),
		permAccessibility:   mac.AXIsProcessTrusted(),
	}
	for id, service := range tccServices {
		view[id+listedSuffix] = tccListed(service)
	}
	return view
}

// tccListed is whether macOS has a row for this process's identity in the
// service's list (on or off); true when it can't tell.
func tccListed(service string) bool {
	if mac.TCCAccessPreflight == nil {
		return true
	}
	listed := true
	withPool(func() { listed = mac.TCCAccessPreflight(nsString(service), 0) != 2 })
	return listed
}

// loggedStale notes each permission logged as not yet effective.
var loggedStale sync.Map

// liveMemo keeps the last fresh-process answer for a second: the app's rows,
// a card and a followed grant all read at once, and each read would otherwise
// start a process.
var liveMemo struct {
	sync.Mutex
	at        time.Time
	own, live map[string]bool
}

// livePermissions asks a fresh child process when this one sees a permission
// as missing: macOS keeps answering from the state the process started with.
func livePermissions(ctx context.Context) (own, live map[string]bool) {
	own = ProcessPermissions()
	if own[permScreenRecording] && own[permAccessibility] {
		return own, own
	}
	liveMemo.Lock()
	defer liveMemo.Unlock()
	if time.Since(liveMemo.at) < time.Second && liveMemo.live != nil {
		return own, liveMemo.live
	}
	defer func() { liveMemo.at, liveMemo.live = time.Now(), live }()
	exe, err := os.Executable()
	if err != nil {
		return own, own
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "screen", "preflight").Output()
	if err != nil || json.Unmarshal(out, &live) != nil {
		return own, own
	}
	for id, granted := range live {
		if granted && !own[id] && !strings.HasSuffix(id, listedSuffix) {
			if _, logged := loggedStale.LoadOrStore(id, true); !logged {
				logger.Warn("permission is granted but not yet effective in this process", slog.String("permission", id))
			}
		}
	}
	return own, live
}

func (b *macBackend) Capability(ctx context.Context) Capability {
	if err := loadMac(); err != nil {
		return Capability{Reason: "Screen needs macOS 13 or later (" + err.Error() + ")"}
	}
	own, live := livePermissions(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	permission := func(id, name, guidance string) Permission {
		// Input posted by a process that isn't trusted yet is dropped
		// silently, so a stale Accessibility grant always needs a restart.
		// Capture reports its own failure (b.stale); see Start.
		counts := own[id] || id == permScreenRecording
		listed, known := live[id+listedSuffix]
		base := permissionState(counts, live[id], listed || !known, b.stale[id])
		p := Permission{ID: id, Name: name, Granted: live[id], CanOpen: true, Guidance: guidance,
			State: underReplacedHost(base, hostReplaced.Load())}
		p.RestartFor = restartReason(base, p.State)
		if p.State == PermissionRestart {
			p.Granted, p.RestartRequired = false, true
			p.Guidance = "Allowed. Mewla restarts to apply it."
			if p.RestartFor == "update" {
				p.Guidance = "Mewla was updated. It restarts to read this."
			}
		}
		return p
	}
	entry := listedName()
	return Capability{Supported: true, Permissions: []Permission{
		permission(permScreenRecording, "Screen Recording",
			"In System Settings → Privacy & Security → Screen & System Audio Recording, turn on "+entry+"."),
		permission(permAccessibility, "Accessibility",
			"In System Settings → Privacy & Security → Accessibility, turn on "+entry+"."),
	}}
}

// listedName is what macOS lists this daemon as in Privacy & Security: the app
// it runs in (Mewla for Mac runs it as a child of the app's own executable,
// so both grants belong to the app; boot install's Mewla.app is its own), or,
// run from anywhere else, the executable or the terminal that started it.
func listedName() string {
	executable, err := os.Executable()
	if err != nil {
		return "mewla"
	}
	if name := containingApp(executable); name != "" {
		return name
	}
	return "mewla (or the terminal app that runs it)"
}

// containingApp is the name of the .app an executable sits in, or "".
func containingApp(executable string) string {
	for dir := filepath.Dir(executable); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".app") {
			return strings.TrimSuffix(filepath.Base(dir), ".app")
		}
	}
	return ""
}

// RequestPermissions guides the person at the computer through the
// permissions Screen still lacks (guide): macOS's own request for each, one at
// a time, and System Settings only for one macOS showed no dialog for
// (guideOpens), never under a dialog of macOS's.
func (b *macBackend) RequestPermissions(context.Context) {
	if loadMac() != nil {
		return
	}
	b.mu.Lock()
	if b.guiding {
		b.mu.Unlock()
		return
	}
	b.guiding = true
	b.mu.Unlock()
	go b.guide()
}

// dialogUp is whether a dialog of macOS's (a permission request) is on screen
// now, by its window's owner; false where the windows cannot be listed.
func dialogUp() bool {
	if !loadApps() {
		return false
	}
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return false
	}
	owners := make([]string, 0, len(onScreen))
	for _, w := range onScreen {
		owners = append(owners, w.Name)
	}
	return dialogOwnerOn(owners)
}

const (
	// guidePrompt is how long macOS's own prompt gets before Mewla opens the
	// settings page itself; macOS prompts only once and may just list Mewla.
	guidePrompt   = 8 * time.Second
	guideInterval = 2 * time.Second
	guideLimit    = 10 * time.Minute
)

// guide opens the settings page of each missing permission in turn, so the
// person at the computer only turns switches on, and restarts Mewla when the
// grants are in place but this process still can't use them.
func (b *macBackend) guide() {
	defer func() {
		b.mu.Lock()
		b.guiding = false
		b.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), guideLimit)
	defer cancel()
	// This guide's own requests (when each was made) and the dialogs it saw
	// after them, by permission.
	askedAt := map[string]time.Time{}
	dialogSeen := map[string]bool{}
	opened := map[string]bool{}
	for {
		own, live := livePermissions(ctx)
		var missings []string
		for _, id := range []string{permScreenRecording, permAccessibility} {
			if !live[id] {
				missings = append(missings, id)
			}
		}
		if len(missings) == 0 {
			if own[permAccessibility] && (own[permScreenRecording] || b.captureAllowed(ctx)) {
				return
			}
			b.mu.Lock()
			restart := b.restart
			if restart == nil && !own[permScreenRecording] {
				b.stale[permScreenRecording] = true
			}
			b.mu.Unlock()
			if restart != nil {
				logger.Info("permissions granted, restarting Mewla to apply them")
				restart()
			}
			return
		}
		up := dialogUp()
		asked := map[string]bool{}
		for id := range askedAt {
			asked[id] = true
		}
		// The first missing permission still to deal with; one the person answered is theirs, the next is asked.
		missing := guideTarget(missings, asked, dialogSeen, opened, up)
		if missing == "" {
			select {
			case <-ctx.Done():
				return
			case <-time.After(guideInterval):
			}
			continue
		}
		at, wasAsked := askedAt[missing]
		if guideAsks(missing, wasAsked, up) {
			b.mu.Lock()
			b.listedBefore[missing] = tccListed(tccServices[missing])
			b.asked[missing] = time.Now()
			b.mu.Unlock()
			askedAt[missing] = time.Now()
			logger.Info("permission: Screen's guide asks macOS", slog.String("permission", missing))
			requestPermission(missing)
		} else if !wasAsked && up {
			logger.Info("permission: a dialog of macOS's is up; Screen's guide waits before asking", slog.String("permission", missing))
		}
		if wasAsked && up {
			dialogSeen[missing] = true
		}
		b.mu.Lock()
		before := b.listedBefore[missing]
		b.mu.Unlock()
		// Never under macOS's own dialog, nor after the person answered one: only where it showed none (guideOpens).
		if wasAsked && !opened[missing] && time.Since(at) >= guidePrompt && guideOpens(before, tccListed(tccServices[missing]), time.Since(at), up, dialogSeen[missing]) {
			opened[missing] = true
			pane := map[string]string{permScreenRecording: "Privacy_ScreenCapture", permAccessibility: "Privacy_Accessibility"}[missing]
			if err := b.openPane(ctx, pane); err != nil {
				logger.Warn("couldn't open the settings for a missing permission", slog.String("permission", missing), applog.Err(err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(guideInterval):
		}
	}
}

// captureAllowed reports whether this process may list the displays, the
// first thing capture needs.
func (b *macBackend) captureAllowed(ctx context.Context) bool {
	content, err := shareableContent(ctx)
	if err != nil {
		return false
	}
	content.Send(selRelease)
	return true
}

// shareableContent returns the retained SCShareableContent.
func shareableContent(ctx context.Context) (objc.ID, error) {
	type shareable struct{ content, err objc.ID }
	got := make(chan shareable, 1)
	handler := objc.NewBlock(func(_ objc.Block, content, err objc.ID) {
		if content != 0 {
			content.Send(selRetain)
		}
		got <- shareable{content, err}
	})
	defer handler.Release()
	objc.ID(objc.GetClass("SCShareableContent")).Send(objc.RegisterName("getShareableContentWithCompletionHandler:"), handler)
	select {
	case result := <-got:
		if result.content == 0 {
			return 0, errors.New(nsErrorText(result.err))
		}
		return result.content, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// OpenSettings is a person's Fix for a permission on this Mac (from a phone or
// another computer, or Brain's card): macOS's own request first where Mewla is
// not in the list and has not asked yet, whose dialog leads to System
// Settings; else System Settings on the permission's list (settings_ask.go).
func (b *macBackend) OpenSettings(ctx context.Context, permission string) error {
	pane := map[string]string{permScreenRecording: "Privacy_ScreenCapture", permAccessibility: "Privacy_Accessibility"}[permission]
	if pane == "" {
		return fmt.Errorf("unknown permission %q", permission)
	}
	if b.askFirst(ctx, permission) {
		return nil
	}
	logger.Info("permission: System Settings on the list", slog.String("permission", permission))
	return b.openPane(ctx, pane)
}

func (b *macBackend) openPane(ctx context.Context, pane string) error {
	return exec.CommandContext(ctx, "open", "x-apple.systempreferences:com.apple.preference.security?"+pane).Run()
}

// askFirst makes macOS's request where it comes first; true when nothing
// else should open (its dialog is up).
func (b *macBackend) askFirst(ctx context.Context, permission string) bool {
	service := tccServices[permission]
	if loadMac() != nil || service == "" {
		return false
	}
	b.mu.Lock()
	at, asked := b.asked[permission]
	up := dialogUp()
	step := settingsFirst(tccListed(service), asked, time.Since(at), up)
	if step == settingsRequest {
		b.asked[permission] = time.Now()
	}
	b.mu.Unlock()
	switch step {
	case settingsLeave:
		if up {
			logger.Info("permission: macOS's dialog is up; opening and asking nothing under it", slog.String("permission", permission))
		} else {
			logger.Info("permission: macOS was just asked; opening nothing under its dialog", slog.String("permission", permission))
		}
		return true
	case settingsOpen:
		return false
	}
	logger.Info("permission: asking macOS first", slog.String("permission", permission))
	requestPermission(permission)
	for range 20 {
		if tccListed(service) {
			break
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	listed := tccListed(service)
	logger.Info("permission: after macOS's request", slog.String("permission", permission), slog.Bool("listed", listed))
	return settingsAfterRequest(listed) == settingsLeave
}

// requestPermission is macOS's own request for one permission: it lists Mewla
// (switched off) and shows macOS's dialog, once.
func requestPermission(permission string) {
	switch permission {
	case permScreenRecording:
		mac.CGRequestScreenCaptureAccess()
	case permAccessibility:
		withPool(func() {
			yes := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), true)
			options := objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionaryWithObject:forKey:"), yes, nsString("AXTrustedCheckOptionPrompt"))
			mac.AXIsProcessTrustedWithOptions(options)
		})
	}
}

// Confirm shows a dialog on this Mac; the text travels as an argument, never
// as AppleScript source.
func (b *macBackend) Confirm(ctx context.Context, device string) (bool, error) {
	text := fmt.Sprintf("Allow “%s” to see and control this Mac with Mewla Screen?", device)
	icon, args := "caution", []string{text}
	if path := bundleIcon(); path != "" {
		icon, args = "(POSIX file (item 2 of argv))", append(args, path)
	}
	out, err := exec.CommandContext(ctx, "osascript", append([]string{
		"-e", "on run argv",
		"-e", `display dialog (item 1 of argv) with title "Mewla Screen" buttons {"Don't Allow", "Allow"} default button "Don't Allow" cancel button "Don't Allow" with icon ` + icon + ` giving up after 120`,
		"-e", "end run"}, args...)...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && ctx.Err() == nil {
			return false, nil // Don't Allow
		}
		return false, err
	}
	return strings.Contains(string(out), "button returned:Allow") && !strings.Contains(string(out), "gave up:true"), nil
}

// bundleIcon is Mewla.app's icon when this process runs from the bundle, and
// empty otherwise.
func bundleIcon() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if !strings.HasSuffix(bundle, ".app") || !macapp.Managed(bundle) {
		return ""
	}
	if _, err := os.Stat(macapp.IconPath(bundle)); err != nil {
		return ""
	}
	return macapp.IconPath(bundle)
}

// The stream output class, registered once; outputs maps each instance to
// its session.
var (
	outputClass     objc.Class
	outputClassErr  error
	outputClassOnce sync.Once
	outputsMu       sync.Mutex
	outputs         = map[objc.ID]*macSession{}
)

func registerOutputClass() error {
	outputClassOnce.Do(func() {
		var protocols []*objc.Protocol
		for _, name := range []string{"SCStreamOutput", "SCStreamDelegate"} {
			if p := objc.GetProtocol(name); p != nil {
				protocols = append(protocols, p)
			}
		}
		outputClass, outputClassErr = objc.RegisterClass("MewlaScreenOutput", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
			{
				Cmd: objc.RegisterName("stream:didOutputSampleBuffer:ofType:"),
				Fn: func(self objc.ID, _ objc.SEL, _ objc.ID, sample uintptr, kind int) {
					if kind != 0 { // SCStreamOutputTypeScreen
						return
					}
					outputsMu.Lock()
					s := outputs[self]
					outputsMu.Unlock()
					if s != nil {
						s.deliver(sample)
					}
				},
			},
			{
				Cmd: objc.RegisterName("stream:didStopWithError:"),
				Fn: func(self objc.ID, _ objc.SEL, _ objc.ID, err objc.ID) {
					outputsMu.Lock()
					s := outputs[self]
					outputsMu.Unlock()
					if s != nil {
						s.stopped(fmt.Errorf("%w: %s", ErrCaptureStopped, nsErrorText(err)))
					}
				},
			},
		})
	})
	return outputClassErr
}

func (b *macBackend) Start(ctx context.Context) (Session, error) {
	return b.startOn(ctx, 0)
}

// displayWakeWait is how long a view waits for a sleeping display to turn on.
const displayWakeWait = 3 * time.Second

// awakenDisplay wakes the main display if it sleeps and waits up to d for it to be on. False when it stays off (a
// closed lid with no external display).
func awakenDisplay(d time.Duration) bool {
	if loadMac() != nil || !mac.CGDisplayIsAsleep(mac.CGMainDisplayID()) {
		return true
	}
	WakeDisplay()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if !mac.CGDisplayIsAsleep(mac.CGMainDisplayID()) {
			return true
		}
	}
	return false
}

// startOn captures one display, or the main one (the test hook captureDisplayID
// may change it) when displayID is 0.
func (b *macBackend) startOn(ctx context.Context, displayID uint32) (Session, error) {
	if err := loadMac(); err != nil {
		return nil, ErrUnsupported
	}
	if !b.Capability(ctx).Ready() {
		return nil, ErrPermissions
	}
	if err := registerOutputClass(); err != nil {
		return nil, fmt.Errorf("register stream output: %w", err)
	}
	// Only a sleeping display is woken: declaring activity otherwise
	// would hide a person's input. The picture waits for it: a capture of a
	// display still waking has no frames, and a view that opened with none
	// ended without a picture (11-30, the owner's phone on his MacBook).
	awakenDisplay(displayWakeWait)

	content, err := shareableContent(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reason := err.Error()
		if !mac.CGPreflightScreenCaptureAccess() {
			// Granted for a new process, refused to this one.
			b.mu.Lock()
			b.stale[permScreenRecording] = true
			b.mu.Unlock()
			logger.Warn("capture refused until restart", slog.String("reason", reason))
			return nil, ErrPermissions
		}
		return nil, fmt.Errorf("list displays: %s", reason)
	}
	defer content.Send(selRelease)

	s := &macSession{changed: make(chan struct{}), done: make(chan struct{}), displayID: displayID}
	var startErr error
	withPool(func() { startErr = s.start(ctx, content) })
	if startErr != nil {
		s.Close()
		return nil, startErr
	}
	return s, nil
}

type macSession struct {
	stream, output, source objc.ID
	source0                uintptr
	// displayID is the display captured; 0 is the main one.
	displayID uint32
	input     *macInput
	// filtering is held while what the capture shows changes (Exclude), so the
	// stream is not stopped under it.
	filtering sync.Mutex

	mu     sync.Mutex
	seq    uint64
	latest uintptr // retained CVPixelBuffer
	// latestAt is when latest was delivered.
	latestAt time.Time
	err      error
	changed  chan struct{}
	done     chan struct{}
	closed   bool
	image    *image.RGBA
}

func (s *macSession) start(ctx context.Context, content objc.ID) error {
	displays := content.Send(objc.RegisterName("displays"))
	main := s.displayID
	if main == 0 {
		main = captureDisplayID()
	}
	var display objc.ID
	for i := uint64(0); i < objc.Send[uint64](displays, selCount); i++ {
		d := displays.Send(selObjectAt, i)
		if objc.Send[uint32](d, objc.RegisterName("displayID")) == main {
			display = d
		}
	}
	if display == 0 {
		return errors.New("the main display isn't available for capture")
	}
	// Capture in points: a Retina screen at its logical size keeps frames
	// small, and framebuffer pixels map 1:1 to event coordinates.
	width := objc.Send[int64](display, objc.RegisterName("width"))
	height := objc.Send[int64](display, objc.RegisterName("height"))
	s.input = newMacInput(1)
	// Another display than the main one is placed elsewhere in the global
	// space: event points are its pixels plus where it starts.
	if main != mac.CGMainDisplayID() {
		if displays, err := activeDisplays(); err == nil {
			for _, d := range displays {
				if d.ID == main {
					s.input.origin = d.Bounds.Min
				}
			}
		}
	}

	empty := objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("array"))
	filter := objc.ID(objc.GetClass("SCContentFilter")).Send(selAlloc).Send(objc.RegisterName("initWithDisplay:excludingWindows:"), display, empty)
	defer filter.Send(selRelease)
	config := objc.ID(objc.GetClass("SCStreamConfiguration")).Send(selNew)
	defer config.Send(selRelease)
	config.Send(objc.RegisterName("setWidth:"), uint64(width))
	config.Send(objc.RegisterName("setHeight:"), uint64(height))
	config.Send(objc.RegisterName("setPixelFormat:"), uint32(0x42475241)) // 'BGRA'
	// A phone's view draws the pointer itself, at finger speed: its picture leaves the cursor out (one arrow, never two).
	config.Send(objc.RegisterName("setShowsCursor:"), cursorShown(ctx))
	config.Send(objc.RegisterName("setQueueDepth:"), int64(4))
	mac.msgSendCMTime(config, objc.RegisterName("setMinimumFrameInterval:"), cmTime{Value: 1, Timescale: 30, Flags: 1})

	s.output = objc.ID(outputClass).Send(selNew)
	outputsMu.Lock()
	outputs[s.output] = s
	outputsMu.Unlock()

	s.stream = objc.ID(objc.GetClass("SCStream")).Send(selAlloc).Send(objc.RegisterName("initWithFilter:configuration:delegate:"), filter, config, s.output)
	if s.stream == 0 {
		return errors.New("create screen stream")
	}
	queue := mac.dispatchQueueCreate("mewla.screen", 0)
	var addErr objc.ID
	if !objc.Send[bool](s.stream, objc.RegisterName("addStreamOutput:type:sampleHandlerQueue:error:"), s.output, int64(0), queue, unsafe.Pointer(&addErr)) {
		return fmt.Errorf("add stream output: %s", nsErrorText(addErr))
	}
	started := make(chan objc.ID, 1)
	handler := objc.NewBlock(func(_ objc.Block, err objc.ID) {
		if err != 0 {
			err.Send(selRetain)
		}
		started <- err
	})
	defer handler.Release()
	s.stream.Send(objc.RegisterName("startCaptureWithCompletionHandler:"), handler)
	select {
	case err := <-started:
		if err != 0 {
			defer err.Send(selRelease)
			return fmt.Errorf("start screen capture: %s", nsErrorText(err))
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	s.source0 = mac.CGEventSourceCreate(0) // combined session state
	return nil
}

// deliver keeps the newest frame; it runs on the capture queue.
func (s *macSession) deliver(sample uintptr) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("capture callback panicked", slog.Any("panic", r))
		}
	}()
	buffer := mac.CMSampleBufferGetImageBuffer(sample)
	if buffer == 0 {
		return // an idle or blank frame carries no image
	}
	mac.CVPixelBufferRetain(buffer)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		mac.CVPixelBufferRelease(buffer)
		return
	}
	previous := s.latest
	s.latest = buffer
	s.latestAt = time.Now()
	s.seq++
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	if previous != 0 {
		mac.CVPixelBufferRelease(previous)
	}
}

func (s *macSession) stopped(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

func (s *macSession) Frame(ctx context.Context, after uint64) (Frame, error) {
	for {
		s.mu.Lock()
		if s.err != nil {
			err := s.err
			s.mu.Unlock()
			return Frame{}, err
		}
		if s.seq > after && s.latest != 0 {
			buffer, seq, at := s.latest, s.seq, s.latestAt
			mac.CVPixelBufferRetain(buffer)
			s.mu.Unlock()
			img := s.copy(buffer)
			mac.CVPixelBufferRelease(buffer)
			return Frame{Seq: seq, Image: img, At: at}, nil
		}
		wait := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		case <-s.done:
			return Frame{}, errors.New("screen capture closed")
		case <-wait:
		}
	}
}

func (s *macSession) copy(buffer uintptr) *image.RGBA {
	const readOnly = 1
	mac.CVPixelBufferLockBaseAddress(buffer, readOnly)
	defer mac.CVPixelBufferUnlockBase(buffer, readOnly)
	w, h := int(mac.CVPixelBufferGetWidth(buffer)), int(mac.CVPixelBufferGetHeight(buffer))
	stride := int(mac.CVPixelBufferGetBytesPerRow(buffer))
	if s.image == nil || s.image.Rect.Dx() != w || s.image.Rect.Dy() != h {
		s.image = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	base := mac.CVPixelBufferGetBaseAddress(buffer)
	if base == nil {
		return s.image
	}
	copyBGRA(s.image, unsafe.Slice((*byte)(base), stride*h), stride)
	return s.image
}

// CGEventType values.
var (
	macDownTypes = [3]uint32{1, 3, 25} // left, right, other
	macUpTypes   = [3]uint32{2, 4, 26} // left, right, other
	macDragTypes = [3]uint32{6, 7, 27} // left, right, other
)

const (
	cgEventMouseMoved      = 5
	cgMouseClickStateField = 1
	cgHIDEventTap          = 0
	cgScrollUnitLine       = 1
)

// post sends events to the whole computer, or with a pid only to that app,
// which needs not be in front.
func (s *macSession) post(events []macEvent, pid int) {
	deliver := func(event uintptr) { mac.CGEventPost(cgHIDEventTap, event) }
	if pid != 0 {
		toPid := eventPostToPid()
		deliver = func(event uintptr) { toPid(int32(pid), event) }
	}
	for _, e := range events {
		var event uintptr
		switch e.Kind {
		case macMouseMove:
			event = mac.CGEventCreateMouseEvent(s.source0, cgEventMouseMoved, cgPoint{e.X, e.Y}, 0)
		case macMouseDown, macMouseUp, macMouseDrag:
			types := map[macEventKind][3]uint32{macMouseDown: macDownTypes, macMouseUp: macUpTypes, macMouseDrag: macDragTypes}[e.Kind]
			event = mac.CGEventCreateMouseEvent(s.source0, types[e.Button], cgPoint{e.X, e.Y}, uint32(e.Button))
			if event != 0 && e.Clicks > 0 {
				mac.CGEventSetIntegerValueField(event, cgMouseClickStateField, int64(e.Clicks))
			}
		case macScroll, macScrollPixels:
			unit := uint32(cgScrollUnitLine)
			if e.Kind == macScrollPixels {
				unit = cgScrollUnitPixel
			}
			event = mac.CGEventCreateScrollWheelEvent2(s.source0, unit, 2, e.Lines[0], e.Lines[1], 0)
			if event != 0 {
				mac.CGEventSetLocation(event, cgPoint{e.X, e.Y})
				if e.Kind == macScrollPixels {
					// A continuous scroll, as a trackpad's: apps move by the pixels, not by lines.
					mac.CGEventSetIntegerValueField(event, fieldScrollContinous, 1)
				}
			}
		case macKey:
			event = mac.CGEventCreateKeyboardEvent(s.source0, e.KeyCode, e.Down)
			if event != 0 && e.Text != 0 {
				// The character itself, so the computer's input source can't
				// turn ASCII punctuation into another form.
				text := utf16Units(e.Text)
				mac.CGEventKeyboardSetUnicodeString(event, uint64(len(text)), &text[0])
			}
			if event != 0 {
				// Keys always carry the modifier state, including none.
				mac.CGEventSetFlags(event, e.Flags)
			}
		case macText:
			text := utf16Units(e.Text)
			for _, down := range []bool{true, false} {
				if ev := mac.CGEventCreateKeyboardEvent(s.source0, 0, down); ev != 0 {
					mac.CGEventKeyboardSetUnicodeString(ev, uint64(len(text)), &text[0])
					mac.CGEventSetFlags(ev, e.Flags)
					deliver(ev)
					mac.CFRelease(ev)
				}
			}
			continue
		}
		if event == 0 {
			continue
		}
		if e.Kind != macKey && e.Flags != 0 {
			mac.CGEventSetFlags(event, e.Flags)
		}
		deliver(event)
		mac.CFRelease(event)
	}
}

// CGEventPostToPid loads apart from the rest, so a macOS without it loses
// only keys sent to one app.
var postToPid struct {
	once sync.Once
	fn   func(pid int32, event uintptr)
}

func eventPostToPid() func(pid int32, event uintptr) {
	postToPid.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		if _, err := purego.Dlsym(lib, "CGEventPostToPid"); err != nil {
			logger.Warn("keys to one app unavailable, symbol missing", slog.String("symbol", "CGEventPostToPid"))
			return
		}
		purego.RegisterLibFunc(&postToPid.fn, lib, "CGEventPostToPid")
	})
	return postToPid.fn
}

// KeyTo sends one key to the app with pid, in the background.
func (s *macSession) KeyTo(pid int, keysym uint32, down bool) error {
	if eventPostToPid() == nil {
		return errors.New("this Mac can't send keys to one app; leave app out to type into the app in front")
	}
	s.post(s.input.key(keysym, down), pid)
	return nil
}

func utf16Units(r rune) []uint16 {
	if r < 0x10000 {
		return []uint16{uint16(r)}
	}
	r -= 0x10000
	return []uint16{uint16(0xd800 + r>>10), uint16(0xdc00 + r&0x3ff)}
}

func (s *macSession) Pointer(x, y int, buttons uint8) error {
	s.post(s.input.pointer(x, y, buttons), 0)
	return nil
}

// Scroll scrolls by (dx, dy) pixels at framebuffer pixel (x, y), as a
// trackpad does: the page follows the person's finger, not a wheel's notches.
// Framebuffer pixels are points here (the capture is at the logical size).
func (s *macSession) Scroll(x, y, dx, dy int) error {
	px, py := s.input.point(image.Pt(x, y))
	s.post([]macEvent{{Kind: macScrollPixels, X: px, Y: py, Lines: [2]int32{int32(-dy), int32(-dx)}, Flags: s.input.flags()}}, 0)
	return nil
}

func (s *macSession) Key(keysym uint32, down bool) error {
	s.post(s.input.key(keysym, down), 0)
	return nil
}

// Exclude leaves the windows with these numbers out of the picture from now
// on (none: the whole display again); what lies behind them shows instead.
func (s *macSession) Exclude(windows []uint32) error {
	s.filtering.Lock()
	defer s.filtering.Unlock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed || s.stream == 0 {
		return errors.New("the capture has ended")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	content, err := shareableContent(ctx)
	if err != nil {
		return err
	}
	defer content.Send(selRelease)
	want := map[uint32]bool{}
	for _, id := range windows {
		want[id] = true
	}
	id := s.displayID
	if id == 0 {
		id = captureDisplayID()
	}
	done := make(chan objc.ID, 1)
	var handler objc.Block
	withPool(func() {
		var display objc.ID
		displays := content.Send(objc.RegisterName("displays"))
		for i := uint64(0); i < objc.Send[uint64](displays, selCount); i++ {
			if d := displays.Send(selObjectAt, i); objc.Send[uint32](d, objc.RegisterName("displayID")) == id {
				display = d
			}
		}
		if display == 0 {
			err = errors.New("the display isn't available for capture")
			return
		}
		leave := objc.ID(objc.GetClass("NSMutableArray")).Send(objc.RegisterName("array"))
		all := content.Send(objc.RegisterName("windows"))
		for i := uint64(0); i < objc.Send[uint64](all, selCount); i++ {
			if w := all.Send(selObjectAt, i); want[objc.Send[uint32](w, objc.RegisterName("windowID"))] {
				leave.Send(objc.RegisterName("addObject:"), w)
			}
		}
		filter := objc.ID(objc.GetClass("SCContentFilter")).Send(selAlloc).Send(objc.RegisterName("initWithDisplay:excludingWindows:"), display, leave)
		defer filter.Send(selRelease)
		handler = objc.NewBlock(func(_ objc.Block, err objc.ID) {
			if err != 0 {
				err.Send(selRetain)
			}
			done <- err
		})
		s.stream.Send(objc.RegisterName("updateContentFilter:completionHandler:"), filter, handler)
	})
	if err != nil {
		return err
	}
	defer handler.Release()
	select {
	case failed := <-done:
		if failed != 0 {
			defer failed.Send(selRelease)
			return fmt.Errorf("change what the capture shows: %s", nsErrorText(failed))
		}
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("the capture did not confirm what it shows")
	}
}

func (s *macSession) Close() error {
	s.filtering.Lock()
	defer s.filtering.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	latest := s.latest
	s.latest = 0
	close(s.done)
	s.mu.Unlock()

	// A stream that never started, or already stopped with an error, may
	// never call the stop handler; past the bound the stream and its output
	// are leaked rather than released while capture might still use them.
	stopped := true
	if s.stream != 0 {
		done := make(chan struct{})
		handler := objc.NewBlock(func(_ objc.Block, _ objc.ID) { close(done) })
		s.stream.Send(objc.RegisterName("stopCaptureWithCompletionHandler:"), handler)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			stopped = false
			logger.Warn("capture did not confirm stop")
		}
		handler.Release()
		if stopped {
			s.stream.Send(selRelease)
		}
	}
	if s.output != 0 {
		outputsMu.Lock()
		delete(outputs, s.output)
		outputsMu.Unlock()
		if stopped {
			s.output.Send(selRelease)
		}
	}
	if s.source0 != 0 {
		mac.CFRelease(s.source0)
	}
	if latest != 0 {
		mac.CVPixelBufferRelease(latest)
	}
	return nil
}
