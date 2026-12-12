package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/friends"
)

func runFriendsForTest(t *testing.T, stateDir, stdin string, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runFriends(append(args[:1:1], append([]string{"-state-dir", stateDir}, args[1:]...)...), strings.NewReader(stdin), &stdout, &stderr)
	return stdout.String(), err
}

func TestFriendsDraftScrubsAndNeedsALinkToKeep(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MEWLA_FRIENDS_PROJECT_ROOTS", t.TempDir())

	out, err := runFriendsForTest(t, dir, "", "status", "-json")
	if err != nil || !strings.Contains(out, `"linked":false`) {
		t.Fatalf("status = %q, %v", out, err)
	}
	// Unlinked: the checker works, keeping does not.
	if _, err := runFriendsForTest(t, dir, "", "draft", "-check", "Deleted a lot of code today."); err != nil {
		t.Fatalf("check of a plain post: %v", err)
	}
	if _, err := runFriendsForTest(t, dir, "", "draft", "Deleted a lot of code today."); err != friends.ErrNotLinked {
		t.Fatalf("keeping while unlinked = %v", err)
	}
	if _, err := runFriendsForTest(t, dir, "", "draft", "-check", "Moved it to 192.0.2.7 today."); err == nil || !strings.Contains(err.Error(), "IP address") {
		t.Fatalf("leaky draft = %v", err)
	}

	// Linked: a clean draft is kept; a leaky one is not.
	if err := friends.NewStore(dir).SaveState(friends.State{Handle: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runFriendsForTest(t, dir, "Short and clean post from stdin.", "draft", "-source", "A work title", "-"); err != nil {
		t.Fatalf("keep: %v", err)
	}
	if _, err := runFriendsForTest(t, dir, "", "draft", "mail bob@example.com about it"); err == nil {
		t.Fatal("a draft with an email was kept")
	}
	out, _ = runFriendsForTest(t, dir, "", "drafts", "-json")
	var listed struct{ Drafts []friends.Draft }
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Drafts) != 1 || listed.Drafts[0].Source != "A work title" {
		t.Fatalf("drafts = %q, %v", out, err)
	}

	// Turned off: the account and the draft stay, but the agent sees an
	// unlinked Friends and can neither keep nor list anything.
	if err := (&friends.Local{StateDir: dir}).Disable(); err != nil {
		t.Fatal(err)
	}
	out, err = runFriendsForTest(t, dir, "", "status", "-json")
	if err != nil || !strings.Contains(out, `"linked":false`) || !strings.Contains(out, `"drafts":0`) || strings.Contains(out, "owner") {
		t.Fatalf("status while off = %q, %v", out, err)
	}
	if _, err := runFriendsForTest(t, dir, "", "draft", "Deleted a lot of code today."); err != friends.ErrNotLinked {
		t.Fatalf("keeping while off = %v", err)
	}
	if _, err := runFriendsForTest(t, dir, "", "drafts", "-json"); err != friends.ErrNotLinked {
		t.Fatalf("listing while off = %v", err)
	}
}

func TestFriendsHasNoSocialCommands(t *testing.T) {
	for _, name := range []string{"like", "comment", "follow", "bookmark", "feed", "post", "timeline", "link", "block", "report", "unfollow"} {
		if _, err := runFriendsForTest(t, t.TempDir(), "", name); err == nil || !strings.Contains(err.Error(), "unknown friends command") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFriendsUsageOffersNoSocialAbilities(t *testing.T) {
	for _, word := range []string{"like", "comment ", "follow ", "bookmark"} {
		for _, line := range strings.Split(friendsUsage, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "There are no commands") || strings.HasPrefix(strings.TrimSpace(line), "like, follow") {
				continue
			}
			if strings.HasPrefix(line, "  ") && strings.Contains(line, word) {
				t.Errorf("usage offers %q: %s", word, line)
			}
		}
	}
}

func TestFriendsCommandsFollowTheSessionsStateDirAndTunePrompt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MEWLA_STATE_DIR", dir)
	t.Setenv("HOME", t.TempDir())
	if err := friends.NewStore(dir).SaveState(friends.State{Handle: "owner"}); err != nil {
		t.Fatal(err)
	}
	run := func(stdin string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := runFriends(args, strings.NewReader(stdin), &stdout, &stderr); err != nil {
			t.Fatalf("%v: %v %s", args, err, stderr.String())
		}
		return stdout.String()
	}
	if out := run("", "status", "-json"); !strings.Contains(out, `"linked":true`) {
		t.Fatalf("status under MEWLA_STATE_DIR = %s", out)
	}
	if out := run("", "prompt", "show"); out != friends.DefaultPrompt {
		t.Fatal("show is not the default")
	}
	run("Write in Chinese.\n", "prompt", "set", "-file", "-")
	if text, custom, _ := friends.NewStore(dir).Prompt(); !custom || text != "Write in Chinese.\n" {
		t.Fatalf("prompt = %q %v", text, custom)
	}
	run("", "prompt", "reset")
	if _, custom, _ := friends.NewStore(dir).Prompt(); custom {
		t.Fatal("reset kept the custom prompt")
	}
	if out := run("", "log"); !strings.Contains(out, "Nothing yet") {
		t.Fatalf("log = %s", out)
	}
}

func TestFriendsPublicProjectsAreAllowedAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	roots := t.TempDir()
	for _, name := range []string{"lumenfield", "quillwright"} {
		if err := os.MkdirAll(filepath.Join(roots, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MEWLA_FRIENDS_PROJECT_ROOTS", roots)
	// The action word comes first, as people type it: public <action> [flags] [name].
	public := func(action string, rest ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		err := runFriends(append([]string{"public", action, "-state-dir", dir}, rest...), strings.NewReader(""), &stdout, &stderr)
		return stdout.String(), err
	}
	check := func(text string) error {
		_, err := runFriendsForTest(t, dir, "", "draft", "-check", text)
		return err
	}

	// A project folder is private until the owner says otherwise.
	if err := check("Lumenfield now has a hand-drawn page."); err == nil || !strings.Contains(err.Error(), "lumenfield") {
		t.Fatalf("before public add: %v", err)
	}
	// Mewla needs no declaration.
	if err := check("Mewla now has a hand-drawn page."); err != nil {
		t.Fatalf("Mewla is the platform: %v", err)
	}

	// Works while Friends is off, and normalizes like the scrubber's terms.
	out, err := public("add", "LumenField")
	if err != nil || !strings.Contains(out, "LumenField is public") {
		t.Fatalf("add = %q, %v", out, err)
	}
	if out, _ = public("add", "lumen-field"); !strings.Contains(out, "already public") {
		t.Fatalf("second add = %q", out)
	}
	out, _ = public("list", "-json")
	var listed struct{ Public []string }
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Public) != 1 || listed.Public[0] != "LumenField" {
		t.Fatalf("list = %q, %v", out, err)
	}
	if out, _ = runFriendsForTest(t, dir, "", "public"); strings.TrimSpace(out) != "LumenField" {
		t.Fatalf("bare public lists: %q", out)
	}

	if err := check("Lumenfield now has a hand-drawn page. #lumen-field"); err != nil {
		t.Fatalf("public project refused: %v", err)
	}
	// Everything else still stops.
	if err := check("Quillwright now has a hand-drawn page."); err == nil || !strings.Contains(err.Error(), "quillwright") {
		t.Fatalf("another project passed: %v", err)
	}
	for _, leak := range []string{
		"Lumenfield runs on 192.0.2.7 now.",
		"Lumenfield lives in /home/someone/lumenfield/src/main.go",
		"Lumenfield is at lumenfield.example.com",
		"Lumenfield, mail bob@example.com",
	} {
		if err := check(leak); err == nil {
			t.Fatalf("%q passed", leak)
		}
	}

	// A project called like this computer's user or host would unblock them.
	if current, err := user.Current(); err == nil && len([]rune(current.Username)) >= 4 {
		if _, err := public("add", current.Username); !errors.Is(err, friends.ErrNotAProject) {
			t.Fatalf("adding the user name = %v", err)
		}
	}
	if _, err := public("add", "  "); err == nil {
		t.Fatal("an empty name was added")
	}

	out, err = public("remove", "LUMENFIELD")
	if err != nil || !strings.Contains(out, "private again") {
		t.Fatalf("remove = %q, %v", out, err)
	}
	if err := check("Lumenfield now has a hand-drawn page."); err == nil {
		t.Fatal("removed project still passes")
	}
	if out, _ = public("remove", "lumenfield"); !strings.Contains(out, "was not on the public list") {
		t.Fatalf("second remove = %q", out)
	}
}
