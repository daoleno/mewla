package connections

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/google/uuid"
)

func (m *Manager) startCloud(ctx context.Context, in *Input) (Response, error) {
	if m.cloud == nil {
		return Response{}, errors.New("Cloud CLI is unavailable")
	}
	// Adding an AWS account signs in through the organization's IAM Identity
	// Center when it has one: a device code, renewed for as long as the
	// organization allows. aws login (12 h at most) is for accounts without it.
	if in.Integration == "aws" && in.AccountID == "" && in.Profile == "" && !in.AWSLogin {
		return m.startAWSSSO(ctx, in)
	}
	profile := in.Profile
	if in.AccountID != "" {
		r := m.records[in.AccountID]
		if r == nil || r.CLI == nil || r.Account.Integration != in.Integration {
			return Response{}, errors.New("Refresh the local profiles and try again")
		}
		profile = r.CLI.Profile
	}
	_, later := m.cloud.providers[in.Integration].(interface{ profileLater() bool })
	if profile == "" && later {
		// The profile follows from what the person names first (a Google
		// account's address).
	} else if profile == "" {
		if d, ok := m.cloud.providers[in.Integration].(interface{ defaultProfile() string }); ok {
			profile = d.defaultProfile()
		} else {
			profile = "mewla-" + uuid.NewString()[:8]
		}
	}
	if !(profile == "" && later) && !m.cloud.providers[in.Integration].validProfile(profile) {
		return Response{}, errors.New("Use a profile name with letters, numbers, dots, underscores or hyphens")
	}
	f := &connectFlow{ConnectFlow: ConnectFlow{ID: uuid.NewString(), Integration: in.Integration, Status: "waiting", Expires: time.Now().Add(10 * time.Minute)}, profile: profile, renewID: in.AccountID, allowWrites: in.AllowWrites}
	m.connectFlows[f.ID] = f
	if _, err := m.cloud.executable(in.Integration); err != nil {
		m.cloudInstallPrompt(f)
		if m.cloud.updates != nil && !f.InstallManual {
			m.startManagedCloudInstall(f, false)
		}
		return flowResult(f), nil
	}
	if err := m.launchCloudLogin(ctx, f); err != nil {
		delete(m.connectFlows, f.ID)
		return Response{}, err
	}
	return flowResult(f), nil
}

// Providers describe manual setup only when their installer cannot run here.
// The shared flow owns retry/check-again, deadlines and process cleanup.
func (m *Manager) cloudInstallPrompt(f *connectFlow) {
	f.InstallRequired = true
	if provider, ok := m.cloud.providers[f.Integration].(interface{ installSupport() (string, string) }); ok {
		message, address := provider.installSupport()
		f.InstallManual = message != ""
		f.Message, f.InstallURL = message, address
	}
}

// An onboarding flow observes the shared update without owning or cancelling it.
func (m *Manager) startManagedCloudInstall(f *connectFlow, force bool) {
	ctx, cancel := context.WithCancel(context.Background())
	login := &cloudLogin{cancel: cancel, output: &boundedBuffer{limit: 32768}, done: make(chan struct{})}
	f.cli = login
	f.InstallRequired = false
	f.InstallFailed = false
	f.Installing = true
	f.Message = ""
	done := m.cloud.refresh(f.Integration, force)
	go func() {
		defer close(login.done)
		defer cancel()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				login.err = ctx.Err()
				return
			}
		}
		_, login.err = m.cloud.resolveExecutable(f.Integration)
	}()
}

