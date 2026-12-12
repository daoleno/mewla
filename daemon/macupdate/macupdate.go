// Package macupdate updates Mewla for Mac as a whole (the app, the daemon in
// it and its CLI) from the daemon, which runs whether or not anyone opens the
// app's window.
//
// It reads the release the app's own updater reads (NSH's `latest.json`,
// named by the bundle's nsh-updater.json and signed with the key in it), and
// checks what it installs as the app's updater does and more: the manifest's
// signature, a newer version, the archive's size and SHA-256, then the new
// app's code signature and that it satisfies the installed app's designated
// requirement (the same bundle id, signed by the same team), so a grant given
// to Mewla stays Mewla's.
//
// Installing swaps the bundles with two renames and keeps the old app beside
// it until the new one answers (Guard): an update that does not come up is put
// back by itself.
package macupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/selfupdate"
)

const (
	// ConfigPath is the app's update source, as `nsh package` writes it.
	ConfigPath = "Contents/Resources/nsh/assets/nsh-updater.json"
	// Platform is this app's key in the manifest's platforms.
	Platform = "macos-aarch64"

	manifestName  = "latest.json"
	signatureName = "latest.json.sig"
	// manifestContext is what NSH signs before the manifest's bytes
	// (nsh-updater's `framed`), so the signature is good for nothing else.
	manifestContext = "nsh-updater-manifest\x00"

	stagedPrefix = ".mewla-update-staged-"
	oldPrefix    = ".mewla-update-old-"
	failedPrefix = ".mewla-update-failed-"

	maxManifest  = 1 << 20
	maxSignature = 1 << 10
	maxArchive   = 1 << 30
)

// ErrNoSource: the app has no update source (Mewla Dev, a proof build
// without one).
var ErrNoSource = errors.New("this app has no update source")

// Config is the app's nsh-updater.json.
type Config struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	GitHub    string `json:"github,omitempty"`
	URL       string `json:"url,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
}

// ReadConfig reads the update source of the app at bundle. An app without
// one, or one whose manifest is not signed, does not update this way.
func ReadConfig(bundle string) (Config, error) {
	raw, err := os.ReadFile(filepath.Join(bundle, ConfigPath))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, ErrNoSource
	}
	if err != nil {
		return Config{}, err
	}
	var config Config
	if err := json.Unmarshal(raw, &config); err != nil {
		return Config{}, fmt.Errorf("%s: %w", ConfigPath, err)
	}
	switch {
	case config.ID == "" || config.Version == "":
		return Config{}, fmt.Errorf("%s names no app id or version", ConfigPath)
	case config.GitHub == "" && config.URL == "":
		return Config{}, ErrNoSource
	case config.PublicKey == "":
		return Config{}, fmt.Errorf("%s has no publicKey: an unsigned source is not followed", ConfigPath)
	}
	if _, err := publicKey(config.PublicKey); err != nil {
		return Config{}, err
	}
	return config, nil
}

// ManifestURL is where the release's latest.json is.
func (c Config) ManifestURL() string {
	if c.GitHub != "" {
		return "https://github.com/" + c.GitHub + "/releases/latest/download/" + manifestName
	}
	return c.URL
}

func publicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("publicKey: expected 32 bytes of base64")
	}
	return ed25519.PublicKey(raw), nil
}

// VerifyManifest checks a manifest's detached signature (the base64 of an
// Ed25519 signature over manifestContext and the manifest's bytes).
func VerifyManifest(key string, manifest, signature []byte) error {
	public, err := publicKey(key)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("the manifest's signature is not one")
	}
	if !ed25519.Verify(public, append([]byte(manifestContext), manifest...), sig) {
		return errors.New("the manifest's signature does not match the app's key")
	}
	return nil
}

// Release is a newer app the manifest offers this Mac.
type Release struct {
	Version string
	URL     string
	SHA256  string
	Size    int64
}

type manifest struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	Platforms map[string]struct {
		URL    string `json:"url"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	} `json:"platforms"`
}

// Client reads the app's update source.
type Client struct {
	HTTP   *http.Client
	Config Config
	// Progress, when set, hears the archive's download (bytes on disk, total).
	Progress func(received, total int64)
}

// NewClient reads from config's source.
func NewClient(config Config) *Client {
	return &Client{HTTP: &http.Client{Transport: selfupdate.PatientTransport()}, Config: config}
}

// errNotFound: the source answered 404.
var errNotFound = errors.New("not found")

