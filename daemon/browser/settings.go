package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// virtualScreenSystem: the virtual screen (Xvnc) exists only on Linux.
// Elsewhere the app hides the Virtual screen row.
var virtualScreenSystem = runtime.GOOS == "linux"

// Settings are the computer-wide Browser choices, kept beside the profile.
type Settings struct {
	// VirtualScreen: new agent Workers get a browser on the virtual screen
	// without being told which one (Settings → Agents → Virtual screen).
	VirtualScreen bool `json:"virtual_screen,omitempty"`
}

// LoadSettings reads the computer-wide Browser choices kept under root (the
// browsers directory of the state directory), for commands that run outside
// the daemon.
func LoadSettings(root string) Settings { return loadSettings(root) }

func loadSettings(root string) Settings {
	var s Settings
	if raw, err := os.ReadFile(filepath.Join(root, "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// VirtualScreen reports whether new Workers get a virtual-screen browser.
func (m *Manager) VirtualScreen() bool {
	if m == nil {
		return false
	}
	return m.virtual.Load()
}

func (m *Manager) setVirtualScreen(on bool) error {
	m.settingsMu.Lock()
	defer m.settingsMu.Unlock()
	if m.closed.Load() {
		return ErrUnavailable
	}
	raw, err := json.Marshal(Settings{VirtualScreen: on})
	if err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(m.root, "settings.json"), raw, 0o600); err != nil {
		return err
	}
	m.virtual.Store(on)
	m.mu.Lock()
	hook := m.switchHook
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	return nil
}

// SetSwitchHook is called after the virtual screen is switched.
func (m *Manager) SetSwitchHook(f func()) {
	m.mu.Lock()
	m.switchHook = f
	m.mu.Unlock()
}

// screenSwitch is the agents' display's own switch (screen.Service's).
type screenSwitch struct {
	get func() bool
	set func(bool) error
}

// SetScreenSwitch makes the Virtual screen switch the agents' display's on a
// computer without the virtual screen whose agents have a display of their own
// (Windows: Mewla installs a display driver for it). It never moves Workers to
// the agent browser, which is Linux's.
func (m *Manager) SetScreenSwitch(get func() bool, set func(bool) error) {
	m.mu.Lock()
	m.screenSwitch = &screenSwitch{get: get, set: set}
	m.mu.Unlock()
}
