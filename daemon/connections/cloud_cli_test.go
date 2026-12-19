package connections

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAWSCLIPolicy(t *testing.T) {
	for _, args := range [][]string{{"ec2", "describe-instances"}, {"s3", "ls"}, {"sts", "get-caller-identity"}} {
		read, err := awsCLI{}.classify(args)
		if err != nil || !read {
			t.Fatalf("read refused: %v", args)
		}
	}
	for _, args := range [][]string{{"ec2", "terminate-instances"}, {"sts", "get-session-token"}, {"secretsmanager", "get-secret-value"}, {"ssm", "get-parameters", "--with-decryption"}, {"s3api", "get-object"}, {"lambda", "get-function"}, {"madeup", "delete-resource"}} {
		read, err := awsCLI{}.classify(args)
		if err != nil || read {
			t.Fatalf("unsafe classification: %v", args)
		}
	}
	for _, args := range [][]string{{"configure", "export-credentials"}, {"ec2", "describe-instances", "--endpoint-url=https://evil.test"}, {"ec2", "describe-instances", "--endp", "https://evil.test"}, {"ec2", "describe-instances", "--pro", "other"}, {"ec2", "describe-instances", "--cli-input-json", "file:///etc/passwd"}, {"ec2;echo", "describe-instances"}, {"login", "--remote"}} {
		if _, err := (awsCLI{}).classify(args); err == nil {
			t.Fatalf("override accepted: %v", args)
		}
	}
}
func TestAWSRemoteCodeBinding(t *testing.T) {
	p := awsCLI{}
	address := "https://us-east-1.signin.aws.amazon.com/v1/authorize?client_id=arn:aws:signin:::devtools/cross-device&state=expected"
	if p.loginURL("Open:\n"+address+"\nPaste code:") != address {
		t.Fatal("CLI URL not parsed")
	}
	for _, query := range []string{"code=x&state=wrong", "code=x&state=expected&state=other", "code=x&code=y&state=expected"} {
		if p.validateCode(address, base64.StdEncoding.EncodeToString([]byte(query))) {
			t.Fatal("foreign/ambiguous code accepted")
		}
	}
	if !p.validateCode(address, base64.StdEncoding.EncodeToString([]byte("code=x&state=expected"))) {
		t.Fatal("own code refused")
	}
	if strings.Contains(strings.Join(p.loginArgs("test"), " "), "redirect") || !strings.Contains(strings.Join(p.loginArgs("test"), " "), "--remote") {
		t.Fatal("login is not always remote")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "do-not-inherit")
	t.Setenv("AWS_ENDPOINT_URL", "https://evil.test")
	for _, env := range p.environment() {
		if strings.Contains(env, "do-not-inherit") || strings.Contains(env, "evil.test") {
			t.Fatal("inherited credential override")
		}
	}
}
func testCloudManager(t *testing.T) (*Manager, string, string, *[]string) {
	t.Helper()
	m := testManager(t, func(*http.Request) (*http.Response, error) { t.Fatal("MCP/HTTP should not run"); return nil, nil })
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	creds := filepath.Join(dir, "credentials")
	m.cloud = newCloudRuntime(filepath.Join(dir, "cli"))
	// Nor this computer's own Google Workspace sign-in or Mewla state.
	t.Setenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR", filepath.Join(dir, "gws"))
	t.Setenv("MEWLA_STATE_DIR", filepath.Join(dir, "state"))
	// Tests opt into only their fixture provider, never another installed cloud CLI.
	delete(m.cloud.providers, "gcp")
	m.cloud.profileFiles = func() (string, string, error) { return config, creds, nil }
	calls := []string{}
	var mu sync.Mutex
	m.cloud.providers["aws"] = testAWSCLI{path: cliStub(t, "aws")}
	m.cloud.run = func(_ context.Context, _ string, args, env []string) (cloudOutput, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, strings.Join(args, " "))
		if len(args) > 1 && args[0] == "sts" {
			return cloudOutput{Stdout: `{"Account":"123456789012","Arn":"arn:aws:iam::123456789012:root","UserId":"root"}`}, nil
		}
		return cloudOutput{Stdout: `{"AccountAliases":["Test account"]}`}, nil
	}
	return m, config, creds, &calls
}

type testAWSCLI struct {
	awsCLI
	path string
}

