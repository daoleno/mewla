package codex

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/google/uuid"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/codextrust"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// Adapter follows a Codex Worker through an app-server of its own.
type Adapter struct {
	// ControlDir is where each launch's control socket, pid and log live.
	ControlDir string
	// Inline starts the TUI inline (InlineTUI) unless the person's Codex
	// config at ConfigPath chose the screen.
	Inline     bool
	ConfigPath string
	// Mewla is the mewla program. A wrapped launch runs its
	// `codex-server-wait` before the TUI, so the TUI never connects to an
	// app-server that is not listening yet. Empty leaves the wait out.
	Mewla string
	// Note, when set, is a line a Worker's Codex is told on every turn: its
	// app-server adds it to the thread's developer instructions at launch
	// (DeveloperNote). Empty, or nil, adds nothing.
	Note func() string
}

// Descriptor declares Codex's capabilities: the app-server is a typed
// interface for everything, so nothing is a keystroke.
func (Adapter) Descriptor() agentevents.Descriptor {
	return agentevents.Descriptor{
		Provider: Provider,
		Capabilities: map[agentevents.Capability]agentevents.Level{
			agentevents.CapBinding:   agentevents.LevelStructured,
			agentevents.CapEvents:    agentevents.LevelStructured,
			agentevents.CapSend:      agentevents.LevelStructured,
			agentevents.CapApprove:   agentevents.LevelStructured,
			agentevents.CapInterrupt: agentevents.LevelStructured,
			// thread/backgroundTerminals/terminate, for the turn's own items.
			agentevents.CapStopCommands: agentevents.LevelStructured,
		},
	}
}

// PrepareLaunch runs the TUI against an app-server started beside it, so the
// server can be watched as a second client. Only a plain interactive launch
// (flags, no subcommand) is wrapped; a launch that already talks to a server,
// is a subcommand, or has no control directory is left as it is and followed
// by the fallback.
func (a Adapter) PrepareLaunch(command string) (agentevents.Launch, error) {
	if a.Inline {
		command = InlineTUI(command, ReadConfig(a.ConfigPath))
	}
	rest, ok := plainInteractiveArgs(command)
	if !ok || a.ControlDir == "" {
		return agentevents.Launch{Command: command}, nil
	}
	// A long state directory would put the socket past what a unix socket
	// can name; platform.SocketPath gives it a short name then.
	socket := platform.SocketPath(filepath.Join(a.ControlDir, "codex-ctl-"+uuid.NewString()+".sock"))
	if err := platform.EnsureSocketDir(socket); err != nil {
		return agentevents.Launch{Command: command}, nil
	}
	program := strings.Fields(command)[0]
	// The app-server is the process that loads the folder's own config, so it
	// carries the launch's folder trust; the attached TUI shows no trust screen.
	// It also starts the MCP servers, so the tools Mewla adds to the launch
	// (mewla_chrome, mewla_computer) are forwarded too.
	server := program + " app-server --listen unix://" + shellquote.Word(socket) + codextrust.Forwarded(rest) + forwardedMCP(rest) + a.DeveloperNote(rest)
	log, pid := ControlLogPath(socket), ControlPidPath(socket)
	wrapped := server + " > " + shellquote.Word(log) + " 2>&1 & echo $! > " + shellquote.Word(pid) + "; "
	// `codex --remote` tries to connect once and exits 1 if the app-server
	// is not listening yet, so the TUI starts only once it is.
	if a.Mewla != "" {
		wrapped += shellquote.Word(a.Mewla) + " codex-server-wait " + shellquote.Word(socket) + "; "
	}
	wrapped += "exec " + program + " --remote unix://" + shellquote.Word(socket)
	// Keep the server in the pane's process group. Windows launches through
	// `mewla sh`, which has no job control and no -m option.
	if runtime.GOOS != "windows" {
		wrapped = "set +m; " + wrapped
	}
	if rest != "" {
		wrapped += " " + rest
	}
	return agentevents.Launch{Command: wrapped, Control: socket}, nil
}

