// mewla-mail is Mewla's hosted mail service for agents: SMTP in on its own
// domain, and an HTTPS API where each signed-in computer fetches the mail of
// its own mailboxes. It is its own process with its own database, apart from
// the account service and the relay (runbook: docs/internal/mewla-relay.md,
// "Mail for agents").
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/mailsvc"
	"github.com/daoleno/mewla/daemon/proxyproto"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		applog.Fatal("mail", "mail service stopped on an error", err)
	}
}

func run(args []string) error {
	var (
		domain        string
		databasePath  string
		grantKeyFile  string
		smtpAddress   string
		smtpHostname  string
		httpAddress   string
		tlsAddress    string
		apiHostname   string
		tlsCacheDir   string
		proxyProtocol bool
		checkURL      string
		maxMessage    int64
		retention     time.Duration
		operator      string
		standingKeep  time.Duration
	)
	flags := flag.NewFlagSet("mewla-mail", flag.ContinueOnError)
	flags.StringVar(&domain, "domain", "", "mail domain; addresses are <local>@<domain>")
	flags.StringVar(&databasePath, "db", "mail.db", "SQLite database path")
	flags.StringVar(&grantKeyFile, "grant-public-key-file", "", "file of hex Ed25519 account service keys, one per line, that sign route grants")
	flags.StringVar(&smtpAddress, "smtp-addr", ":25", "SMTP listen address (receiving only)")
	flags.StringVar(&smtpHostname, "smtp-hostname", "", "the server's name in SMTP (default mx.<domain>)")
	flags.StringVar(&httpAddress, "addr", ":8080", "plain HTTP listen address: /healthz, and the API for development")
	flags.StringVar(&tlsAddress, "tls-addr", "", "HTTPS listen address for the API, certificate from Let's Encrypt by TLS-ALPN-01 (off when empty)")
	flags.StringVar(&apiHostname, "api-hostname", "", "the API's host name (default api.<domain>)")
	flags.StringVar(&tlsCacheDir, "tls-cache", "", "certificate cache directory (default acme/ next to -db)")
	flags.BoolVar(&proxyProtocol, "proxy-protocol", false, "require a PROXY protocol v1 header on -tls-addr connections (only behind the relay's -sni-route-proxy-protocol)")
	flags.StringVar(&checkURL, "check", "", "check a health URL and exit")
	flags.Int64Var(&maxMessage, "max-message-bytes", mailsvc.DefaultMaxMessageBytes, "largest message accepted")
	flags.DurationVar(&retention, "retention", mailsvc.DefaultRetention, "how long a message no computer fetched is kept")
	flags.DurationVar(&standingKeep, "standing-retention", mailsvc.DefaultStandingRetention, "how long mail to postmaster@ and abuse@ is kept for the operator's computers")
	flags.StringVar(&operator, "operator-account", "", "Mewla account id of the service's operator: mail to postmaster@ and abuse@ goes to its computers (refused when empty)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if checkURL != "" {
		return checkHealth(checkURL)
	}
	domain = strings.ToLower(strings.Trim(strings.TrimSpace(domain), "."))
	if domain == "" {
		return errors.New("-domain is required")
	}
	if smtpHostname == "" {
		smtpHostname = "mx." + domain
	}
	if apiHostname == "" {
		apiHostname = "api." + domain
	}
	keys, err := loadGrantKeys(grantKeyFile)
	if err != nil {
		return err
	}
	store, err := mailsvc.OpenStore(databasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	service, err := mailsvc.New(mailsvc.Config{
		Store:           store,
		Domain:          domain,
		GrantKeys:       keys,
		MaxMessageBytes: maxMessage,
		Retention:       retention,

		StandingRetention: standingKeep,

		OperatorAccountID: strings.TrimSpace(operator),
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go service.RunMaintenance(ctx)

	var manager *autocert.Manager
	if tlsAddress != "" {
		if tlsCacheDir == "" {
			tlsCacheDir = filepath.Join(filepath.Dir(databasePath), "acme")
		}
		if err := os.MkdirAll(tlsCacheDir, 0o700); err != nil {
			return fmt.Errorf("create -tls-cache: %w", err)
		}
		manager = &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(apiHostname, smtpHostname),
			Cache:      autocert.DirCache(tlsCacheDir),
		}
	}

	errorsCh := make(chan error, 3)
	var servers []interface{ Shutdown(context.Context) error }

	plainListener, err := net.Listen("tcp", httpAddress)
	if err != nil {
		return fmt.Errorf("listen -addr: %w", err)
	}
	plain := newHTTPServer(service.Handler())
	servers = append(servers, plain)
	go func() { errorsCh <- plain.Serve(plainListener) }()

	if manager != nil {
		raw, err := net.Listen("tcp", tlsAddress)
		if err != nil {
			return fmt.Errorf("listen -tls-addr: %w", err)
		}
		listener := raw
		if proxyProtocol {
			listener = &proxyproto.Listener{Listener: raw, Timeout: 5 * time.Second}
		}
		public := newHTTPServer(service.Handler())
		public.ErrorLog = log.New(io.Discard, "", 0)
		tlsConfig := &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: manager.GetCertificate,
			NextProtos:     []string{"http/1.1", acme.ALPNProto},
		}
		servers = append(servers, public)
		go func() { errorsCh <- public.Serve(tls.NewListener(listener, tlsConfig)) }()
	}

	smtpListener, err := net.Listen("tcp", smtpAddress)
	if err != nil {
		return fmt.Errorf("listen -smtp-addr: %w", err)
	}
	var smtpTLS *tls.Config
	if manager != nil {
		smtpTLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			// Senders often send no SNI after STARTTLS: answer as the MX.
			GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				if hello.ServerName == "" {
					hello.ServerName = smtpHostname
				}
				return manager.GetCertificate(hello)
			},
		}
	}
	smtpServer := mailsvc.NewSMTPServer(service, mailsvc.SMTPConfig{Hostname: smtpHostname, TLS: smtpTLS})
	servers = append(servers, smtpServer)
	go func() { errorsCh <- smtpServer.Serve(mailsvc.LimitListener(smtpListener, 200, 10)) }()

	logger.Info("mail service ready",
		slog.String("domain", domain),
		slog.String("smtp", smtpListener.Addr().String()),
		slog.String("smtp_host", smtpHostname),
		slog.String("api", plainListener.Addr().String()),
		slog.String("tls", tlsAddress),
		slog.Int("grant_keys", len(keys)),
		slog.Bool("operator", strings.TrimSpace(operator) != ""),
	)
	select {
	case <-ctx.Done():
	case err := <-errorsCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			stop()
			return err
		}
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, server := range servers {
		_ = server.Shutdown(shutdown)
	}
	return nil
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// A held inbox request lasts up to 50 s, then sends its answer.
		WriteTimeout:   90 * time.Second,
		IdleTimeout:    90 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
}

func loadGrantKeys(path string) ([]ed25519.PublicKey, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("-grant-public-key-file is required")
	}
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
			return nil, fmt.Errorf("grant public key file line %d is not a hex Ed25519 public key", number+1)
		}
		keys = append(keys, ed25519.PublicKey(key))
	}
	if len(keys) == 0 {
		return nil, errors.New("grant public key file has no keys")
	}
	return keys, nil
}

func checkHealth(url string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("mail health check: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("mail health check returned %s", response.Status)
	}
	return nil
}
