package computers

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// briefRig is a computer that keeps brief folders another one sent it.
type briefRig struct {
	t    *testing.T
	m    *Manager
	peer Peer
	free uint64
}

func newBriefRig(t *testing.T) *briefRig {
	devices, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &briefRig{t: t, m: &Manager{dir: t.TempDir(), opts: Options{Auth: devices}}, peer: Peer{Key: "in:computer-0123456789abcdef", Name: "linux"}, free: 1 << 40}
	r.m.state.Lent = map[string]lentSession{}
	saved, budget := diskFree, contextBudget
	diskFree = func(string) (uint64, error) { return r.free, nil }
	t.Cleanup(func() { diskFree, contextBudget = saved, budget })
	return r
}

func (r *briefRig) put(n, size int) error {
	raw, _ := json.Marshal(contextPut{Token: fmt.Sprintf("%016x", n), Name: "brief", Path: "BRIEF.md", Data: make([]byte, size)})
	_, err := r.m.serveContextPut(context.Background(), r.peer, raw)
	return err
}

func (r *briefRig) folder(n int) string {
	return filepath.Join(r.m.contextRoot(r.peer), fmt.Sprintf("%016x", n))
}

// sent is a brief folder of size bytes that arrived, and was last written,
// ago before now.
func (r *briefRig) sent(n, size int, ago time.Duration) {
	r.t.Helper()
	if err := r.put(n, size); err != nil {
		r.t.Fatalf("brief folder %d: %v", n, err)
	}
	r.age(n, ago)
}

func (r *briefRig) age(n int, ago time.Duration) {
	r.t.Helper()
	at := time.Now().Add(-ago)
	if err := filepath.WalkDir(r.folder(n), func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, at, at)
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *briefRig) kept(n int) bool {
	_, err := os.Stat(r.folder(n))
	return err == nil
}

func (r *briefRig) want(kept map[int]bool) {
	r.t.Helper()
	for n, want := range kept {
		if r.kept(n) != want {
			r.t.Errorf("brief folder %d kept = %v, want %v", n, r.kept(n), want)
		}
	}
}

// 12-25: a Mac that kept 64 brief folders from one computer refused the next
// ("too_large: … already keeps 64 brief folders") until one turned 14 days
// old, and nobody could do anything about it.
func TestABriefIsNotRefusedForTheFoldersKeptBefore(t *testing.T) {
	r := newBriefRig(t)
	for n := range 80 {
		r.sent(n, 1, 13*24*time.Hour-time.Duration(n)*time.Hour)
	}
	if err := r.put(1000, 1); err != nil {
		t.Fatalf("the 81st brief folder: %v", err)
	}
	// Small ones take no room worth making.
	r.want(map[int]bool{0: true, 79: true, 1000: true})
}

// Past the budget the oldest make room, but never one a Session here still
// uses, nor one written in the last day.
func TestTheOldestUnusedBriefFoldersMakeRoom(t *testing.T) {
	r := newBriefRig(t)
	here := &fakeBriefSessions{present: map[string]bool{"local:released": true}}
	r.m.here = here
	const size = 1 << 20
	day := 24 * time.Hour
	r.sent(1, size, 12*day) // a Session run for linux was sent it
	r.sent(2, size, 11*day) // a Session run for linux works in it
	r.sent(3, size, 10*day) // sent to a Session since taken back, still here
	r.sent(4, size, 9*day)  // a Session of this computer's own works in it
	r.sent(5, size, 8*day)  // nobody's: oldest, goes first
	r.sent(6, size, 7*day)  // nobody's
	r.sent(7, size, 6*day)  // nobody's
	r.sent(8, size, time.Hour)
	r.m.state.Lent["rw-1"] = lentSession{Session: "local:1", ContextDir: filepath.Join(r.folder(1), "brief")}
	r.m.state.Lent["rw-2"] = lentSession{Session: "local:2", Cwd: filepath.Join(r.folder(2), "brief")}
	r.m.state.Lent["rw-3"] = lentSession{PeerKey: r.peer.Key, Session: "local:released", ContextDir: filepath.Join(r.folder(3), "brief")}
	r.m.mu.Lock()
	r.m.releaseLentLocked(func(key string) bool { return key == r.peer.Key })
	r.m.mu.Unlock()
	here.workers = []*classifier.Worker{{ID: "local:mine", Cwd: filepath.Join(r.folder(4), "brief")}}

	// Room for two of the four nobody uses, and the new one.
	contextBudget = maxContextBytes + 2*size
	if err := r.put(1000, size); err != nil {
		t.Fatal(err)
	}
	r.want(map[int]bool{1: true, 2: true, 3: true, 4: true, 5: false, 6: false, 7: true, 8: true, 1000: true})

	// With no room at all the new brief still arrives: what is used or
	// fresh stays.
	contextBudget = 0
	if err := r.put(1001, size); err != nil {
		t.Fatalf("with every folder kept in use or fresh: %v", err)
	}
	r.want(map[int]bool{1: true, 2: true, 3: true, 4: true, 7: false, 8: true, 1000: true, 1001: true})

	// The released Session ends: its folder is like any other.
	here.present = nil
	if err := r.put(1002, size); err != nil {
		t.Fatal(err)
	}
	r.want(map[int]bool{1: true, 2: true, 3: false, 4: true})
	if len(r.m.state.LeftBriefs) != 0 {
		t.Errorf("still kept for an ended Session: %v", r.m.state.LeftBriefs)
	}

	// Nor does the 14-day sweep take one in use.
	r.m.collectContext(time.Now().Add(contextKeep + day))
	r.want(map[int]bool{1: true, 2: true, 4: true, 8: false, 1000: false})
}

// What keeps another computer's briefs from filling the disk: the oldest
// unused make room, and with none left to remove a new one is refused.
func TestABriefIsNotTakenOntoAFullDisk(t *testing.T) {
	r := newBriefRig(t)
	r.sent(1, 1, 48*time.Hour)
	r.sent(2, 1, time.Hour)
	r.free = contextDiskFloor - 1
	if err := r.put(1000, 1); ErrorCode(err) != "disk_full" {
		t.Fatalf("onto a full disk: %v", err)
	}
	r.want(map[int]bool{1: false, 2: true, 1000: false})
	r.free = contextDiskFloor
	if err := r.put(1000, 1); err != nil {
		t.Fatal(err)
	}
}

type fakeBriefSessions struct {
	workers []*classifier.Worker
	present map[string]bool
}

func (f *fakeBriefSessions) Workers() []*classifier.Worker { return f.workers }

func (f *fakeBriefSessions) ProbeSession(id string) (watcher.SessionPresence, error) {
	if f.present[id] {
		return watcher.SessionPresencePresent, nil
	}
	return watcher.SessionPresenceAbsent, nil
}
