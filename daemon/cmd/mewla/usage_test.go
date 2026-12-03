package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/usage"
	"github.com/daoleno/mewla/daemon/work"
)

func TestTelemetryCommand(t *testing.T) {
	for _, key := range []string{usage.OffEnv, "DO_NOT_TRACK", "CI", usage.EndpointEnv} {
		t.Setenv(key, "")
	}
	usage.Release = true
	t.Cleanup(func() { usage.Release = false })
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if err := runTelemetryCommand(append(args, "-state-dir", dir), &out, &errOut); err != nil {
			t.Fatalf("%v: %v %s", args, err, errOut.String())
		}
		return out.String()
	}
	if got := run("status"); !strings.Contains(got, "are on") {
		t.Fatalf("status = %q", got)
	}
	usage.Record(dir, "login_started", nil)
	if got := run("show"); !strings.Contains(got, `"login_started"`) {
		t.Fatalf("show = %q", got)
	}
	if got := run("off"); !strings.Contains(got, "off") {
		t.Fatalf("off = %q", got)
	}
	if got := run("show"); !strings.Contains(got, "Nothing waits") {
		t.Fatalf("show after off = %q", got)
	}
	if got := run("status"); !strings.Contains(got, "mewla telemetry on") {
		t.Fatalf("status after off = %q", got)
	}
	run("on")
	before := usage.ReadSettings(dir).InstallID
	run("reset")
	if after := usage.ReadSettings(dir).InstallID; after == before || !usage.ValidID(after) {
		t.Fatalf("reset: %q -> %q", before, after)
	}
	t.Setenv("CI", "true")
	if got := run("status"); !strings.Contains(got, "CI") {
		t.Fatalf("status in CI = %q", got)
	}
}

func TestUsageAgentKindAndRefusalClass(t *testing.T) {
	for id, want := range map[string]string{"claude": "claude", "codex-mini": "codex", "agy": "antigravity", "OpenCode": "opencode", "aider": "other"} {
		if got := usageAgentKind(id); got != want {
			t.Errorf("%s = %s, want %s", id, got, want)
		}
	}
	for _, c := range []struct {
		failure work.ProviderActivityError
		want    string
	}{
		{work.ProviderActivityError{Code: "authentication_failed", HTTPStatus: 401}, "provider_auth"},
		{work.ProviderActivityError{HTTPStatus: 403}, "provider_auth"},
		{work.ProviderActivityError{Code: "rate_limit"}, "quota"},
		{work.ProviderActivityError{Code: "billing_error", HTTPStatus: 400}, "quota"},
		{work.ProviderActivityError{Code: "response_stream_disconnected"}, "timeout"},
		{work.ProviderActivityError{Code: "overloaded", HTTPStatus: 529}, "model"},
		{work.ProviderActivityError{Code: "server_error"}, "model"},
		{work.ProviderActivityError{}, "other"},
		// Codex's codex_error_info, OpenCode's error tag, agy's exit, Pi's
		// bare message, and Brain with no agent at all.
		{work.ProviderActivityError{Code: "unauthorized", HTTPStatus: 401}, "provider_auth"},
		{work.ProviderActivityError{Code: "http_connection_failed", HTTPStatus: 401}, "provider_auth"},
		{work.ProviderActivityError{Code: "http_connection_failed", HTTPStatus: 429}, "quota"},
		{work.ProviderActivityError{Code: "http_connection_failed", HTTPStatus: 502}, "timeout"},
		{work.ProviderActivityError{Code: "usage_limit_exceeded"}, "quota"},
		{work.ProviderActivityError{Code: "ProviderAuthError"}, "provider_auth"},
		{work.ProviderActivityError{Code: "resource_exhausted", HTTPStatus: 429}, "quota"},
		{work.ProviderActivityError{Code: "retry_failed"}, "model"},
		{work.ProviderActivityError{Code: "agent_exit", Message: "exit status 3"}, "other"},
		{work.ProviderActivityError{Message: "401 invalid x-api-key"}, "other"},
		{work.ProviderActivityError{Code: brain.HostReplyNoAgent, Message: "not_installed"}, "no_agent"},
	} {
		if got := usageProviderRefusal(c.failure); got != c.want {
			t.Errorf("%+v = %s, want %s", c.failure, got, c.want)
		}
	}
}

