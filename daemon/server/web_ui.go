package server

import (
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/webui"
)

// parseWebOrigin canonicalizes a remote browser origin. Remote browsers cannot
// pin the daemon's Link certificate, so the origin must be https behind a
// proxy whose certificate the browser already trusts.
func parseWebOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("parse web origin: %w", err)
	}
	if parsed.Scheme != "https" || parsed.Hostname() == "" {
		return "", fmt.Errorf("web origin %q must be https://<host>", raw)
	}
	if parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("web origin %q must not include credentials, a path, a query or a fragment", raw)
	}
	host := strings.ToLower(parsed.Host)
	host = strings.TrimSuffix(host, ":443")
	return "https://" + host, nil
}

// SetAddressBook binds web admission to the daemon-owned, live-reloaded
// address book: its https entries are the remote web UI origins.
func (s *Server) SetAddressBook(book *addressbook.Store) { s.addresses = book }

func (s *Server) SetEnrollmentManager(manager *enrollment.Manager) { s.enrollments = manager }

// SetEnrollmentObserver is told about each new browser join request, so the
// daemon can show its number on this computer's terminal.
func (s *Server) SetEnrollmentObserver(observe func(enrollment.Request)) {
	s.enrollmentObserver = observe
}

// appRoute shares a path between a daemon API and a web app route, such as
// /resources and /browser. A browser loading the page (a GET that prefers
// HTML) on a web UI origin gets the app, so reload and deep links reopen it.
// The app's own requests never ask for HTML and keep the API.
func (s *Server) appRoute(webUI, api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept")
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && prefersHTML(r.Header.Get("Accept")) && s.webUIAdmitted(r) {
			webUI.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}

// prefersHTML reports whether an Accept header names text/html explicitly,
// at a quality no lower than JSON. Wildcards alone ("*/*") are API clients.
func prefersHTML(accept string) bool {
	html, json := -1.0, -1.0
	for _, part := range strings.Split(accept, ",") {
		mediaType, params, _ := strings.Cut(part, ";")
		quality := 1.0
		for _, param := range strings.Split(params, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if ok && strings.EqualFold(strings.TrimSpace(name), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
					quality = parsed
				}
			}
		}
		switch strings.ToLower(strings.TrimSpace(mediaType)) {
		case "text/html", "application/xhtml+xml":
			html = max(html, quality)
		case "application/json":
			json = max(json, quality)
		}
	}
	return html > 0 && html >= json
}

// SetWebUIFiles serves the web UI from files instead of the build embedded in
// this binary: the dev runner's daemon/webui/dist, which it rebuilds on a
// client/ edit without restarting the daemon. Set it before serving.
func (s *Server) SetWebUIFiles(files fs.FS) {
	s.webUIFiles = files
}

// webUIHandler serves the browser app only where the operator expects it:
// loopback clients addressing a loopback host, or an explicit web origin.
// Every daemon API keeps its own device authorization either way.
func (s *Server) webUIHandler() http.Handler {
	files := s.webUIFiles
	if files == nil {
		files = webui.Embedded()
	}
	assets := webui.Handler(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Admission vouches for the Host (a loopback host or a known address), so it
		// may be written into the policy below.
		origin, admitted := s.webUIOrigin(r)
		if !admitted {
			http.NotFound(w, r)
			return
		}
		header := w.Header()
		header.Set("Content-Security-Policy", webUIPolicy(origin, r.Host))
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cross-Origin-Opener-Policy", "same-origin")
		if isTerminalPageFile(r.URL.Path) {
			// The terminal's page runs in NSH's web view, a frame sandboxed to an opaque
			// origin: its faces and its VT (fetched, as fonts and WebAssembly are) are read
			// cross-origin. They are public build files, the same for everyone.
			header.Set("Access-Control-Allow-Origin", "*")
		}
		if isWebRuntimeModule(r.URL.Path) {
			// An agent's UI card runs in a frame sandboxed to an opaque origin
			// (client/ui/web/host.js), which imports NSH's web runtime from here: module
			// imports are read cross-origin. Public build files, the same for everyone.
			header.Set("Access-Control-Allow-Origin", "*")
		}
		assets.ServeHTTP(w, r)
	})
}

