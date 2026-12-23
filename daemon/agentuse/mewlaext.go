package agentuse

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// The Mewla extension is Mewla's own extension, derived from Playwright's. It
// needs no key: Chrome starts Mewla's native messaging host only for this
// extension's ID, and the host joins it to the daemon (see bridge.go). It
// opens the agent's tabs in a window of their own, which the person's tabs
// never share and which can sit on the display Mewla keeps for agents.

//go:embed extension/manifest.json extension/background.js extension/relay.js extension/frames.js extension/sitedata.js extension/status.html extension/status.js extension/LICENSE-NOTICE.md extension/icons/*.png
var extensionFiles embed.FS

// MewlaExtensionID is the ID the key in the extension's own manifest fixes:
// the folder Mewla writes for loading unpacked has it. The Chrome Web Store
// assigns its own ID on the first upload (its manifest carries no key), which
// is MewlaStoreExtensionID once the item exists.
const MewlaExtensionID = "keclgeaemhlgnnhocopjklenhgfimmjh"

// MewlaStoreExtensionID is the Chrome Web Store item's ID; empty until the
// first upload has assigned it (see the submit steps).
const MewlaStoreExtensionID = ""

// mewlaExtensionIDs are the IDs the extension can have.
func mewlaExtensionIDs() []string {
	ids := []string{MewlaExtensionID}
	if MewlaStoreExtensionID != "" {
		ids = append([]string{MewlaStoreExtensionID}, ids...)
	}
	return ids
}

// installedMewlaExtension is the Chrome profile that has the extension, and
// the IDs it has it under. Only an ID found installed is allowed to talk to
// the native host, so an extension nobody added can't claim the other one's.
func installedMewlaExtension(userDataDir string) (profile string, ids []string, ok bool) {
	for _, id := range mewlaExtensionIDs() {
		p, found := profileWithExtension(userDataDir, id)
		if !found {
			continue
		}
		if profile == "" {
			profile = p
		}
		if p == profile {
			ids = append(ids, id)
		}
	}
	return profile, ids, profile != ""
}

// connectedMarker, in the agent use folder, says the person's Chrome had the
// Mewla extension connected once: where Chrome's own folder cannot be read,
// it stands for the extension while Chrome is closed.
const connectedMarker = "mewla-extension-connected"

// mewlaExtensionConnectedLocked says whether the Mewla extension is in the
// person's Chrome by what it did rather than by Chrome's files: it is
// connected now, or, where Chrome's folder can't be read, it connected
// before. A connected extension is never asked to be added.
func (s *Service) mewlaExtensionConnectedLocked(userDataDir string) bool {
	if s.bridge != nil && s.bridge.HasHost() {
		return true
	}
	if chromeFolderReadable(userDataDir) {
		return false
	}
	_, err := os.Stat(filepath.Join(s.dir, connectedMarker))
	return err == nil
}

// chromeFolderReadable says whether this process may read Chrome's folder.
// macOS keeps an app out of another app's data unless the person allows it
// (Privacy & Security › Files & Folders, or Full Disk Access): the folder
// is there and listing it is refused. A folder that is not there reads as
// readable: there is nothing in it to find.
func chromeFolderReadable(userDataDir string) bool {
	_, err := os.ReadDir(userDataDir)
	return !errors.Is(err, fs.ErrPermission)
}

// NativeHostName is the name the extension asks Chrome for.
const NativeHostName = "com.mewla.browser"

// OpenShimEnv, set to the state directory, makes Mewla's executable act as
// the program the browser tools start in place of Chrome (see openShim).
const OpenShimEnv = "MEWLA_CHROME_FOR_TOOLS_STATE_DIR"

// MewlaStoreURL is where the person adds the extension. It stays empty until
// the extension is published; until then it is added from the folder
// ExtensionDir writes.
var MewlaStoreURL = ""

// ExtensionDir writes the extension's files and returns the folder, which
// Chrome can load unpacked.
func (s *Service) ExtensionDir() (string, error) {
	// A stable folder in Mewla's own state, where Chrome keeps loading it from.
	dir := filepath.Join(filepath.Dir(s.dir), "extension", "mewla")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	err := fs.WalkDir(extensionFiles, "extension", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := extensionFiles.ReadFile(path)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, "extension/")
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755); err != nil {
			return err
		}
		return atomicfile.Write(filepath.Join(dir, rel), raw, 0o644)
	})
	return dir, err
}

// hostManifest is Chrome's native messaging host manifest.
type hostManifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// InstallNativeHost writes the host manifest where Chrome looks for the
// user's own (no administrator rights), and the launcher it points to. Chrome
// runs the launcher with the extension's origin as its argument; the launcher
// runs `mewla agent-use native-host`. It is written again whenever the Mewla
// binary moves.
func (s *Service) InstallNativeHost(userDataDir, mewla string, extensionIDs []string) error {
	if s.leaveChrome.Load() {
		return nil
	}
	return s.installNativeHost(userDataDir, mewla, extensionIDs, false)
}

