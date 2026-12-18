// Package account implements Mewla's hosted remote access account service:
// daemons sign in through a device-flow identity provider, receive one
// machine (hostname label + route) per daemon key, fetch short-lived route
// grants for the relay and publish ACME DNS-01 TXT records for their own
// hostname.
//
// Operators ban an account with
//
//	UPDATE accounts SET disabled = 1 WHERE id = '<account id>';
//
// The ban takes effect within the route grant TTL: the daemon can no longer
// fetch a grant and the relay drops its route when the current grant expires.
package account

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/account/dns"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/reqsign"
)

const (
	defaultGrantTTL       = time.Hour
	defaultMaxMachines    = 10
	defaultACMEOpsPerHour = 20
	renamesPerDay         = 3
	// loginStartsPerIPHour bounds sign-in attempts from one client address
	// (IPv4 address or IPv6 /64), counted before the signature is checked.
	loginStartsPerIPHour  = 10
	relayReportsPerHour   = 60
	maxPendingLoginsByKey = 5
	maxMachineNameLength  = 64
	maxLabelPrefixLength  = 20
	staleLoginRetention   = time.Hour
	acmeChallengePrefix   = "_acme-challenge."
	acmeValueLength       = 43
	identityCallTimeout   = 20 * time.Second
	// txtVisibleTimeout stays under the daemon's 30-second request timeout.
	txtVisibleTimeout = 20 * time.Second
)

// FeatureRelayDNS is what a daemon that reports its relay (PUT
// /v1/machine/relay) says in the X-Mewla-Features header of its requests.
const FeatureRelayDNS = "relay-dns"

// featuresHeader carries a daemon's comma-separated capabilities. It is a hint
// about what the daemon can do, not a credential: claiming one only lets a
// computer see more relays than it would otherwise.
const featuresHeader = "X-Mewla-Features"

// Relay is one relay advertised to machines. The first relay is the default:
// every computer sees it, and the wildcard DNS record points at it.
type Relay struct {
	Name              string
	ControlAddress    string
	ControlServerName string
	ControlCAPEM      string
	// ClientDomain, when set, is the parent domain of this relay's client
	// hostnames (pairing aliases and the addresses new phones store); a
	// wildcard record under it points at this relay. Empty uses the
	// service's client domain.
	ClientDomain string
	// IP is the relay's public IPv4 address. A computer connected to a relay
	// other than the first gets an A record for its own hostname pointing
	// here, so browsers and phones paired earlier follow it. Required for any
	// relay but the first.
	IP string
	// Feature, when set, limits the relay to daemons that declare it.
	Feature string
}

// Config configures a Service.
type Config struct {
	Store    *Store
	Identity IdentityProvider
	DNS      dns.Provider
	GrantKey ed25519.PrivateKey
	GrantTTL time.Duration
	// ClientDomain is the parent domain of machine hostnames.
	ClientDomain string
	ClientPort   int
	Relays       []Relay
	// ACMEDirectoryURL and ACMECAPEM are advertised to daemons.
	ACMEDirectoryURL string
	ACMECAPEM        string
	// MaxMachinesPerAccount defaults to 10.
	MaxMachinesPerAccount int
	// ACMEOpsPerHour limits TXT set and clear calls per machine; default 20 each.
	ACMEOpsPerHour int
	// WaitTXT, when set, runs after a TXT record is set and returns once the
	// zone's nameservers serve it, so the daemon does not ask the CA to
	// validate too early. It is bounded by txtVisibleTimeout.
	WaitTXT func(ctx context.Context, fqdn, value string) error
	// DeviceHandler, when set, is served at /device/dev (the fake provider).
	DeviceHandler http.Handler
	// PublicURL is the service's own address: the sign-in page is at
	// PublicURL/device and Google and Apple return to PublicURL/<method>/callback.
	PublicURL string
	// DeviceVerificationURI is where the page sends a person who picks the
	// device provider: GitHub's device page by default.
	DeviceVerificationURI string
	// Google and Apple, when set, are offered on the sign-in page.
	Google *WebProvider
	Apple  *WebProvider
	// Mailer, when set, offers sign-in by an emailed code.
	Mailer Mailer
	Now    func() time.Time
}

// Service serves the account HTTP API.
type Service struct {
	config   Config
	verifier *reqsign.Verifier
	acme     reqsign.RateLimiter
	// renames limits address changes per account: every new label costs a
	// certificate from the domain's shared weekly issuance budget.
	renames reqsign.RateLimiter
	// loginStarts limits sign-in attempts per client address.
	loginStarts reqsign.RateLimiter
	// relayReports limits relay reports (and with them DNS writes) per machine.
	relayReports reqsign.RateLimiter
	// approvals limits the sign-ins one machine approves (approve.go).
	approvals reqsign.RateLimiter
	// pageLookups limits codes looked up on the sign-in page per client
	// address; emailSendsByIP and emailSendsByAddress limit sign-in codes sent.
	pageLookups         reqsign.RateLimiter
	emailSendsByIP      reqsign.RateLimiter
	emailSendsByAddress reqsign.RateLimiter
}

