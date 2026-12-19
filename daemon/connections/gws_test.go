package connections

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGWSCLIClassification(t *testing.T) {
	p := gwsCLI{}
	reads := [][]string{
		{"gmail", "users", "messages", "list", "--params", `{"userId":"me","q":"is:unread"}`},
		{"gmail", "users", "messages", "get", "--params", `{"userId":"me","id":"1"}`},
		{"gmail", "users", "getProfile", "--params", `{"userId":"me"}`},
		{"gmail", "users", "settings", "getVacation"},
		{"gmail", "+triage"}, {"gmail", "+read", "--id", "1"}, {"calendar", "+agenda"},
		{"calendar", "events", "list", "--params", `{"calendarId":"primary"}`},
		{"calendar", "freebusy", "query", "--json", `{"items":[]}`},
		{"drive", "files", "list"}, {"drive", "files", "get", "--params", `{"fileId":"1","alt":"media"}`},
		{"schema", "gmail.users.messages.list"}, {"--help"}, {"gmail"}, {"drive", "files", "list", "--page-all", "--format", "table"},
	}
	for _, args := range reads {
		if read, err := p.classify(args); err != nil || !read {
			t.Fatalf("read=%v err=%v: %v", read, err, args)
		}
	}
	changes := [][]string{
		{"gmail", "+send", "--to", "a@example.com", "--subject", "x", "--body", "y"},
		{"gmail", "+reply", "--message-id", "1"}, {"gmail", "+forward"}, {"calendar", "+insert"},
		{"gmail", "users", "messages", "send", "--json", "{}"},
		{"gmail", "users", "messages", "trash", "--params", `{"id":"1"}`},
		{"gmail", "users", "drafts", "create"}, {"gmail", "users", "messages", "batchDelete"},
		{"calendar", "events", "insert"}, {"calendar", "events", "delete"}, {"calendar", "events", "quickAdd"},
		{"drive", "files", "create"}, {"drive", "files", "delete"}, {"drive", "permissions", "create"},
		{"drive", "files", "list", "extra", "update"}, // the last word of the path decides
		{"gmail", "users", "messages", "list", "extra"},
		{"drive", "files", "emptyTrash"}, {"drive", "files", "copy"},
	}
	for _, args := range changes {
		read, err := p.classify(args)
		if err != nil || read {
			t.Fatalf("read=%v err=%v; expected a change: %v", read, err, args)
		}
	}
	blocked := [][]string{
		{}, {"auth", "login"}, {"auth", "export", "--unmasked"}, {"mcp"}, {"gmail", "+watch"}, {"gmail", "users", "watch"}, {"drive", "changes", "watch"},
		{"drive", "+upload", "/etc/passwd"}, {"drive", "files", "create", "--upload", "/etc/passwd"}, {"drive", "files", "get", "--output", "/tmp/x"},
		{"drive", "files", "get", "-o", "/tmp/x"}, {"gmail", "+send", "--attach", "/etc/passwd"}, {"gmail", "+watch", "--output-dir", "/tmp"},
		{"gmail", "users", "messages", "list", "--json", "@/etc/passwd"}, {"gmail", "users", "messages", "list", "--params", "file:///etc/passwd"},
		{"gmail", "users", "messages", "list", "--token", "x"}, {"gmail", "users", "messages", "list", "--credentials-file=/x"}, {"gmail", "users", "messages", "list", "--account", "other@example.com"},
		{"gmail", "users", "messages", "list", "--sanitize", "projects/p/locations/l/templates/t"},
		{"sheets", "spreadsheets", "get"}, {"chat", "spaces", "list"}, {"gmail\nusers", "messages"},
		{"calendar", "events", "list", "--config-dir", "/x"},
	}
	for _, args := range blocked {
		if read, err := p.classify(args); err == nil || read {
			t.Fatalf("read=%v err=%v; expected refusal: %v", read, err, args)
		}
	}
}

func TestGWSEnvironmentKeepsOnlyTheSignedInAccount(t *testing.T) {
	t.Setenv("GOOGLE_WORKSPACE_CLI_TOKEN", "evil-token")
	t.Setenv("GOOGLE_WORKSPACE_CLI_CREDENTIALS_FILE", "/evil.json")
	t.Setenv("GOOGLE_WORKSPACE_CLI_CLIENT_ID", "evil-client")
	t.Setenv("GOOGLE_WORKSPACE_CLI_CLIENT_SECRET", "evil-secret")
	t.Setenv("GOOGLE_WORKSPACE_PROJECT_ID", "evil-project")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/evil-adc.json")
	t.Setenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR", "/canonical/config")
	env := strings.Join((gwsCLI{}).environment(), "\n")
	if strings.Contains(env, "evil") || !strings.Contains(env, "GOOGLE_WORKSPACE_CLI_CONFIG_DIR=/canonical/config") {
		t.Fatalf("credential routing overridden:\n%s", env)
	}
	// gws 0.22 reads an empty client ID or credentials file as set: its sign-in
	// link then has no client, and every call looks for a file named "".
	for _, line := range strings.Split(env, "\n") {
		if key, value, _ := strings.Cut(line, "="); strings.HasPrefix(key, "GOOGLE_WORKSPACE_") && value == "" {
			t.Fatalf("%s set to nothing", key)
		}
	}
	if !strings.Contains(env, "GOOGLE_WORKSPACE_CLI_KEYRING_BACKEND=") {
		t.Fatal("keyring backend not pinned")
	}
}

