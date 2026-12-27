package agentupkeep

import (
	"context"
	"os"
	"regexp"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

// kind is what differs from one agent to the next.
type kind struct {
	id, name string
	// says finds the version in what `--version` prints.
	says *regexp.Regexp
	// source is how to update a copy, or why it is left alone; nil for an
	// agent that keeps itself up to date.
	source func(c agentcopy.Copy, path string) (source, *left)
	// update are the arguments of the agent's own update command (mewlaFirst
	// says when it is asked).
	update func(version string) []string
	// newest is the newest release, for a copy that is left alone.
	newest func(ctx context.Context) (string, error)
	// unfit is why a version is left alone whatever installed it.
	unfit func(version string) *left
	// check tries a version the way Mewla uses it.
	check func(ctx context.Context, t trial) (verdict, error)
	// older is the program of a version before, "" when it is gone.
	older func(version string) string
	// outside is what keeps a copy from being replaced beside the turns of
	// Mewla's Sessions. closed: the new version may be put in only while none
	// of it is open. brain is Brain's own Session when it may be moved: that one
	// ends before the install and comes back after it, and holds nothing back.
	outside func(c agentcopy.Copy, closed bool, brain string) hold
	// align brings the agent's background service onto the installed version,
	// while nothing runs in it, and stale reports whether one runs that is older.
	align func(ctx context.Context, c agentcopy.Copy, version string, env []string) error
	stale func(version string) bool
	// service is a background service with releases of its own (Codex's), and
	// serviceSource where they come from, whatever installed the command.
	service       func() backgroundService
	serviceSource source
}

// hold is what keeps an agent from being replaced now.
type hold int

const (
	free hold = iota
	// turn: something of it is at work.
	turn
	// open: some of it is open, and would not go on working.
	open
	// serviceTurn: Codex's background service is at work, which the agent's own
	// update command would restart.
	serviceTurn
)

// trial is a new version in a folder of its own.
type trial struct {
	Program string
	// Old is the program that runs now, "" when none does.
	Old string
	Dir string
	// PATH finds what Program needs (Node, for an npm install).
	PATH string
}

type verdict struct {
	Version string
	// Resumes: it goes on with a conversation of the old version.
	Resumes bool
	// Closed: an open one of the old version does not go on beside it.
	Closed bool
}

func (k kind) command() string { return hostdeps.AgentCommand(k.id) }

func updates(string) []string { return []string{"update"} }

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// How each says its version.
var (
	codexSays    = regexp.MustCompile(`^codex-cli (\d+\.\d+\.\d+\S*)`)
	grokSays     = regexp.MustCompile(`^grok (\d+\.\d+\.\d+\S*)`)
	piSays       = regexp.MustCompile(`^v?(\d+\.\d+\.\d+\S*)`)
	opencodeSays = regexp.MustCompile(`^(?:opencode )?v?(\d+\.\d+\.\d+\S*)`)
	agySays      = regexp.MustCompile(`^v?(\d+\.\d+\.\d+\S*)`)
	claudeSays   = regexp.MustCompile(`^(\d+\.\d+\.\d+\S*)`)
)

// kinds are the agents Mewla keeps up to date. mewla is this Mewla's binary.
func kinds(mewla string) []kind {
	return []kind{
		{
			id: "codex", name: "Codex", says: codexSays,
			source: codexSource, update: updates, newest: codexChannelLatest, outside: codexOutside,
			check: func(ctx context.Context, t trial) (verdict, error) { return checkCodex(ctx, t, mewla) },
			service: func() backgroundService {
				return codexService{home: providerpaths.CodexHome(homeDir())}
			},
			serviceSource: &codexInstaller{},
		},
		{
			id: "grok", name: "Grok", says: grokSays,
			source: grokSource, update: updates, newest: func(ctx context.Context) (string, error) { return grokLatest(ctx, "stable") },
			outside: grokOutside, check: checkGrok,
		},
		{
			id: "pi", name: "pi", says: piSays,
			source: piSource, update: updates, newest: piLatest, outside: piOutside, check: checkPi,
		},
		{
			id: "opencode", name: "OpenCode", says: opencodeSays,
			source: opencodeSource, newest: opencodeLatest,
			update: func(version string) []string { return []string{"upgrade", version} },
			unfit:  opencodeOne, outside: opencodeOutside,
			align: opencodeAlign, stale: opencodeStale, check: checkOpenCode,
		},
		{
			id: "claude", name: "Claude Code", says: claudeSays, check: checkClaude,
			older: claudeOlder, source: claudeSource, newest: claudeLatest, outside: claudeOutside,
		},
		{
			id: "agy", name: "Antigravity", says: agySays,
			source: agySource, newest: agyLatest, check: checkAgy, outside: agyOutside,
		},
	}
}
