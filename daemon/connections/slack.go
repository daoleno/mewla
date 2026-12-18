package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// slackReadScopes are the user scopes a Slack sign-in asks for to read: every
// kind of conversation (public and private channels, DMs and group DMs), its
// threads, search, and the files people share in them.
var slackReadScopes = []string{
	"channels:read", "channels:history",
	"groups:read", "groups:history",
	"im:read", "im:history",
	"mpim:read", "mpim:history",
	"search:read", "files:read",
}

// slackChangeScopes are the user scopes a sign-in asks for to make changes:
// post messages, and attach files to them.
var slackChangeScopes = []string{"chat:write", "files:write"}

// These are reviewed Slack Web API capabilities. Available tools are filtered
// against auth.test's X-OAuth-Scopes response; bot tokens never advertise the
// user-only search.messages operation, even with misleading token annotations.
var slackToolScopes = map[string][]string{
	"list_channels":   {"channels:read", "groups:read", "im:read", "mpim:read"},
	"channel_history": {"channels:history", "groups:history", "im:history", "mpim:history"},
	"thread_replies":  {"channels:history", "groups:history", "im:history", "mpim:history"},
	"search_messages": {"search:read"},
	"get_file":        {"files:read"},
	"get_user":        {"users:read"},
	"find_user":       {"users:read"},
	"send_files":      {"files:write"},
	"send_message":    {"chat:write", "chat:write:bot", "chat:write:user"},
	"update_message":  {"chat:write", "chat:write:bot", "chat:write:user"},
}

func slackTools() []Tool {
	// The definitions of tools that existing accounts hold stay byte for byte:
	// a grant is bound to its definition, so a changed one would wait for the
	// person's confirmation. New reach goes into new tools.
	history := map[string]any{"type": "integer", "minimum": 1, "maximum": 15}
	return []Tool{
		builtin("get_me", "Read the authenticated Slack account and workspace", "GET", "/auth.test", true, nil, nil, nil),
		builtin("list_channels", "List channels visible to this account (one page)", "GET", "/conversations.list", true, nil, object(map[string]any{"limit": pageSize(), "cursor": str(), "types": str()}), nil),
		builtin("channel_history", "Read messages from a channel (one page)", "GET", "/conversations.history", true, nil, object(map[string]any{"channel": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 15}, "cursor": str()}, "channel"), nil),
		builtin("thread_replies", "Read a thread: its parent message and replies, with their files (one page). ts is the parent message's ts. Works in channels, private channels and DMs; read a file with get_file", "GET", "/conversations.replies", true, nil, object(map[string]any{"channel": str(), "ts": str(), "limit": history, "cursor": str()}, "channel", "ts"), nil),
		builtin("search_messages", "Search messages using this user's search:read grant (one page)", "GET", "/search.messages", true, nil, object(map[string]any{"query": str(), "count": pageSize(), "page": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000}}, "query"), nil),
		builtin("get_file", "Download a file shared in Slack (an image, PDF, document) to this computer. Pass its id (F…) from a message's files, or its files.slack.com address. Returns the local path, name, type and size; open the path to read it, an image with your image reader", "GET", "/files.info", true, nil, object(map[string]any{"file": str()}, "file"), nil),
		builtin("get_user", "Look up a Slack person by user id (U…): name, real name, title, bot or deactivated. Read results already carry a names map and a user_name beside each user id; use this for an id that still shows bare", "GET", "/users.info", true, nil, object(map[string]any{"user": str()}, "user"), nil),
		builtin("find_user", "Find Slack people by part of a display name, full name or handle (their ids and names). Reads the workspace's people once an hour, not per call", "GET", "/users.list", true, nil, object(map[string]any{"name": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50}}, "name"), nil),
		builtin("send_message", "Send a message to a Slack conversation", "POST", "/chat.postMessage", false, nil, nil, object(map[string]any{"channel": str(), "text": str(), "thread_ts": str()}, "channel", "text")),
		builtin("update_message", "Update a message posted by this account", "POST", "/chat.update", false, nil, nil, object(map[string]any{"channel": str(), "ts": str(), "text": str()}, "channel", "ts", "text")),
		builtin("send_files", "Post one or more files from this computer to a Slack conversation, in one message: images, PDF, documents, audio, video, archives, any file type Slack accepts (up to 1 GB each, 10 files). channel is a conversation id (C…, G…, D…; find a DM with list_channels types=im). files lists absolute local paths; each file keeps its own name and type unless filename or mimetype is given. text is the message that goes with them; thread_ts posts into a thread. Returns the Slack file ids", "POST", "/files.completeUploadExternal", false, nil, nil, object(map[string]any{
			"channel": str(), "text": map[string]any{"type": "string", "minLength": 1, "maxLength": 40000}, "thread_ts": str(),
			"files": map[string]any{"type": "array", "minItems": 1, "maxItems": slackUploadFiles, "items": object(map[string]any{
				"path": str(), "filename": map[string]any{"type": "string", "minLength": 1, "maxLength": 255}, "mimetype": map[string]any{"type": "string", "minLength": 3, "maxLength": 127},
				"title": map[string]any{"type": "string", "minLength": 1, "maxLength": 255}, "alt_text": map[string]any{"type": "string", "minLength": 1, "maxLength": 1000},
			}, "path")},
		}, "channel", "files")),
	}
}

