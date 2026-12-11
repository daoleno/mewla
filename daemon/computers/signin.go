package computers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/remote"
)

// A computer signed in to a Mewla account turns on remote access for a
// computer it is paired with, with no browser and no person on the device
// page (mewla computers login <computer>):
//
//  1. it asks that computer (methodSignIn, over their channel) to start a
//     sign-in at the same service; that computer answers with its pending
//     sign-in and its daemon key;
//  2. it checks the key is the paired computer's (its daemon id is the key's
//     fingerprint) and approves the sign-in at the service with its own
//     machine credential, for its own account;
//  3. that computer's own poll finishes the sign-in and turns remote access
//     on; the relay connects within seconds.
//
// Only a paired computer that allowed this one (methodSignIn is gated), only
// into the approver's own account (the service never moves a computer from
// another account), logged on both computers and the service, and the
// person's phone is told.

const (
	methodSignIn = "account.signin"
	// signInAskFor bounds how long the approver keeps asking a computer whose
	// link drops: asking again is safe, the computer answers its pending
	// sign-in rather than starting another.
	signInAskFor = 2 * time.Minute
	// signInConfirmFor is how long the approver waits to hear the computer
	// finished; after approval it finishes by itself.
	signInConfirmFor = 45 * time.Second
	// signInFinishMargin keeps polling a little past the code's expiry for a
	// late approval.
	signInFinishMargin = 30 * time.Second
)

// signInRetryWait is the pause between asks of a computer (a var for tests).
var signInRetryWait = 3 * time.Second

// SignInRequest is what the approver asks the computer to do.
type SignInRequest struct {
	ServiceURL   string `json:"service_url"`
	ServiceCAPEM string `json:"service_ca_pem,omitempty"`
	// Name is the word for the computer's address (empty: random words).
	Name string `json:"name,omitempty"`
	// Confirm only asks how it stands; it never starts a sign-in.
	Confirm bool `json:"confirm,omitempty"`
}

// SignInState is a computer's answer: signed in already, or a pending
// sign-in for the approver to approve.
type SignInState struct {
	// SignedIn: remote access is on, as AccountLogin at Address.
	SignedIn     bool   `json:"signed_in"`
	AccountLogin string `json:"account_login,omitempty"`
	Address      string `json:"address,omitempty"`
	// LoginID and DaemonPublicKey name the pending sign-in.
	LoginID         string `json:"login_id,omitempty"`
	DaemonPublicKey string `json:"daemon_public_key,omitempty"`
	ExpiresAtMS     int64  `json:"expires_at_ms,omitempty"`
}

// SignInResult is what mewla computers login reports.
type SignInResult struct {
	Computer string `json:"computer"`
	Account  string `json:"account"`
	Address  string `json:"address,omitempty"`
	// Already: it was signed in to this account before.
	Already bool `json:"already,omitempty"`
	// Finished: it said remote access is on; false means approved, and it
	// finishes by itself once its link answers.
	Finished bool `json:"finished"`
}

// pendingSignIn is this computer's sign-in started for another computer.
type pendingSignIn struct {
	serviceURL string
	state      SignInState
	err        error
}

type signIns struct {
	mu      sync.Mutex
	current *pendingSignIn
}

