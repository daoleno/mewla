package server

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/statedir"
)

// An HTML file a Session wrote, shown as a page: served by URL under a signed grant for
// its folder, never pasted into the app. Threat model: the page is untrusted (an agent can
// be talked into writing anything). It runs its scripts and loads public https resources,
// and reads the files of its own folder downward while the grant lasts; it never gets the
// daemon's or the app's origin (every response is a CSP sandbox without allow-same-origin),
// its requests are confined to the grant's path and https, and it cannot frame or navigate
// the app. The storage its opaque origin is refused (localStorage, sessionStorage, cookies) it
// gets in memory from a script served at the top of each of its HTML files; what it puts in
// localStorage the daemon keeps for that file (session_page_store.go).
const (
	sessionPagePrefix = "/session-page/"
	// A page's later loads (a chart's data, a tab's script) come while the person reads it.
	sessionPageGrantTTL = 30 * time.Minute
	// The bound of what is read whole: an HTML file, held and copied by this daemon to add its scripts, and the
	// scripts and stylesheets a browser holds to parse (pages inline their libraries and data; a Plotly report is
	// 3 to 5 MB). Every other file, a film or a download, streams from disk in Range requests and has no bound.
	maxSessionPageFileBytes = 64 << 20
	sessionPageGrantPurpose = "mewla-session-page-grant"
)

var (
	errSessionPageNotHTML   = errors.New("Session file is not an HTML page")
	errSessionPageForbidden = errors.New("not reachable from this page")
)

// sessionPageGrant is what a page's URL carries, signed by the daemon: the folder it may
// read (Siblings) or only its own file, for one paired device, until it expires.
type sessionPageGrant struct {
	Version  int    `json:"v"`
	DaemonID string `json:"daemon"`
	DeviceID string `json:"device"`
	Root     string `json:"root"`
	Entry    string `json:"entry"`
	Siblings bool   `json:"siblings"`
	// Copied: the page is on another computer, served from this one's copy of it, so it has no files beside it.
	Copied bool `json:"copied,omitempty"`
	// Store names the file whose localStorage the page keeps (sessionPageStoreIdentity).
	Store       string `json:"store,omitempty"`
	ExpiresAtMS int64  `json:"exp"`
}

// handleSessionPageGrant signs a grant for an HTML file of a live Session (device-signed,
// as the file capability): its URL path, relative to the daemon, and when it lapses.
func (s *Server) handleSessionPageGrant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	device, ok := s.authenticateRequest(w, r, sessionFileAuthPurpose)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSessionFileCapabilityBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request sessionFileCapabilityRequest
	if err := decoder.Decode(&request); err != nil || ensureJSONBodyEnded(decoder) != nil {
		http.Error(w, "invalid Session page request", http.StatusBadRequest)
		return
	}
	raw := clientMessage{
		WorkerID:       request.WorkerID,
		ProcessID:      request.ProcessID,
		StartedAt:      json.RawMessage(strconv.FormatInt(request.StartedAt, 10)),
		Path:           request.Path,
		FileGeneration: request.Generation,
	}
	resolved, err := s.resolveCurrentSessionFile(raw)
	if err != nil {
		writeSessionFileHTTPError(w, err)
		return
	}
	defer resolved.file.Close()
	if strings.TrimSpace(raw.FileGeneration) == "" || raw.FileGeneration != resolved.generation {
		writeSessionFileHTTPError(w, fmt.Errorf("%w; refresh the preview", errSessionFileChanged))
		return
	}
	if !isSessionPageFile(resolved) {
		http.Error(w, errSessionPageNotHTML.Error(), http.StatusUnsupportedMediaType)
		return
	}
	if resolved.info.Size() > maxSessionPageFileBytes {
		writeSessionFileHTTPError(w, errSessionFileTooLarge)
		return
	}
	entry := resolved.canonicalPath
	// A page of a Session on another computer: its path is that computer's, never looked up on this disk. The page
	// itself is served from the copy just made of it; the files beside it stay where they are.
	computer := s.remoteWorkerComputer(strings.TrimSpace(request.WorkerID))
	copied := computer != ""
	// Before entry becomes the local copy's path: the store belongs to the file where it is.
	store := sessionPageStoreIdentity(computer, resolved.canonicalPath)
	if copied {
		local, ok := resolved.file.(*os.File)
		if !ok {
			writeSessionFileHTTPError(w, errSessionFileTooLarge)
			return
		}
		if entry, err = filepath.EvalSymlinks(local.Name()); err != nil {
			writeSessionFileHTTPError(w, errSessionFileMissing)
			return
		}
	}
	root := filepath.Dir(entry)
	grant := sessionPageGrant{
		Version:     1,
		DaemonID:    s.auth.DaemonID(),
		DeviceID:    device.ID,
		Root:        root,
		Entry:       filepath.Base(entry),
		Siblings:    !copied && sessionPageServesFolder(root, s.auth.StorageDir()),
		Copied:      copied,
		Store:       store,
		ExpiresAtMS: s.sessionFileCapabilityNow().Add(sessionPageGrantTTL).UnixMilli(),
	}
	token, err := s.signSessionPageGrant(grant)
	if err != nil {
		http.Error(w, "failed to create Session page grant", http.StatusInternalServerError)
		return
	}
	s.writeJSONWithAssertion(w, http.StatusOK, sessionPageGrantPurpose, map[string]any{
		"version":       1,
		"path":          sessionPagePrefix + token + "/" + url.PathEscape(grant.Entry),
		"expires_at_ms": grant.ExpiresAtMS,
	})
}