// MachineInfo is the daemon's view of its machine.
type MachineInfo struct {
	MachineID        string      `json:"machine_id"`
	AccountID        string      `json:"account_id"`
	AccountLogin     string      `json:"account_login"`
	Provider         string      `json:"provider"`
	Hostname         string      `json:"hostname"`
	Label            string      `json:"label"`
	RouteID          string      `json:"route_id"`
	Grant            string      `json:"grant"`
	GrantExpiresAtMS int64       `json:"grant_expires_at_ms"`
	Relays           []RelayInfo `json:"relays"`
	ACME             ACMEInfo    `json:"acme"`
}

// RelayInfo is one relay entry of MachineInfo.
type RelayInfo struct {
	Name              string `json:"name"`
	ControlAddress    string `json:"control_address"`
	ControlServerName string `json:"control_server_name"`
	ControlCAPEM      string `json:"control_ca_pem"`
	ClientDomain      string `json:"client_domain"`
	ClientPort        int    `json:"client_port"`
}

// ACMEInfo tells the daemon which ACME directory to use.
type ACMEInfo struct {
	DirectoryURL string `json:"directory_url"`
	CAPEM        string `json:"ca_pem"`
}

// LoginStartRequest is the body of POST /v1/login/start. Link, from a
// signed-in computer, adds the method the person signs in with to its
// account instead of signing in.
type LoginStartRequest struct {
	MachineName string `json:"machine_name"`
	RouteID     string `json:"route_id"`
	Link        bool   `json:"link,omitempty"`
}

