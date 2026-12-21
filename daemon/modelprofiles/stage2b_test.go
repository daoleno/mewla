package modelprofiles

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stage2bRoot(t *testing.T) (profiles, routes, listener string) {
	t.Helper()
	root := t.TempDir()
	return filepath.Join(root, "model-profiles.toml"),
		filepath.Join(root, "route-bindings.json"),
		filepath.Join(root, "route-listener.json")
}

func TestOwnerColdLegacyStartupInertUntilManagedLaunch(t *testing.T) {
	root := t.TempDir()
	profiles := filepath.Join(root, "model-profiles.toml")
	routes := filepath.Join(root, "route-bindings.json")
	listener := filepath.Join(root, "route-listener.json")
	stale := []byte("{\"listen_addr\":\"127.0.0.1:59999\"}\n")
	if err := os.WriteFile(listener, stale, 0o600); err != nil {
		t.Fatal(err)
	}

	owner, err := StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
		Verifier:     lifecycleTestVerifier{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })

	if owner.ListenAddr() != "" {
		t.Fatalf("expected no listener, got %q", owner.ListenAddr())
	}
	for _, path := range []string{profiles, routes} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("cold start must not create %s: err=%v", path, err)
		}
	}
	if _, err := os.Stat(listener); !os.IsNotExist(err) {
		t.Fatalf("zero-route StartOwner must converge stale listener to absent: err=%v", err)
	}

	profile := codexResponsesProfile("codex-main", "gpt-5", "up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(profiles); err != nil {
		t.Fatalf("catalog write: %v", err)
	}
	if _, err := os.Stat(listener); !os.IsNotExist(err) {
		t.Fatalf("catalog CRUD must not create listener: err=%v", err)
	}
	if owner.ListenAddr() != "" {
		t.Fatal("catalog CRUD must leave owner inert")
	}
	if _, err := os.Stat(routes); !os.IsNotExist(err) {
		t.Fatalf("routes must stay absent until launch: err=%v", err)
	}

	// Restart with catalog present but no live routes: still inert.
	_ = owner.Close()
	if err := os.WriteFile(listener, stale, 0o600); err != nil {
		t.Fatal(err)
	}
	owner, err = StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
		Verifier:     lifecycleTestVerifier{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	if owner.ListenAddr() != "" {
		t.Fatal("profiles without routes must stay inert on restart")
	}
	if _, err := os.Stat(listener); !os.IsNotExist(err) {
		t.Fatalf("restart with zero routes must converge listener: err=%v", err)
	}

	// Plant stale metadata immediately before first managed launch — must not sticky-bind it.
	if err := os.WriteFile(listener, stale, 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, profile.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if owner.ListenAddr() == "" || owner.ListenAddr() == "127.0.0.1:59999" {
		t.Fatalf("first managed launch must bind fresh listener, got %q", owner.ListenAddr())
	}
	if _, err := os.Stat(listener); err != nil {
		t.Fatalf("listener file after launch: %v", err)
	}
	raw, err := os.ReadFile(listener)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "59999") {
		t.Fatalf("stale port must not be reused: %s", raw)
	}
	if !strings.Contains(plan.Command, "model_providers.mewla-route.base_url=") {
		t.Fatalf("plan missing loopback: %s", plan.Command)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(routes); err != nil {
		t.Fatalf("routes after commit: %v", err)
	}

	// Live restore still requires the original bound port.
	addr := owner.ListenAddr()
	_ = owner.Close()
	hold, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	_, err = StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
		Verifier:     lifecycleTestVerifier{},
	})
	if !errors.Is(err, ErrListenerFailed) {
		t.Fatalf("live restore must require original port: err=%v", err)
	}
	hold.Close()
	owner2, err := StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
		Verifier:     lifecycleTestVerifier{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner2.Close() })
	if owner2.ListenAddr() != addr {
		t.Fatalf("restored listen %q want %q", owner2.ListenAddr(), addr)
	}
}

