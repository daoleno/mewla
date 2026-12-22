// mewla-pictures serves Friends' pictures from a server near the people who
// look at them (the Hong Kong relay's host): a bounded copy of the pictures'
// public host, read-only, with no credentials. See package nearmedia; runbook:
// docs/internal/mewla-relay.md, "Pictures in Hong Kong".
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/nearmedia"
	"github.com/daoleno/mewla/daemon/proxyproto"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

var logger = applog.Component("pictures")

func main() {
	if err := run(os.Args[1:]); err != nil {
		applog.Fatal("pictures", "picture service stopped on an error", err)
	}
}

func run(args []string) error {
	var (
		config         nearmedia.Config
		dir            string
		hostname       string
		httpAddress    string
		tlsAddress     string
		proxyProtocol  bool
		checkURL       string
		maxConnections int
	)
	flags := flag.NewFlagSet("mewla-pictures", flag.ContinueOnError)
	flags.StringVar(&config.Origin, "origin", "https://friends-media.mewla.ai", "public host the pictures come from")
	flags.StringVar(&dir, "dir", "/var/lib/mewla-pictures", "directory for the copies and the certificate")
	flags.Int64Var(&config.MaxBytes, "max-bytes", 1<<30, "largest size of the copies on disk")
	flags.IntVar(&config.BytesPerSecond, "bytes-per-second", 6<<20, "bandwidth of all readers together")
	flags.IntVar(&maxConnections, "max-connections", 512, "connections open at a time")
	flags.StringVar(&hostname, "hostname", "", "public host name of the pictures here (for the certificate)")
	flags.StringVar(&httpAddress, "addr", ":8080", "plain HTTP listen address: /healthz, /stats, and the pictures for development")
	flags.StringVar(&tlsAddress, "tls-addr", "", "HTTPS listen address, certificate from Let's Encrypt by TLS-ALPN-01 (off when empty)")
	flags.BoolVar(&proxyProtocol, "proxy-protocol", false, "require a PROXY protocol v1 header on -tls-addr connections (only behind the relay's -sni-route-proxy-protocol)")
	flags.StringVar(&checkURL, "check", "", "check a health URL and exit")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if checkURL != "" {
		return checkHealth(checkURL)
	}
	if tlsAddress != "" && hostname == "" {
		return errors.New("-tls-addr needs -hostname")
	}
	config.Dir = filepath.Join(dir, "pictures")
	cache, err := nearmedia.New(config)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go cache.Run(ctx)

	inside := http.NewServeMux()
	inside.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cache.Stats())
	})
	inside.Handle("/", cache.Handler())
	errorsCh := make(chan error, 2)
	plainListener, err := net.Listen("tcp", httpAddress)
	if err != nil {
		return fmt.Errorf("listen -addr: %w", err)
	}
	servers := []*http.Server{newHTTPServer(inside)}
	go func() { errorsCh <- servers[0].Serve(plainListener) }()

	if tlsAddress != "" {
		certificates := filepath.Join(dir, "acme")
		if err := os.MkdirAll(certificates, 0o700); err != nil {
			return fmt.Errorf("create the certificate directory: %w", err)
		}
		manager := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(hostname),
			Cache:      autocert.DirCache(certificates),
		}
		raw, err := net.Listen("tcp", tlsAddress)
		if err != nil {
			return fmt.Errorf("listen -tls-addr: %w", err)
		}
		var listener net.Listener = &capped{Listener: raw, limit: int64(maxConnections)}
		if proxyProtocol {
			listener = &proxyproto.Listener{Listener: listener, Timeout: 5 * time.Second}
		}
		public := newHTTPServer(cache.Handler())
		public.TLSConfig = &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: manager.GetCertificate,
			NextProtos:     []string{"h2", "http/1.1", acme.ALPNProto},
		}
		servers = append(servers, public)
		go func() { errorsCh <- public.ServeTLS(listener, "", "") }()
	}
	logger.Info("picture service ready", slog.String("host", hostname), slog.String("origin", config.Origin), slog.Int("pictures", cache.Stats().Pictures))

	select {
	case <-ctx.Done():
	case err := <-errorsCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, server := range servers {
		_ = server.Shutdown(shutdown)
	}
	return nil
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ErrorLog:          log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second,
		// Scrolling on within a minute and a half needs no new handshake.
		IdleTimeout:    90 * time.Second,
		MaxHeaderBytes: 8 << 10,
	}
}

// capped closes connections beyond its limit at once: the reader then goes to
// the pictures' other address instead of waiting here.
type capped struct {
	net.Listener
	limit int64
	open  atomic.Int64
}

func (l *capped) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.open.Add(1) > l.limit {
			l.open.Add(-1)
			_ = conn.Close()
			continue
		}
		return &cappedConn{Conn: conn, listener: l}, nil
	}
}

type cappedConn struct {
	net.Conn
	listener *capped
	closed   atomic.Bool
}

func (c *cappedConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		c.listener.open.Add(-1)
	}
	return c.Conn.Close()
}

func checkHealth(url string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("picture service health check: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("picture service health check returned %s", response.Status)
	}
	return nil
}
