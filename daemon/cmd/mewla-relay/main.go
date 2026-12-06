package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/acmecert"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/relay"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		applog.Fatal("relay", "relay stopped on an error", err)
	}
}

func run(args []string) error {
	defaults := relay.DefaultConfig("")
	var clientAddress string
	var controlAddress string
	var operatorAddress string
	var certificateFile string
	var keyFile string
	var tokenEnvironment string
	var maxRoutes int
	var maxClients int
	var maxClientsPerRoute int
	var maxClientsPerRouteIP int
	var maxClientHandshakes int
	var maxConnectorHandshakes int
	var maxAdmissions int
	var maxAdmissionsPerRoute int
	var maxNonces int
	var maxPendingStreams int
	var maxRouteBindings int
	var maxClientHandshakesPerIP int
	var maxClientsPerIP int
	var maxConnectorHandshakesPerIP int
	var grantKeyFile string
	staticRoutes := sniRoutes{}
	var staticRouteProxyProtocol bool
	var handshakeTimeout time.Duration
	var attachTimeout time.Duration
	var idleTimeout time.Duration
	var sweepInterval time.Duration
	var checkURL string
	var turnPublicIP, turnUDP, turnTCP, turnTLS, turnTLSCert, turnTLSKey, turnSecretFile string
	var turnOnly, turnTLSProxy bool
	var turnMinPort, turnMaxPort uint
	var turnLimits relay.TURNLimits
	turnURLs := stringList{}
	var turnCert turnCertFlags

	flags := flag.NewFlagSet("mewla-relay", flag.ContinueOnError)
	flags.StringVar(&clientAddress, "client-addr", ":443", "raw L4 client listen address")
	flags.StringVar(&controlAddress, "control-addr", ":8443", "TLS connector control listen address")
	flags.StringVar(&operatorAddress, "operator-addr", "127.0.0.1:8080", "health and metrics listen address")
	flags.StringVar(&certificateFile, "tls-cert", "", "PEM certificate for the connector control listener")
	flags.StringVar(&keyFile, "tls-key", "", "PEM private key for the connector control listener")
	flags.StringVar(&tokenEnvironment, "connector-token-env", "MEWLA_LINK_CONNECTOR_TOKEN", "environment variable containing the shared connector token (optional with -grant-public-key-file)")
	flags.StringVar(&grantKeyFile, "grant-public-key-file", "", "file of hex Ed25519 account service keys, one per line, that sign hosted route grants")
	flags.Var(staticRoutes, "sni-route", "host=addr: pipe clients whose SNI is exactly host to the TCP address (repeatable)")
	flags.BoolVar(&staticRouteProxyProtocol, "sni-route-proxy-protocol", false, "send a PROXY protocol v1 header with the client address on -sni-route connections")
	flags.IntVar(&maxRoutes, "max-routes", defaults.MaxRoutes, "maximum concurrently registered routes")
	flags.IntVar(&maxClients, "max-clients", defaults.MaxClients, "maximum concurrent client streams")
	flags.IntVar(&maxClientsPerRoute, "max-clients-per-route", defaults.MaxClientsPerRoute, "maximum concurrent streams for one route")
	flags.IntVar(&maxClientsPerRouteIP, "max-clients-per-route-ip", 0, "maximum concurrent streams one source IP holds on one route (0: half of -max-clients-per-route)")
	flags.IntVar(&maxClientHandshakes, "max-client-handshakes", defaults.MaxClientHandshakes, "maximum concurrent client routing handshakes")
	flags.IntVar(&maxConnectorHandshakes, "max-connector-handshakes", defaults.MaxConnectorHandshakes, "maximum concurrent connector TLS/auth handshakes")
	flags.IntVar(&maxAdmissions, "max-admissions", defaults.MaxAdmissions, "maximum unexpired one-time admissions")
	flags.IntVar(&maxAdmissionsPerRoute, "max-admissions-per-route", defaults.MaxAdmissionsPerRoute, "maximum unexpired admissions for one route")
	flags.IntVar(&maxNonces, "max-nonces", defaults.MaxNonces, "maximum retained connector replay nonces")
	flags.IntVar(&maxPendingStreams, "max-pending-streams", defaults.MaxPendingStreams, "maximum streams awaiting connector attachment")
	flags.IntVar(&maxRouteBindings, "max-route-bindings", defaults.MaxRouteBindings, "maximum remembered route to daemon key bindings")
	flags.IntVar(&maxClientHandshakesPerIP, "max-client-handshakes-per-ip", defaults.MaxClientHandshakesPerIP, "maximum concurrent client routing handshakes from one source IP (IPv6 /64)")
	flags.IntVar(&maxClientsPerIP, "max-clients-per-ip", defaults.MaxClientsPerIP, "maximum concurrent client streams from one source IP (IPv6 /64)")
	flags.IntVar(&maxConnectorHandshakesPerIP, "max-connector-handshakes-per-ip", defaults.MaxConnectorHandshakesPerIP, "maximum concurrent connector handshakes from one source IP (IPv6 /64)")
	flags.DurationVar(&handshakeTimeout, "handshake-timeout", defaults.HandshakeTimeout, "maximum time to receive routing SNI or connector auth")
	flags.DurationVar(&attachTimeout, "attach-timeout", defaults.AttachTimeout, "maximum time for a connector to attach a stream")
	flags.DurationVar(&idleTimeout, "idle-timeout", defaults.IdleTimeout, "idle timeout only when neither stream direction makes progress")
	flags.DurationVar(&sweepInterval, "sweep-interval", defaults.SweepInterval, "expired control-state cleanup interval")
	flags.StringVar(&checkURL, "check", "", "check an existing relay health URL and exit")
	flags.StringVar(&turnPublicIP, "turn-public-ip", "", "serve TURN for Screen's video: the relay's public IPv4 address (TURN is off without it)")
	flags.StringVar(&turnUDP, "turn-udp-addr", ":3478", "TURN UDP listen address")
	flags.StringVar(&turnTCP, "turn-tcp-addr", ":3478", "TURN TCP listen address (empty: none)")
	flags.StringVar(&turnTLS, "turn-tls-addr", "", "TURN TLS listen address, such as 127.0.0.1:5349 behind -sni-route turn.<host>=127.0.0.1:5349 so it shares port 443 (empty: none)")
	flags.StringVar(&turnTLSCert, "turn-tls-cert", "", "PEM certificate for TURN TLS (default: -tls-cert)")
	flags.StringVar(&turnTLSKey, "turn-tls-key", "", "PEM private key for TURN TLS (default: -tls-key)")
	flags.Var(&turnURLs, "turn-url", "a TURN URL computers and phones are told, such as turn:relay.example:3478?transport=udp (repeatable); the relay then issues TURN credentials")
	flags.StringVar(&turnSecretFile, "turn-secret-file", "", "the secret TURN credentials are signed with, shared by the relay that issues them and the TURN server (at least 32 bytes, hex or raw); required for TURN")
	flags.BoolVar(&turnTLSProxy, "turn-tls-proxy-protocol", false, "TURN TLS connections start with a PROXY v1 header (they come through a relay's -sni-route with -sni-route-proxy-protocol)")
	flags.BoolVar(&turnOnly, "turn-only", false, "serve TURN only (a separate process from the relay, sharing -turn-secret-file)")
	flags.UintVar(&turnMinPort, "turn-min-port", 49152, "lowest UDP port of relayed addresses")
	flags.UintVar(&turnMaxPort, "turn-max-port", 65535, "highest UDP port of relayed addresses")
	flags.IntVar(&turnLimits.Kbps, "turn-kbps", 8000, "most one allocation relays each way, in kbit/s; computers keep their video under it")
	flags.IntVar(&turnLimits.TotalKbps, "turn-total-kbps", 400000, "most all allocations relay together each way, in kbit/s")
	flags.IntVar(&turnLimits.Allocations, "turn-allocations", 512, "maximum TURN allocations in all")
	flags.IntVar(&turnLimits.AllocationsPerRoute, "turn-allocations-per-route", 32, "maximum TURN allocations of one computer and its viewers")
	flags.IntVar(&turnLimits.AllocationsPerCredential, "turn-allocations-per-credential", 4, "maximum TURN allocations of one credential")
	flags.IntVar(&turnLimits.Conns, "turn-conns", 512, "maximum TCP and TLS connections to the TURN server")
	flags.IntVar(&turnLimits.ConnsPerIP, "turn-conns-per-ip", 16, "maximum TCP and TLS connections to the TURN server from one address")
	turnCert.register(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	operatorSet := false
	flags.Visit(func(f *flag.Flag) { operatorSet = operatorSet || f.Name == "operator-addr" })
	if turnCert.renewOnly {
		return runTURNCertRenewer(turnCert, turnTLSCert, turnTLSKey)
	}
	if strings.TrimSpace(turnCert.dir) != "" {
		// The TURN server never holds the DNS credential: a separate
		// -turn-cert-renew process renews, and this one reads its directory.
		return errors.New("-turn-tls-acme-dir is for -turn-cert-renew; a TURN server reads that directory with -turn-tls-cert-dir")
	}

	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if strings.TrimSpace(checkURL) != "" {
		client := &http.Client{Timeout: 3 * time.Second}
		response, err := client.Get(checkURL)
		if err != nil {
			return fmt.Errorf("relay health check: %w", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("relay health check returned %s", response.Status)
		}
		return nil
	}
	var grantKeys []ed25519.PublicKey
	if strings.TrimSpace(grantKeyFile) != "" {
		keys, err := loadGrantKeys(grantKeyFile)
		if err != nil {
			return err
		}
		grantKeys = keys
	}
	connectorToken := strings.TrimSpace(os.Getenv(strings.TrimSpace(tokenEnvironment)))
	if !turnOnly && connectorToken == "" && len(grantKeys) == 0 {
		return fmt.Errorf(
			"connector token environment variable %s is empty and no -grant-public-key-file is set",
			tokenEnvironment,
		)
	}
	var turnSecret []byte
	var turnServer *relay.TURNServer
	var turnWatcher *acmecert.Watcher
	if turnSecretFile != "" {
		secret, err := relay.ReadTURNSecret(turnSecretFile)
		if err != nil {
			return err
		}
		turnSecret = secret
	}
	if strings.TrimSpace(turnPublicIP) != "" {
		if turnSecret == nil {
			return errors.New("-turn-public-ip needs -turn-secret-file")
		}
		if turnMinPort == 0 || turnMaxPort > 65535 || turnMinPort > turnMaxPort {
			return fmt.Errorf("-turn-min-port %d and -turn-max-port %d are not a port range", turnMinPort, turnMaxPort)
		}
		ip := net.ParseIP(strings.TrimSpace(turnPublicIP)).To4()
		if ip == nil {
			return fmt.Errorf("-turn-public-ip %q is not an IPv4 address", turnPublicIP)
		}
		var watcher *acmecert.Watcher
		if dir := strings.TrimSpace(turnCert.certDir); dir != "" {
			if strings.TrimSpace(turnTLS) == "" {
				return errors.New("-turn-tls-cert-dir needs -turn-tls-addr")
			}
			w, err := acmecert.NewWatcher(dir, turnTLSCert, turnTLSKey, time.Minute)
			if err != nil {
				return err
			}
			watcher = w
		}
		started, err := startTURN(relay.TURNConfig{
			PublicIP: ip, UDPAddr: turnUDP, TCPAddr: turnTCP, TLSAddr: turnTLS, ProxyProtocol: turnTLSProxy,
			Secret: turnSecret, MinPort: uint16(turnMinPort), MaxPort: uint16(turnMaxPort), Limits: turnLimits,
		}, turnTLSCert, turnTLSKey, certificateFile, keyFile, watcher)
		switch {
		case err == nil:
			defer started.Close()
			turnServer, turnWatcher = started, watcher
			if watcher != nil {
				watchCtx, stopWatch := context.WithCancel(context.Background())
				defer stopWatch()
				go watcher.Run(watchCtx)
				hup := make(chan os.Signal, 1)
				signal.Notify(hup, syscall.SIGHUP)
				defer signal.Stop(hup)
				go func() {
					for range hup {
						turnLogger.Info("reading the TLS certificate again", slog.String("reason", "SIGHUP"))
						watcher.Reload()
					}
				}()
			}
		case turnOnly:
			return err
		default:
			// The relay carries every computer's remote access: it runs on
			// without TURN rather than not at all.
			turnLogger.Warn("TURN is not serving, the relay runs without it", applog.Err(err))
		}
	}
	if turnOnly {
		if strings.TrimSpace(turnPublicIP) == "" {
			return errors.New("-turn-only needs -turn-public-ip")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		// Health and metrics only when asked for: on a host network the
		// default address is the host's own loopback port.
		if operatorSet {
			listener, err := net.Listen("tcp", operatorAddress)
			if err != nil {
				return fmt.Errorf("listen for operator probes: %w", err)
			}
			operator := &http.Server{Handler: turnOperatorHandler(turnServer, turnWatcher), ReadHeaderTimeout: 5 * time.Second}
			go func() { _ = operator.Serve(listener) }()
			defer operator.Close()
			turnLogger.Info("operator health and metrics listening", slog.String("addr", listener.Addr().String()))
		}
		logger.Info("relay ready", slog.String("mode", "turn only"))
		<-ctx.Done()
		return nil
	}
	var turnIssuer *relay.TURNIssuer
	if len(turnURLs) > 0 {
		if turnSecret == nil {
			return errors.New("-turn-url needs -turn-secret-file")
		}
		issuer, err := relay.NewTURNIssuer(turnSecret, turnURLs, 0, turnLimits.Kbps)
		if err != nil {
			return err
		}
		turnIssuer = issuer
	}
	server, err := relay.New(relay.Config{
		TURN:                     turnIssuer,
		ConnectorToken:           connectorToken,
		GrantKeys:                grantKeys,
		StaticRoutes:             staticRoutes,
		StaticRouteProxyProtocol: staticRouteProxyProtocol,
		MaxRoutes:                maxRoutes,
		MaxClients:               maxClients,
		MaxClientsPerRoute:       maxClientsPerRoute,
		MaxClientsPerRouteIP:     maxClientsPerRouteIP,
		MaxClientHandshakes:      maxClientHandshakes,
		MaxConnectorHandshakes:   maxConnectorHandshakes,
		MaxAdmissions:            maxAdmissions,
		MaxAdmissionsPerRoute:    maxAdmissionsPerRoute,
		MaxNonces:                maxNonces,
		MaxPendingStreams:        maxPendingStreams,
		MaxRouteBindings:         maxRouteBindings,

		MaxClientHandshakesPerIP:    maxClientHandshakesPerIP,
		MaxClientsPerIP:             maxClientsPerIP,
		MaxConnectorHandshakesPerIP: maxConnectorHandshakesPerIP,

		HandshakeTimeout: handshakeTimeout,
		AttachTimeout:    attachTimeout,
		IdleTimeout:      idleTimeout,
		AuthMaxAge:       defaults.AuthMaxAge,
		MaxAdmissionTTL:  defaults.MaxAdmissionTTL,
		SweepInterval:    sweepInterval,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(certificateFile) == "" || strings.TrimSpace(keyFile) == "" {
		return errors.New("-tls-cert and -tls-key are required")
	}
	certificate, err := tls.LoadX509KeyPair(certificateFile, keyFile)
	if err != nil {
		return fmt.Errorf("load control TLS identity: %w", err)
	}

	clientListener, err := net.Listen("tcp", clientAddress)
	if err != nil {
		return fmt.Errorf("listen for Mewla Relay clients: %w", err)
	}
	defer clientListener.Close()
	controlTCP, err := net.Listen("tcp", controlAddress)
	if err != nil {
		return fmt.Errorf("listen for Mewla Relay connectors: %w", err)
	}
	defer controlTCP.Close()
	controlListener := tls.NewListener(controlTCP, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{certificate},
		NextProtos:   []string{linkproto.ControlALPN},
	})

	operatorListener, err := net.Listen("tcp", operatorAddress)
	if err != nil {
		return fmt.Errorf("listen for operator probes: %w", err)
	}
	defer operatorListener.Close()
	operatorServer := &http.Server{
		Handler:           server.OperatorHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errorsCh := make(chan error, 2)
	go func() {
		errorsCh <- server.Serve(ctx, clientListener, controlListener)
	}()
	go func() {
		errorsCh <- operatorServer.Serve(operatorListener)
	}()

	authModes := make([]string, 0, 2)
	if connectorToken != "" {
		authModes = append(authModes, "token")
	}
	if len(grantKeys) > 0 {
		authModes = append(authModes, "hosted")
	}
	logger.Info("relay ready",
		slog.String("client", clientListener.Addr().String()),
		slog.String("control", controlTCP.Addr().String()),
		slog.String("operator", operatorListener.Addr().String()),
		slog.Int("protocol", int(linkproto.CurrentVersion)),
		slog.String("auth", strings.Join(authModes, "+")),
		slog.Int("grant_keys", len(grantKeys)),
		slog.Int("sni_routes", len(staticRoutes)),
	)
	select {
	case <-ctx.Done():
	case err := <-errorsCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) &&
			!errors.Is(err, net.ErrClosed) &&
			!errors.Is(err, context.Canceled) {
			stop()
			return err
		}
	}
	stop()
	shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = operatorServer.Shutdown(shutdownContext)
	return nil
}

// sniRoutes collects repeatable -sni-route host=addr flags.
type sniRoutes map[string]string

func (routes sniRoutes) String() string {
	return fmt.Sprintf("%d routes", len(routes))
}

func (routes sniRoutes) Set(value string) error {
	host, address, ok := strings.Cut(value, "=")
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	address = strings.TrimSpace(address)
	if !ok || host == "" || address == "" {
		return errors.New("want host=addr")
	}
	if _, exists := routes[host]; exists {
		return fmt.Errorf("duplicate SNI route for %s", host)
	}
	routes[host] = address
	return nil
}

func loadGrantKeys(path string) ([]ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read grant public key file: %w", err)
	}
	var keys []ed25519.PublicKey
	for number, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, err := hex.DecodeString(line)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, fmt.Errorf(
				"grant public key file line %d is not a hex Ed25519 public key",
				number+1,
			)
		}
		keys = append(keys, ed25519.PublicKey(key))
	}
	if len(keys) == 0 {
		return nil, errors.New("grant public key file has no keys")
	}
	return keys, nil
}

type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(value string) error {
	*l = append(*l, strings.TrimSpace(value))
	return nil
}

// startTURN starts the TURN server, its TLS identity from -turn-tls-cert/-key
// or else the relay's own.
func startTURN(config relay.TURNConfig, certFile, keyPath, relayCert, relayKey string, watcher *acmecert.Watcher) (*relay.TURNServer, error) {
	if strings.TrimSpace(config.TLSAddr) != "" && watcher != nil {
		// Renewed in place: new connections get the new certificate, open
		// ones keep theirs.
		config.TLS = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: watcher.GetCertificate}
	} else if strings.TrimSpace(config.TLSAddr) != "" {
		if certFile == "" {
			certFile, keyPath = relayCert, relayKey
		}
		cert, err := tls.LoadX509KeyPair(certFile, keyPath)
		if err != nil {
			return nil, fmt.Errorf("load TURN TLS identity: %w", err)
		}
		config.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}
	}
	return relay.StartTURN(config)
}
