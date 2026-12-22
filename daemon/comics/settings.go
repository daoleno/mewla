package comics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Setting is the Labs switch, and the cat a comic asked for in Chat stars.
type Setting struct {
	Enabled bool   `json:"enabled"`
	Pet     string `json:"pet,omitempty"`
	// Granted are the Onlora accounts the switch has seen to since it went on,
	// each with the tools it allowed there itself: what the person had allowed
	// is not in it. Off takes back these and no others, and an account is in
	// here until that worked.
	Granted map[string][]string `json:"granted,omitempty"`
}

func settingPath(stateDir string) string { return filepath.Join(stateDir, "comics.json") }

// ReadSetting is the switch as it stands; off when nobody touched it.
func ReadSetting(stateDir string) Setting {
	var setting Setting
	if raw, err := os.ReadFile(settingPath(stateDir)); err == nil {
		_ = json.Unmarshal(raw, &setting)
	}
	return setting
}

// Enabled says whether comics are on.
func Enabled(stateDir string) bool { return ReadSetting(stateDir).Enabled }

var settingLock sync.Mutex

// ChangeSetting alters what is kept of the switch.
func ChangeSetting(stateDir string, change func(*Setting)) error {
	settingLock.Lock()
	defer settingLock.Unlock()
	setting := ReadSetting(stateDir)
	if setting.Granted == nil {
		setting.Granted = map[string][]string{}
	}
	change(&setting)
	raw, err := json.Marshal(setting)
	if err != nil {
		return err
	}
	return atomicfile.Write(settingPath(stateDir), raw, 0o600)
}

// Dir is where the comics are kept.
func Dir(stateDir string) string { return filepath.Join(stateDir, "comics") }