// LoginStartResponse is the answer to POST /v1/login/start.
type LoginStartResponse struct {
	LoginID                 string `json:"login_id"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	IntervalSeconds         int64  `json:"interval_seconds"`
	ExpiresAtMS             int64  `json:"expires_at_ms"`
	// Methods are the sign-in methods the page offers, in its order: an app
	// shows them as buttons that open VerificationURIComplete&method=<one>.
	Methods []string `json:"methods,omitempty"`
}

// LoginPollRequest is the body of POST /v1/login/poll.
type LoginPollRequest struct {
	LoginID string `json:"login_id"`
}

// LoginPollResponse is the answer to POST /v1/login/poll.
type LoginPollResponse struct {
	Status  string       `json:"status"`
	Machine *MachineInfo `json:"machine,omitempty"`
}

// ACMEChallengeRequest is the body of PUT/DELETE /v1/machine/acme-challenge.
type ACMEChallengeRequest struct {
	FQDN  string `json:"fqdn"`
	Value string `json:"value"`
}

// New validates config and returns a Service.
func New(config Config) (*Service, error) {
	if config.Store == nil {
		return nil, errors.New("account store is required")
	}
	if config.Identity == nil {
		return nil, errors.New("identity provider is required")
	}
	if config.DNS == nil {
		return nil, errors.New("DNS provider is required")
	}
	if len(config.GrantKey) != ed25519.PrivateKeySize {
		return nil, errors.New("grant key is required")
	}
	config.ClientDomain = strings.Trim(strings.ToLower(strings.TrimSpace(config.ClientDomain)), ".")
	if config.ClientDomain == "" {
		return nil, errors.New("client domain is required")
	}
	if config.ClientPort == 0 {
		config.ClientPort = 443
	}
	if config.ClientPort < 1 || config.ClientPort > 65535 {
		return nil, errors.New("client port is invalid")
	}
	if len(config.Relays) == 0 {
		return nil, errors.New("at least one relay is required")
	}
	relays := make([]Relay, 0, len(config.Relays))
	names := map[string]bool{}
	for i, relay := range config.Relays {
		relay.Name = strings.ToLower(strings.TrimSpace(relay.Name))
		relay.ClientDomain = strings.Trim(strings.ToLower(strings.TrimSpace(relay.ClientDomain)), ".")
		relay.Feature = strings.TrimSpace(relay.Feature)
		switch {
		case relay.Name == "" || names[relay.Name]:
			return nil, fmt.Errorf("relay name %q is empty or repeated", relay.Name)
		case i == 0 && relay.Feature != "":
			return nil, errors.New("the first relay is the default and cannot be limited to a feature")
		case i > 0 && relay.Feature == "":
			return nil, fmt.Errorf("relay %s: a relay after the first needs a feature, or daemons that cannot report their relay would register on it and become unreachable", relay.Name)
		case i > 0 && net.ParseIP(relay.IP).To4() == nil:
			return nil, fmt.Errorf("relay %s needs its public IPv4 address", relay.Name)
		case i == 0 && relay.IP != "" && net.ParseIP(relay.IP).To4() == nil:
			return nil, fmt.Errorf("relay %s has an invalid IPv4 address", relay.Name)
		}
		names[relay.Name] = true
		relays = append(relays, relay)
	}
	config.Relays = relays
	if config.GrantTTL <= 0 {
		config.GrantTTL = defaultGrantTTL
	}
	if config.MaxMachinesPerAccount <= 0 {
		config.MaxMachinesPerAccount = defaultMaxMachines
	}
	if config.ACMEOpsPerHour <= 0 {
		config.ACMEOpsPerHour = defaultACMEOpsPerHour
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	service := &Service{config: config, verifier: newVerifier(config.Now)}
	service.acme = reqsign.RateLimiter{Limit: config.ACMEOpsPerHour, Window: time.Hour}
	service.renames = reqsign.RateLimiter{Limit: renamesPerDay, Window: 24 * time.Hour}
	service.loginStarts = reqsign.RateLimiter{Limit: loginStartsPerIPHour, Window: time.Hour}
	service.relayReports = reqsign.RateLimiter{Limit: relayReportsPerHour, Window: time.Hour}
	service.approvals = reqsign.RateLimiter{Limit: approvalsPerHour, Window: time.Hour}
	service.pageLookups = reqsign.RateLimiter{Limit: pageLookupsPerIPHour, Window: time.Hour}
	service.emailSendsByIP = reqsign.RateLimiter{Limit: emailSendsPerIPHour, Window: time.Hour}
	service.emailSendsByAddress = reqsign.RateLimiter{Limit: emailSendsPerHour, Window: time.Hour}
	config.PublicURL = strings.TrimRight(strings.TrimSpace(config.PublicURL), "/")
	service.config.PublicURL = config.PublicURL
	if (config.Google != nil || config.Apple != nil || config.Mailer != nil) && config.PublicURL == "" {
		return nil, errors.New("sign-in with Google, Apple or email needs the public URL")
	}
	return service, nil
}

// Handler returns the HTTP API.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("POST /v1/login/start", s.limitLoginStarts(s.requireSignature(s.handleLoginStart)))
	mux.HandleFunc("POST /v1/login/poll", s.requireSignature(s.handleLoginPoll))
	mux.HandleFunc("POST /v1/login/approve", s.requireSignature(s.handleLoginApprove))
	mux.HandleFunc("GET /v1/machine", s.requireSignature(s.handleGetMachine))
	mux.HandleFunc("DELETE /v1/machine", s.requireSignature(s.handleDeleteMachine))
	mux.HandleFunc("DELETE /v1/account", s.requireSignature(s.handleDeleteAccount))
	mux.HandleFunc("PUT /v1/machine/name", s.requireSignature(s.handleRenameMachine))
	mux.HandleFunc("PUT /v1/machine/relay", s.requireSignature(s.handleMachineRelay))
	mux.HandleFunc("PUT /v1/machine/acme-challenge", s.requireSignature(s.handleACMEChallenge))
	mux.HandleFunc("DELETE /v1/machine/acme-challenge", s.requireSignature(s.handleACMEChallenge))
	mux.HandleFunc("POST /v1/login/email", s.requireSignature(s.handleLoginEmail))
	mux.HandleFunc("POST /v1/login/code", s.requireSignature(s.handleLoginCode))
	mux.HandleFunc("GET /v1/account", s.requireSignature(s.handleGetAccount))
	mux.HandleFunc("DELETE /v1/account/method", s.requireSignature(s.handleRemoveMethod))
	mux.HandleFunc("GET /device", s.handleDevicePage)
	mux.HandleFunc("GET /signin", s.handleEnterPage)
	mux.HandleFunc("POST /device", s.handleDeviceForm)
	for _, provider := range []*WebProvider{s.config.Google, s.config.Apple} {
		if provider != nil {
			mux.HandleFunc(provider.Callback(), s.handleWebCallback(provider))
		}
	}
	if s.config.DeviceHandler != nil {
		mux.Handle("/device/dev", s.config.DeviceHandler)
	}
	return mux
}

// limitLoginStarts counts every attempt from a client address, signed or
// not. Behind the relay, the address comes from its PROXY header.
func (s *Service) limitLoginStarts(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.loginStarts.Allow("ip:"+clientaddr.Key(clientaddr.IP(r)), s.now()) {
			writeError(w, http.StatusTooManyRequests, "too many sign-ins from this address; try again later")
			return
		}
		next(w, r)
	}
}

func (s *Service) handleLoginStart(w http.ResponseWriter, r *http.Request) {
	var request LoginStartRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	routeID := strings.ToLower(strings.TrimSpace(request.RouteID))
	if !linkproto.IsOpaqueID(routeID, 16) {
		writeError(w, http.StatusBadRequest, "invalid route_id")
		return
	}
	name, ok := cleanMachineName(request.MachineName)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid machine_name")
		return
	}
	key := daemonKey(r)
	owner, err := s.config.Store.routeOwner(r.Context(), routeID)
	if err != nil {
		s.internalError(w, "route lookup", err)
		return
	}
	if owner != "" && owner != key {
		writeError(w, http.StatusConflict, "route is bound to another machine")
		return
	}

	linkAccount := ""
	if request.Link {
		_, account, err := s.config.Store.machineForKey(r.Context(), key)
		switch {
		case errors.Is(err, errNotFound):
			writeError(w, http.StatusConflict, "this computer is not signed in")
			return
		case err != nil:
			s.internalError(w, "load machine", err)
			return
		case account.Disabled:
			writeError(w, http.StatusForbidden, "denied")
			return
		}
		linkAccount = account.ID
	}

	ctx, cancel := context.WithTimeout(r.Context(), identityCallTimeout)
	defer cancel()
	device, err := s.config.Identity.StartDevice(ctx)
	if err != nil {
		logger.Warn("login start failed", applog.Err(err), slog.String("provider", s.config.Identity.Name()))
		if len(s.startMethods(false)) == 0 {
			writeError(w, http.StatusBadGateway, "identity provider unavailable")
			return
		}
		// The page still has its other methods: a code of Mewla's own.
		code, codeErr := fakeUserCode()
		if codeErr != nil {
			s.internalError(w, "user code", codeErr)
			return
		}
		device = DeviceStart{UserCode: code, Interval: pendingCodeInterval, ExpiresAt: s.now().Add(pendingCodeTTL)}
	}
	loginID, err := randomHex(16)
	if err != nil {
		s.internalError(w, "login id", err)
		return
	}
	now := s.now()
	interval := device.Interval
	if interval < time.Second {
		interval = time.Second
	}
	created, err := s.config.Store.createLogin(r.Context(), loginRecord{
		ID:              loginID,
		DaemonPublicKey: key,
		MachineName:     name,
		RouteID:         routeID,
		Provider:        s.config.Identity.Name(),
		ProviderHandle:  device.Handle,
		IntervalMS:      interval.Milliseconds(),
		NextPollAtMS:    now.Add(interval).UnixMilli(),
		ExpiresAtMS:     device.ExpiresAt.UnixMilli(),
		UserCode:        normalizeUserCode(device.UserCode),
		LinkAccountID:   linkAccount,
	}, now.UnixMilli(), maxPendingLoginsByKey)
	if err != nil {
		s.internalError(w, "create login", err)
		return
	}
	if !created {
		writeError(w, http.StatusTooManyRequests, "too many pending logins")
		return
	}
	logger.Info("login started",
		slog.String("login", loginID),
		slog.String("provider", s.config.Identity.Name()),
		slog.String("daemon", shortKey(key)),
		slog.String("route", routeID),
		slog.Bool("link", linkAccount != ""),
	)
	response := LoginStartResponse{
		LoginID:                 loginID,
		UserCode:                device.UserCode,
		VerificationURI:         device.VerificationURI,
		VerificationURIComplete: device.VerificationURIComplete,
		IntervalSeconds:         int64((interval + time.Second - 1) / time.Second),
		ExpiresAtMS:             device.ExpiresAt.UnixMilli(),
	}
	if s.config.PublicURL != "" {
		// Every method starts on the service's own page.
		response.VerificationURI = s.config.PublicURL + "/device"
		response.VerificationURIComplete = response.VerificationURI + "?user_code=" + url.QueryEscape(normalizeUserCode(device.UserCode))
		response.Methods = s.startMethods(device.Handle != "")
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Service) handleLoginPoll(w http.ResponseWriter, r *http.Request) {
	var request LoginPollRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	loginID := strings.ToLower(strings.TrimSpace(request.LoginID))
	if !linkproto.IsOpaqueID(loginID, 16) {
		writeError(w, http.StatusBadRequest, "invalid login_id")
		return
	}
	key := daemonKey(r)
	login, err := s.config.Store.getLogin(r.Context(), loginID)
	if errors.Is(err, errNotFound) || (err == nil && login.DaemonPublicKey != key) {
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
		login.Status = loginExpired
	}
	if login.Status == loginPending {
		claimed, err := s.config.Store.claimPoll(r.Context(), login, now.UnixMilli())
		if err != nil {
			s.internalError(w, "claim poll", err)
			return
		}
		if !claimed {
			writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
			return
		}
		status, info, done := s.pollIdentity(w, r, login)
		if done {
			return
		}
		login.Status = status
		if status == loginComplete {
			writeJSON(w, http.StatusOK, LoginPollResponse{Status: loginComplete, Machine: &info})
			return
		}
	}
	s.writeLoginOutcome(w, r, login)
}

// pollIdentity asks the identity provider once. It returns the resulting
// login status, the machine on completion, or done=true after writing a
// response itself.
func (s *Service) pollIdentity(
	w http.ResponseWriter,
	r *http.Request,
	login loginRecord,
) (string, MachineInfo, bool) {
	if login.ProviderHandle == "" {
		// Nothing to ask a device provider: a method on the page finishes it.
		writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
		return "", MachineInfo{}, true
	}
	if login.Provider != s.config.Identity.Name() {
		_ = s.config.Store.finishLogin(r.Context(), login.ID, loginExpired)
		return loginExpired, MachineInfo{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), identityCallTimeout)
	defer cancel()
	result, err := s.config.Identity.Poll(ctx, login.ProviderHandle)
	if err != nil {
		pollChanges.Err(logger, slog.LevelWarn, "poll "+login.Provider, "login poll failed", err, slog.String("login", login.ID), slog.String("provider", login.Provider))
		writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
		return "", MachineInfo{}, true
	}
	if pollChanges.Cleared("poll " + login.Provider) {
		logger.Info("login poll works again", slog.String("provider", login.Provider))
	}
	switch result.Status {
	case PollPending:
		if result.SlowDown {
			current := time.Duration(login.IntervalMS) * time.Millisecond
			interval := result.Interval
			if interval <= current {
				interval = current + 5*time.Second
			}
			_ = s.config.Store.slowDown(
				r.Context(),
				login.ID,
				interval.Milliseconds(),
				s.now().Add(interval).UnixMilli(),
			)
		}
		writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
		return "", MachineInfo{}, true
	case PollDenied:
		_ = s.config.Store.finishLogin(r.Context(), login.ID, loginDenied)
		logger.Info("login denied", slog.String("login", login.ID), slog.String("provider", login.Provider))
		return loginDenied, MachineInfo{}, false
	case PollExpired:
		_ = s.config.Store.finishLogin(r.Context(), login.ID, loginExpired)
		logger.Info("login expired", slog.String("login", login.ID), slog.String("provider", login.Provider))
		return loginExpired, MachineInfo{}, false
	case PollComplete:
	default:
		writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
		return "", MachineInfo{}, true
	}
	if strings.TrimSpace(result.Subject.ID) == "" {
		logger.Warn("login poll failed", applog.Err(errors.New("empty subject")), slog.String("login", login.ID), slog.String("provider", login.Provider))
		_ = s.config.Store.finishLogin(r.Context(), login.ID, loginDenied)
		return loginDenied, MachineInfo{}, false
	}
	now := s.now()
	machine, account, created, err := s.config.Store.completeLogin(r.Context(), completeLoginParams{
		Login:       login,
		Provider:    login.Provider,
		Subject:     result.Subject,
		MaxMachines: s.config.MaxMachinesPerAccount,
		NowMS:       now.UnixMilli(),
		NewID:       func() (string, error) { return randomHex(16) },
		NewLabel:    newLabel,
	})
	switch {
	case errors.Is(err, errDisabled):
		logger.Info("login refused", slog.String("login", login.ID), slog.String("reason", "disabled"))
		return loginDenied, MachineInfo{}, false
	case errors.Is(err, errQuota):
		logger.Info("login refused", slog.String("login", login.ID), slog.String("reason", "quota"))
		return loginQuota, MachineInfo{}, false
	case errors.Is(err, errRouteConflict):
		logger.Info("login refused", slog.String("login", login.ID), slog.String("reason", "route-conflict"))
		return loginConflict, MachineInfo{}, false
	case errors.Is(err, errIdentityTaken):
		logger.Info("login refused", slog.String("login", login.ID), slog.String("reason", "taken"))
		return loginTaken, MachineInfo{}, false
	case err != nil:
		s.internalError(w, "complete login", err)
		return "", MachineInfo{}, true
	}
	if created {
		logger.Info("machine created",
			slog.String("machine", machine.ID),
			slog.String("account", account.ID),
			slog.String("label", machine.Label),
			slog.String("route", machine.RouteID),
		)
	}
	logger.Info("login complete",
		slog.String("login", login.ID),
		slog.String("account", account.ID),
		// The provider's own name (a GitHub login), never the account's
		// name, which may be an email address.
		slog.String("login_name", result.Subject.Login),
		slog.String("machine", machine.ID),
		slog.String("label", machine.Label),
	)
	if login.LinkAccountID != "" {
		s.notifyMethodChange(account.ID, true, login.Provider)
	}
	info, err := s.machineInfo(machine, account, featuresOf(r))
	if err != nil {
		s.internalError(w, "sign grant", err)
		return "", MachineInfo{}, true
	}
	return loginComplete, info, false
}

func (s *Service) writeLoginOutcome(w http.ResponseWriter, r *http.Request, login loginRecord) {
	switch login.Status {
	case loginComplete:
		machine, account, err := s.config.Store.machineForKey(r.Context(), login.DaemonPublicKey)
		if errors.Is(err, errNotFound) {
			writeError(w, http.StatusNotFound, "no machine")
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
		info, err := s.machineInfo(machine, account, featuresOf(r))
		if err != nil {
			s.internalError(w, "sign grant", err)
			return
		}
		writeJSON(w, http.StatusOK, LoginPollResponse{Status: loginComplete, Machine: &info})
	case loginDenied:
		writeError(w, http.StatusForbidden, "denied")
	case loginQuota:
		writeError(w, http.StatusForbidden, "quota")
	case loginConflict:
		writeError(w, http.StatusConflict, "route is bound to another machine")
	case loginTaken:
		writeError(w, http.StatusConflict, "taken")
	case loginExpired:
		writeError(w, http.StatusGone, "expired")
	default:
		writeJSON(w, http.StatusAccepted, LoginPollResponse{Status: loginPending})
	}
}

func (s *Service) handleGetMachine(w http.ResponseWriter, r *http.Request) {
	machine, account, ok := s.currentMachine(w, r)
	if !ok {
		return
	}
	_ = s.config.Store.touchMachine(r.Context(), machine.ID, s.now().UnixMilli())
	info, err := s.machineInfo(machine, account, featuresOf(r))
	if err != nil {
		s.internalError(w, "sign grant", err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleRenameMachine gives the machine a new hostname label: from the
// requested name, or a fresh random one when the name is empty.
func (s *Service) handleRenameMachine(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	name, ok := cleanMachineName(request.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid name")
		return
	}
	current, _, ok := s.currentMachine(w, r)
	if !ok {
		return
	}
	if !s.renames.Allow(current.AccountID, s.now()) {
		writeError(w, http.StatusTooManyRequests, "too many renames today; try again tomorrow")
		return
	}
	oldLabel := current.Label
	machine, err := s.config.Store.renameMachine(r.Context(), daemonKey(r), name, newLabel)
	if err != nil {
		s.internalError(w, "rename machine", err)
		return
	}
	// The override follows the new name; the old one stops resolving.
	s.clearRelayRecord(r.Context(), oldLabel)
	if reported, _ := s.config.Store.machineRelay(r.Context(), machine.ID); reported != "" {
		if relay, ok := s.relayNamed(reported); ok {
			if err := s.syncRelayRecord(r.Context(), machine.Label, relay); err != nil {
				logger.Warn("relay record for the new name failed", applog.Err(err), slog.String("machine", machine.ID))
			}
		}
	}
	machine, account, ok := s.currentMachine(w, r)
	if !ok {
		return
	}
	logger.Info("machine renamed", slog.String("machine", machine.ID), slog.String("label", machine.Label))
	info, err := s.machineInfo(machine, account, featuresOf(r))
	if err != nil {
		s.internalError(w, "sign grant", err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// featuresOf reads a daemon's declared capabilities.
func featuresOf(r *http.Request) map[string]bool {
	features := map[string]bool{}
	for _, name := range strings.Split(r.Header.Get(featuresHeader), ",") {
		if name = strings.TrimSpace(name); name != "" {
			features[name] = true
		}
	}
	return features
}

// relayNamed finds a configured relay by name.
func (s *Service) relayNamed(name string) (Relay, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, relay := range s.config.Relays {
		if relay.Name == name {
			return relay, true
		}
	}
	return Relay{}, false
}

// handleMachineRelay records the relay the computer is connected to and makes
// the computer's hostname follow it. The first relay is the default, which the
// wildcard record already covers; for any other the hostname gets its own A
// record pointing at that relay, so a browser or a phone paired before there
// were two relays reaches the relay the computer is really on.
func (s *Service) handleMachineRelay(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Relay string `json:"relay"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	relay, ok := s.relayNamed(request.Relay)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown relay")
		return
	}
	if relay.Feature != "" && !featuresOf(r)[relay.Feature] {
		writeError(w, http.StatusBadRequest, "this computer cannot use that relay")
		return
	}
	machine, _, ok := s.currentMachine(w, r)
	if !ok {
		return
	}
	if !s.relayReports.Allow(machine.ID, s.now()) {
		writeError(w, http.StatusTooManyRequests, "rate limited")
		return
	}
	if err := s.config.Store.setMachineRelay(r.Context(), machine.ID, relay.Name, s.now().UnixMilli()); err != nil {
		s.internalError(w, "record relay", err)
		return
	}
	// The record is written every time, not only on a change: a report is the
	// daemon retrying after a DNS failure as often as it is a move.
	if err := s.syncRelayRecord(r.Context(), machine.Label, relay); err != nil {
		logger.Warn("relay record failed", applog.Err(err), slog.String("machine", machine.ID), slog.String("relay", relay.Name))
		writeError(w, http.StatusBadGateway, "DNS provider failed")
		return
	}
	logger.Debug("machine relay recorded", slog.String("machine", machine.ID), slog.String("relay", relay.Name))
	w.WriteHeader(http.StatusNoContent)
}

