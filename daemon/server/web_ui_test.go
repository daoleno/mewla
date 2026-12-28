package server

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/watcher"
)

func webUITestServer(t *testing.T, origins ...string) *Server {
	t.Helper()
	var index bytes.Buffer
	writer := gzip.NewWriter(&index)
	_, _ = writer.Write([]byte("<html>mewla</html>"))
	_ = writer.Close()
	s := &Server{webUIFiles: fstest.MapFS{"index.html.gz": {Data: index.Bytes()}}}
	s.SetAddressBook(testAddressBook(t, origins...))
	return s
}

func testAddressBook(t *testing.T, addresses ...string) *addressbook.Store {
	t.Helper()
	book, err := addressbook.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if _, err := book.Add(address, addressbook.SourceManual); err != nil {
			t.Fatal(err)
		}
	}
	return book
}

func serveWebUI(s *Server, host, remoteAddr string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = host
	request.RemoteAddr = remoteAddr
	recorder := httptest.NewRecorder()
	s.webUIHandler().ServeHTTP(recorder, request)
	return recorder
}

func TestWebUIServesLoopbackClientsOfLoopbackHosts(t *testing.T) {
	s := webUITestServer(t)
	for _, host := range []string{"127.0.0.1:9876", "localhost:9876", "[::1]:9876"} {
		response := serveWebUI(s, host, "127.0.0.1:50000")
		if response.Code != http.StatusOK || response.Body.String() != "<html>mewla</html>" {
			t.Fatalf("%s: status=%d body=%q", host, response.Code, response.Body.String())
		}
		policy := response.Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "connect-src 'self' http://"+host+" ws://"+host+" wss://"+host) ||
			!strings.Contains(policy, "frame-ancestors 'none'") ||
			!strings.Contains(policy, "frame-src http://"+host+"/session-page/;") ||
			// No <base> but the site's own: the page names its files from the root.
			!strings.Contains(policy, "base-uri 'self'") ||
			// NSH's runtime writes its import map inline, with blob: URLs.
			!strings.Contains(policy, "script-src 'self' http://"+host+" 'wasm-unsafe-eval' 'unsafe-inline' blob:") ||
			// Friends pictures and video come from the media host over https.
			!strings.Contains(policy, "img-src 'self' data: blob: https:") ||
			!strings.Contains(policy, "media-src 'self' data: blob: https:") {
			t.Fatalf("%s: policy = %q", host, policy)
		}
		// A hash, nonce or 'strict-dynamic' makes browsers ignore 'unsafe-inline': NSH's web views stop.
		for _, directive := range strings.Split(policy, ";") {
			if fields := strings.Fields(directive); len(fields) > 0 && fields[0] == "script-src" {
				for _, source := range fields[1:] {
					if strings.HasPrefix(source, "'sha") || strings.HasPrefix(source, "'nonce-") || source == "'strict-dynamic'" {
						t.Fatalf("%s: script-src has %s, which turns off 'unsafe-inline'", host, source)
					}
				}
			}
		}
	}
}

func TestWebUIIsNotServedToTheNetworkByDefault(t *testing.T) {
	s := webUITestServer(t)
	cases := []struct{ host, remote string }{
		{"192.168.1.20:9876", "192.168.1.30:50000"},
		// A LAN peer cannot claim a loopback Host header.
		{"127.0.0.1:9876", "192.168.1.30:50000"},
		// DNS rebinding presents a foreign name to a loopback socket.
		{"attacker.example:9876", "127.0.0.1:50000"},
	}
	for _, tc := range cases {
		if response := serveWebUI(s, tc.host, tc.remote); response.Code != http.StatusNotFound {
			t.Fatalf("host=%s remote=%s status=%d", tc.host, tc.remote, response.Code)
		}
	}
}

func TestWebUIServesHTTPSAddresses(t *testing.T) {
	origin, err := parseWebOrigin("https://Mewla.Example.ts.net:443/")
	if err != nil {
		t.Fatal(err)
	}
	if origin != "https://mewla.example.ts.net" {
		t.Fatalf("origin = %q", origin)
	}
	s := webUITestServer(t, origin)
	if response := serveWebUI(s, "mewla.example.ts.net", "127.0.0.1:50000"); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if response := serveWebUI(s, "other.example.ts.net", "127.0.0.1:50000"); response.Code != http.StatusNotFound {
		t.Fatalf("other origin status = %d", response.Code)
	}
}

