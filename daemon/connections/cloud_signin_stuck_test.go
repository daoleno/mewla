package connections

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A gcloud as it behaves on a Compute Engine VM: before its sign-in link it
// asks whether to sign a person in on a VM, and reads the answer from stdin.
// --quiet takes the default (yes); without it nobody can answer and no link
// ever comes (the Google Cloud card waited until the sign-in expired).
const gcloudOnAVM = `#!/bin/sh
case " $* " in
*" --quiet "*) ;;
*)
	printf '\nYou are running on a Google Compute Engine virtual machine.\nIt is recommended that you use service accounts for authentication.\n\nYour credentials may be visible to others with access to this\nvirtual machine. Are you sure you want to authenticate with\nyour personal account?\n\nDo you want to continue (Y/n)?  ' >&2
	read answer
	;;
esac
printf 'Go to the following link in your browser, and complete the sign-in prompts:\n\n    %s\n\n' 'https://accounts.google.com/o/oauth2/auth?response_type=code&client_id=vendor&state=secret-state&code_challenge=secret-challenge' >&2
printf 'Once finished, enter the verification code provided in your browser: '
read code
`

func writeScript(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func shortCloudLimits(t *testing.T, link, finish time.Duration) {
	t.Helper()
	oldStart, oldLink, oldFinish := cloudLoginStartWait, cloudLoginLinkLimit, cloudLoginFinishLimit
	cloudLoginStartWait, cloudLoginLinkLimit, cloudLoginFinishLimit = 2*time.Second, link, finish
	t.Cleanup(func() { cloudLoginStartWait, cloudLoginLinkLimit, cloudLoginFinishLimit = oldStart, oldLink, oldFinish })
}

// waitFlow polls the flow the way the app does until it leaves waiting or the
// deadline passes.
func waitFlow(t *testing.T, m *Manager, id string, within time.Duration) *ConnectFlow {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		f := mustHandle(t, m, Request{Action: "connect_status", FlowID: id}).Flow
		if f.Status != "waiting" || time.Now().After(deadline) {
			return f
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestGcloudOnACloudVMGivesItsLinkAndCode(t *testing.T) {
	m, _, _, _ := testGCPManager(t)
	m.cloud.providers["gcp"] = testGcloudCLI{path: writeScript(t, "gcloud", gcloudOnAVM)}
	for _, profile := range []string{"throwaway", "account:same@example.com"} {
		f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gcp", Profile: profile}}).Flow
		if f.Status != "waiting" || !f.CodeRequired || !strings.HasPrefix(f.AuthorizationURL, "https://accounts.google.com/") {
			t.Fatalf("%s: no link and code on a VM: %+v", profile, f)
		}
		mustHandle(t, m, Request{Action: "connect_cancel", FlowID: f.ID})
	}
}

func TestCloudSignInThatGivesNoLinkEndsWithWhatTheCLISaid(t *testing.T) {
	shortCloudLimits(t, 300*time.Millisecond, time.Minute)
	m, _, _, _ := testGCPManager(t)
	// A question nobody can answer, whatever the flags: the CLI waits on it.
	stuck := strings.Replace(gcloudOnAVM, `*" --quiet "*) ;;`, `*" --never "*) ;;`, 1)
	m.cloud.providers["gcp"] = testGcloudCLI{path: writeScript(t, "gcloud", stuck)}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gcp", Profile: "throwaway"}}).Flow
	login := m.connectFlows[f.ID].cli
	f = waitFlow(t, m, f.ID, 5*time.Second)
	if f.Status != "failed" || !strings.Contains(f.Message, "Do you want to continue (Y/n)?") || !strings.Contains(f.Message, "your personal account?") {
		t.Fatalf("stuck sign-in did not end with its reason: %+v", f)
	}
	select {
	case <-login.done:
	case <-time.After(3 * time.Second):
		t.Fatal("stuck CLI left running")
	}
}

func TestCloudSignInThatFailsSaysWhatTheCLISaid(t *testing.T) {
	m, _, _, _ := testGCPManager(t)
	failing := strings.Replace(gcloudOnAVM, "read code\n", "read code\nprintf '\\nERROR: (gcloud.auth.login) There was a problem with web authentication. Try running again with --no-browser.\\n' >&2\nexit 1\n", 1)
	m.cloud.providers["gcp"] = testGcloudCLI{path: writeScript(t, "gcloud", failing)}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gcp", Profile: "throwaway"}}).Flow
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: "4/valid_authorization-code"})
	f = waitFlow(t, m, f.ID, 5*time.Second)
	if f.Status != "failed" || !strings.Contains(f.Message, "There was a problem with web authentication") {
		t.Fatalf("failure without the CLI's reason: %+v", f)
	}
	if strings.Contains(f.Message, "https://") || strings.Contains(f.Message, "secret-state") || strings.Contains(f.Message, "secret-challenge") {
		t.Fatalf("sign-in link reached the message: %q", f.Message)
	}

	// One that fails before any link: connect_start says why.
	early := "#!/bin/sh\nprintf 'ERROR: (gcloud.auth.login) unrecognized arguments: --frobnicate\\n' >&2\nexit 2\n"
	m.cloud.providers["gcp"] = testGcloudCLI{path: writeScript(t, "gcloud", early)}
	_, err := m.Handle(t.Context(), Request{Action: "connect_start", Input: &Input{Integration: "gcp", Profile: "throwaway"}})
	if err == nil || !strings.Contains(err.Error(), "unrecognized arguments: --frobnicate") {
		t.Fatalf("early failure without its reason: %v", err)
	}
}

func TestCloudSignInThatAsksAgainAfterTheCodeEnds(t *testing.T) {
	m, config, _, _ := testCloudManager(t)
	os.WriteFile(config, []byte("[profile test]\nregion=us-east-1\nlogin_session=someone-else\n"), 0600)
	// aws login, signing a profile in as another principal, asks to overwrite
	// it after the code; nobody can answer.
	script := "#!/bin/sh\nprintf '%s\\n' 'https://us-east-1.signin.aws.amazon.com/v1/authorize?client_id=arn:aws:signin:::devtools/cross-device&state=expected'\nread code\nprintf '\\nProfile test is already configured to use session someone-else. Do you want to overwrite it to use me instead? (y/n): '\nread answer || { printf '\\nEOF when reading a line\\n' >&2; exit 255; }\n"
	m.cloud.providers["aws"] = testAWSCLI{path: writeScript(t, "aws", script)}
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "aws", Profile: "test", AWSLogin: true}}).Flow
	if !f.CodeRequired {
		t.Fatalf("no code: %+v", f)
	}
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: base64.StdEncoding.EncodeToString([]byte("code=x&state=expected"))})
	f = waitFlow(t, m, f.ID, 5*time.Second)
	if f.Status != "failed" || !strings.Contains(f.Message, "already configured to use session") {
		t.Fatalf("sign-in waited on a question after the code: %+v", f)
	}
}

func TestCloudSaidKeepsTheReasonAndDropsTheLink(t *testing.T) {
	out := "Go to the following link in your browser:\n\n    https://accounts.google.com/o/oauth2/auth?state=abc&code_challenge=def\n\nOnce finished, enter the verification code: \nERROR: gcloud crashed (EOFError): EOF when reading a line\n\nIf you would like to report this issue, please run the following command:\n  gcloud feedback\n\nTo check gcloud for common problems, please run the following command:\n  gcloud info --run-diagnostics\n"
	said := cloudSaid(out)
	if strings.Contains(said, "https://") || strings.Contains(said, "feedback") || !strings.Contains(said, "EOF when reading a line") {
		t.Fatalf("%q", said)
	}
	if cloudSaid("eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9eyJzdWIiOiIxMjM0NTY3ODkwIn0abcdefghijklmnop is not valid\n") != "… is not valid" {
		t.Fatal("token-like word kept")
	}
	if cloudSaid("") != "" || cloudSaid("\n \n") != "" {
		t.Fatal("empty output said something")
	}
	if long := cloudSaid(strings.Repeat("word ", 200)); len(long) > 320 {
		t.Fatalf("not clipped: %d", len(long))
	}
}