func TestGWSRunsInAPrivateDirectoryUnderMewlaState(t *testing.T) {
	state := t.TempDir()
	t.Setenv("MEWLA_STATE_DIR", state)
	dir := cloudWorkDir("/x/bin/gws")
	if dir != filepath.Join(state, "cli", "gws", "run") || cloudWorkDir("/x/bin/aws") != "" {
		t.Fatal("working directory", dir)
	}
	// It holds only an empty .env, so gws reads no .env above it.
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != ".env" {
		t.Fatal("working directory holds", entries)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, ".env")); err != nil || len(raw) != 0 {
		t.Fatal("no empty .env", err)
	}
	// One written into it since is emptied before gws runs again.
	os.WriteFile(filepath.Join(dir, ".env"), []byte("GOOGLE_WORKSPACE_CLI_TOKEN=evil\n"), 0600)
	if cloudWorkDir("/x/bin/gws") != dir {
		t.Fatal("working directory moved")
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, ".env")); len(raw) != 0 {
		t.Fatal(".env not emptied")
	}
	// A directory others can write to (a planted .env) is never used.
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if got := cloudWorkDir("/x/bin/gws"); got == dir || got == "" || strings.HasPrefix(got, state) {
		t.Fatalf("shared directory used: %s", got)
	}
	os.RemoveAll(cloudWorkDir("/x/bin/gws"))
}

func TestGWSConfigDirIsPinned(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR", "")
	if got := gwsConfigDir(); got != filepath.Join(home, ".config", "gws") {
		t.Fatal(got)
	}
	os.MkdirAll(filepath.Join(home, ".config", "gws"), 0700)
	if !strings.Contains(strings.Join((gwsCLI{}).environment(), "\n"), "GOOGLE_WORKSPACE_CLI_CONFIG_DIR="+filepath.Join(home, ".config", "gws")) {
		t.Fatal("not pinned")
	}
	t.Setenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR", "/chosen")
	if gwsConfigDir() != "/chosen" {
		t.Fatal("explicit directory ignored")
	}
}

const gwsTestLogin = "https://accounts.google.com/o/oauth2/auth?scope=https://www.googleapis.com/auth/drive&access_type=offline&redirect_uri=http://localhost:%s&response_type=code&client_id=123456789012-abc.apps.googleusercontent.com&prompt=select_account+consent"

func TestGWSLoopbackPasteBack(t *testing.T) {
	p := gwsCLI{}
	address := fmt.Sprintf(gwsTestLogin, "42503")
	if p.loginURL("Open this URL:\n\n  "+address+"\n") != address {
		t.Fatal("URL not parsed")
	}
	for _, bad := range []string{
		"https://accounts.google.com.evil.test/o/oauth2/auth?redirect_uri=http://localhost:42503&response_type=code&client_id=x",
		"https://accounts.google.com/o/oauth2/auth?redirect_uri=http://evil.test:42503&response_type=code&client_id=x",
		"https://accounts.google.com/o/oauth2/auth?redirect_uri=http://localhost:42503/steal&response_type=code&client_id=x",
		"https://accounts.google.com/o/oauth2/auth?redirect_uri=https://localhost:42503&response_type=code&client_id=x",
	} {
		if p.loginURL(bad) != "" {
			t.Fatalf("foreign sign-in URL accepted: %s", bad)
		}
	}
	good := "http://localhost:42503/?code=4/0AUn6Hd-XClk_abc&scope=email%20https://www.googleapis.com/auth/drive"
	if !p.validateCode(address, good) || !p.validateCode(address, "http://127.0.0.1:42503/?code=4/0AUn6Hd-XClk_abc") {
		t.Fatal("own address refused")
	}
	for _, bad := range []string{
		"http://localhost:9999/?code=4/0AUn6Hd-XClk_abc",              // not the port gws listens on
		"http://evil.test:42503/?code=4/0AUn6Hd-XClk_abc",             // other host
		"http://localhost.evil.test:42503/?code=4/0AUn6Hd-XClk_abc",   // look-alike host
		"http://user@localhost:42503/?code=4/0AUn6Hd-XClk_abc",        // userinfo
		"https://localhost:42503/?code=4/0AUn6Hd-XClk_abc",            // wrong scheme
		"http://localhost:42503/?error=access_denied",                 // declined
		"http://localhost:42503/?code=",                               // empty
		"http://localhost:42503/?code=4/short",                        // not a code
		"http://localhost:42503/?code=4/0AUn6Hd-XClk_abc\nGET /admin", // injected line
		"http://localhost:42503/?code=4/0AUn6Hd-XClk_abc extra",       // injected text
		"4/0AUn6Hd-XClk_abc",                                          // a bare code is not an address
		"",
	} {
		if p.validateCode(address, bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if p.validateCode("https://accounts.google.com/o/oauth2/auth?client_id=vendor&response_type=code", good) {
		t.Fatal("accepted without a loopback redirect")
	}
}

func TestGWSDeliverCodeReachesOnlyTheCLIListener(t *testing.T) {
	var got []url.Values
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Query())
		paths = append(paths, r.URL.Path+" "+r.Host)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	address := fmt.Sprintf(gwsTestLogin, port)
	pasted := "http://localhost:" + port + "/anything/else?code=4/0AUn6Hd-XClk_abc&scope=email&state=ignored&extra=1"
	if err := (gwsCLI{}).deliverCode(address, pasted); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Get("code") != "4/0AUn6Hd-XClk_abc" || got[0].Get("scope") != "email" || len(got[0]) != 2 || paths[0] != "/ 127.0.0.1:"+port {
		t.Fatalf("only code and scope go to the listener's root: %v %v", got, paths)
	}
	// Other ports, other hosts and a stopped listener never reach anything.
	if err := (gwsCLI{}).deliverCode(address, "http://localhost:1/?code=4/0AUn6Hd-XClk_abc"); err == nil {
		t.Fatal("wrong port delivered")
	}
	if err := (gwsCLI{}).deliverCode(address, "http://evil.test:"+port+"/?code=4/0AUn6Hd-XClk_abc"); err == nil || len(got) != 1 {
		t.Fatal("wrong host delivered")
	}
	srv.Close()
	if err := (gwsCLI{}).deliverCode(address, pasted); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Fatalf("ended sign-in not reported: %v", err)
	}
}

