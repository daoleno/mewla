package connections

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// gws 0.22 keeps one Google account in its config directory, and Google's
// Personal mode client in it works only for the account that made it. Each
// Google account Mewla adds is its own profile: a directory under Mewla's
// state holding that account's own client and sign-in. "default" is gws's own
// directory, the account a person or an earlier Mewla signed in there.
var gwsAccountProfile = lazyre.New(`^g-[0-9a-f]{12}$`)

// gwsAccountsDir holds one directory per added Google account.
func gwsAccountsDir() string {
	root := os.Getenv("MEWLA_STATE_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".mewla")
	}
	return filepath.Join(root, "cli", "gws", "accounts")
}

// gwsProfileDir is the gws config directory of one profile, "" for none.
func gwsProfileDir(profile string) string {
	if profile == gwsProfile {
		return gwsConfigDir()
	}
	if !gwsAccountProfile.MatchString(profile) {
		return ""
	}
	if root := gwsAccountsDir(); root != "" {
		return filepath.Join(root, profile)
	}
	return ""
}

// gwsProfileFor is the profile an added account's client and sign-in live
// in. The same address always lands in the same directory, so an account
// added again after a sign-out keeps its client.
func gwsProfileFor(account string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(account)))
	return "g-" + hex.EncodeToString(sum[:])[:12]
}

// gwsProfiles lists the profiles on this computer: gws's own, then every
// added account's directory.
func gwsProfiles() []string {
	profiles := []string{gwsProfile}
	entries, _ := os.ReadDir(gwsAccountsDir())
	names := []string{}
	for _, e := range entries {
		if e.IsDir() && gwsAccountProfile.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return append(profiles, names...)
}

// gwsOwnerFile records which Google account a profile's client was made for
// (or last signed in): in an added account's own directory, which gws
// ignores, and for gws's own directory beside the added ones, in Mewla's state.
const gwsOwnerFile = "mewla-account.json"

func gwsOwnerPath(profile string) string {
	if profile == gwsProfile {
		if root := gwsAccountsDir(); root != "" {
			return filepath.Join(root, "default-"+gwsOwnerFile)
		}
		return ""
	}
	if dir := gwsProfileDir(profile); dir != "" {
		return filepath.Join(dir, gwsOwnerFile)
	}
	return ""
}

func gwsSavedOwner(profile string) string {
	path := gwsOwnerPath(profile)
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var saved struct {
		Account string `json:"account"`
	}
	if json.Unmarshal(raw, &saved) != nil || gwsAccountAddress(saved.Account) == "" {
		return ""
	}
	return saved.Account
}

func gwsSaveOwner(profile, account string) error {
	path := gwsOwnerPath(profile)
	if path == "" || gwsSavedOwner(profile) == account {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]string{"account": account})
	return atomicfile.Write(path, data, 0600)
}

// gwsAccountAddress is a Google account's address as typed, or "" when it is
// not one.
func gwsAccountAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 254 || strings.ContainsAny(raw, " <>\"\t\r\n") {
		return ""
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address != raw || !strings.Contains(raw[strings.LastIndex(raw, "@")+1:], ".") {
		return ""
	}
	return strings.ToLower(raw)
}

// gwsOwner is the Google account a profile's client belongs to: the address
// it was added for, else the account signed in with it.
func (m *Manager) gwsOwner(profile string) string {
	for _, r := range m.records {
		if r.Account.Integration == "gws" && r.CLI != nil && r.CLI.Profile == profile && r.CLI.Account != "" {
			return r.CLI.Account
		}
	}
	return gwsSavedOwner(profile)
}

// gwsProfileOf picks the profile for a Google account being added: the one it
// is already signed in or added in, else its own new directory.
func (m *Manager) gwsProfileOf(account string) string {
	for _, profile := range gwsProfiles() {
		if strings.EqualFold(m.gwsOwner(profile), account) {
			return profile
		}
	}
	return gwsProfileFor(account)
}