// serveSignIn starts (or answers) this computer's sign-in for the computer
// that asked. It is idempotent: while a sign-in is pending it answers that
// one, so an ask repeated over a dropping link never starts a second (the
// service limits sign-ins per address).
func (m *Manager) serveSignIn(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var req SignInRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	serviceURL := strings.TrimSuffix(strings.TrimSpace(req.ServiceURL), "/")
	if serviceURL == "" {
		return nil, errors.New("no service named")
	}
	stateDir := m.opts.Auth.StorageDir()
	current, signedIn, err := remote.LoadAccount(stateDir)
	if err != nil {
		return nil, err
	}
	if signedIn && current.ServiceURL != serviceURL {
		return nil, fmt.Errorf("this computer is signed in at another service (%s)", current.ServiceURL)
	}
	if signedIn && current.RemoteAccess {
		return SignInState{SignedIn: true, AccountLogin: current.Machine.AccountLogin, Address: current.URL()}, nil
	}
	if signedIn {
		// Signed in for the account alone (Friends): remote access is one
		// switch away, with no new sign-in.
		client, err := remote.NewClient(current.ServiceURL, current.ServiceCAPEM, m.opts.Auth)
		if err != nil {
			return nil, err
		}
		machine, err := client.Machine(context.WithoutCancel(m.signInCtx()))
		if err == nil {
			current.Machine, current.RemoteAccess = machine, true
			if err := remote.SaveConfig(stateDir, current); err != nil {
				return nil, err
			}
			logger.Info("remote access turned on, asked by another computer", applog.Computer(peer.Name), "account", machine.AccountLogin)
			return SignInState{SignedIn: true, AccountLogin: machine.AccountLogin, Address: current.URL()}, nil
		}
		if !errors.Is(err, remote.ErrSignedOut) {
			return nil, fmt.Errorf("reach the service: %w", err)
		}
	}

	m.signIn.mu.Lock()
	defer m.signIn.mu.Unlock()
	now := time.Now()
	if p := m.signIn.current; p != nil && p.serviceURL == serviceURL && p.err == nil && now.UnixMilli() < p.state.ExpiresAtMS {
		return p.state, nil
	}
	if req.Confirm {
		return SignInState{}, nil
	}
	identity, err := link.LoadOrCreateTransportIdentity(stateDir, nil)
	if err != nil {
		return nil, fmt.Errorf("initialize transport identity: %w", err)
	}
	client, err := remote.NewClient(serviceURL, req.ServiceCAPEM, m.opts.Auth)
	if err != nil {
		return nil, err
	}
	ask, cancel := context.WithTimeout(m.signInCtx(), 20*time.Second)
	defer cancel()
	start, err := client.StartLogin(ask, strings.TrimSpace(req.Name), identity.RouteID)
	if err != nil {
		return nil, fmt.Errorf("start sign-in: %w", err)
	}
	p := &pendingSignIn{serviceURL: serviceURL, state: SignInState{
		LoginID: start.LoginID, DaemonPublicKey: m.opts.Auth.PublicKeyHex(), ExpiresAtMS: start.ExpiresAtMS,
	}}
	m.signIn.current = p
	logger.Info("sign-in started for another computer to approve", applog.Computer(peer.Name), "login", shortLogin(start.LoginID))
	go m.finishSignIn(p, client, serviceURL, req.ServiceCAPEM, start, peer.Name)
	return p.state, nil
}

// finishSignIn polls the service until the sign-in is approved, then turns
// remote access on; the remote runtime connects to the relay from the saved
// config.
func (m *Manager) finishSignIn(p *pendingSignIn, client *remote.Client, serviceURL, caPEM string, start remote.LoginStart, approver string) {
	ctx := m.signInCtx()
	interval := time.Duration(start.IntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	deadline := time.UnixMilli(start.ExpiresAtMS).Add(signInFinishMargin)
	end := func(err error) {
		m.signIn.mu.Lock()
		p.err = err
		if m.signIn.current == p {
			m.signIn.current = nil
		}
		m.signIn.mu.Unlock()
	}
	for {
		select {
		case <-ctx.Done():
			end(ctx.Err())
			return
		case <-time.After(interval):
		}
		ask, cancel := context.WithTimeout(ctx, 20*time.Second)
		machine, err := client.PollLogin(ask, start.LoginID)
		cancel()
		var service *remote.ServiceError
		switch {
		case err == nil:
		case errors.Is(err, remote.ErrLoginPending), !errors.As(err, &service):
			// Still waiting, or no answer (the network): ask again.
			if time.Now().After(deadline) {
				logger.Info("sign-in for another computer ended unapproved", applog.Computer(approver), "login", shortLogin(start.LoginID))
				end(errors.New("the sign-in expired"))
				return
			}
			continue
		default:
			logger.Warn("sign-in for another computer ended", applog.Computer(approver), "login", shortLogin(start.LoginID), applog.Err(err))
			end(err)
			return
		}
		config := remote.Config{ServiceURL: serviceURL, ServiceCAPEM: caPEM, RemoteAccess: true, Machine: machine}
		if err := remote.SaveConfig(m.opts.Auth.StorageDir(), config); err != nil {
			logger.Warn("sign-in approved but could not be saved", applog.Err(err))
			end(err)
			return
		}
		logger.Info("signed in and remote access on, approved by another computer",
			applog.Computer(approver), "account", machine.AccountLogin, "address", config.URL())
		end(nil)
		return
	}
}

func (m *Manager) signInCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runCtx != nil {
		return m.runCtx
	}
	return context.Background()
}