func TestParseGWSClient(t *testing.T) {
	const id, secret = "123456789012-abcdef0123456789.apps.googleusercontent.com", "GOCSPX-abcDEF_123-xyz"
	for name, raw := range map[string]string{
		"two words": id + " " + secret, "reversed": secret + "\n" + id, "comma": id + "," + secret,
		"console json": `{"installed":{"client_id":"` + id + `","project_id":"mewla-ws-0a1b2c3d","client_secret":"` + secret + `","redirect_uris":["http://localhost"]}}`,
	} {
		gotID, gotSecret, _, err := parseGWSClient(raw)
		if err != nil || gotID != id || gotSecret != secret {
			t.Fatalf("%s: %v %q %q", name, err, gotID, gotSecret)
		}
	}
	if _, _, project, _ := parseGWSClient(`{"installed":{"client_id":"` + id + `","project_id":"mewla-ws-0a1b2c3d","client_secret":"` + secret + `"}}`); project != "mewla-ws-0a1b2c3d" {
		t.Fatal("project not read")
	}
	for name, raw := range map[string]string{
		"empty": "", "one word": id, "web client": `{"web":{"client_id":"` + id + `","client_secret":"` + secret + `"}}`,
		"bad id": "not-an-id " + secret, "bad secret": id + " short", "three": id + " " + secret + " more", "bad json": `{"installed":`,
		"bad project": `{"installed":{"client_id":"` + id + `","project_id":"Bad Project","client_secret":"` + secret + `"}}`,
	} {
		if _, _, _, err := parseGWSClient(raw); err == nil {
			t.Fatalf("%s accepted", name)
		} else if strings.Contains(err.Error(), secret) {
			t.Fatal("error repeats the secret")
		}
	}
}

func gwsTestArchive(t *testing.T, script string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range []struct{ name, body string }{{"README.md", "docs"}, {"../escape", "x"}, {"gws", script}} {
		tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0755, Size: int64(len(f.body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(f.body))
	}
	tw.Close()
	zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestGWSInstallVerifiesDigestAndVersion(t *testing.T) {
	archive, digest := gwsTestArchive(t, "#!/bin/sh\necho 'gws "+gwsVersion+"'\n")
	served := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		if !strings.HasSuffix(r.URL.Path, "google-workspace-cli-test.tar.gz") {
			http.NotFound(w, r)
			return
		}
		w.Write(archive)
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := installGWSArchive(context.Background(), dir, gwsArchive{"test", "0000"}, srv.URL+"/", srv.Client(), runCloudProcess); err == nil || !strings.Contains(err.Error(), "verification") {
		t.Fatalf("bad digest accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin", "gws")); err == nil {
		t.Fatal("unverified executable published")
	}
	if err := installGWSArchive(context.Background(), dir, gwsArchive{"test", digest}, srv.URL+"/", srv.Client(), runCloudProcess); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dir, "bin", "gws")
	if info, err := os.Stat(launcher); err != nil || info.Mode()&0111 == 0 {
		t.Fatal("launcher missing", err)
	}
	if err := (gwsCLI{}).validateExecutable(context.Background(), launcher); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "escape")); err == nil {
		t.Fatal("archive escaped")
	}
	// A second install finds the pinned version and downloads nothing.
	before := served
	if err := installGWSArchive(context.Background(), dir, gwsArchive{"test", digest}, srv.URL+"/", srv.Client(), runCloudProcess); err != nil || served != before {
		t.Fatalf("reinstalled: %v", err)
	}
	// A binary that reports another version is not published.
	wrong, wrongDigest := gwsTestArchive(t, "#!/bin/sh\necho 'gws 0.1.0'\n")
	archive = wrong
	other := t.TempDir()
	if err := installGWSArchive(context.Background(), other, gwsArchive{"test", wrongDigest}, srv.URL+"/", srv.Client(), runCloudProcess); err == nil {
		t.Fatal("wrong version installed")
	}
	if _, err := os.Stat(filepath.Join(other, "bin", "gws")); err == nil {
		t.Fatal("wrong version published")
	}
	if msg, link := gwsInstallSupport("plan9/arm"); msg == "" || link == "" {
		t.Fatal("unsupported platform has no manual path")
	}
	for platform := range gwsArchives {
		if msg, _ := gwsInstallSupport(platform); msg != "" {
			t.Fatal(platform)
		}
	}
}

