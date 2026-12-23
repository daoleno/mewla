// Package agentuse lets agents on this computer use it the way the user does:
// the user's own Chrome, with its logins, through the Playwright extension.
// It needs no configuration. One switch per computer, on by default, turns it
// off; when something is missing the status says what in one line and, where
// Mewla can, offers the one action that fixes it.
package agentuse

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/phone"
)

//go:embed playwright/package.json
var playwrightPackage []byte

//go:embed playwright/package-lock.json
var playwrightLock []byte

// fastActions makes Playwright's click, hover and check skip its wait for
// animation frames (see the file); passed to the browser tools as --init-page.
//
//go:embed playwright/fast-actions.cjs
var fastActions []byte

// Browser states, from the user's side.
const (
	BrowserReady       = "ready"
	BrowserOff         = "off"
	BrowserNoChrome    = "no_chrome"
	BrowserNoExtension = "no_extension"
	BrowserNoKey       = "no_key"
	BrowserNoNode      = "no_node"
	BrowserNoDesktop   = "no_desktop"
	BrowserPreparing   = "preparing"
	BrowserFailed      = "failed"
)

// Fixes the app can ask this computer to perform.
const (
	FixInstallExtension = "install_extension"
	FixOpenExtension    = "open_extension"
	FixRetry            = "retry"
)

// ExtensionID is the Playwright Extension in the Chrome Web Store. Its
// manifest carries a fixed key, so an unpacked build has the same ID.
const ExtensionID = "mmlmfjhmonkocbjadbfplnigmagldckm"

const (
	extensionPageURL = "chrome-extension://" + ExtensionID + "/status.html"
	statusTTL        = 15 * time.Second
	retryInstall     = 10 * time.Minute
	installTimeout   = 5 * time.Minute
	// recheckEvery is how often the daemon looks again while the browser
	// isn't ready, so an extension or key added while Mewla runs is picked
	// up without anyone asking.
	recheckEvery = 30 * time.Second
)

type BrowserStatus struct {
	State string `json:"state"`
	// Summary is the one line the app shows.
	Summary string `json:"summary"`
	// Fix is the one action that resolves State, when Mewla can do it.
	Fix     string `json:"fix,omitempty"`
	Profile string `json:"profile,omitempty"`
	// KeyPasted is set when the extension's key was pasted instead of read.
	KeyPasted bool `json:"key_pasted,omitempty"`
	// Error is why the last Add extension did not finish, in Mewla's words;
	// it stays until the next try or until the extension is there.
	Error string `json:"error,omitempty"`
}

type Status struct {
	Enabled  bool            `json:"enabled"`
	Browser  BrowserStatus   `json:"browser"`
	Computer *ComputerStatus `json:"computer,omitempty"`
	// Phone is the person's phone, for agents to use: off until they turn it on.
	Phone *PhoneStatus `json:"phone,omitempty"`
	// IPhone is the person's iPhone through iPhone Mirroring on this Mac: off until they turn it on.
	IPhone *IPhoneStatus `json:"iphone,omitempty"`
	// CodexComputerUse is set when the user's Codex config gives Codex its
	// own computer use. Codex Workers here get it while the switch is on.
	CodexComputerUse bool `json:"codex_computer_use,omitempty"`
}

type settings struct {
	// Off is stored instead of "enabled" so a missing file means on.
	Off bool   `json:"off,omitempty"`
	Key string `json:"pasted_key,omitempty"`
	// Phone is Phone use, off until the person turns it on: stored as on, so a missing file means off.
	Phone bool `json:"phone,omitempty"`
	// IPhone is iPhone use (Labs), stored the same way.
	IPhone bool `json:"iphone,omitempty"`
}

type Service struct {
	dir  string
	home string
	// prepare lets this process download the browser tools. Only the daemon
	// does; a short-lived command would leave a half-finished install.
	prepare bool
	// Lookups, replaced in tests.
	lookChrome  func(home string) (chromeInstall, bool)
	lookNode    func(home string) (node, npm string, ok bool)
	lookDesktop func() ([]string, bool)
	lookCodex   func(home string) bool
	recheck     time.Duration

	mu         sync.Mutex
	settings   settings
	cached     Status
	cachedAt   time.Time
	installing bool
	// adder adds the extension on this screen where adderReady allows;
	// adding is while it does.
	adder        ExtensionAdder
	adderReady   func() bool
	adding       bool
	addErr       string
	installErr   error
	installErrAt time.Time
	computer     *ComputerHooks
	phone        func() phone.Status
	iphone       *IPhoneHooks
	bridge       *Bridge
	// virtual says whether agents work in the agent browser on the virtual
	// screen (always, where the computer has one), and why the browser cannot
	// run on it; nil off Linux.
	virtual func() (on bool, unusable string)
	// executable is the mewla binary the extension's host and the tools'
	// stand-in for Chrome run; replaced in tests.
	executable func() (string, error)
	// leaveChrome: another Mewla on this computer gives agents the person's
	// Chrome (LeaveChromeAlone).
	leaveChrome atomic.Bool
}