// isSessionPageFile: an HTML file the preview reads as text (UTF-8, no binary marker).
func isSessionPageFile(resolved *resolvedSessionFile) bool {
	return resolved != nil && resolved.kind == "text" && isSessionPageHTML(resolved.canonicalPath)
}

// sessionPageServesFolder says whether a page in root may read the files beside it. Not where
// the folder downward is the account's or the daemon's private ground: the filesystem root, the
// home folder or a folder holding it, the state root or a folder holding it, and the state root's
// own files (identity, paired devices, credentials) but for the folders agents write pages in.
// stateDirs are the ones this daemon uses besides the state root (`-state-dir`).
func sessionPageServesFolder(root string, stateDirs ...string) bool {
	root = filepath.Clean(root)
	if filepath.Dir(root) == root {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	home = statedir.Canonical(home)
	if pathWithin(home, root) {
		return false
	}
	for _, state := range append(stateDirs, statedir.Default(home)) {
		state = statedir.Canonical(state)
		if pathWithin(state, root) || (pathWithin(root, state) && !sessionPageFolderOfAgents(root, state)) {
			return false
		}
	}
	return true
}

// sessionPageFolderOfAgents: root is in one of the folders of a state directory that agents write pages in.
func sessionPageFolderOfAgents(root, state string) bool {
	for _, open := range []string{filepath.Join("brain", "workspace"), "worktrees", "t"} {
		if pathWithin(root, filepath.Join(state, open)) {
			return true
		}
	}
	return false
}

// pathWithin reports whether path is ancestor itself or below it.
func pathWithin(path, ancestor string) bool {
	path, ancestor = filepath.Clean(path), filepath.Clean(ancestor)
	if path == ancestor {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(ancestor, string(filepath.Separator))+string(filepath.Separator))
}

func (s *Server) signSessionPageGrant(grant sessionPageGrant) (string, error) {
	payload, err := json.Marshal(grant)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload) + "." + s.auth.CreateSessionPageSignature(payload), nil
}

// verifySessionPageGrant: the token's grant, signed by this daemon for a device still paired, not expired.
func (s *Server) verifySessionPageGrant(token string) (sessionPageGrant, error) {
	return s.sessionPageGrantWithin(token, 0)
}

