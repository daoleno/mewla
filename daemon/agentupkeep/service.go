package agentupkeep

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/platform"
)

// codexService is Codex's background service: one per CODEX_HOME, with a
// package of its own that no update of the `codex` command touches. A plain
// `codex` in a terminal shows what this service offers, its models included.
type codexService struct {
	home string // CODEX_HOME
}

func (s codexService) root() string {
	return filepath.Join(s.home, "packages", "app-server-daemon")
}

var releaseVersionRe = regexp.MustCompile(`^(\d+\.\d+\.\d+)-`)

// Version is the package the service starts from; "" when there is none.
func (s codexService) Version() string {
	current, err := os.Readlink(filepath.Join(s.root(), "current"))
	if err != nil {
		return ""
	}
	m := releaseVersionRe.FindStringSubmatch(filepath.Base(current))
	if m == nil {
		return ""
	}
	return m[1]
}

// Left is why the service is not Mewla's to update, nil when it is. An
// organisation's daemon_updates = false is Codex's own to enforce: it refuses.
func (s codexService) Left() *left {
	if pinnedRelease(s.root()) {
		return &left{Code: ReasonPinned}
	}
	var settings struct {
		Updater struct {
			Enabled *bool `json:"autoUpdateEnabled"`
		} `json:"updater"`
	}
	if err := readPreferences(filepath.Join(s.home, "app-server-daemon", "settings.json"), &settings); err != nil {
		return &left{Code: ReasonSettings}
	}
	if settings.Updater.Enabled != nil && !*settings.Updater.Enabled {
		return &left{Code: ReasonTurnedOff}
	}
	if !writable(s.root()) {
		return &left{Code: ReasonNotWritable}
	}
	return nil
}

// running is the service's pid, 0 when it is stopped.
func (s codexService) running() int {
	raw, err := os.ReadFile(filepath.Join(s.home, "app-server-daemon", "daemon.pid"))
	if err != nil {
		return 0
	}
	var record struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(raw, &record) != nil || record.PID <= 1 || !platform.ProcessAlive(record.PID) {
		return 0
	}
	return record.PID
}

// AtWork reports whether a restart now would cut a turn. A service that does
// not answer is not restarted either.
func (s codexService) AtWork(ctx context.Context) (bool, error) {
	if s.running() == 0 {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, err := codexctl.Open(ctx, filepath.Join(s.home, "app-server-control", "app-server-control.sock"), codexctl.DialOptions{})
	if err != nil {
		return true, err
	}
	defer client.Close()
	active, err := client.ActiveThreads(ctx)
	return active > 0 || err != nil, err
}

// Update has Codex update its service's package, and restart it if it runs. A
// stopped one stays stopped.
func (s codexService) Update(ctx context.Context, codex string, env []string) error {
	env = append(without(env, "CODEX_HOME"), "CODEX_HOME="+s.home)
	out, err := tool(ctx, installTimeout, env, codex, "app-server", "daemon", "update")
	if err != nil {
		return err
	}
	var answer struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	for scanner := bufio.NewScanner(strings.NewReader(out)); scanner.Scan(); {
		if strings.HasPrefix(scanner.Text(), `{"status"`) {
			_ = json.Unmarshal(scanner.Bytes(), &answer)
		}
	}
	switch answer.Status {
	case "updated", "noUpdate":
		return nil
	case "":
		return errors.New("Codex did not say how the update of its background service went")
	default:
		return fmt.Errorf("Codex did not update its background service: %s: %s", answer.Status, answer.Message)
	}
}
