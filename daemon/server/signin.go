package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/remote"
	"github.com/daoleno/mewla/daemon/usage"
)

// The phone signs this computer in to its Mewla account (for Friends, Agent
// Mail and the rest) with the same device code `mewla login` shows: it starts
// the sign-in here and asks every few seconds whether the person approved it.
//
// One approval must be enough. A single answer that does not come (a dropped
// connection, the account service restarting, a slow answer) leaves the
// sign-in waiting and the next ask carries on; only the service's own verdict
// (expired, declined, too many computers) ends it. A sign-in that finished
// stays answerable as done, and one this daemon does not remember (it
// restarted while the person was approving) is asked about by its id: the
// service only answers the computer that started it.
//
// A sign-in is the account alone (Friends, Agent Mail) unless the asker wants
// this computer reachable from anywhere (the Mac app's Pair a phone): then
// remote access turns on with it, and the relay connects from the saved config.
// The asker says so on every ask, so a daemon that restarted meanwhile still
// turns it on.

const (
	// signInAskTimeout bounds one ask of the service, under the phone's own
	// 15 s, so the phone hears "still waiting" rather than nothing. The
	// service's own call to the sign-in provider may take most of it.
	signInAskTimeout = 14 * time.Second
	// signInKeepDone is how long a finished sign-in still answers done.
	signInKeepDone = 10 * time.Minute
)

// computerSignIn is a Mewla sign-in the phone started on this computer.
type computerSignIn struct {
	serviceURL string
	caPEM      string
	client     *remote.Client
	// done is set once the computer is signed in; account is who it signed in as.
	done    time.Time
	account string
	// unreachable is set while the last ask did not reach the service.
	unreachable bool
	// remote turns remote access on once the person approves.
	remote bool
}

var computerSignIns = struct {
	sync.Mutex
	byID map[string]*computerSignIn
}{byID: map[string]*computerSignIn{}}

// signInFail writes a sign-in's failure as the phone reads it: a code with its
// own words in the app, never another feature's.
func signInFail(w http.ResponseWriter, status int, code string, err error) {
	writeFriendsJSON(w, status, map[string]any{"error": code, "message": err.Error()})
}

// signInVerdict sorts a failed ask of the service: an answer that ends the
// sign-in (with its status and code), or one to ask again (transient).
func signInVerdict(err error) (status int, code string, transient bool) {
	var service *remote.ServiceError
	var skew *remote.ClockSkewError
	switch {
	case errors.As(err, &skew):
		return http.StatusConflict, "clock_skew", false
	case errors.As(err, &service):
		switch {
		case service.Status == http.StatusGone:
			return http.StatusGone, "signin_expired", false
		case service.Status == http.StatusForbidden && service.Code == "quota":
			return http.StatusForbidden, "signin_quota", false
		case service.Status == http.StatusForbidden:
			return http.StatusForbidden, "signin_denied", false
		case service.Status == http.StatusConflict && service.Code == "taken":
			return http.StatusConflict, "signin_taken", false
		case service.Status == http.StatusConflict:
			return http.StatusConflict, "signin_conflict", false
		case service.Status == http.StatusNotFound:
			return http.StatusNotFound, "signin_unknown", false
		case service.Status == http.StatusTooManyRequests:
			return http.StatusTooManyRequests, "signin_busy", false
		case service.Status >= 500 || service.Status == http.StatusRequestTimeout:
			return http.StatusBadGateway, "signin_unreachable", true
		}
		return http.StatusBadGateway, "signin_failed", false
	case errors.Is(err, remote.ErrSignedOut):
		// The service refused the signature without a clock to blame.
		return http.StatusBadGateway, "signin_failed", false
	}
	// No answer: the network, a proxy, the service restarting, a timeout.
	return http.StatusBadGateway, "signin_unreachable", true
}