// gwsSignInFor sends Google's sign-in straight to the account the client
// belongs to: login_hint names it, and Google's account chooser (gws asks for
// select_account) is left out, so nobody picks an account the client refuses
// with "Error 403: client_user_mismatch".
func gwsSignInFor(address, account string) string {
	u, err := url.Parse(address)
	if err != nil || account == "" {
		return address
	}
	q := u.Query()
	q.Set("login_hint", account)
	prompts := []string{}
	for _, p := range strings.Fields(q.Get("prompt")) {
		if p != "select_account" {
			prompts = append(prompts, p)
		}
	}
	if len(prompts) == 0 {
		q.Del("prompt")
	} else {
		q.Set("prompt", strings.Join(prompts, " "))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// gwsPersonalModeFor opens Google's Personal mode page as the account: the
// client it makes there works only for that account.
func gwsPersonalModeFor(account string) string {
	if account == "" {
		return gwsPersonalMode
	}
	return gwsPersonalMode + "&authuser=" + url.QueryEscape(account)
}

// gwsMismatch reads the address of Google's "Access blocked" page. A sign-in
// with another account than the client's owner ends there, never back at the
// computer, so a pasted copy of it is the only word of it that can come back.
func gwsMismatch(pasted string) bool {
	u, err := url.Parse(strings.TrimSpace(pasted))
	if err != nil || u.Host != "accounts.google.com" || !strings.HasPrefix(u.Path, "/signin/oauth/error") {
		return false
	}
	raw := u.Query().Get("authError")
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(raw); err == nil {
			return strings.Contains(string(b), "client_user_mismatch")
		}
	}
	return false
}

// gwsMismatchMessage is the one line for a sign-in Google refused because the
// client is another account's.
func gwsMismatchMessage(owner string) string {
	if owner == "" {
		return "That Google account can't use this client. Add it as another Google account."
	}
	return "Only " + owner + " can sign in with this client. Sign in as " + owner + ", or add the account you used as another Google account."
}

// gwsService is what one Google service's grant allows.
type gwsService struct {
	key, name    string
	read, change []string
}

var gwsServiceGrants = []gwsService{
	{"gmail", "Gmail", []string{"https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/gmail.modify", "https://mail.google.com/"}, []string{"https://www.googleapis.com/auth/gmail.modify", "https://mail.google.com/"}},
	{"calendar", "Calendar", []string{"https://www.googleapis.com/auth/calendar.readonly", "https://www.googleapis.com/auth/calendar", "https://www.googleapis.com/auth/calendar.events", "https://www.googleapis.com/auth/calendar.events.readonly"}, []string{"https://www.googleapis.com/auth/calendar", "https://www.googleapis.com/auth/calendar.events"}},
	{"drive", "Drive", []string{"https://www.googleapis.com/auth/drive.readonly", "https://www.googleapis.com/auth/drive"}, []string{"https://www.googleapis.com/auth/drive"}},
}

func anyScope(granted, wanted []string) bool {
	for _, s := range wanted {
		if contains(granted, s) {
			return true
		}
	}
	return false
}

// gwsGrantGap is one line naming what the sign-in's grant leaves out, "" for
// nothing (or a grant whose scopes gws did not report).
func gwsGrantGap(scopes []string) string {
	if len(scopes) == 0 {
		return ""
	}
	unread, unchanged := []string{}, []string{}
	for _, s := range gwsServiceGrants {
		switch {
		case !anyScope(scopes, s.read):
			unread = append(unread, s.name)
		case !anyScope(scopes, s.change):
			unchanged = append(unchanged, s.name)
		}
	}
	parts := []string{}
	if len(unread) > 0 {
		parts = append(parts, joinWords(unread))
	}
	if len(unchanged) == len(gwsServiceGrants) {
		parts = append(parts, "changes")
	} else if len(unchanged) > 0 {
		parts = append(parts, joinWords(unchanged)+" changes")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Google didn't allow " + strings.Join(parts, " or ")
}

func joinWords(words []string) string {
	if len(words) < 3 {
		return strings.Join(words, " or ")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// gwsGrantRefusal refuses a call the account's grant does not cover, before
// gws runs it, saying what the person can do.
func gwsGrantRefusal(r *record, args []string, read bool) error {
	if r == nil || r.CLI == nil || len(r.Account.Scopes) == 0 || len(args) == 0 {
		return nil
	}
	for _, s := range gwsServiceGrants {
		if args[0] != s.key {
			continue
		}
		what, wanted := "read "+s.name, s.read
		if !read {
			what, wanted = "change "+s.name, s.change
		}
		if anyScope(r.Account.Scopes, wanted) {
			return nil
		}
		account := firstNonEmpty(r.CLI.Account, "This Google account")
		return callRefused(account + " didn't allow Mewla to " + what + " on Google's sign-in page. Ask the person to tap Grant in Mewla: Extensions › Google Workspace › " + account + ".")
	}
	return nil
}

// gwsChooseAccount names the Google accounts an agent can pick from: the one
// the conversation is about.
func (m *Manager) gwsChooseAccount() string {
	on := []string{}
	for _, r := range m.records {
		if r.Account.Integration == "gws" && r.CLI != nil && r.Account.Enabled && r.CLI.Account != "" {
			on = append(on, r.CLI.Account)
		}
	}
	sort.Strings(on)
	if len(on) == 0 {
		return "Connect it in Extensions › Google Workspace."
	}
	return "Pass --account with the Google account this task is about: " + strings.Join(on, ", ") + "."
}
