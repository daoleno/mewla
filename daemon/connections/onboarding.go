package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/daoleno/mewla/daemon/slacktoken"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/pluginreturn"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

// This fixed return target is shipped by both native clients. No caller can
// redirect a code/token to a supplied origin. PKCE and the paired channel bind
// native completion to this daemon's original flow.
const NativeCallback = "mewla://plugins"

// NativeReturnRelay is Mewla's https page for providers that refuse an app
// scheme. It forwards only code, state, error and iss to NativeCallback, so the
// app finishes the sign-in exactly as from a direct return. Served by
// cmd/mewla-account.
const NativeReturnRelay = pluginreturn.Origin + pluginreturn.Path

type ConnectFlow struct {
	CodeRequired bool `json:"code_required,omitempty"`
	// PortalRequired: adding an AWS account needs the organization's access
	// portal URL (IAM Identity Center) first, or the choice to use aws login.
	PortalRequired bool `json:"portal_required,omitempty"`
	// SetupRequired: the CLI needs a one-time client from the person, pasted as the code.
	SetupRequired bool `json:"setup_required,omitempty"`
	// AccountRequired: adding a Google account asks for its address first;
	// Identity then names it.
	AccountRequired  bool      `json:"account_required,omitempty"`
	InstallManual    bool      `json:"install_manual,omitempty"`
	InstallFailed    bool      `json:"install_failed,omitempty"`
	InstallURL       string    `json:"install_url,omitempty"`
	Installing       bool      `json:"installing,omitempty"`
	InstallRequired  bool      `json:"install_required,omitempty"`
	ID               string    `json:"id"`
	Integration      string    `json:"integration"`
	Status           string    `json:"status"`
	AuthorizationURL string    `json:"authorization_url,omitempty"`
	UserCode         string    `json:"user_code,omitempty"`
	Identity         string    `json:"identity,omitempty"`
	Message          string    `json:"message,omitempty"`
	Expires          time.Time `json:"expires"`
	AccountID        string    `json:"account_id,omitempty"`
	// WebReturn: the provider returns the browser to the web UI's Plugins page.
	WebReturn bool `json:"web_return,omitempty"`
	// AddressRequired: the sign-in returns to this server's own address, which
	// a browser on another device can't open. The person pastes the address the
	// browser ended on (connect_finish with callback).
	AddressRequired bool `json:"address_required,omitempty"`
}
type connectFlow struct {
	ConnectFlow
	cli         *cloudLogin
	profile     string
	state       string
	secret      string
	deviceCode  string
	clientID    string
	interval    time.Duration
	nextPoll    time.Time
	allowWrites bool
	// lackedChanges: when its sign-in started, the account was not there
	// yet or could not make changes. Taken then, not when Google answers: a
	// background check can mirror the new account in between.
	lackedChanges bool
	// renewID is the account a "sign in again" started from.
	renewID string
	// ssoSession is the AWS sso-session an Identity Center sign-in is for;
	// ssoAdd: it adds profiles for the accounts it may use.
	ssoSession string
	ssoAdd     bool
	// ssoUndo takes back the sso-session this sign-in added to the config,
	// while its sign-in has not started.
	ssoUndo *awsConfigUndo
	// jobCancel stops a background job the flow runs (Tailscale's browser).
	jobCancel context.CancelFunc
	dryRun    bool
}