func (m *Manager) launchCloudLogin(ctx context.Context, f *connectFlow) error {
	binary, lease, err := m.cloud.acquireExecutable(f.Integration)
	defer closeCloudLease(lease)
	if err != nil {
		return err
	}
	p := m.cloud.providers[f.Integration]
	if preparer, ok := p.(interface {
		prepareLogin(*Manager, context.Context, string) error
	}); ok {
		if err := preparer.prepareLogin(m, ctx, f.profile); err != nil {
			return err
		}
	}
	// Some CLIs need the person's own client before they can sign in.
	if s, ok := p.(interface {
		setupFlow(*Manager, context.Context, *connectFlow) (bool, error)
	}); ok {
		need, err := s.setupFlow(m, ctx, f)
		if err != nil {
			return err
		}
		if need {
			f.InstallRequired, f.InstallManual, f.InstallFailed, f.Installing = false, false, false, false
			return nil
		}
	}
	args := p.loginArgs(f.profile)
	if chooser, ok := p.(interface {
		loginArgsFor(*Manager, *connectFlow) []string
	}); ok {
		args = chooser.loginArgsFor(m, f)
	}
	before := p.profileRecord(m, f.profile)
	f.lackedChanges = before == nil || writeConsent(before)
	login, err := startCloudLogin(binary, args, cloudEnv(p, f.profile))
	if err != nil {
		return err
	}
	f.cli = login
	f.InstallRequired = false
	f.InstallManual = false
	f.InstallFailed = false
	f.Installing = false
	f.Message = ""
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(cloudLoginStartWait)
	defer timer.Stop()
	for {
		if markDeviceCode(f, p, login.output.String()) {
			return nil
		}
		if address := p.loginURL(login.output.String()); address != "" {
			m.markLoginURL(f, p, address)
			return nil
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return nil
		case <-login.done:
			if said := cloudSaid(login.output.String()); said != "" {
				return errors.New(cloudCLIName(f.Integration) + " could not start sign-in. It said: " + said)
			}
			return errors.New("Cloud CLI could not start remote sign-in. Install or update the CLI and try again.")
		}
	}
}
func (m *Manager) continueCloud(ctx context.Context, q Request, f *connectFlow) (Response, error) {
	if q.Action == "connect_cancel" {
		if f.Status == "connected" {
			return m.connectedFlow(f)
		}
		if f.cli != nil {
			f.cli.cancel()
		}
		f.Status = "cancelled"
		f.AuthorizationURL = ""
		return flowResult(f), nil
	}
	if f.Status != "waiting" {
		return m.connectedFlow(f)
	}
	p := m.cloud.providers[f.Integration]
	if f.InstallRequired {
		if q.Action == "connect_finish" {
			// Re-resolve PATH and vendor install locations on every attempt. Manual
			// installation and a recovered installation need no daemon restart.
			if _, err := m.cloud.executable(f.Integration); err == nil {
				if f.ssoAdd {
					m.launchAWSSSO(ctx, f)
				} else if err = m.launchCloudLogin(ctx, f); err != nil {
					return Response{}, err
				}
				return flowResult(f), nil
			}
			if f.InstallManual {
				return flowResult(f), nil
			}
			if m.cloud.updates != nil {
				m.startManagedCloudInstall(f, true)
				return flowResult(f), nil
			}
			installCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			login := &cloudLogin{cancel: cancel, output: &boundedBuffer{limit: 32768}, done: make(chan struct{})}
			f.cli = login
			f.InstallRequired = false
			f.InstallFailed = false
			f.Installing = true
			f.Expires = time.Now().Add(10 * time.Minute)
			f.Message = ""
			go func() { login.err = p.install(installCtx, m.cloud.dir+"/"+f.Integration); cancel(); close(login.done) }()
		}
		return flowResult(f), nil
	}
	if f.PortalRequired {
		// The card asks for the portal and starts a new sign-in with it.
		return flowResult(f), nil
	}
	if f.SetupRequired {
		if q.Action == "connect_finish" {
			done, err := p.(interface {
				finishSetup(*Manager, context.Context, *connectFlow, string) (bool, error)
			}).finishSetup(m, ctx, f, q.Callback)
			if err != nil {
				return Response{}, err
			}
			if !done {
				return flowResult(f), nil
			}
			f.SetupRequired, f.AccountRequired, f.CodeRequired, f.AuthorizationURL, f.Message = false, false, false, "", ""
			f.Expires = time.Now().Add(10 * time.Minute)
			if err := m.launchCloudLogin(ctx, f); err != nil {
				return Response{}, err
			}
		}
		return flowResult(f), nil
	}
	if f.cli == nil {
		return Response{}, errors.New("Start sign-in again")
	}
	if f.Installing {
		select {
		case <-f.cli.done:
			f.Installing = false
			if f.cli.err != nil {
				f.InstallRequired = true
				f.InstallFailed = true
				f.Message = f.cli.err.Error()
				return flowResult(f), nil
			}
			f.Message = ""
			if f.ssoAdd {
				m.launchAWSSSO(ctx, f)
			} else if err := m.launchCloudLogin(ctx, f); err != nil {
				return Response{}, err
			}
		default:
		}
		return flowResult(f), nil
	}
	if f.AuthorizationURL == "" && !markDeviceCode(f, p, f.cli.output.String()) {
		if address := p.loginURL(f.cli.output.String()); address != "" {
			m.markLoginURL(f, p, address)
		}
	}
	if endStuckCloudLogin(f) {
		if f.ssoAdd {
			// A portal that gave no code in time (AWS unreachable from here,
			// a portal that does not answer) asks for the portal again too.
			f.Status = "waiting"
			m.awsPortalAgain(f, errors.New(f.Message))
		}
		return flowResult(f), nil
	}
	// A device code is approved on the service's page; nothing is pasted back.
	if q.Action == "connect_finish" && !f.cli.sent && f.UserCode == "" {
		code := strings.TrimSpace(q.Callback)
		if !p.validateCode(f.AuthorizationURL, code) {
			if f.Integration == "gws" && gwsMismatch(code) {
				return Response{}, errors.New(gwsMismatchMessage(f.Identity))
			}
			message := "Paste the authorization code shown after sign-in."
			if h, ok := p.(interface{ pasteError() string }); ok {
				message = h.pasteError()
			}
			return Response{}, errors.New(message)
		}
		if d, ok := p.(interface {
			deliverCode(string, string) error
		}); ok {
			// The CLI listens on a loopback port; the code reaches it the way
			// the browser's redirect would have.
			if err := d.deliverCode(f.AuthorizationURL, code); err != nil {
				return Response{}, err
			}
		} else if _, err := io.WriteString(f.cli.stdin, code+"\n"); err != nil {
			return Response{}, errors.New("This sign-in ended. Start again.")
		} else {
			// Nothing more reaches it: a question it asks after the code (aws
			// login's "overwrite this profile?") ends it with that question
			// instead of waiting on an answer nobody can give.
			_ = f.cli.stdin.Close()
		}
		f.cli.sent = true
		f.cli.sentAt = time.Now()
		f.CodeRequired, f.AddressRequired = false, false
		f.Message = "Checking your account…"
	}
	select {
	case <-f.cli.done:
		if f.cli.err != nil && f.ssoAdd && f.UserCode == "" {
			// It ended before giving a code: the portal is asked for again.
			said := cloudSaid(f.cli.output.String())
			m.awsPortalAgain(f, errors.New("The AWS CLI could not start sign-in. It said: "+firstNonEmpty(said, "nothing")))
			return flowResult(f), nil
		}
		if f.cli.err != nil {
			f.Status = "failed"
			f.AuthorizationURL = ""
			f.Message = "Cloud CLI did not finish sign-in. Start again."
			if said := cloudSaid(f.cli.output.String()); said != "" {
				f.Message = "Sign-in didn't finish. " + cloudCLIName(f.Integration) + " said: " + said
			}
			if f.Integration == "gws" && !f.cli.sent {
				// Google never sent the sign-in back: a refusal such as another
				// account than the client's ends on Google's own page.
				f.Message = "Sign-in didn't finish. " + gwsMismatchMessage(f.Identity)
			}
			return flowResult(f), nil
		}
		if f.ssoAdd {
			// The accounts this sign-in may use become profiles; the sign-in
			// connects one of them.
			profile, _, err := m.addAWSSSOProfiles(ctx, f.ssoSession)
			if err != nil {
				f.Status = "failed"
				f.Message = err.Error()
				return flowResult(f), nil
			}
			f.profile = profile
		}
		// Only the profile this sign-in connects is checked now. Every
		// profile of an organization's accounts, a few CLI launches each,
		// outlasted the request (20 s) and failed a sign-in the person had
		// approved; the background checks the rest.
		delete(m.cloud.checked, f.profile)
		m.cloudOnly = f.profile
		err := p.syncProfiles(m, ctx, true)
		m.cloudOnly = ""
		if err != nil {
			return Response{}, err
		}
		if m.snapshots != nil && f.ssoSession != "" {
			// The rest of the sso-session is checked now, in the background:
			// its other profiles show they are signed in again.
			for _, other := range m.records {
				if other.Account.Integration == "aws" && other.CLI != nil && other.CLI.SSOSession == f.ssoSession {
					delete(m.cloud.checked, other.CLI.Profile)
				}
			}
			m.snapshots.mu.Lock()
			delete(m.snapshots.checked, f.Integration)
			m.snapshots.mu.Unlock()
			m.refreshCloudProfiles()
		}
		r := p.profileRecord(m, f.profile)
		if r == nil || r.Account.Status != "connected" {
			f.Status = "failed"
			f.Message = "Sign-in finished, but the profile could not be verified. Refresh and try again."
			return flowResult(f), nil
		}
		if recorder, ok := p.(interface{ loginCompleted(*Manager, *record) }); ok {
			recorder.loginCompleted(m, r)
		}
		r.Account.Enabled = true
		m.setGroup(r, "read", true)
		if f.Integration == "gws" && !writeConsent(r) && (f.lackedChanges || f.allowWrites) {
			// One Google sign-in asks for reading and changing at once: what
			// the person granted there is on. A sign-in again leaves changes
			// the person turned off in Mewla off.
			m.setGroup(r, "write", true)
		}
		if err := m.save(); err != nil {
			return Response{}, err
		}
		f.AccountID = r.Account.ID
		f.Status = "connected"
		f.AuthorizationURL = ""
		return m.connectedFlow(f)
	default:
		return flowResult(f), nil
	}
}

