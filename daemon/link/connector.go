package link

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/linkproto"
)

const (
	defaultControlTimeout = 5 * time.Second
	defaultReconnectMax   = 30 * time.Second
	defaultMaxStreams     = 32
	minGrantRenewal       = 30 * time.Second
)

// GrantSource supplies the current hosted route grant. A hosted connector
// authenticates to relays with it instead of a shared connector token.
type GrantSource func(ctx context.Context) (string, error)

type RelayCandidate struct {
	Name              string
	ControlAddress    string
	ControlServerName string
	ControlCAFile     string
	ControlRootCAs    *x509.CertPool
	ClientDomain      string
	ClientPort        int
}

type ConnectorConfig struct {
	ConnectorToken string
	// Grant, when set, authenticates every relay request with a hosted route
	// grant; ConnectorToken may then be empty.
	Grant GrantSource
	// HostLabel is the hosted hostname label. Stable addresses use it
	// instead of the route ID when set.
	HostLabel string
	// TLSConfig overrides the transport identity's TLS configuration, for
	// example to serve a WebPKI certificate for the hosted hostname.
	TLSConfig         *tls.Config
	MaxUnproven       int
	UnprovenLifetime  time.Duration
	Candidates        []RelayCandidate
	ControlTimeout    time.Duration
	ReconnectMax      time.Duration
	MaxStreams        int
	HTTPIdleTimeout   time.Duration
	KeepAliveInterval time.Duration
	StateObserver     func(ConnectorState)
	// ReprobeInterval is how often a computer on a relay that is not known to
	// be its nearest healthy one looks at the others again; ReprobeSettle is how
	// long a nearer one must stay healthy before the computer moves to it, and
	// MoveDrain how long the relay it left keeps its route (see relaymove.go).
	ReprobeInterval time.Duration
	ReprobeSettle   time.Duration
	MoveDrain       time.Duration
}

type ConnectorState struct {
	Phase       string
	Relay       string
	LastError   string
	MeasuredRTT time.Duration
	ChangedAt   time.Time
}

type AdmissionOffer struct {
	RelayName     string
	AdmissionHost string
	StableHost    string
	AdmissionURL  string
	StableURL     string
	ExpiresAt     time.Time
}

type Connector struct {
	config   ConnectorConfig
	auth     *auth.Manager
	identity *TransportIdentity
	handler  http.Handler
	streams  chan struct{}
	gate     *streamGate

	stateMu sync.RWMutex
	state   ConnectorState
	// current is the relay this computer is registered with, while it is.
	current *RelayCandidate

	turnMu sync.Mutex
	// noTURN is until when this relay is known to have no TURN (an older
	// relay, or one without it).
	noTURN time.Time
}

// TURNCredentials are a relay's TURN addresses and a credential for them.
type TURNCredentials struct {
	URLs      []string
	Username  string
	Password  string
	ExpiresAt time.Time
	// MaxKbps is the most the relay carries for one allocation (0: no cap).
	MaxKbps int
}

type registeredRelay struct {
	candidate RelayCandidate
	conn      *tls.Conn
	grant     string
	rtt       time.Duration
	writeMu   sync.Mutex
}

func NewConnector(
	config ConnectorConfig,
	authManager *auth.Manager,
	identity *TransportIdentity,
	handler http.Handler,
) (*Connector, error) {
	normalized, err := normalizeConnectorConfig(config)
	if err != nil {
		return nil, err
	}
	if authManager == nil {
		return nil, errors.New("daemon auth manager is required")
	}
	if identity == nil || identity.RouteID == "" || identity.SPKISHA256 == "" {
		return nil, errors.New("Mewla Relay transport identity is required")
	}
	if handler == nil {
		return nil, errors.New("daemon HTTP handler is required")
	}
	return &Connector{
		config:   normalized,
		auth:     authManager,
		identity: identity,
		handler:  handler,
		streams:  make(chan struct{}, normalized.MaxStreams),
		gate:     newStreamGate(normalized.MaxUnproven, normalized.UnprovenLifetime),
		state: ConnectorState{
			Phase:     "connecting",
			ChangedAt: time.Now().UTC(),
		},
	}, nil
}

func (connector *Connector) State() ConnectorState {
	connector.stateMu.RLock()
	defer connector.stateMu.RUnlock()
	return connector.state
}