func TestOwnerStartMalformedProfilesFailClosed(t *testing.T) {
	profiles, routes, listener := stage2bRoot(t)
	if err := os.WriteFile(profiles, []byte("revision = \"nope\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
	})
	if err == nil {
		t.Fatal("expected fail closed on malformed profiles")
	}
}

func TestOwnerStartMalformedRoutesFailClosed(t *testing.T) {
	profiles, routes, listener := stage2bRoot(t)
	if err := os.WriteFile(routes, []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := StartOwner(OwnerConfig{
		ProfilesPath: profiles,
		RoutesPath:   routes,
		ListenerPath: listener,
		Lookup:       readyLookup("x"),
	})
	if err == nil {
		t.Fatal("expected fail closed on malformed routes")
	}
}

func TestOwnerPrepareLaunchCompileAndCommit(t *testing.T) {
	owner := startTestOwner(t, readyLookup("x"))
	profile := codexResponsesProfile("codex-main", "gpt-5", "org/up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SetDefault(ExecutorCodex, profile.ID, 1); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Applied || plan.Bypass || plan.ProvisionalID == "" {
		t.Fatalf("plan=%#v", plan)
	}
	if !strings.Contains(plan.Command, "model_providers.mewla-route.base_url=") {
		t.Fatalf("command missing route: %s", plan.Command)
	}
	if plan.Env[EnvOpenAIAPIKey] != LoopbackAuthPlaceholder {
		t.Fatalf("env placeholder=%q", plan.Env[EnvOpenAIAPIKey])
	}
	if strings.Contains(plan.Command, "secret-value") || plan.Env[EnvOpenAIAPIKey] == "secret-value-never-on-wire" {
		t.Fatal("secret leaked into launch plan")
	}
	raw, _ := json.Marshal(plan.Wire)
	if strings.Contains(string(raw), "secret-value") {
		t.Fatal("secret leaked into wire")
	}
	state, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "mh-1")
	if err != nil {
		t.Fatal(err)
	}
	if state.Binding.SessionID != "mh-1" || state.Binding.RouteID == "" {
		t.Fatalf("state=%#v", state)
	}
	snap, ok := owner.SessionSnapshot("mh-1")
	if !ok || snap.Current == nil || snap.Current.ConnectionID != profile.ID {
		t.Fatalf("snapshot=%#v ok=%v", snap, ok)
	}
}

func TestOwnerRawCommandBypassesProfiles(t *testing.T) {
	owner := startTestOwner(t, readyLookup("x"))
	profile := codexResponsesProfile("codex-main", "gpt-5", "org/up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SetDefault(ExecutorCodex, profile.ID, 1); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch("", "", "zsh -lc 'echo hi'")
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Bypass || plan.Applied {
		t.Fatalf("expected bypass, got %#v", plan)
	}
}

func TestOwnerOfficialLoginBypassesWhenClientHasNoProviderConnectionSelection(t *testing.T) {
	owner := startTestOwner(t, readyLookup("x"))
	profile := codexResponsesProfile("available-but-not-selected", "gpt-5", "org/up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Bypass || plan.Applied || plan.Command != "codex" || len(plan.Env) != 0 {
		t.Fatalf("official-login launch must be untouched: %#v", plan)
	}
}

func TestOwnerCredentialNotReadyFailClosedOnLaunch(t *testing.T) {
	owner := startTestOwner(t, readyLookup(""))
	profile := codexResponsesProfile("codex-main", "gpt-5", "up-1")
	if _, err := owner.UpsertProfile(profile, 0, true); err != nil {
		t.Fatal(err)
	}
	_, err := owner.PrepareLaunch(ExecutorCodex, profile.ID, "codex")
	if !errors.Is(err, ErrCredentialNotReady) {
		t.Fatalf("err=%v", err)
	}
}

func TestControlErrorCodeStable(t *testing.T) {
	if ControlErrorCode(ErrBindingBusy) != CodeBindingBusy {
		t.Fatal(ControlErrorCode(ErrBindingBusy))
	}
	if ControlErrorCode(ErrProfileInUse) != CodeProfileInUse {
		t.Fatal(ControlErrorCode(ErrProfileInUse))
	}
}
