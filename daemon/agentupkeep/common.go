package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/daoleno/mewla/daemon/hostdeps"
)

var errInstallChanged = errors.New("the installation changed while trying the update")
var errManualUpdate = errors.New("the target release already exists")

// An opt-out in either environment wins, including when a service manager
// supplied a different value to the daemon.
func updateOff(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "no", "false", "off":
		return false
	}
	return true
}

func configured(name string) bool {
	return os.Getenv(name) != "" || hostdeps.LoginShellEnv(name) != ""
}

func present(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

// Read only the fields that govern updates. A malformed or inaccessible file
// is not evidence for the default policy.
func readPreferences(path string, target any) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) && !present(path) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a settings file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return errors.New("empty settings")
	}
	return json.Unmarshal(raw, target)
}

// checkedSource installs a specific artifact already held by the trial.
type checkedSource interface {
	source
	stagedFile() string
	sameChannel(source) bool
	confirmRelease(context.Context, string) error
}

func (s *agentCask) stagedFile() string { return s.tried }
func (s *agentCask) sameChannel(next source) bool {
	other, ok := next.(*agentCask)
	return ok && s.installed == other.installed && s.cask == other.cask
}
func (s *agentCask) confirmRelease(ctx context.Context, want string) error {
	got, err := s.Latest(ctx)
	if err != nil {
		return err
	}
	if got != want {
		return errCaskChanged
	}
	return nil
}