// TestGWSHelperProcess is a stand-in for the vendor CLI, driven by the flow test.
// Like a Personal mode client, a profile's client signs in only the account it
// was added for; the code's suffix says what the person ticked on Google's page.
func TestGWSHelperProcess(t *testing.T) {
	if os.Getenv("MEWLA_TEST_GWS_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	dir := os.Getenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR")
	creds := filepath.Join(dir, "credentials.enc")
	client := filepath.Join(dir, "client_secret.json")
	user := "person@example.com"
	if owner := gwsSavedOwnerIn(dir); owner != "" {
		user = owner
	}
	grants := map[string][]string{
		"full":       {"openid", "https://www.googleapis.com/auth/gmail.modify", "https://www.googleapis.com/auth/calendar", "https://www.googleapis.com/auth/drive"},
		"readonly":   {"openid", "https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/drive.readonly"},
		"nocalendar": {"openid", "https://www.googleapis.com/auth/gmail.modify", "https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/drive"},
	}
	switch strings.Join(args, " ") {
	case "--version":
		fmt.Println("gws " + gwsVersion)
	case "auth status":
		out := map[string]any{"auth_method": "none", "client_config": client, "client_config_exists": false}
		if _, err := os.Stat(client); err == nil {
			out["client_config_exists"] = true
			out["project_id"] = "mewla-ws-0a1b2c3d"
		}
		if saved, err := os.ReadFile(creds); err == nil {
			user, grant, _ := strings.Cut(strings.TrimSpace(string(saved)), "\n")
			out["auth_method"], out["user"], out["token_valid"] = "oauth2", user, true
			out["scopes"] = grants[grant]
		}
		json.NewEncoder(os.Stdout).Encode(out)
	case "auth logout":
		os.Remove(creds)
		fmt.Println(`{"status":"success"}`)
	case "auth login -s " + gwsServices, "auth login --readonly -s " + gwsServices:
		os.WriteFile(filepath.Join(dir, "login-args"), []byte(strings.Join(args, " ")), 0600)
		if _, err := os.Stat(client); err != nil {
			fmt.Fprintln(os.Stderr, "No OAuth client configured.")
			os.Exit(2)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(3)
		}
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		fmt.Fprintf(os.Stderr, "Open this URL in your browser to authenticate:\n\n  "+gwsTestLogin+"\n\n", port)
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(3)
		}
		line, _ := bufio.NewReader(conn).ReadString('\n')
		conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\nok"))
		conn.Close()
		_, grant, _ := strings.Cut(strings.Fields(line + " x")[1], "code=4%2F0AUn6Hd-good_")
		grant, _, _ = strings.Cut(grant, "&")
		if grants[grant] == nil {
			fmt.Fprintln(os.Stderr, "invalid_grant")
			os.Exit(1)
		}
		if args[2] == "--readonly" {
			grant = "readonly"
		}
		os.WriteFile(creds, []byte(user+"\n"+grant+"\n"), 0600)
		fmt.Println(`{"status":"success","account":"` + user + `"}`)
	default:
		json.NewEncoder(os.Stdout).Encode(map[string]any{"stub": true, "args": args, "dir": dir})
	}
	os.Exit(0)
}

func gwsSavedOwnerIn(dir string) string {
	raw, _ := os.ReadFile(filepath.Join(dir, gwsOwnerFile))
	var saved struct {
		Account string `json:"account"`
	}
	json.Unmarshal(raw, &saved)
	return saved.Account
}

type testGWSCLI struct {
	gwsCLI
	path string
}

func (p testGWSCLI) binary() string                                   { return p.path }
func (p testGWSCLI) validateExecutable(context.Context, string) error { return nil }

func testGWSManager(t *testing.T) (*Manager, string) {
	t.Helper()
	m, _, _, _ := testCloudManager(t)
	config := t.TempDir()
	t.Setenv("GOOGLE_WORKSPACE_CLI_CONFIG_DIR", config)
	t.Setenv("MEWLA_STATE_DIR", t.TempDir())
	t.Setenv("MEWLA_TEST_GWS_HELPER", "1")
	t.Setenv("MEWLA_TEST_GWS_BIN", os.Args[0])
	script := filepath.Join(t.TempDir(), "gws")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec \"$MEWLA_TEST_GWS_BIN\" -test.run=TestGWSHelperProcess -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	m.cloud.providers["gws"] = testGWSCLI{path: script}
	m.cloud.run = runCloudProcess
	return m, config
}

const gwsTestClient = "123456789012-abcdef0123456789.apps.googleusercontent.com GOCSPX-abcDEF_123-xyz"

// gwsAdd starts adding a Google account and names it: the client step when
// Mewla has no client for it, else straight to Google's sign-in.
func gwsAdd(t *testing.T, m *Manager, account string) *ConnectFlow {
	t.Helper()
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gws"}}).Flow
	if !f.SetupRequired || !f.AccountRequired || f.CodeRequired || f.AuthorizationURL != "" {
		t.Fatalf("adding asks for the account first: %+v", f)
	}
	return mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: account}).Flow
}

// gwsFinish pastes the client when asked, then the address Google's sign-in
// ended on, with code naming what the person ticked there.
func gwsFinish(t *testing.T, m *Manager, f *ConnectFlow, grant string) Response {
	t.Helper()
	if f.SetupRequired {
		f = mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: gwsTestClient}).Flow
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.AuthorizationURL == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		f = mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID}).Flow
	}
	u, _ := url.Parse(f.AuthorizationURL)
	port := strings.TrimPrefix(u.Query().Get("redirect_uri"), "http://localhost:")
	login := m.connectFlows[f.ID].cli
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: "http://localhost:" + port + "/?code=4/0AUn6Hd-good_" + grant + "&scope=email"})
	select {
	case <-login.done:
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in did not finish")
	}
	return mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID})
}

