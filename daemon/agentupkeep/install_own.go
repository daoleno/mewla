package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/providerpaths"
)

// The own installers of Grok, OpenCode and pi. Grok's and OpenCode's programs
// are one file each: the one that was tried is put where their updaters put
// it, so a release is fetched once.

const (
	grokPackage     = "@xai-official/grok"
	opencodePackage = "@opencode/cli"
	piPackage       = "@earendil-works/pi-coding-agent"
)

// Where the releases are: Grok's second address where the first cannot be
// reached, as its installer has them. Tests replace them.
var (
	opencodeInstallerURL = "https://opencode.ai/v2/install"
	opencodeLatestURL    = "https://opencode.ai/update/api/latest/cli/npm"
	piLatestURL          = "https://pi.dev/api/latest-version"
	piReleaseURL         = "https://pi.dev/api/installer/releases/%s/%s"

	grokInstallerURL = "https://x.ai/cli/install.sh"
	grokChannelURLs  = []string{"https://x.ai/cli/%s", "https://storage.googleapis.com/grok-build-public-artifacts/cli/%s"}
)

// personSets is what a person sets a variable to, in the environment of this
// daemon or in their shell's profile.
func personSets(name string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return hostdeps.LoginShellEnv(name)
}

func switchedOff(name string) bool {
	switch strings.ToLower(personSets(name)) {
	case "", "0", "false", "off", "no":
		return false
	}
	return true
}

// grokSettings are what a person's Grok config says about its updates.
type grokSettings struct {
	CLI struct {
		AutoUpdate *bool  `toml:"auto_update"`
		Channel    string `toml:"channel"`
		Maximum    string `toml:"maximum_version"`
		Hard       string `toml:"required_maximum_version"`
	} `toml:"cli"`
}

// grokSystemDir is where an organisation's files for Grok are; tests replace it.
var grokSystemDir = "/etc/grok"

// grokManaged: an organisation sets this Grok up, its updates included.
func grokManaged(home string) bool {
	for _, dir := range []string{home, grokSystemDir} {
		for _, name := range []string{"managed_config.toml", "requirements.toml"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return true
			}
		}
	}
	return false
}

func grokSource(c agentcopy.Copy, path string) (source, *left) {
	home := providerpaths.GrokHome(homeDir())
	src, leave := grokInstall(c, path, home)
	if leave != nil {
		return nil, leave
	}
	if grokManaged(home) {
		return nil, &left{Code: ReasonTurnedOff}
	}
	var settings grokSettings
	_, _ = toml.DecodeFile(filepath.Join(home, "config.toml"), &settings)
	channel := strings.ToLower(strings.TrimSpace(settings.CLI.Channel))
	switch {
	case switchedOff("GROK_DISABLE_AUTOUPDATER"), settings.CLI.AutoUpdate != nil && !*settings.CLI.AutoUpdate:
		// `grok update --version` sets the same for a version chosen by name.
		return nil, &left{Code: ReasonTurnedOff, Command: src.Command()}
	case settings.CLI.Maximum+settings.CLI.Hard != "":
		return nil, &left{Code: ReasonPinned, Command: src.Command()}
	case channel != "" && channel != "stable":
		return nil, &left{Code: ReasonOtherTool, Command: "grok update"}
	}
	return src, nil
}

func grokInstall(c agentcopy.Copy, path, home string) (source, *left) {
	if c.Manager != agentcopy.Installer {
		return otherInstall(c, path, grokPackage)
	}
	src := &grokInstaller{home: c.Root, release: c.Real, path: path}
	if src.links(); len(src.names) == 0 {
		return nil, &left{Code: ReasonOtherTool, Command: src.Command()}
	}
	if !writable(filepath.Join(c.Root, "downloads")) || !writable(filepath.Join(c.Root, "bin")) {
		return nil, &left{Code: ReasonNotWritable}
	}
	return src, nil
}

// grokInstaller is Grok's own per-user install: each version is a file in
// downloads, and the names in bin are links to the one that runs.
type grokInstaller struct {
	home, release, path string
	names               []string
}

var grokReleaseRe = regexp.MustCompile(`^grok-(\d+\.\d+\.\d+)-(.+)$`)

// links notes the names in bin that run the release. Cursor's CLI may have
// taken one of them.
func (s *grokInstaller) links() {
	entries, _ := os.ReadDir(filepath.Join(s.home, "bin"))
	for _, entry := range entries {
		name := filepath.Join(s.home, "bin", entry.Name())
		if real, err := filepath.EvalSymlinks(name); err == nil && real == s.release && entry.Type()&fs.ModeSymlink != 0 {
			s.names = append(s.names, name)
		}
	}
}

