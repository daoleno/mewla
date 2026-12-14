package connections

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// An aws CLI whose Identity Center sign-in cannot start: AWS refuses the
// portal (a mistyped address, a d-… portal in another Region).
func refusingSSOLogin(t *testing.T) (script, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script = filepath.Join(dir, "aws")
	body := "#!/bin/sh\necho \"$@\" >> '" + argsFile + "'\nprintf '\\nerror: invalid_request\\nerror_description: Invalid request\\n' >&2\nexit 255\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return script, argsFile
}

// A portal whose sign-in cannot start is not kept: the card asks for the
// portal again with AWS's reason, and the next Add account asks too, instead
// of going back to that portal every time with no way to the portal or No
// access portal.
func TestAWSPortalThatCannotStartIsNotKept(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	before := "[profile old]\nregion = eu-west-1\n"
	os.WriteFile(config, []byte(before), 0600)
	script, argsFile := refusingSSOLogin(t)
	m.cloud.providers["aws"] = testAWSCLI{path: script}

	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws", SSOStartURL: "https://d-0000000000.awsapps.com/start"}}).Flow
	if f.Status != "waiting" || !f.PortalRequired || !strings.Contains(f.Message, "Invalid request") || !strings.Contains(f.Message, "No access portal") {
		t.Fatalf("a portal that cannot start = %+v", f)
	}
	if raw, _ := os.ReadFile(config); string(raw) != before {
		t.Fatalf("the refused portal was kept: %q", raw)
	}
	if again := mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID}).Flow; !again.PortalRequired || again.Status != "waiting" {
		t.Fatalf("the card no longer asks for the portal: %+v", again)
	}
	os.Remove(argsFile)
	next := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws"}}).Flow
	if !next.PortalRequired || next.Message != "" {
		t.Fatalf("Add account after a refused portal = %+v", next)
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Fatal("Add account went back to the refused portal")
	}
}

// A session in the config whose sign-in cannot start (one an older Mewla
// kept) asks for the portal with the reason; the person's config is left as
// it is.
func TestAWSSessionThatCannotStartAsksForThePortal(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	before := "[sso-session d-0000000000]\nsso_start_url = https://d-0000000000.awsapps.com/start\nsso_region = us-east-1\nsso_registration_scopes = sso:account:access\n"
	os.WriteFile(config, []byte(before), 0600)
	script, _ := refusingSSOLogin(t)
	m.cloud.providers["aws"] = testAWSCLI{path: script}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws"}}).Flow
	if !f.PortalRequired || !strings.Contains(f.Message, "Invalid request") {
		t.Fatalf("a session that cannot start = %+v", f)
	}
	if raw, _ := os.ReadFile(config); string(raw) != before {
		t.Fatalf("config changed: %q", raw)
	}
}

// Add account signs in to a session that has signed in before (a profile uses
// it), not to whichever session sorts first.
func TestAWSAddAccountPrefersTheSessionThatSignedIn(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	os.WriteFile(config, []byte("[sso-session a-typo]\nsso_start_url = https://d-0000000000.awsapps.com/start\nsso_region = us-east-1\n[sso-session work]\nsso_start_url = https://d-1234567890.awsapps.com/start\nsso_region = eu-west-1\n[profile prod]\nsso_session = work\nsso_account_id = 111111111111\nsso_role_name = ProdAdmin\n"), 0600)
	script, _, argsFile := fakeSSOLogin(t, config, "first")
	m.cloud.providers["aws"] = testAWSCLI{path: script}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws"}}).Flow
	if f.UserCode == "" {
		t.Fatalf("flow = %+v", f)
	}
	if raw, _ := os.ReadFile(argsFile); !strings.Contains(string(raw), "--sso-session work") {
		t.Fatalf("signed in to %q", raw)
	}
	mustHandle(t, m, Request{Action: "connect_cancel", FlowID: f.ID})
}

