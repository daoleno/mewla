package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
)

type record struct {
	Account Account         `json:"account"`
	Spec    json.RawMessage `json:"spec,omitempty"`
	CLI     *cloudAccount   `json:"cli,omitempty"`
	// Subject is the service's own id of the person signed in (WeRead), by
	// which a new key finds the account it renews. Never sent to clients.
	Subject string            `json:"subject,omitempty"`
	OAuth   *oauthAccount     `json:"oauth,omitempty"`
	Grants  map[string]string `json:"grants"` // grant is bound to the full discovered tool definition
	// Updates holds tools the service added or changed that wait for the
	// person's confirmation, with the definition they would allow.
	Updates map[string]string `json:"updates,omitempty"`
	// Moved: the account was a hand-written REST account that moved to
	// GitHub's own MCP server and has not listed its tools there yet. The
	// first list is adopted as the account's own, with no update prompts;
	// ReadsOn then allows the read tools, as the person had them on before.
	Moved   bool `json:"moved,omitempty"`
	ReadsOn bool `json:"reads_on,omitempty"`
	// Aliases are IDs this account had before: a card left behind by an
	// earlier sign-in, folded into this one. A request naming one reaches
	// this account.
	Aliases []string `json:"aliases,omitempty"`
}

// detached is a copy a caller may keep and read after it lets go of m.mu: the
// maps and pointers inside it are its own, never the live record's.
func (r *record) detached() record {
	c := *r
	c.Account = cloneAccount(r.Account)
	c.Spec = bytes.Clone(r.Spec)
	if r.CLI != nil {
		cli := *r.CLI
		cli.Configurations = append([]string(nil), r.CLI.Configurations...)
		c.CLI = &cli
	}
	if r.OAuth != nil {
		auth := *r.OAuth
		c.OAuth = &auth
	}
	c.Grants = maps.Clone(r.Grants)
	c.Updates = maps.Clone(r.Updates)
	c.Aliases = slices.Clone(r.Aliases)
	return c
}

type Manager struct {
	// mail is the Mewla Mail runtime (SetMail); nil until the daemon sets it.
	mail MailBackend
	// phone is the data on the person's phone (SetPhone); nil until the daemon sets it.
	phone           PhoneBackend
	phoneHeard      atomic.Pointer[func([]phonedata.Connected)] // OnPhoneConnected
	saved           atomicfile.Memo
	snapshots       *connectionSnapshots
	cloudInfo       map[string]*CLIInfo
	transient       bool
	cloudDiscovered func()
	// cloudLocal: a cloud nobody has used yet. Its profile sync reads the
	// local config files and nothing else.
	cloudLocal bool
	// cloudOnly: the one AWS profile a sync checks (a sign-in that just
	// finished); the others are checked in the background.
	cloudOnly string

	mu             sync.Mutex // mutations and invocation are linearized; revoke waits for an in-flight call
	path           string
	vault          modelprofiles.CredentialStore
	records        map[string]*record
	http           *http.Client
	networkOwned   bool
	pending        map[string]*oauthFlow
	stateKey       oauthStateKey
	connectFlows   map[string]*connectFlow
	githubToken    func(context.Context) (string, error)
	webOrigin      func(origin string) bool
	toolsSeen      map[string]time.Time // when each MCP account's tool list was last read
	mcpTransports  mcpTransports        // one connection pool per MCP account
	outages        *outages             // remote MCP services that cannot be reached; see outage.go
	signInLost     func(SignInLost)     // tells Chat a refresh was refused; see SetSignInLost
	accountService AccountService       // the Mewla account service as this computer; see SetAccountService
	cloud          *cloudRuntime
	loopbackPort   int // the port this daemon serves on; see SetLoopbackPort
	// tailscaleBrowser creates Tailscale's OAuth client in the person's Chrome;
	// tailscaleJobs counts the creations running, of which one is allowed.
	tailscaleBrowser TailscaleBrowser
	tailscaleJobs    int
	// slackNames is what Slack reads know of people; see slack_names.go.
	slackNames slackNameCache
}

// SetWebOrigins admits web UI origins for browser sign-in returns. Without it,
// connect_start accepts no web origin.
func (m *Manager) SetWebOrigins(serves func(origin string) bool) { m.webOrigin = serves }

func New(dir string) (*Manager, error) {
	vault, err := modelprofiles.NewFileCredentialStore(filepath.Join(dir, "integration-credentials.json"))
	if err != nil {
		return nil, err
	}
	m, err := newManager(filepath.Join(dir, "integrations.json"), vault, newHTTPClient())
	if m != nil {
		m.networkOwned = true
	}
	return m, err
}

