package codex

import (
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// A Codex Worker is a TUI attached to an app-server of its own: the
// app-server runs the thread and its turns, the TUI only shows them. When the
// Worker's program ends and Mewla starts it again (agent relaunch):
//   - while the old app-server still answers on the Worker's control socket,
//     nothing is started (ErrControlBusy). An app-server whose TUI is gone
//     drains: it finishes the turn it runs, refuses every new client ("Server
//     is draining", seen with 0.170.0) and exits; until then it is also the
//     thread's one writer, so no other app-server can resume it. Its turn is
//     left alone and reports itself;
//   - once it is gone, a new app-server is started and the TUI resumes the
//     same thread through it, the way a fresh Codex Worker is launched.
// Never a bare `codex resume`, which would run the thread outside any
// app-server Mewla can send to, approve through or interrupt.

// controlAnswerTimeout bounds the check that the old app-server still listens.
const controlAnswerTimeout = time.Second

// PrepareRelaunch wraps command, `codex resume <thread> [flags]`, for the
// Worker whose control socket was control, or answers ErrControlBusy while
// that app-server still runs.
func (a Adapter) PrepareRelaunch(command, control string) (agentevents.Launch, error) {
	return a.prepareRelaunch(command, control, a.developerNote(command))
}

// prepareRelaunch is PrepareRelaunch whose app-server also gets serverExtra.
func (a Adapter) prepareRelaunch(command, control, serverExtra string) (agentevents.Launch, error) {
	if a.Inline {
		command = InlineTUI(command, ReadConfig(a.ConfigPath))
	}
	program, thread, rest, err := resumeParts(command)
	if err != nil {
		return agentevents.Launch{}, err
	}
	tui, server := splitResumeArgs(rest)
	control = strings.TrimSpace(control)
	if control != "" && controlAnswers(control) {
		return agentevents.Launch{}, agentevents.ErrControlBusy
	}
	if a.ControlDir == "" {
		return agentevents.Launch{}, fmt.Errorf("Codex has no control directory to start its app-server in")
	}
	socket := platform.SocketPath(filepath.Join(a.ControlDir, "codex-ctl-"+uuid.NewString()+".sock"))
	if err := platform.EnsureSocketDir(socket); err != nil {
		return agentevents.Launch{}, err
	}
	// The app-server is what calls the model, so it carries the launch's
	// whole config: its model, a Model Profile route's provider and base URL
	// (routes.ResumeLaunch puts them on the TUI), the folder trust and MCP
	// servers.
	launch := program + " app-server --listen unix://" + shellquote.Word(socket) + forwardedConfig(rest) + server + serverExtra
	wrapped := launch + " > " + shellquote.Word(ControlLogPath(socket)) + " 2>&1 & echo $! > " + shellquote.Word(ControlPidPath(socket)) + "; "
	if a.Mewla != "" {
		wrapped += shellquote.Word(a.Mewla) + " codex-server-wait " + shellquote.Word(socket) + "; "
	}
	wrapped += "exec " + resumeTUI(program, thread, socket, tui)
	if runtime.GOOS != "windows" {
		wrapped = "set +m; " + wrapped
	}
	return agentevents.Launch{Command: wrapped, Control: socket}, nil
}

func resumeTUI(program, thread, socket, args string) string {
	out := program + " resume " + shellquote.Word(thread) + " --remote unix://" + shellquote.Word(socket)
	if args != "" {
		out += " " + args
	}
	return out
}

// resumeParts splits `codex [flags] resume <thread> [flags]`, including the
// shape `work.CodexNativeResumeCommand` builds for Brain's host where global
// flags precede `resume <thread>`.
func resumeParts(command string) (program, thread, rest string, err error) {
	fields, ok := shellquote.Fields(strings.TrimSpace(command))
	if !ok || len(fields) < 3 || filepath.Base(fields[0]) != "codex" {
		return "", "", "", fmt.Errorf("a Codex relaunch needs `codex resume <thread>`, not %q", command)
	}
	subIdx := firstPositionalIndex(fields[1:])
	if subIdx < 0 {
		return "", "", "", fmt.Errorf("a Codex relaunch needs `codex resume <thread>`, not %q", command)
	}
	subIdx++ // offset for fields[1:]
	if fields[subIdx] != "resume" || subIdx+1 >= len(fields) || strings.HasPrefix(fields[subIdx+1], "-") {
		return "", "", "", fmt.Errorf("a Codex relaunch needs `codex resume <thread>`, not %q", command)
	}
	var restFields []string
	restFields = append(restFields, fields[1:subIdx]...)
	restFields = append(restFields, fields[subIdx+2:]...)
	for _, field := range restFields {
		if field == "--remote" || strings.HasPrefix(field, "--remote=") {
			return "", "", "", fmt.Errorf("a Codex relaunch chooses its own app-server")
		}
	}
	words := make([]string, 0, len(restFields))
	for _, field := range restFields {
		words = append(words, shellquote.Word(field))
	}
	return fields[0], fields[subIdx+1], strings.Join(words, " "), nil
}

// firstPositionalIndex returns the index within args of the first non-flag
// token (subcommand), skipping values of Codex flags that take an argument.
func firstPositionalIndex(args []string) int {
	for i := 0; i < len(args); i++ {
		field := args[i]
		if field == "--" {
			return -1
		}
		if !strings.HasPrefix(field, "-") {
			return i
		}
		if codexFlagTakesValue(field) {
			i++
		}
	}
	return -1
}

func codexFlagTakesValue(flag string) bool {
	switch flag {
	case "-c", "--config", "-m", "--model", "-C", "--cd",
		"-a", "--ask-for-approval", "-s", "--sandbox", "--add-dir",
		"-p", "--profile", "-i", "--image", "--enable", "--disable",
		"--local-provider", "--remote", "--remote-auth-token-env",
		"--env", "--output-schema":
		return true
	default:
		return false
	}
}

// splitResumeArgs keeps on the TUI what a remote resume accepts and turns the
// permission flags it refuses ("Permission overrides are not supported when
// resuming a remote task", "--add-dir is not supported with --remote") into
// the new app-server's config. A resumed thread keeps the permissions it ran
// with; the server's config only stands in where it has none.
func splitResumeArgs(rest string) (tui, server string) {
	fields, ok := shellquote.Fields(rest)
	if !ok {
		return rest, ""
	}
	var keep []string
	var config []string
	value := func(index *int, field, flag string) (string, bool) {
		if v, found := strings.CutPrefix(field, flag+"="); found {
			return v, true
		}
		if field == flag && *index+1 < len(fields) {
			*index++
			return fields[*index], true
		}
		return "", false
	}
	for index := 0; index < len(fields); index++ {
		field := fields[index]
		switch {
		case field == "--dangerously-bypass-approvals-and-sandbox" || field == "--yolo":
			config = append(config, `approval_policy="never"`, `sandbox_mode="danger-full-access"`)
			continue
		case field == "--full-auto":
			config = append(config, `approval_policy="on-request"`, `sandbox_mode="workspace-write"`)
			continue
		}
		matched := false
		for _, flag := range []string{"--ask-for-approval", "-a"} {
			if v, ok := value(&index, field, flag); ok {
				config, matched = append(config, `approval_policy="`+v+`"`), true
				break
			}
		}
		for _, flag := range []string{"--sandbox", "-s"} {
			if matched {
				break
			}
			if v, ok := value(&index, field, flag); ok {
				config, matched = append(config, `sandbox_mode="`+v+`"`), true
			}
		}
		if !matched {
			if v, ok := value(&index, field, "--add-dir"); ok {
				config, matched = append(config, `sandbox_workspace_write.writable_roots=["`+v+`"]`), true
			}
		}
		if !matched {
			keep = append(keep, shellquote.Word(field))
		}
	}
	for _, entry := range config {
		server += " -c " + shellquote.Word(entry)
	}
	return strings.Join(keep, " "), server
}

// forwardedConfig is every -c/--config of the TUI arguments, and its model as
// a config value, as app-server options.
func forwardedConfig(tuiArgs string) string {
	fields, ok := shellquote.Fields(tuiArgs)
	if !ok {
		return ""
	}
	var out strings.Builder
	for index := 0; index < len(fields); index++ {
		field := fields[index]
		switch {
		case (field == "--config" || field == "-c") && index+1 < len(fields):
			index++
			out.WriteString(" -c " + shellquote.Word(fields[index]))
		case strings.HasPrefix(field, "--config="):
			out.WriteString(" -c " + shellquote.Word(strings.TrimPrefix(field, "--config=")))
		case (field == "--model" || field == "-m") && index+1 < len(fields):
			index++
			out.WriteString(" -c " + shellquote.Word(`model="`+fields[index]+`"`))
		case strings.HasPrefix(field, "--model="):
			out.WriteString(" -c " + shellquote.Word(`model="`+strings.TrimPrefix(field, "--model=")+`"`))
		}
	}
	return out.String()
}

// controlAnswers says an app-server still listens on socket.
func controlAnswers(socket string) bool {
	conn, err := net.DialTimeout("unix", socket, controlAnswerTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