// LeaveChromeAlone is for a daemon beside an installed Mewla (Mewla Dev): the
// person's Chrome has one native host manifest, and it is that Mewla's. Agents
// get no Chrome here and the manifest is never written. Call it before Run.
func (s *Service) LeaveChromeAlone() {
	s.leaveChrome.Store(true)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cachedAt = time.Time{}
}

// Bridge is the daemon's side of Mewla's Chrome extension (see bridge.go).
func (s *Service) Bridge() *Bridge {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bridge == nil {
		s.bridge = NewBridge(s.dir)
	}
	return s.bridge
}

// New reads this computer's switch from stateDir. It never touches Chrome.
// The daemon passes prepare=true so it can fetch the browser tools.
func New(stateDir string, prepare bool) (*Service, error) {
	home, _ := os.UserHomeDir()
	s := &Service{dir: filepath.Join(stateDir, "agent-use"), home: home, prepare: prepare, lookChrome: findChrome, lookNode: findNode, lookDesktop: findDesktop, lookCodex: findCodexComputerUse, recheck: recheckEvery, executable: os.Executable}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// loadLocked rereads the switch: the file is shared by the daemon and the
// mewla command, so it is the one truth.
func (s *Service) loadLocked() error {
	raw, err := os.ReadFile(filepath.Join(s.dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		s.settings = settings{}
		return nil
	}
	if err != nil {
		return err
	}
	var next settings
	if err := json.Unmarshal(raw, &next); err != nil {
		return fmt.Errorf("decode agent-use settings: %w", err)
	}
	s.settings = next
	return nil
}

// Status reports what agents can use now. It is cached briefly: reading the
// extension's key copies a small database.
func (s *Service) Status() Status {
	s.mu.Lock()
	if time.Since(s.cachedAt) < statusTTL {
		status := s.cached
		s.mu.Unlock()
		return s.withLive(status)
	}
	s.mu.Unlock()
	return s.Refresh()
}

// SetVirtualScreen says whether agents work in the agent browser on the
// virtual screen, and why that cannot start where it is (see browserLocked).
func (s *Service) SetVirtualScreen(f func() (on bool, unusable string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.virtual = f
	s.cachedAt = time.Time{}
}

// BrowserReady says whether to give a new agent the user's Chrome.
func (s *Service) BrowserReady() bool {
	return s.Status().Browser.State == BrowserReady
}

func (s *Service) Refresh() Status {
	return s.withLive(s.refreshBrowser())
}

func (s *Service) refreshBrowser() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.loadLocked()
	status := Status{Enabled: !s.settings.Off, CodexComputerUse: s.lookCodex(s.home)}
	if s.leaveChrome.Load() {
		status.Browser = BrowserStatus{State: BrowserOff, Summary: "The Mewla installed on this computer gives agents your Chrome."}
	} else if status.Enabled {
		status.Browser, _ = s.browserLocked()
	} else {
		status.Browser = BrowserStatus{State: BrowserOff, Summary: "Agents can't use this computer. Turn it on to let them."}
	}
	if s.prepare && status.Browser.State != s.cached.Browser.State {
		logger.Info("your Chrome state changed", slog.String("state", string(status.Browser.State)))
	}
	s.cached, s.cachedAt = status, time.Now()
	return status
}

// Run looks again on its own while the browser isn't ready: the status is
// otherwise only refreshed when something asks, such as an agent starting,
// so a computer left alone would never fetch the browser tools.
func (s *Service) Run(ctx context.Context) {
	if s.prepare {
		go func() {
			if err := s.Bridge().Serve(ctx); err != nil {
				logger.Error("the extension bridge stopped", applog.Err(err))
			}
		}()
	}
	ticker := time.NewTicker(s.recheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		ready := s.cached.Browser.State == BrowserReady
		s.mu.Unlock()
		if !ready {
			s.Refresh()
		}
	}
}

// launch is everything needed to start the browser tools.
type launch struct {
	node, cli, chrome, profile, key string
	desktop                         []string
	// mewla is set when the browser tools reach Chrome through Mewla's own
	// extension: no key, and the tools' "Chrome" is Mewla's stand-in.
	mewla bool
}

func (s *Service) browserLocked() (BrowserStatus, launch) {
	virtual := false
	if s.virtual != nil {
		on, unusable := s.virtual()
		if on && unusable != "" {
			return BrowserStatus{State: BrowserFailed, Summary: "The virtual screen's browser can't start: " + unusable}, launch{}
		}
		virtual = on
	}
	var chrome chromeInstall
	var desktop []string
	var mewlaIDs []string
	var profile string
	var mewla, ok bool
	if virtual {
		// The agent browser carries Mewla's extension itself, in its own
		// profile on the virtual screen: nothing of the person's Chrome is used.
		mewla = true
	} else {
		chrome, ok = s.lookChrome(s.home)
		if !ok {
			return BrowserStatus{State: BrowserNoChrome, Summary: "Google Chrome isn't installed on this computer."}, launch{}
		}
		desktop, ok = s.lookDesktop()
		if !ok {
			return BrowserStatus{State: BrowserNoDesktop, Summary: "Sign in to this computer's desktop so agents can open Chrome there."}, launch{}
		}
		// Mewla's own extension needs no key. The Playwright extension, which
		// asks the person to copy its key, is still used where that was done.
		var mewlaProfile string
		mewlaProfile, mewlaIDs, mewla = installedMewlaExtension(chrome.UserDataDir)
		if !mewla && s.mewlaExtensionConnectedLocked(chrome.UserDataDir) {
			// Chrome's folder could not say (macOS keeps it from Mewla), but
			// the extension is connected, or has been: it is there, in the
			// profile Chrome uses (unknown here, so none is named).
			mewlaProfile, mewlaIDs, mewla = "", mewlaExtensionIDs(), true
		}
		profile, ok = mewlaProfile, mewla
		if !mewla {
			profile, ok = extensionProfile(chrome.UserDataDir)
		}
		if !ok {
			if s.adding {
				return BrowserStatus{State: BrowserPreparing, Summary: "Mewla is adding its extension to Chrome…"}, launch{}
			}
			if s.addErr != "" {
				return BrowserStatus{State: BrowserNoExtension, Summary: "Couldn't add the Mewla extension to Chrome: " + s.addErr, Fix: FixInstallExtension, Error: s.addErr}, launch{}
			}
			return BrowserStatus{State: BrowserNoExtension, Summary: "Add the Mewla extension to Chrome so agents can use your logged-in sites.", Fix: FixInstallExtension}, launch{}
		}
	}
	status := BrowserStatus{Profile: profile}
	key := s.settings.Key
	if mewla {
		// The browser tools check for a key when they start, though Mewla's
		// extension never asks for one: a made-up one satisfies them.
		key = randomToken()
	} else {
		// The extension's key is the person's to hand over: the extension
		// shows it on its status page and checks it when the browser tools
		// connect. Mewla does not read it out of Chrome's storage.
		if key == "" {
			status.State, status.Fix = BrowserNoKey, FixInstallExtension
			status.Summary = "Add the Mewla extension to Chrome so agents can use your logged-in sites."
			return status, launch{}
		}
		status.KeyPasted = true
	}
	node, npm, ok := s.lookNode(s.home)
	if !ok {
		status.State = BrowserNoNode
		status.Summary = fmt.Sprintf("Install Node.js %d or later on this computer for the browser tools.", nodeMajorMinimum)
		return status, launch{}
	}
	cli := filepath.Join(s.packageDir(), "node_modules", "@playwright", "mcp", "cli.js")
	if !s.installedLocked() {
		if s.installErr != nil && time.Since(s.installErrAt) < retryInstall {
			status.State, status.Fix = BrowserFailed, FixRetry
			status.Summary = "Couldn't download the browser tools: " + firstLine(s.installErr.Error())
			return status, launch{}
		}
		if !s.installing && s.prepare {
			s.installing = true
			go s.install(node, npm)
		}
		status.State, status.Summary = BrowserPreparing, "Getting the browser tools ready…"
		return status, launch{}
	}
	status.State = BrowserReady
	status.Summary = "Agents use your Chrome, in their own tab group."
	if virtual {
		status.Summary = "Agents use their own Chrome on the virtual screen."
	} else if mewla {
		status.Summary = "Agents use your Chrome, in a window of their own."
		if s.prepare {
			if exe, err := s.executable(); err == nil {
				if err := s.InstallNativeHost(chrome.UserDataDir, exe, mewlaIDs); err != nil {
					logger.Warn("couldn't register Mewla's native host with Chrome", applog.Err(err))
				}
				// Keep the folder Chrome loads the extension from current.
				if _, err := os.Stat(filepath.Join(filepath.Dir(s.dir), "extension", "mewla", "manifest.json")); err == nil {
					if _, err := s.ExtensionDir(); err != nil {
						logger.Warn("couldn't refresh the Mewla extension folder", applog.Err(err))
					}
				}
			}
		}
	}
	return status, launch{node: node, cli: cli, chrome: chrome.Executable, profile: profile, key: key, desktop: desktop, mewla: mewla}
}

func (s *Service) packageDir() string { return filepath.Join(s.dir, "playwright-mcp") }

// browserFilesBudget bounds the files agents' browser tools leave behind.
const browserFilesBudget = 256 << 20

func (s *Service) browserFilesDir() string { return filepath.Join(s.dir, "browser-files") }

func lockStamp() string {
	sum := sha256.Sum256(playwrightLock)
	return hex.EncodeToString(sum[:])
}

func (s *Service) installedLocked() bool {
	stamp, err := os.ReadFile(filepath.Join(s.packageDir(), ".mewla-installed"))
	return err == nil && strings.TrimSpace(string(stamp)) == lockStamp()
}

// install puts the pinned Playwright MCP server in Mewla's state, from the
// lockfile's integrity hashes and without running package scripts.
func (s *Service) install(node, npm string) {
	err := s.runInstall(node, npm)
	if err != nil {
		logger.Error("couldn't fetch the browser tools", applog.Err(err))
	}
	s.mu.Lock()
	s.installing = false
	s.installErr, s.installErrAt = err, time.Now()
	s.cachedAt = time.Time{}
	s.mu.Unlock()
}

func (s *Service) runInstall(node, npm string) error {
	dir := s.packageDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, ".mewla-installed"))
	if err := atomicfile.Write(filepath.Join(dir, "package.json"), playwrightPackage, 0o600); err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(dir, "package-lock.json"), playwrightLock, 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	args := []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund", "--loglevel=error"}
	cmd := exec.CommandContext(ctx, npm, args...)
	if strings.HasSuffix(npm, ".js") {
		// npm's own script, run by node: Windows has no npm program, only
		// npm.cmd, a batch file.
		cmd = exec.CommandContext(ctx, node, append([]string{npm}, args...)...)
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return atomicfile.Write(filepath.Join(dir, ".mewla-installed"), []byte(lockStamp()+"\n"), 0o600)
}

// SetEnabled is the app's one switch for this computer.
func (s *Service) SetEnabled(enabled bool) (Status, error) {
	s.mu.Lock()
	_ = s.loadLocked()
	next := s.settings
	next.Off = !enabled
	err := s.saveLocked(next)
	hooks := s.computer
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	if !enabled && hooks != nil {
		// Off means now: an agent using the screen stops at once.
		hooks.Stop()
	}
	return s.Refresh(), nil
}

// SetKey stores a pasted extension key; an empty key goes back to reading it
// from Chrome.
func (s *Service) SetKey(key string) (Status, error) {
	key = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(key), "PLAYWRIGHT_MCP_EXTENSION_TOKEN="))
	if key != "" && !validToken(key) {
		return Status{}, errors.New("that doesn't look like the extension's key")
	}
	s.mu.Lock()
	_ = s.loadLocked()
	next := s.settings
	next.Key = key
	err := s.saveLocked(next)
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	return s.Refresh(), nil
}

