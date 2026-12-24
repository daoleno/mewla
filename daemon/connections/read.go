package connections

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// Background readers such as Watch read connected accounts on the daemon's
// own behalf. They go through the same Plugin boundary as Brain: the account
// must be switched on, the tool must be one the person allowed, and the
// arguments must match its schema. Only reviewed read tools qualify. A read
// leaves the account's status and history alone, so a routine poll never
// crowds out or misreports the person's own calls, and the network call runs
// outside the manager lock.
//
// A person's or Brain's call reads an MCP service's tool list first, every
// time. A routine read does so only when the list is older than readToolsFresh:
// GitHub's is 159 KB, and Watch reads a hundred things every few minutes. What
// the check protects against, a tool whose new description or arguments nobody
// has seen, cannot reach a routine read: no model reads the description, Mewla
// writes the arguments, and only reviewed read tools qualify.

// readToolsFresh is how long a listed tool list serves routine reads. A
// service that announces new tools, or refuses a request as malformed, is
// listed again at once.
const readToolsFresh = time.Hour

// ReadAccount is one account as a background reader sees it.
type ReadAccount struct {
	ID          string `json:"id"`
	Integration string `json:"integration"`
	Name        string `json:"name"`
	// Enabled is false when the account is switched off or disconnected.
	Enabled bool   `json:"enabled"`
	Status  string `json:"status"`
	// Reason is why the account is in error or needs signing in: the failure
	// that marked it, in the service's own words. Empty while connected.
	Reason string `json:"reason,omitempty"`
	// Reads lists the account's reviewed read tools; true means allowed.
	Reads map[string]bool `json:"reads,omitempty"`
}

// ReadResult is one read's outcome.
type ReadResult struct {
	Body []byte
}

// ErrReadNotAllowed reports a read tool the person has not allowed.
var ErrReadNotAllowed = errors.New("read tool is not allowed for this account")

// ErrAccountOff reports an account that is switched off or disconnected.
var ErrAccountOff = errors.New("plugin account is disabled or disconnected")

// ReadAccounts lists every account of one integration, including ones that
// are switched off, so a reader can say why it is not reading.
func (m *Manager) ReadAccounts(integration string) []ReadAccount {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ReadAccount
	for _, r := range m.records {
		if m.isPending(r.Account.ID) || r.Account.Integration != integration {
			continue
		}
		account := ReadAccount{
			ID: r.Account.ID, Integration: integration, Name: r.Account.Name, Status: r.Account.Status, Reason: r.Account.StatusReason,
			Enabled: r.Account.Enabled && r.Account.Status != "disconnected", Reads: map[string]bool{},
		}
		for _, tool := range r.Account.Tools {
			if toolGroup(r, tool) == "read" {
				account.Reads[tool.Name] = r.Grants[tool.Name] == fingerprint(tool)
			}
		}
		out = append(out, account)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ReadTool runs one allowed read tool. A service's HTTP refusal comes back as
// StatusError.
func (m *Manager) ReadTool(ctx context.Context, accountID, tool string, args map[string]any) (ReadResult, error) {
	if m == nil {
		return ReadResult{}, errors.New("plugins are unavailable")
	}
	arguments, err := json.Marshal(args)
	if err != nil {
		return ReadResult{}, errors.New("tool arguments must be a JSON object")
	}
	m.mu.Lock()
	accountID = m.canonicalID(accountID)
	r := m.records[accountID]
	if r != nil && !m.isPending(accountID) && usesMCP(r) && !offersTool(r, tool) {
		// The service may offer it by now (a moved account has not listed its
		// tools yet), as a call to an unlisted tool finds out.
		m.mu.Unlock()
		_ = m.syncRemoteTools(ctx, accountID, true, 20*time.Second)
		m.mu.Lock()
		r = m.records[accountID]
	}
	if r == nil || m.isPending(accountID) {
		m.mu.Unlock()
		return ReadResult{}, errors.New("plugin account not found")
	}
	if !r.Account.Enabled || r.Account.Status == "disconnected" {
		m.mu.Unlock()
		return ReadResult{}, ErrAccountOff
	}
	granted := false
	for _, candidate := range r.Account.Tools {
		if candidate.Name == tool {
			granted = toolGroup(r, candidate) == "read" && r.Grants[tool] == fingerprint(candidate)
		}
	}
	if !granted {
		m.mu.Unlock()
		return ReadResult{}, ErrReadNotAllowed
	}
	t, checked, err := checkInvoke(r, Request{Tool: tool, Arguments: arguments})
	if err != nil {
		m.mu.Unlock()
		return ReadResult{}, err
	}
	secret, err := m.accountToken(ctx, r)
	if err == nil && secret == "" {
		err = errAuth
	}
	snapshot := r.detached()
	listed := time.Since(m.toolsSeen[accountID]) < readToolsFresh
	var sensitive []string
	if err == nil {
		sensitive = m.sensitiveValues(r, secret)
	}
	m.mu.Unlock()
	if err != nil {
		return ReadResult{}, err
	}

	out := ReadResult{}
	var body []byte
	if usesMCP(&snapshot) {
		timeout := mcpTimeout(t, checked)
		call, cancel := context.WithTimeout(ctx, timeout)
		outcome := m.callMCP(call, &snapshot, secret, t, checked, timeout, listed)
		cancel()
		// A routine read leaves status and history alone, but a tool list it
		// brought back is adopted like any other.
		m.mu.Lock()
		if outcome.Relist {
			delete(m.toolsSeen, accountID)
		}
		body, err = m.finishMCP(accountID, tool, sensitive, outcome, false)
		m.mu.Unlock()
	} else {
		body, err = m.invokeTool(ctx, &snapshot, secret, t, checked)
		if err == nil && ctx.Err() == nil {
			// A routine read leaves history alone, but an answer proves the
			// account works: a failure or expiry it was marked with is over.
			m.mu.Lock()
			if r := m.records[accountID]; r != nil && (r.Account.Status == "error" || r.Account.Status == "authorization_required") {
				recordSuccess(r)
				_ = m.save()
			}
			m.mu.Unlock()
		}
	}
	if ctx.Err() != nil {
		return out, safeError(ctx.Err())
	}
	if err != nil {
		return out, err
	}
	if !json.Valid(body) {
		return out, errors.New("integration returned invalid JSON")
	}
	if len(body) > MaxResultBytes {
		return out, errors.New("integration result exceeds 1 MiB")
	}
	out.Body = redactValues(body, sensitive)
	return out, nil
}
