package server

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func zipBytes(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	entry, err := archive.Create("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("a"))
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func gzipBytes() []byte {
	var buffer bytes.Buffer
	archive := gzip.NewWriter(&buffer)
	_, _ = archive.Write([]byte("a"))
	_ = archive.Close()
	return buffer.Bytes()
}

// A downloaded file keeps its name (owner 12-28: "why do the files I download in Preview all end in ZIP?"). The
// app gives the phone's folder the type the metadata names, and Android adds the type's extension to a name that
// does not end with it: health-check.apk.zip, main.ts.txt. Only application/octet-stream is never added to.
func TestADownloadKeepsItsName(t *testing.T) {
	workspace := t.TempDir()
	zipped, gzipped := zipBytes(t), gzipBytes()
	files := map[string][]byte{
		"app.apk": zipped, "table.xlsx": zipped, "text.docx": zipped, "deck.pptx": zipped, "book.epub": zipped,
		"tool.jar": zipped, "pack.whl": zipped, "data.unheard-of": zipped, "real.zip": zipped,
		"src.tar.gz": gzipped, "src.tgz": gzipped, "draw.svgz": gzipped,
		"notes.md": []byte("# notes\n"), "events.jsonl": []byte("{}\n"), "run.log": []byte("ok\n"), "main.ts": []byte("let a = 1\n"),
		"main.go": []byte("package main\n"), "open.command": []byte("#!/bin/sh\n"), "page.html": []byte("<!doctype html><p>a"),
		"paper.pdf": []byte("%PDF-1.7\n"), "shot.png": []byte("\x89PNG\r\n\x1a\n"), "misnamed.jpg": []byte("\x89PNG\r\n\x1a\n"),
		"film.mp4": []byte("\x00\x00\x00\x18ftypisom"), "data.json": []byte("{}"), "ci.yml": []byte("a: 1\n"),
	}
	// What the app reads from the type beside the download: the JSON and YAML labels.
	labels := map[string]string{"data.json": "json", "ci.yml": "yaml"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(workspace, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
		resolved, err := openSessionFile(workspace, name)
		if err != nil {
			t.Fatal(err)
		}
		metadata := resolved.metadata()
		_ = resolved.file.Close()
		// The app sends the type without its parameters (sessionFileDownloadMimeType).
		base, parameters, _ := strings.Cut(metadata.ContentType, ";")
		if base != "application/octet-stream" {
			t.Errorf("%s: saved as %q", name, base)
		}
		label := labels[name]
		if strings.Contains(metadata.ContentType, "json") != (label == "json") || strings.Contains(metadata.ContentType, "yaml") != (label == "yaml") {
			t.Errorf("%s: type %q%q labels it wrongly", name, base, parameters)
		}
	}
}

// What the browser and a page's download link are given to save is an attachment of no type they could rename by;
// what is shown in place keeps its own type.
func TestAnAttachmentIsSentAsBytes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	writeFiles(t, cwd, map[string]string{"demo/index.html": "<p>a", "demo/app.apk": string(zipBytes(t)), "demo/film.mp4": "\x00\x00\x00\x18ftypisom"})
	f := newSessionPageFixture(t, cwd)
	folder := folderOf(f.pagePath(t, "demo/index.html"))
	for _, name := range []string{"app.apk", "film.mp4", "index.html"} {
		if got := f.get(folder + name + "?disposition=attachment").Header().Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("%s attachment: %q", name, got)
		}
	}
	if got := f.get(folder + "film.mp4").Header().Get("Content-Type"); got != "video/mp4" {
		t.Errorf("film in place: %q", got)
	}

	resolved, err := openSessionFile(cwd, "demo/app.apk")
	if err != nil {
		t.Fatal(err)
	}
	generation := resolved.generation
	_ = resolved.file.Close()
	for disposition, want := range map[string]string{"attachment": "application/octet-stream", "inline": "application/zip"} {
		query := url.Values{"worker_id": {f.worker.ID}, "process_id": {strconv.Itoa(f.worker.ProcessID)},
			"started_at": {strconv.FormatInt(f.worker.StartedAt.UnixMilli(), 10)}, "path": {"demo/app.apk"}, "generation": {generation}, "disposition": {disposition}}
		request := httptest.NewRequest(http.MethodGet, "/session-file?"+query.Encode(), nil)
		request.Header.Set("Authorization", sessionFileAuthorizationHeader(t, f.privateKey, f.manager.DaemonID(), f.deviceID))
		response := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != want {
			t.Errorf("/session-file %s: status %d type %q", disposition, response.Code, response.Header().Get("Content-Type"))
		}
	}
}
