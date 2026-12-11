package account

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/daoleno/mewla/daemon/linkproto"
)

// approvalsPerHour bounds the sign-ins one machine approves for others.
const approvalsPerHour = 10

// LoginApproveRequest is the body of POST /v1/login/approve: a computer
// signed in to an account approves the pending sign-in of a computer it is
// paired with, so no person has to open the device-code page. DaemonPublicKey
// is the key of the computer being signed in, as the approver knows it from
// pairing; the login must have been started by that key.
type LoginApproveRequest struct {
	LoginID         string `json:"login_id"`
	DaemonPublicKey string `json:"daemon_public_key"`
}

// LoginApproveResponse says which machine the approved computer became.
type LoginApproveResponse struct {
	Status       string `json:"status"`
	MachineName  string `json:"machine_name"`
	Hostname     string `json:"hostname"`
	AccountLogin string `json:"account_login"`
}

// handleLoginApprove completes a pending login into the approver's own
// account. The approver must be a signed-in machine of an enabled account and
// must name the key that started the login; the login id itself is known only
// to the computer that started it (and to the approver it told over their
// paired channel). It never moves a computer from another account, never
// creates an account, and a repeat after a lost answer answers again.
func (s *Service) handleLoginApprove(w http.ResponseWriter, r *http.Request) {
	var request LoginApproveRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	loginID := strings.ToLower(strings.TrimSpace(request.LoginID))
	target := strings.ToLower(strings.TrimSpace(request.DaemonPublicKey))
	if !linkproto.IsOpaqueID(loginID, 16) {
		writeError(w, http.StatusBadRequest, "invalid login_id")
		return
	}
	if target == "" {
		writeError(w, http.StatusBadRequest, "invalid daemon_public_key")
		return
	}
	key := daemonKey(r)
	if target == key {
		writeError(w, http.StatusBadRequest, "a computer cannot approve its own sign-in")
		return
	}
	approver, account, err := s.config.Store.machineForKey(r.Context(), key)
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusForbidden, "this computer is not signed in")
		return
	}
	if err != nil {
		s.internalError(w, "load machine", err)
		return
	}
	if account.Disabled {
		writeError(w, http.StatusForbidden, "denied")
		return
	}
	if !s.approvals.Allow("machine:"+approver.ID, s.now()) {
		writeError(w, http.StatusTooManyRequests, "too many approvals from this computer; try again later")
		return
	}
	login, err := s.config.Store.getLogin(r.Context(), loginID)
	if errors.Is(err, errNotFound) || (err == nil && login.DaemonPublicKey != target) {
		writeError(w, http.StatusNotFound, "unknown login")
		return
	}
	if err != nil {
		s.internalError(w, "load login", err)
		return
	}
	now := s.now()
	if login.Status == loginPending && now.UnixMilli() >= login.ExpiresAtMS {
		_ = s.config.Store.finishLogin(r.Context(), login.ID, loginExpired)
	}
	machine, account, login, created, err := s.config.Store.approveLogin(r.Context(), approveLoginParams{
		LoginID:     loginID,
		AccountID:   account.ID,
		MaxMachines: s.config.MaxMachinesPerAccount,
		NowMS:       now.UnixMilli(),
		NewID:       func() (string, error) { return randomHex(16) },
		NewLabel:    newLabel,
	})
	refused := func(status int, reason, message string) {
		logger.Info("login approval refused",
			slog.String("login", shortID(loginID)),
			slog.String("approver", approver.ID),
			slog.String("reason", reason),
		)
		writeError(w, status, message)
	}
	switch {
	case errors.Is(err, errDisabled):
		refused(http.StatusForbidden, "disabled", "denied")
		return
	case errors.Is(err, errQuota):
		refused(http.StatusForbidden, "quota", "quota")
		return
	case errors.Is(err, errRouteConflict):
		refused(http.StatusConflict, "route-conflict", "route is bound to another machine")
		return
	case errors.Is(err, errOtherAccount):
		refused(http.StatusConflict, "other-account", errOtherAccount.Error())
		return
	case errors.Is(err, errNotPending):
		switch login.Status {
		case loginExpired, loginPending:
			refused(http.StatusGone, "expired", "expired")
		case loginComplete:
			refused(http.StatusConflict, "other-account", "that sign-in finished for another account")
		default:
			refused(http.StatusConflict, "ended-"+login.Status, "that sign-in already ended: "+login.Status)
		}
		return
	case err != nil:
		s.internalError(w, "approve login", err)
		return
	}
	logger.Info("login approved by a signed-in machine",
		slog.String("login", shortID(loginID)),
		slog.String("account", account.ID),
		slog.String("approver", approver.ID),
		slog.String("machine", machine.ID),
		slog.String("label", machine.Label),
		slog.Bool("created", created),
	)
	writeJSON(w, http.StatusOK, LoginApproveResponse{
		Status:       loginComplete,
		MachineName:  machine.Name,
		Hostname:     s.hostname(machine.Label),
		AccountLogin: account.Login,
	})
}

// shortID is enough of a secret id to match log lines, not to use it.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