func TestParseWebOriginRequiresBareHTTPSOrigins(t *testing.T) {
	for _, raw := range []string{
		"http://mewla.example.ts.net",
		"https://",
		"https://mewla.example.ts.net/app",
		"https://user@mewla.example.ts.net",
		"https://mewla.example.ts.net?x=1",
	} {
		if _, err := parseWebOrigin(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

const browserPageAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8"

func TestPrefersHTML(t *testing.T) {
	cases := map[string]bool{
		browserPageAccept:                   true,
		"text/html":                         true,
		"application/json;q=0.5, text/html": true,
		"":                                  false,
		"*/*":                               false,
		"application/json":                  false,
		"application/json, text/html;q=0.5": false,
		"text/html;q=0":                     false,
		"text/plain, */*;q=0.1":             false,
		"TEXT/HTML ; Q=0.9, application/json;q=0.8": true,
	}
	for accept, want := range cases {
		if got := prefersHTML(accept); got != want {
			t.Errorf("prefersHTML(%q) = %v, want %v", accept, got, want)
		}
	}
}

// Reloading /resources, /browser or /friends in the web app must reopen the page, while
// the app's own requests to the same paths keep the daemon API.
func TestAppRoutesServeTheWebUIToPageLoadsOnly(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(manager, watcher.New(time.Second), nil, nil, nil, nil, nil)
	srv.webUIFiles = webUITestServer(t).webUIFiles
	handler := srv.Handler()
	serve := func(method, path, accept, host, remote string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		request.Host = host
		request.RemoteAddr = remote
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	const loopbackHost, loopbackRemote = "127.0.0.1:9876", "127.0.0.1:50000"
	for _, path := range []string{"/resources", "/browser", "/friends", "/feed", "/resources?tab=processes"} {
		response := serve(http.MethodGet, path, browserPageAccept, loopbackHost, loopbackRemote)
		if response.Code != http.StatusOK || response.Body.String() != "<html>mewla</html>" {
			t.Fatalf("page load %s: status=%d body=%q", path, response.Code, response.Body.String())
		}
		if response.Header().Get("Content-Security-Policy") == "" || response.Header().Values("Vary")[0] != "Accept" {
			t.Fatalf("page load %s served without the web UI headers", path)
		}
	}
	// A Plugins sign-in in a browser comes back to /plugins with how it ended: the app's page loads
	// there (no file or API owns the path), and reads the query itself.
	for _, path := range []string{"/plugins?connected=n1&service=notion", "/plugins?plugin_error=denied"} {
		response := serve(http.MethodGet, path, browserPageAccept, loopbackHost, loopbackRemote)
		if response.Code != http.StatusOK || response.Body.String() != "<html>mewla</html>" || response.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("sign-in return %s: status=%d body=%q", path, response.Code, response.Body.String())
		}
	}
	apiCases := []struct{ method, path, accept, host, remote string }{
		// fetch() and API clients send */* or JSON.
		{http.MethodGet, "/resources", "", loopbackHost, loopbackRemote},
		{http.MethodGet, "/resources", "*/*", loopbackHost, loopbackRemote},
		{http.MethodGet, "/resources", "application/json", loopbackHost, loopbackRemote},
		// Browser requests are POSTs whatever they accept.
		{http.MethodPost, "/browser", browserPageAccept, loopbackHost, loopbackRemote},
		// Hosts outside the web UI never see the app.
		{http.MethodGet, "/resources", browserPageAccept, "192.168.1.20:9876", "192.168.1.30:50000"},
	}
	for _, tc := range apiCases {
		response := serve(tc.method, tc.path, tc.accept, tc.host, tc.remote)
		if response.Code == http.StatusOK || strings.Contains(response.Body.String(), "<html>") {
			t.Fatalf("%s %s accept=%q host=%s: status=%d body=%q", tc.method, tc.path, tc.accept, tc.host, response.Code, response.Body.String())
		}
	}
}

// NSH's web views are srcdoc frames with an opaque origin that inherit the page's policy; WebKit
// matches their inherited 'self' against that origin, so the page's own origin is named as well.
func TestPolicyNamesThePagesOriginForItsSandboxedFrames(t *testing.T) {
	s := webUITestServer(t, "https://mewla.example.ts.net")
	for host, origin := range map[string]string{
		"127.0.0.1:9876":           "http://127.0.0.1:9876",
		"localhost:9876":           "http://localhost:9876",
		"Mewla.Example.ts.net":     "https://mewla.example.ts.net",
		"mewla.example.ts.net:443": "https://mewla.example.ts.net",
	} {
		policy := serveWebUI(s, host, "127.0.0.1:50000").Header().Get("Content-Security-Policy")
		for _, directive := range strings.Split(policy, "; ") {
			name, _, _ := strings.Cut(directive, " ")
			named := slices.Contains(strings.Fields(directive), origin)
			if want := name == "script-src" || name == "font-src" || name == "connect-src"; named != want {
				t.Fatalf("%s: %q names %s: %v, want %v", host, directive, origin, named, want)
			}
		}
	}
	if policy := serveWebUI(s, "other.example.ts.net", "127.0.0.1:50000").Header().Get("Content-Security-Policy"); policy != "" {
		t.Fatalf("an unknown host got a policy: %q", policy)
	}
}

func TestTerminalPageFilesAreReadableFromTheTerminalsFrame(t *testing.T) {
	s := webUITestServer(t)
	for path, want := range map[string]string{
		"/terminal/terminal.js":              "*",
		"/terminal/mewla-vt.wasm":            "*",
		"/terminal/MapleMono-NF-Regular.ttf": "*",
		"/terminal/MapleMono-NF-Italic.ttf":  "*",
		"/terminal/worker-1":                 "",
		"/terminal/":                         "",
		"/terminal/sub/terminal.js":          "",
		"/terminal.js":                       "",
		"/assets/MapleMono-NF-Regular.ttf":   "",
		// NSH's web runtime, which a card's frame (an opaque origin) imports.
		"/nsh.9092e24391.js":           "*",
		"/browser.4e07050d7c/realm.js": "*",
		"/browser.4e07050d7c/a/b.js":   "",
		"/nsh-prefetch.ff4f135702.js":  "",
		"/nsh.9092e24391.wasm":         "",
		"/nsh.js":                      "",
		"/app.091ab18284.js":           "",
		"/browser.xyz/realm.js":        "",
		"/card/runtime.wasm":           "",
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Host = "127.0.0.1:9876"
		request.RemoteAddr = "127.0.0.1:50000"
		recorder := httptest.NewRecorder()
		s.webUIHandler().ServeHTTP(recorder, request)
		if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Fatalf("%s: Access-Control-Allow-Origin = %q, want %q", path, got, want)
		}
	}
}