// PrepareAgentBrowser is what the agent browser's Chrome needs before it
// starts: Mewla's native host registered in its profile, as the host of the
// agent browser, and the extension's folder, which is loaded into Chrome
// each time it starts.
func (s *Service) PrepareAgentBrowser(userDataDir string) (string, error) {
	exe, err := s.executable()
	if err != nil {
		return "", err
	}
	if err := s.installNativeHost(userDataDir, exe, []string{MewlaExtensionID}, true); err != nil {
		return "", err
	}
	return s.ExtensionDir()
}

func (s *Service) installNativeHost(userDataDir, mewla string, extensionIDs []string, agent bool) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	name, flag := "native-host", ""
	if agent {
		name, flag = "native-host-agent", " --agent"
	}
	launcher := filepath.Join(s.dir, name+nativeHostLauncherExt)
	if err := atomicfile.Write(launcher, nativeHostLauncher(mewla, filepath.Dir(s.dir), flag), 0o700); err != nil {
		return err
	}
	manifest := hostManifest{
		Name:        NativeHostName,
		Description: "Mewla: lets the agents Mewla starts use this Chrome in a window of their own",
		Path:        launcher,
		Type:        "stdio",
	}
	for _, id := range extensionIDs {
		manifest.AllowedOrigins = append(manifest.AllowedOrigins, "chrome-extension://"+id+"/")
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return s.registerNativeHost(userDataDir, agent, append(raw, '\n'))
}

// writeIfChanged writes path unless it already holds raw.
func writeIfChanged(path string, raw []byte) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(raw) {
		return nil
	}
	return atomicfile.Write(path, raw, 0o644)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// toolsRequest is what the shim's arguments say: the relay to connect to,
// the client's name, and the profile Chrome would have opened.
type toolsRequest struct {
	RelayURL string
	Client   string
	Profile  string
}

func parseToolsArgs(args []string) (toolsRequest, error) {
	var req toolsRequest
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--profile-directory="):
			req.Profile = strings.TrimPrefix(a, "--profile-directory=")
		case strings.HasPrefix(a, "chrome-extension://"):
			u, err := url.Parse(a)
			if err != nil {
				return req, err
			}
			req.RelayURL = u.Query().Get("mcpRelayUrl")
			var client struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal([]byte(u.Query().Get("client")), &client)
			req.Client = client.Name
		}
	}
	if req.RelayURL == "" {
		return req, errors.New("no relay address in the browser tools' request")
	}
	return req, nil
}

// openForToolsWait is how long OpenForTools waits for the extension.
var openForToolsWait = 25 * time.Second

// OpenForTools answers the browser tools' request to open Chrome: the Mewla
// extension connects to their relay in a window of its own. When Chrome isn't
// running it is started without a window, only to run the extension.
func OpenForTools(stateDir string, args []string, startChrome func(profile string) error) error {
	req, err := parseToolsArgs(args)
	if err != nil {
		return err
	}
	dir := filepath.Join(stateDir, "agent-use")
	started := false
	deadline := time.Now().Add(openForToolsWait)
	for {
		err := ConnectViaBridgeFor(dir, req.RelayURL, req.Client, strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")))
		if err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "isn't connected") {
			return err
		}
		if !started {
			started = true
			if startChrome != nil {
				if serr := startChrome(req.Profile); serr != nil {
					return fmt.Errorf("couldn't start Chrome: %w", serr)
				}
			}
		}
		if time.Now().After(deadline) {
			// It connected once, but not now with Chrome running: it was
			// removed, so the old connection no longer stands for it.
			_ = os.Remove(filepath.Join(dir, connectedMarker))
			return errors.New("Chrome started but the Mewla extension did not connect: is it added to this profile, and is Chrome allowed to run it?")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// StartChromeForExtension starts Chrome in the background with no window, as
// Chrome does to run an extension alone. On a Mac it is opened with -g, so it
// doesn't come to the front of what the person is using.
func StartChromeForExtension(chrome chromeInstall, profile string) error {
	args := []string{"--no-startup-window", "--no-first-run"}
	if profile != "" {
		args = append(args, "--profile-directory="+profile)
	}
	cmd := chromeCommand(runtime.GOOS, chrome.Executable, []string{"-g", "-j"}, args)
	if runtime.GOOS == "linux" {
		cmd.Env = os.Environ()
	}
	if err := startChromeProcess(cmd); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// chromeCommand starts Chrome with args. On a Mac through /usr/bin/open, with
// its options how: Chrome copies its own app as it starts, and macOS holds
// what it does against the app that started it, so a Chrome run by the daemon
// itself had macOS say "Mewla was prevented from modifying apps on your Mac".
func chromeCommand(goos, executable string, how, args []string) *exec.Cmd {
	if goos == "darwin" {
		if app := macAppOf(executable); app != "" {
			return exec.Command("/usr/bin/open", slices.Concat(how, []string{"-a", app, "--args"}, args)...)
		}
	}
	return exec.Command(executable, args...)
}

// macAppOf is the .app bundle holding an executable inside it, or "".
func macAppOf(executable string) string {
	if i := strings.Index(executable, ".app/Contents/MacOS/"); i >= 0 {
		return executable[:i+len(".app")]
	}
	return ""
}

// FindChrome is the user's Google Chrome, for the commands that start it.
func FindChrome() (chromeInstall, bool) {
	home, _ := os.UserHomeDir()
	return findChrome(home)
}