// Latest is the release newer than current the source offers this Mac, or
// nil. A release published without the Mac's files (its latest.json answers
// 404) is no update.
func (c *Client) Latest(ctx context.Context, current string) (*Release, error) {
	manifestURL := c.Config.ManifestURL()
	raw, err := c.get(ctx, manifestURL, maxManifest)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	signature, err := c.get(ctx, resolve(manifestURL, signatureName), maxSignature)
	if err != nil {
		return nil, fmt.Errorf("the manifest's signature: %w", err)
	}
	if err := VerifyManifest(c.Config.PublicKey, raw, signature); err != nil {
		return nil, err
	}
	var parsed manifest
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	// The app's own id, or the one app it moves to (move.go).
	if parsed.ID != c.Config.ID && (parsed.ID == "" || parsed.ID != successorOf(c.Config.ID)) {
		return nil, fmt.Errorf("the manifest is for %q, not this app (%q)", parsed.ID, c.Config.ID)
	}
	if !selfupdate.Older(current, parsed.Version) {
		return nil, nil
	}
	asset, ok := parsed.Platforms[Platform]
	if !ok {
		return nil, nil
	}
	if asset.SHA256 == "" {
		return nil, errors.New("the manifest gives the Mac's archive no sha256")
	}
	if asset.Size <= 0 || asset.Size > maxArchive {
		return nil, fmt.Errorf("the manifest gives the Mac's archive no usable size (%d)", asset.Size)
	}
	url := resolve(manifestURL, asset.URL)
	if err := checkURL(url); err != nil {
		return nil, err
	}
	return &Release{Version: parsed.Version, URL: url, SHA256: strings.ToLower(asset.SHA256), Size: asset.Size}, nil
}

// Download writes the release's archive to path once its size and SHA-256
// are the manifest's. A slow link may take as long as it takes: it stops only
// when no byte arrives for a while, and what arrived stays beside path for the
// next call to continue (selfupdate.Fetch).
func (c *Client) Download(ctx context.Context, release Release, path string) error {
	return selfupdate.Fetch(ctx, c.HTTP, selfupdate.FetchSpec{URL: release.URL, Size: release.Size, SHA256: release.SHA256, Path: path, Progress: c.Progress})
}

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", url, errNotFound)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return body, nil
}

// resolve: url as an absolute URL, a relative one next to base.
func resolve(base, url string) string {
	if strings.Contains(url, "://") {
		return url
	}
	end := len(base)
	if i := strings.IndexAny(base, "?#"); i >= 0 {
		end = i
	}
	if slash := strings.LastIndex(base[:end], "/"); slash >= 0 {
		return base[:slash+1] + url
	}
	return url
}

// checkURL: HTTPS, or plain HTTP to this machine (a local proof).
func checkURL(url string) error {
	if strings.HasPrefix(url, "https://") {
		return nil
	}
	for _, prefix := range []string{"http://127.0.0.1", "http://localhost", "http://[::1]"} {
		if rest, ok := strings.CutPrefix(url, prefix); ok && (rest == "" || rest[0] == ':' || rest[0] == '/') {
			return nil
		}
	}
	return fmt.Errorf("%q is not an https:// URL", url)
}

// Run runs a command and returns its combined output; tests replace it.
type Run func(name string, args ...string) ([]byte, error)