// sessionPageGrantWithin is verifySessionPageGrant that also takes a grant expired no longer than grace ago.
func (s *Server) sessionPageGrantWithin(token string, grace time.Duration) (sessionPageGrant, error) {
	var grant sessionPageGrant
	encoded, signature, ok := strings.Cut(token, ".")
	if !ok || encoded == "" || signature == "" {
		return grant, errors.New("invalid Session page grant")
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return grant, errors.New("invalid Session page grant")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&grant); err != nil || grant.Version != 1 {
		return grant, errors.New("invalid Session page grant")
	}
	if err := s.auth.VerifySessionPageSignature(grant.DeviceID, payload, signature); err != nil {
		return grant, err
	}
	if grant.DaemonID != s.auth.DaemonID() || grant.Root == "" || grant.Entry == "" {
		return grant, errors.New("invalid Session page grant")
	}
	now := s.sessionFileCapabilityNow()
	expires := time.UnixMilli(grant.ExpiresAtMS)
	if !now.Before(expires.Add(grace)) || expires.After(now.Add(sessionPageGrantTTL+time.Second)) {
		return grant, errors.New("expired Session page grant")
	}
	return grant, nil
}

// handleSessionPage serves /session-page/<grant>/<path below the page's folder>.
func (s *Server) handleSessionPage(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.EscapedPath(), sessionPagePrefix)
	token, escaped, _ := strings.Cut(rest, "/")
	// Every answer, a refusal too, is sandboxed: nothing served here runs with the daemon's origin.
	setSessionPageHeaders(w, r.Host, sessionPagePrefix+token+"/")
	if escaped == sessionPageStorePath && r.Method == http.MethodPost {
		s.handleSessionPageStore(w, r, token)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	grant, err := s.verifySessionPageGrant(token)
	if err != nil {
		http.Error(w, "This page link expired. Open the file again in Mewla.", http.StatusUnauthorized)
		return
	}
	relative, err := sessionPageRelativePath(escaped)
	if err != nil || (!grant.Siblings && relative != grant.Entry) {
		message := errSessionPageForbidden.Error()
		if grant.Copied && err == nil {
			message = "This page is on another computer, so the files beside it don't open from it. Ask for the file by its path and open that to watch or download it."
		}
		http.Error(w, message, http.StatusForbidden)
		return
	}
	file, info, err := openSessionPageFile(grant.Root, relative)
	if err != nil {
		writeSessionPageError(w, err)
		return
	}
	defer file.Close()
	// Read after the file, so a write the page sent just before loading again is in.
	store := sessionPageSources(r.Host, sessionPagePrefix+token+"/"+sessionPageStorePath)
	serveSessionPageFile(w, r, relative, info, file, func(page []byte) []byte {
		kept := s.sessionPageKept(grant)
		if kept != "null" {
			page = allowSessionPageStore(page, store)
		}
		return withSessionPageScripts(page, kept)
	})
}

// serveSessionPageFile answers one file of a page: an HTML file with the page's scripts added, everything else as
// it is, streamed. `disposition=attachment` (as for /session-file) saves the file's own bytes, named `filename`.
// serve makes an HTML file what is sent: its scripts added, with what its storage holds.
func serveSessionPageFile(w http.ResponseWriter, r *http.Request, relative string, info os.FileInfo, file io.ReaderAt, serve func([]byte) []byte) {
	w.Header().Set("Cache-Control", "private, no-cache")
	attachment := r.URL.Query().Get("disposition") == "attachment"
	if !attachment && isSessionPageReadWhole(relative) && info.Size() > maxSessionPageFileBytes {
		writeSessionPageTooBig(w)
		return
	}
	if attachment {
		name := r.URL.Query().Get("filename")
		if name == "" {
			name = info.Name()
		}
		w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
		// Not its own type: a save (the app's too, which asks for this one with HEAD) keeps the name.
		w.Header().Set("Content-Type", sessionFileSavedType)
	} else if isSessionPageHTML(relative) {
		page, err := io.ReadAll(io.NewSectionReader(file, 0, info.Size()))
		if err != nil {
			writeSessionPageError(w, err)
			return
		}
		w.Header().Set("Content-Type", sessionPageHTMLContentType(page))
		// It carries the store, which changes while the file does not: never from a cache, and no date to
		// answer "not modified" against.
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, info.Name(), time.Time{}, bytes.NewReader(serve(page)))
		return
	}
	if contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(relative))); contentType != "" && !attachment {
		w.Header().Set("Content-Type", contentType)
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), io.NewSectionReader(file, 0, info.Size()))
}

func isSessionPageReadWhole(relative string) bool {
	switch strings.ToLower(filepath.Ext(relative)) {
	case ".js", ".mjs", ".cjs", ".css":
		return true
	}
	return isSessionPageHTML(relative)
}