// webUIPolicy is the NSH client's policy.
func webUIPolicy(origin, host string) string {
	return strings.Join([]string{
		"default-src 'self'",
		// NSH's web runtime writes its import map as an inline script of blob:
		// URLs at run time, so neither a hash nor a nonce can name it. Never add a
		// hash, nonce or 'strict-dynamic' here: browsers then ignore 'unsafe-inline',
		// and NSH's web views (the terminal, Screen's viewer), srcdoc frames that
		// inherit this policy with an inline bridge, stop running.
		//
		// The page's own origin is named beside 'self' for those frames too: they are
		// sandboxed to an opaque origin, and WebKit (Safari) matches an inherited
		// 'self' against that origin, so without it the terminal's script, faces and
		// VT are refused there. Chromium and Firefox already allow exactly these loads.
		"script-src 'self' " + origin + " 'wasm-unsafe-eval' 'unsafe-inline' blob:",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob: https:",
		"font-src 'self' " + origin + " data:",
		"media-src 'self' data: blob: https:",
		"connect-src 'self' " + origin + " ws://" + host + " wss://" + host,
		"worker-src 'self' blob:",
		// Only an HTML file a Session wrote, served sandboxed under its own grant (session_page.go).
		"frame-src " + origin + sessionPagePrefix,
		"object-src 'none'",
		// The page names its files from the root (nsh.json web.base "/") and needs no <base>.
		"base-uri 'self'",
		"form-action 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}

// isTerminalPageFile reports whether path is one of the terminal page's own files under /terminal/
// (scripts/build-web-ui.sh): its script, its VT and its faces. /terminal/<id> is an app route.
func isTerminalPageFile(path string) bool {
	name, ok := strings.CutPrefix(path, "/terminal/")
	if !ok || strings.Contains(name, "/") {
		return false
	}
	return name == "terminal.js" || name == "mewla-vt.wasm" || (strings.HasPrefix(name, "MapleMono-") && strings.HasSuffix(name, ".ttf"))
}

// isWebRuntimeModule reports whether path is one of NSH's web runtime modules in the package
// (scripts/build-web-ui.sh): /nsh.<digest>.js and /browser.<digest>/<module>.js.
func isWebRuntimeModule(path string) bool {
	name := strings.TrimPrefix(path, "/")
	if dir, file, ok := strings.Cut(name, "/"); ok {
		return digestName(dir, "browser.", "") && file != "" && !strings.Contains(file, "/") && strings.HasSuffix(file, ".js")
	}
	return digestName(name, "nsh.", ".js")
}

// digestName reports whether name is prefix, a hex digest and suffix.
func digestName(name, prefix, suffix string) bool {
	digest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	digest, ok = strings.CutSuffix(digest, suffix)
	if !ok || digest == "" {
		return false
	}
	for _, c := range digest {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func (s *Server) webUIAdmitted(r *http.Request) bool {
	_, admitted := s.webUIOrigin(r)
	return admitted
}

// webUIOrigin is the origin the browser's page has (http on a loopback host, else
// the https address the Host names) and whether the web UI is served there.
func (s *Server) webUIOrigin(r *http.Request) (string, bool) {
	hostname := strings.ToLower(r.Host)
	if host, _, err := net.SplitHostPort(r.Host); err == nil {
		hostname = strings.ToLower(host)
	}
	hostname = strings.Trim(hostname, "[]")
	if hostname == "localhost" || net.ParseIP(hostname).IsLoopback() {
		return "http://" + strings.ToLower(r.Host), isLoopbackRemote(r.RemoteAddr)
	}
	return "https://" + strings.TrimSuffix(strings.ToLower(r.Host), ":443"), s.isKnownHTTPSHost(r.Host)
}

// servesWebOrigin reports whether a browser on origin is served the web UI:
// this daemon's own loopback http address (localhost, 127.x or ::1, on the
// port it listens on once it knows it), or an https address book entry.
// webUIOrigin serves the web UI on localhost as on 127.0.0.1, so a sign-in
// started there returns there.
func (s *Server) servesWebOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Hostname() == "" {
		return false
	}
	if parsed.Scheme == "http" {
		host := parsed.Hostname()
		if host != "localhost" && !net.ParseIP(host).IsLoopback() || origin != "http://"+strings.ToLower(parsed.Host) {
			return false
		}
		port, err := strconv.Atoi(parsed.Port())
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		own := s.webPort.Load()
		return own == 0 || int(own) == port
	}
	if canonical, err := parseWebOrigin(origin); err != nil || canonical != origin {
		return false
	}
	return s.addresses != nil && s.addresses.Contains(origin)
}

// isKnownHTTPSHost reports whether the request Host is an https address in
// the address book, such as a tunnel or proxy added with mewla address add.
func (s *Server) isKnownHTTPSHost(rawHost string) bool {
	requested := "https://" + strings.TrimSuffix(strings.ToLower(rawHost), ":443")
	return s.addresses != nil && s.addresses.Contains(requested)
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
}