func (connector *Connector) Run(ctx context.Context) error {
	backoff := time.Second
	for {
		if err := ctx.Err(); err != nil {
			connector.setState("offline", "", 0, "")
			return err
		}
		connector.setState("connecting", "", 0, "")
		selected, unknown, err := connector.selectRelay(ctx)
		if err == nil {
			connector.use(selected)
			startedAt := time.Now()
			err = connector.serveRelays(ctx, selected, unknown)
			registered.Delete(connector)
			connector.stateMu.Lock()
			connector.current = nil
			connector.stateMu.Unlock()
			if ctx.Err() != nil {
				connector.setState("offline", "", 0, "")
				return ctx.Err()
			}
			if time.Since(startedAt) >= 30*time.Second {
				backoff = time.Second
			}
		}
		connector.setState("offline", "", 0, userFacingConnectorError(err))

		// Full jitter keeps daemons from reconnecting in lockstep after a
		// relay restart.
		timer := time.NewTimer(backoff/2 + rand.N(backoff/2+1))
		select {
		case <-ctx.Done():
			timer.Stop()
			connector.setState("offline", "", 0, "")
			return ctx.Err()
		case <-timer.C:
		}
		if backoff < connector.config.ReconnectMax {
			backoff *= 2
			if backoff > connector.config.ReconnectMax {
				backoff = connector.config.ReconnectMax
			}
		}
	}
}

// use makes relay the one this computer is registered with and reports it.
func (connector *Connector) use(relay *registeredRelay) {
	candidate := relay.candidate
	connector.stateMu.Lock()
	connector.current = &candidate
	connector.stateMu.Unlock()
	// This relay (another one, or one restarted) may have TURN now.
	connector.turnMu.Lock()
	connector.noTURN = time.Time{}
	connector.turnMu.Unlock()
	registered.Store(connector, struct{}{})
	connector.setState("connected", relay.candidate.Name, relay.rtt, "")
}

// selectRelay registers with the relay of lowest round trip. unknown are the
// candidates that could not be measured (down, restarting): one of them may
// be nearer, so the computer looks at them again while it is registered.
func (connector *Connector) selectRelay(ctx context.Context) (*registeredRelay, []RelayCandidate, error) {
	type result struct {
		candidate RelayCandidate
		relay     *registeredRelay
		err       error
	}
	results := make(chan result, len(connector.config.Candidates))
	for _, candidate := range connector.config.Candidates {
		candidate := candidate
		go func() {
			relay, err := registerRelay(
				ctx,
				connector.config,
				candidate,
				connector.auth,
				connector.identity,
			)
			results <- result{candidate: candidate, relay: relay, err: err}
		}()
	}

	var connected []*registeredRelay
	var failures []string
	var unknown []RelayCandidate
	for range connector.config.Candidates {
		result := <-results
		if result.err != nil {
			failures = append(failures, result.err.Error())
			unknown = append(unknown, result.candidate)
			continue
		}
		connected = append(connected, result.relay)
	}
	if len(connected) == 0 {
		sort.Strings(failures)
		return nil, nil, fmt.Errorf("no relay is available: %s", strings.Join(failures, "; "))
	}
	sort.Slice(connected, func(left, right int) bool {
		if connected[left].rtt == connected[right].rtt {
			return candidateKey(connected[left].candidate) < candidateKey(connected[right].candidate)
		}
		return connected[left].rtt < connected[right].rtt
	})
	for _, standby := range connected[1:] {
		_ = standby.conn.Close()
	}
	return connected[0], unknown, nil
}

