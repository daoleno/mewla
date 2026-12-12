package macupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/selfupdate"
)

// The release's real manifest and signature check out against the key the
// app carries (client/macos/update-public-key.txt): the daemon reads what
// NSH's updater reads, signed as it is.
func TestThePublishedManifestVerifiesWithTheAppsKey(t *testing.T) {
	key, err := os.ReadFile("../../client/macos/update-public-key.txt")
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := os.ReadFile("testdata/latest-0.4.38.json")
	signature, _ := os.ReadFile("testdata/latest-0.4.38.json.sig")
	if err := VerifyManifest(string(key), manifest, signature); err != nil {
		t.Fatalf("published 0.4.38 manifest: %v", err)
	}
	tampered := bytes.Replace(manifest, []byte("0.4.38"), []byte("0.4.99"), 1)
	if err := VerifyManifest(string(key), tampered, signature); err == nil {
		t.Fatal("a changed manifest verified")
	}
}

type release struct {
	key     ed25519.PrivateKey
	config  Config
	archive []byte
	server  *httptest.Server
	served  map[string][]byte
	ranges  []string
}

func newRelease(t *testing.T, id, current, version string, archive []byte) *release {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := &release{key: private, archive: archive, served: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		body, ok := r.served[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		r.ranges = append(r.ranges, req.Header.Get("Range"))
		http.ServeContent(w, req, "", time.Time{}, bytes.NewReader(body))
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	r.config = Config{ID: "com.daoleno.mewla", Version: current, URL: r.server.URL + "/stable/latest.json", PublicKey: base64.StdEncoding.EncodeToString(public)}
	r.publish(id, version)
	return r
}

func (r *release) publish(id, version string) {
	sum := sha256.Sum256(r.archive)
	manifest, _ := json.Marshal(map[string]any{
		"id": id, "version": version,
		"platforms": map[string]any{Platform: map[string]any{"url": "Mewla-" + version + "-macos-aarch64.zip", "sha256": hex.EncodeToString(sum[:]), "size": len(r.archive)}},
	})
	r.served["/stable/latest.json"] = manifest
	r.served["/stable/latest.json.sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(r.key, append([]byte(manifestContext), manifest...))))
	r.served["/stable/Mewla-"+version+"-macos-aarch64.zip"] = r.archive
}

func TestLatestOffersOnlyANewerSignedReleaseForThisApp(t *testing.T) {
	r := newRelease(t, "com.daoleno.mewla", "0.4.39", "0.4.40", []byte("archive"))
	client := &Client{HTTP: r.server.Client(), Config: r.config}
	got, err := client.Latest(context.Background(), "0.4.39")
	if err != nil || got == nil || got.Version != "0.4.40" || !strings.HasSuffix(got.URL, "/stable/Mewla-0.4.40-macos-aarch64.zip") || got.Size != 7 {
		t.Fatalf("Latest = %+v, %v", got, err)
	}
	if got, err := client.Latest(context.Background(), "0.4.40"); got != nil || err != nil {
		t.Fatalf("same version: %+v, %v", got, err)
	}
	if got, err := client.Latest(context.Background(), "0.4.41"); got != nil || err != nil {
		t.Fatalf("an older manifest must not downgrade: %+v, %v", got, err)
	}

	r.served["/stable/latest.json.sig"] = []byte(base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)))
	if _, err := client.Latest(context.Background(), "0.4.39"); err == nil {
		t.Fatal("a bad signature was accepted")
	}
	r.publish("com.example.other", "0.4.40")
	if _, err := client.Latest(context.Background(), "0.4.39"); err == nil {
		t.Fatal("another app's manifest was accepted")
	}
	delete(r.served, "/stable/latest.json")
	if got, err := client.Latest(context.Background(), "0.4.39"); got != nil || err != nil {
		t.Fatalf("a release without Mac files is no update, not a failure: %+v, %v", got, err)
	}
}

func TestDownloadKeepsOnlyTheArchiveTheManifestNames(t *testing.T) {
	r := newRelease(t, "com.daoleno.mewla", "0.4.39", "0.4.40", []byte("the real archive"))
	client := &Client{HTTP: r.server.Client(), Config: r.config}
	got, err := client.Latest(context.Background(), "0.4.39")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.zip")
	if err := client.Download(context.Background(), *got, path); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(path); string(body) != "the real archive" {
		t.Fatalf("downloaded %q", body)
	}
	r.served["/stable/Mewla-0.4.40-macos-aarch64.zip"] = []byte("the fake archive")
	other := filepath.Join(t.TempDir(), "app.zip")
	if err := client.Download(context.Background(), *got, other); err == nil {
		t.Fatal("an archive with another hash was kept")
	}
	if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the bad download was left on disk")
	}
}