// writeSessionPageTooBig says in the page's own view what the person can do, with the link that does it.
func writeSessionPageTooBig(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	_, _ = w.Write(withSessionPageScripts([]byte(`<!doctype html><meta name="viewport" content="width=device-width"><body style="font:17px system-ui,sans-serif;padding:24px">`+
		`<p>This is too big to show here (over 64 MB). Download it to open it.</p><p><a href="?disposition=attachment" download>Download it</a></p>`), "null"))
}

// sessionPageStorageScript stands in for the storage the page's opaque origin is refused (session_page_storage.js):
// a function, called with what the page's localStorage holds.
//
//go:embed session_page_storage.js
var sessionPageStorageScript string

// sessionPageDownloadsScript makes the page's download links save (session_page_downloads.js).
//
//go:embed session_page_downloads.js
var sessionPageDownloadsScript string

var (
	// A doctype (after a byte order mark, blank space and comments) stays first, so the page keeps its standards mode.
	sessionPageDoctype = regexp.MustCompile(`(?is)^\x{FEFF}?\s*(?:<!--.*?-->\s*)*<!doctype[^>]*>`)
	sessionPageBOM     = []byte("\xEF\xBB\xBF")
	// The charset a page declares in its head, as <meta charset> or <meta http-equiv content="...; charset=">.
	sessionPageCharset = regexp.MustCompile(`(?i)<meta\b[^>]*?charset\s*=\s*["']?\s*([a-z0-9_.:-]+)`)
)

func isSessionPageHTML(relative string) bool {
	switch strings.ToLower(filepath.Ext(relative)) {
	case ".html", ".htm":
		return true
	}
	return false
}

// sessionPageScripts is what every HTML file of a page is given; kept is a JavaScript literal.
func sessionPageScripts(kept string) string {
	return "<script>" + sessionPageStorageScript + "(" + kept + ");</script><script>" + sessionPageDownloadsScript + "</script>"
}

// withSessionPageScripts puts the page's scripts before anything of its own runs: after its doctype,
// or first (after a byte order mark) when it has none.
func withSessionPageScripts(page []byte, kept string) []byte {
	at := 0
	if match := sessionPageDoctype.FindIndex(page); match != nil {
		at = match[1]
	} else if bytes.HasPrefix(page, sessionPageBOM) {
		at = len(sessionPageBOM)
	}
	scripts := sessionPageScripts(kept)
	served := make([]byte, 0, len(page)+len(scripts))
	served = append(served, page[:at]...)
	served = append(served, scripts...)
	return append(served, page[at:]...)
}

// sessionPageHTMLContentType: the charset the page declares in its first 1024 bytes, named in the header (the
// storage script moves the page's own declaration past where a browser looks for it), else UTF-8 (what agents write).
func sessionPageHTMLContentType(page []byte) string {
	head := page[:min(len(page), 1024)]
	if match := sessionPageCharset.FindSubmatch(head); match != nil {
		return "text/html; charset=" + strings.ToLower(string(match[1]))
	}
	return "text/html; charset=utf-8"
}

// setSessionPageHeaders: the page's policy. A sandbox without allow-same-origin gives it an opaque
// origin (no storage, cookies or service workers of the daemon's, no reach into a parent frame), and
// its own loads go only below its grant, to https and to data:/blob:.
func setSessionPageHeaders(w http.ResponseWriter, host, grantPath string) {
	header := w.Header()
	scope := sessionPageSources(host, grantPath)
	header.Set("Content-Security-Policy", strings.Join([]string{
		"sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox allow-forms allow-modals allow-downloads",
		"default-src " + scope + " https: data: blob: 'unsafe-inline' 'unsafe-eval'",
		"connect-src " + scope + " https: wss: data: blob:",
		"base-uri " + scope,
		"form-action 'none'",
		"frame-ancestors http://" + host + " https://" + host,
	}, "; "))
	// The page's opaque origin reads its own files (fetch, modules) cross-origin; the grant in the URL is the key.
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
}

// sessionPageSources is a grant's path, or one below it, as a policy's sources, on the host the page was asked from.
func sessionPageSources(host, path string) string {
	return "http://" + host + path + " https://" + host + path
}