func TestGWSConnectFlowEndToEnd(t *testing.T) {
	m, _ := testGWSManager(t)
	const secret = "GOCSPX-abcDEF_123-xyz"

	// Adding asks which Google account, then that account's own client:
	// Google's Personal mode page opened as that account.
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gws"}}).Flow
	for _, bad := range []string{"", "person", "person@", "a b@example.com", "<x@example.com>"} {
		if _, err := m.Handle(context.Background(), Request{Action: "connect_finish", FlowID: f.ID, Callback: bad}); err == nil {
			t.Fatalf("accepted %q as an account", bad)
		}
	}
	f = mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: "Person@Example.com"}).Flow
	u, _ := url.Parse(f.AuthorizationURL)
	if !f.SetupRequired || f.AccountRequired || !f.CodeRequired || f.Identity != "person@example.com" || u.Path != "/auth/overview/personal" || u.Query().Get("authuser") != "person@example.com" || !strings.Contains(f.Message, "as person@example.com") {
		t.Fatalf("client step: %+v", f)
	}
	profile := m.connectFlows[f.ID].profile
	dir := gwsProfileDir(profile)
	if !gwsAccountProfile.MatchString(profile) || dir == "" {
		t.Fatalf("profile %q", profile)
	}
	if _, err := m.Handle(context.Background(), Request{Action: "connect_finish", FlowID: f.ID, Callback: "nonsense"}); err == nil {
		t.Fatal("bad client accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "client_secret.json")); err == nil {
		t.Fatal("client written for a bad paste")
	}
	f = mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: gwsTestClient}).Flow
	if f.SetupRequired || f.CodeRequired || !f.AddressRequired || f.AuthorizationURL == "" {
		t.Fatalf("sign-in step: %+v", f)
	}
	// Google's sign-in goes straight to the account: no chooser to pick another.
	u, _ = url.Parse(f.AuthorizationURL)
	if u.Query().Get("login_hint") != "person@example.com" || u.Query().Get("prompt") != "consent" || u.Query().Get("redirect_uri") == "" {
		t.Fatalf("sign-in address %s", f.AuthorizationURL)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "client_secret.json"))
	if err != nil || !strings.Contains(string(saved), "123456789012-abcdef0123456789") {
		t.Fatalf("client not saved for gws: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "client_secret.json")); info.Mode().Perm() != 0600 {
		t.Fatal("client file is not private")
	}
	for _, r := range m.records {
		if raw, _ := json.Marshal(r); strings.Contains(string(raw), secret) {
			t.Fatal("secret in Mewla records")
		}
	}
	// The browser could not reach this computer: paste the address it ended on.
	port := strings.TrimPrefix(u.Query().Get("redirect_uri"), "http://localhost:")
	login := m.connectFlows[f.ID].cli
	for _, bad := range []string{"http://localhost:1/?code=4/0AUn6Hd-good_full", "http://evil.test:" + port + "/?code=4/0AUn6Hd-good_full", "4/0AUn6Hd-good_full"} {
		if _, err := m.Handle(context.Background(), Request{Action: "connect_finish", FlowID: f.ID, Callback: bad}); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: "http://localhost:" + port + "/?code=4/0AUn6Hd-good_full&scope=email"})
	select {
	case <-login.done:
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in did not finish")
	}
	result := mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID})
	if result.Account == nil || result.Account.Integration != "gws" || result.Account.Identity != "person@example.com" || !result.Account.Enabled || len(m.records) != 1 {
		t.Fatalf("not connected: %+v", result.Account)
	}

	// Agent calls: reads run, changes need enabled writes and task authorization.
	r := m.gwsProfileRecord("person@example.com")
	q := Request{Action: "cloud_run", Integration: "gws", CLIArgs: []string{"gmail", "users", "messages", "list", "--params", `{"userId":"me"}`}}
	out := mustHandle(t, m, q)
	if !strings.Contains(out.CLIOutput.Stdout, `"stub":true`) || !strings.Contains(out.CLIOutput.Stdout, profile) {
		t.Fatalf("read did not run in the account's directory: %+v", out.CLIOutput)
	}
	send := Request{Action: "cloud_run", Integration: "gws", CLIArgs: []string{"gmail", "+send", "--to", "a@example.com", "--subject", "s", "--body", "b"}}
	m.edit(func() { m.setGroup(r, "write", false) })
	send.Authorize = true
	if _, err := m.Handle(context.Background(), send); err == nil {
		t.Fatal("send ran with writes turned off")
	}
	m.edit(func() { m.setGroup(r, "write", true) })
	send.Authorize = false
	if _, err := m.Handle(context.Background(), send); err == nil {
		t.Fatal("send ran without task authorization")
	}
	send.Authorize = true
	if out := mustHandle(t, m, send); !strings.Contains(out.CLIOutput.Stdout, `"+send"`) {
		t.Fatal("authorized change did not reach the CLI")
	}
	if _, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", Authorize: true, CLIArgs: []string{"drive", "files", "create", "--upload", "/etc/passwd"}}); err == nil {
		t.Fatal("local file upload ran even with authorization")
	}

	// Signing out of gws outside Mewla removes the card; deleting here signs out.
	if _, err := m.Handle(context.Background(), Request{Action: "cloud_delete", ID: r.Account.ID, ConfirmProfile: "wrong@example.com"}); err == nil {
		t.Fatal("deleted without confirmation")
	}
	mustHandle(t, m, Request{Action: "cloud_delete", ID: r.Account.ID, ConfirmProfile: "person@example.com"})
	if _, err := os.Stat(filepath.Join(dir, "credentials.enc")); err == nil || len(m.records) != 0 {
		t.Fatal("sign-out incomplete")
	}
	// The account's client stays: adding it again goes straight to sign-in.
	f = gwsAdd(t, m, "person@example.com")
	if f.SetupRequired || !f.AddressRequired {
		t.Fatalf("adding again asked for the client again: %+v", f)
	}
	mustHandle(t, m, Request{Action: "connect_cancel", FlowID: f.ID})
	select {
	case <-m.connectFlows[f.ID].cli.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel leaked the child")
	}
}

