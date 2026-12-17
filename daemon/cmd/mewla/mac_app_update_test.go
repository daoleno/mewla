package main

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

	"github.com/daoleno/mewla/daemon/macupdate"
	"github.com/daoleno/mewla/daemon/selfupdate"
)

// fakeMacTools stands in for ditto, PlistBuddy and codesign.
func fakeMacTools(name string, args ...string) ([]byte, error) {
	if strings.HasSuffix(name, "Contents/Helpers/mewla") && len(args) > 0 && args[0] == "version" {
		body, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		version := strings.TrimPrefix(strings.Split(string(body), "\n")[1], "# ")
		return []byte(`{"version":"` + version + `"}`), nil
	}
	switch filepath.Base(name) {
	case "ditto":
		reader, err := zip.OpenReader(args[2])
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		for _, file := range reader.File {
			path := filepath.Join(args[3], file.Name)
			os.MkdirAll(filepath.Dir(path), 0o755)
			in, _ := file.Open()
			body, _ := io.ReadAll(in)
			in.Close()
			if err := os.WriteFile(path, body, 0o755); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case "PlistBuddy":
		return os.ReadFile(args[2])
	case "codesign":
		if args[0] == "-d" {
			return []byte("designated => team T\n"), nil
		}
		return nil, nil
	}
	return nil, errors.New("unexpected " + name)
}

// macAppFiles is a Mewla.app whose daemon, run as the guard, writes its
// arguments to <state>/guard-args.
func macAppFiles(version, key, url string) map[string]string {
	config, _ := json.Marshal(macupdate.Config{ID: "com.daoleno.mewla", Version: version, URL: url, PublicKey: key})
	return map[string]string{
		"Contents/Info.plist":    "com.daoleno.mewla",
		"Contents/MacOS/Mewla":   "app",
		"Contents/Helpers/mewla": "#!/bin/sh\n# " + version + "\nprev=; for a in \"$@\"; do [ \"$prev\" = -state-dir ] && d=$a; prev=$a; done\nprintf '%s\\n' \"$@\" > \"$d/guard-args.tmp\"; mv \"$d/guard-args.tmp\" \"$d/guard-args\"\n",
		macupdate.ConfigPath:     string(config),
	}
}

// Mewla for Mac's daemon updates its whole app: it stages the signed
// release's app beside the installed one, waits for a quiet point, and once
// stopped backs up the databases, swaps the bundles, starts the guard from
// the previous app and ends for launchd. Started as the new version with its
// guard gone, it keeps the update.
func TestTheMacDaemonUpdatesItsWholeApp(t *testing.T) {
	defer func(previous string) { Version = previous }(Version)
	Version = "0.4.39"
	t.Setenv("HOME", t.TempDir())
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	key := base64.StdEncoding.EncodeToString(public)

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	url := srv.URL + "/stable/latest.json"
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, body := range macAppFiles("0.4.40", key, url) {
		f, _ := zw.Create("Mewla.app/" + name)
		f.Write([]byte(body))
	}
	zw.Close()
	sum := sha256.Sum256(archive.Bytes())
	manifest, _ := json.Marshal(map[string]any{"id": "com.daoleno.mewla", "version": "0.4.40",
		"platforms": map[string]any{macupdate.Platform: map[string]any{"url": "Mewla.zip", "sha256": hex.EncodeToString(sum[:]), "size": archive.Len()}}})
	mux.HandleFunc("/stable/latest.json", func(w http.ResponseWriter, _ *http.Request) { w.Write(manifest) })
	mux.HandleFunc("/stable/latest.json.sig", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(private, append([]byte("nsh-updater-manifest\x00"), manifest...)))))
	})
	mux.HandleFunc("/stable/Mewla.zip", func(w http.ResponseWriter, _ *http.Request) { w.Write(archive.Bytes()) })

	apps := t.TempDir()
	bundle := filepath.Join(apps, "Mewla.app")
	for name, body := range macAppFiles("0.4.39", key, url) {
		os.MkdirAll(filepath.Join(bundle, filepath.Dir(name)), 0o755)
		os.WriteFile(filepath.Join(bundle, name), []byte(body), 0o755)
	}
	config, err := macupdate.ReadConfig(bundle)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	os.WriteFile(filepath.Join(stateDir, "brain.db"), []byte("0.4.39 data"), 0o600)
	handovers := make(chan *updateHandover, 1)
	busy := make(chan quietReason, 1)
	busy <- quietReason{What: "a Screen view", Always: true}
	var quiet quietReason
	updater := newDaemonUpdater("0.4.39", stateDir, "127.0.0.1:0", "daemon-1",
		func() quietReason {
			select {
			case quiet = <-busy:
			default:
			}
			return quiet
		}, func(h *updateHandover) { handovers <- h })
	updater.supported = true
	updater.mac = &macAppUpdate{bundle: bundle, config: config, label: "com.daoleno.mewla.installed-daemon", client: &macupdate.Client{HTTP: srv.Client(), Config: config}, run: fakeMacTools}
	updater.first, updater.quietPoll = 10*time.Millisecond, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go updater.Run(ctx)

	time.Sleep(300 * time.Millisecond)
	if status := updater.Status(); !status.Supported || status.Latest != "0.4.40" || status.WaitingFor != "a Screen view" || status.InstallBy != nil {
		t.Fatalf("while a Screen view is open: %+v", status)
	}
	// The app's Update button shows once the new app waits downloaded (the window reads Staged), with no download left.
	if status := updater.Status(); status.Staged != "0.4.40" || status.Progress != nil {
		t.Fatalf("staged and waiting: %+v, want staged 0.4.40 and no download under way", status)
	}
	if body, _ := os.ReadFile(filepath.Join(bundle, "Contents/Helpers/mewla")); !strings.Contains(string(body), "0.4.39") {
		t.Fatal("staging touched the installed app")
	}
	busy <- quietReason{}
	var h *updateHandover
	select {
	case h = <-handovers:
	case <-time.After(5 * time.Second):
		t.Fatal("no install once quiet")
	}
	if h.MacApp == nil || h.Version != "0.4.40" || filepath.Base(h.Staged) != "Mewla.app" {
		t.Fatalf("handover = %+v", h)
	}

	if err := runMacAppHandover(h); !errors.Is(err, errAppHostRestart) {
		t.Fatalf("handover ended with %v, want the exit that has launchd start the new app", err)
	}
	if body, _ := os.ReadFile(filepath.Join(bundle, "Contents/Helpers/mewla")); !strings.Contains(string(body), "0.4.40") {
		t.Fatal("the new app is not in place")
	}
	marker, ok := macupdate.ReadMarker(stateDir)
	if !ok || marker.From != "0.4.39" || marker.To != "0.4.40" || marker.Guard <= 1 {
		t.Fatalf("marker = %+v, %v", marker, ok)
	}
	if body, _ := os.ReadFile(filepath.Join(marker.Rollback, "Contents/Helpers/mewla")); !strings.Contains(string(body), "0.4.39") {
		t.Fatal("the previous app was not kept for the guard")
	}
	var args []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if args, err = os.ReadFile(filepath.Join(stateDir, "guard-args")); err == nil {
			break
		}
	}
	if !strings.HasPrefix(string(args), "app-update-guard\n") || !strings.Contains(string(args), "-installer\n") {
		t.Fatalf("the guard was not started from the previous app: %q", args)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "update-backup")); err != nil {
		t.Fatal("the databases were not backed up before the new app runs")
	}

	// The new daemon starts; its guard has gone (as after a restart of the Mac): it keeps the update.
	// (The fake guard's pid stays a zombie of this test until it ends; the real one is reaped by launchd.)
	gone := marker
	gone.Guard = 0
	macupdate.WriteMarker(stateDir, gone)
	Version = "0.4.40"
	if !macAppUpdateAtStart(stateDir) {
		t.Fatal("the new daemon would restore the databases its update migrated")
	}
	if _, err := os.Stat(marker.Rollback); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the previous app outlived an adopted update")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "update-backup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the databases' backup outlived an adopted update")
	}
}

// Put back by the guard, the previous daemon restores the databases the new
// one migrated: no marker names it, so the usual recovery runs.
func TestAnOlderDaemonPutBackRestoresTheDatabases(t *testing.T) {
	defer func(previous string) { Version = previous }(Version)
	Version = "0.4.39"
	stateDir := t.TempDir()
	db := filepath.Join(stateDir, "state.db")
	os.WriteFile(db, []byte("0.4.39 schema"), 0o600)
	if err := selfupdate.BackupDatabases(stateDir, ""); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(db, []byte("0.4.40 schema"), 0o600)
	macupdate.WriteMarker(stateDir, macupdate.Marker{From: "0.4.39", To: "0.4.40", At: time.Now()})
	if macAppUpdateAtStart(stateDir) {
		t.Fatal("an older daemon skipped the recovery")
	}
	if _, ok := macupdate.ReadMarker(stateDir); ok {
		t.Fatal("the marker was left")
	}
	if err := selfupdate.RecoverInterrupted(stateDir, ""); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(db); string(body) != "0.4.39 schema" {
		t.Fatalf("database = %q", body)
	}
}