func discoverSlack(m *Manager, ctx context.Context, r *record, secret string) ([]Tool, error) {
	var headers http.Header
	raw, err := m.request(ctx, r, r.Account.Endpoint, secret, "GET", "/auth.test", nil, &headers)
	if err != nil {
		return nil, err
	}
	var identity struct {
		Team   string `json:"team"`
		User   string `json:"user"`
		UserID string `json:"user_id"`
		BotID  string `json:"bot_id"`
	}
	if json.Unmarshal(raw, &identity) != nil || identity.UserID == "" {
		return nil, errors.New("Slack did not return an account identity")
	}
	r.Account.Identity = identity.Team + " · " + identity.User
	// A new sign-in may hold users:read now (or have lost it): what was learned
	// about people under the old one is asked again.
	m.slackNames.reset(r.Account.ID)
	granted := map[string]bool{}
	for _, scope := range strings.Split(headers.Get("X-OAuth-Scopes"), ",") {
		granted[strings.TrimSpace(scope)] = true
	}
	var tools []Tool
	for _, tool := range slackTools() {
		allowed := tool.Name == "get_me"
		for _, scope := range slackToolScopes[tool.Name] {
			if granted[scope] {
				allowed = true
			}
		}
		if tool.Name == "search_messages" && identity.BotID != "" {
			allowed = false
		}
		if allowed {
			tools = append(tools, tool)
		}
	}
	return tools, nil
}

// slackReconnect is what an old Slack sign-in says when it cannot do what a
// newer Mewla offers: the scope was never granted, and only signing in again
// asks Slack for it.
const slackReconnect = "This Slack sign-in was made before Mewla could read files and private conversations or send files. Ask the person to Reconnect Slack in Extensions, then call again"

// slackRejected is a Slack Web API answer of {"ok": false}. Slack's error
// code is a short fixed word (missing_scope, channel_not_found), never the
// request's content, so it travels on; anything else is dropped.
// slackAuthCodes are the Web API errors that say the token no longer works.
var slackAuthCodes = map[string]bool{
	"invalid_auth": true, "not_authed": true, "token_revoked": true, "token_expired": true, "account_inactive": true,
}

// slackTransientCodes are the Web API errors that say Slack, not the account,
// is the problem.
var slackTransientCodes = map[string]bool{
	"ratelimited": true, "rate_limited": true, "service_unavailable": true, "internal_error": true, "fatal_error": true, "request_timeout": true,
}

