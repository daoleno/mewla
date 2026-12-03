package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// App is one running app with a window, as an agent targets it.
type App struct {
	Name string `json:"name"`
	PID  int    `json:"pid"`
	// Active is the app in front; Hidden has no window on screen.
	Active bool `json:"active,omitempty"`
	Hidden bool `json:"hidden,omitempty"`
	// Window is its front window on the screen, in framebuffer pixels;
	// CoveredBy names the apps whose windows lie over part of it.
	Window    image.Rectangle `json:"-"`
	CoveredBy []string        `json:"-"`
	// Windows are its windows on the screen, front to back.
	Windows []AppWindow `json:"-"`
	// Chromium apps (Chrome, Edge, Electron apps) ignore input they can't
	// trust, so they are only clicked on the screen.
	Chromium bool `json:"-"`
	// Bundle is its bundle's file name, which a Mac in another language
	// shows under a translated name: Notes for 备忘录. BundleID is its
	// bundle identifier, such as com.apple.Notes.
	Bundle   string `json:"-"`
	BundleID string `json:"-"`
}

// AppWindow is one window on the screen, in framebuffer pixels.
type AppWindow struct {
	ID     uint32
	Bounds image.Rectangle
}

// appClicker is a session that can click in an app's window behind others,
// without the pointer.
type appClicker interface {
	// BackgroundClicks says whether it can on this computer, and if not,
	// why not.
	BackgroundClicks() (bool, string)
	ClickTo(pid int, window AppWindow, x, y, button, clicks int) error
}

// appDragger is a session that can drag in an app's window behind others, with
// no pointer: the app gets the press, the moves and the release and is never
// made the active app.
type appDragger interface {
	// DragTo presses at x, y (framebuffer pixels on the window), moves by dx, dy
	// and releases.
	DragTo(pid int, window AppWindow, x, y, dx, dy int) error
}

// windowInfo is one window from the system's window list.
type windowInfo struct {
	PID      int
	Name     string
	ID       uint32
	Layer    int
	OnScreen bool
	Bounds   image.Rectangle
}

// appsFromWindows lists the apps with a window: those on the screen first,
// front to back as onScreen runs, each with the apps whose windows lie over
// its front one, then those with windows only elsewhere in all, hidden.
// Layer 0 holds apps' own windows; menus, the Dock and the menu bar sit
// above it. The process self is left out.
func appsFromWindows(onScreen, all []windowInfo, front, self int, bundle func(pid int) bundleInfo) []App {
	byPID := map[int]int{}
	var apps []App
	add := func(w windowInfo) *App {
		if w.Layer != 0 || w.PID <= 0 || w.PID == self || w.Name == "" {
			return nil
		}
		index, seen := byPID[w.PID]
		if !seen {
			index = len(apps)
			byPID[w.PID] = index
			info := bundle(w.PID)
			apps = append(apps, App{Name: w.Name, PID: w.PID, Active: w.PID == front, Hidden: true, Bundle: info.name, BundleID: info.id, Chromium: info.chromium})
		}
		return &apps[index]
	}
	var above []windowInfo
	for _, w := range onScreen {
		app := add(w)
		if app == nil || !w.OnScreen {
			continue
		}
		app.Hidden = false
		if w.ID != 0 && !w.Bounds.Empty() {
			app.Windows = append(app.Windows, AppWindow{ID: w.ID, Bounds: w.Bounds})
		}
		if app.Window.Empty() && !w.Bounds.Empty() {
			app.Window = w.Bounds
			for _, o := range above {
				if o.PID != app.PID && o.Bounds.Overlaps(w.Bounds) && !slices.Contains(app.CoveredBy, apps[byPID[o.PID]].Name) {
					app.CoveredBy = append(app.CoveredBy, apps[byPID[o.PID]].Name)
				}
			}
		}
		above = append(above, w)
	}
	for _, w := range all {
		add(w)
	}
	return apps
}

// bundleInfo is what an app's bundle says about it.
type bundleInfo struct {
	name     string // the bundle's file name
	id       string // its bundle identifier
	chromium bool
}

// appOpener is a backend that can open an app that isn't running, behind
// the one in front where the system allows.
type appOpener interface {
	OpenApp(ctx context.Context, name string) error
}

