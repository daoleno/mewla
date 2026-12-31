package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/statedir"
)

func TestGCStatusInsideASessionListsOnlyItsOwnTrash(t *testing.T) {
	root := t.TempDir()
	statedir.SetRoot(root)
	t.Cleanup(func() { statedir.SetRoot("") })
	unit := "mewla-worker-abc-unit-a.scope"
	scratch := filepath.Join(root, "t", "aaaaaa")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scratch, ".mewla-worker-unit"), []byte(unit+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{unit, "mewla-worker-abc-unit-b.scope"} {
		dir := filepath.Join(root, "t", "x"+owner[len(owner)-7:len(owner)-6])
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := gc.Trash(root, gc.KindScratch, dir, owner, "Session closed", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MEWLA_WORKER_RESOURCE_UNIT", unit)
	t.Setenv("MEWLA_WORKER_RESOURCE_OWNER", "abc")
	t.Setenv("TMPDIR", scratch)

	var out bytes.Buffer
	if err := runGCStatus(nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"This Session", scratch, "When it ends", "Trash: 1,"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status lacks %q:\n%s", want, text)
		}
	}
	out.Reset()
	if err := runGCStatus([]string{"--all"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Trash: 2,") {
		t.Fatalf("--all status:\n%s", out.String())
	}
}

func TestGCRestorePutsAnItemBack(t *testing.T) {
	root := t.TempDir()
	statedir.SetRoot(root)
	t.Cleanup(func() { statedir.SetRoot("") })
	t.Setenv("MEWLA_WORKER_RESOURCE_UNIT", "")
	dir := filepath.Join(root, "t", "bbbbbb")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	item, err := gc.Trash(root, gc.KindScratch, dir, "u", "Session gone from the session host", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runGCRestore([]string{item.ID}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "Restored "+dir {
		t.Fatalf("restore printed %q", out.String())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}

func TestGCStatusSaysWhyAWorktreeStays(t *testing.T) {
	root := t.TempDir()
	statedir.SetRoot(root)
	t.Cleanup(func() { statedir.SetRoot("") })
	t.Setenv("MEWLA_WORKER_RESOURCE_UNIT", "")
	round := `{"at":"2026-12-31T04:00:00Z","worktrees":[
		{"path":"` + root + `/worktrees/a","takes":true,"why":"merged","bytes":2048},
		{"path":"` + root + `/worktrees/b","takes":false,"why":"3 commits not pushed"}],
		"builds":[{"path":"` + root + `/gc/cache/target","takes":false,"why":"under its limit of 30 GiB","bytes":1024}]}`
	if err := os.MkdirAll(filepath.Join(root, "gc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gc", "round.json"), []byte(round), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runGCStatus(nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Worktrees: 2, 1 taken, 1 left", "b  stays          3 commits not pushed", "Build folders: 1, 0 taken, 1 left"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status lacks %q:\n%s", want, out.String())
		}
	}
}

func TestAWorktreeCanBeKeptWhereItIs(t *testing.T) {
	root := t.TempDir()
	tree := filepath.Join(root, "worktrees", "demo")
	if err := os.MkdirAll(filepath.Join(tree, "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, ok := gc.WorktreeOf(root, filepath.Join(tree, "app")); !ok || filepath.Base(got) != "demo" {
		t.Fatalf("WorktreeOf = %q, %v", got, ok)
	}
	if _, ok := gc.WorktreeOf(root, filepath.Join(root, "worktrees")); ok {
		t.Fatal("the root is no worktree")
	}
	var out bytes.Buffer
	if err := gcKeepWorktree(root, tree, "u", "2d", "the demo", time.Now(), &out); err != nil {
		t.Fatal(err)
	}
	keeps, err := gc.ListKeeps(root)
	if err != nil || len(keeps) != 1 || keeps[0].Path != tree || !strings.Contains(out.String(), "It stays where it is") {
		t.Fatalf("%+v, %v, %s", keeps, err, out.String())
	}
}
