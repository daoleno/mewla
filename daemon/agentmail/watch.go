package agentmail

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// watchSettle is how long the store stays quiet before a change is told: one
// new address or message is several writes.
const watchSettle = 250 * time.Millisecond

// watchAccountEvery is how often Watch looks whether the computer signed in or
// out (a stat and a small read).
var watchAccountEvery = 15 * time.Second

// Watch tells changed about every change to this computer's mailboxes and
// mail, by whichever process made it: the daemon's fetch loop, a tool call,
// or an agent's own `mewla mail` command (its own process, writing the same
// store). A change also wakes the fetch loop, so mail to an address an agent
// just made from the command line is fetched at once. A change of the fetch
// status the page shows (signed out, out of reach, fetching again), Agent Mail
// turned on and the computer signing in or out are told too. It returns when ctx ends; changed is called
// from one goroutine at a time.
//
// Only the mail directory is watched (made here when it is not there yet; an
// empty one does not count as used): on macOS a watched directory costs a
// descriptor for every file in it, so never the whole state directory.
func (r *Runtime) Watch(ctx context.Context, changed func()) error {
	r.initChans()
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer watcher.Close()
	if err := watcher.Add(r.Dir); err != nil {
		return err
	}
	dir := filepath.Clean(r.Dir)
	last := r.digest(ctx)
	var settle <-chan time.Time
	// The account's sign-in lives outside the mail directory (and on macOS a
	// whole state directory is too dear to watch): it is looked at now and then.
	signedIn := r.SignedIn != nil && r.SignedIn()
	account := time.NewTicker(watchAccountEvery)
	defer account.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-account.C:
			if r.SignedIn != nil {
				if now := r.SignedIn(); now != signedIn {
					signedIn = now
					changed()
				}
			}
		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			base := filepath.Base(event.Name)
			if filepath.Dir(event.Name) == dir && strings.HasPrefix(base, "mail.db") && !strings.HasSuffix(base, "-shm") && event.Op&(fsnotify.Write|fsnotify.Create) != 0 {
				settle = time.After(watchSettle)
			}
		case <-r.told:
			changed()
		case <-watcher.Errors:
		case <-settle:
			settle = nil
			r.wakeFetcher()
			if now := r.digest(ctx); now != last {
				last = now
				changed()
			}
		}
	}
}

// digest sums what the Agent Mail page shows of the mailboxes, so a write that
// changes none of it (a checkpoint, a repeat) tells nothing.
func (r *Runtime) digest(ctx context.Context) string {
	if !r.used() {
		return ""
	}
	if err := r.init(); err != nil {
		return ""
	}
	mailboxes, err := r.store.mailboxes(ctx, true)
	if err != nil {
		return ""
	}
	raw, _ := json.Marshal(mailboxes)
	sum := sha256.Sum256(raw)
	return string(sum[:])
}