func grokLatest(ctx context.Context, channel string) (string, error) {
	var failed error
	for _, url := range grokChannelURLs {
		raw, err := fetch(ctx, fmt.Sprintf(url, channel), 4<<10)
		version := strings.TrimSpace(string(raw))
		if err == nil && stable(version) {
			return version, nil
		}
		if err == nil {
			err = fmt.Errorf("%s names no release", fmt.Sprintf(url, channel))
		}
		failed = errors.Join(failed, err)
	}
	return "", failed
}

func (s *grokInstaller) Latest(ctx context.Context) (string, error) { return grokLatest(ctx, "stable") }
func (*grokInstaller) Command() string                              { return "grok update" }
func (*grokInstaller) Tidy()                                        {}

func (s *grokInstaller) Keeps() (string, []string) {
	return s.home, append(slices.Clone(s.names), s.release)
}

// Stage runs Grok's installer in a home of its own.
func (s *grokInstaller) Stage(ctx context.Context, dir, version string) (string, error) {
	home := filepath.Join(dir, "install")
	if err := runInstaller(ctx, grokInstallerURL, dir, home, s.path, version); err != nil {
		return "", err
	}
	return filepath.Join(home, ".grok", "bin", "grok"), nil
}

func (s *grokInstaller) Install(ctx context.Context, dir, version string) error {
	tried, err := filepath.EvalSymlinks(filepath.Join(dir, "install", ".grok", "bin", "grok"))
	if err != nil {
		if tried, err = s.Stage(ctx, dir, version); err == nil {
			tried, err = filepath.EvalSymlinks(tried)
		}
		if err != nil {
			return err
		}
	}
	downloads := filepath.Join(s.home, "downloads")
	was := grokReleaseRe.FindStringSubmatch(filepath.Base(s.release))
	platform := strings.TrimPrefix(filepath.Base(tried), "grok-")
	if m := grokReleaseRe.FindStringSubmatch(filepath.Base(tried)); m != nil {
		platform = m[2]
	}
	release := filepath.Join(downloads, "grok-"+version+"-"+platform)
	if err := moveInto(tried, release); err != nil {
		return err
	}
	for _, name := range s.names {
		if err := relink(filepath.Join("..", "downloads", filepath.Base(release)), name); err != nil {
			return err
		}
	}
	// As Grok's updater does: the version of before stays, older ones go.
	entries, _ := os.ReadDir(downloads)
	for _, entry := range entries {
		m := grokReleaseRe.FindStringSubmatch(entry.Name())
		if m != nil && was != nil && newer(was[1], m[1]) {
			_ = os.Remove(filepath.Join(downloads, entry.Name()))
		}
	}
	return nil
}

// moveInto puts the program from in the place of to in one step, so that what
// runs keeps the file it has.
func moveInto(from, to string) error {
	next := to + ".mewla-new"
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if os.Rename(from, next) != nil {
		if err := copyFile(from, next, 0o755); err != nil {
			_ = os.Remove(next)
			return err
		}
	}
	// Dated now: a program of 1985 (OpenCode's) would not show that it is new.
	if err := errors.Join(os.Chmod(next, 0o755), os.Chtimes(next, time.Now(), time.Now()), os.Rename(next, to)); err != nil {
		_ = os.Remove(next)
		return err
	}
	return nil
}

func relink(target, name string) error {
	next := name + ".mewla-new"
	_ = os.Remove(next)
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, name)
}

// runInstaller runs an agent's install script with home as the home it
// installs to and nothing of the person's.
func runInstaller(ctx context.Context, url, dir, home, path string, args ...string) error {
	script, err := fetch(ctx, url, 4<<20)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "install.sh")
	if err := errors.Join(os.MkdirAll(home, 0o700), os.WriteFile(file, script, 0o600)); err != nil {
		return err
	}
	// Its folders are on PATH already: it has no profile to change, and links
	// itself into no other folder there.
	env := trialEnv(home, joinPath(append([]string{filepath.Join(home, ".grok", "bin"), filepath.Join(home, ".opencode", "bin")}, filepath.SplitList(path)...)...))
	_, err = tool(ctx, installTimeout, env, "bash", append([]string{file}, args...)...)
	return err
}