// syncRelayRecord points label's hostname at relay: an A record for any relay
// but the default, none for the default.
func (s *Service) syncRelayRecord(ctx context.Context, label string, relay Relay) error {
	host := s.hostname(label)
	if relay.Name == s.config.Relays[0].Name || relay.IP == "" {
		return s.config.DNS.ClearA(ctx, host)
	}
	return s.config.DNS.SetA(ctx, host, relay.IP)
}

// clearRelayRecord removes label's override, logging rather than failing: the
// machine is already gone, and ClearRelayRecords sweeps what is left.
func (s *Service) clearRelayRecord(ctx context.Context, label string) {
	if err := s.config.DNS.ClearA(ctx, s.hostname(label)); err != nil {
		logger.Warn("clearing the relay record failed", applog.Err(err), slog.String("label", label))
	}
}

// ClearRelayRecords deletes the A record of every computer that reported a
// relay, and forgets the reports: the rollback of a second relay, run before
// its flag is removed. Computers stay as they are; they report again when they
// next connect to a relay that has an address.
func (s *Service) ClearRelayRecords(ctx context.Context) (int, error) {
	reports, err := s.config.Store.relayReports(ctx)
	if err != nil {
		return 0, err
	}
	cleared := 0
	for _, report := range reports {
		if err := s.config.DNS.ClearA(ctx, s.hostname(report.Label)); err != nil {
			return cleared, fmt.Errorf("clear %s: %w", s.hostname(report.Label), err)
		}
		cleared++
	}
	return cleared, nil
}

