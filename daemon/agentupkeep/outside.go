package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/opencodeapi"
	"github.com/daoleno/mewla/daemon/platform"
)

// What keeps an agent from being replaced beside the turns of Mewla's
// Sessions: what a person, a script or another agent runs of it. One that is
// open in a plain terminal does not say whether it works; a run that takes one
// message and ends works until it ends.

// process is a running one, with the Session it was started in.
type process struct {
	args    []string
	session string
}

// runs reports whether args start name, as a person or a script does.
func runs(args []string, name string) bool { return filepath.Base(args[0]) == name }

// startedFrom reports whether args may be of this copy: by its path, or by a
// name that PATH finds.
func startedFrom(c agentcopy.Copy, args []string) bool {
	return !strings.Contains(args[0], "/") || args[0] == c.Launcher || args[0] == c.Real || (c.Root != "" && strings.HasPrefix(args[0], c.Root+"/"))
}

func anyOf(args []string, words ...string) bool {
	return slices.ContainsFunc(args[1:], func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return slices.Contains(words, name)
	})
}

// atLeastOne reports whether a process that match knows runs, other than those
// of Brain's own Session (""). Not to know is no reason to go ahead.
func atLeastOne(brain string, match func(args []string) bool) bool {
	found, known := processes(match)
	return !known || slices.ContainsFunc(found, func(p process) bool { return brain == "" || p.session != brain })
}

func codexOutside(c agentcopy.Copy, _ bool, _ string) hold {
	if atLeastOne("", func(args []string) bool {
		return len(args) > 1 && runs(args, "codex") && startedFrom(c, args) && (slices.Contains(args[1:], "exec") || args[1] == "e")
	}) {
		return turn
	}
	return free
}

func grokOutside(c agentcopy.Copy, _ bool, _ string) hold {
	if atLeastOne("", func(args []string) bool {
		return runs(args, "grok") && startedFrom(c, args) && anyOf(args, "-p", "--print", "--single", "--prompt-json", "--prompt-file")
	}) {
		return turn
	}
	return free
}

// piOutside: a pi loads parts of itself when it first needs them, and a
// package manager takes them away under it ("Cannot find module"). pi's own
// installer leaves the release of before in its place.
func piOutside(c agentcopy.Copy, _ bool, brain string) hold {
	if c.Manager == agentcopy.Installer {
		return free
	}
	if atLeastOne(brain, isPi) {
		return open
	}
	return free
}

// isPi: pi calls itself "pi" once it runs, and nothing else of its arguments
// stays to be read.
func isPi(args []string) bool {
	return runs(args, "pi") || (len(args) > 1 && (runs(args, "node") || runs(args, "bun")) && (filepath.Base(args[1]) == "pi" || strings.Contains(args[1], piPackage)))
}

// opencodeRegistration is what OpenCode's background service notes of itself.
// The password beside these is not read.
type opencodeRegistration struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

func opencodeService() (opencodeRegistration, bool) {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(homeDir(), ".local", "state")
	}
	var note opencodeRegistration
	raw, err := os.ReadFile(filepath.Join(state, "opencode", "service.json"))
	if err != nil || json.Unmarshal(raw, &note) != nil || note.PID <= 1 || !platform.ProcessAlive(note.PID) {
		return note, false
	}
	return note, true
}

// opencodeOutside: every OpenCode session runs in one background service, and
// it says which work, Mewla's or not.
func opencodeOutside(c agentcopy.Copy, closed bool, brain string) hold {
	if _, running := opencodeService(); running {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		active, err := opencodeapi.ActiveSessions(ctx)
		if err != nil {
			// One that does not answer is not restarted either.
			logger.Info("cannot ask OpenCode's background service whether it is at work", applog.Err(err))
			return turn
		}
		if active > 0 {
			return turn
		}
	}
	if closed && atLeastOne(brain, func(args []string) bool { return runs(args, "opencode") && !anyOf(args, "serve", "service", "api") }) {
		return open
	}
	return free
}

// opencodeStale reports whether the background service that runs is older than
// version: the first screen of version would replace it, under whatever turn.
func opencodeStale(version string) bool {
	service, running := opencodeService()
	return running && service.Version != "" && newer(version, service.Version)
}

// opencodeAlign restarts OpenCode's background service on the installed
// version, while nothing runs in it: the first screen of the new version would
// do the same, under whatever turn runs then, and cancel its command. One that
// is stopped stays stopped.
func opencodeAlign(ctx context.Context, c agentcopy.Copy, version string, env []string) error {
	if !opencodeStale(version) {
		return nil
	}
	if _, err := tool(ctx, askTimeout, env, c.Program, "service", "restart"); err != nil {
		return err
	}
	service, running := opencodeService()
	if !running || newer(version, service.Version) {
		return errors.New("OpenCode's background service is not on " + version)
	}
	logger.Info("OpenCode's background service runs the new version", "version", service.Version)
	return nil
}

func claudeOutside(c agentcopy.Copy, _ bool, _ string) hold {
	if atLeastOne("", func(args []string) bool {
		return (runs(args, "claude") || args[0] == c.Real) && anyOf(args, "-p", "--print", "update", "upgrade", "install")
	}) {
		return turn
	}
	return free
}

func agyOutside(_ agentcopy.Copy, _ bool, _ string) hold {
	if atLeastOne("", func(args []string) bool {
		return (runs(args, "agy") || runs(args, "antigravity")) && anyOf(args, "-p", "--print", "--prompt", "update", "install", "--hub", "server", "remote-control")
	}) {
		return turn
	}
	return free
}