func (connector *Connector) runRegisteredRelay(
	ctx context.Context,
	selected *registeredRelay,
) error {
	defer selected.conn.Close()
	pingErrors := make(chan error, 1)
	pingDone := make(chan struct{})
	defer close(pingDone)
	go func() {
		ticker := time.NewTicker(connector.config.KeepAliveInterval)
		defer ticker.Stop()
		var renewals <-chan time.Time
		if connector.config.Grant != nil {
			renewals = time.After(grantRenewalDelay(selected.grant))
		}
		for {
			select {
			case <-renewals:
				grant, err := connector.renewGrant(ctx, selected)
				if err != nil {
					select {
					case pingErrors <- err:
					default:
					}
					_ = selected.conn.Close()
					return
				}
				renewals = time.After(grantRenewalDelay(grant))
			case <-ticker.C:
				if err := selected.write(linkproto.Message{
					Type:        linkproto.TypePing,
					TimestampMS: time.Now().UnixMilli(),
				}); err != nil {
					select {
					case pingErrors <- err:
					default:
					}
					_ = selected.conn.Close()
					return
				}
			case <-pingDone:
				return
			case <-ctx.Done():
				// The raw connection, not a deadline: the read loop below can re-arm its read
				// deadline after a deadline set here, and tls.Conn.Close first writes close_notify
				// for up to 5 s to a relay that may not be reading. Cancelled, nothing is owed.
				_ = selected.conn.NetConn().Close()
				return
			}
		}
	}()
	for {
		_ = selected.conn.SetReadDeadline(
			time.Now().Add(3 * connector.config.KeepAliveInterval),
		)
		message, err := linkproto.ReadMessage(selected.conn)
		if err != nil {
			select {
			case pingErr := <-pingErrors:
				return fmt.Errorf("relay %s keepalive failed: %w", selected.candidate.Name, pingErr)
			default:
			}
			return fmt.Errorf("relay %s disconnected: %w", selected.candidate.Name, err)
		}
		switch message.Type {
		case linkproto.TypeOpenStream:
			if !linkproto.IsOpaqueID(message.StreamID, 16) ||
				!linkproto.IsOpaqueID(message.StreamTicket, 32) ||
				(message.Alias != "" && !linkproto.IsOpaqueID(message.Alias, 16)) {
				return errors.New("relay sent an invalid stream ticket")
			}
			select {
			case connector.streams <- struct{}{}:
				go func() {
					defer func() { <-connector.streams }()
					err := connector.serveStream(ctx, selected.candidate, message)
					// A pairing that the phone reports as failed is otherwise
					// invisible here: say what happened to its one-time stream.
					if err != nil && message.Alias != "" {
						logger.Warn("relay pairing stream ended early", slog.String("relay", selected.candidate.Name), applog.Err(err))
					}
				}()
			default:
				// The relay enforces a short attach deadline and returns a
				// clear overload failure to the client without buffering.
			}
		case linkproto.TypePing:
			if err := selected.write(linkproto.Message{
				Type:        linkproto.TypePong,
				TimestampMS: message.TimestampMS,
			}); err != nil {
				return err
			}
		case linkproto.TypePong, linkproto.TypeGrantRenewed:
		case linkproto.TypeError:
			return fmt.Errorf("relay rejected the route: %s", message.Message)
		default:
			return fmt.Errorf("relay sent unsupported message %q", message.Type)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
}

// grantRenewalDelay renews halfway through the grant's remaining lifetime.
func grantRenewalDelay(grant string) time.Duration {
	_, expires, ok := linkproto.RouteGrantTimes(grant)
	if !ok {
		return minGrantRenewal
	}
	return max(time.Until(expires)/2, minGrantRenewal)
}

func (connector *Connector) renewGrant(ctx context.Context, selected *registeredRelay) (string, error) {
	message, err := signedRequest(
		ctx,
		connector.auth,
		connector.identity.RouteID,
		connector.config,
		linkproto.TypeRenewGrant,
		0,
	)
	if err != nil {
		return "", fmt.Errorf("renew remote access grant: %w", err)
	}
	return message.Grant, selected.write(message)
}

func (relay *registeredRelay) write(message linkproto.Message) error {
	relay.writeMu.Lock()
	defer relay.writeMu.Unlock()
	return linkproto.WriteMessage(relay.conn, message)
}

func (connector *Connector) serveStream(
	ctx context.Context,
	candidate RelayCandidate,
	open linkproto.Message,
) error {
	streamOpened := time.Now()
	conn, err := dialControl(ctx, connector.config, candidate)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = conn.Close()
		}
	}()
	if err := linkproto.WriteMessage(conn, linkproto.Message{
		Type:         linkproto.TypeAttachStream,
		StreamID:     open.StreamID,
		StreamTicket: open.StreamTicket,
	}); err != nil {
		return err
	}
	response, err := linkproto.ReadMessage(conn)
	if err != nil {
		return err
	}
	if response.Type != linkproto.TypeAttached ||
		response.StreamID != open.StreamID {
		if response.Type == linkproto.TypeError {
			return fmt.Errorf("stream attachment rejected: %s", response.Message)
		}
		return errors.New("unexpected stream attachment response")
	}
	_ = conn.SetDeadline(time.Time{})

	// A missing or malformed client address only loses fair sharing; the
	// stream still serves, keyed like every other relay stream.
	client := clientaddr.Parse(open.ClientAddr)
	gated := connector.gate.admit(conn, clientaddr.Key(client))
	defer gated.close()
	var transport net.Conn = conn
	if open.Alias != "" {
		// A pairing is one request on one stream; its wire account says whether
		// the answer left this computer when a phone reports none arrived.
		transport = newWireTrace(candidate.Name, conn, streamOpened)
	}
	inner := tls.Server(transport, connector.serverTLSConfig())
	handshakeCtx, cancel := context.WithTimeout(ctx, connector.config.ControlTimeout)
	defer cancel()
	if err := inner.HandshakeContext(handshakeCtx); err != nil {
		return fmt.Errorf("inner Mewla Relay TLS handshake: %w", err)
	}
	handler := connector.handler
	if open.Alias != "" {
		handler = connector.pairingAdmissionHandler(ctx, candidate, open, streamOpened)
	}
	if client != nil {
		handler = withClientAddr(handler, client)
	} else {
		handler = withRelayed(handler)
	}
	keep = true
	return serveSingleConnection(ctx, inner, gated.handler(handler), connector.config.HTTPIdleTimeout)
}

// withRelayed marks requests of a client whose address the relay did not
// report, so they still read as relayed.
func withRelayed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		next.ServeHTTP(writer, request.WithContext(clientaddr.MarkRelayed(request.Context())))
	})
}