func (m *Manager) isPending(id string) bool {
	for _, flow := range m.pending {
		if flow.ID == id {
			return true
		}
	}
	return false
}
func (m *Manager) expireFlows() {
	for state, flow := range m.pending {
		if time.Now().After(flow.Expires) {
			delete(m.records, flow.ID)
			delete(m.pending, state)
		}
	}
	for id, flow := range m.connectFlows {
		if time.Now().After(flow.Expires) {
			if flow.cli != nil {
				flow.cli.cancel()
			}
			if flow.jobCancel != nil {
				flow.jobCancel()
			}
			delete(m.connectFlows, id)
		}
	}
}
func flowResult(f *connectFlow) Response { copy := f.ConnectFlow; return Response{Flow: &copy} }
func readGitHubToken(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output()
	if err != nil {
		return "", errors.New("No signed-in GitHub account is available on this server. Use GitHub authorization.")
	}
	token := strings.TrimSpace(string(out))
	if token == "" || len(token) > 16384 {
		return "", errors.New("GitHub account is unavailable")
	}
	return token, nil
}
func (m *Manager) connect(ctx context.Context, q Request) (Response, error) {
	if q.Action == "github_preview" {
		if len(m.connectFlows) >= 20 {
			return Response{}, errors.New("Too many connections in progress. Try again shortly.")
		}
		token, err := m.githubToken(ctx)
		if err != nil {
			return Response{}, err
		}
		r := &record{Account: Account{Integration: "github", Endpoint: endpointOf("github")}}
		if err = m.discover(ctx, r, token); err != nil {
			return Response{}, err
		}
		f := &connectFlow{ConnectFlow: ConnectFlow{ID: uuid.NewString(), Integration: "github", Status: "confirm", Identity: r.Account.Identity, Expires: time.Now().Add(5 * time.Minute)}, secret: token}
		m.connectFlows[f.ID] = f
		return flowResult(f), nil
	}
	if q.Action == "connect_start" {
		if q.Input == nil {
			return Response{}, errors.New("Choose a service")
		}
		if len(m.connectFlows) >= 20 {
			return Response{}, errors.New("Too many connections in progress. Try again shortly.")
		}
		in := *q.Input
		if in.Integration == "mail" {
			// An app from before Mail asks Mail for a sign-in flow. It has none:
			// it turns on here, in one tap, or says the computer must sign in.
			added, err := addMailDriver(m, ctx, &in)
			if err != nil {
				return Response{}, err
			}
			flow := ConnectFlow{ID: uuid.NewString(), Integration: "mail", Status: "connected", AccountID: added.Account.ID, Expires: time.Now().Add(time.Minute)}
			return Response{Flow: &flow, Account: added.Account}, nil
		}
		if in.Integration == "tailscale" {
			return m.startTailscale(&in)
		}
		if in.Integration == "aws" || m.cloud != nil && m.cloud.providers[in.Integration] != nil {
			return m.startCloud(ctx, &in)
		}
		in.Mobile = true
		in.callback = NativeCallback
		if in.WebOrigin != "" {
			// Only an origin this daemon serves the web UI on, so no caller can
			// send an authorization code to an address it chooses.
			callback := in.WebOrigin + webCallbackPath
			if m.webOrigin == nil || !m.webOrigin(in.WebOrigin) || !validCallback(callback) {
				return Response{}, errors.New("Sign-in can't return to this address. Open Mewla at its configured web address and try again.")
			}
			in.Mobile = false
			in.callback = callback
		}
		if e := lookup(in.Integration); e != nil && e.ConnectRefusal != "" {
			return Response{}, errors.New(e.ConnectRefusal)
		}
		if reason := m.unavailableReason(in.Integration); reason != "" {
			return Response{}, errors.New(reason)
		}
		if e := lookup(in.Integration); e != nil && e.OAuth != nil && e.OAuth.Device != nil {
			return m.startDevice(ctx, e, &in)
		}
		response, err := m.startOAuth(ctx, &in)
		if err != nil {
			return Response{}, err
		}
		var state string
		for key, flow := range m.pending {
			if flow.ID == response.Account.ID {
				state = key
			}
		}
		f := &connectFlow{ConnectFlow: ConnectFlow{ID: uuid.NewString(), Integration: in.Integration, Status: "waiting", AuthorizationURL: response.AuthorizationURL, Expires: m.pending[state].Expires, AccountID: response.Account.ID, WebReturn: m.pending[state].Web, AddressRequired: m.pending[state].Loopback || m.pending[state].Paste}, state: state, renewID: in.AccountID}
		m.connectFlows[f.ID] = f
		return flowResult(f), nil
	}
	f, ok := m.connectFlows[q.FlowID]
	if !ok {
		return Response{}, errors.New("This connection expired. Connect again.")
	}
	// A cloud CLI sign-in names its profile (a Google account being added names
	// it once its address is known); adding AWS accounts from Identity
	// Center names its sso-session (or still waits for its portal).
	if f.profile != "" || f.ssoAdd || f.Integration == "gws" {
		return m.continueCloud(ctx, q, f)
	}
	if f.Integration == "tailscale" {
		return m.continueTailscale(ctx, q, f)
	}
	if q.Action == "connect_cancel" {
		if r := m.records[f.AccountID]; r != nil && r.Account.Status == "connected" && !m.isPending(r.Account.ID) {
			return m.connectedFlow(f)
		}
		if pending, ok := m.pending[f.state]; ok {
			delete(m.records, pending.ID)
			delete(m.pending, f.state)
		}
		// A completed consent is never disconnected by a late cancel.
		f.secret = ""
		f.deviceCode = ""
		f.Status = "cancelled"
		f.AuthorizationURL = ""
		return flowResult(f), nil
	}
	if q.Action == "github_import" {
		if f.Status == "connected" {
			return m.connectedFlow(f)
		}
		if f.Status != "confirm" || f.Integration != "github" {
			return Response{}, errors.New("Preview this GitHub identity before connecting")
		}
		r := &record{Account: Account{Integration: "github", Endpoint: endpointOf("github")}}
		if err := m.discover(ctx, r, f.secret); err != nil {
			return Response{}, err
		}
		if r.Account.Identity != f.Identity {
			return Response{}, errors.New("GitHub identity changed. Review the account again.")
		}
		for _, existing := range m.records {
			if existing.Account.Integration == "github" && existing.Account.Identity == f.Identity && existing.Account.Status != "disconnected" {
				if err := m.vault.Set("integration:"+existing.Account.ID, f.secret); err != nil {
					return Response{}, errors.New("GitHub credential could not be saved")
				}
				existing.Account.Tools = r.Account.Tools
				// The import is the account's tool list on the official server.
				existing.Moved, existing.ReadsOn = false, false
				existing.Account.Status = "connected"
				existing.Account.Enabled = true
				existing.Account.VerifiedAt = r.Account.VerifiedAt
				existing.OAuth = nil
				m.setGroup(existing, "read", true)
				if q.Input != nil && q.Input.AllowWrites {
					m.setGroup(existing, "write", true)
				}
				if err := m.save(); err != nil {
					return Response{}, err
				}
				f.AccountID = existing.Account.ID
				f.Status = "connected"
				f.secret = ""
				return m.connectedFlow(f)
			}
		}
		result, err := m.add(ctx, &Input{Integration: "github", Name: f.Identity, Credential: f.secret})
		if err != nil {
			return Response{}, err
		}
		added := m.records[result.Account.ID]
		m.setGroup(added, "read", true)
		if q.Input != nil && q.Input.AllowWrites {
			m.setGroup(added, "write", true)
		}
		if err = m.save(); err != nil {
			return Response{}, err
		}
		f.AccountID = result.Account.ID
		f.Status = "connected"
		f.secret = ""
		return m.connectedFlow(f)
	}
	if q.Action == "connect_finish" {
		if f.Status == "connected" || f.WebReturn {
			// A web sign-in finishes at the daemon's own callback.
			return m.connectedFlow(f)
		}
		if f.Status != "waiting" || f.state == "" {
			return Response{}, errors.New("This connection is no longer waiting for authorization")
		}
		var returned string
		if pending, ok := m.pending[f.state]; ok && (pending.Loopback || pending.Paste) {
			// The browser may have reached this server by itself; asking again
			// without an address only reports where the sign-in stands.
			if strings.TrimSpace(q.Callback) == "" {
				return m.connectedFlow(f)
			}
			values, ok := loopbackReturn(q.Callback, m.records[pending.ID].OAuth.RedirectURL)
			if !ok || values.Get("state") != f.state {
				return Response{}, errors.New("That is not the address this sign-in ended on. Copy it from the browser's address bar, whole.")
			}
			returned = values.Encode()
		} else {
			callback, err := url.Parse(q.Callback)
			if err != nil || len(q.Callback) > 16384 || callback.Scheme != "mewla" || callback.Host != "plugins" || callback.Path != "" || callback.Fragment != "" || callback.User != nil || callback.Query().Get("state") != f.state || len(callback.Query()["state"]) != 1 || len(callback.Query()["code"]) > 1 || len(callback.Query()["error"]) > 1 || len(callback.Query()["iss"]) > 1 {
				return Response{}, errors.New("Authorization return does not match this connection")
			}
			returned = callback.RawQuery
		}
		req := httptest.NewRequest(http.MethodGet, "https://native.invalid/?"+returned, nil)
		w := httptest.NewRecorder()
		if cause := m.finishOAuth(w, req, ctx, true, false); cause != "" {
			f.Status = "failed"
			f.Message = signInFailures[cause]
			if f.Message == "" {
				f.Message = "Authorization was declined or could not be verified. Connect again."
			}
			return flowResult(f), nil
		}
	}
	if f.deviceCode != "" && f.Status == "waiting" {
		if err := m.pollDevice(ctx, f); err != nil {
			return Response{}, err
		}
	}
	return m.connectedFlow(f)
}
func (m *Manager) connectedFlow(f *connectFlow) (Response, error) {
	if f.state != "" && f.Status == "waiting" {
		if _, ok := m.pending[f.state]; !ok {
			if r := m.records[f.AccountID]; r == nil {
				f.Status = "failed"
				f.Message = "Authorization was declined or expired. Connect again."
			}
		}
	}
	result := flowResult(f)
	if r, ok := m.records[f.AccountID]; ok && r.Account.Status == "connected" && !m.isPending(r.Account.ID) {
		f.Status = "connected"
		f.AuthorizationURL = ""
		result = flowResult(f)
		a := m.projection(r)
		result.Account = &a
	}
	return result, nil
}
func (m *Manager) nameAndDeduplicate(r *record) {
	if r.Account.Identity != "" && !strings.Contains(r.Account.Identity, "identity not provided") {
		r.Account.Name = r.Account.Identity
	}
	if r.Account.Identity == "" || strings.Contains(r.Account.Identity, "identity not provided") {
		return
	}
	native, renew := false, ""
	for _, f := range m.connectFlows {
		if f.AccountID == r.Account.ID {
			native, renew = true, f.renewID
		}
	}
	if !native {
		return
	}
	ids := make([]string, 0, len(m.records))
	for id := range m.records {
		ids = append(ids, id)
	}
	// The card Reconnect was pressed on comes first, then a current card over
	// a disconnected duplicate of the same identity. Identity decides: signing
	// in to another workspace from a card's Reconnect adds that account
	// instead of overwriting the card.
	sort.Slice(ids, func(i, j int) bool {
		if (ids[i] == renew) != (ids[j] == renew) {
			return ids[i] == renew
		}
		iDisconnected := m.records[ids[i]].Account.Status == "disconnected"
		jDisconnected := m.records[ids[j]].Account.Status == "disconnected"
		if iDisconnected != jDisconnected {
			return !iDisconnected
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		existing := m.records[id]
		// A disconnected card is renewed when it is the one named, or the
		// same identity with no live card: it keeps its ID (the sort tries
		// live cards first).
		if existing == r || existing.Account.Integration != r.Account.Integration || existing.Account.Status == "disconnected" && existing.Account.CredentialRemovalPending {
			continue
		}
		if existing.Account.Identity != r.Account.Identity {
			continue
		}
		// Identity has been reverified by the provider. Keep stable account IDs,
		// replacing credentials only after successful consent and discovery.
		raw, ok, err := m.vault.Get("integration:" + r.Account.ID)
		if err != nil || !ok {
			return
		}
		if m.vault.Set("integration:"+id, raw) != nil {
			return
		}
		oldID := r.Account.ID
		_ = m.vault.Delete("integration:" + oldID)
		if e := lookup(r.Account.Integration); e != nil && e.OAuth != nil && e.OAuth.KeepGrants {
			// A disconnected card has no active grants to preserve and must
			// become usable after a new, verified consent.
			if existing.Account.Status != "disconnected" {
				keepAccount(r, existing)
			}
		}
		r.Account.ID = id
		r.Aliases = existing.Aliases
		m.records[id] = r
		delete(m.records, oldID)
		m.foldTwins(r)
		for _, f := range m.connectFlows {
			if f.AccountID == oldID {
				f.AccountID = id
			}
		}
		return
	}
}
func (m *Manager) startDevice(ctx context.Context, e *entry, in *Input) (Response, error) {
	device := e.OAuth.Device
	client, ok, err := m.clientConfig(e.ID)
	if err != nil || !ok || client.ClientID == "" {
		return Response{}, errors.New("Mewla’s " + e.Name + " browser authorization is not ready yet. You can use the account already signed in on this server.")
	}
	config := oauth2.Config{ClientID: client.ClientID, Scopes: device.Scopes, Endpoint: oauth2.Endpoint{DeviceAuthURL: device.CodeURL}}
	r := &record{Account: Account{Endpoint: e.Endpoint}}
	auth, err := config.DeviceAuth(context.WithValue(ctx, oauth2.HTTPClient, m.oauthHTTP(r)))
	if err != nil {
		return Response{}, errors.New(e.Name + " authorization could not start. Try again.")
	}
	if auth.VerificationURI != device.Verification {
		return Response{}, errors.New(e.Name + " returned an unexpected authorization destination")
	}
	interval := time.Duration(auth.Interval) * time.Second
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	f := &connectFlow{ConnectFlow: ConnectFlow{ID: uuid.NewString(), Integration: e.ID, Status: "waiting", AuthorizationURL: auth.VerificationURI, UserCode: auth.UserCode, Expires: auth.Expiry}, deviceCode: auth.DeviceCode, clientID: client.ClientID, interval: interval, nextPoll: time.Now().Add(interval), allowWrites: in.AllowWrites}
	m.connectFlows[f.ID] = f
	return flowResult(f), nil
}
func (m *Manager) pollDevice(ctx context.Context, f *connectFlow) error {
	if time.Now().Before(f.nextPoll) {
		return nil
	}
	f.nextPoll = time.Now().Add(f.interval)
	e := lookup(f.Integration)
	r := &record{Account: Account{Endpoint: e.Endpoint}}
	var data struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	if err := m.oauthForm(ctx, r, e.OAuth.Device.TokenURL, url.Values{"client_id": {f.clientID}, "device_code": {f.deviceCode}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}, &data); err != nil {
		return errors.New("Could not check " + e.Name + " authorization. Try again.")
	}
	switch data.Error {
	case "authorization_pending":
		return nil
	case "slow_down":
		f.interval += 5 * time.Second
		f.nextPoll = time.Now().Add(f.interval)
		return nil
	case "":
	default:
		f.Status = "failed"
		f.Message = e.Name + " authorization was declined or expired. Connect again."
		f.deviceCode = ""
		return nil
	}
	if data.AccessToken == "" || len(data.AccessToken) > 16384 || len(data.RefreshToken) > 16384 || strings.ContainsAny(data.AccessToken+data.RefreshToken, "\r\n") || data.ExpiresIn < 0 || data.ExpiresIn > 365*24*60*60 || data.ExpiresIn > 0 && data.RefreshToken == "" {
		return errors.New(e.Name + " returned an invalid credential")
	}
	if len(m.records) >= 50 {
		return errors.New("maximum of 50 accounts reached")
	}
	// Device-issued tokens can expire. Keep the complete lifecycle in the
	// vault, with public-client authentication for secret-free refresh.
	token := &oauth2.Token{AccessToken: data.AccessToken, RefreshToken: data.RefreshToken, TokenType: "Bearer"}
	if data.ExpiresIn > 0 {
		token.Expiry = time.Now().Add(time.Duration(data.ExpiresIn) * time.Second)
	}
	account := &record{Account: Account{ID: uuid.NewString(), Integration: e.ID, Name: e.Name, Endpoint: e.Endpoint, AuthMethod: "oauth", Enabled: true, Scopes: strings.Fields(strings.ReplaceAll(data.Scope, ",", " ")), History: []Event{}}, OAuth: &oauthAccount{ClientID: f.clientID, Issuer: e.OAuth.Device.Issuer, TokenURL: e.OAuth.Device.TokenURL, AuthStyle: oauth2.AuthStyleInParams}, Grants: map[string]string{}}
	// Verify identity before creating an account or persisting any credential.
	if err := m.discover(ctx, account, token.AccessToken); err != nil {
		return err
	}
	public, _ := json.Marshal(account.Account)
	for _, credential := range []string{token.AccessToken, token.RefreshToken} {
		if credential != "" && bytes.Contains(public, []byte(credential)) {
			return errors.New("service echoed credential in account metadata")
		}
	}
	m.setGroup(account, "read", true)
	if f.allowWrites {
		m.setGroup(account, "write", true)
	}
	var previous *record
	if account.Account.Identity != "" && !strings.Contains(account.Account.Identity, "identity not provided") {
		account.Account.Name = account.Account.Identity
		for _, existing := range m.records {
			if existing.Account.Integration == e.ID && existing.Account.Status != "disconnected" && existing.Account.Identity == account.Account.Identity {
				account.Account.ID = existing.Account.ID
				previous = existing
				break
			}
		}
	}
	ref := "integration:" + account.Account.ID
	oldRaw, oldOK, err := m.vault.Get(ref)
	if err != nil {
		return errors.New("credential store unavailable")
	}
	raw, _ := json.Marshal(oauthSecret{Token: token})
	if err := m.vault.Set(ref, string(raw)); err != nil {
		return errors.New("credential could not be stored")
	}
	m.records[account.Account.ID] = account
	if err := m.save(); err != nil {
		delete(m.records, account.Account.ID)
		if previous != nil {
			m.records[account.Account.ID] = previous
		}
		if oldOK {
			_ = m.vault.Set(ref, oldRaw)
		} else {
			_ = m.vault.Delete(ref)
		}
		return err
	}
	f.AccountID = account.Account.ID
	f.Status = "connected"
	f.deviceCode = ""
	return nil
}
func (m *Manager) oauthForm(ctx context.Context, r *record, endpoint string, values url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := m.oauthHTTP(r).Do(req)
	if err != nil {
		return refreshUnreachable{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return StatusError{Status: resp.StatusCode}
	}
	return json.NewDecoder(http.MaxBytesReader(nil, resp.Body, MaxResultBytes)).Decode(out)
}

// slackCodec redeems and renews Slack tokens. Mewla's published app has no
// secret on any daemon, and Slack renews a rotating token issued to an https
// redirect only with it, so that app's sign-ins go through the account
// service, which holds the secret (daemon/slacktoken). A client an operator
// configured talks to Slack directly, with its own secret, when it has one,
// on the exchange and on every refresh.
var slackCodec = tokenCodec{
	exchange: func(m *Manager, ctx context.Context, r *record, secret, code, verifier string) (*oauth2.Token, error) {
		if mewlasSlackApp(r) {
			return m.slackViaService(ctx, slacktoken.ExchangePath, slacktoken.Exchange{Code: code, CodeVerifier: verifier, RedirectURI: r.OAuth.RedirectURL}, false)
		}
		return m.slackToken(ctx, r, slackClientForm(r, secret, url.Values{"code": {code}, "redirect_uri": {r.OAuth.RedirectURL}, "code_verifier": {verifier}}), false)
	},
	refresh: func(m *Manager, ctx context.Context, r *record, secret, refreshToken string) (*oauth2.Token, error) {
		if mewlasSlackApp(r) {
			return m.slackViaService(ctx, slacktoken.RefreshPath, slacktoken.Refresh{RefreshToken: refreshToken}, true)
		}
		return m.slackToken(ctx, r, slackClientForm(r, secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}}), true)
	},
	revoke: func(m *Manager, ctx context.Context, r *record, accessToken string) error {
		if _, err := m.request(ctx, r, lookup(r.Account.Integration).Endpoint, accessToken, "POST", "/auth.revoke", nil); err != nil {
			return errors.New("account disabled; Slack revocation failed, retry disconnect")
		}
		return nil
	},
}

// mewlasSlackApp reports an account signed in with Mewla's published Slack
// app, whose secret only the account service holds.
func mewlasSlackApp(r *record) bool {
	return SlackPublicClientID != "" && r.OAuth.ClientID == SlackPublicClientID
}

// slackClientForm adds an operator client's own credentials to one
// oauth.v2.access grant, the same for the exchange and every refresh.
func slackClientForm(r *record, secret string, grant url.Values) url.Values {
	grant.Set("client_id", r.OAuth.ClientID)
	if secret != "" {
		grant.Set("client_secret", secret)
	}
	return grant
}

// slackToken posts a grant to Slack itself (an operator client).
func (m *Manager) slackToken(ctx context.Context, r *record, values url.Values, refresh bool) (*oauth2.Token, error) {
	var data slackAnswer
	if err := m.oauthForm(ctx, r, r.OAuth.TokenURL, values, &data); err != nil {
		return nil, err
	}
	return data.token(refresh)
}

// slackViaService asks the account service, as this signed-in computer, to
// redeem or renew a token with Mewla's app. Only Slack's own ok:false is a
// refusal: the service refusing this computer, its limit, or Slack out of
// reach leave the account as it was.
func (m *Manager) slackViaService(ctx context.Context, path string, body any, refresh bool) (*oauth2.Token, error) {
	if m.accountService == nil || !m.accountService.SignedIn() {
		return nil, refreshUnreachable{errSlackNeedsMewla}
	}
	raw, err := m.accountService.SlackToken(ctx, path, body)
	if err != nil {
		return nil, refreshUnreachable{err}
	}
	var data slackAnswer
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, refreshUnreachable{errors.New("the Mewla account service sent an unreadable answer")}
	}
	return data.token(refresh)
}