func (s *Server) signInStart(w http.ResponseWriter, ctx context.Context, stateDir string, remoteOn, addMethod bool) {
	serviceURL, caPEM := remote.ServiceURL(), ""
	current, signedIn, _ := remote.LoadAccount(stateDir)
	if signedIn {
		serviceURL, caPEM = current.ServiceURL, current.ServiceCAPEM
	}
	if addMethod && !signedIn {
		signInFail(w, http.StatusConflict, "signed_out", errors.New("this computer is not signed in"))
		return
	}
	identity, err := link.LoadOrCreateTransportIdentity(stateDir, nil)
	if err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", fmt.Errorf("initialize transport identity: %w", err))
		return
	}
	client, err := remote.NewClient(serviceURL, caPEM, s.auth)
	if err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", err)
		return
	}
	ask, cancel := context.WithTimeout(ctx, signInAskTimeout)
	defer cancel()
	var start remote.LoginStart
	if addMethod {
		// The route stays this computer's; only its account gains a method.
		start, err = client.StartLink(ask, identity.RouteID)
	} else {
		start, err = client.StartLogin(ask, "", identity.RouteID)
	}
	if err != nil {
		status, code, _ := signInVerdict(err)
		// The service answered and could not start one (its sign-in provider
		// is down): that is its word, not a lost answer. The app tries again
		// by itself only when no answer came, so it never spends the
		// service's sign-ins-per-hour on a refusal.
		var service *remote.ServiceError
		if errors.As(err, &service) && code == "signin_unreachable" {
			status, code = http.StatusBadGateway, "signin_unavailable"
		}
		logger.Warn("sign-in could not start", applog.Err(err))
		usage.Record(stateDir, "login_failed", map[string]string{"reason": remote.LoginFailureClass(err)})
		signInFail(w, status, code, fmt.Errorf("start sign-in: %w", err))
		return
	}
	if !addMethod {
		usage.Record(stateDir, "login_started", nil)
	}
	computerSignIns.Lock()
	computerSignIns.byID[start.LoginID] = &computerSignIn{serviceURL: serviceURL, caPEM: caPEM, client: client, remote: remoteOn}
	computerSignIns.Unlock()
	writeFriendsJSON(w, http.StatusOK, start)
}

// signInFor is the sign-in loginID names: the one started here, or (after a
// restart) one this daemon asks about with its own key.
func (s *Server) signInFor(stateDir, loginID string) (*computerSignIn, error) {
	computerSignIns.Lock()
	defer computerSignIns.Unlock()
	now := time.Now()
	for id, known := range computerSignIns.byID {
		if !known.done.IsZero() && now.Sub(known.done) > signInKeepDone {
			delete(computerSignIns.byID, id)
		}
	}
	if known, ok := computerSignIns.byID[loginID]; ok {
		return known, nil
	}
	if !linkproto.IsOpaqueID(loginID, 16) {
		return nil, nil
	}
	serviceURL, caPEM := remote.ServiceURL(), ""
	if current, ok, _ := remote.LoadAccount(stateDir); ok {
		serviceURL, caPEM = current.ServiceURL, current.ServiceCAPEM
	}
	client, err := remote.NewClient(serviceURL, caPEM, s.auth)
	if err != nil {
		return nil, err
	}
	known := &computerSignIn{serviceURL: serviceURL, caPEM: caPEM, client: client}
	computerSignIns.byID[loginID] = known
	return known, nil
}

func (s *Server) signInPoll(w http.ResponseWriter, ctx context.Context, stateDir, loginID string, remoteOn bool) {
	login, err := s.signInFor(stateDir, loginID)
	if err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", err)
		return
	}
	if login == nil {
		signInFail(w, http.StatusNotFound, "signin_unknown", errors.New("unknown sign-in"))
		return
	}
	computerSignIns.Lock()
	login.remote = login.remote || remoteOn
	done, account := !login.done.IsZero(), login.account
	computerSignIns.Unlock()
	if done {
		writeFriendsJSON(w, http.StatusOK, map[string]string{"status": "done", "account": account})
		return
	}
	// The phone may stop listening; what the service answers is still kept.
	ask, cancel := context.WithTimeout(context.WithoutCancel(ctx), signInAskTimeout)
	defer cancel()
	machine, err := login.client.PollLogin(ask, loginID)
	if errors.Is(err, remote.ErrLoginPending) {
		computerSignIns.Lock()
		login.unreachable = false
		computerSignIns.Unlock()
		writeFriendsJSON(w, http.StatusOK, map[string]string{"status": "pending"})
		return
	}
	if err != nil {
		status, code, transient := signInVerdict(err)
		if transient {
			computerSignIns.Lock()
			first := !login.unreachable
			login.unreachable = true
			computerSignIns.Unlock()
			if first {
				logger.Warn("no answer from the Mewla account service yet, still waiting", applog.Err(err))
			}
			writeFriendsJSON(w, http.StatusOK, map[string]any{"status": "pending", "unreachable": true})
			return
		}
		computerSignIns.Lock()
		delete(computerSignIns.byID, loginID)
		computerSignIns.Unlock()
		logger.Warn("sign-in ended", applog.Err(err))
		usage.Record(stateDir, "login_failed", map[string]string{"reason": remote.LoginFailureClass(err)})
		signInFail(w, status, code, err)
		return
	}
	// A computer that already has remote access keeps it; otherwise the
	// sign-in is the account alone unless the asker wanted it reachable.
	_, wasOn, _ := remote.LoadRemote(stateDir)
	computerSignIns.Lock()
	reachable := wasOn || login.remote
	computerSignIns.Unlock()
	if err := remote.SaveConfig(stateDir, remote.Config{ServiceURL: login.serviceURL, ServiceCAPEM: login.caPEM, RemoteAccess: reachable, Machine: machine}); err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", fmt.Errorf("save sign-in: %w", err))
		return
	}
	usage.Record(stateDir, "login_finished", nil)
	if reachable && !wasOn {
		logger.Info("signed in and remote access on", "account", machine.AccountLogin)
	}
	computerSignIns.Lock()
	login.done, login.account, login.unreachable = time.Now(), machine.AccountLogin, false
	computerSignIns.Unlock()
	writeFriendsJSON(w, http.StatusOK, map[string]string{"status": "done", "account": machine.AccountLogin})
}