func withClientAddr(next http.Handler, client net.IP) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		next.ServeHTTP(writer, request.WithContext(clientaddr.With(request.Context(), client)))
	})
}

func (connector *Connector) serverTLSConfig() *tls.Config {
	if connector.config.TLSConfig != nil {
		return connector.config.TLSConfig
	}
	return connector.identity.ServerTLSConfig()
}

func (connector *Connector) pairingAdmissionHandler(
	ctx context.Context,
	candidate RelayCandidate,
	open linkproto.Message,
	streamOpened time.Time,
) http.Handler {
	var consumeOnce sync.Once
	var consumeErr error
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// One line per pairing says when the phone's request arrived, how long
		// the relay commit took and what was answered, so a pairing that looks
		// stuck on the phone can be placed on this side or the other.
		arrived := time.Since(streamOpened)
		var commit time.Duration
		recorder := &answerRecorder{ResponseWriter: writer}
		writer = recorder
		defer func() {
			logger.Info("relay pairing admission answered",
				slog.String("relay", candidate.Name),
				slog.String("method", request.Method),
				slog.String("path", request.URL.Path),
				slog.Duration("arrived", arrived.Round(time.Millisecond)),
				slog.Duration("commit", commit.Round(time.Millisecond)),
				slog.Int("status", recorder.status),
				slog.Int("bytes", recorder.bytes),
				slog.Duration("took", time.Since(streamOpened).Round(time.Millisecond)),
			)
		}()
		writer.Header().Set("Connection", "close")
		request.Close = true
		if request.Method != http.MethodPost || request.URL.Path != "/pair" {
			http.Error(
				writer,
				"This one-time Mewla Relay admission only accepts the pairing request. Scan the QR code again.",
				http.StatusForbidden,
			)
			return
		}
		consumeOnce.Do(func() {
			committing := time.Now()
			defer func() { commit = time.Since(committing) }()
			consumeErr = connector.consumeAdmission(ctx, candidate, open)
			if consumeErr != nil {
				logger.Warn("relay pairing admission was not committed", slog.String("relay", candidate.Name), applog.Err(consumeErr))
			}
		})
		if consumeErr != nil {
			http.Error(
				writer,
				"Mewla Relay pairing admission is unavailable or was already used. Scan a fresh QR code.",
				http.StatusUnauthorized,
			)
			return
		}
		connector.handler.ServeHTTP(writer, request)
	})
}

// registered holds the connectors registered with a relay now (a computer has
// one for its own relay.json and one for remote access).
var registered sync.Map

// TURN returns TURN credentials from a relay this computer is registered with
// now; an error when there is none, or none of them has TURN.
func TURN(ctx context.Context) (TURNCredentials, error) {
	err := errors.New("not registered with a relay")
	var found TURNCredentials
	registered.Range(func(key, _ any) bool {
		creds, e := key.(*Connector).TURN(ctx)
		if e != nil {
			err = e
			return true
		}
		found, err = creds, nil
		return false
	})
	return found, err
}

// TURN returns a fresh TURN credential from the relay this computer is
// registered with, for Screen's video when a viewer has no direct path. Each
// call asks the relay (one control exchange): a credential is good for a few
// allocations only, so each peer of each view gets its own. A relay without
// TURN, or no relay, is an error, remembered for a few minutes; Screen then
// offers direct paths only.
func (connector *Connector) TURN(ctx context.Context) (TURNCredentials, error) {
	now := time.Now()
	connector.turnMu.Lock()
	none := now.Before(connector.noTURN)
	connector.turnMu.Unlock()
	if none {
		return TURNCredentials{}, errors.New("this relay has no TURN")
	}
	connector.stateMu.RLock()
	current := connector.current
	connector.stateMu.RUnlock()
	if current == nil {
		return TURNCredentials{}, errors.New("not registered with a relay")
	}
	message, err := signedRequest(ctx, connector.auth, connector.identity.RouteID, connector.config, linkproto.TypeTURNRequest, 0)
	if err != nil {
		return TURNCredentials{}, err
	}
	response, err := controlExchange(ctx, connector.config, *current, message)
	if err != nil {
		return TURNCredentials{}, err
	}
	if response.Type != linkproto.TypeTURNCredentials || len(response.TURNURLs) == 0 || response.TURNUsername == "" {
		connector.turnMu.Lock()
		connector.noTURN = now.Add(5 * time.Minute)
		connector.turnMu.Unlock()
		if response.Type == linkproto.TypeError {
			return TURNCredentials{}, errors.New(response.Message)
		}
		return TURNCredentials{}, errors.New("relay returned invalid TURN credentials")
	}
	return TURNCredentials{URLs: response.TURNURLs, Username: response.TURNUsername, Password: response.TURNPassword, ExpiresAt: time.UnixMilli(response.ExpiresAtMS), MaxKbps: response.TURNMaxKbps}, nil
}