var errSlackNeedsMewla = errors.New("Slack sign-in needs this computer signed in to a Mewla account")

type slackPayload struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

// slackAnswer is oauth.v2.access's JSON: a refresh answers at the top level,
// a user-scope exchange under authed_user.
type slackAnswer struct {
	slackPayload
	OK         bool         `json:"ok"`
	Error      string       `json:"error"`
	AuthedUser slackPayload `json:"authed_user"`
}

func (data slackAnswer) token(refresh bool) (*oauth2.Token, error) {
	if !data.OK {
		// Slack answered and said no (invalid_refresh_token, token_revoked…).
		return nil, refreshRefused{oauthCode(data.Error)}
	}
	value := data.slackPayload
	if !refresh {
		value = data.AuthedUser
	}
	if value.AccessToken == "" || len(value.AccessToken) > 16384 || len(value.RefreshToken) > 16384 {
		return nil, errors.New("Slack returned an invalid credential")
	}
	token := &oauth2.Token{AccessToken: value.AccessToken, RefreshToken: value.RefreshToken, TokenType: "Bearer"}
	if value.ExpiresIn > 0 {
		token.Expiry = time.Now().Add(time.Duration(value.ExpiresIn) * time.Second)
	}
	return token.WithExtra(map[string]any{"scope": strings.ReplaceAll(value.Scope, ",", " ")}), nil
}

// keepAccount carries what the person set on an account over to the account
// that replaces it after signing in again: its name, whether it is on, and every
// grant whose tool is unchanged.
func keepAccount(r, old *record) {
	if old.Account.Name != "" {
		r.Account.Name = old.Account.Name
	}
	r.Account.Enabled = old.Account.Enabled
	had := map[string]bool{}
	for _, t := range old.Account.Tools {
		had[t.Name] = true
	}
	for _, t := range r.Account.Tools {
		if !had[t.Name] {
			// New since the last sign-in: as its group's switch was set.
			continue
		}
		// A tool the account had keeps the person's choice: allowed stays
		// allowed, blocked stays blocked.
		if _, allowed := old.Grants[t.Name]; allowed {
			r.Grants[t.Name] = fingerprint(t)
		} else {
			delete(r.Grants, t.Name)
		}
	}
}