// System runs the command.
func System(name string, args ...string) ([]byte, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// Stage unpacks archive beside the installed app at bundle and checks the new
// app: it is version, its bundle id is the installed app's, its code
// signature is valid and satisfies the installed app's designated
// requirement, and it has the daemon. The one exception is the installed
// app's successor (move.go): its own id, signed by its own team. It returns the new app's path; nothing
// installed changes.
func Stage(bundle, archive, version string, run Run) (string, error) {
	dir := filepath.Join(filepath.Dir(bundle), stagedPrefix+version)
	if err := os.RemoveAll(dir); err != nil {
		return "", refuse("unpack", err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", refuse("unpack", err)
	}
	app, err := stage(bundle, archive, version, dir, run)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return app, nil
}

// Refusal is why Stage refused what was downloaded; Code is where
// (usage.UpdateFailures: unpack, wrong_app, signature, daemon_wont_run).
type Refusal struct {
	Code string
	Err  error
}

func (r *Refusal) Error() string { return r.Err.Error() }
func (r *Refusal) Unwrap() error { return r.Err }

func refuse(code string, err error) error { return &Refusal{Code: code, Err: err} }

// RefusalCode is where Stage refused (Refusal.Code), "other" for any other error.
func RefusalCode(err error) string {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.Code
	}
	return "other"
}

func stage(bundle, archive, version, dir string, run Run) (string, error) {
	if err := unpack(archive, dir, run); err != nil {
		return "", refuse("unpack", fmt.Errorf("unpack: %w", err))
	}
	app, err := singleApp(dir)
	if err != nil {
		return "", refuse("unpack", err)
	}
	if config, err := ReadConfig(app); err != nil {
		return "", refuse("wrong_app", fmt.Errorf("the new app: %w", err))
	} else if config.Version != version {
		return "", refuse("wrong_app", fmt.Errorf("the new app is %s, not %s", config.Version, version))
	}
	helper := filepath.Join(app, "Contents/Helpers/mewla")
	if info, err := os.Stat(helper); err != nil || info.Mode()&0o111 == 0 {
		return "", refuse("daemon_wont_run", errors.New("the new app has no daemon (Contents/Helpers/mewla)"))
	}
	// The daemon runs here and is the version: a build that cannot start is
	// refused now rather than put back by the guard.
	out, err := run(helper, "version", "--json")
	var reported struct {
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(bytes.TrimSpace(out), &reported) != nil || reported.Version != version {
		return "", refuse("daemon_wont_run", fmt.Errorf("the new app's daemon does not run here as %s (%q, %v)", version, strings.TrimSpace(string(out)), err))
	}
	installedID, err := bundleID(bundle, run)
	if err != nil {
		return "", refuse("wrong_app", err)
	}
	newID, err := bundleID(app, run)
	if err != nil {
		return "", refuse("wrong_app", err)
	}
	moves := newID != installedID && newID == successorOf(installedID)
	if newID != installedID && !moves {
		return "", refuse("wrong_app", fmt.Errorf("the new app is %q, not %q", newID, installedID))
	}
	if _, err := run("/usr/bin/codesign", "--verify", "--deep", "--strict", app); err != nil {
		return "", refuse("signature", fmt.Errorf("its code signature is not valid: %w", err))
	}
	if moves {
		if _, err := run("/usr/bin/codesign", "--verify", "-R", "="+successorRequirement, app); err != nil {
			return "", refuse("signature", fmt.Errorf("it is not %s as Mewla's own team signs it (%s): %w", SuccessorID, successorRequirement, err))
		}
		return app, nil
	}
	requirement, err := DesignatedRequirement(bundle, run)
	if err != nil {
		return "", refuse("signature", err)
	}
	// An ad hoc signed app (a local or CI build) is required to be that very
	// build (its cdhash): no update can be, and it has no grants to keep.
	if strings.HasPrefix(requirement, "cdhash ") {
		return app, nil
	}
	if _, err := run("/usr/bin/codesign", "--verify", "-R", "="+requirement, app); err != nil {
		return "", refuse("signature", fmt.Errorf("it is not signed as the installed app is (%s): %w", requirement, err))
	}
	return app, nil
}

func unpack(archive, dir string, run Run) error {
	head := make([]byte, 2)
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	_, err = io.ReadFull(file, head)
	file.Close()
	if err != nil {
		return err
	}
	switch {
	case bytes.Equal(head, []byte("PK")):
		// ditto keeps what a bundle holds: symlinks, permissions and the
		// extended attributes its signature covers.
		_, err = run("/usr/bin/ditto", "-x", "-k", archive, dir)
	case bytes.Equal(head, []byte{0x1f, 0x8b}):
		_, err = run("/usr/bin/tar", "-xzf", archive, "-C", dir)
	default:
		err = errors.New("not a .zip or .tar.gz")
	}
	return err
}

// singleApp is the one .app the archive held.
func singleApp(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var apps []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasSuffix(entry.Name(), ".app") && !strings.HasPrefix(entry.Name(), ".") {
			apps = append(apps, filepath.Join(dir, entry.Name()))
		}
	}
	if len(apps) != 1 {
		return "", fmt.Errorf("the archive holds %d apps, not one", len(apps))
	}
	return apps[0], nil
}

func bundleID(app string, run Run) (string, error) {
	out, err := run("/usr/libexec/PlistBuddy", "-c", "Print :CFBundleIdentifier", filepath.Join(app, "Contents/Info.plist"))
	if err != nil {
		return "", fmt.Errorf("bundle id of %s: %w", filepath.Base(app), err)
	}
	id := strings.TrimSpace(string(out))
	if id == "" {
		return "", fmt.Errorf("%s has no bundle id", filepath.Base(app))
	}
	return id, nil
}

// DesignatedRequirement is the code requirement macOS checks a grant of the
// app at bundle against (`codesign -d -r-`'s "designated => …").
func DesignatedRequirement(bundle string, run Run) (string, error) {
	out, err := run("/usr/bin/codesign", "-d", "-r-", bundle)
	if err != nil {
		return "", fmt.Errorf("the installed app's signature: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		// An implicit requirement (an ad hoc signature's) is printed as a
		// comment: "# designated => cdhash H\"…\"".
		line = strings.TrimPrefix(strings.TrimSpace(line), "# ")
		if rest, ok := strings.CutPrefix(line, "designated => "); ok && strings.TrimSpace(rest) != "" {
			return strings.TrimSpace(rest), nil
		}
	}
	return "", errors.New("the installed app has no designated requirement")
}

// Swap puts the staged app at bundle, keeping the installed one beside it as
// the rollback; it changes nothing when it fails.
func Swap(bundle, staged, from string) (string, error) {
	rollback := filepath.Join(filepath.Dir(bundle), oldPrefix+from+".app")
	if err := os.RemoveAll(rollback); err != nil {
		return "", err
	}
	if err := os.Rename(bundle, rollback); err != nil {
		return "", err
	}
	if err := os.Rename(staged, bundle); err != nil {
		if back := os.Rename(rollback, bundle); back != nil {
			return "", fmt.Errorf("%w; and putting the installed app back: %v", err, back)
		}
		return "", err
	}
	if dir := filepath.Dir(staged); strings.HasPrefix(filepath.Base(dir), stagedPrefix) {
		_ = os.Remove(dir)
	}
	return rollback, nil
}

// Restore puts the rollback back at bundle and deletes the app that failed.
func Restore(bundle, rollback, failed string) error {
	if _, err := os.Stat(rollback); err != nil {
		return fmt.Errorf("the previous app is gone: %w", err)
	}
	aside := filepath.Join(filepath.Dir(bundle), failedPrefix+failed+".app")
	if err := os.RemoveAll(aside); err != nil {
		return err
	}
	moved := false
	if _, err := os.Lstat(bundle); err == nil {
		if err := os.Rename(bundle, aside); err != nil {
			return err
		}
		moved = true
	}
	if err := os.Rename(rollback, bundle); err != nil {
		if moved {
			_ = os.Rename(aside, bundle)
		}
		return err
	}
	_ = os.RemoveAll(aside)
	return nil
}

// RemoveLeftovers deletes what an update beside bundle left (a staged app
// never installed, a failed one, a rollback no guard watches any more),
// except keep.
func RemoveLeftovers(bundle string, keep ...string) {
	parent := filepath.Dir(bundle)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, stagedPrefix) && !strings.HasPrefix(name, oldPrefix) && !strings.HasPrefix(name, failedPrefix) {
			continue
		}
		path := filepath.Join(parent, name)
		kept := false
		for _, k := range keep {
			if k != "" && (path == k || strings.HasPrefix(k, path+string(filepath.Separator))) {
				kept = true
			}
		}
		if !kept {
			_ = os.RemoveAll(path)
		}
	}
}