// runCloud runs one command of a cloud CLI. The CLI runs outside the manager's
// lock: held while each command ran, a mail backfill's gws reads one after
// another made every other connection call (a Slack read, the Extensions page)
// wait 12–25 s behind them (12-19).
func (m *Manager) runCloud(parent context.Context, q Request) (Response, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	m.mu.Lock()
	id, tool, argv, env, err := m.planCloudRun(ctx, q)
	// Planning may have synced profiles: the list shows them even if it failed.
	m.cacheListLocked()
	m.mu.Unlock()
	if err != nil {
		return Response{}, err
	}
	out, err := m.execCloud(ctx, q.Integration, argv, env)
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.cacheListLocked()
	return m.finishCloudRun(q, id, tool, out, err)
}

// runCloudLocked is runCloud for a caller that holds m.mu: a tool call on a
// cloud account.
func (m *Manager) runCloudLocked(ctx context.Context, q Request) (Response, error) {
	id, tool, argv, env, err := m.planCloudRun(ctx, q)
	if err != nil {
		return Response{}, err
	}
	out, err := m.execCloud(ctx, q.Integration, argv, env)
	return m.finishCloudRun(q, id, tool, out, err)
}

// execCloud runs a planned command; it needs no lock.
func (m *Manager) execCloud(ctx context.Context, integration string, argv, env []string) (cloudOutput, error) {
	binary, lease, err := m.cloud.acquireExecutable(integration)
	defer closeCloudLease(lease)
	if err != nil {
		return cloudOutput{}, err
	}
	return m.cloud.run(ctx, binary, argv, env)
}