// remoteOn makes a computer that is signed in for the account alone (Friends)
// reachable from anywhere too, with no new sign-in: the service confirms the
// sign-in still stands, then remote access is saved on and the relay connects.
// A computer that is not signed in answers signed_out: it signs in first.
func (s *Server) remoteOn(ctx context.Context, stateDir string) (int, string, error) {
	current, signedIn, err := remote.LoadAccount(stateDir)
	if err != nil {
		return http.StatusInternalServerError, "local_error", err
	}
	if !signedIn {
		return http.StatusConflict, "signed_out", errors.New("this computer is not signed in")
	}
	if current.RemoteAccess {
		return http.StatusOK, "", nil
	}
	client, err := remote.NewClient(current.ServiceURL, current.ServiceCAPEM, s.auth)
	if err != nil {
		return http.StatusInternalServerError, "local_error", err
	}
	ask, cancel := context.WithTimeout(ctx, signInAskTimeout)
	defer cancel()
	machine, err := client.Machine(ask)
	if errors.Is(err, remote.ErrSignedOut) {
		return http.StatusConflict, "signed_out", errors.New("this computer is no longer signed in")
	}
	if err != nil {
		status, code, _ := signInVerdict(err)
		return status, code, fmt.Errorf("reach the service: %w", err)
	}
	current.Machine, current.RemoteAccess = machine, true
	if err := remote.SaveConfig(stateDir, current); err != nil {
		return http.StatusInternalServerError, "local_error", fmt.Errorf("save remote access: %w", err)
	}
	logger.Info("remote access turned on", "account", machine.AccountLogin)
	return http.StatusOK, "", nil
}

// mewlaAccount is this computer's account as the app sees it. CanDelete says
// this computer can delete it when asked (mewla_account_delete).
type mewlaAccount struct {
	remote.Account
	CanDelete bool `json:"can_delete"`
}

// deleteMewlaAccount deletes this computer's Mewla account, the way
// `mewla logout -delete-account` does, and answers the Friends state after it.
func (s *Server) deleteMewlaAccount(w http.ResponseWriter, ctx context.Context, local *friends.Local) {
	_, err := local.DeleteMewlaAccount(ctx, s.releaseMail)
	switch {
	case errors.Is(err, remote.ErrSignedOut):
		signInFail(w, http.StatusConflict, "signed_out", errors.New("this computer is no longer signed in"))
	case err != nil:
		logger.Warn("could not delete the Mewla account", applog.Err(err))
		status, code, _ := signInVerdict(err)
		signInFail(w, status, code, err)
	default:
		logger.Info("Mewla account deleted from a paired app")
		s.writeFriendsStatus(w, ctx)
	}
}

// accountMethods answers this computer's account and its sign-in methods,
// after removing one when method is set. The account's owner is the only
// reader: the phone asks through its paired computer.
func (s *Server) accountMethods(w http.ResponseWriter, ctx context.Context, stateDir, method, subject string) {
	current, signedIn, err := remote.LoadAccount(stateDir)
	if err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", err)
		return
	}
	if !signedIn {
		signInFail(w, http.StatusConflict, "signed_out", errors.New("this computer is not signed in"))
		return
	}
	client, err := remote.NewClient(current.ServiceURL, current.ServiceCAPEM, s.auth)
	if err != nil {
		signInFail(w, http.StatusInternalServerError, "local_error", err)
		return
	}
	ask, cancel := context.WithTimeout(ctx, signInAskTimeout)
	defer cancel()
	var account remote.Account
	if method == "" {
		account, err = client.Account(ask)
	} else {
		account, err = client.RemoveMethod(ask, method, subject)
	}
	var service *remote.ServiceError
	switch {
	case errors.Is(err, remote.ErrSignedOut):
		signInFail(w, http.StatusConflict, "signed_out", errors.New("this computer is no longer signed in"))
	case errors.As(err, &service) && service.Code == "last_method":
		signInFail(w, http.StatusConflict, "last_method", errors.New("an account keeps at least one way to sign in"))
	case errors.As(err, &service) && service.Status == http.StatusNotFound:
		signInFail(w, http.StatusNotFound, "no_method", errors.New("that sign-in method is not on the account"))
	case err != nil:
		status, code, _ := signInVerdict(err)
		signInFail(w, status, code, err)
	default:
		if account.Methods == nil {
			account.Methods = []remote.AccountMethod{}
		}
		writeFriendsJSON(w, http.StatusOK, mewlaAccount{Account: account, CanDelete: true})
	}
}
