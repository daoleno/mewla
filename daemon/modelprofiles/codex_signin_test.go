package modelprofiles

import (
	"os"
	"strings"
	"testing"
)

// A person who reaches Codex only through a Mewla profile has no Codex login
// file. Codex's built-in "openai" provider always opens its own sign-in screen
// without one (an API key in the environment does not help), so a routed launch
// must run on a provider that needs no OpenAI sign-in.

func compileRoutedCodex(t *testing.T, profile Profile, opts CompileOptions) string {
	t.Helper()
	opts.LoopbackRouteURL = "http://127.0.0.1:4317/r/rt_x/v1"
	opts.CatalogRevision = 1
	if opts.Lookup == nil {
		opts.Lookup = readyLookup("secret")
	}
	opts.VerifiedProfileContract = contractFor(profile)
	resolved, err := Compile("codex", profile, opts)
	if err != nil {
		t.Fatal(err)
	}
	return resolved.Command
}

func assertCodexNeedsNoSignIn(t *testing.T, command string, halves int) {
	t.Helper()
	if strings.Contains(command, `model_provider="openai"`) || strings.Contains(command, "openai_base_url=") {
		t.Fatalf("a routed Codex launch on the built-in openai provider opens Codex's sign-in screen: %s", command)
	}
	// The gateway's actor marker would make Codex offer image_gen, which a Session route does not serve.
	if strings.Contains(command, CodexActorMarkerHeader) {
		t.Fatalf("a routed Codex launch must keep the tools it had on openai (no actor marker): %s", command)
	}
	for _, want := range []string{
		`model_provider="mewla-route"`,
		`model_providers.mewla-route.base_url="http://127.0.0.1:4317/r/rt_x/v1"`,
		`model_providers.mewla-route.requires_openai_auth=false`,
		`model_providers.mewla-route.wire_api="responses"`,
		`model_providers.mewla-route.env_key="OPENAI_API_KEY"`,
	} {
		if got := strings.Count(command, want); got != halves {
			t.Fatalf("%s appears %d times, want %d: %s", want, got, halves, command)
		}
	}
}

func TestRoutedCodexStartsWithoutSignIn(t *testing.T) {
	profile := codexResponsesProfile("gw", "gpt-5", "org/m1")
	assertCodexNeedsNoSignIn(t, compileRoutedCodex(t, profile, CompileOptions{}), 1)
}

func TestRoutedCodexLiveControlStartsWithoutSignIn(t *testing.T) {
	profile := codexResponsesProfile("gw", "gpt-5", "org/m1")
	command := compileRoutedCodex(t, profile, CompileOptions{CodexControlSocket: "/tmp/mewla/codex-ctl-abc.sock"})
	assertCodexNeedsNoSignIn(t, command, 2)
}

func TestNativePassthroughCodexKeepsOpenAIProvider(t *testing.T) {
	profile := codexResponsesProfile("native", "gpt-5", "gpt-5")
	profile.ProviderID = "openai"
	profile.BaseURL = "https://api.openai.com/v1"
	profile.AuthMode = AuthModeNativePassthrough
	profile.CredentialEnv = ""
	command := compileRoutedCodex(t, profile, CompileOptions{})
	// Native passthrough forwards the person's own Codex login, so it stays on
	// the provider that login belongs to.
	if !strings.Contains(command, `model_provider="openai"`) || strings.Contains(command, "mewla-route") {
		t.Fatalf("native passthrough must stay on openai: %s", command)
	}
}

func TestCodexBindingRecordsItsProviderAndResumesOnIt(t *testing.T) {
	owner := startTestOwner(t, readyLookup("x"))
	profile := codexResponsesProfile("codex-main", "gpt-5", "up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, profile.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "s1"); err != nil {
		t.Fatal(err)
	}
	state, _ := owner.Table().Get("s1")
	if state.Binding.CodexProvider != CodexRouteProviderName {
		t.Fatalf("binding provider=%q", state.Binding.CodexProvider)
	}
	raw, err := os.ReadFile(owner.RoutesFile().Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"codex_provider": "mewla-route"`) {
		t.Fatalf("route file lost the Codex provider: %s", raw)
	}
	cmd, _, found, err := owner.ResumeLaunch("s1", "codex resume thread-1")
	if err != nil || !found {
		t.Fatalf("resume err=%v found=%v", err, found)
	}
	if !strings.Contains(cmd, `model_provider="mewla-route"`) || strings.Contains(cmd, `model_provider="openai"`) {
		t.Fatalf("resume left the Session's provider: %s", cmd)
	}
}

// A Session routed before the fix ran on openai, and Codex refuses to resume a
// thread on another provider, so its binding (no codex_provider) resumes there.
func TestPreFixCodexBindingResumesOnOpenAI(t *testing.T) {
	profiles, routes, listener := stage2bRoot(t)
	start := func() *Owner {
		owner, err := StartOwner(OwnerConfig{
			ProfilesPath: profiles, RoutesPath: routes, ListenerPath: listener,
			Lookup: readyLookup("x"), Verifier: lifecycleTestVerifier{},
		})
		if err != nil {
			t.Fatalf("StartOwner: %v", err)
		}
		return owner
	}
	owner := start()
	profile := codexResponsesProfile("codex-main", "gpt-5", "up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, profile.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(routes)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.ReplaceAll(string(raw), `"codex_provider": "mewla-route",`, "")
	if old == string(raw) {
		t.Fatalf("route file has no codex_provider to strip: %s", raw)
	}
	if err := os.WriteFile(routes, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	owner = start()
	t.Cleanup(func() { _ = owner.Close() })
	cmd, _, found, err := owner.ResumeLaunch("s1", "codex resume thread-1")
	if err != nil || !found {
		t.Fatalf("resume err=%v found=%v", err, found)
	}
	if !strings.Contains(cmd, `model_provider="openai"`) || strings.Contains(cmd, "mewla-route") {
		t.Fatalf("a pre-fix Session must resume on openai: %s", cmd)
	}
}

// `codex --remote` connects once and exits 1 when its app-server is not
// listening yet, which ended a routed live Session at launch: the TUI attaches
// only after the app-server accepts.
func TestRoutedCodexLiveControlWaitsForItsAppServer(t *testing.T) {
	profile := codexResponsesProfile("gw", "gpt-5", "org/m1")
	command := compileRoutedCodex(t, profile, CompileOptions{
		CodexControlSocket: "/tmp/mewla/codex-ctl-abc.sock",
		CodexServerWait:    "/opt/mewla bin/mewla",
	})
	wait := strings.Index(command, "'/opt/mewla bin/mewla' codex-server-wait /tmp/mewla/codex-ctl-abc.sock; ")
	server := strings.Index(command, "codex app-server --listen")
	tui := strings.Index(command, "exec codex --remote")
	if wait < 0 || server < 0 || tui < 0 || !(server < wait && wait < tui) {
		t.Fatalf("the TUI must attach after the app-server's wait: %s", command)
	}
	plain := compileRoutedCodex(t, profile, CompileOptions{CodexServerWait: "/opt/mewla"})
	if strings.Contains(plain, "codex-server-wait") {
		t.Fatalf("a launch without live control has no app-server to wait for: %s", plain)
	}
}