func (connector *Connector) consumeAdmission(
	ctx context.Context,
	candidate RelayCandidate,
	open linkproto.Message,
) error {
	message, err := signedRequest(
		ctx,
		connector.auth,
		connector.identity.RouteID,
		connector.config,
		linkproto.TypeAdmissionConsume,
		0,
	)
	if err != nil {
		return err
	}
	message.Alias = strings.ToLower(open.Alias)
	message.StreamID = strings.ToLower(open.StreamID)
	message.Signature = connector.auth.CreateLinkSignature(
		linkproto.SignaturePayload(message),
	)
	response, err := controlExchange(ctx, connector.config, candidate, message)
	if err != nil {
		return fmt.Errorf("relay admission commit: %w", err)
	}
	if response.Type == linkproto.TypeError {
		return errors.New(response.Message)
	}
	if response.Type != linkproto.TypeAdmissionConsumed ||
		response.RouteID != connector.identity.RouteID ||
		response.Alias != message.Alias ||
		response.StreamID != message.StreamID {
		return errors.New("relay returned an invalid admission commit")
	}
	return nil
}

func IssueAdmissions(
	ctx context.Context,
	config ConnectorConfig,
	authManager *auth.Manager,
	identity *TransportIdentity,
	ttl time.Duration,
) ([]AdmissionOffer, error) {
	normalized, err := normalizeConnectorConfig(config)
	if err != nil {
		return nil, err
	}
	if authManager == nil || identity == nil {
		return nil, errors.New("daemon auth and Mewla Relay transport identity are required")
	}
	if ttl <= 0 {
		return nil, errors.New("admission TTL must be positive")
	}

	offers := make([]AdmissionOffer, 0, len(normalized.Candidates))
	var failures []string
	for _, candidate := range normalized.Candidates {
		message, messageErr := signedRequest(
			ctx,
			authManager,
			identity.RouteID,
			normalized,
			linkproto.TypeAdmissionRequest,
			ttl,
		)
		var response linkproto.Message
		if messageErr == nil {
			response, messageErr = controlExchange(ctx, normalized, candidate, message)
		}
		if messageErr != nil {
			failures = append(failures, candidate.Name+": "+messageErr.Error())
			continue
		}
		if response.Type == linkproto.TypeError {
			failures = append(failures, candidate.Name+": "+response.Message)
			continue
		}
		if response.Type != linkproto.TypeAdmissionResponse ||
			!linkproto.IsOpaqueID(response.Alias, 16) {
			failures = append(failures, candidate.Name+": invalid admission response")
			continue
		}
		admissionHost := response.Alias + "." + candidate.ClientDomain
		stableHost := StableHost(normalized, identity, candidate)
		offers = append(offers, AdmissionOffer{
			RelayName:     candidate.Name,
			AdmissionHost: admissionHost,
			StableHost:    stableHost,
			AdmissionURL:  candidateURL(admissionHost, candidate.ClientPort),
			StableURL:     candidateURL(stableHost, candidate.ClientPort),
			ExpiresAt:     time.UnixMilli(response.ExpiresAtMS).UTC(),
		})
	}
	if len(offers) == 0 {
		sort.Strings(failures)
		return nil, fmt.Errorf("no relay issued an admission: %s", strings.Join(failures, "; "))
	}
	sort.Slice(offers, func(left, right int) bool {
		return offers[left].RelayName < offers[right].RelayName
	})
	return offers, nil
}

func registerRelay(
	ctx context.Context,
	config ConnectorConfig,
	candidate RelayCandidate,
	authManager *auth.Manager,
	identity *TransportIdentity,
) (*registeredRelay, error) {
	// Sign, which may refresh the hosted grant from the account service,
	// before dialing: the relay closes a control connection that has not
	// sent its request within its handshake timeout.
	message, err := signedRequest(
		ctx,
		authManager,
		identity.RouteID,
		config,
		linkproto.TypeRegister,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("%s registration: %w", candidate.Name, err)
	}
	startedAt := time.Now()
	conn, err := dialControl(ctx, config, candidate)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", candidate.Name, err)
	}
	err = linkproto.WriteMessage(conn, message)
	var response linkproto.Message
	if err == nil {
		response, err = linkproto.ReadMessage(conn)
	}
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%s registration: %w", candidate.Name, err)
	}
	if response.Type == linkproto.TypeError {
		_ = conn.Close()
		return nil, fmt.Errorf("%s registration: %s", candidate.Name, response.Message)
	}
	if response.Type != linkproto.TypeRegistered ||
		response.RouteID != identity.RouteID {
		_ = conn.Close()
		return nil, fmt.Errorf("%s registration returned an invalid response", candidate.Name)
	}
	_ = conn.SetDeadline(time.Time{})
	return &registeredRelay{
		candidate: candidate,
		conn:      conn,
		grant:     message.Grant,
		rtt:       time.Since(startedAt) + testRelayDelay(candidate),
	}, nil
}