func TestDownloadContinuesWhatAnEarlierAttemptLeft(t *testing.T) {
	archive := bytes.Repeat([]byte("a slow link, a big archive. "), 500)
	r := newRelease(t, "com.daoleno.mewla", "0.4.39", "0.4.40", archive)
	client := &Client{HTTP: r.server.Client(), Config: r.config}
	got, err := client.Latest(context.Background(), "0.4.39")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Mewla-0.4.40-macos-aarch64.zip")
	spec := selfupdate.FetchSpec{SHA256: got.SHA256, Path: path}
	if err := os.WriteFile(spec.PartialPath(), archive[:4096], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := client.Download(context.Background(), *got, path); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(path); !bytes.Equal(body, archive) {
		t.Fatalf("downloaded %d bytes, want %d", len(body), len(archive))
	}
	if len(r.ranges) == 0 || r.ranges[len(r.ranges)-1] != "bytes=4096-" {
		t.Fatalf("requests %q, want the last to ask from byte 4096", r.ranges)
	}
}

func TestReadConfigFollowsOnlyASignedSource(t *testing.T) {
	app := t.TempDir()
	if _, err := ReadConfig(app); !errors.Is(err, ErrNoSource) {
		t.Fatalf("no nsh-updater.json: %v", err)
	}
	write := func(v map[string]string) {
		raw, _ := json.Marshal(v)
		os.MkdirAll(filepath.Join(app, filepath.Dir(ConfigPath)), 0o755)
		os.WriteFile(filepath.Join(app, ConfigPath), raw, 0o644)
	}
	write(map[string]string{"id": "com.daoleno.mewla", "version": "0.4.39", "github": "daoleno/mewla"})
	if _, err := ReadConfig(app); err == nil {
		t.Fatal("an unsigned source was followed")
	}
	write(map[string]string{"id": "com.daoleno.mewla", "version": "0.4.39", "github": "daoleno/mewla", "publicKey": "USXgIIUAvKoqu0lQU+jqCW/GHP0gjT32tXtaNa0PQWI="})
	config, err := ReadConfig(app)
	if err != nil || config.ManifestURL() != "https://github.com/daoleno/mewla/releases/latest/download/latest.json" {
		t.Fatalf("config = %+v, %v", config, err)
	}
	write(map[string]string{"id": "com.daoleno.mewla.dev", "version": "0.4.39"})
	if _, err := ReadConfig(app); !errors.Is(err, ErrNoSource) {
		t.Fatalf("Mewla Dev (no source): %v", err)
	}
}

// fakeMac stands in for ditto, codesign and PlistBuddy: the archive is a
// zip unpacked in Go, the bundle id is read from a file, and "signed by"
// is a file the requirement names.
type fakeMac struct {
	calls []string
	// badSignature: codesign --verify --deep fails for apps under this dir.
	badSignature string
}

func (f *fakeMac) run(name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, filepath.Base(name)+" "+strings.Join(args, " "))
	if strings.HasSuffix(name, "Contents/Helpers/mewla") {
		return fakeVersion(name)
	}
	switch filepath.Base(name) {
	case "ditto":
		return nil, unzip(args[2], args[3])
	case "PlistBuddy":
		raw, err := os.ReadFile(args[2])
		return raw, err
	case "codesign":
		switch {
		case args[0] == "-d":
			team, err := os.ReadFile(filepath.Join(args[2], "Contents/_signer"))
			if err != nil {
				return nil, err
			}
			if string(team) == "adhoc" {
				// As codesign prints an ad hoc app's implicit requirement.
				return []byte("Executable=x\n# designated => cdhash H\"0123\"\n"), nil
			}
			return []byte("Executable=x\ndesignated => team " + string(team) + "\n"), nil
		case args[1] == "--deep":
			if f.badSignature != "" && strings.HasPrefix(args[3], f.badSignature) {
				return nil, errors.New("invalid signature")
			}
			return nil, nil
		case args[1] == "-R":
			team, _ := os.ReadFile(filepath.Join(args[3], "Contents/_signer"))
			if args[2] != "=team "+string(team) {
				return nil, errors.New("does not satisfy its designated Requirement")
			}
			return nil, nil
		}
	}
	return nil, errors.New("unexpected command " + name)
}