func (s *Service) saveLocked(next settings) error {
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	// The pasted key is a credential for the user's browser.
	if err := atomicfile.Write(filepath.Join(s.dir, "settings.json"), raw, 0o600); err != nil {
		return err
	}
	s.settings = next
	return nil
}

// ExtensionAdder adds the extension in dir to the person's Chrome the way a
// person does, on this screen (screen.Service.LoadUnpackedInChrome), and
// returns once connected says it is connected, or why it could not.
type ExtensionAdder func(ctx context.Context, dir string, connected func() bool) error

// SetExtensionAdder lets Add extension do the adding where ready says Mewla
// may use this screen now (Accessibility given); elsewhere it opens Chrome
// and says how.
func (s *Service) SetExtensionAdder(add ExtensionAdder, ready func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adder, s.adderReady = add, ready
}

// startAdding starts adding the extension in the background, or says why
// not; one at a time.
func (s *Service) startAdding(dir string) bool {
	s.mu.Lock()
	add, ready := s.adder, s.adderReady
	s.mu.Unlock()
	if add == nil || (ready != nil && !ready()) {
		return false
	}
	s.mu.Lock()
	if s.adding {
		s.mu.Unlock()
		return true
	}
	s.adding, s.addErr = true, ""
	s.cachedAt = time.Time{}
	s.mu.Unlock()
	go func() {
		bridge := s.Bridge()
		err := add(context.Background(), dir, bridge.HasHost)
		reason := ""
		if err != nil {
			reason = err.Error()
			logger.Warn("couldn't add the Mewla extension to Chrome", applog.Err(err))
		} else {
			logger.Info("added the Mewla extension to Chrome, it is connected")
		}
		s.mu.Lock()
		s.adding, s.addErr = false, reason
		s.cachedAt = time.Time{}
		s.mu.Unlock()
	}()
	return true
}