var (
	// A policy the page sets for itself, and where its own content starts: a policy rules what comes after it, so one
	// that means anything stands before the first script or the body. Nothing past there is touched (a script's text
	// may hold a tag of its own).
	sessionPagePolicy  = regexp.MustCompile(`(?is)<meta\b[^>]*?\bhttp-equiv\s*=\s*["']?content-security-policy["']?(?:[^>"']|"[^"]*"|'[^']*')*>`)
	sessionPageContent = regexp.MustCompile(`(?is)(\bcontent\s*=\s*)(?:"([^"]*)"|'([^']*)')`)
	sessionPageStarts  = regexp.MustCompile(`(?i)<(?:script|body)\b`)
)

// allowSessionPageStore adds the page's store to where a policy of the page's own lets it connect: a report that
// shuts itself off (connect-src 'none', or a default-src that says as much) still keeps its reader's place. Only
// that one address is added; the sandbox and the daemon's own policy stand as they were.
func allowSessionPageStore(page []byte, sources string) []byte {
	head := len(page)
	if at := sessionPageStarts.FindIndex(page); at != nil {
		head = at[0]
	}
	allowed := sessionPagePolicy.ReplaceAllFunc(page[:head], func(tag []byte) []byte {
		return sessionPageContent.ReplaceAllFunc(tag, func(attribute []byte) []byte {
			parts := sessionPageContent.FindSubmatch(attribute)
			value := string(parts[2]) + string(parts[3])
			policy, changed := allowConnect(html.UnescapeString(value), sources)
			if !changed {
				return attribute
			}
			return []byte(string(parts[1]) + `"` + html.EscapeString(policy) + `"`)
		})
	})
	return append(allowed, page[head:]...)
}

// allowConnect adds sources to what a policy allows connect-src, which falls back to default-src; a policy that
// says neither already allows them.
func allowConnect(policy, sources string) (string, bool) {
	directives := strings.Split(policy, ";")
	connect, fallback := -1, -1
	for i, directive := range directives {
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			continue
		}
		// A repeated directive is ignored by the browser: the first one rules.
		switch strings.ToLower(fields[0]) {
		case "connect-src":
			if connect < 0 {
				connect = i
			}
		case "default-src":
			if fallback < 0 {
				fallback = i
			}
		}
	}
	from := connect
	if from < 0 {
		from = fallback
	}
	if from < 0 {
		return policy, false
	}
	allowed := []string{"connect-src"}
	for _, source := range strings.Fields(directives[from])[1:] {
		if !strings.EqualFold(source, "'none'") {
			allowed = append(allowed, source)
		}
	}
	added := " " + strings.Join(append(allowed, sources), " ")
	if connect >= 0 {
		directives[connect] = added
	} else {
		directives = append(directives, added)
	}
	return strings.Join(directives, ";"), true
}

// sessionPageRelativePath: the path below the page's folder, refused when any part is empty,
// "." or "..", hidden (a dotfile or dot folder) or holds a separator of another system.
func sessionPageRelativePath(escaped string) (string, error) {
	if escaped == "" {
		return "", errSessionPageForbidden
	}
	parts := strings.Split(escaped, "/")
	for i, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil || decoded == "" || strings.HasPrefix(decoded, ".") || strings.ContainsAny(decoded, "/\\:\x00") {
			return "", errSessionPageForbidden
		}
		parts[i] = decoded
	}
	return strings.Join(parts, "/"), nil
}

// openSessionPageFile opens root/relative when it resolves, through any symlink, to a regular file
// still inside root.
func openSessionPageFile(root, relative string) (*os.File, os.FileInfo, error) {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil || canonicalRoot != root {
		return nil, nil, errSessionFileMissing
	}
	canonical, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return nil, nil, errSessionFileMissing
	}
	if canonical == root || !pathWithin(canonical, root) {
		return nil, nil, errSessionPageForbidden
	}
	file, err := os.Open(canonical)
	if err != nil {
		return nil, nil, errSessionFileMissing
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errSessionPageForbidden
	}
	return file, info, nil
}

func writeSessionPageError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errSessionPageForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}
