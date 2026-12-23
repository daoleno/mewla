package comics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Setting is the Labs switch, and the cat a comic asked for in Chat stars.
type Setting struct {
	Enabled bool   `json:"enabled"`
	Pet     string `json:"pet,omitempty"`
	// Granted is what the switch of an earlier Mewla allowed agents, by Onlora
	// account: what the person had allowed is not in it. The switch allows
	// agents nothing now: these, and no others, are taken back, and an account
	// is in here until that worked.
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

// BrainLine is what Brain is told of comics, with every message, while the
// switch is on. While it is off nothing Brain reads says that they exist.
const BrainLine = "Comics are on: when the person asks for a comic of a moment in this chat, have Mewla draw it (mewla comic --help); do not draw one yourself."

// asked finds a comic asked for in the words people use for one.
var asked = regexp.MustCompile(`(?i)\b(comics?|manga|cómics?)\b|漫画|漫畫|マンガ|まんが|만화`)

// Asked says whether text names a comic: such a next message is not suggested
// to the person while comics are off.
func Asked(text string) bool { return asked.MatchString(text) }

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