// Fix performs one of the status's fixes on this computer: it opens the
// extension's store page or its status page (where it shows its key) in the
// user's Chrome, or retries the download.
func (s *Service) Fix(fix string) (Status, error) {
	switch fix {
	case FixInstallExtension, FixOpenExtension:
		chrome, ok := s.lookChrome(s.home)
		if !ok {
			return Status{}, errors.New("Google Chrome isn't installed on this computer")
		}
		args := []string{MewlaStoreURL}
		var unpublished error
		if MewlaStoreURL == "" {
			// Not in the Chrome Web Store yet: the folder to load unpacked.
			dir, err := s.ExtensionDir()
			if err != nil {
				return Status{}, err
			}
			args = []string{"chrome://extensions"}
			// Allow the extension before it exists, so that it connects the
			// moment it is loaded.
			if exe, err := s.executable(); err == nil {
				if err := s.InstallNativeHost(chrome.UserDataDir, exe, mewlaExtensionIDs()); err != nil {
					logger.Warn("couldn't register Mewla's native host with Chrome", applog.Err(err))
				}
			}
			// Where Mewla may use this screen, it adds the extension itself.
			if fix == FixInstallExtension && s.startAdding(dir) {
				return s.Refresh(), nil
			}
			unpublished = fmt.Errorf("Add the Mewla extension from a folder: in Chrome's extensions page (opened), turn on Developer mode, choose Load unpacked and pick %s", dir)
		}
		if fix == FixOpenExtension {
			args = []string{extensionPageURL}
			if profile, ok := extensionProfile(chrome.UserDataDir); ok {
				args = append([]string{"--profile-directory=" + profile}, args...)
			}
		}
		// Chrome hands the page to the running browser, or starts it (on a Mac
		// that takes a second Chrome, -n: open tells a running one no args).
		cmd := chromeCommand(runtime.GOOS, chrome.Executable, []string{"-n"}, args)
		if err := startChromeProcess(cmd); err != nil {
			return Status{}, fmt.Errorf("open Chrome: %w", err)
		}
		go func() { _ = cmd.Wait() }()
		if unpublished != nil && fix == FixInstallExtension {
			return s.Refresh(), unpublished
		}
	case FixRetry:
		s.mu.Lock()
		s.installErr = nil
		s.mu.Unlock()
	case FixOpenSettings:
		s.mu.Lock()
		hooks := s.computer
		s.mu.Unlock()
		if hooks == nil {
			return Status{}, errors.New("no agent can use this computer's screen")
		}
		permission := hooks.Status().Permission
		if permission == "" {
			return s.Refresh(), nil
		}
		return s.OpenSettingsFor(permission)
	default:
		return Status{}, fmt.Errorf("unknown fix %q", fix)
	}
	return s.Refresh(), nil
}