// The daemon's Brain counts used to hang on the agent event Hub, which never
// hears the hidden Brain Host: first_reply stayed 0 on every install. A Host
// reply landing in Chat is what records it now, exactly as main wires it.
func TestBrainHostReplyInChatRecordsFirstReplyOnce(t *testing.T) {
	for _, key := range []string{usage.OffEnv, "DO_NOT_TRACK", "CI"} {
		t.Setenv(key, "")
	}
	t.Setenv(usage.EndpointEnv, "http://127.0.0.1:1/v1/events")
	stateDir := t.TempDir()
	previous := usageSender
	usageSender = &usage.Sender{StateDir: stateDir, Version: "0.5.0", OS: "linux", Arch: "amd64", Via: "script"}
	t.Cleanup(func() { usageSender = previous })
	usageSender.Start()

	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatState(brain.ChatState{ThreadID: "brain_thread_usage"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("mh-host", "codex"); err != nil {
		t.Fatal(err)
	}
	store.OnHostReply(usageHostReply)
	conversation := work.CodexConversation{Available: true, SessionID: "thread-1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: "2026-12-03T09:00:00Z", Kind: "user_message", Role: "user", Body: "hello"},
		{ID: "a1", Timestamp: "2026-12-03T09:00:05Z", Kind: "assistant_message", Role: "assistant", Body: "Hi."},
	}}
	if err := store.MaterializeProviderConversation("brain_thread_usage", conversation); err != nil {
		t.Fatal(err)
	}
	conversation.Events = append(conversation.Events,
		work.CodexConversationEvent{ID: "u2", Timestamp: "2026-12-03T09:01:00Z", Kind: "user_message", Role: "user", Body: "again"},
		work.CodexConversationEvent{ID: "a2", Timestamp: "2026-12-03T09:01:05Z", Kind: "assistant_message", Role: "assistant", Body: "Second."},
		work.CodexConversationEvent{ID: "a3", Timestamp: "2026-12-03T09:01:06Z", Kind: "assistant_message", Role: "assistant", Body: "API Error: 429",
			ProviderError: &work.ProviderActivityError{Code: "rate_limit", HTTPStatus: 429}},
		// Codex's own refusal is a failure row, not an assistant message.
		work.CodexConversationEvent{ID: "u3", Timestamp: "2026-12-03T09:02:00Z", Kind: "user_message", Role: "user", Body: "third"},
		work.CodexConversationEvent{ID: "e3", Timestamp: "2026-12-03T09:02:01Z", Kind: "status", Title: "Codex error", Status: "failed",
			Body: "unexpected status 401 Unauthorized", ProviderError: &work.ProviderActivityError{Code: "unauthorized", HTTPStatus: 401}},
	)
	if err := store.MaterializeProviderConversation("brain_thread_usage", conversation); err != nil {
		t.Fatal(err)
	}

	got := map[string][]map[string]string{}
	for _, batch := range usage.Queued(stateDir) {
		for _, event := range batch.Events {
			got[event.Name] = append(got[event.Name], event.Props)
		}
	}
	if replies := got["first_reply"]; len(replies) != 1 || replies[0]["agent"] != "codex" || replies[0]["after"] == "" {
		t.Fatalf("first_reply = %v (all: %v)", replies, got)
	}
	if failed := got["reply_failed"]; len(failed) != 2 || failed[0]["class"] != "quota" || failed[0]["agent"] != "codex" ||
		failed[1]["class"] != "provider_auth" || failed[1]["agent"] != "codex" {
		t.Fatalf("reply_failed = %v (all: %v)", failed, got)
	}
}
