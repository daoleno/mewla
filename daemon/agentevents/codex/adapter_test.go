package codex

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/codextrust"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
)

func TestAdapterDeclaresStructuredEverything(t *testing.T) {
	d := Adapter{}.Descriptor()
	for _, c := range []agentevents.Capability{agentevents.CapBinding, agentevents.CapEvents, agentevents.CapSend, agentevents.CapApprove, agentevents.CapInterrupt} {
		if d.Level(c) != agentevents.LevelStructured {
			t.Errorf("%s = %s", c, d.Level(c))
		}
	}
}

func TestPrepareLaunchRunsTheTUIAgainstItsOwnAppServer(t *testing.T) {
	a := Adapter{ControlDir: "/state/codex-ctl"}
	launch, err := a.PrepareLaunch("codex --dangerously-bypass-approvals-and-sandbox -m gpt-6")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(launch.Control, "/state/codex-ctl/codex-ctl-") || !strings.HasSuffix(launch.Control, ".sock") {
		t.Fatalf("control = %q", launch.Control)
	}
	for _, want := range []string{
		"codex app-server --listen unix://" + launch.Control,
		"exec codex --remote unix://" + launch.Control + " --dangerously-bypass-approvals-and-sandbox -m gpt-6",
		"echo $! > " + launch.Control + ".pid",
	} {
		if !strings.Contains(launch.Command, want) {
			t.Errorf("command lacks %q:\n%s", want, launch.Command)
		}
	}
	other, _ := a.PrepareLaunch("codex")
	if other.Control == launch.Control {
		t.Fatal("two launches share a control socket")
	}
}

func TestPrepareLaunchLeavesWhatItCannotSafelyWrap(t *testing.T) {
	a := Adapter{ControlDir: "/state/codex-ctl"}
	for _, command := range []string{
		"codex exec 'fix it'",
		"codex resume abc",
		"codex --remote unix:///x.sock",
		"codex app-server --listen unix:///x.sock",
		"env FOO=1 codex",
		"codex -c 'x=1'; rm -rf y",
		"claude",
		"my-codex-proxy",
		"",
	} {
		launch, err := a.PrepareLaunch(command)
		if err != nil || launch.Command != command || launch.Control != "" {
			t.Errorf("%q was rewritten: %+v %v", command, launch, err)
		}
	}
	if launch, _ := (Adapter{}).PrepareLaunch("codex"); launch.Control != "" || launch.Command != "codex" {
		t.Fatalf("no control directory, yet %+v", launch)
	}
}

// The app-server loads the folder's own config, so it must carry the launch's
// folder trust; the same line also has to survive a quoted path that holds
// shell syntax.
func TestPrepareLaunchGivesTheAppServerTheFolderTrust(t *testing.T) {
	a := Adapter{ControlDir: "/state/codex-ctl"}
	dir := `/work/it's "odd"; $(x)`
	command := "codex --dangerously-bypass-hook-trust -c check_for_update_on_startup=false " + codextrust.Flag(dir)
	launch, err := a.PrepareLaunch(command)
	if err != nil {
		t.Fatal(err)
	}
	if launch.Control == "" {
		t.Fatalf("a launch with a quoted path was not wrapped: %s", launch.Command)
	}
	server, _, ok := strings.Cut(launch.Command, " > ")
	if !ok || !strings.HasSuffix(server, " "+codextrust.Flag(dir)) {
		t.Fatalf("app-server lacks the trust:\n%s", launch.Command)
	}
	if strings.Count(launch.Command, codextrust.Flag(dir)) != 2 {
		t.Fatalf("trust should be on the app-server and the TUI:\n%s", launch.Command)
	}
	if strings.Contains(server, "check_for_update_on_startup") {
		t.Fatalf("only the trust is forwarded:\n%s", server)
	}
}