func slackRejected(code string) error {
	switch {
	case slackAuthCodes[code]:
		// The sign-in itself is refused: only the person fixes that.
		return fmt.Errorf("Slack rejected the call (%s): %w", code, errAuth)
	case slackTransientCodes[code]:
		// Slack is busy or failing, not refusing this account.
		return transientError{fmt.Sprintf("Slack could not answer right now (%s); try again", code)}
	case code == "missing_scope":
		return accountFault{"Slack refused the call (missing_scope): " + slackReconnect}
	case code == "" || oauthCode(code) != code:
		return requestError{"Slack rejected the call without saying why"}
	}
	// Every other code answers this one request: the thread, channel, message
	// or file is not there, an argument is not usable, this account may not see
	// the conversation. The account itself is as it was.
	if what, ok := slackMissing[code]; ok {
		return requestError{fmt.Sprintf("Slack: %s (%s)", what, code)}
	}
	return requestError{fmt.Sprintf("Slack could not do that (%s)", code)}
}

// slackMissing words the codes Slack uses for a thing that is not there, or
// not visible to this account.
var slackMissing = map[string]string{
	"thread_not_found":  "that thread does not exist",
	"message_not_found": "that message does not exist",
	"channel_not_found": "that channel does not exist, or this account cannot see it",
	"file_not_found":    "that file does not exist",
	"user_not_found":    "that user does not exist",
	"not_in_channel":    "this account is not in that channel",
	"is_archived":       "that channel is archived",
}

// slackFileLimit bounds one downloaded file. Screenshots and documents are far
// smaller; a video export that is not gets a clear refusal instead. A
// variable only so a test can lower it.
var slackFileLimit int64 = 50 << 20

// slackInfoLimit bounds files.info's answer, which get_file only parses. It
// is as large as the largest file, and fixed apart from slackFileLimit.
const slackInfoLimit = 50 << 20

// slackFileTimeout bounds files.info and the download together.
const slackFileTimeout = 3 * time.Minute

// slackFileKeep is how long a downloaded file stays in the account's folder.
const slackFileKeep = 7 * 24 * time.Hour

var slackFileIDPattern = lazyre.New(`^F[A-Z0-9]{6,}$`)

// slackFileID reads a file id from what an agent has at hand: the id itself,
// or one of Slack's addresses for the file (files.slack.com/files-pri/T…-F…/…,
// a workspace's /files/U…/F…/… permalink).
func slackFileID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if slackFileIDPattern.MatchString(value) {
		return value, nil
	}
	u, err := url.Parse(value)
	if err == nil && u.Scheme == "https" && (u.Hostname() == "slack.com" || strings.HasSuffix(u.Hostname(), ".slack.com")) {
		for _, segment := range strings.Split(u.Path, "/") {
			for _, part := range strings.Split(segment, "-") {
				if slackFileIDPattern.MatchString(part) {
					return part, nil
				}
			}
		}
	}
	return "", callRefused("Pass a Slack file id (F…) from a message's files, or the file's files.slack.com address")
}

// slackFileName keeps a downloaded file's own name readable and safe: letters
// and digits of any script, dot, dash and underscore, nothing that leaves the
// folder.
func slackFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	out := []rune(strings.Trim(b.String(), "."))
	if len(out) > 80 {
		out = append(out[:40], out[len(out)-40:]...)
	}
	if len(out) == 0 {
		return "file"
	}
	return string(out)
}

// slackFile is the part of files.info's answer get_file uses.
type slackFile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Mimetype   string `json:"mimetype"`
	Filetype   string `json:"filetype"`
	Size       int64  `json:"size"`
	Mode       string `json:"mode"`
	IsExternal bool   `json:"is_external"`
	Download   string `json:"url_private_download"`
	Private    string `json:"url_private"`
	Permalink  string `json:"permalink"`
}

