package account

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/reqsign"
)

func (h *harness) approveBy(approver, target *auth.Manager, loginID string) (int, LoginApproveResponse, []byte) {
	h.t.Helper()
	status, raw := h.call(approver, http.MethodPost, "/v1/login/approve", LoginApproveRequest{
		LoginID: loginID, DaemonPublicKey: target.PublicKeyHex(),
	})
	var response LoginApproveResponse
	_ = json.Unmarshal(raw, &response)
	return status, response, raw
}

// A signed-in computer approves a paired computer's sign-in: no device page,
// no person. The new computer lands in the approver's account and its own
// poll finishes the sign-in; a repeat after a lost answer answers the same.
func TestASignedInComputerApprovesAnotherComputersSignIn(t *testing.T) {
	h := newHarness(t, nil)
	approver := newDaemon(t)
	signedIn := h.loginAs(approver, "alice")

	target := newDaemon(t)
	start := h.startLogin(target, "mini", newRouteID(t))
	status, approved, raw := h.approveBy(approver, target, start.LoginID)
	if status != http.StatusOK || approved.Status != "complete" || approved.AccountLogin != "alice" || approved.Hostname == "" {
		t.Fatalf("approve = %d %s", status, raw)
	}
	h.clock.Advance(3 * time.Second)
	status, polled, raw := h.poll(target, start.LoginID)
	if status != http.StatusOK || polled.Machine == nil {
		t.Fatalf("poll after approval = %d %s", status, raw)
	}
	if polled.Machine.AccountID != signedIn.AccountID || polled.Machine.Hostname != approved.Hostname {
		t.Fatalf("approved machine = %+v, want account %s host %s", polled.Machine, signedIn.AccountID, approved.Hostname)
	}
	if status, again, raw := h.approveBy(approver, target, start.LoginID); status != http.StatusOK || again.Hostname != approved.Hostname {
		t.Fatalf("repeat approve = %d %s, want the same answer", status, raw)
	}
	if status, _ := h.call(target, http.MethodGet, "/v1/machine", nil); status != http.StatusOK {
		t.Fatalf("approved computer GET /v1/machine = %d", status)
	}
}

func TestLoginApprovalIsLimitedToItsOwnScope(t *testing.T) {
	h := newHarness(t, nil)
	approver := newDaemon(t)
	h.loginAs(approver, "alice")

	t.Run("the approver must be signed in", func(t *testing.T) {
		stranger := newDaemon(t)
		target := newDaemon(t)
		start := h.startLogin(target, "mini", newRouteID(t))
		if status, _, raw := h.approveBy(stranger, target, start.LoginID); status != http.StatusForbidden {
			t.Fatalf("approve by a signed-out computer = %d %s, want 403", status, raw)
		}
	})
	t.Run("the login must be the named computer's", func(t *testing.T) {
		target := newDaemon(t)
		other := newDaemon(t)
		start := h.startLogin(target, "mini", newRouteID(t))
		if status, _, raw := h.approveBy(approver, other, start.LoginID); status != http.StatusNotFound {
			t.Fatalf("approve naming another key = %d %s, want 404", status, raw)
		}
	})
	t.Run("never its own sign-in", func(t *testing.T) {
		start := h.startLogin(approver, "self", newRouteID(t))
		if status, _, raw := h.approveBy(approver, approver, start.LoginID); status != http.StatusBadRequest {
			t.Fatalf("self approve = %d %s, want 400", status, raw)
		}
	})
	t.Run("never moves a computer from another account", func(t *testing.T) {
		target := newDaemon(t)
		route := newRouteID(t)
		h.loginUser(target, "mini", route, "bob")
		start := h.startLogin(target, "mini", route)
		if status, _, raw := h.approveBy(approver, target, start.LoginID); status != http.StatusConflict {
			t.Fatalf("approve a computer of another account = %d %s, want 409", status, raw)
		}
		h.clock.Advance(3 * time.Second)
		if status, polled, raw := h.poll(target, start.LoginID); status == http.StatusOK && polled.Machine != nil && polled.Machine.AccountLogin == "alice" {
			t.Fatalf("refused approval still moved the computer: %s", raw)
		}
	})
	t.Run("an expired sign-in stays expired", func(t *testing.T) {
		target := newDaemon(t)
		start := h.startLogin(target, "mini", newRouteID(t))
		h.clock.Advance(time.UnixMilli(start.ExpiresAtMS).Sub(h.clock.Now()) + time.Second)
		if status, _, raw := h.approveBy(approver, target, start.LoginID); status != http.StatusGone {
			t.Fatalf("approve an expired sign-in = %d %s, want 410", status, raw)
		}
	})
	t.Run("a disabled account approves nothing", func(t *testing.T) {
		banned := newDaemon(t)
		machine := h.loginAs(banned, "mallory")
		if err := h.store.SetAccountDisabled(context.Background(), machine.AccountID, true); err != nil {
			t.Fatal(err)
		}
		target := newDaemon(t)
		start := h.startLogin(target, "mini", newRouteID(t))
		if status, _, raw := h.approveBy(banned, target, start.LoginID); status != http.StatusForbidden {
			t.Fatalf("approve by a disabled account = %d %s, want 403", status, raw)
		}
	})
}

func TestLoginApprovalsAreLimitedPerApprover(t *testing.T) {
	h := newHarness(t, func(config *Config) { config.MaxMachinesPerAccount = 50 })
	// Only the approvals' limit is under test here.
	h.service.loginStarts = reqsign.RateLimiter{Limit: 100, Window: time.Hour}
	approver := newDaemon(t)
	h.loginAs(approver, "alice")
	for i := 0; i <= approvalsPerHour; i++ {
		target := newDaemon(t)
		h.clock.Advance(time.Minute)
		start := h.startLogin(target, "", newRouteID(t))
		status, _, raw := h.approveBy(approver, target, start.LoginID)
		if i < approvalsPerHour && status != http.StatusOK {
			t.Fatalf("approval %d = %d %s", i, status, raw)
		}
		if i == approvalsPerHour && status != http.StatusTooManyRequests {
			t.Fatalf("approval past the hourly limit = %d %s, want 429", status, raw)
		}
	}
}
