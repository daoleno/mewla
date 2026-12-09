package connections

import (
	"context"
	"strings"
	"time"
)

// An account in "error" recovers by itself. The next successful call clears it
// (recordSuccess), but a reader that stops calling while the account is not
// connected never makes that call, and then nothing would. So the daemon asks
// each such account the cheap question its discovery asks (who am I) every few
// minutes, and a good answer connects it again.

// verifyEvery is how often accounts in error are asked.
const verifyEvery = 5 * time.Minute

// verifyTimeout bounds one account's question.
const verifyTimeout = 30 * time.Second

// verifyFirst is the wait before the first question after the daemon starts,
// so an account an earlier run left in error does not wait a full period.
const verifyFirst = 20 * time.Second

// verifyLoop runs verifyErrored until ctx ends.
func (m *Manager) verifyLoop(ctx context.Context) {
	timer := time.NewTimer(verifyFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			m.verifyErrored(ctx)
			timer.Reset(verifyEvery)
		}
	}
}

// verifyErrored asks every account in error whether it works now and connects
// the ones that answer. It changes nothing for an account that does not
// answer, adds nothing to any history and never touches a tool list. It
// returns how many accounts it connected.
func (m *Manager) verifyErrored(ctx context.Context) int {
	type candidate struct {
		id       string
		snapshot record
		secret   string
	}
	var ids []string
	m.mu.Lock()
	for id, r := range m.records {
		if verifiable(m, r) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	// One account at a time under the lock: an OAuth account whose token
	// needs renewing goes to the network for it, and no call waits for more
	// than that one.
	var due []candidate
	for _, id := range ids {
		if ctx.Err() != nil {
			return 0
		}
		m.mu.Lock()
		if r := m.records[id]; r != nil && verifiable(m, r) {
			prep, cancel := context.WithTimeout(ctx, verifyTimeout)
			secret, err := m.accountToken(prep, r)
			cancel()
			if err == nil {
				due = append(due, candidate{id: id, snapshot: r.detached(), secret: secret})
			}
		}
		m.mu.Unlock()
	}

	connected := 0
	for _, c := range due {
		if ctx.Err() != nil {
			break
		}
		call, cancel := context.WithTimeout(ctx, verifyTimeout)
		err := m.discover(call, &c.snapshot, c.secret)
		cancel()
		if err != nil {
			continue
		}
		m.mu.Lock()
		if r := m.records[c.id]; r != nil && verifiable(m, r) {
			recordSuccess(r)
			now := time.Now().UTC()
			r.Account.VerifiedAt = &now
			if m.save() == nil {
				connected++
			}
		}
		m.mu.Unlock()
	}
	if connected > 0 {
		m.pushConnections()
	}
	return connected
}

// verifiable: an account the question can settle. Mail's status is the mail
// service's health, a cloud CLI profile is checked by its own refresh, and an
// uploaded spec's discovery never reaches the service, so none of those can be
// proven by it. An account refused for a scope it lacks answers "who am I"
// fine and would only flip back on its next real call.
func verifiable(m *Manager, r *record) bool {
	if r.Account.Status != "error" || !r.Account.Enabled || m.isPending(r.Account.ID) || r.CLI != nil || r.Account.Integration == "mail" {
		return false
	}
	if strings.Contains(r.Account.StatusReason, "missing_scope") {
		return false
	}
	if r.Account.AuthMethod == "mcp_oauth" {
		return true
	}
	d, ok := driverFor(r)
	return ok && !d.unverified
}