// The app-server starts the MCP servers, so the tools added to a launch must
// reach it, not only the TUI.
func TestPrepareLaunchGivesTheAppServerTheMCPTools(t *testing.T) {
	a := Adapter{ControlDir: "/state/codex-ctl"}
	chrome := `mcp_servers.mewla_chrome={command="/bin/mewla",args=["agent-use","chrome-mcp"],enabled=true}`
	off := `mcp_servers.computer-use.enabled=false`
	launch, err := a.PrepareLaunch("codex --model m -c " + shellquote.Word(chrome) + " -c " + shellquote.Word(off) + " -c 'model_reasoning_effort=\"high\"'")
	if err != nil || launch.Control == "" {
		t.Fatalf("not wrapped: %+v %v", launch, err)
	}
	server, _, _ := strings.Cut(launch.Command, " > ")
	for _, want := range []string{chrome, off} {
		if !strings.Contains(server, shellquote.Word(want)) {
			t.Errorf("app-server lacks %q:\n%s", want, server)
		}
	}
	if strings.Contains(server, "model_reasoning_effort") {
		t.Fatalf("only trust and MCP tools are forwarded:\n%s", server)
	}
	if strings.Count(launch.Command, shellquote.Word(chrome)) != 2 {
		t.Fatalf("tool should be on the app-server and the TUI:\n%s", launch.Command)
	}
}

// A control directory too deep for a unix socket used to leave the daemon
// unable to reach the app-server ("connect: invalid argument"); the socket
// gets a short name instead, with its pid and log beside it.
func TestPrepareLaunchKeepsTheControlSocketShortUnderALongStateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("a-very-long-state-directory-name/", 3), "codex-ctl")
	launch, err := Adapter{ControlDir: dir}.PrepareLaunch("codex -m gpt-6")
	if err != nil {
		t.Fatal(err)
	}
	if launch.Control == "" || len(launch.Control) >= 104 || filepath.Dir(launch.Control) != platform.ShortSocketDir() {
		t.Fatalf("control = %q (%d bytes)", launch.Control, len(launch.Control))
	}
	for _, want := range []string{
		"app-server --listen unix://" + launch.Control,
		"exec codex --remote unix://" + launch.Control,
		"echo $! > " + launch.Control + ".pid",
	} {
		if !strings.Contains(launch.Command, want) {
			t.Errorf("command lacks %q:\n%s", want, launch.Command)
		}
	}
	listener, err := net.Listen("unix", launch.Control)
	if err != nil {
		t.Fatalf("the app-server could not bind %q: %v", launch.Control, err)
	}
	listener.Close()
}