// finishCloudRun records a command that ran; the caller holds m.mu.
func (m *Manager) finishCloudRun(q Request, id, tool string, out cloudOutput, err error) (Response, error) {
	if id == "" {
		// A version probe: no account to record.
		return Response{CLIOutput: &out}, err
	}
	if err != nil {
		return Response{}, err
	}
	// The account may have changed, or gone, while the command ran.
	r := m.records[id]
	if r == nil || r.CLI == nil {
		return Response{CLIOutput: &out}, nil
	}
	if out.ExitCode != 0 && (awsExpired(out.Stderr) || q.Integration == "gws" && out.ExitCode == 2) {
		r.Account.Status = "authorization_required"
		r.Account.ProfileStatus = "expired"
		if q.Integration == "aws" {
			m.awsSessionEnded(r, time.Now())
			m.noteAWSSignIns(time.Now())
			// The CLI's own line names a login command agents cannot run.
			out.Stderr = strings.TrimRight(out.Stderr, "\n") + "\nmewla: the AWS sign-in for profile " + r.CLI.Profile + " has ended. Ask the person to sign in again in Mewla: Extensions › AWS › " + r.CLI.Profile + " › Sign in. Chat has the notice.\n"
		}
	}
	// History records the classification, never arguments/output (which may contain secrets).
	m.event(r, tool, nil)
	if err := m.save(); err != nil {
		return Response{}, err
	}
	return Response{CLIOutput: &out}, nil
}