// StableHost is the long-lived hostname phones store for this relay: the
// hosted label when the service assigned one, else the route ID.
func StableHost(config ConnectorConfig, identity *TransportIdentity, candidate RelayCandidate) string {
	if label := strings.TrimSpace(config.HostLabel); label != "" {
		return label + "." + candidate.ClientDomain
	}
	return identity.RouteID + "." + candidate.ClientDomain
}

func signedRequest(
	ctx context.Context,
	authManager *auth.Manager,
	routeID string,
	config ConnectorConfig,
	messageType string,
	ttl time.Duration,
) (linkproto.Message, error) {
	nonce, err := linkproto.RandomID(16)
	if err != nil {
		return linkproto.Message{}, err
	}
	grant := ""
	if config.Grant != nil {
		grant, err = config.Grant(ctx)
		if err != nil {
			return linkproto.Message{}, err
		}
	}
	message := linkproto.Message{
		Type:            messageType,
		ConnectorToken:  config.ConnectorToken,
		Grant:           grant,
		RouteID:         routeID,
		DaemonID:        authManager.DaemonID(),
		DaemonPublicKey: authManager.PublicKeyHex(),
		TimestampMS:     time.Now().UnixMilli(),
		Nonce:           nonce,
		TTLSeconds:      int64(ttl / time.Second),
	}
	message.Signature = authManager.CreateLinkSignature(
		linkproto.SignaturePayload(message),
	)
	return message, nil
}

// controlExchange sends one signed request on a fresh control connection
// and reads the relay's answer. The request is signed before dialing so a
// slow grant refresh never eats the relay's handshake timeout, and a failure
// names the step and time it took: a relay that closes without an answer
// otherwise surfaces as a bare EOF.
func controlExchange(
	ctx context.Context,
	config ConnectorConfig,
	candidate RelayCandidate,
	message linkproto.Message,
) (linkproto.Message, error) {
	startedAt := time.Now()
	conn, err := dialControl(ctx, config, candidate)
	if err != nil {
		return linkproto.Message{}, fmt.Errorf("connect to relay %s: %w", candidate.ControlAddress, err)
	}
	defer conn.Close()
	if err := linkproto.WriteMessage(conn, message); err != nil {
		return linkproto.Message{}, fmt.Errorf("send request to relay after %s: %w", elapsedSince(startedAt), err)
	}
	response, err := linkproto.ReadMessage(conn)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return linkproto.Message{}, fmt.Errorf("relay closed the connection without answering after %s (%w)", elapsedSince(startedAt), err)
	}
	if err != nil {
		return linkproto.Message{}, fmt.Errorf("read relay answer after %s: %w", elapsedSince(startedAt), err)
	}
	return response, nil
}

func elapsedSince(startedAt time.Time) time.Duration {
	return time.Since(startedAt).Round(10 * time.Millisecond)
}