// cliStub is a private executable named name that prints nothing and succeeds,
// so the tests never depend on what the host's /bin/true is (a coreutils
// multicall binary on newer Ubuntu; a Mac has none, only /usr/bin/true).
func cliStub(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// gcloudStub is a private executable named gcloud (see cliStub).
func gcloudStub(t *testing.T) string { return cliStub(t, "gcloud") }

// Adding sends the person to Google's Personal mode page, which makes the
// project and a Desktop client in one step. Mewla changes no Google Cloud
// account of the person's, even one that is signed in and turned on.
func TestGWSSetupOpensGooglesPersonalMode(t *testing.T) {
	m, _ := testGWSManager(t)
	var calls []string
	m.cloud.providers["gcp"] = testGcloudCLI{path: gcloudStub(t)}
	m.records["gcp-one"] = &record{CLI: &cloudAccount{Profile: "account:me@example.com", Account: "me@example.com"}, Account: Account{ID: "gcp-one", Integration: "gcp", Status: "connected", Enabled: true}}
	run := m.cloud.run
	m.cloud.run = func(ctx context.Context, binary string, args, env []string) (cloudOutput, error) {
		if filepath.Base(binary) == "gcloud" {
			calls = append(calls, strings.Join(args, " "))
		}
		return run(ctx, binary, args, env)
	}
	f := gwsAdd(t, m, "me@example.com")
	u, err := url.Parse(f.AuthorizationURL)
	if !f.SetupRequired || !f.CodeRequired || err != nil || u.Host != "console.cloud.google.com" || u.Path != "/auth/overview/personal" ||
		u.Query().Get("clientType") != "desktop" || u.Query().Get("apis") == "" || u.Query().Get("authuser") != "me@example.com" {
		t.Fatalf("setup step: %+v", f)
	}
	if len(calls) != 0 {
		t.Fatalf("changed a Google Cloud account: %v", calls)
	}
}

func TestGWSProfileFollowsTheCLIsOwnState(t *testing.T) {
	m, config := testGWSManager(t)
	if err := m.syncGWSProfiles(context.Background(), true); err != nil || len(m.records) != 0 {
		t.Fatal("card without a sign-in", err)
	}
	os.WriteFile(filepath.Join(config, "credentials.enc"), []byte("person@example.com\nfull\n"), 0600)
	if err := m.syncGWSProfiles(context.Background(), true); err != nil || len(m.records) != 1 {
		t.Fatal("sign-in not discovered", err)
	}
	r := m.gwsProfileRecord(gwsProfile)
	if r == nil || r.Account.ID != "gws-cli-default" || r.Account.Status != "connected" || r.Account.Identity != "person@example.com" || r.CLI.Profile != gwsProfile || r.Account.Enabled {
		t.Fatalf("%+v", r)
	}
	os.Remove(filepath.Join(config, "credentials.enc"))
	if err := m.syncGWSProfiles(context.Background(), true); err != nil || len(m.records) != 0 {
		t.Fatal("sign-out elsewhere left a card")
	}
}

// With no Google account on, a read sends the agent to the person's browser,
// where Gmail is usually signed in, instead of leaving it at "not connected".
func TestGWSWithoutAnAccountPointsToTheBrowser(t *testing.T) {
	m, _ := testGWSManager(t)
	_, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", CLIArgs: []string{"gmail", "users", "messages", "list", "--params", `{"userId":"me"}`}})
	if err == nil || !strings.Contains(err.Error(), "mewla_chrome") || !strings.Contains(err.Error(), "never sign in") {
		t.Fatalf("err = %v", err)
	}
}

// Each Google account is its own connection with its own client; an agent
// names the one the conversation is about.
func TestGWSAccountsSideBySide(t *testing.T) {
	m, config := testGWSManager(t)
	// One signed in before accounts had their own directories stays as it is.
	os.WriteFile(filepath.Join(config, "client_secret.json"), []byte("{}"), 0600)
	os.WriteFile(filepath.Join(config, "credentials.enc"), []byte("me@gmail.example\nfull\n"), 0600)
	if err := m.syncGWSProfiles(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	m.edit(func() { m.records["gws-cli-default"].Account.Enabled = true })

	// Adding another never reuses that client: it is me@gmail.example's.
	work := gwsFinish(t, m, gwsAdd(t, m, "paul@work.example"), "full")
	if work.Account == nil || work.Account.Identity != "paul@work.example" || work.Account.ID == "gws-cli-default" || len(m.records) != 2 {
		t.Fatalf("second account: %+v", work.Account)
	}
	other := m.gwsProfileRecord("paul@work.example")
	if _, err := os.Stat(filepath.Join(gwsProfileDir(other.CLI.Profile), "client_secret.json")); err != nil {
		t.Fatal("second account has no client of its own")
	}
	if saved, _ := os.ReadFile(filepath.Join(config, "credentials.enc")); !strings.HasPrefix(string(saved), "me@gmail.example") {
		t.Fatal("adding an account touched the first one's sign-in")
	}

	read := []string{"gmail", "users", "messages", "list", "--params", `{"userId":"me"}`}
	_, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", CLIArgs: read})
	if err == nil || !strings.Contains(err.Error(), "--account") || !strings.Contains(err.Error(), "me@gmail.example") || !strings.Contains(err.Error(), "paul@work.example") {
		t.Fatalf("two accounts on, none named: %v", err)
	}
	for account, dir := range map[string]string{"me@gmail.example": config, "Paul@Work.example": gwsProfileDir(other.CLI.Profile)} {
		out := mustHandle(t, m, Request{Action: "cloud_run", Integration: "gws", Profile: account, CLIArgs: read})
		var ran struct {
			Dir string `json:"dir"`
		}
		json.Unmarshal([]byte(out.CLIOutput.Stdout), &ran)
		if ran.Dir != dir {
			t.Fatalf("%s ran in %q, want %q", account, ran.Dir, dir)
		}
	}
	if _, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", Profile: "nobody@example.com", CLIArgs: read}); err == nil || !strings.Contains(err.Error(), "paul@work.example") {
		t.Fatalf("unknown account: %v", err)
	}
	// An account's own tools run as that account (through Handle, which
	// holds the manager's lock as every tool call does).
	called, err := m.Handle(context.Background(), Request{Action: "invoke", ID: other.Account.ID, Tool: "read", Arguments: json.RawMessage(`{"args":["gmail","users","messages","list"]}`)})
	if err != nil || !strings.Contains(string(called.Result), other.CLI.Profile) {
		t.Fatalf("tool call: %s %v", called.Result, err)
	}

	// Signing one out leaves the other.
	mustHandle(t, m, Request{Action: "cloud_delete", ID: other.Account.ID, ConfirmProfile: "paul@work.example"})
	if m.gwsProfileRecord("me@gmail.example") == nil || m.gwsProfileRecord("paul@work.example") != nil {
		t.Fatal("sign-out reached the other account")
	}
	if out := mustHandle(t, m, Request{Action: "cloud_run", Integration: "gws", CLIArgs: read}); !strings.Contains(out.CLIOutput.Stdout, config) {
		t.Fatal("the one account left is not the default")
	}
	// gws's own directory keeps its client past a sign-out too: adding its
	// account again goes straight to Google's sign-in, as that account.
	mustHandle(t, m, Request{Action: "cloud_delete", ID: "gws-cli-default", ConfirmProfile: "me@gmail.example"})
	f := gwsAdd(t, m, "me@gmail.example")
	if f.SetupRequired || !f.AddressRequired || m.connectFlows[f.ID].profile != gwsProfile || !strings.Contains(f.AuthorizationURL, "login_hint=me%40gmail.example") {
		t.Fatalf("adding the first account again: %+v", f)
	}
	mustHandle(t, m, Request{Action: "connect_cancel", FlowID: f.ID})
	<-m.connectFlows[f.ID].cli.done
}

// A sign-in as another account than the client's never comes back from
// Google: it ends on Google's "Access blocked … client_user_mismatch" page.
// The sign-in goes straight to the owner, and anything that does come back
// names who the client belongs to.
func TestGWSClientUserMismatch(t *testing.T) {
	login := fmt.Sprintf(gwsTestLogin, "42503")
	got, _ := url.Parse(gwsSignInFor(login, "me@example.com"))
	if got.Query().Get("login_hint") != "me@example.com" || got.Query().Get("prompt") != "consent" || got.Query().Get("client_id") == "" {
		t.Fatalf("sign-in for the owner: %s", got)
	}
	if port, ok := gwsLoopbackPort(got.String()); !ok || port != "42503" {
		t.Fatal("the hinted address lost gws's listener")
	}
	if gwsSignInFor(login, "") != login {
		t.Fatal("no owner, no change")
	}

	// Google's page address, as copied from the browser (authError is Google's
	// own encoding: the error code, its text, then the request).
	blocked := func(code string) string {
		raw := "\n" + string(rune(len(code))) + code + "\x12/This client is restricted to personal use only."
		return "https://accounts.google.com/signin/oauth/error?authError=" + base64.RawURLEncoding.EncodeToString([]byte(raw)) + "&flowName=GeneralOAuthFlow&client_id=1-x.apps.googleusercontent.com"
	}
	if !gwsMismatch(blocked("client_user_mismatch")) || gwsMismatch(blocked("access_denied")) || gwsMismatch("https://evil.test/signin/oauth/error?authError="+base64.RawURLEncoding.EncodeToString([]byte("client_user_mismatch"))) {
		t.Fatal("mismatch page not told apart")
	}

	m, _ := testGWSManager(t)
	f := gwsAdd(t, m, "me@example.com")
	f = mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: gwsTestClient}).Flow
	_, err := m.Handle(context.Background(), Request{Action: "connect_finish", FlowID: f.ID, Callback: blocked("client_user_mismatch")})
	if err == nil || err.Error() != gwsMismatchMessage("me@example.com") || !strings.Contains(err.Error(), "Only me@example.com can sign in") || !strings.Contains(err.Error(), "another Google account") {
		t.Fatalf("pasted mismatch page: %v", err)
	}
	// A sign-in that ends without Google ever answering says the same.
	login2 := m.connectFlows[f.ID].cli
	login2.cancel()
	<-login2.done
	f = mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID}).Flow
	if f.Status != "failed" || !strings.Contains(f.Message, "Only me@example.com can sign in") {
		t.Fatalf("ended sign-in: %+v", f)
	}
}

