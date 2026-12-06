package remote

import (
	"context"
	"crypto"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/linkproto"
)

const (
	configPollInterval = 3 * time.Second
	certCheckInterval  = 12 * time.Hour
	certRetryInterval  = 5 * time.Minute
)

// Status is remote-status.json, written by the running daemon for
// `mewla doctor` and `mewla address list`.
type Status struct {
	Phase        string    `json:"phase"`
	URL          string    `json:"url"`
	Relay        string    `json:"relay,omitempty"`
	LastError    string    `json:"last_error,omitempty"`
	CertError    string    `json:"cert_error,omitempty"`
	CertNotAfter time.Time `json:"cert_not_after,omitempty"`
	// UpdatedAt is when the file was last written (any field).
	UpdatedAt time.Time `json:"updated_at"`
	// ConnectedAt is when the relay connection last came up.
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	// LastFailure is the cause of the newest failed stretch, in remote access
	// terms, and LastFailureAt when that stretch began: the first failure
	// after the connection was last up. Both stay after it recovers, and
	// across restarts, so "Relay unreachable · 13:40" can still be told.
	LastFailure   string     `json:"last_failure,omitempty"`
	LastFailureAt *time.Time `json:"last_failure_at,omitempty"`
}

// noteFailure records a failure seen at at. A failure while the newest
// stretch is still failing keeps that stretch's start and takes the newer
// cause.
func (s *Status) noteFailure(cause string, at time.Time) {
	cause = strings.TrimSpace(cause)
	if cause == "" {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	if s.LastFailureAt == nil || (s.ConnectedAt != nil && s.ConnectedAt.After(*s.LastFailureAt)) {
		s.LastFailureAt = &at
	}
	s.LastFailure = cause
}

// noteConnected records the connection coming up at at.
func (s *Status) noteConnected(at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	s.ConnectedAt = &at
}

// applyConnectorState folds one connector state change into the status.
func (s *Status) applyConnectorState(state link.ConnectorState) {
	s.Phase, s.Relay, s.LastError = state.Phase, state.Relay, state.LastError
	switch {
	case state.Phase == "connected":
		s.noteConnected(state.ChangedAt)
	case state.Phase == "offline" && state.LastError != "":
		s.noteFailure(state.LastError, state.ChangedAt)
	}
}

func LoadStatus(stateDir string) (Status, bool) {
	raw, err := os.ReadFile(filepath.Join(stateDir, statusFileName))
	if err != nil {
		return Status{}, false
	}
	var status Status
	if json.Unmarshal(raw, &status) != nil {
		return Status{}, false
	}
	return status, true
}

// Runtime follows remote.json: while remote access is on this computer stays
// connected to its relay with a fresh grant and certificate; when it is turned
// off or the sign-in disappears (mewla logout) the connection stops. A computer
// signed in only for Friends never connects.
type Runtime struct {
	StateDir    string
	Auth        *auth.Manager
	Identity    *link.TransportIdentity
	Handler     http.Handler
	AddressBook *addressbook.Store
	// OnStatus hears remote-status.json change phase or failure.
	OnStatus func(Status)
}

func (runtime *Runtime) Run(ctx context.Context) error {
	var current string
	var stop context.CancelFunc
	var done chan struct{}
	stopSession := func() {
		if stop != nil {
			stop()
			<-done
			stop = nil
		}
	}
	defer stopSession()
	ticker := time.NewTicker(configPollInterval)
	defer ticker.Stop()
	for {
		config, ok, err := LoadRemote(runtime.StateDir)
		key := ""
		if err != nil {
			remoteChanges.Err(logger, slog.LevelWarn, "config", "remote access is off, its configuration is unreadable", err)
		} else {
			if remoteChanges.Cleared("config") {
				logger.Info("remote access configuration readable again")
			}
			if ok {
				key = sessionKey(config)
			}
		}
		if key != current {
			stopSession()
			current = key
			if key == "" {
				_ = os.Remove(filepath.Join(runtime.StateDir, statusFileName))
			} else {
				sessionCtx, cancel := context.WithCancel(ctx)
				stop, done = cancel, make(chan struct{})
				go func(config Config) {
					defer close(done)
					runtime.runSession(sessionCtx, config)
				}(config)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// sessionKey changes when the sign-in changes in a way that needs a new
// connection; grant refreshes rewrite remote.json but keep the key.
func sessionKey(config Config) string {
	raw, _ := json.Marshal(struct {
		Service string
		Machine string
		Host    string
		Relays  []Relay
		ACME    ACME
	}{config.ServiceURL, config.Machine.MachineID, config.Machine.Hostname, config.Machine.Relays, config.Machine.ACME})
	return string(raw)
}

func (runtime *Runtime) runSession(ctx context.Context, config Config) {
	initial := Status{Phase: "connecting", URL: config.URL()}
	if previous, ok := LoadStatus(runtime.StateDir); ok {
		// The newest failure and connection outlive a restart.
		initial.ConnectedAt, initial.LastFailure, initial.LastFailureAt = previous.ConnectedAt, previous.LastFailure, previous.LastFailureAt
	}
	status := &statusWriter{stateDir: runtime.StateDir, status: initial, onChange: runtime.OnStatus}
	status.write()
	offline := func(cause string) {
		status.update(func(s *Status) {
			s.Phase, s.LastError = "offline", cause
			s.noteFailure(cause, time.Now())
		})
	}
	client, err := NewClient(config.ServiceURL, config.ServiceCAPEM, runtime.Auth)
	if err != nil {
		offline(UserText(err.Error()))
		return
	}
	if runtime.AddressBook != nil {
		if _, err := runtime.AddressBook.Add(config.URL(), addressbook.SourceRemote); err != nil {
			logger.Warn("could not record the remote address", applog.Err(err), slog.String("host", config.Machine.Hostname))
		}
	}
	grants := &grantSource{stateDir: runtime.StateDir, client: client, config: config}
	key, ok := runtime.Identity.Certificate.PrivateKey.(crypto.Signer)
	if !ok {
		offline("transport key cannot sign certificates")
		return
	}
	certs := NewCertManager(runtime.StateDir, key, client, config)
	status.update(func(s *Status) { s.CertNotAfter = certs.NotAfter() })

	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		for {
			err := certs.Ensure(ctx)
			status.update(func(s *Status) {
				s.CertNotAfter = certs.NotAfter()
				s.CertError = ""
				if err != nil && ctx.Err() == nil {
					s.CertError = err.Error()
				}
			})
			next := certCheckInterval
			if err == nil && remoteChanges.Cleared("certificate") {
				logger.Info("remote access certificate is valid again", slog.String("host", config.Machine.Hostname))
			}
			if err != nil {
				if ctx.Err() == nil {
					remoteChanges.Err(logger, slog.LevelWarn, "certificate", "remote access certificate problem", err, slog.String("host", config.Machine.Hostname))
				}
				next = certRetryInterval
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(next):
			}
		}
	}()
	defer wait.Wait()

	var reporter *relayReporter
	if len(config.Machine.Relays) > 1 {
		// With one relay there is nothing to say, and a service that predates
		// the report has nowhere to hear it.
		reporter = &relayReporter{ctx: ctx, client: client, backoff: relayReportBackoff}
	}
	connectorConfig, err := connectorConfigFor(config, grants.Grant)
	if err == nil {
		connectorConfig.TLSConfig = ServerTLSConfig(runtime.Identity.Certificate, config.Machine.Hostname, certs)
		connectorConfig.StateObserver = func(state link.ConnectorState) {
			state.LastError = UserText(state.LastError)
			status.update(func(s *Status) { s.applyConnectorState(state) })
			switch {
			case state.Phase == "connected":
				remoteChanges.Cleared("offline")
				logger.Info("remote access connected", slog.String("host", config.Machine.Hostname), slog.String("relay", state.Relay))
				reporter.report(state.Relay)
			case state.Phase == "offline" && state.LastError != "":
				remoteChanges.Err(logger, slog.LevelWarn, "offline", "remote access offline", errors.New(state.LastError), slog.String("host", config.Machine.Hostname))
			}
		}
		var connector *link.Connector
		connector, err = link.NewConnector(connectorConfig, runtime.Auth, runtime.Identity, runtime.Handler)
		if err == nil {
			err = connector.Run(ctx)
		}
	}
	if err != nil && ctx.Err() == nil {
		offline(UserText(err.Error()))
		logger.Error("remote access stopped", applog.Err(err), slog.String("host", config.Machine.Hostname))
		<-ctx.Done()
	}
}

// ConnectorConfig builds the relay connector configuration for a sign-in.
// mewla pair uses it to request admissions from the same relays.
func ConnectorConfig(stateDir string, config Config, authManager *auth.Manager) (link.ConnectorConfig, error) {
	client, err := NewClient(config.ServiceURL, config.ServiceCAPEM, authManager)
	if err != nil {
		return link.ConnectorConfig{}, err
	}
	grants := &grantSource{stateDir: stateDir, client: client, config: config}
	return connectorConfigFor(config, grants.Grant)
}

func connectorConfigFor(config Config, grant link.GrantSource) (link.ConnectorConfig, error) {
	candidates := make([]link.RelayCandidate, 0, len(config.Machine.Relays))
	for _, relay := range config.Machine.Relays {
		candidate := link.RelayCandidate{
			Name:              relay.Name,
			ControlAddress:    relay.ControlAddress,
			ControlServerName: relay.ControlServerName,
			ClientDomain:      relay.ClientDomain,
			ClientPort:        relay.ClientPort,
		}
		if relay.ControlCAPEM != "" {
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM([]byte(relay.ControlCAPEM)) {
				return link.ConnectorConfig{}, fmt.Errorf("relay %s CA contains no certificates", relay.Name)
			}
			candidate.ControlRootCAs = roots
		}
		candidates = append(candidates, candidate)
	}
	return link.ConnectorConfig{
		Grant:      grant,
		HostLabel:  config.Machine.Label,
		Candidates: candidates,
	}, nil
}

// grantSource hands the connector a grant with at least half its lifetime
// left, refreshing it from the service and saving it to remote.json.
type grantSource struct {
	stateDir string
	client   *Client
	mu       sync.Mutex
	config   Config
}

func (source *grantSource) Grant(ctx context.Context) (string, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	machine := source.config.Machine
	// Hand out the saved grant while more than half its lifetime remains,
	// and fall back to it during a service outage while it is still valid.
	remaining := time.Duration(0)
	if issued, expires, ok := linkproto.RouteGrantTimes(machine.Grant); ok {
		remaining = time.Until(expires)
		if remaining > expires.Sub(issued)/2 {
			return machine.Grant, nil
		}
	}
	refreshed, err := source.client.Machine(ctx)
	if errors.Is(err, ErrSignedOut) {
		return "", err
	}
	if err != nil {
		if remaining > time.Minute {
			return machine.Grant, nil
		}
		return "", err
	}
	source.config.Machine = refreshed
	if current, ok, loadErr := LoadAccount(source.stateDir); loadErr == nil && ok &&
		current.Machine.MachineID == refreshed.MachineID {
		current.Machine = refreshed
		_ = SaveConfig(source.stateDir, current)
	}
	return refreshed.Grant, nil
}

type statusWriter struct {
	stateDir string
	mu       sync.Mutex
	status   Status
	// onChange hears every phase or failure change, after it is written.
	onChange func(Status)
}

func (writer *statusWriter) update(change func(*Status)) {
	writer.mu.Lock()
	before := writer.status
	change(&writer.status)
	after := writer.status
	writer.mu.Unlock()
	writer.write()
	if writer.onChange != nil && (before.Phase != after.Phase || before.LastFailure != after.LastFailure ||
		!sameTime(before.LastFailureAt, after.LastFailureAt) || !sameTime(before.ConnectedAt, after.ConnectedAt)) {
		writer.onChange(after)
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (writer *statusWriter) write() {
	writer.mu.Lock()
	writer.status.UpdatedAt = time.Now().UTC()
	raw, err := json.MarshalIndent(writer.status, "", "  ")
	writer.mu.Unlock()
	if err == nil {
		_ = atomicfile.Write(filepath.Join(writer.stateDir, statusFileName), raw, 0o600)
	}
}

// remote access is the product name; the transport underneath is Mewla Relay.
// The longer keys come first: the replacer takes the first key that matches.
var userTextReplacer = strings.NewReplacer(
	"Mewla Relay pairing admission", "a remote access pairing code",
	"Mewla Relay TLS", "TLS",
	"Mewla Relay", "remote access",
)

// UserText rewrites connector errors in remote access terms.
func UserText(message string) string {
	return userTextReplacer.Replace(message)
}

// relayReporter keeps the service told which relay this computer is on. Each
// connection starts a report that is retried until the service accepts it or
// a newer connection supersedes it: the hostname must follow the computer, and
// the service being briefly unreachable must not strand it.
type relayReporter struct {
	ctx     context.Context
	client  relayReporterClient
	backoff func(attempt int) time.Duration

	mu sync.Mutex
	// stop ends the current report's retries (a newer report replaced it); its
	// request in flight, if any, is let finish.
	stop chan struct{}
	// done closes when the current report's loop has ended.
	done chan struct{}
	// superseded, when set (tests), is told that a report waits for the
	// unfinished one it replaced.
	superseded func()
}

type relayReporterClient interface {
	ReportRelay(ctx context.Context, relay string) error
}

func relayReportBackoff(attempt int) time.Duration {
	return min(time.Duration(1<<min(attempt, 8))*time.Second, 5*time.Minute)
}

// report is safe on a nil reporter and never blocks. A newer report replaces
// an unfinished one: the old one tries no more, but a request of it already
// sent is not cancelled, since the service may be applying it whatever the
// client does; the newer report goes once that one has its answer (the
// service answers after it applied it), so the service is told the newer relay
// last. That request is bounded by the client's timeout, and only the
// reporter's own context (the daemon stopping) cancels requests. A request
// that ends in a transport error or timeout leaves what the service did with it
// unknown; the newer report still goes after it.
func (reporter *relayReporter) report(relay string) {
	if reporter == nil || relay == "" {
		return
	}
	reporter.mu.Lock()
	if reporter.stop != nil {
		close(reporter.stop)
	}
	previous := reporter.done
	stop, done := make(chan struct{}), make(chan struct{})
	reporter.stop, reporter.done = stop, done
	superseded := reporter.superseded
	reporter.mu.Unlock()
	ctx := reporter.ctx
	stopped := func() bool {
		select {
		case <-stop:
			return true
		case <-ctx.Done():
			return true
		default:
			return false
		}
	}
	go func() {
		defer close(done)
		if previous != nil {
			select {
			case <-previous:
			default:
				if superseded != nil {
					superseded()
				}
				<-previous
			}
		}
		for attempt := 0; ; attempt++ {
			if stopped() {
				return
			}
			err := reporter.client.ReportRelay(ctx, relay)
			if err == nil || ctx.Err() != nil {
				return
			}
			if errors.Is(err, ErrSignedOut) {
				// Signed out, or the service has no such endpoint: retrying
				// helps neither.
				logger.Warn("could not tell the service which relay this computer is on", applog.Err(err))
				return
			}
			if attempt == 0 {
				logger.Warn("could not tell the service which relay this computer is on, retrying", applog.Err(err))
			}
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(reporter.backoff(attempt)):
			}
		}
	}()
}