// planCloudRun checks a command under m.mu and names what runs: the account it
// runs as (none for a version probe), the tool its history records, its argv
// and environment.
func (m *Manager) planCloudRun(ctx context.Context, q Request) (id, tool string, argv, env []string, err error) {
	if m.cloud == nil || m.cloud.providers[q.Integration] == nil {
		return "", "", nil, nil, errors.New("Cloud CLI is unavailable")
	}
	// Version probes do not need an account or cloud authorization.
	if len(q.CLIArgs) == 1 && q.CLIArgs[0] == "--version" {
		return "", "", q.CLIArgs, cloudEnv(m.cloud.providers[q.Integration], ""), nil
	}
	// A command for a profile Mewla already knows runs at once. Identity checks
	// of every profile would spend its time (an expired SSO token alone takes
	// seconds to renew) and run in the background instead.
	if m.cloudTarget(q) == nil {
		if err := m.syncCloudProfiles(ctx, q.Integration); err != nil {
			return "", "", nil, nil, err
		}
	} else {
		m.refreshCloudProfiles()
	}
	r, tool, err := m.cloudRunPlan(q)
	if err != nil {
		return "", "", nil, nil, err
	}
	profile := firstNonEmpty(q.Profile, r.CLI.Profile)
	if q.Integration == "gws" {
		profile = r.CLI.Profile // --account names the account; its profile is its directory
	}
	argv, env = m.cloudInvocation(q.Integration, profile, q.CLIArgs)
	return r.Account.ID, tool, argv, env, nil
}
func awsOutputArgs(args []string) []string {
	out := append([]string{}, args...)
	for _, a := range args {
		if a == "--output" || strings.HasPrefix(a, "--output=") {
			return out
		}
	}
	return append(out, "--output", "json")
}

// How long a sign-in CLI has to give its link, and to finish once it has the
// code. One past either waits on something nobody can answer (a question on a
// terminal it does not have): the sign-in ends with what it last said, never a
// card that waits until the sign-in expires.
var (
	cloudLoginStartWait   = 8 * time.Second
	cloudLoginLinkLimit   = 45 * time.Second
	cloudLoginFinishLimit = 2 * time.Minute
)

// endStuckCloudLogin ends a sign-in whose CLI is past its limit and still
// running. A CLI that has exited is left to say why itself.
func endStuckCloudLogin(f *connectFlow) bool {
	noLink := f.AuthorizationURL == "" && f.UserCode == "" && !f.cli.sent && time.Since(f.cli.started) > cloudLoginLinkLimit
	noFinish := f.cli.sent && time.Since(f.cli.sentAt) > cloudLoginFinishLimit
	if !noLink && !noFinish {
		return false
	}
	select {
	case <-f.cli.done:
		return false
	default:
	}
	f.cli.cancel()
	said := cloudSaid(f.cli.output.String())
	name := cloudCLIName(f.Integration)
	switch {
	case noLink && said != "":
		f.Message = name + " stopped before giving a sign-in link. It said: " + said
	case noLink:
		f.Message = name + " gave no sign-in link in " + cloudLoginLinkLimit.String() + "."
	case said != "":
		f.Message = name + " did not finish after the code. It said: " + said
	default:
		f.Message = name + " did not finish after the code."
	}
	f.Status = "failed"
	f.AuthorizationURL, f.UserCode = "", ""
	f.CodeRequired, f.AddressRequired = false, false
	return true
}