func (s *Service) handleDeleteMachine(w http.ResponseWriter, r *http.Request) {
	machine, err := s.config.Store.deleteMachine(r.Context(), daemonKey(r))
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "no machine")
		return
	}
	if err != nil {
		s.internalError(w, "delete machine", err)
		return
	}
	s.acme.Forget(machine.ID)
	s.relayReports.Forget(machine.ID)
	s.clearRelayRecord(r.Context(), machine.Label)
	logger.Info("machine deleted",
		slog.String("machine", machine.ID),
		slog.String("account", machine.AccountID),
		slog.String("label", machine.Label),
	)
	w.WriteHeader(http.StatusNoContent)
}

// handleDeleteAccount deletes the account of the signing computer: the
// account row (provider subject and login) and every computer signed in
// with it. Those computers drop off when their current grant expires. A
// disabled account cannot delete itself, so deleting never lifts a ban.
func (s *Service) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	account, machines, err := s.config.Store.deleteAccount(r.Context(), daemonKey(r))
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "no machine")
		return
	case errors.Is(err, errDisabled):
		writeError(w, http.StatusForbidden, "account disabled")
		return
	case err != nil:
		s.internalError(w, "delete account", err)
		return
	}
	for _, machine := range machines {
		s.acme.Forget(machine.ID)
		s.relayReports.Forget(machine.ID)
		s.clearRelayRecord(r.Context(), machine.Label)
	}
	logger.Info("account deleted", slog.String("account", account.ID), slog.Int("machines", len(machines)))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleACMEChallenge(w http.ResponseWriter, r *http.Request) {
	var request ACMEChallengeRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	machine, _, ok := s.currentMachine(w, r)
	if !ok {
		return
	}
	fqdn := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(request.FQDN)), ".")
	if fqdn != acmeChallengePrefix+s.hostname(machine.Label) {
		writeError(w, http.StatusForbidden, "fqdn is not this machine's challenge name")
		return
	}
	if !isACMEValue(request.Value) {
		writeError(w, http.StatusBadRequest, "invalid value")
		return
	}
	set := r.Method == http.MethodPut
	operation := "clear"
	if set {
		operation = "set"
	}
	if !s.acme.Allow(machine.ID+":"+operation, s.now()) {
		writeError(w, http.StatusTooManyRequests, "rate limited")
		return
	}
	var err error
	if set {
		err = s.config.DNS.SetTXT(r.Context(), fqdn, request.Value)
	} else {
		err = s.config.DNS.ClearTXT(r.Context(), fqdn, request.Value)
	}
	if err != nil {
		logger.Warn("ACME TXT record change failed", applog.Err(err), slog.String("operation", operation), slog.String("machine", machine.ID), slog.String("fqdn", fqdn))
		writeError(w, http.StatusBadGateway, "DNS provider failed")
		return
	}
	if set && s.config.WaitTXT != nil {
		ctx, cancel := context.WithTimeout(r.Context(), txtVisibleTimeout)
		err := s.config.WaitTXT(ctx, fqdn, request.Value)
		cancel()
		if err != nil {
			// Answer anyway: the CA may still see it, and the daemon retries.
			logger.Warn("ACME TXT record not visible yet", applog.Err(err), slog.String("machine", machine.ID), slog.String("fqdn", fqdn))
		}
	}
	logger.Info("ACME TXT record changed", slog.String("operation", operation), slog.String("machine", machine.ID), slog.String("fqdn", fqdn))
	w.WriteHeader(http.StatusNoContent)
}