// listMovedTools reads the official tool list of each account that moved to
// GitHub's own server, so the account shows its tools without waiting for a
// first call. Failing is fine: the account stays marked, and the next time it
// is opened or read it tries again.
func (m *Manager) listMovedTools() {
	m.mu.Lock()
	var ids []string
	for id, r := range m.records {
		if r.Moved {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = m.syncRemoteTools(ctx, id, true, 20*time.Second)
		cancel()
	}
}

// EnableLocalCloudCLI binds local CLI profiles only in the owning daemon.
// Isolated protocol clients/tests do not read the host credential configuration.
func (m *Manager) EnableLocalCloudCLI() {
	m.cloud = newCloudRuntime(filepath.Join(filepath.Dir(m.path), "cli"))
	m.cloud.enableUpdates()
	m.watchAWSSignIns()
	m.cacheListLocked()
}

// EnsureDefaults adds the accounts every server has without setup. It waits for
// no network request: accounts that moved to GitHub's own server list their
// tools in the background. The daemon calls it once at start.
func (m *Manager) EnsureDefaults() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.cacheListLocked()
	if m.networkOwned {
		for _, r := range m.records {
			if r.Moved {
				go m.listMovedTools()
				break
			}
		}
		// Close stops the check with the other background work.
		m.snapshots.wg.Add(1)
		go func() {
			defer m.snapshots.wg.Done()
			m.verifyLoop(m.snapshots.ctx)
		}()
	}
	return m.ensureHyperliquidReader()
}

func newManager(path string, vault modelprofiles.CredentialStore, client *http.Client) (*Manager, error) {
	m := &Manager{snapshots: newConnectionSnapshots(), cloudInfo: map[string]*CLIInfo{}, path: path, vault: vault, http: client, records: map[string]*record{}, pending: map[string]*oauthFlow{}, connectFlows: map[string]*connectFlow{}, githubToken: readGitHubToken, toolsSeen: map[string]time.Time{}, outages: newOutages()}
	m.outages.changed = m.outageChanged
	raw, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(raw, &m.records); err != nil {
			return nil, errors.New("invalid plugin catalog")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if m.records == nil {
		return nil, errors.New("invalid plugin catalog")
	}
	if err := m.loadTools(); err != nil {
		return nil, err
	}
	if err := m.removeRetired(); err != nil {
		return nil, err
	}
	if err := m.removeOldAWS(); err != nil {
		return nil, err
	}
	if err := m.moveGitHubToMCP(); err != nil {
		return nil, err
	}
	renamed := m.renameMail()
	if m.foldAllTwins() || renamed {
		if err := m.save(); err != nil {
			return nil, err
		}
	}
	m.cacheListLocked()
	return m, nil
}

// retired integrations were removed from Mewla. Their accounts and stored
// keys are deleted when the daemon starts; there is nothing to migrate to.
// Google Calendar and Gmail left with Mewla's Google sign-in.
var retired = map[string]bool{"fal": true, "image": true, "google": true, "google-calendar": true, "gmail": true}

func (m *Manager) removeRetired() error {
	removed := false
	for id, r := range m.records {
		if !retired[r.Account.Integration] {
			continue
		}
		// Hand a signed-in grant back to its service first, while the key is
		// still stored. That is best effort: an offline start still removes it.
		if r.OAuth != nil && r.OAuth.RevokeURL != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := m.revokeOAuth(ctx, r); err != nil {
				logger.Warn("could not revoke a retired plugin account", applog.Err(err), slog.String("integration", r.Account.Integration))
			}
			cancel()
		}
		// An account whose key can't be deleted yet stays until the next start.
		if err := m.vault.Delete("integration:" + id); err != nil {
			logger.Warn("could not remove a retired plugin account", applog.Err(err), slog.String("integration", r.Account.Integration))
			continue
		}
		delete(m.records, id)
		removed = true
	}
	if removed {
		return m.save()
	}
	return nil
}

// githubRESTEndpoint is where GitHub accounts spoke before Mewla used GitHub's
// own MCP server.
const githubRESTEndpoint = "https://api.github.com"

// moveGitHubToMCP moves accounts made with Mewla's former hand-written GitHub
// tools to GitHub's own MCP server. The stored credential is kept: it is the
// same GitHub token, which the MCP server accepts. Nothing here touches the
// network. The first tool list the account reads adopts the official tools,
// and a token GitHub refuses marks the account as needing sign-in, like any
// other. Changes the person had allowed are not carried over: the official
// tools are different tools, so each change is allowed again by name.
func (m *Manager) moveGitHubToMCP() error {
	moved := false
	for _, r := range m.records {
		if r.Account.Integration != "github" || r.Account.Endpoint != githubRESTEndpoint {
			continue
		}
		read := false
		for name := range r.Grants {
			if name != "create_issue" && name != "comment_on_issue" {
				read = true
			}
		}
		r.Account.Endpoint = githubMCP
		r.Account.Tools = nil
		r.Grants, r.Updates = map[string]string{}, nil
		r.Moved, r.ReadsOn = true, read
		moved = true
	}
	if moved {
		return m.save()
	}
	return nil
}