func dialControl(
	ctx context.Context,
	config ConnectorConfig,
	candidate RelayCandidate,
) (*tls.Conn, error) {
	tlsConfig, err := candidateTLSConfig(candidate)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: config.ControlTimeout, KeepAlive: 30 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", candidate.ControlAddress)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, tlsConfig)
	handshakeCtx, cancel := context.WithTimeout(ctx, config.ControlTimeout)
	defer cancel()
	if err := conn.HandshakeContext(handshakeCtx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	if conn.ConnectionState().NegotiatedProtocol != linkproto.ControlALPN {
		_ = conn.Close()
		return nil, errors.New("relay did not negotiate Mewla Relay control protocol v2")
	}
	_ = conn.SetDeadline(time.Now().Add(config.ControlTimeout))
	return conn, nil
}

func candidateTLSConfig(candidate RelayCandidate) (*tls.Config, error) {
	roots := candidate.ControlRootCAs
	if roots == nil && candidate.ControlCAFile != "" {
		raw, err := os.ReadFile(candidate.ControlCAFile)
		if err != nil {
			return nil, fmt.Errorf("read relay CA file: %w", err)
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(raw) {
			return nil, errors.New("relay CA file contains no certificates")
		}
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: candidate.ControlServerName,
		RootCAs:    roots,
		NextProtos: []string{linkproto.ControlALPN},
	}, nil
}

func normalizeConnectorConfig(config ConnectorConfig) (ConnectorConfig, error) {
	config.ConnectorToken = strings.TrimSpace(config.ConnectorToken)
	config.HostLabel = strings.ToLower(strings.TrimSpace(config.HostLabel))
	switch {
	case config.ConnectorToken == "" && config.Grant == nil:
		return ConnectorConfig{}, errors.New("Mewla Relay connector token is required")
	case config.ConnectorToken != "" && len(config.ConnectorToken) < 32:
		return ConnectorConfig{}, errors.New("Mewla Relay connector token must contain at least 32 characters")
	case config.HostLabel != "" && !linkproto.IsHostLabel(config.HostLabel):
		return ConnectorConfig{}, errors.New("Mewla Relay host label is invalid")
	}
	if len(config.Candidates) == 0 {
		return ConnectorConfig{}, errors.New("at least one relay candidate is required")
	}
	if len(config.Candidates) > 16 {
		return ConnectorConfig{}, errors.New("at most 16 relay candidates are supported")
	}
	if config.ControlTimeout <= 0 {
		config.ControlTimeout = defaultControlTimeout
	}
	if config.ReconnectMax <= 0 {
		config.ReconnectMax = defaultReconnectMax
	}
	if config.MaxStreams <= 0 {
		config.MaxStreams = defaultMaxStreams
	}
	if config.HTTPIdleTimeout <= 0 {
		config.HTTPIdleTimeout = 2 * time.Minute
	}
	if config.KeepAliveInterval <= 0 {
		config.KeepAliveInterval = 15 * time.Second
	}
	if config.ReprobeInterval <= 0 {
		config.ReprobeInterval = defaultReprobeInterval
	}
	if config.ReprobeSettle <= 0 {
		config.ReprobeSettle = defaultReprobeSettle
	}
	if config.MoveDrain <= 0 {
		config.MoveDrain = defaultMoveDrain
	}
	if config.MaxUnproven <= 0 {
		config.MaxUnproven = defaultMaxUnprovenStreams
	}
	if config.UnprovenLifetime <= 0 {
		config.UnprovenLifetime = defaultUnprovenLifetime
	}
	seen := make(map[string]struct{})
	for index := range config.Candidates {
		candidate := &config.Candidates[index]
		candidate.Name = strings.TrimSpace(candidate.Name)
		candidate.ControlAddress = strings.TrimSpace(candidate.ControlAddress)
		candidate.ControlServerName = strings.TrimSpace(candidate.ControlServerName)
		candidate.ControlCAFile = strings.TrimSpace(candidate.ControlCAFile)
		candidate.ClientDomain = strings.ToLower(
			strings.TrimSuffix(strings.TrimSpace(candidate.ClientDomain), "."),
		)
		if candidate.Name == "" {
			candidate.Name = candidate.ControlAddress
		}
		if candidate.ControlAddress == "" ||
			candidate.ControlServerName == "" ||
			candidate.ClientDomain == "" {
			return ConnectorConfig{}, fmt.Errorf(
				"relay candidate %d requires control address, TLS server name, and client domain",
				index,
			)
		}
		if candidate.ClientPort <= 0 {
			candidate.ClientPort = 443
		}
		if candidate.ClientPort > 65535 {
			return ConnectorConfig{}, fmt.Errorf("relay candidate %q has an invalid client port", candidate.Name)
		}
		key := candidateKey(*candidate)
		if _, exists := seen[key]; exists {
			return ConnectorConfig{}, fmt.Errorf("duplicate relay candidate %q", candidate.Name)
		}
		seen[key] = struct{}{}
	}
	sort.Slice(config.Candidates, func(left, right int) bool {
		return candidateKey(config.Candidates[left]) < candidateKey(config.Candidates[right])
	})
	return config, nil
}

func candidateKey(candidate RelayCandidate) string {
	return candidate.Name + "\x00" + candidate.ControlAddress
}

func candidateURL(host string, port int) string {
	if port == 443 {
		return "wss://" + host + "/ws"
	}
	return "wss://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/ws"
}

func userFacingConnectorError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if len(message) > 240 {
		return message[:240]
	}
	return message
}

func (connector *Connector) setState(
	phase string,
	relay string,
	rtt time.Duration,
	lastError string,
) {
	connector.stateMu.Lock()
	connector.state = ConnectorState{
		Phase:       phase,
		Relay:       relay,
		LastError:   lastError,
		MeasuredRTT: rtt,
		ChangedAt:   time.Now().UTC(),
	}
	snapshot := connector.state
	connector.stateMu.Unlock()
	if connector.config.StateObserver != nil {
		connector.config.StateObserver(snapshot)
	}
}

type singleConnListener struct {
	conn     net.Conn
	once     sync.Once
	done     chan struct{}
	doneOnce sync.Once
}

func (listener *singleConnListener) Accept() (net.Conn, error) {
	var accepted net.Conn
	listener.once.Do(func() {
		accepted = &closeObservedConn{
			Conn:     listener.conn,
			done:     listener.done,
			doneOnce: &listener.doneOnce,
		}
	})
	if accepted != nil {
		return accepted, nil
	}
	<-listener.done
	return nil, net.ErrClosed
}

func (listener *singleConnListener) Close() error {
	listener.doneOnce.Do(func() { close(listener.done) })
	return listener.conn.Close()
}

func (listener *singleConnListener) Addr() net.Addr {
	return listener.conn.LocalAddr()
}

type closeObservedConn struct {
	net.Conn
	done     chan struct{}
	doneOnce *sync.Once
}

func (conn *closeObservedConn) Close() error {
	conn.doneOnce.Do(func() { close(conn.done) })
	return conn.Conn.Close()
}

func serveSingleConnection(
	ctx context.Context,
	conn net.Conn,
	handler http.Handler,
	idleTimeout time.Duration,
) error {
	listener := &singleConnListener{
		conn: conn,
		done: make(chan struct{}),
	}
	server := &http.Server{
		Handler:           connectionTLSHandler(conn, handler),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       idleTimeout,
	}
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-stop:
		}
	}()
	err := server.Serve(listener)
	close(stop)
	if errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// singleConnListener wraps the connection to observe Close, hiding *tls.Conn