// currentMachine loads the signed request's machine, writing 404 when the key
// has none and 403 when the account is disabled.
func (s *Service) currentMachine(w http.ResponseWriter, r *http.Request) (machineRecord, accountRecord, bool) {
	machine, account, err := s.config.Store.machineForKey(r.Context(), daemonKey(r))
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "no machine")
		return machineRecord{}, accountRecord{}, false
	}
	if err != nil {
		s.internalError(w, "load machine", err)
		return machineRecord{}, accountRecord{}, false
	}
	if account.Disabled {
		writeError(w, http.StatusForbidden, "account disabled")
		return machineRecord{}, accountRecord{}, false
	}
	return machine, account, true
}

func (s *Service) machineInfo(machine machineRecord, account accountRecord, features map[string]bool) (MachineInfo, error) {
	now := s.now()
	expiresAt := now.Add(s.config.GrantTTL)
	grant, err := linkproto.SignRouteGrant(s.config.GrantKey, linkproto.RouteGrant{
		AccountID:       account.ID,
		MachineID:       machine.ID,
		RouteID:         machine.RouteID,
		Label:           machine.Label,
		DaemonPublicKey: machine.DaemonPublicKey,
		IssuedAtMS:      now.UnixMilli(),
		ExpiresAtMS:     expiresAt.UnixMilli(),
	})
	if err != nil {
		return MachineInfo{}, err
	}
	relays := make([]RelayInfo, 0, len(s.config.Relays))
	for _, relay := range s.config.Relays {
		if relay.Feature != "" && !features[relay.Feature] {
			continue
		}
		domain := relay.ClientDomain
		if domain == "" {
			domain = s.config.ClientDomain
		}
		relays = append(relays, RelayInfo{
			Name:              relay.Name,
			ControlAddress:    relay.ControlAddress,
			ControlServerName: relay.ControlServerName,
			ControlCAPEM:      relay.ControlCAPEM,
			ClientDomain:      domain,
			ClientPort:        s.config.ClientPort,
		})
	}
	return MachineInfo{
		MachineID:        machine.ID,
		AccountID:        account.ID,
		AccountLogin:     account.Login,
		Provider:         account.Provider,
		Hostname:         s.hostname(machine.Label),
		Label:            machine.Label,
		RouteID:          machine.RouteID,
		Grant:            grant,
		GrantExpiresAtMS: expiresAt.UnixMilli(),
		Relays:           relays,
		ACME: ACMEInfo{
			DirectoryURL: s.config.ACMEDirectoryURL,
			CAPEM:        s.config.ACMECAPEM,
		},
	}, nil
}