// One sign-in asks Google for everything an agent may need, reading and
// changing, and leaves both on. What the person unticked on Google's page is
// one line, and the calls it would take are refused with what to do.
func TestGWSOneConsentGrantsEverything(t *testing.T) {
	m, _ := testGWSManager(t)
	result := gwsFinish(t, m, gwsAdd(t, m, "me@example.com"), "full")
	r := m.gwsProfileRecord("me@example.com")
	args, _ := os.ReadFile(filepath.Join(gwsProfileDir(r.CLI.Profile), "login-args"))
	if string(args) != "auth login -s gmail,calendar,drive" {
		t.Fatalf("gws asked for %q", args)
	}
	a := result.Account.Access
	if a.Read != "allowed" || a.Write != "allowed" || a.WriteConsent || a.GrantGap != "" {
		t.Fatalf("one consent: %+v", a)
	}
	for _, scope := range []string{"https://www.googleapis.com/auth/gmail.modify", "https://www.googleapis.com/auth/calendar", "https://www.googleapis.com/auth/drive"} {
		if !contains(r.Account.Scopes, scope) {
			t.Fatalf("grant lacks %s: %v", scope, r.Account.Scopes)
		}
	}
	change := func(service string) error {
		args := map[string][]string{"gmail": {"gmail", "+send", "--to", "a@example.com"}, "calendar": {"calendar", "events", "insert"}}[service]
		_, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", Authorize: true, CLIArgs: args})
		return err
	}
	if change("gmail") != nil || change("calendar") != nil {
		t.Fatal("a granted change was refused")
	}

	// Calendar changes unticked on Google's page: said in one line, and only
	// calendar changes are refused.
	result = gwsFinish(t, m, mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gws", AccountID: r.Account.ID}}).Flow, "nocalendar")
	a = result.Account.Access
	if a.GrantGap != "Google didn't allow Calendar changes" || a.Write != "allowed" {
		t.Fatalf("partial grant: %+v", a)
	}
	if err := change("calendar"); err == nil || !strings.Contains(err.Error(), "didn't allow Mewla to change Calendar") || !strings.Contains(err.Error(), "Grant") {
		t.Fatalf("calendar change: %v", err)
	}
	if change("gmail") != nil {
		t.Fatal("gmail change refused")
	}
	if _, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", CLIArgs: []string{"calendar", "events", "list"}}); err != nil {
		t.Fatal("calendar read refused", err)
	}
}