// fakeVersion answers `mewla version --json` for a fake daemon: the version
// its script names, or a failure when it says "broken".
func fakeVersion(helper string) ([]byte, error) {
	body, err := os.ReadFile(helper)
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(body), "broken") {
		return []byte("cannot start"), errors.New("exit status 3")
	}
	version := strings.TrimSpace(strings.TrimPrefix(strings.Split(string(body), "\n")[1], "echo "))
	return []byte(`{"version":"` + version + `"}`), nil
}

func unzip(archive, dir string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, file := range reader.File {
		path := filepath.Join(dir, file.Name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		in, err := file.Open()
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(in)
		in.Close()
		if err := os.WriteFile(path, body, file.Mode()); err != nil {
			return err
		}
	}
	return nil
}

// appFiles is a Mewla.app as the fakes read it.
func appFiles(id, version, signer string) map[string]string {
	config, _ := json.Marshal(Config{ID: id, Version: version, GitHub: "daoleno/mewla", PublicKey: "USXgIIUAvKoqu0lQU+jqCW/GHP0gjT32tXtaNa0PQWI="})
	return map[string]string{
		"Contents/Info.plist":    id,
		"Contents/_signer":       signer,
		"Contents/Helpers/mewla": "#!/bin/sh\necho " + version + "\n",
		"Contents/MacOS/Mewla":   "app",
		ConfigPath:               string(config),
	}
}

func writeApp(t *testing.T, path string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		os.MkdirAll(filepath.Join(path, filepath.Dir(name)), 0o755)
		if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func zipApp(t *testing.T, files map[string]string) string {
	t.Helper()
	var buffer bytes.Buffer
	w := zip.NewWriter(&buffer)
	for name, body := range files {
		header := &zip.FileHeader{Name: "Mewla.app/" + name}
		header.SetMode(0o755)
		f, _ := w.CreateHeader(header)
		f.Write([]byte(body))
	}
	w.Close()
	path := filepath.Join(t.TempDir(), "Mewla.zip")
	os.WriteFile(path, buffer.Bytes(), 0o600)
	return path
}

func TestStageSwapAndRestore(t *testing.T) {
	apps := t.TempDir()
	bundle := filepath.Join(apps, "Mewla.app")
	writeApp(t, bundle, appFiles("com.daoleno.mewla", "0.4.39", "TEAM1"))
	mac := &fakeMac{}

	staged, err := Stage(bundle, zipApp(t, appFiles("com.daoleno.mewla", "0.4.40", "TEAM1")), "0.4.40", mac.run)
	if err != nil {
		t.Fatalf("stage: %v (%v)", err, mac.calls)
	}
	if got, _ := os.ReadFile(filepath.Join(bundle, "Contents/Helpers/mewla")); !strings.Contains(string(got), "0.4.39") {
		t.Fatal("staging changed the installed app")
	}
	rollback, err := Swap(bundle, staged, "0.4.39")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(bundle, "Contents/Helpers/mewla")); !strings.Contains(string(got), "0.4.40") {
		t.Fatal("the new app is not in place")
	}
	if got, _ := os.ReadFile(filepath.Join(rollback, "Contents/Helpers/mewla")); !strings.Contains(string(got), "0.4.39") {
		t.Fatal("the previous app was not kept")
	}
	if entries, _ := os.ReadDir(apps); len(entries) != 2 {
		t.Fatalf("beside the app: %v, want the app and its rollback only", entries)
	}
	if err := Restore(bundle, rollback, "0.4.40"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(bundle, "Contents/Helpers/mewla")); !strings.Contains(string(got), "0.4.39") {
		t.Fatal("restore did not put the previous app back")
	}
	if entries, _ := os.ReadDir(apps); len(entries) != 1 {
		t.Fatalf("after restore: %v, want the app only", entries)
	}
}

// An ad hoc signed app (a CI or local build) is required to be that very
// build; its update is taken on the signature's validity alone, as the app's
// own updater takes it.
func TestAnAdHocAppTakesAnyValidlySignedUpdate(t *testing.T) {
	apps := t.TempDir()
	bundle := filepath.Join(apps, "Mewla.app")
	writeApp(t, bundle, appFiles("com.daoleno.mewla", "0.4.39", "adhoc"))
	mac := &fakeMac{}
	if _, err := Stage(bundle, zipApp(t, appFiles("com.daoleno.mewla", "0.4.40", "adhoc2")), "0.4.40", mac.run); err != nil {
		t.Fatalf("stage: %v", err)
	}
	for _, call := range mac.calls {
		if strings.Contains(call, " -R ") {
			t.Fatalf("checked a cdhash requirement no update can meet: %s", call)
		}
	}
}

// What the app's updater would refuse, the daemon refuses too, and more: an
// app another team signed (whose grants are not Mewla's), another app, an
// invalid signature, the wrong version, an archive without the daemon.
func TestStageRefusesWhatIsNotThisAppsNextVersion(t *testing.T) {
	for name, tc := range map[string]struct {
		files   map[string]string
		version string
		bad     bool
		// code is where it is refused, counted with the failure.
		code string
	}{
		"another team":      {files: appFiles("com.daoleno.mewla", "0.4.40", "TEAM2"), version: "0.4.40", code: "signature"},
		"another app":       {files: appFiles("com.example.cat", "0.4.40", "TEAM1"), version: "0.4.40", code: "wrong_app"},
		"another version":   {files: appFiles("com.daoleno.mewla", "0.4.41", "TEAM1"), version: "0.4.40", code: "wrong_app"},
		"invalid signature": {files: appFiles("com.daoleno.mewla", "0.4.40", "TEAM1"), version: "0.4.40", bad: true, code: "signature"},
		"a daemon that cannot start": {files: func() map[string]string {
			f := appFiles("com.daoleno.mewla", "0.4.40", "TEAM1")
			f["Contents/Helpers/mewla"] = "#!/bin/sh\necho broken\n"
			return f
		}(), version: "0.4.40", code: "daemon_wont_run"},
		"no daemon": {files: func() map[string]string {
			f := appFiles("com.daoleno.mewla", "0.4.40", "TEAM1")
			delete(f, "Contents/Helpers/mewla")
			return f
		}(), version: "0.4.40", code: "daemon_wont_run"},
		"not an archive": {files: nil, version: "0.4.40", code: "unpack"},
	} {
		t.Run(name, func(t *testing.T) {
			apps := t.TempDir()
			bundle := filepath.Join(apps, "Mewla.app")
			writeApp(t, bundle, appFiles("com.daoleno.mewla", "0.4.39", "TEAM1"))
			mac := &fakeMac{}
			if tc.bad {
				mac.badSignature = apps
			}
			archive := filepath.Join(t.TempDir(), "not.zip")
			if tc.files != nil {
				archive = zipApp(t, tc.files)
			} else if err := os.WriteFile(archive, []byte("<html>"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Stage(bundle, archive, tc.version, mac.run)
			if err == nil {
				t.Fatal("staged")
			}
			if got := RefusalCode(err); got != tc.code {
				t.Fatalf("refused as %q (%v), want %q", got, err, tc.code)
			}
			if entries, _ := os.ReadDir(apps); len(entries) != 1 {
				t.Fatalf("a refused stage left %v", entries)
			}
		})
	}
}

type guardFixture struct {
	stateDir, bundle, rollback string
	restarts                   int
}

func newGuardFixture(t *testing.T) (*guardFixture, Guard) {
	t.Helper()
	apps := t.TempDir()
	f := &guardFixture{stateDir: t.TempDir(), bundle: filepath.Join(apps, "Mewla.app")}
	writeApp(t, f.bundle, appFiles("com.daoleno.mewla", "0.4.39", "TEAM1"))
	staged := filepath.Join(apps, stagedPrefix+"0.4.40", "Mewla.app")
	writeApp(t, staged, appFiles("com.daoleno.mewla", "0.4.40", "TEAM1"))
	rollback, err := Swap(f.bundle, staged, "0.4.39")
	if err != nil {
		t.Fatal(err)
	}
	f.rollback = rollback
	if err := selfupdate.BackupDatabases(f.stateDir, ""); err != nil {
		t.Fatal(err)
	}
	marker := Marker{From: "0.4.39", To: "0.4.40", Bundle: f.bundle, Rollback: rollback, At: time.Now()}
	if err := WriteMarker(f.stateDir, marker); err != nil {
		t.Fatal(err)
	}
	return f, Guard{StateDir: f.stateDir, Marker: marker, Gate: 200 * time.Millisecond, Poll: 10 * time.Millisecond,
		Restart: func() error { f.restarts++; return nil }}
}

func TestGuardKeepsAnUpdateThatAnswers(t *testing.T) {
	f, guard := newGuardFixture(t)
	calls := 0
	guard.Healthy = func() error {
		if calls++; calls < 3 {
			return errors.New("connection refused")
		}
		return nil
	}
	if outcome := guard.Run(context.Background()); !outcome.Adopted {
		t.Fatalf("outcome = %+v", outcome)
	}
	if _, err := os.Stat(f.rollback); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the previous app was kept after the update answered")
	}
	if _, ok := ReadMarker(f.stateDir); ok {
		t.Fatal("the marker outlived the decision")
	}
	if _, err := os.Stat(filepath.Join(f.stateDir, "update-backup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the databases' backup outlived an adopted update")
	}
	if _, ok := selfupdate.LastFailure(f.stateDir); ok || f.restarts != 0 {
		t.Fatal("an adopted update was recorded as failed or restarted")
	}
}

// A broken new version: it never answers. The previous app is put back, the
// version is remembered as failed with why, launchd is asked to start the job
// again, and the databases' backup is left for the old daemon to restore as
// it starts (no marker names it any more).
func TestGuardPutsTheAppBackWhenTheUpdateNeverAnswers(t *testing.T) {
	f, guard := newGuardFixture(t)
	guard.Healthy = func() error { return errors.New("connection refused") }
	outcome := guard.Run(context.Background())
	if outcome.Adopted || !strings.Contains(outcome.Reason, "Mewla 0.4.40 did not answer") {
		t.Fatalf("outcome = %+v", outcome)
	}
	if got, _ := os.ReadFile(filepath.Join(f.bundle, "Contents/Helpers/mewla")); !strings.Contains(string(got), "0.4.39") {
		t.Fatal("the previous app is not back")
	}
	failure, ok := selfupdate.LastFailure(f.stateDir)
	if !ok || failure.Version != "0.4.40" || !failure.Permanent() || failure.From != "0.4.39" || failure.Code != "no_answer" {
		t.Fatalf("failure = %+v, %v", failure, ok)
	}
	if f.restarts != 1 {
		t.Fatalf("restarts = %d", f.restarts)
	}
	if _, ok := ReadMarker(f.stateDir); ok {
		t.Fatal("the marker still names the failed version: the old daemon would not restore its databases")
	}
	if _, err := os.Stat(filepath.Join(f.stateDir, "update-backup")); err != nil {
		t.Fatal("the databases' backup is gone before the old daemon restored it")
	}
}

func TestRemoveLeftoversKeepsTheAppAndWhatIsWatched(t *testing.T) {
	apps := t.TempDir()
	bundle := filepath.Join(apps, "Mewla.app")
	for _, name := range []string{"Mewla.app", "Other.app", stagedPrefix + "0.4.40", oldPrefix + "0.4.38.app", oldPrefix + "0.4.39.app", failedPrefix + "0.4.41.app", ".nsh-updater-staged-1-Mewla.app"} {
		os.MkdirAll(filepath.Join(apps, name), 0o755)
	}
	RemoveLeftovers(bundle, filepath.Join(apps, oldPrefix+"0.4.39.app"))
	var left []string
	entries, _ := os.ReadDir(apps)
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if strings.Join(left, ",") != ".mewla-update-old-0.4.39.app,.nsh-updater-staged-1-Mewla.app,Mewla.app,Other.app" {
		t.Fatalf("left %v", left)
	}
}