// OpenSettingsFor opens this computer's settings on one permission's list:
// the next step a restart that left that grant waiting offers, whichever
// grant the status names first.
func (s *Service) OpenSettingsFor(permission string) (Status, error) {
	s.mu.Lock()
	hooks := s.computer
	s.mu.Unlock()
	if hooks == nil || hooks.OpenSettings == nil {
		return Status{}, errors.New("no agent can use this computer's screen")
	}
	if err := hooks.OpenSettings(permission); err != nil {
		return Status{}, err
	}
	return s.Refresh(), nil
}

// MCPServer returns the browser tools' command for an agent, or why there is
// none. The extension's key travels only in the child's environment.
func (s *Service) MCPServer() (argv []string, env []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, nil, err
	}
	if s.settings.Off {
		return nil, nil, errors.New("agents can't use this computer: it is turned off in the app")
	}
	status, l := s.browserLocked()
	if status.State != BrowserReady {
		return nil, nil, errors.New(status.Summary)
	}
	if err := os.MkdirAll(s.browserFilesDir(), 0o700); err != nil {
		return nil, nil, err
	}
	fastActionsPath := filepath.Join(s.dir, "fast-actions.cjs")
	if err := atomicfile.Write(fastActionsPath, fastActions, 0o600); err != nil {
		return nil, nil, err
	}
	executable := l.chrome
	var shimEnv []string
	if l.mewla {
		exe, err := s.executable()
		if err != nil {
			return nil, nil, err
		}
		if executable, shimEnv, err = s.openShim(exe); err != nil {
			return nil, nil, err
		}
	}
	argv = []string{l.node, l.cli, "--extension", "--executable-path", executable}
	// No profile when Chrome's own folder can't be read: Chrome opens the one it used last.
	if l.profile != "" {
		argv = append(argv, "--profile-dir-name", l.profile)
	}
	argv = append(argv,
		// An action answers with what changed, not the whole page: a busy
		// app's page is hundreds of thousands of tokens, which the agent
		// asks for, when it needs it, with browser_find or browser_snapshot.
		"--snapshot-mode", "none",
		// Playwright waits 500 ms after every action for the page to settle,
		// twice if it fired requests, on top of waiting for those requests.
		// An agent's next call comes seconds later, so most of it is dead
		// time; 100 ms still lets a script read what a click changed through
		// React-style renders. Measured: a 150 ms timer after a click is read
		// stale at 100, fresh at 500; a fetch is fresh at every value.
		"--timeout-settle", "100",
		// A page that never finishes loading must not hold the agent: a
		// navigation answers within this, and the agent reads what is there.
		"--timeout-navigation", "12000",
		// A tab an agent works in is never the one on screen, so Chrome gives
		// it a frame or two a second, and Playwright's click waits for two
		// frames: one to two seconds each. This checks the same things (there,
		// enabled, uncovered) without frames; a click takes about 0.1 s.
		"--init-page", fastActionsPath,
		// An action's answer doesn't repeat the Playwright code it ran: for
		// browser_run_code_unsafe that is the agent's whole script again.
		"--codegen", "none",
		// Files Playwright names itself (console logs, screenshots,
		// downloads) stay in Mewla's state, not in the Worker's project,
		// within a budget that drops the oldest first.
		"--output-dir", s.browserFilesDir(), "--output-max-size", strconv.Itoa(browserFilesBudget), "--file-paths", "absolute",
	)
	// Agents' MCP hosts pass only a few variables on; Chrome also needs the
	// desktop session, found by the daemon side.
	replaced := map[string]bool{envName("PATH"): true, envName(OpenShimEnv): true}
	for _, entry := range l.desktop {
		name, _, _ := strings.Cut(entry, "=")
		replaced[envName(name)] = true
	}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !replaced[envName(name)] && !strings.HasPrefix(name, "PLAYWRIGHT_MCP_") {
			env = append(env, entry)
		}
	}
	env = append(env, l.desktop...)
	env = append(env, shimEnv...)
	env = append(env,
		"PLAYWRIGHT_MCP_EXTENSION_TOKEN="+l.key,
		"PATH="+filepath.Dir(l.node)+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	return argv, env, nil
}

// envName is how the system compares a variable's name: Windows ignores
// case, so its Path is PATH.
func envName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// randomToken is a key for the browser tools that nothing else will check.
func randomToken() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if len(line) > 160 {
		line = line[:160] + "…"
	}
	return line
}

// validToken accepts the extension's base64url keys and nothing that could
// smuggle other text into an environment variable.
func validToken(token string) bool {
	if len(token) < 16 || len(token) > 256 {
		return false
	}
	for _, r := range token {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '=') {
			return false
		}
	}
	return true
}