// from net/http. Preserve actual inner TLS state, never forwarded headers.
func connectionTLSHandler(conn net.Conn, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inner, ok := conn.(*tls.Conn); ok {
			state := inner.ConnectionState()
			if state.HandshakeComplete {
				r.TLS = &state
			}
		}
		next.ServeHTTP(w, r)
	})
}

// answerRecorder remembers the status and size of what a handler answered.
type answerRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (recorder *answerRecorder) WriteHeader(status int) {
	if recorder.status == 0 {
		recorder.status = status
	}
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *answerRecorder) Write(data []byte) (int, error) {
	if recorder.status == 0 {
		recorder.status = http.StatusOK
	}
	written, err := recorder.ResponseWriter.Write(data)
	recorder.bytes += written
	return written, err
}

// Unwrap lets http.ResponseController reach the real writer.
func (recorder *answerRecorder) Unwrap() http.ResponseWriter { return recorder.ResponseWriter }

// wireTrace counts what crossed a stream's transport and says it once when the
// stream closes: bytes each way, when the last write left and how it ended.
type wireTrace struct {
	net.Conn
	name      string
	opened    time.Time
	mu        sync.Mutex
	read      int
	written   int
	lastWrite time.Duration
	writeErr  error
	readErr   error
	closed    bool
}

func newWireTrace(name string, conn net.Conn, opened time.Time) *wireTrace {
	return &wireTrace{Conn: conn, name: name, opened: opened}
}

func (trace *wireTrace) Read(p []byte) (int, error) {
	count, err := trace.Conn.Read(p)
	trace.mu.Lock()
	trace.read += count
	if err != nil && trace.readErr == nil {
		trace.readErr = err
	}
	trace.mu.Unlock()
	return count, err
}

func (trace *wireTrace) Write(p []byte) (int, error) {
	count, err := trace.Conn.Write(p)
	trace.mu.Lock()
	trace.written += count
	trace.lastWrite = time.Since(trace.opened)
	if err != nil && trace.writeErr == nil {
		trace.writeErr = err
	}
	trace.mu.Unlock()
	return count, err
}

func (trace *wireTrace) Close() error {
	trace.mu.Lock()
	first := !trace.closed
	trace.closed = true
	read, written, lastWrite, writeErr, readErr := trace.read, trace.written, trace.lastWrite, trace.writeErr, trace.readErr
	trace.mu.Unlock()
	if first {
		attrs := []any{
			slog.String("relay", trace.name),
			slog.Duration("open_for", time.Since(trace.opened).Round(time.Millisecond)),
			slog.Int("read_bytes", read),
			slog.Int("wrote_bytes", written),
			slog.Duration("last_write", lastWrite.Round(time.Millisecond)),
		}
		if readErr != nil {
			attrs = append(attrs, slog.String("read_err", applog.ErrorText(readErr)))
		}
		if writeErr != nil {
			attrs = append(attrs, slog.String("write_err", applog.ErrorText(writeErr)))
		}
		logger.Info("relay pairing stream closed", attrs...)
	}
	return trace.lingeringClose()
}

// pairingCloseLinger bounds how long a closed pairing stream waits for the
// phone to finish reading the answer.
var pairingCloseLinger = 3 * time.Second

// lingeringClose ends the stream the way TCP intends: say we are done, then
// wait for the other side to finish and close. The answer to a pairing is the
// last thing written on a stream that is torn down at once, and over the
// relay that abrupt teardown has reached phones as a bare close with the
// answer missing; the one-time code was spent and the phone waited a minute.
func (trace *wireTrace) lingeringClose() error {
	if writer, ok := trace.Conn.(interface{ CloseWrite() error }); ok {
		_ = writer.CloseWrite()
	}
	_ = trace.Conn.SetReadDeadline(time.Now().Add(pairingCloseLinger))
	_, _ = io.Copy(io.Discard, trace.Conn)
	return trace.Conn.Close()
}