// invokeSlackFile runs get_file and send_files outside the manager lock: a
// download or an upload takes longer than an account change should wait. It is
// handled only for a Slack account's two file tools.
func (m *Manager) invokeSlackFile(parent context.Context, q Request) (Response, bool, error) {
	m.mu.Lock()
	r, ok := m.records[q.ID]
	if !ok || m.isPending(q.ID) || r.Account.Integration != "slack" || (q.Tool != "get_file" && q.Tool != "send_files") || usesMCP(r) {
		m.mu.Unlock()
		return Response{}, false, nil
	}
	t, args, err := checkInvoke(r, q)
	if err == nil && !slackReviewed(t) {
		err = errors.New("tool definition changed; refresh this account, then confirm the update in Extensions")
	}
	if err == nil && r.OAuth != nil && !contains(r.Account.Scopes, slackToolScopes[q.Tool][0]) {
		err = callRefused(slackReconnect)
	}
	secret := ""
	if err == nil {
		prep, cancel := context.WithTimeout(parent, 20*time.Second)
		secret, err = m.accountToken(prep, r)
		cancel()
		if err == nil && secret == "" {
			err = errAuth
		}
	}
	if err != nil {
		if errors.Is(err, errAuth) {
			recordFailure(r, err)
			m.event(r, q.Tool, err)
			_ = m.save()
		}
		m.mu.Unlock()
		return Response{}, true, err
	}
	snapshot := r.detached()
	sensitive := m.sensitiveValues(r, secret)
	state := filepath.Dir(m.path)
	dir := filepath.Join(state, "slack-files", r.Account.ID)
	m.mu.Unlock()

	var result []byte
	if q.Tool == "send_files" {
		result, err = m.slackSendFiles(foreground(parent), &snapshot, secret, args, state, dir)
	} else {
		ctx, cancel := context.WithTimeout(foreground(parent), slackFileTimeout)
		defer cancel()
		result, err = m.slackGetFile(ctx, &snapshot, secret, args, dir)
		if ctx.Err() != nil && err != nil {
			err = errors.New("Slack file download timed out; try again")
		}
	}
	if err == nil {
		result = redactValues(result, sensitive)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok = m.records[q.ID]; ok {
		if err == nil {
			recordSuccess(r)
			now := time.Now().UTC()
			r.Account.VerifiedAt = &now
		} else {
			recordFailure(r, err)
		}
		m.event(r, q.Tool, err)
		_ = m.save()
	}
	if err != nil {
		return Response{}, true, err
	}
	return Response{Result: result}, true, nil
}

// slackReviewed: the tool is Mewla's reviewed get_file definition.
func slackReviewed(t Tool) bool {
	for _, candidate := range slackTools() {
		if candidate.Name == t.Name {
			return fingerprint(candidate) == fingerprint(t)
		}
	}
	return false
}

// slackGetFile reads a file's details with files.info, then streams the file
// from files.slack.com into dir with the account's token in the
// Authorization header, never in an address.
func (m *Manager) slackGetFile(ctx context.Context, r *record, secret string, args map[string]any, dir string) ([]byte, error) {
	query, _ := args["query"].(map[string]any)
	raw, _ := query["file"].(string)
	id, err := slackFileID(raw)
	if err != nil {
		return nil, err
	}
	// files.info is only parsed here, and a snippet's answer carries its content
	// and previews, so it may pass MaxResultBytes for a file within the file limit.
	answer, err := m.requestLimited(ctx, r, slackInfoLimit, r.Account.Endpoint, secret, "GET", "/files.info?"+url.Values{"file": {id}, "count": {"1"}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var info struct {
		File slackFile `json:"file"`
	}
	if json.Unmarshal(answer, &info) != nil || info.File.ID == "" {
		return nil, errors.New("Slack did not describe this file")
	}
	f := info.File
	switch {
	case f.Mode == "tombstone":
		return nil, callRefused("This file was deleted from Slack")
	case f.Mode == "hidden_by_limit":
		return nil, callRefused("Slack hides this file: it is older than the workspace's plan shows")
	case f.IsExternal || f.Mode == "external":
		return nil, callRefused("This file lives outside Slack (" + f.Filetype + "); Slack has no copy to download")
	case f.Size > slackFileLimit:
		return nil, callRefused(fmt.Sprintf("This file is %d MB; Mewla downloads Slack files up to %d MB", f.Size>>20, slackFileLimit>>20))
	}
	source := f.Download
	if source == "" {
		source = f.Private
	}
	address, err := url.Parse(source)
	if err != nil || address.Scheme != "https" || address.Hostname() != "files.slack.com" || address.User != nil || address.Port() != "" {
		return nil, errors.New("Slack gave no downloadable address for this file")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errors.New("the download folder could not be created")
	}
	pruneSlackFiles(dir, time.Now())
	req, err := http.NewRequestWithContext(ctx, "GET", address.String(), nil)
	if err != nil {
		return nil, errors.New("invalid file address")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("User-Agent", "Mewla-Integrations")
	resp, err := m.fileClient().Do(req)
	if err != nil {
		// The transport error names the address; only a fixed cause travels on.
		if ctx.Err() != nil {
			return nil, errors.New("Slack file download timed out; try again")
		}
		return nil, errors.New("Slack file download failed")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return nil, callRefused(slackReconnect)
	case resp.StatusCode == 404:
		return nil, callRefused("Slack has no file at this address any more")
	case resp.StatusCode != 200:
		return nil, fmt.Errorf("Slack file download returned HTTP %d", resp.StatusCode)
	case strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") && !strings.HasPrefix(strings.ToLower(f.Mimetype), "text/html"):
		// Without files:read Slack answers with its sign-in page, not the file.
		return nil, callRefused(slackReconnect)
	}
	part, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return nil, errors.New("the download could not be saved")
	}
	defer os.Remove(part.Name())
	n, copyErr := io.Copy(part, io.LimitReader(resp.Body, slackFileLimit+1))
	closeErr := part.Close()
	switch {
	case n > slackFileLimit:
		return nil, callRefused(fmt.Sprintf("This file is larger than %d MB; Mewla downloads Slack files up to that size", slackFileLimit>>20))
	case copyErr != nil:
		if ctx.Err() != nil {
			return nil, errors.New("Slack file download timed out; try again")
		}
		return nil, errors.New("Slack file download was cut off; try again")
	case closeErr != nil:
		return nil, errors.New("the download could not be saved")
	}
	name := f.Name
	if name == "" {
		name = f.Title
	}
	path := filepath.Join(dir, f.ID+"-"+slackFileName(name))
	if err := os.Chmod(part.Name(), 0o600); err != nil || os.Rename(part.Name(), path) != nil {
		return nil, errors.New("the download could not be saved")
	}
	out, _ := json.Marshal(map[string]any{
		"path": path, "id": f.ID, "name": f.Name, "title": f.Title,
		"mimetype": f.Mimetype, "filetype": f.Filetype, "size": n, "permalink": f.Permalink,
	})
	return out, nil
}

// fileClient downloads from files.slack.com: the checked public-address
// dialing of every service request, no redirects (a redirect is Slack's
// sign-in page), and time for a large file.
func (m *Manager) fileClient() *http.Client {
	if !m.networkOwned {
		return m.http
	}
	return &http.Client{Transport: checkedTransport("", nil), Timeout: slackFileTimeout, CheckRedirect: noRedirects}
}

// pruneSlackFiles removes downloads older than slackFileKeep, and parts a
// stopped download left behind.
func pruneSlackFiles(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		age := now.Sub(info.ModTime())
		if age > slackFileKeep || strings.HasPrefix(entry.Name(), ".part-") && age > slackFileTimeout {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