// Once the person approves, only the profile the sign-in connects is checked.
// Checking every profile of the organization (three CLI launches each) took
// the whole 20 s request and failed sign-ins the person had approved.
func TestAWSSignInChecksOnlyTheProfileItConnects(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	var raw strings.Builder
	raw.WriteString("[sso-session work]\nsso_start_url = https://d-1234567890.awsapps.com/start\nsso_region = eu-west-1\nsso_registration_scopes = sso:account:access\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&raw, "[profile team-%02d]\nsso_session = work\nsso_account_id = 9999999999%02d\nsso_role_name = Dev\n", i, i)
	}
	os.WriteFile(config, []byte(raw.String()), 0600)
	script, approved, _ := fakeSSOLogin(t, config, "first")
	m.cloud.providers["aws"] = testAWSCLI{path: script}
	fakePortal(t, m)
	var mu sync.Mutex
	checked := map[string]int{}
	m.cloud.run = func(_ context.Context, _ string, args, _ []string) (cloudOutput, error) {
		if args[0] == "sts" {
			mu.Lock()
			for i, a := range args {
				if a == "--profile" {
					checked[args[i+1]]++
				}
			}
			mu.Unlock()
			return cloudOutput{Stdout: `{"Account":"111111111111","Arn":"arn:aws:sts::111111111111:assumed-role/Dev/p","UserId":"x"}`}, nil
		}
		return cloudOutput{ExitCode: 1}, nil
	}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws"}}).Flow
	os.WriteFile(approved, nil, 0600)
	<-m.connectFlows[f.ID].cli.done
	result := mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID})
	if result.Flow.Status != "connected" || result.Account == nil {
		t.Fatalf("result = %+v", result.Flow)
	}
	if len(checked) != 1 || checked[result.Account.Profile] != 1 {
		t.Fatalf("checked %v, connecting %s", checked, result.Account.Profile)
	}
}

// A good install on a slow computer is not called broken: each checking launch
// of the new CLI has its own time (a small ARM or shared-core VM takes about
// 3 s to start it; two shared 5 s and failed every install).
func TestAWSInstallOnASlowComputerIsKept(t *testing.T) {
	dir := t.TempDir()
	a := newAWSInstaller()
	a.goos = "darwin"
	a.arch = "arm64"
	a.client = &http.Client{Transport: awsRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodHead {
			return nil, errors.New("no etag")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("package")), ContentLength: -1, Header: http.Header{}}, nil
	})}
	a.run = func(ctx context.Context, binary string, args, env []string) (cloudOutput, error) {
		switch filepath.Base(binary) {
		case "pkgutil":
			return cloudOutput{Stdout: "Developer ID Installer: Amazon Web Services (94KV3E626L)"}, nil
		case "installer":
			generation := filepath.Dir(filepath.Dir(args[len(args)-1]))
			cli := filepath.Join(generation, "aws-cli", "aws")
			os.MkdirAll(filepath.Dir(cli), 0700)
			return cloudOutput{}, os.WriteFile(cli, []byte("#!/bin/sh\n"), 0700)
		case "aws":
			if !strings.Contains(binary, string(filepath.Separator)+"versions"+string(filepath.Separator)) {
				return cloudOutput{ExitCode: 1}, nil // no CLI active yet
			}
			select {
			case <-time.After(2600 * time.Millisecond):
			case <-ctx.Done():
				return cloudOutput{}, ctx.Err()
			}
			if args[0] == "--version" {
				return cloudOutput{Stdout: "aws-cli/2.43.7 Python/3.14.10 Linux exe/aarch64"}, nil
			}
			return cloudOutput{Stdout: "{}"}, nil
		}
		t.Fatal("unexpected process", binary)
		return cloudOutput{}, nil
	}
	if err := a.install(context.Background(), dir); err != nil {
		t.Fatalf("a good install on a slow computer failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "aws")); err != nil {
		t.Fatal("the install was not activated")
	}
}