func (m *Manager) save() error {
	if m.transient {
		return nil
	}
	// The tool definitions are nine tenths of the catalog and change only when
	// a service's tool list does; the rest changes with every call and check.
	// They live in a file of their own, so a call's history entry or a check's
	// time stamp does not rewrite a megabyte of definitions.
	records := map[string]record{}
	tools := map[string][]Tool{}
	for id, r := range m.records {
		if m.isPending(id) {
			continue
		}
		if r.Account.Status != "error" && r.Account.Status != "authorization_required" {
			// Whatever made the account connected again ended the failure.
			r.Account.StatusReason = ""
		}
		c := *r
		if len(c.Account.Tools) > 0 {
			tools[id] = c.Account.Tools
		}
		c.Account.Tools = nil
		records[id] = c
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	rawTools, err := json.Marshal(tools)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	// Definitions first: a crash between the two leaves the older catalog with
	// definitions at least as new, never accounts without theirs.
	if _, err := m.saved.Write(m.toolsPath(), rawTools, 0o600); err != nil {
		return errors.New("plugin catalog could not be saved")
	}
	// Most saves record nothing new (a check that found the same answer): the
	// catalog is not rewritten for those.
	if _, err := m.saved.Write(m.path, raw, 0o600); err != nil {
		return errors.New("plugin catalog could not be saved")
	}
	// Remote MCP invocations also save outside Handle's ordinary dispatch path.
	m.cacheListLocked()
	return nil
}

// toolsPath is the file of the accounts' tool definitions, beside the catalog.
func (m *Manager) toolsPath() string {
	return strings.TrimSuffix(m.path, filepath.Ext(m.path)) + "-tools" + filepath.Ext(m.path)
}

// loadTools gives each account its tool definitions. A catalog written before
// they moved out still holds them in the account, which is kept.
func (m *Manager) loadTools() error {
	raw, err := os.ReadFile(m.toolsPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var tools map[string][]Tool
	if err = json.Unmarshal(raw, &tools); err != nil {
		return errors.New("invalid plugin catalog")
	}
	for id, list := range tools {
		if r := m.records[id]; r != nil && len(r.Account.Tools) == 0 {
			r.Account.Tools = list
		}
	}
	return nil
}

func cloneAccount(a Account) Account {
	raw, _ := json.Marshal(a)
	var out Account
	_ = json.Unmarshal(raw, &out)
	return out
}

// outageChanged rebuilds the account list a client reads, which is cached at
// save time, when an outage opens, shows or ends. When a service comes back,
// accounts a failed call marked "error" are connected again: nothing else
// would clear a mark that only the service's silence put there. It runs apart
// from the caller, which may hold the manager lock.
func (m *Manager) outageChanged(recovered string) {
	go func() {
		m.mu.Lock()
		changed := false
		for _, r := range m.records {
			if recovered != "" && usesMCP(r) && r.Account.Status == "error" && outageKey(r) == recovered {
				r.Account.Status = "connected"
				changed = true
			}
		}
		if changed {
			_ = m.save()
		}
		m.cacheListLocked()
		m.mu.Unlock()
		m.pushConnections()
	}()
}

func (m *Manager) projection(r *record) Account {
	a := cloneAccount(r.Account)
	for i := range a.Tools {
		a.Tools[i].Group = toolGroup(r, a.Tools[i])
		granted := r.Grants[a.Tools[i].Name]
		a.Tools[i].Allowed = granted == fingerprint(a.Tools[i])
		a.Tools[i].Changed = granted != "" && !a.Tools[i].Allowed
		_, a.Tools[i].Updated = r.Updates[a.Tools[i].Name]
	}
	a.Updates = updatedNames(r)
	if r.CLI != nil && r.Account.ProfileStatus == "unavailable" && m.cloud != nil {
		// The cloud's CLI could not be set up: the card says why.
		a.Unavailable = m.cloud.installError(r.Account.Integration)
	}
	if usesMCP(r) && r.Account.Enabled && r.Account.Status != "disconnected" {
		if reason, since := m.outages.problem(r); reason != "" {
			a.Unavailable, a.UnavailableSince = reason, &since
			if a.Status == "connected" || a.Status == "configured" {
				a.Status = "error"
			}
		}
	}
	if r.Account.Integration == "mail" && r.Account.Enabled && r.Account.Status != "disconnected" && m.mail != nil {
		// On is not Connected while no mail can come: the account says why, in
		// the words every Extension uses (its tools still answer; the record
		// is not changed).
		switch m.mail.Health() {
		case "signed_out":
			a.Status = "authorization_required"
		case "unreachable":
			a.Status, a.Unavailable = "error", MailUnreachable
		}
	}
	a.Access = &Access{Read: groupState(a.Tools, "read"), Write: groupState(a.Tools, "write"), WriteConsent: writeConsent(r), ReadConsent: readConsent(r), WriteUpgrade: writeUpgrade(r), ReadUpgrade: readUpgrade(r), Tools: len(a.Tools)}
	if r.Account.Integration == "gws" && r.CLI != nil {
		a.Access.GrantGap = gwsGrantGap(r.Account.Scopes)
	}
	for _, t := range a.Tools {
		if t.Allowed {
			a.Access.Allowed++
		}
	}
	return a
}

// Handle is shared by the paired native client and the daemon's private local
// control socket. Credentials only enter at setup; execution can select an ID
// but cannot override its endpoint, credential, schema, or policy.
// lifecycleAction: the actions that add an account, turn it on or off, or
// remove it. Handle tells them to every paired app (SetChanged).
var lifecycleAction = map[string]bool{"add": true, "enable": true, "disable": true, "disconnect": true}

func (m *Manager) Handle(parent context.Context, q Request) (response Response, err error) {
	if m == nil {
		return Response{}, errors.New("plugins are unavailable")
	}
	defer func() {
		if errors.Is(err, errAuth) && m.integrationOf(q.ID) == "slack" {
			err = slackAuthError{err}
		}
		// An account turned on, off or away is told to every paired app, whoever
		// asked (another phone, the CLI, an agent): an open page shows what is true.
		if err == nil && lifecycleAction[q.Action] {
			m.pushConnections()
		}
	}()
	raw, _ := json.Marshal(q)
	if len(raw) > MaxRequestBytes {
		return Response{}, errors.New("plugin request is too large")
	}
	// An ID folded into another account (see twins.go) names that account.
	if q.ID != "" || q.Input != nil && q.Input.AccountID != "" {
		m.mu.Lock()
		q.ID = m.canonicalID(q.ID)
		if q.Input != nil && q.Input.AccountID != "" {
			in := *q.Input
			in.AccountID = m.canonicalID(in.AccountID)
			q.Input = &in
		}
		m.mu.Unlock()
	}
	if q.Action == "list" {
		m.refreshCloudProfiles()
		return m.cachedList(), nil
	}
	if q.Action == "invoke" {
		// A remote MCP tool that waits for its work (Onlora's wait_s) can take
		// minutes; it runs outside the manager lock.
		if response, handled, err := m.invokeMCPAccount(parent, q); handled {
			return response, err
		}
		// A Slack file download can outlast the lock's 20 seconds.
		if response, handled, err := m.invokeSlackFile(parent, q); handled {
			return response, err
		}
		// Waiting for mail takes as long as the call asks.
		if response, handled, err := m.invokeMailAccount(parent, q); handled {
			return response, err
		}
		// The phone may have to be woken first.
		if response, handled, err := m.invokePhoneAccount(parent, q); handled {
			return response, err
		}
		// One WeRead answer can take many requests to its gateway.
		if response, handled, err := m.invokeWeReadAccount(parent, q); handled {
			return response, err
		}
	}
	if q.Action == "resources" || q.Action == "read_resource" {
		return m.mcpResources(parent, q)
	}
	// An MCP service may have changed its tools since they were last listed.
	// Updates asks it now; showing an account asks briefly, and keeps the
	// saved list if the service is slow or unreachable.
	switch q.Action {
	case "updates":
		if err := m.syncRemoteTools(foreground(parent), q.ID, true, 20*time.Second); err != nil {
			return Response{}, errors.New("could not check the service for tool updates: " + err.Error())
		}
	case "get", "describe":
		_ = m.syncRemoteTools(parent, q.ID, false, 4*time.Second)
	}
	// Checking again an account whose CLI could not be installed tries the
	// install again; the daily budget is for background attempts.
	if q.Action == "refresh" && m.cloud != nil {
		m.mu.Lock()
		cloudID := ""
		if r := m.records[q.ID]; r != nil && r.CLI != nil {
			cloudID = r.Account.Integration
		}
		m.mu.Unlock()
		if cloudID != "" && m.cloud.installError(cloudID) != "" {
			if done := m.cloud.refresh(cloudID, true); done != nil {
				select {
				case <-done:
				case <-parent.Done():
				}
			}
			// The cards of this cloud are checked again now, not in a minute.
			m.snapshots.mu.Lock()
			delete(m.snapshots.checked, cloudID)
			m.snapshots.mu.Unlock()
			m.mu.Lock()
			for key := range m.cloud.checked {
				delete(m.cloud.checked, key)
			}
			m.mu.Unlock()
			// Once this request is done with the account: a check that began now would take its baseline before
			// the refresh below changed the record, and its answer (the CLI is there) would be dropped as stale.
			defer m.refreshCloudProfiles()
		}
	}
	// Installation waits outside the account lock and command deadline.
	if q.Action == "cloud_run" && m.cloud != nil {
		// A command that will be refused (no account on, a write without
		// authorization) must not download anything.
		if len(q.CLIArgs) != 1 || q.CLIArgs[0] != "--version" {
			m.mu.Lock()
			known := m.cloud.providers[q.Integration] != nil
			var refused error
			if known {
				_, _, refused = m.cloudRunPlan(q)
			}
			if refused != nil && q.Integration == "aws" {
				// A profile added in a terminal still gets its card, from the
				// local files alone.
				m.cloudLocal = true
				_ = m.syncAWSProfiles(parent, false)
				m.cloudLocal = false
			}
			m.mu.Unlock()
			if refused != nil {
				return Response{}, refused
			}
		}
		if err := m.cloud.prepare(parent, q.Integration); err != nil {
			return Response{}, err
		}
	}
	if q.Action == "cloud_run" {
		// Takes the manager lock itself, and not while the CLI runs.
		return m.runCloud(parent, q)
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.cacheListLocked()
	if ctx.Err() != nil {
		return Response{}, safeError(ctx.Err())
	}
	m.expireFlows()
	switch q.Action {
	case "connect_start", "connect_status", "connect_finish", "connect_cancel", "github_preview", "github_import":
		return m.connect(ctx, q)
	case "cloud_rename":
		return m.renameAWSProfile(ctx, q)
	case "cloud_session_length":
		return m.setCloudSessionLength(q)
	case "cloud_delete":
		return m.deleteCloudProfile(ctx, q)
	case "oauth_configure":
		return m.configureOAuth(q.Input)
	case "oauth_start":
		return m.startOAuth(ctx, q.Input)
	case "add":
		return m.add(ctx, q.Input)
	case "search":
		matches := make([]Match, 0)
		query := strings.ToLower(strings.TrimSpace(q.Query))
		ids := make([]string, 0, len(m.records))
		for id := range m.records {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			r := m.records[id]
			if !r.Account.Enabled || r.Account.Status == "disconnected" {
				continue
			}
			if q.ID != "" && q.ID != id {
				continue
			}
			for _, t := range m.projection(r).Tools {
				if strings.Contains(strings.ToLower(t.Name+" "+t.Description+" "+r.Account.Integration), query) {
					matches = append(matches, Match{id, r.Account.Name, t.Name, t.Description, t.Allowed})
					if len(matches) == 30 {
						return Response{Matches: matches}, nil
					}
				}
			}
		}
		return Response{Matches: matches}, nil
	case "get", "updates", "describe", "invoke", "enable", "disable", "disconnect", "permissions", "policy", "remove_key", "confirm_updates", "dismiss_updates", "refresh":
		// These operations address a saved account. Reject obsolete client
		// operations before interpreting an absent ID as a missing account.
	default:
		return Response{}, errors.New("unknown plugin operation; reload or update Mewla")
	}
	r, ok := m.records[q.ID]
	if !ok {
		return Response{}, errors.New("plugin account not found")
	}
	if q.Action == "get" || q.Action == "updates" {
		a := m.projection(r)
		return Response{Account: &a}, nil
	}
	if q.Action == "describe" {
		// Search hides an account that is off; its tools stay hidden here too.
		if !r.Account.Enabled || r.Account.Status == "disconnected" {
			return Response{}, errors.New("plugin account is disabled or disconnected")
		}
		tools := m.projection(r).Tools
		if q.Tool == "" {
			// Without a tool name, describe lists every tool the way search
			// does: name and description, no schemas.
			matches := make([]Match, 0, len(tools))
			for _, t := range tools {
				matches = append(matches, Match{ConnectionID: r.Account.ID, Account: r.Account.Name, Name: t.Name, Description: t.Description, Allowed: t.Allowed})
			}
			return Response{Matches: matches}, nil
		}
		for _, t := range tools {
			if t.Name == q.Tool {
				tool := t
				return Response{Tool: &tool}, nil
			}
		}
		return Response{}, errors.New("tool not found")
	}
	if q.Action == "invoke" {
		return m.invoke(ctx, r, q)
	}
	before, _ := json.Marshal(r)
	switch q.Action {
	case "enable":
		if r.Account.Status == "disconnected" {
			return Response{}, errors.New("connect this account again")
		}
		r.Account.Enabled = true
		if r.CLI != nil {
			// Turning a cloud account on is its first use: check it now.
			m.refreshCloudProfiles()
		}
	case "disable":
		r.Account.Enabled = false
	case "disconnect":
		if r.Account.Integration == "hyperliquid" && r.Account.Network == "mainnet" {
			// Reading does not depend on a key: this account is turned off, or loses its key.
			return Response{}, errors.New("the mainnet Hyperliquid account stays; turn it off, or remove its trading key")
		}
		// Commit the disabled tombstone before deleting its secret. A crash or vault
		// failure can never restore execution on the next startup.
		r.Account.Enabled = false
		r.Account.Status = "disconnected"
		r.Account.CredentialRemovalPending = true
		r.Grants = map[string]string{}
	case "permissions":
		if !m.setGroup(r, q.Group, q.Allowed) {
			return Response{}, errors.New("this permission group is not available")
		}
	case "policy":
		if err := setPolicy(r, q); err != nil {
			return Response{}, err
		}
	case "remove_key":
		d, ok := driverFor(r)
		if !ok || d.removeKey == nil {
			return Response{}, errors.New("only a Hyperliquid account has a trading key")
		}
		if err := d.removeKey(m, r); err != nil {
			return Response{}, err
		}
	case "confirm_updates", "dismiss_updates":
		if err := reviewUpdates(r, q.Tools, q.Action == "confirm_updates"); err != nil {
			return Response{}, err
		}
	case "refresh":
		if r.Account.Status == "disconnected" {
			return Response{}, errors.New("connect this account again")
		}
		secret, err := m.accountToken(ctx, r)
		if err != nil {
			return Response{}, err
		}
		previous := r.Account.Tools
		err = m.discover(ctx, r, secret)
		if err != nil {
			// A refresh asks the account itself: whatever it cannot answer
			// that is not a network blip is the account's own fault.
			if errors.Is(err, errAuth) {
				recordFailure(r, err)
			} else if !transientFailure(err) {
				recordFailure(r, accountFault{err.Error()})
			}
			m.event(r, "refresh", err)
			_ = m.save()
			return Response{}, err
		}
		current := r.Account.Tools
		r.Account.Tools = previous
		m.adoptTools(r, current)
	}
	if err := m.save(); err != nil {
		_ = json.Unmarshal(before, r)
		return Response{}, err
	}
	if r.Account.Integration == "mail" && (q.Action == "disable" || q.Action == "disconnect") && m.mail != nil {
		// Off means off: nothing keeps arriving for a feature the person switched off.
		m.mail.TurnedOff()
	}
	if r.Account.Integration == "mail" && q.Action == "enable" && m.mail != nil {
		m.mail.TurnedOn()
	}
	if r.Account.Integration == "phone" && m.phone != nil {
		switch q.Action {
		case "enable", "disable":
			m.phone.Enable(q.Action == "enable")
			// What was connected while it was off is news now; this lock is held here.
			go m.TellPhoneConnected()
		case "disconnect":
			m.phone.Drop()
		}
	}
	if q.Action == "disconnect" {
		if r.OAuth != nil {
			if err := m.revokeOAuth(ctx, r); err != nil {
				return Response{}, err
			}
		}
		if err := m.vault.Delete("integration:" + q.ID); err != nil {
			return Response{}, errors.New("account disconnected; stored credential removal failed, retry disconnect")
		}
		r.Account.CredentialRemovalPending = false
		if err := m.save(); err != nil {
			return Response{}, err
		}
	}
	a := m.projection(r)
	return Response{Account: &a}, nil
}

func (m *Manager) add(ctx context.Context, in *Input) (Response, error) {
	if in != nil {
		if e := lookup(in.Integration); e != nil && e.Driver != "" && drivers[e.Driver].add != nil {
			return drivers[e.Driver].add(m, ctx, in)
		}
	}
	if in == nil || strings.TrimSpace(in.Name) == "" || len(in.Name) > 80 {
		return Response{}, errors.New("account name is required (up to 80 characters)")
	}
	if len(m.records) >= 50 {
		return Response{}, errors.New("maximum of 50 accounts reached")
	}
	if len(in.Credential) > 16<<10 || strings.ContainsAny(in.Credential, "\r\n") {
		return Response{}, errors.New("invalid credential")
	}
	name := strings.TrimSpace(in.Name)
	if e := lookup(in.Integration); len(in.Spec) != 0 && (e == nil || !e.TakesSpec) {
		return Response{}, errors.New("only OpenAPI plugins accept a document")
	}
	// The complete document is persisted for dispatch, including fields that do
	// not become tool schemas. Never retain a copied bearer token in that file.
	if in.Credential != "" && len(in.Spec) != 0 {
		escaped, _ := json.Marshal(in.Credential)
		if bytes.Contains(in.Spec, []byte(in.Credential)) || bytes.Contains(in.Spec, escaped[1:len(escaped)-1]) {
			return Response{}, errors.New("remove the account credential from the OpenAPI document")
		}
	}
	for _, r := range m.records {
		if r.Account.Name == name && r.Account.Integration == in.Integration && r.Account.Status != "disconnected" {
			return Response{}, errors.New("choose a unique account name for this plugin")
		}
	}
	e := lookup(in.Integration)
	if e == nil {
		return Response{}, errors.New("unknown plugin")
	}
	if e.AddRefusal != "" {
		return Response{}, errors.New(e.AddRefusal)
	}
	endpoint := in.Endpoint
	if !e.Custom {
		endpoint = e.Endpoint
	}
	if len(in.TrustedNetworks) > 0 && !e.Custom {
		return Response{}, errors.New("internal network trust is only supported for custom plugins")
	}
	if _, err := trustedEndpointURL(endpoint, in.TrustedNetworks); err != nil {
		return Response{}, err
	}
	if e.NeedsCredential && strings.TrimSpace(in.Credential) == "" {
		return Response{}, errors.New("connect an authorized account first")
	}
	r := &record{Account: Account{ID: uuid.NewString(), Integration: in.Integration, Name: name, Endpoint: endpoint, TrustedNetworks: append([]string(nil), in.TrustedNetworks...), Enabled: true, History: []Event{}}, Spec: in.Spec, Grants: map[string]string{}}
	in.Credential = strings.TrimSpace(in.Credential)
	if err := m.discover(ctx, r, in.Credential); err != nil {
		return Response{}, err
	}
	for _, t := range r.Account.Tools {
		if t.Read {
			r.Grants[t.Name] = fingerprint(t)
		}
	}
	public, _ := json.Marshal(r.Account)
	if in.Credential != "" && bytes.Contains(public, []byte(in.Credential)) {
		return Response{}, errors.New("service echoed credential in account metadata")
	}
	ref := "integration:" + r.Account.ID
	if in.Credential != "" {
		if err := m.vault.Set(ref, in.Credential); err != nil {
			return Response{}, errors.New("credential could not be stored")
		}
	}
	m.records[r.Account.ID] = r
	if err := m.save(); err != nil {
		delete(m.records, r.Account.ID)
		_ = m.vault.Delete(ref)
		return Response{}, err
	}
	a := m.projection(r)
	return Response{Account: &a}, nil
}

// redactValues removes credentials from a result, raw or JSON-escaped.
func redactValues(result []byte, values []string) []byte {
	for _, value := range values {
		if value == "" {
			continue
		}
		result = bytes.ReplaceAll(result, []byte(value), []byte("[REDACTED]"))
		escaped, _ := json.Marshal(value)
		if len(escaped) > 2 {
			result = bytes.ReplaceAll(result, escaped[1:len(escaped)-1], []byte("[REDACTED]"))
		}
	}
	return result
}

func (m *Manager) event(r *record, tool string, err error) {
	e := Event{At: time.Now().UTC(), Tool: tool, Status: "success"}
	if err != nil {
		e.Status = "error"
		e.Message = err.Error()
	}
	r.Account.History = append([]Event{e}, r.Account.History...)
	if len(r.Account.History) > 20 {
		r.Account.History = r.Account.History[:20]
	}
}

func offersTool(r *record, name string) bool {
	for _, t := range r.Account.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// checkInvoke validates a call against the account's discovered tool, and the
// grant agents need for it (Mewla's own calls are held to the review instead).
func checkInvoke(r *record, q Request) (Tool, map[string]any, error) {
	if !r.Account.Enabled || r.Account.Status == "disconnected" {
		return Tool{}, nil, errors.New("plugin account is disabled or disconnected")
	}
	if len(q.Arguments) == 0 {
		q.Arguments = json.RawMessage(`{}`)
	}
	if len(q.Arguments) > MaxInputBytes {
		return Tool{}, nil, fmt.Errorf("tool input exceeds %d MiB", MaxInputBytes>>20)
	}
	var t *Tool
	for _, tool := range r.Account.Tools {
		if tool.Name == q.Tool {
			v := tool
			t = &v
			break
		}
	}
	if t == nil {
		if readConsent(r) {
			// The tool is newer than this sign-in's grant: only signing in again adds it.
			service := accountService(r)
			return Tool{}, nil, callRefused(service + " has no " + cutRunes(q.Tool, 60) + " on this account yet: its sign-in was made before Mewla offered it. Ask the person to Reconnect " + service + " in Extensions, then call again")
		}
		if r.Account.Integration == "slack" && r.OAuth != nil && q.Tool == "send_files" {
			return Tool{}, nil, callRefused(slackReconnect)
		}
		if r.Account.Integration == "slack" && r.OAuth != nil && (q.Tool == "get_user" || q.Tool == "find_user") {
			return Tool{}, nil, callRefused(slackNamesReconnect)
		}
		return Tool{}, nil, errors.New("tool not found")
	}
	if q.Own {
		if toolGroup(r, *t) == "" {
			return Tool{}, nil, errors.New("tool is not authorized")
		}
	} else if _, updated := r.Updates[t.Name]; updated && r.Grants[t.Name] != fingerprint(*t) {
		_, allowedBefore := r.Grants[t.Name]
		return Tool{}, nil, toolUpdatedError{service: accountService(r), id: r.Account.ID, tool: t.Name, added: !allowedBefore, pending: updatedNames(r)}
	} else if r.Grants[t.Name] != fingerprint(*t) {
		return Tool{}, nil, errors.New("tool is not authorized; enable this tool for this account in Plugins")
	}
	var schema jsonschema.Schema
	if json.Unmarshal(t.InputSchema, &schema) != nil {
		return Tool{}, nil, errors.New("tool schema is invalid")
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return Tool{}, nil, errors.New("tool schema cannot be resolved")
	}
	var args map[string]any
	if json.Unmarshal(q.Arguments, &args) != nil || args == nil {
		return Tool{}, nil, errors.New("tool arguments must be a JSON object")
	}
	if err = resolved.Validate(args); err != nil {
		return Tool{}, nil, schemaInvokeError(err)
	}
	return *t, args, nil
}

// maxSchemaMismatchDetail bounds the whole schema explanation attached to a
// rejected call, so one deep validation chain cannot flood the caller.
const maxSchemaMismatchDetail = 300

func schemaInvokeError(err error) error {
	message := "arguments do not match the tool schema: " + schemaMismatchDetail(err)
	runes := []rune(message)
	if len(runes) > maxSchemaMismatchDetail {
		message = string(runes[:maxSchemaMismatchDetail-1]) + "…"
	}
	return errors.New(message)
}

// schemaMismatchDetail turns a jsonschema-go validation error into one readable
// line: the deepest failing argument path, then the library's reason. The
// library nests one "validating <pointer>: " frame per level, so only the last
// frame survives, with /properties/items/items/properties/prompt rewritten to
// items[].prompt.
func schemaMismatchDetail(err error) string {
	detail := err.Error()
	if i := strings.LastIndex(detail, "validating "); i >= 0 {
		detail = detail[i+len("validating "):]
	}
	pointer, reason, ok := strings.Cut(detail, ": ")
	if !ok {
		return detail
	}
	if path := schemaArgumentPath(pointer); path != "" {
		return path + ": " + reason
	}
	return reason
}

// schemaArgumentPath rewrites a JSON pointer into the argument notation a
// caller writes: properties become dotted names and array elements become [].
func schemaArgumentPath(pointer string) string {
	var path strings.Builder
	name := false
	for _, token := range strings.Split(strings.Trim(pointer, "/"), "/") {
		switch {
		case token == "":
			continue
		case name:
			if path.Len() > 0 {
				path.WriteByte('.')
			}
			path.WriteString(token)
			name = false
		case token == "properties" || token == "$defs" || token == "definitions":
			name = true
		case token == "items":
			path.WriteString("[]")
		case token == "root":
			// The library labels the whole document instead of a field.
		default:
			if path.Len() > 0 {
				path.WriteByte('.')
			}
			path.WriteString(token)
		}
	}
	return path.String()
}

func (m *Manager) invoke(ctx context.Context, r *record, q Request) (Response, error) {
	t, args, err := checkInvoke(r, q)
	if err != nil {
		return Response{}, err
	}
	secret, err := m.accountToken(ctx, r)
	if err != nil {
		return Response{}, err
	}
	if e := lookup(r.Account.Integration); secret == "" && e != nil && e.NeedsCredential {
		return Response{}, errAuth
	}
	var result []byte
	result, err = m.invokeTool(ctx, r, secret, t, args)
	if ctx.Err() != nil {
		err = safeError(ctx.Err())
	}
	if err == nil && !json.Valid(result) {
		err = errors.New("integration returned invalid JSON")
	}
	if err == nil && len(result) > MaxResultBytes {
		err = errors.New("integration result exceeds 1 MiB")
	}
	if err == nil {
		result = redactValues(result, m.sensitiveValues(r, secret))
	}
	if err == nil {
		recordSuccess(r)
		now := time.Now().UTC()
		r.Account.VerifiedAt = &now
	} else {
		recordFailure(r, err)
	}
	m.event(r, q.Tool, err)
	if saveErr := m.save(); saveErr != nil {
		return Response{}, errors.New("call finished but history could not be saved; inspect before retrying")
	}
	if err != nil {
		return Response{}, err
	}
	return Response{Result: result}, nil
}

// AWS's retired MCP grants are dead data; profiles are the source of truth.
func (m *Manager) removeOldAWS() error {
	changed := false
	for id, r := range m.records {
		if (r.Account.Integration == "aws" || r.Account.Integration == "gcp") && r.CLI == nil {
			if err := m.vault.Delete("integration:" + id); err != nil {
				return err
			}
			delete(m.records, id)
			changed = true
		}
	}
	for _, key := range []string{"oauth-registration:aws", "oauth-registration:gcp", "oauth-client:gcp"} {
		if err := m.vault.Delete(key); err != nil {
			return err
		}
	}
	if changed {
		return m.save()
	}
	return nil
}

// integrationOf is an account's integration, "" when there is no such
// account.
func (m *Manager) integrationOf(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.records[id]; ok && r != nil {
		return r.Account.Integration
	}
	return ""
}

// slackAuthError says what fixes a Slack sign-in that stopped working, so an
// agent reading the error does not go looking for a Slack app setting: the
// app is Mewla's, and Mewla's account service renews its sign-in.
type slackAuthError struct{ err error }

func (e slackAuthError) Error() string {
	return e.err.Error() + ". Slack runs through Mewla's own Slack app, renewed by Mewla's account service; nothing in Slack's settings changes this. Update Mewla (mewla update), then Reconnect Slack in Extensions if it still fails"
}

func (e slackAuthError) Unwrap() error { return e.err }