// trialEnv is the environment of what is tried: nothing of the person's but
// the way to the network.
func trialEnv(home, path string, more ...string) []string {
	env := []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + path, "SHELL=/bin/sh", "TERM=xterm-256color", "LANG=C.UTF-8"}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE", "NODE_EXTRA_CA_CERTS", "NPM_CONFIG_REGISTRY", "TMPDIR":
			env = append(env, entry)
		}
	}
	return append(env, more...)
}

// opencodeUpdates is why OpenCode is left alone, "" when it is not: what its
// own updater reads, in its order. "notify" is its default too, but a person who
// wrote it down asked to be told and to decide.
func opencodeUpdates() string {
	if value := strings.ToLower(personSets("OPENCODE_DISABLE_AUTOUPDATE")); value == "1" || value == "true" {
		return ReasonTurnedOff
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(homeDir(), ".config")
	}
	reason := ""
	for _, name := range []string{"config.json", "opencode.json", "opencode.jsonc"} {
		raw, err := os.ReadFile(filepath.Join(config, "opencode", name))
		if err != nil {
			continue
		}
		var settings struct {
			Update     *string          `json:"update"`
			AutoUpdate *json.RawMessage `json:"autoupdate"`
		}
		if json.Unmarshal(plainJSON(raw), &settings) != nil {
			continue
		}
		if settings.Update != nil {
			reason = map[string]string{"disable": ReasonTurnedOff, "notify": ReasonNotify}[*settings.Update]
		} else if settings.AutoUpdate != nil {
			reason = map[string]string{"false": ReasonTurnedOff, `"notify"`: ReasonNotify}[string(*settings.AutoUpdate)]
		}
	}
	return reason
}

// plainJSON takes the comments and trailing commas out of a JSONC file.
func plainJSON(raw []byte) []byte {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '"':
			start := i
			for i++; i < len(raw) && raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
			out = append(out, raw[start:min(i+1, len(raw))]...)
		case raw[i] == '/' && i+1 < len(raw) && raw[i+1] == '/':
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
		case raw[i] == '/' && i+1 < len(raw) && raw[i+1] == '*':
			for i += 2; i+1 < len(raw) && (raw[i] != '*' || raw[i+1] != '/'); i++ {
			}
			i++
		case raw[i] == '}' || raw[i] == ']':
			trimmed := strings.TrimRight(string(out), " \t\r\n")
			out = append([]byte(strings.TrimSuffix(trimmed, ",")), raw[i])
		default:
			out = append(out, raw[i])
		}
	}
	return out
}

func opencodeSource(c agentcopy.Copy, path string) (source, *left) {
	src, leave := opencodeInstall(c, path)
	if leave != nil {
		return nil, leave
	}
	if reason := opencodeUpdates(); reason != "" {
		return nil, &left{Code: reason, Command: src.Command()}
	}
	return src, nil
}

func opencodeInstall(c agentcopy.Copy, path string) (source, *left) {
	if c.Manager != agentcopy.Installer {
		return otherInstall(c, path, opencodePackage)
	}
	if !writable(filepath.Dir(c.Real)) || !writable(c.Root) {
		return nil, &left{Code: ReasonNotWritable}
	}
	return &opencodeInstaller{home: c.Root, program: c.Real, path: path}, nil
}

// opencodeOne: Mewla runs OpenCode 2 only.
func opencodeOne(version string) *left {
	if strings.HasPrefix(version, "1.") || strings.HasPrefix(version, "0.") {
		return &left{Code: ReasonOtherTool, Command: hostdeps.OpenCodeInstall}
	}
	return nil
}

// opencodeInstaller is OpenCode's own per-user install, one file.
type opencodeInstaller struct{ home, program, path string }

func opencodeLatest(ctx context.Context) (string, error) { return releaseAt(ctx, opencodeLatestURL) }

// releaseAt reads the version a release answer names.
func releaseAt(ctx context.Context, url string) (string, error) {
	raw, err := fetch(ctx, url, 1<<20)
	if err != nil {
		return "", err
	}
	var release struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &release); err != nil || !stable(release.Version) {
		return "", fmt.Errorf("%s names no release", url)
	}
	return release.Version, nil
}

func (*opencodeInstaller) Latest(ctx context.Context) (string, error) { return opencodeLatest(ctx) }
func (*opencodeInstaller) Command() string                            { return "opencode upgrade" }
func (*opencodeInstaller) Tidy()                                      {}
func (s *opencodeInstaller) Keeps() (string, []string)                { return s.home, []string{s.program} }