func (s *Service) hostname(label string) string {
	return label + "." + s.config.ClientDomain
}

func (s *Service) now() time.Time {
	return s.config.Now()
}

func (s *Service) internalError(w http.ResponseWriter, operation string, err error) {
	logger.Error("request failed", applog.Err(err), slog.String("operation", operation))
	writeError(w, http.StatusInternalServerError, "internal error")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// cleanMachineName trims a display name. Empty means "pick a random
// label": the computer's own hostname must never reach CT logs by default.
func cleanMachineName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", true
	}
	if len(name) > maxMachineNameLength {
		return "", false
	}
	for _, character := range name {
		if character < 0x20 || character == 0x7f {
			return "", false
		}
	}
	return name, true
}

// newLabel builds "<sanitized name, <=20 chars>-<6 random hex>" for a chosen
// name, and "<word>-<word>-<4 random hex>" when no name was chosen.
func newLabel(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return randomLabel()
	}
	var builder strings.Builder
	lastHyphen := true
	for _, character := range strings.ToLower(name) {
		if builder.Len() >= maxLabelPrefixLength {
			break
		}
		switch {
		case (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9'):
			builder.WriteRune(character)
			lastHyphen = false
		case !lastHyphen:
			builder.WriteByte('-')
			lastHyphen = true
		}
	}
	prefix := strings.Trim(builder.String(), "-")
	if prefix == "" {
		prefix = "mewla"
	}
	suffix, err := randomHex(3)
	if err != nil {
		return "", err
	}
	label := prefix + "-" + suffix
	if !linkproto.IsHostLabel(label) {
		return "", fmt.Errorf("generated label %q is invalid", label)
	}
	return label, nil
}

func isACMEValue(value string) bool {
	if len(value) != acmeValueLength {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') &&
			(character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') &&
			character != '-' && character != '_' {
			return false
		}
	}
	return true
}

func randomHex(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func shortKey(key string) string {
	if len(key) > 12 {
		return key[:12]
	}
	return key
}