func (p testAWSCLI) validateExecutable(context.Context, string) error { return nil }
func (p testAWSCLI) binary() string                                   { return p.path }
func TestCloudProfileListAndDeleteAreScoped(t *testing.T) {
	m, config, creds, calls := testCloudManager(t)
	original := "# keep comment\n[profile keep]\nregion = eu-west-1\n[profile throwaway]\nlogin_session = test-session\n[services private]\nfoo = bar\n"
	if err := os.WriteFile(config, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(creds, []byte("[keep]\naws_access_key_id = retained\n[throwaway]\naws_access_key_id = deleted\n"), 0600)
	first := mustHandle(t, m, Request{Action: "list"})
	if len(first.Accounts) != 2 {
		t.Fatal("profiles not listed")
	}
	r := m.awsProfileRecord("throwaway")
	id := r.Account.ID
	if r.Account.Enabled || r.Account.ProfileStatus != "valid" || r.Account.ProfileKind != "aws login" {
		t.Fatal("profile not verified/disabled by default")
	}
	count := len(*calls)
	mustHandle(t, m, Request{Action: "list"})
	if len(*calls) != count {
		t.Fatal("identity cache not used")
	}
	if _, err := m.Handle(context.Background(), Request{Action: "cloud_delete", ID: id, ConfirmProfile: "keep"}); err == nil {
		t.Fatal("delete did not require matching confirmation")
	}
	mustHandle(t, m, Request{Action: "cloud_delete", ID: id, ConfirmProfile: "throwaway"})
	after, _ := os.ReadFile(config)
	if string(after) != "# keep comment\n[profile keep]\nregion = eu-west-1\n[services private]\nfoo = bar\n" {
		t.Fatalf("other config altered: %s", after)
	}
	after, _ = os.ReadFile(creds)
	if string(after) != "[keep]\naws_access_key_id = retained\n" {
		t.Fatal("other credentials altered")
	}
	backups, _ := filepath.Glob(filepath.Join(m.cloud.dir, "backups", "*", "config"))
	if len(backups) != 1 {
		t.Fatal("missing backup")
	}
	backup, _ := os.ReadFile(backups[0])
	if string(backup) != original {
		t.Fatal("backup changed")
	}
	info, _ := os.Stat(backups[0])
	if info.Mode().Perm() != 0600 {
		t.Fatal("backup permissions")
	}
	// A terminal deletion removes the card and its grants on the next list.
	os.WriteFile(config, []byte("[services private]\nfoo=bar\n"), 0600)
	os.WriteFile(creds, nil, 0600)
	if len(mustHandle(t, m, Request{Action: "list"}).Accounts) != 0 {
		t.Fatal("CLI deletion not reflected")
	}
}
func TestCloudRunUsesProfileAndBothGates(t *testing.T) {
	m, config, _, calls := testCloudManager(t)
	os.WriteFile(config, []byte("[profile test]\nregion=us-east-1\nlogin_session=identity\n"), 0600)
	writeLoginTimingCache(t, config, "identity", "session", "2026-11-02T09:00:00Z")
	mustHandle(t, m, Request{Action: "list"})
	r := m.awsProfileRecord("test")
	m.edit(func() { r.Account.Enabled = true })
	q := Request{Action: "cloud_run", Integration: "aws", Profile: "test", CLIArgs: []string{"ec2", "describe-instances"}}
	if result := mustHandle(t, m, q); result.CLIOutput == nil {
		t.Fatal("CLI text not returned")
	}
	if !strings.Contains((*calls)[len(*calls)-1], "--profile test") {
		t.Fatal("profile not bound")
	}
	q.CLIArgs = []string{"ec2", "terminate-instances", "--instance-ids", "i-test"}
	count := len(*calls)
	if _, err := m.Handle(context.Background(), q); err == nil {
		t.Fatal("ungranted execute allowed")
	}
	m.edit(func() { m.setGroup(r, "write", true) })
	if _, err := m.Handle(context.Background(), q); err == nil {
		t.Fatal("task authorization missing")
	}
	if len(*calls) != count {
		t.Fatal("denied execute reached CLI")
	}
	q.Authorize = true
	mustHandle(t, m, q)
	if len(*calls) != count+1 {
		t.Fatal("authorized command not executed once")
	}
}
func TestCloudLoginCancellationAndNoReplay(t *testing.T) {
	// A disposable script behaves like an interactive vendor CLI. Production
	// still invokes the installed vendor binary directly, never command text.
	m, _, _, _ := testCloudManager(t)
	script := filepath.Join(t.TempDir(), "aws")
	os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' 'https://us-east-1.signin.aws.amazon.com/v1/authorize?client_id=arn:aws:signin:::devtools/cross-device&state=expected'\nread code\n"), 0700)
	m.cloud.providers["aws"] = testAWSCLI{path: script}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws", Profile: "throwaway"}}).Flow
	if !f.CodeRequired || f.AddressRequired || f.WebReturn {
		t.Fatal("wrong login UI")
	}
	if _, err := m.Handle(context.Background(), Request{Action: "connect_finish", FlowID: f.ID, Callback: "bad"}); err == nil {
		t.Fatal("bad code accepted")
	}
	login := m.connectFlows[f.ID].cli
	mustHandle(t, m, Request{Action: "connect_cancel", FlowID: f.ID})
	select {
	case <-login.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel leaked child")
	}
	result := mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: base64.StdEncoding.EncodeToString([]byte("code=x&state=expected"))})
	if result.Flow.Status != "cancelled" {
		t.Fatal("cancelled login resumed")
	}
}

