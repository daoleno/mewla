package work

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/shellquote"
)

// Agent-facing names of this computer's tools.
const (
	ChromeMCPName   = "mewla_chrome"
	ComputerMCPName = "mewla_computer"
	// DisplayMCPName is a private display for desktop apps on Linux, where the
	// computer has the virtual screen.
	DisplayMCPName = "mewla_display"
	// PhoneMCPName is the person's Android phone, when Phone use is on.
	PhoneMCPName = "mewla_phone"
	// IPhoneMCPName is the person's iPhone, through iPhone Mirroring on this Mac.
	IPhoneMCPName = "mewla_iphone"
	// CodexComputerUseName is Codex's own computer use, from the user's
	// Codex config.
	CodexComputerUseName = "computer-use"
)

// PhoneToolTimeoutSec is how long an agent host waits for one phone tool call: Codex's default
// is a minute, and Claude's per-server limit is set to the same. A handoff waits for the person
// for ten, plus the daemon's own margins (phone.AgentAction's Budget and the control call around
// it are shorter than this).
const PhoneToolTimeoutSec = 800

// AgentTools is what an agent launched now can use on this computer.
type AgentTools struct {
	// Chrome is the one browser tool: the person's Chrome, or on Linux with
	// a virtual screen the agent browser there, both through the Mewla
	// extension.
	Chrome bool
	// Computer is this computer's screen, keyboard and pointer.
	Computer bool
	// Display is a private display agents open desktop apps on (Linux).
	Display bool
	// Phone is the person's Android phone, through the Mewla app.
	Phone bool
	// IPhone is the person's iPhone, through iPhone Mirroring on this Mac.
	IPhone bool
	// NoCodexComputerUse turns off Codex's own computer use, which the
	// user's Codex config adds, while agents may not use this computer.
	NoCodexComputerUse bool
}

// WithAgentTools gives a Codex or Claude launch this computer's ready tools
// as invocation-scoped MCP servers. Anything else, or a command that already
// names MCP servers itself, is returned unchanged: these tools are extras,
// never a reason a launch fails. A Codex launch can also have Codex's own
// computer use turned off.
func WithAgentTools(command, executable, stateDir string, tools AgentTools) string {
	type server struct {
		name string
		args []string
		// env names the variables the server needs from the agent's own
		// environment (Codex passes MCP servers only a short list).
		env []string
		// timeoutSec is how long Codex waits for one call, where the default is too short.
		timeoutSec int
	}
	var servers []server
	if tools.Chrome {
		servers = append(servers, server{name: ChromeMCPName, args: []string{"agent-use", "chrome-mcp", "--state-dir", stateDir}, env: []string{"MEWLA_WORKER_ID"}})
	}
	if tools.Computer {
		servers = append(servers, server{name: ComputerMCPName, args: []string{"agent-use", "computer-mcp", "--state-dir", stateDir}, env: []string{"MEWLA_WORKER_ID"}})
	}
	if tools.Display {
		servers = append(servers, server{name: DisplayMCPName, args: []string{"agent-use", "display-mcp", "--state-dir", stateDir}, env: []string{"MEWLA_WORKER_ID"}})
	}
	if tools.Phone {
		servers = append(servers, server{name: PhoneMCPName, args: []string{"agent-use", "phone-mcp", "--state-dir", stateDir}, env: []string{"MEWLA_WORKER_ID"}, timeoutSec: PhoneToolTimeoutSec})
	}
	if tools.IPhone {
		servers = append(servers, server{name: IPhoneMCPName, args: []string{"agent-use", "iphone-mcp", "--state-dir", stateDir}, env: []string{"MEWLA_WORKER_ID"}, timeoutSec: PhoneToolTimeoutSec})
	}
	// Only a config that defines the server can turn it off: Codex refuses a
	// server entry with nothing to run. A launch that picks its own Codex
	// home may not have it, so it is left alone.
	disableCodex := tools.NoCodexComputerUse && InferWorkerProvider(command) == WorkerProviderCodex && !strings.Contains(command, "CODEX_HOME=")
	if len(servers) == 0 && !disableCodex {
		return command
	}
	opts, ok := inspectLaunchCommandOptions(command)
	if !ok || opts.terminated {
		return command
	}
	for _, arg := range opts.argv {
		if strings.HasPrefix(arg, "mcp_servers."+ChromeMCPName) || strings.HasPrefix(arg, "mcp_servers."+ComputerMCPName) || strings.HasPrefix(arg, "mcp_servers."+PhoneMCPName) || strings.HasPrefix(arg, "mcp_servers."+IPhoneMCPName) ||
			arg == "--mcp-config" || strings.HasPrefix(arg, "--mcp-config=") || arg == "--strict-mcp-config" {
			return command
		}
		if strings.HasPrefix(arg, "mcp_servers."+CodexComputerUseName) {
			disableCodex = false
		}
	}
	if disableCodex {
		command += " -c " + shellquote.Word("mcp_servers."+CodexComputerUseName+".enabled=false")
	}
	switch InferWorkerProvider(command) {
	case WorkerProviderAntigravity:
		// agy takes MCP servers per session over ACP; Mewla's Session program
		// (which every plain agy launch becomes, before or after the tools
		// are added: the launch adapter runs first) hands them on. A launch
		// it does not take over gets none: agy's terminal UI has no such flag.
		if _, ok := parseAntigravityLaunch(command); !ok && !IsAntigravitySessionCommand(command) {
			return command
		}
		entries := map[string]any{}
		for _, s := range servers {
			// envFrom names variables the Session program passes on from its
			// own environment (the Worker's), as Codex's env_vars does.
			entries[s.name] = map[string]any{"command": executable, "args": s.args, "envFrom": s.env}
		}
		if len(entries) == 0 {
			return command
		}
		raw, _ := json.Marshal(map[string]any{"mcpServers": entries})
		return command + " --mcp-config " + shellquote.Word(string(raw))
	case WorkerProviderCodex:
		for _, s := range servers {
			config := "mcp_servers." + s.name + "={command=" + strconv.Quote(executable) + ",args=" + tomlStrings(s.args) + ",enabled=true"
			if s.timeoutSec > 0 {
				config += ",tool_timeout_sec=" + strconv.Itoa(s.timeoutSec)
			}
			if len(s.env) > 0 {
				config += ",env_vars=" + tomlStrings(s.env)
			}
			command += " -c " + shellquote.Word(config+"}")
		}
		return command
	case WorkerProviderClaude:
		entries := map[string]any{}
		allowed := make([]string, 0, len(servers))
		for _, s := range servers {
			entry := map[string]any{"command": executable, "args": s.args}
			if s.timeoutSec > 0 {
				// Claude's per-server tool-call limit, in milliseconds.
				entry["timeout"] = s.timeoutSec * 1000
			}
			entries[s.name] = entry
			allowed = append(allowed, "mcp__"+s.name)
		}
		raw, _ := json.Marshal(map[string]any{"mcpServers": entries})
		return command + " --mcp-config " + shellquote.Word(string(raw)) + " --allowedTools " + strings.Join(allowed, ",")
	default:
		return command
	}
}

func tomlStrings(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = strconv.Quote(value)
	}
	return "[" + strings.Join(quoted, ",") + "]"
}