// Marker records an update in flight, in the state directory, from the swap
// until its guard has decided: the new daemon leaves the databases' backup
// alone while it names the daemon's version, and an older daemon (put back)
// restores them.
type Marker struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Bundle   string    `json:"bundle"`
	Rollback string    `json:"rollback"`
	Guard    int       `json:"guard,omitempty"`
	At       time.Time `json:"at"`
	// Move: the new app is the installed app's successor (move.go), whose
	// job the old one's cannot start.
	Move bool `json:"move,omitempty"`
}

const markerFile = "app-update.json"

// WriteMarker records m.
func WriteMarker(stateDir string, m Marker) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(stateDir, markerFile), append(raw, '\n'), 0o600)
}

// ReadMarker is the update in flight, if any.
func ReadMarker(stateDir string) (Marker, bool) {
	raw, err := os.ReadFile(filepath.Join(stateDir, markerFile))
	if err != nil {
		return Marker{}, false
	}
	var m Marker
	if json.Unmarshal(raw, &m) != nil || m.To == "" {
		return Marker{}, false
	}
	return m, true
}

// RemoveMarker ends the record.
func RemoveMarker(stateDir string) { _ = os.Remove(filepath.Join(stateDir, markerFile)) }

// Adopt keeps the new app: the databases' backup and the previous app go.
func Adopt(stateDir string, m Marker) {
	selfupdate.DiscardBackup(stateDir)
	if m.Rollback != "" && strings.HasPrefix(filepath.Base(m.Rollback), oldPrefix) {
		_ = os.RemoveAll(m.Rollback)
	}
	RemoveMarker(stateDir)
}