// HiddenLaunch runs a hidden Codex Session (Brain's host) against an
// app-server of its own, so Brain Chat can list and switch its models, follow
// its turns, and interrupt it through Codex's native control protocol. Unlike
// PrepareLaunch it also accepts Brain's leading `env PATH=...` wrapper and a
// native `codex resume <thread>` launch, and forwards all `-c`/`--config` and
// `--model` flags to the app-server (including ephemeral auth store and model
// settings). A command that already targets an app-server (`--remote`) is left
// untouched.
//
// Its app-server also gets hostFolderAnswer: nobody watches a hidden TUI, and
// Codex 0.172 stops a full-access thread on "Trust this folder?" until someone
// answers (0.4.76: Brain's first message could not be sent).
func (a Adapter) HiddenLaunch(command string) (agentevents.Launch, error) {
	if a.ControlDir == "" {
		return agentevents.Launch{Command: command}, nil
	}
	envPrefix, inner := splitEnvPrefix(command)
	if a.Inline {
		inner = InlineTUI(inner, ReadConfig(a.ConfigPath))
	}
	answer := a.hostFolderAnswer(envPrefix, inner)
	if _, _, _, err := resumeParts(inner); err == nil {
		launch, err := a.prepareRelaunch(inner, "", answer)
		if err != nil {
			return agentevents.Launch{Command: command}, nil
		}
		if envPrefix != "" {
			launch.Command = applyEnvPrefixToWrapped(launch.Command, envPrefix)
		}
		return launch, nil
	}
	rest, ok := plainInteractiveArgs(inner)
	if !ok {
		return agentevents.Launch{Command: command}, nil
	}
	socket := platform.SocketPath(filepath.Join(a.ControlDir, "codex-ctl-"+uuid.NewString()+".sock"))
	if err := platform.EnsureSocketDir(socket); err != nil {
		return agentevents.Launch{Command: command}, nil
	}
	program := strings.Fields(inner)[0]
	prefix := ""
	if envPrefix != "" {
		prefix = envPrefix + " "
	}
	server := prefix + program + " app-server --listen unix://" + shellquote.Word(socket) + forwardedConfig(rest) + answer
	log, pid := ControlLogPath(socket), ControlPidPath(socket)
	wrapped := server + " > " + shellquote.Word(log) + " 2>&1 & echo $! > " + shellquote.Word(pid) + "; "
	if a.Mewla != "" {
		wrapped += shellquote.Word(a.Mewla) + " codex-server-wait " + shellquote.Word(socket) + "; "
	}
	wrapped += "exec " + prefix + program + " --remote unix://" + shellquote.Word(socket)
	if runtime.GOOS != "windows" {
		wrapped = "set +m; " + wrapped
	}
	if rest != "" {
		wrapped += " " + rest
	}
	return agentevents.Launch{Command: wrapped, Control: socket}, nil
}

// hostFolderAnswer is what a hidden launch's app-server is told about the
// folder its TUI names (-C/--cd): " " + codextrust.UntrustedFlag for that
// folder (and its real path) while the person's Codex config holds no decision
// for it, else "". The answer grants nothing: the folder's own config, hooks
// and exec policies stay off, as they did while Brain's host ran as a plain
// TUI (Mewla 0.4.75), which Codex never asked about, and nothing is saved. A decision the person made, either
// way, is Codex's to apply, and a launch that carries its own folder trust, an
// unreadable config or a folder Mewla cannot name gets nothing.
func (a Adapter) hostFolderAnswer(envPrefix, command string) string {
	fields, ok := shellquote.Fields(command)
	if !ok || codextrust.Forwarded(command) != "" {
		return ""
	}
	dir := ""
	for index := 1; index+1 < len(fields); index++ {
		if fields[index] == "-C" || fields[index] == "--cd" {
			dir = fields[index+1]
		}
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	dirs := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	config := a.ConfigPath
	if prefix, ok := shellquote.Fields(envPrefix); ok {
		for _, field := range prefix {
			if home, found := strings.CutPrefix(field, "CODEX_HOME="); found {
				if home == "" || strings.Contains(home, "$") {
					return ""
				}
				config = filepath.Join(home, "config.toml")
			}
		}
	}
	if strings.TrimSpace(config) == "" {
		return ""
	}
	if recorded, err := codextrust.Recorded(config, dirs...); err != nil || recorded {
		return ""
	}
	return " " + codextrust.UntrustedFlag(dirs...)
}

// splitEnvPrefix separates a leading `env KEY=VAL ...` prefix (such as Brain's
// withCLIOnPath) from a trailing codex command while preserving unquoted shell
// expansions like `$PATH` verbatim.
func splitEnvPrefix(command string) (envPrefix, inner string) {
	trimmed := strings.TrimSpace(command)
	fields, ok := shellquote.Fields(trimmed)
	if !ok || len(fields) < 3 || fields[0] != "env" {
		return "", trimmed
	}
	index := 1
	for index < len(fields) && isEnvAssignment(fields[index]) {
		index++
	}
	if index == 1 || index >= len(fields) || filepath.Base(fields[index]) != "codex" {
		return "", trimmed
	}
	prefix, rest, ok := shellquote.SplitAt(trimmed, index)
	if !ok {
		return "", trimmed
	}
	return prefix, rest
}

func isEnvAssignment(token string) bool {
	name, _, ok := strings.Cut(token, "=")
	if !ok || name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && (!isDigit || i == 0) {
			return false
		}
	}
	return true
}

// applyEnvPrefixToWrapped inserts envPrefix before both the app-server launch
// and the `exec`ed TUI in a command built by PrepareRelaunch.
func applyEnvPrefixToWrapped(wrapped, envPrefix string) string {
	prefix := envPrefix + " "
	if strings.HasPrefix(wrapped, "set +m; ") {
		wrapped = "set +m; " + prefix + strings.TrimPrefix(wrapped, "set +m; ")
	} else {
		wrapped = prefix + wrapped
	}
	return strings.Replace(wrapped, "; exec ", "; exec "+prefix, 1)
}