func (s *opencodeInstaller) Stage(ctx context.Context, dir, version string) (string, error) {
	home := filepath.Join(dir, "install")
	if err := runInstaller(ctx, opencodeInstallerURL, dir, home, s.path, "--version", version, "--no-modify-path"); err != nil {
		return "", err
	}
	return filepath.Join(home, ".opencode", "bin", "opencode"), nil
}

// Install does the installer's last step with the file it was given. (Its
// --binary option writes into the program that runs: "Text file busy".)
func (s *opencodeInstaller) Install(ctx context.Context, dir, version string) error {
	tried := filepath.Join(dir, "install", ".opencode", "bin", "opencode")
	if _, err := os.Stat(tried); err != nil {
		if tried, err = s.Stage(ctx, dir, version); err != nil {
			return err
		}
	}
	return moveInto(tried, s.program)
}

func piSource(c agentcopy.Copy, path string) (source, *left) {
	src, leave := piInstall(c, path)
	if leave != nil {
		return nil, leave
	}
	// The person's own way to update pi, which `pi update` runs.
	var settings struct {
		Command []string `json:"selfUpdateCommand"`
	}
	if raw, err := os.ReadFile(filepath.Join(providerpaths.PiAgentDir(homeDir()), "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &settings)
	}
	if len(settings.Command) > 0 || personSets("PI_SELF_UPDATE_COMMAND") != "" {
		return nil, &left{Code: ReasonOtherTool, Command: "pi update"}
	}
	return src, nil
}

func piInstall(c agentcopy.Copy, path string) (source, *left) {
	if c.Manager != agentcopy.Installer {
		src, leave := otherInstall(c, path, piPackage)
		if leave != nil && leave.Command == "" && c.Package != "" {
			leave.Command = "pi update" // from its name of before
		}
		return src, leave
	}
	if !writable(c.Root) || !writable(filepath.Join(c.Root, "releases")) {
		return nil, &left{Code: ReasonNotWritable}
	}
	return &piInstaller{root: c.Root, program: c.Program, path: path}, nil
}

// piInstaller is pi's own per-user install: a folder for each release, and a
// note which one runs. `pi update` keeps the one of before, which open ones use.
type piInstaller struct{ root, program, path string }

func piLatest(ctx context.Context) (string, error) { return releaseAt(ctx, piLatestURL) }

func (*piInstaller) Latest(ctx context.Context) (string, error) { return piLatest(ctx) }
func (*piInstaller) Command() string                            { return "pi update" }
func (*piInstaller) Tidy()                                      {}

func (s *piInstaller) Keeps() (string, []string) {
	paths := []string{filepath.Join(s.root, "current-version")}
	if raw, err := os.ReadFile(paths[0]); err == nil && stable(string(raw)) {
		paths = append(paths, filepath.Join(s.root, "releases", strings.TrimSpace(string(raw))))
	}
	return s.root, paths
}

// nodePath puts the Node that pi's installer may have brought first, as its
// launcher does.
func (s *piInstaller) nodePath() string {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(homeDir(), ".local", "share")
	}
	if node := filepath.Join(data, "pi-node", "current", "bin"); writable(filepath.Join(node, "node")) {
		return joinPath(append([]string{node}, filepath.SplitList(s.path)...)...)
	}
	return s.path
}

// Stage does what `pi update` does before it switches over: the release's own
// package list, installed as it stands.
func (s *piInstaller) Stage(ctx context.Context, dir, version string) (string, error) {
	folder := filepath.Join(dir, "package")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	for _, name := range []string{"package.json", "package-lock.json"} {
		raw, err := fetch(ctx, fmt.Sprintf(piReleaseURL, version, name), 16<<20)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(folder, name), raw, 0o600); err != nil {
			return "", err
		}
	}
	path := s.nodePath()
	npm, err := lookIn(path, "npm")
	if err != nil {
		return "", err
	}
	if _, err := tool(ctx, installTimeout, personEnv(path), npm, "ci", "--prefix", folder, "--ignore-scripts", "--omit=dev", "--no-audit", "--no-fund"); err != nil {
		return "", err
	}
	return filepath.Join(folder, "node_modules", ".bin", "pi"), nil
}

func (s *piInstaller) Install(ctx context.Context, _, _ string) error {
	_, err := tool(ctx, installTimeout, personEnv(s.nodePath()), s.program, "update")
	return err
}