func cloudCLIName(integration string) string {
	switch integration {
	case "aws":
		return "The AWS CLI"
	case "gcp":
		return "gcloud"
	case "gws":
		return "The Google Workspace CLI"
	}
	return "The CLI"
}

// cloudNoise is what a CLI prints around a failure that says nothing about it.
var cloudNoise = []string{"If you would like to report this issue", "gcloud feedback", "To check gcloud for common problems", "gcloud info --run-diagnostics", "Traceback (most recent call last)", "File \""}

// cloudTokenLike is a word long enough to be a code, token or key.
var cloudTokenLike = lazyre.New(`[A-Za-z0-9_\-+/=.%]{40,}`)

// cloudSaid is the end of what a sign-in CLI printed, for the person to read:
// its last error line when it has one, else its last words. Links and
// token-like words are removed, since the output carries the sign-in's state
// and PKCE challenge.
func cloudSaid(output string) string {
	lines := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = cloudURL.ReplaceAllString(line, "")
		line = cloudTokenLike.ReplaceAllString(line, "…")
		line = strings.Join(strings.Fields(line), " ")
		noise := line == ""
		for _, n := range cloudNoise {
			noise = noise || strings.Contains(line, n)
		}
		if !noise {
			lines = append(lines, line)
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		lower := strings.ToLower(lines[i])
		if (strings.HasPrefix(lower, "error") || strings.Contains(lower, " error") || strings.Contains(lower, "error:")) && !strings.Contains(lower, "eof") {
			lines = lines[i:]
			break
		}
	}
	const limit = 280
	text := strings.Join(lines, " ")
	if len(text) > limit {
		cut := len(text) - limit
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		text = "…" + strings.TrimLeft(text[cut:], " ")
	}
	return text
}

// markLoginURL shows the sign-in address. A CLI that listens on a loopback port
// asks for the address the browser ended on; the others ask for a code.
func (m *Manager) markLoginURL(f *connectFlow, p cloudProvider, address string) {
	if presenter, ok := p.(interface {
		presentLogin(*Manager, *connectFlow, string) string
	}); ok {
		address = presenter.presentLogin(m, f, address)
	}
	f.AuthorizationURL = address
	if _, ok := p.(interface{ pasteError() string }); ok {
		f.AddressRequired, f.CodeRequired = true, false
		return
	}
	f.CodeRequired = true
}

// markDeviceCode shows a device code a CLI printed (AWS IAM Identity Center).
// The person approves it on any device; the flow completes when the CLI exits.
func markDeviceCode(f *connectFlow, p cloudProvider, output string) bool {
	d, ok := p.(interface{ deviceCode(string) (string, string) })
	if !ok {
		return false
	}
	address, code := d.deviceCode(output)
	if code == "" {
		return false
	}
	f.AuthorizationURL, f.UserCode = address, code
	f.CodeRequired, f.AddressRequired = false, false
	return true
}