// forwardedMCP returns, as launch options for the app-server, the MCP server
// overrides (-c mcp_servers.<name>=...) that the TUI command line carries.
func forwardedMCP(tuiArgs string) string {
	fields, ok := shellquote.Fields(tuiArgs)
	if !ok {
		return ""
	}
	var out strings.Builder
	for index := 0; index+1 < len(fields); index++ {
		if (fields[index] == "--config" || fields[index] == "-c") && strings.HasPrefix(fields[index+1], "mcp_servers.") {
			out.WriteString(" -c " + shellquote.Word(fields[index+1]))
		}
	}
	return out.String()
}

// TellsEveryTurn says whether a launch of command gets the note (Note) on
// every turn: a plain interactive launch, wrapped with its app-server here or,
// routed through a profile, by modelprofiles with DeveloperNote, whose
// developer instructions the note can join.
func (a Adapter) TellsEveryTurn(command string) bool {
	if a.ControlDir == "" {
		return false
	}
	if a.Inline {
		command = InlineTUI(command, ReadConfig(a.ConfigPath))
	}
	rest, ok := plainInteractiveArgs(command)
	return ok && a.DeveloperNote(rest) != ""
}

// DeveloperNote is the app-server option that adds a.Note to the developer
// instructions of every thread it runs, which Codex sends on every turn. A
// --config developer_instructions replaces the person's own (their config, or
// its active profile's), so theirs is kept ahead of the note. A launch that
// sets them itself, or a config that cannot be read, gets nothing: what it
// means is not ours to guess.
func (a Adapter) DeveloperNote(args string) string {
	if a.Note == nil {
		return ""
	}
	note := strings.TrimSpace(a.Note())
	if note == "" {
		return ""
	}
	fields, ok := shellquote.Fields(args)
	if !ok {
		return ""
	}
	profile := ""
	for i, field := range fields {
		value := ""
		switch {
		case (field == "-c" || field == "--config") && i+1 < len(fields):
			value = fields[i+1]
		case strings.HasPrefix(field, "--config="):
			value = strings.TrimPrefix(field, "--config=")
		case (field == "-p" || field == "--profile") && i+1 < len(fields):
			profile = fields[i+1]
		case strings.HasPrefix(field, "--profile="):
			profile = strings.TrimPrefix(field, "--profile=")
		}
		if strings.HasPrefix(strings.TrimSpace(value), "developer_instructions") {
			return ""
		}
	}
	var config struct {
		Profile               string `toml:"profile"`
		DeveloperInstructions string `toml:"developer_instructions"`
		Profiles              map[string]struct {
			DeveloperInstructions string `toml:"developer_instructions"`
		} `toml:"profiles"`
	}
	if raw := ReadConfig(a.ConfigPath); len(raw) > 0 {
		if _, err := toml.Decode(string(raw), &config); err != nil {
			return ""
		}
	}
	if profile == "" {
		profile = config.Profile
	}
	own := config.DeveloperInstructions
	if chosen, ok := config.Profiles[profile]; ok && chosen.DeveloperInstructions != "" {
		own = chosen.DeveloperInstructions
	}
	if own = strings.TrimSpace(own); own != "" {
		note = own + "\n\n" + note
	}
	// A JSON string is a TOML basic string: the same quotes and escapes.
	quoted, _ := json.Marshal(note)
	return " -c " + shellquote.Word("developer_instructions="+string(quoted))
}

// ControlPidPath is where the launch wrapper records the app-server's pid.
func ControlPidPath(socket string) string { return strings.TrimSpace(socket) + ".pid" }

// ControlLogPath is the app-server's log file.
func ControlLogPath(socket string) string {
	socket = strings.TrimSpace(socket)
	if socket == "" {
		return ""
	}
	return strings.TrimSuffix(socket, filepath.Ext(socket)) + ".log"
}

// plainInteractiveArgs returns the arguments after the program when the
// command is `codex [flags]` and nothing else: no environment prefix, no
// subcommand, no shell syntax, and no existing --remote.
func plainInteractiveArgs(command string) (rest string, ok bool) {
	command = strings.TrimSpace(command)
	fields, ok := shellquote.Fields(command)
	if !ok || len(fields) == 0 || filepath.Base(fields[0]) != "codex" {
		return "", false
	}
	if firstPositionalIndex(fields[1:]) >= 0 {
		return "", false
	}
	for _, field := range fields[1:] {
		if field == "--remote" || strings.HasPrefix(field, "--remote=") || field == "app-server" {
			return "", false
		}
	}
	return strings.TrimSpace(strings.TrimPrefix(command, strings.Fields(command)[0])), true
}