// bundleID is how an app's bundle id looks, such as com.apple.Notes.
var bundleID = lazyre.New(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+){2,}$`)

// checkAppName refuses anything but an app's name or bundle id: open_app
// never opens a file, a URL or a command-line option.
func checkAppName(name string) error {
	if name == "" {
		return errors.New("open_app needs an app's name, such as Notes, or its bundle id")
	}
	if strings.ContainsAny(name, "/\\:") || strings.HasPrefix(name, "-") || strings.HasPrefix(name, ".") ||
		strings.IndexFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
		return fmt.Errorf("open_app opens an app by its name or bundle id, not a file, URL or option: %q", name)
	}
	return nil
}

// appPresser is a backend that can press, through accessibility, what an
// app has at a point, behind other windows. pressed is false when nothing
// there can be pressed.
type appPresser interface {
	PressAt(ctx context.Context, pid, x, y int) (what string, pressed bool, err error)
}

// elementIdentity is a backend that can tell an element in a new read is
// the same live element as one before, which then keeps its id.
type elementIdentity interface {
	ElementHash(e Element) uintptr
	SameElement(a, b Element) bool
}

// appRaiser is a backend that can bring an app to the front.
type appRaiser interface {
	RaiseApp(ctx context.Context, pid int) error
}

// appReader is a backend that can list apps and read any one app's windows
// as elements an agent can act on, in front or not.
type appReader interface {
	Apps(ctx context.Context) ([]App, error)
	// ReadApp reads every window of the app with pid. Each element keeps a
	// handle to the app's live element until Release.
	ReadApp(ctx context.Context, pid int, limit int) (ElementTree, error)
	Release(tree ElementTree)
}

// appActor is a backend that can act on an element an app read returned.
type appActor interface {
	// ActOnElement checks that e is still the element that was read, then
	// performs action: an accessibility action name, "focus", or
	// "set_value" with value.
	ActOnElement(ctx context.Context, e Element, action, value string) error
}

// valueReader is a backend that can read one element's whole value, which
// a read of the app cuts short.
type valueReader interface {
	// ReadValue checks that e is still the element that was read, then
	// gives up to limit characters of its value, and its whole length.
	ReadValue(ctx context.Context, e Element, limit int) (value string, length int, err error)
}

// valueRead bounds what reading one element's value gives.
const valueRead = 20000

// ErrStaleElement means an id no longer names what was read.
var ErrStaleElement = errors.New("That element changed or went away; read the app again with app_state")

// elementActions are the actions an agent names, and what each does.
var elementActions = map[string]string{
	"press": "AXPress", "show_menu": "AXShowMenu", "scroll_to_visible": "AXScrollToVisible",
	"raise": "AXRaise", "confirm": "AXConfirm", "cancel": "AXCancel", "increment": "AXIncrement",
	"decrement": "AXDecrement", "pick": "AXPick", "focus": "focus", "set_value": "set_value",
}

// elementAction resolves what an agent asked for on e: a standard action, or
// one of the element's own actions by name, with or without "AX".
func elementAction(e Element, asked string) (string, error) {
	asked = strings.TrimSpace(asked)
	if action, ok := elementActions[strings.ToLower(asked)]; ok {
		return action, nil
	}
	for _, own := range e.Actions {
		if strings.EqualFold(own, asked) || strings.EqualFold(strings.TrimPrefix(own, "AX"), asked) {
			return own, nil
		}
	}
	return "", fmt.Errorf("%q is not something this element does; it offers press, focus, set_value, read and its own actions", asked)
}

// ErrNoApps means this computer can't read apps as elements.
var ErrNoApps = errors.New("This computer can't read apps as elements; use screenshots here")

// resolveApp finds the one app a name or pid means. A name matches without
// case; a name several apps share is an error that lists them.
func resolveApp(apps []App, name string) (App, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		for _, app := range apps {
			if app.Active {
				return app, nil
			}
		}
		return App{}, errors.New("no app is in front; name one from apps")
	}
	if pid, err := strconv.Atoi(name); err == nil {
		for _, app := range apps {
			if app.PID == pid {
				return app, nil
			}
		}
		return App{}, fmt.Errorf("no app with a window has pid %d; see apps", pid)
	}
	var found []App
	// A bundle id names one app whatever the Mac's language.
	if bundleID.MatchString(name) {
		for _, app := range apps {
			if app.BundleID != "" && strings.EqualFold(app.BundleID, name) {
				found = append(found, app)
			}
		}
	}
	if len(found) == 0 {
		for _, app := range apps {
			if strings.EqualFold(app.Name, name) {
				found = append(found, app)
			}
		}
	}
	// Then by bundle, so an app is found by the name it has in English.
	if len(found) == 0 {
		for _, app := range apps {
			if app.Bundle != "" && strings.EqualFold(app.Bundle, name) {
				found = append(found, app)
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return App{}, fmt.Errorf("no app named %q has a window; see apps, or open it with open_app", name)
	}
	pids := make([]string, len(found))
	for i, app := range found {
		pids[i] = strconv.Itoa(app.PID)
	}
	return App{}, fmt.Errorf("%d apps are named %q; name one by pid: %s", len(found), name, strings.Join(pids, ", "))
}

func formatApps(apps []App) string {
	sort.SliceStable(apps, func(i, j int) bool {
		if apps[i].Active != apps[j].Active {
			return apps[i].Active
		}
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	var b strings.Builder
	b.WriteString("Apps with a window (name, pid). Read one with app_state.\n")
	for _, app := range apps {
		line := fmt.Sprintf("%s, pid %d", oneLine(app.Name), app.PID)
		if app.Bundle != "" && !strings.EqualFold(app.Bundle, app.Name) {
			line = fmt.Sprintf("%s (%s), pid %d", oneLine(app.Name), oneLine(app.Bundle), app.PID)
		}
		if app.Active {
			line += ", in front"
		}
		if app.Hidden {
			line += ", hidden"
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// Actions most elements offer; they alone don't make an element worth a line.
var commonActions = map[string]bool{"AXScrollToVisible": true, "AXShowMenu": true}

// readStats counts what an answer holds, for the audit: lines shown, and
// whether the app had more than was shown.
type readStats struct {
	rows      int
	truncated bool
}

// formatAppTree lists an app's elements with the ids an agent acts on. An
// element on the screen also gets the point to click, in screenshot pixels.
func formatAppTree(app App, tree ElementTree, screen image.Rectangle, toAgent func(image.Point) (int, int), scope appScope) (string, readStats, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "App: %s, pid %d", oneLine(app.Name), app.PID)
	if app.Active {
		b.WriteString(", in front")
	}
	if scope.Match != nil {
		// A find: the lines are as in any read, and the agent has seen the legend.
		b.WriteString(".\n")
	} else {
		b.WriteString(".\nEach line: [id] role \"name\" = \"value\" {actions} at (x, y). Act on an element by its id; an element keeps its id while it stays the same, and an id whose element is gone is refused.\n")
	}
	b.WriteString(tree.Note)
	rows, scoped, err := scope.pick(tree, appRows(tree, screen, toAgent))
	if err != nil {
		return "", readStats{}, err
	}
	b.WriteString(scoped)
	shown, hidden := 0, 0
	for _, row := range rows {
		if shown == elementsShown {
			hidden++
			continue
		}
		shown++
		b.WriteString(row.line + "\n")
	}
	if hidden > 0 {
		fmt.Fprintf(&b, "(%d more not shown)\n", hidden)
	}
	if tree.Truncated {
		b.WriteString("(the app has more than was read)\n")
	}
	switch {
	case shown > 0:
	case scope.active():
		b.WriteString("Nothing in that scope.\n")
	case app.Hidden:
		// Accessibility reaches only windows on this screen: not those on
		// another desktop, or of a hidden app.
		b.WriteString("Nothing readable now: none of its windows is on this screen (it may be on another desktop, or hidden), where accessibility can't reach it. bring_forward shows it, when nobody is using the computer.\n")
	default:
		b.WriteString("Nothing readable: this app shows little to accessibility; use screenshots.\n")
	}
	return b.String(), readStats{rows: shown, truncated: hidden > 0 || tree.Truncated}, nil
}

// Shortcut is a menu item's keyboard shortcut: command with a character,
// and any of shift, option and control.
type Shortcut struct {
	Char                   string
	Shift, Option, Control bool
}

func (s Shortcut) String() string {
	text := "cmd"
	for _, m := range []struct {
		on   bool
		name string
	}{{s.Control, "ctrl"}, {s.Option, "option"}, {s.Shift, "shift"}} {
		if m.on {
			text += "+" + m.name
		}
	}
	return text + "+" + strings.ToLower(s.Char)
}

// shortcutFrom reads a menu item's shortcut as accessibility gives it:
// the character and AXMenuItemCmdModifiers (command is implied unless bit 3,
// no command, is set).
func shortcutFrom(char string, modifiers int64) Shortcut {
	return Shortcut{Char: strings.ToUpper(char), Shift: modifiers&1 != 0, Option: modifiers&2 != 0, Control: modifiers&4 != 0}
}

// axModifiers is the shortcut's modifiers as accessibility gives a menu
// item's (AXMenuItemCmdModifiers): command is implied, unless bit 3 says
// otherwise; shift, option and control are bits 0 to 2.
func (s Shortcut) axModifiers() int64 {
	var mask int64
	if s.Shift {
		mask |= 1
	}
	if s.Option {
		mask |= 2
	}
	if s.Control {
		mask |= 4
	}
	return mask
}

// matches says whether a menu item with this character and modifier mask
// has the shortcut.
func (s Shortcut) matches(char string, modifiers int64) bool {
	return char != "" && strings.EqualFold(char, s.Char) && modifiers == s.axModifiers()
}

// menuShortcut is the shortcut a key combo such as "cmd+n" or
// "cmd+option+f" makes, when it is one a menu item can have: command, any
// other modifiers, and one character.
func menuShortcut(combo string) (Shortcut, bool) {
	keys, err := parseCombo(combo)
	if err != nil {
		return Shortcut{}, false
	}
	var s Shortcut
	command := false
	for _, k := range keys {
		switch k {
		case 0xffeb:
			command = true
		case 0xffe1:
			s.Shift = true
		case 0xffe9:
			s.Option = true
		case 0xffe3:
			s.Control = true
		default:
			if s.Char != "" || k < 0x21 || k > 0x7e {
				return Shortcut{}, false
			}
			s.Char = strings.ToUpper(string(rune(k)))
		}
	}
	return s, command && s.Char != ""
}

// menuItemOff is a menu item found by its shortcut but turned off, so it
// wasn't chosen.
type menuItemOff struct {
	path     string
	shortcut Shortcut
}

func (e menuItemOff) Error() string {
	return fmt.Sprintf("%s (%s) is turned off in the app's menus right now, so it wasn't chosen", e.path, e.shortcut)
}

// frontReader is a backend that can say which app is in front, more
// cheaply than listing them all.
type frontReader interface {
	FrontPID(ctx context.Context) (int, error)
}

// CloseResult is what pressing the close button of an app's key window did.
type CloseResult struct {
	// Title is the window's title.
	Title string
	// Sheet lists the buttons of a sheet the window put up instead of
	// closing (unsaved changes ask what to do); empty when it closed.
	Sheet []string
}

// windowCloser is a backend that can close an app's key window by its close
// button through accessibility: nothing is brought forward or typed, so it
// works where the Close menu item is off because the app is behind others.
type windowCloser interface {
	// CloseKeyWindow presses the close button of pid's key window. It never
	// picks another window when the app has no key window.
	CloseKeyWindow(ctx context.Context, pid int) (CloseResult, error)
}

// isCloseWindow says whether a shortcut is the plain Close of the key window
// (cmd+w), not Close All or Close Tab variants.
func isCloseWindow(s Shortcut) bool {
	return s.Char == "W" && !s.Shift && !s.Option && !s.Control
}

// menuPresser is a backend that can choose an app's menu item by its
// shortcut through accessibility: no key is sent, so an app behind others
// acts on it as if it were in front.
type menuPresser interface {
	// PressMenuKey presses the item of pid's menus with the shortcut and
	// gives its place in the menus, such as "File > New Note". found is
	// false when no item has it; an item that is turned off is an error.
	PressMenuKey(ctx context.Context, pid int, shortcut Shortcut) (path string, found bool, err error)
}
