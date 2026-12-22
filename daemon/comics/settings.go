package comics

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Setting is the Labs switch, and the cat a comic asked for in Chat stars.
type Setting struct {
	Enabled bool   `json:"enabled"`
	Pet     string `json:"pet,omitempty"`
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

// WriteSetting keeps the switch.
func WriteSetting(stateDir string, setting Setting) error {
	raw, err := json.Marshal(setting)
	if err != nil {
		return err
	}
	return atomicfile.Write(settingPath(stateDir), raw, 0o600)
}

// Dir is where the comics are kept.
func Dir(stateDir string) string { return filepath.Join(stateDir, "comics") }