// SignInComputer signs the paired computer in to this computer's account and
// turns its remote access on (mewla computers login).
func (m *Manager) SignInComputer(ctx context.Context, computer, name string) (SignInResult, error) {
	stateDir := m.opts.Auth.StorageDir()
	own, ok, err := remote.LoadAccount(stateDir)
	if err != nil {
		return SignInResult{}, err
	}
	if !ok || own.Machine.AccountLogin == "" {
		return SignInResult{}, errors.New("this computer is not signed in to a Mewla account; sign it in first (mewla login)")
	}
	m.mu.Lock()
	key, view, err := m.resolveLocked(computer)
	m.mu.Unlock()
	if err != nil {
		return SignInResult{}, err
	}
	result := SignInResult{Computer: view.Name, Account: own.Machine.AccountLogin}
	ask := SignInRequest{ServiceURL: own.ServiceURL, ServiceCAPEM: own.ServiceCAPEM, Name: name}

	state, err := m.askSignIn(ctx, key, ask, signInAskFor)
	if err != nil {
		return SignInResult{}, err
	}
	if state.SignedIn {
		if state.AccountLogin != own.Machine.AccountLogin {
			return SignInResult{}, fmt.Errorf("%s is signed in to another account (%s); sign it out there first (mewla logout)", view.Name, state.AccountLogin)
		}
		result.Already, result.Finished, result.Address = true, true, state.Address
		return result, nil
	}
	if !keyIsComputer(state.DaemonPublicKey, view.DaemonID) {
		logger.Warn("a computer answered a sign-in with a key that is not its own; not approved", applog.Computer(view.Name))
		return SignInResult{}, fmt.Errorf("%s answered with a key that is not the one it paired with; nothing was approved", view.Name)
	}
	client, err := remote.NewClient(own.ServiceURL, own.ServiceCAPEM, m.opts.Auth)
	if err != nil {
		return SignInResult{}, err
	}
	approval, err := approveWithRetry(ctx, client, state)
	if err != nil {
		logger.Warn("could not approve a computer's sign-in", applog.Computer(view.Name), applog.Err(err))
		return SignInResult{}, fmt.Errorf("approve %s's sign-in: %w", view.Name, err)
	}
	result.Address = "https://" + approval.Hostname
	logger.Info("approved a paired computer's sign-in for this account",
		applog.Computer(view.Name), "account", approval.AccountLogin, "address", result.Address, "login", shortLogin(state.LoginID))
	if m.opts.Notify != nil {
		m.opts.Notify(
			view.Name+" joined your Mewla account",
			fmt.Sprintf("%s signed it in to %s and turned its remote access on: %s", m.name(), approval.AccountLogin, approval.Hostname),
		)
	}
	// It finishes by itself; hearing it say so is a courtesy the link may
	// not allow.
	confirm := ask
	confirm.Confirm = true
	for deadline := time.Now().Add(signInConfirmFor); time.Now().Before(deadline); {
		if !sleepCtx(ctx, signInRetryWait) {
			break
		}
		if state, err := m.askSignIn(ctx, key, confirm, time.Until(deadline)); err == nil && state.SignedIn {
			result.Finished = true
			if state.Address != "" {
				result.Address = state.Address
			}
			break
		}
	}
	return result, nil
}

// askSignIn asks the computer until it answers or within runs out; a link
// that drops is asked again, which the computer answers with the same
// pending sign-in.
func (m *Manager) askSignIn(ctx context.Context, key string, ask SignInRequest, within time.Duration) (SignInState, error) {
	deadline := time.Now().Add(within)
	for {
		var state SignInState
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.Call(call, key, methodSignIn, ask, &state)
		cancel()
		if err == nil {
			return state, nil
		}
		if !IsOffline(err) && !errors.Is(err, context.DeadlineExceeded) || time.Now().After(deadline) {
			return SignInState{}, err
		}
		if !sleepCtx(ctx, signInRetryWait) {
			return SignInState{}, ctx.Err()
		}
	}
}

// approveWithRetry approves at the service, asking again when no answer
// came: the service answers a repeat for the same account the same way.
func approveWithRetry(ctx context.Context, client *remote.Client, state SignInState) (remote.LoginApproval, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		ask, cancel := context.WithTimeout(ctx, 20*time.Second)
		approval, err := client.ApproveLogin(ask, state.LoginID, state.DaemonPublicKey)
		cancel()
		if err == nil {
			return approval, nil
		}
		lastErr = err
		var service *remote.ServiceError
		if errors.As(err, &service) && service.Status < 500 {
			return remote.LoginApproval{}, err
		}
		if !sleepCtx(ctx, signInRetryWait) {
			break
		}
	}
	return remote.LoginApproval{}, lastErr
}

// keyIsComputer says whether publicKeyHex is the key of the computer with
// daemonID (the fingerprint pinned when they paired).
func keyIsComputer(publicKeyHex, daemonID string) bool {
	raw, err := hex.DecodeString(strings.TrimSpace(publicKeyHex))
	if err != nil || len(raw) == 0 || strings.TrimSpace(daemonID) == "" {
		return false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]) == strings.ToLower(strings.TrimSpace(daemonID))
}

// shortLogin is enough of a sign-in's id to match log lines, not to use it.
func shortLogin(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