// A cloud CLI command runs outside the manager's lock. A mail backfill sent
// gws reads one after another (12-19), each held the lock while gws ran, and
// every other connection call (a Slack read, describe, the Extensions page)
// waited 12–25 s behind the queue.
func TestCloudRunLeavesOtherCallsFree(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	started, release := make(chan struct{}), make(chan struct{})
	probe := m.cloud.run
	m.cloud.run = func(ctx context.Context, binary string, args, env []string) (cloudOutput, error) {
		if len(args) > 1 && args[0] == "ec2" {
			close(started)
			<-release
			return cloudOutput{Stdout: "{}"}, nil
		}
		return probe(ctx, binary, args, env)
	}
	os.WriteFile(config, []byte("[profile test]\nregion=us-east-1\n"), 0600)
	mustHandle(t, m, Request{Action: "list"})
	id := m.awsProfileRecord("test").Account.ID
	m.edit(func() { m.records[id].Account.Enabled = true })

	ran := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "aws", Profile: "test", CLIArgs: []string{"ec2", "describe-instances"}})
		ran <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("command never ran")
	}
	got := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "get", ID: id})
		got <- err
	}()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("a call waited for another call's CLI command")
	}
	close(release)
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
	// What the command did is still recorded once it ends.
	m.mu.Lock()
	history := m.records[id].Account.History
	m.mu.Unlock()
	if len(history) == 0 || history[len(history)-1].Tool != "read" {
		t.Fatalf("history: %+v", history)
	}
}

func TestCloudOutputNeverBecomesHistory(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	os.WriteFile(config, []byte("[profile test]\n"), 0600)
	mustHandle(t, m, Request{Action: "list"})
	r := m.awsProfileRecord("test")
	r.Account.Enabled = true
	m.cloud.run = func(context.Context, string, []string, []string) (cloudOutput, error) {
		return cloudOutput{Stdout: "secret-diagnostic-value"}, nil
	}
	mustHandle(t, m, Request{Action: "cloud_run", Integration: "aws", CLIArgs: []string{"s3", "ls"}})
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "secret-diagnostic-value") {
		t.Fatal("output persisted")
	}
}

func TestCloudCompletedLoginReusesProfileAndCodeOnce(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	os.WriteFile(config, []byte("[profile test]\nregion=us-east-1\nlogin_session=identity\n"), 0600)
	writeLoginTimingCache(t, config, "identity", "session", "2026-11-02T09:00:00Z")
	mustHandle(t, m, Request{Action: "list"})
	id := m.awsProfileRecord("test").Account.ID
	script := filepath.Join(t.TempDir(), "aws")
	os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' 'https://us-east-1.signin.aws.amazon.com/v1/authorize?client_id=arn:aws:signin:::devtools/cross-device&state=expected'\nread code\n"), 0700)
	m.cloud.providers["aws"] = testAWSCLI{path: script}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws", AccountID: id}}).Flow
	code := base64.StdEncoding.EncodeToString([]byte("code=test&state=expected"))
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: code})
	<-m.connectFlows[f.ID].cli.done
	result := mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID})
	if result.Account == nil || result.Account.ID != id || !result.Account.Enabled || len(m.records) != 1 {
		t.Fatal("login duplicated or failed to adopt profile")
	}
	r := m.awsProfileRecord("test")
	if r.CLI.LoginAt == nil || result.Account.ProfileSignInBy == nil {
		t.Fatal("successful login did not record timing")
	}
	loginAt := *r.CLI.LoginAt
	replay := mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: code})
	if !r.CLI.LoginAt.Equal(loginAt) {
		t.Fatal("replay extended session timing")
	}
	if replay.Account.ID != id || len(m.records) != 1 {
		t.Fatal("replay changed account")
	}
}
func TestDeleteKeepsSharedLoginAndOtherSections(t *testing.T) {
	m, config, creds, calls := testCloudManager(t)
	os.WriteFile(config, []byte("[profile throwaway]\nlogin_session=shared\n[profile keep] # comment\nlogin_session=shared\n"), 0600)
	os.WriteFile(creds, nil, 0600)
	mustHandle(t, m, Request{Action: "list"})
	r := m.awsProfileRecord("throwaway")
	mustHandle(t, m, Request{Action: "cloud_delete", ID: r.Account.ID, ConfirmProfile: "throwaway"})
	for _, call := range *calls {
		if strings.HasPrefix(call, "logout") {
			t.Fatal("deleted another profile's shared session")
		}
	}
	raw, _ := os.ReadFile(config)
	if string(raw) != "[profile keep] # comment\nlogin_session=shared\n" {
		t.Fatal("commented section header lost")
	}
}