// cloudTarget is the enabled profile a command names, or the only enabled one
// when it names none; nil when that takes discovering profiles first.
// cloudRunPlan picks the account a CLI command runs as and says whether the
// command may run at all. It reads only what the daemon already holds, so a
// command that will be refused is known before anything is installed.
func (m *Manager) cloudRunPlan(q Request) (*record, string, error) {
	var r *record
	for _, candidate := range m.records {
		if candidate.Account.Integration != q.Integration || candidate.CLI == nil || !candidate.Account.Enabled {
			continue
		}
		if q.Profile != "" && m.cloud.providers[q.Integration].profileRecord(m, q.Profile) != candidate {
			continue
		}
		if r != nil {
			if q.Integration == "gws" {
				return nil, "", callRefused(m.gwsChooseAccount())
			}
			return nil, "", errors.New("Choose --profile; more than one profile is enabled")
		}
		r = candidate
	}
	if r == nil {
		if q.Integration == "gws" && q.Profile != "" && m.gwsProfileRecord(q.Profile) == nil {
			return nil, "", callRefused("No Google account " + q.Profile + " is connected. " + m.gwsChooseAccount())
		}
		if q.Integration == "gws" {
			return nil, "", errors.New(gwsNotConnected)
		}
		return nil, "", errors.New("Enable a profile in Extensions first")
	}
	read, err := m.cloud.providers[q.Integration].classify(q.CLIArgs)
	if err != nil {
		return nil, "", err
	}
	tool := "execute"
	if read {
		tool = "read"
	}
	if q.Integration == "gws" {
		if err := gwsGrantRefusal(r, q.CLIArgs, read); err != nil {
			return nil, "", err
		}
	}
	args, _ := json.Marshal(map[string]any{"args": q.CLIArgs, "authorize": q.Authorize})
	_, _, err = checkInvoke(r, Request{Tool: tool, Arguments: args})
	if err != nil {
		return nil, "", err
	}
	if !read && !q.Authorize {
		return nil, "", callRefused("This command needs task-specific user authorization. With that authorization, pass --mewla-authorize.")
	}
	return r, tool, nil
}

func (m *Manager) cloudTarget(q Request) *record {
	var found *record
	for _, r := range m.records {
		if r.Account.Integration != q.Integration || r.CLI == nil || !r.Account.Enabled {
			continue
		}
		if q.Profile != "" && m.cloud.providers[q.Integration].profileRecord(m, q.Profile) != r {
			continue
		}
		if found != nil {
			return nil
		}
		found = r
	}
	return found
}

// startAWSSSO begins adding AWS accounts from an access portal: the one the
// person named, else the config's own sso-session. With neither, the card asks
// for the portal first (or the choice of aws login).
func (m *Manager) startAWSSSO(ctx context.Context, in *Input) (Response, error) {
	f := &connectFlow{ConnectFlow: ConnectFlow{ID: uuid.NewString(), Integration: "aws", Status: "waiting", Expires: time.Now().Add(10 * time.Minute)}, ssoAdd: true}
	if strings.TrimSpace(in.SSOStartURL) != "" {
		startURL, region, err := awsPortal(in.SSOStartURL, in.SSORegion)
		if err != nil {
			return Response{}, err
		}
		if f.ssoSession, f.ssoUndo, err = m.ensureAWSSSOSession(startURL, region); err != nil {
			return Response{}, err
		}
	} else {
		config, _, err := m.cloud.profileFiles()
		if err != nil {
			return Response{}, err
		}
		raw, err := readOptional(config)
		if err != nil {
			return Response{}, errors.New("AWS config could not be read")
		}
		// A session some profile signs in with has signed in before; one no
		// profile uses may be a portal that never worked.
		used := map[string]bool{}
		for _, fields := range awsSections(raw, true) {
			used[fields["sso_session"]] = true
		}
		names := []string{}
		for name, fields := range awsSSOSessions(raw) {
			if fields["sso_start_url"] != "" {
				names = append(names, name)
			}
		}
		sort.SliceStable(names, func(i, j int) bool {
			if used[names[i]] != used[names[j]] {
				return used[names[i]]
			}
			return names[i] < names[j]
		})
		if len(names) == 0 {
			f.PortalRequired = true
			m.connectFlows[f.ID] = f
			return flowResult(f), nil
		}
		f.ssoSession = names[0]
	}
	m.connectFlows[f.ID] = f
	if _, err := m.cloud.executable("aws"); err != nil {
		m.cloudInstallPrompt(f)
		if m.cloud.updates != nil && !f.InstallManual {
			m.startManagedCloudInstall(f, false)
		}
		return flowResult(f), nil
	}
	m.launchAWSSSO(ctx, f)
	return flowResult(f), nil
}