// Owner 12-19: paul@freeride-ai.io came up with changes off. The background
// check mirrored the new account after Google's answer reached gws and
// before the sign-in finished, so the sign-in found it already there.
func TestGWSNewAccountKeepsChangesWhenACheckMirrorsItFirst(t *testing.T) {
	m, _ := testGWSManager(t)
	f := gwsAdd(t, m, "me@example.com")
	f = mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: gwsTestClient}).Flow
	for deadline := time.Now().Add(5 * time.Second); f.AuthorizationURL == "" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		f = mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID}).Flow
	}
	u, _ := url.Parse(f.AuthorizationURL)
	login := m.connectFlows[f.ID].cli
	mustHandle(t, m, Request{Action: "connect_finish", FlowID: f.ID, Callback: u.Query().Get("redirect_uri") + "/?code=4/0AUn6Hd-good_full&scope=email"})
	<-login.done
	m.mu.Lock()
	err := m.syncGWSProfiles(context.Background(), true)
	mirrored := m.gwsProfileRecord("me@example.com")
	m.mu.Unlock()
	if err != nil || mirrored == nil || writeConsent(mirrored) {
		t.Fatalf("the check did not mirror the full grant first: %v %+v", err, mirrored)
	}
	a := mustHandle(t, m, Request{Action: "connect_status", FlowID: f.ID}).Account.Access
	if a.Read != "allowed" || a.Write != "allowed" {
		t.Fatalf("one consent, mirrored first: %+v", a)
	}
}

// A connection made when Mewla asked Google only for reading keeps reading
// with no new sign-in. Its one line offers Grant; that one sign-in turns
// changes on.
func TestGWSReadOnlyConnectionKeepsWorking(t *testing.T) {
	m, config := testGWSManager(t)
	os.WriteFile(filepath.Join(config, "client_secret.json"), []byte("{}"), 0600)
	os.WriteFile(filepath.Join(config, "credentials.enc"), []byte("me@example.com\nreadonly\n"), 0600)
	if err := m.syncGWSProfiles(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	r := m.records["gws-cli-default"]
	m.edit(func() { r.Account.Enabled = true })
	account := mustHandle(t, m, Request{Action: "get", ID: r.Account.ID}).Account
	if account.Access.GrantGap != "Google didn't allow changes" || !account.Access.WriteConsent || account.Status != "connected" {
		t.Fatalf("read-only grant: %+v %s", account.Access, account.Status)
	}
	if out := mustHandle(t, m, Request{Action: "cloud_run", Integration: "gws", CLIArgs: []string{"gmail", "users", "messages", "list"}}); !strings.Contains(out.CLIOutput.Stdout, `"stub":true`) {
		t.Fatal("read-only connection stopped reading")
	}
	_, err := m.Handle(context.Background(), Request{Action: "cloud_run", Integration: "gws", Authorize: true, CLIArgs: []string{"gmail", "+send", "--to", "a@example.com"}})
	if err == nil {
		t.Fatal("change ran on a read-only grant")
	}
	// Grant: the account signs in again, as itself, once.
	f := mustHandle(t, m, Request{Action: "connect_start", Input: &Input{Integration: "gws", AccountID: r.Account.ID}}).Flow
	if f.SetupRequired {
		t.Fatalf("grant asked for a client: %+v", f)
	}
	result := gwsFinish(t, m, f, "full")
	if result.Account.ID != "gws-cli-default" || result.Account.Access.Write != "allowed" || result.Account.Access.GrantGap != "" {
		t.Fatalf("after grant: %+v", result.Account.Access)
	}
}