// HiddenLaunch wraps Brain's hidden Codex host (fresh, resumed, and with
// Brain's leading `env PATH=...` wrapper) against an app-server of its own and
// forwards its config/model flags, while leaving already-routed `--remote`
// commands untouched.
func TestHiddenLaunchWrapsCodexBrainHostFreshResumedAndEnvPrefixed(t *testing.T) {
	a := Adapter{ControlDir: t.TempDir(), Mewla: "/bin/mewla"}

	fresh := `codex --model gpt-6-sol -c cli_auth_credentials_store="ephemeral" --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false --no-alt-screen -C '/brain/ws'`
	launch, err := a.HiddenLaunch(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if launch.Control == "" || !strings.HasSuffix(launch.Control, ".sock") {
		t.Fatalf("fresh hidden launch got no control socket: %+v", launch)
	}
	server, tui, ok := strings.Cut(launch.Command, "; exec ")
	if !ok {
		t.Fatalf("fresh hidden launch missing exec split: %s", launch.Command)
	}
	for _, want := range []string{
		"codex app-server --listen unix://" + launch.Control,
		`-c 'model="gpt-6-sol"'`,
		`-c cli_auth_credentials_store=ephemeral`,
		`/bin/mewla codex-server-wait ` + launch.Control,
	} {
		if !strings.Contains(server, want) {
			t.Errorf("fresh server lacks %q:\n%s", want, server)
		}
	}
	if !strings.Contains(tui, "codex --remote unix://"+launch.Control+" --model gpt-6-sol") {
		t.Fatalf("fresh TUI = %q", tui)
	}

	envPrefixed := `env PATH='/opt/mewla bin':$PATH ` + fresh
	envLaunch, err := a.HiddenLaunch(envPrefixed)
	if err != nil || envLaunch.Control == "" {
		t.Fatalf("env-prefixed hidden launch failed: %+v %v", envLaunch, err)
	}
	envServer, envTUI, ok := strings.Cut(envLaunch.Command, "; exec ")
	if !ok {
		t.Fatalf("env-prefixed launch missing exec split: %s", envLaunch.Command)
	}
	if !strings.Contains(envServer, `env PATH='/opt/mewla bin':$PATH codex app-server`) {
		t.Fatalf("env-prefixed server lost PATH prefix:\n%s", envServer)
	}
	if !strings.HasPrefix(envTUI, `env PATH='/opt/mewla bin':$PATH codex --remote unix://`+envLaunch.Control) {
		t.Fatalf("env-prefixed TUI lost PATH prefix:\n%s", envTUI)
	}

	resumed := `env PATH='/opt/mewla':$PATH codex resume 01a20138-c75d-7d82-8c87-1217573b1588 --model gpt-6-sol --dangerously-bypass-approvals-and-sandbox --no-alt-screen -C '/brain/ws'`
	resumeLaunch, err := a.HiddenLaunch(resumed)
	if err != nil || resumeLaunch.Control == "" {
		t.Fatalf("resumed hidden launch failed: %+v %v", resumeLaunch, err)
	}
	resServer, resTUI, ok := strings.Cut(resumeLaunch.Command, "; exec ")
	if !ok {
		t.Fatalf("resumed launch missing exec split: %s", resumeLaunch.Command)
	}
	if !strings.Contains(resServer, `env PATH='/opt/mewla':$PATH codex app-server --listen unix://`+resumeLaunch.Control) ||
		!strings.Contains(resServer, `-c 'approval_policy="never"'`) {
		t.Fatalf("resumed server = %q", resServer)
	}
	if !strings.HasPrefix(resTUI, `env PATH='/opt/mewla':$PATH codex resume 01a20138-c75d-7d82-8c87-1217573b1588 --remote unix://`+resumeLaunch.Control) {
		t.Fatalf("resumed TUI = %q", resTUI)
	}

	// Brain's work.CodexNativeResumeCommand places global flags before `resume <thread>`.
	brainResumed := `codex --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false resume 01a20138-c75d-7d82-8c87-1217573b1588 --no-alt-screen -C '/brain/ws'`
	brainResumeLaunch, err := a.HiddenLaunch(brainResumed)
	if err != nil || brainResumeLaunch.Control == "" {
		t.Fatalf("brain-resumed hidden launch failed: %+v %v", brainResumeLaunch, err)
	}
	brServer, brTUI, ok := strings.Cut(brainResumeLaunch.Command, "; exec ")
	if !ok {
		t.Fatalf("brain-resumed launch missing exec split: %s", brainResumeLaunch.Command)
	}
	if !strings.Contains(brServer, `-c 'approval_policy="never"' -c 'sandbox_mode="danger-full-access"'`) ||
		strings.Contains(brTUI, "--dangerously-bypass-approvals-and-sandbox") {
		t.Fatalf("permission override must move from resume TUI to app-server:\nserver=%s\ntui=%s", brServer, brTUI)
	}
	if !strings.HasPrefix(brTUI, "codex resume 01a20138-c75d-7d82-8c87-1217573b1588 --remote unix://"+brainResumeLaunch.Control) {
		t.Fatalf("brain-resumed TUI = %q", brTUI)
	}

	// Already routed / attached to an app-server (with or without env prefix): leave untouched.
	for _, routed := range []string{
		"set +m; codex app-server --listen unix:///existing.sock > /tmp/x.log 2>&1 & echo $! > /tmp/x.pid; exec codex --remote unix:///existing.sock",
		"env PATH='/opt/mewla':$PATH codex --remote unix:///existing.sock --model gpt-6-sol",
	} {
		routedLaunch, err := a.HiddenLaunch(routed)
		if err != nil || routedLaunch.Control != "" || routedLaunch.Command != routed {
			t.Fatalf("routed launch %q was rewritten: %+v %v", routed, routedLaunch, err)
		}
	}
}

// serverOption is the value of the app-server's developer_instructions option
// in a wrapped launch, read back as Codex reads it (TOML); "" when it has none.
func serverOption(t *testing.T, command string) string {
	t.Helper()
	server, _, _ := strings.Cut(strings.TrimPrefix(command, "set +m; "), " > ")
	fields, ok := shellquote.Fields(server)
	if !ok {
		t.Fatalf("unparsable server command: %s", server)
	}
	for i, field := range fields {
		if field == "-c" && i+1 < len(fields) && strings.HasPrefix(fields[i+1], "developer_instructions=") {
			var parsed struct {
				DeveloperInstructions string `toml:"developer_instructions"`
			}
			if _, err := toml.Decode(fields[i+1], &parsed); err != nil {
				t.Fatalf("%s: %v", fields[i+1], err)
			}
			return parsed.DeveloperInstructions
		}
	}
	return ""
}

// A Worker's Codex is told the note on every turn through its thread's
// developer instructions; the person's own are kept ahead of it, since the
// option replaces them.
func TestPrepareLaunchTellsTheAppServerTheNoteKeepingThePersonsOwn(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.toml")
	note := `UI cards: "quoted" & <marked>` + "\nsecond line"
	launch := func(command string) string {
		t.Helper()
		got, err := Adapter{ControlDir: "/state/codex-ctl", ConfigPath: config, Note: func() string { return note }}.PrepareLaunch(command)
		if err != nil {
			t.Fatal(err)
		}
		relaunch, err := Adapter{ControlDir: dir, ConfigPath: config, Note: func() string { return note }}.PrepareRelaunch(strings.Replace(command, "codex", "codex resume 019a-thread", 1), "")
		if err != nil {
			t.Fatal(err)
		}
		if a, b := serverOption(t, got.Command), serverOption(t, relaunch.Command); a != b && !strings.Contains(command, "developer_instructions") {
			t.Fatalf("launch and relaunch differ: %q vs %q", a, b)
		}
		// Spawn leaves the note out of the first message only when the
		// launch carries it.
		option := serverOption(t, got.Command)
		if tells := (Adapter{ControlDir: "/state/codex-ctl", ConfigPath: config, Note: func() string { return note }}).TellsEveryTurn(command); tells != (option != "") {
			t.Fatalf("%q: tells every turn = %v, option %q", command, tells, option)
		}
		return option
	}
	writeConfig := func(text string) {
		t.Helper()
		if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := launch("codex"); got != note {
		t.Fatalf("no config: %q", got)
	}
	writeConfig("developer_instructions = \"Answer in French.\"\n")
	if got := launch("codex -m gpt-6"); got != "Answer in French.\n\n"+note {
		t.Fatalf("person's own: %q", got)
	}
	writeConfig("developer_instructions = \"top\"\nprofile = \"work\"\n[profiles.work]\ndeveloper_instructions = \"from work\"\n[profiles.home]\ndeveloper_instructions = \"from home\"\n")
	if got := launch("codex"); got != "from work\n\n"+note {
		t.Fatalf("active profile: %q", got)
	}
	if got := launch("codex -p home"); got != "from home\n\n"+note {
		t.Fatalf("chosen profile: %q", got)
	}
	// What we cannot read, or a launch that sets them itself, gets nothing.
	writeConfig("developer_instructions = [unclosed\n")
	if got := launch("codex"); got != "" {
		t.Fatalf("unreadable config: %q", got)
	}
	writeConfig("")
	if got := launch(`codex -c 'developer_instructions="mine"'`); got != "" {
		t.Fatalf("launch's own: %q", got)
	}
	// A launch the adapter does not wrap, or no control directory, is not
	// told every turn: its first message tells it.
	for _, command := range []string{"codex exec 'hi'", "codex --remote unix:///tmp/x.sock"} {
		if (Adapter{ControlDir: "/state/codex-ctl", ConfigPath: config, Note: func() string { return note }}).TellsEveryTurn(command) {
			t.Fatalf("%q is told every turn", command)
		}
	}
	if (Adapter{ConfigPath: config, Note: func() string { return note }}).TellsEveryTurn("codex") {
		t.Fatal("told every turn without a control directory")
	}
	note = ""
	if got := launch("codex"); got != "" {
		t.Fatalf("no note (Labs off): %q", got)
	}
}
