package gc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestCollectorInvariantsHoldOverRandomHistories drives the real keep, trash
// and sweep code on real directories (t.TempDir) through Sessions starting,
// writing, deleting, keeping (nested keeps too) and ending (MoveKept then
// Trash of the scratch, as the watcher's release does), crashes inside a
// Session's end, Brain keeping t/ items, keeps released, processes using t/
// items, the collector's hourly pass (ExpireKeeps, Finalize, SweepUnmarked),
// restores, a crash inside Trash, and a fake clock. A model of every file
// predicts what each step moves where; after every step it checks:
//
//   - GC-NEVER-LIVE: every live (or mid-end) Session's scratch is in place,
//     marked and unchanged; every t/ item the model has (kept by Brain, in use,
//     there before the t/ rule, or simply not yet 48 h untouched) is in place
//     and unchanged; nothing else appears in t/; the trash gains only what the
//     model predicts.
//   - GC-KEEP: the keep records are the model's (Moved set when the move was
//     recorded); every moved path is at KeptPath unchanged; a keep whose path
//     was there when its Session ended has its content outside the trash
//     until its date; at its date (or when released) it goes to the trash.
//     The record is written before the move: a Session end that stopped after
//     the record (simulated as the on-disk state it leaves) or after the moves
//     finishes the move when the end runs again.
//   - GC-SWEEP: the sweep trashes exactly the t/ items that are new (not in
//     the first sweep's list), unmarked, not kept (a keep with Moved == "" at
//     or under it), not in use and untouched for UnmarkedGrace.
//   - GC-TRASH: the trash holds exactly the model's items, each with the
//     content it had when trashed, until TrashGrace after it was trashed;
//     Finalize deletes it then. A restore within that time puts back the same
//     content (a t/ item loses its scratch marker: restartInTRoot); a restore
//     onto an occupied path is refused. A record whose move never happened
//     (a crash inside Trash) lists as not moved, cannot be restored, and is
//     dropped by Finalize an hour later.
//
// Seven cases in eight run with an unwritable ledger (a directory where
// ledger.db goes): the collector must do the same without it.
//
// "Hold" in gc is HoldSession, ledger data about Sessions; no path is
// protected by it, so GC-NEVER-LIVE covers what does protect paths: the
// scratch marker, keeps, Usage, the first sweep's list.
//
// Times: the fake clock starts a year ahead and every file the model writes
// is stamped with the fake time, so the test's own reads (which move access
// times to the real now) can only make a file look older; readsRecorded is
// forced true. Restore stamps a t/ item with the real now (restartInTRoot);
// the model re-stamps its top with the fake now, which is what the code does
// when its clock is the collector's.
//
// A keep inside or around another keep's unmoved path is refused
// (ErrNestedKeep) and changes nothing.
//
//	go test ./gc -run TestCollectorInvariants -rapid.checks=2000 -rapid.steps=100
func TestCollectorInvariantsHoldOverRandomHistories(t *testing.T) {
	saved := readsRecorded
	readsRecorded = func(string) bool { return true }
	t.Cleanup(func() { readsRecorded = saved })
	rapid.Check(t, func(rt *rapid.T) {
		m := newGCModel(t, rt)
		rt.Repeat(m.actions())
	})
}

const gmDir = "\x00dir"

var (
	gmDrops = []string{"u0", "u1", "u2", "u3"}
	gmRels  = []string{"d", "d/f", "d/h", "g"}
)

type gmKeep struct {
	id, path, owner string
	until           time.Time
	moved           bool // the record names Moved
}

type gmTrashed struct {
	original, kind, reason, owner string
	at                            time.Time
	tree                          map[string]string
}

// gmPromise is a keep whose path was there when its Session ended: its
// content stays outside the trash until its date.
type gmPromise struct {
	keep  string
	until time.Time
	tree  map[string]string
}

type gcModel struct {
	t          *testing.T
	rt         *rapid.T
	root, tdir string
	now        time.Time
	fs         map[string]string // path -> content, or gmDir
	touched    map[string]time.Time
	pre        string
	sessions   map[string]string // unit -> "live" | "ending"
	keeps      map[string]*gmKeep
	used       map[string]bool
	trash      map[string]gmTrashed
	unmoved    map[string]time.Time // trash records whose move never happened
	promises   []gmPromise
	seq        int
	units      int
}

func newGCModel(t *testing.T, rt *rapid.T) *gcModel {
	root := t.TempDir()
	m := &gcModel{
		t: t, rt: rt, root: root, tdir: filepath.Join(root, "t"),
		now: time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second).UTC(),
		fs:  map[string]string{}, touched: map[string]time.Time{}, sessions: map[string]string{},
		keeps: map[string]*gmKeep{}, used: map[string]bool{}, trash: map[string]gmTrashed{}, unmoved: map[string]time.Time{},
	}
	if rapid.IntRange(0, 7).Draw(rt, "ledger-unwritable") > 0 {
		// A ledger that cannot be written never stops a collection (ledger.go);
		// most cases run so, which also spares the ledger's fsyncs.
		if err := os.MkdirAll(LedgerPath(root), 0o700); err != nil {
			rt.Fatal(err)
		}
	}
	m.pre = filepath.Join(m.tdir, "pre-rule")
	m.mkdir(m.tdir)
	m.write(m.pre, "there before the rule")
	m.stampTree(m.pre)
	if moved, _, err := SweepUnmarked(root, Usage{}, m.now); err != nil || len(moved) != 0 {
		rt.Fatalf("first sweep: %v %v", moved, err)
	}
	delete(m.fs, m.tdir) // t/ itself is not an item
	return m
}

// ---- the model's file system ----

func (m *gcModel) mkdir(path string) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		m.rt.Fatalf("mkdir: %v", err)
	}
	for p := path; p != m.root && strings.HasPrefix(p, m.tdir+string(filepath.Separator)); p = filepath.Dir(p) {
		m.fs[p] = gmDir
	}
}

func (m *gcModel) write(path, body string) {
	m.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		m.rt.Fatalf("write: %v", err)
	}
	m.fs[path] = body
}

// stampTree sets every node under path to the fake now.
func (m *gcModel) stampTree(path string) {
	_ = filepath.WalkDir(path, func(p string, _ fs.DirEntry, err error) error {
		if err == nil {
			_ = os.Chtimes(p, m.now, m.now)
		}
		return nil
	})
}

func (m *gcModel) exists(path string) bool { _, ok := m.fs[path]; return ok }

func (m *gcModel) tree(path string) map[string]string {
	out := map[string]string{}
	for p, v := range m.fs {
		if p == path {
			out[""] = v
		} else if strings.HasPrefix(p, path+string(filepath.Separator)) {
			out[p[len(path)+1:]] = v
		}
	}
	return out
}

func (m *gcModel) remove(path string) {
	for p := range m.tree(path) {
		delete(m.fs, filepath.Join(path, p))
	}
	delete(m.fs, path)
}

func (m *gcModel) move(src, dst string) {
	moved := m.tree(src)
	m.remove(src)
	for rel, v := range moved {
		m.fs[filepath.Join(dst, rel)] = v
	}
}

func diskTree(path string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(path, p)
		if rel == "." {
			rel = ""
		}
		if d.IsDir() {
			out[rel] = gmDir
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = string(raw)
		return nil
	})
	return out, err
}

func withoutMarker(tree map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range tree {
		if k != scratchMarker {
			out[k] = v
		}
	}
	return out
}

// ---- what the model knows about t/ ----

func (m *gcModel) scratch(unit string) string { return filepath.Join(m.tdir, ScratchName(unit)) }

func (m *gcModel) marked(top string) bool { return m.exists(filepath.Join(top, scratchMarker)) }

// tItems are the model's t/ entries.
func (m *gcModel) tItems() []string {
	var out []string
	for p := range m.fs {
		if filepath.Dir(p) == m.tdir {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (m *gcModel) sortedKeeps() []*gmKeep {
	var out []*gmKeep
	for _, k := range m.keeps {
		out = append(out, k)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].id < out[b].id })
	return out
}

func (m *gcModel) keptPath(k *gmKeep) string {
	return KeptPath(m.root, Keep{ID: k.id, Path: k.path})
}

func (m *gcModel) inMarkedScratch(path string) bool {
	if !within(path, m.tdir) {
		return false
	}
	rel, _ := filepath.Rel(m.tdir, path)
	return m.marked(filepath.Join(m.tdir, strings.Split(rel, string(filepath.Separator))[0]))
}

// ---- trash bookkeeping ----

type gmWant struct {
	inv string
	gmTrashed
}

// expectTrash matches the items new in the trash against what the step
// should have trashed.
func (m *gcModel) expectTrash(step string, want []gmWant) {
	items, err := List(m.root)
	if err != nil {
		m.rt.Fatalf("%s: list: %v", step, err)
	}
	matched := map[int]bool{}
	for _, item := range items {
		if !item.Moved {
			continue
		}
		if _, known := m.trash[item.ID]; known {
			continue
		}
		found := -1
		for i, w := range want {
			if !matched[i] && w.original == item.Original {
				found = i
				break
			}
		}
		if found < 0 {
			inv := "GC-SWEEP"
			if m.protected(item.Original) {
				inv = "GC-NEVER-LIVE"
			}
			m.rt.Fatalf("%s (%s): %s went to the trash (%s, %s), which the model keeps\n%s", inv, step, item.Original, item.Kind, item.Reason, m.dump())
		}
		w := want[found]
		matched[found] = true
		got, err := diskTree(item.Path)
		if err != nil || !reflect.DeepEqual(got, w.tree) || item.Kind != w.kind || item.Reason != w.reason || item.Owner != w.owner || !item.TrashedAt.Equal(m.now) {
			m.rt.Fatalf("%s (%s): trashed %s as %s/%q/%s at %s with %v (%v); want %s/%q/%s at %s with %v",
				w.inv, step, item.Original, item.Kind, item.Reason, item.Owner, item.TrashedAt, got, err, w.kind, w.reason, w.owner, m.now, w.tree)
		}
		w.at = m.now
		m.trash[item.ID] = w.gmTrashed
	}
	for i, w := range want {
		if !matched[i] {
			m.rt.Fatalf("%s (%s): %s did not go to the trash\n%s", w.inv, step, w.original, m.dump())
		}
	}
}

// protected says the model has path (or a path holding it) as live: a
// marked scratch, kept, in use or there before the rule.
func (m *gcModel) protected(path string) bool {
	if m.inMarkedScratch(path) || path == m.pre {
		return true
	}
	for _, k := range m.keeps {
		if !k.moved && (k.path == path || within(k.path, path) || within(path, k.path)) {
			return true
		}
		if k.moved && m.exists(m.keptPath(k)) && (path == m.keptPath(k) || within(path, m.keptPath(k))) {
			return true
		}
	}
	return m.used[path]
}

func (m *gcModel) want(inv, path, kind, reason, owner string) gmWant {
	return gmWant{inv: inv, gmTrashed: gmTrashed{original: path, kind: kind, reason: reason, owner: owner, tree: m.tree(path)}}
}

// dropKeep is the model of dropKeep: it returns what goes to the trash and
// updates the model.
func (m *gcModel) dropKeep(inv string, k *gmKeep, reason string) []gmWant {
	var out []gmWant
	switch {
	case k.moved:
		if dest := m.keptPath(k); m.exists(dest) {
			out = append(out, m.want(inv, dest, KindKept, reason, k.owner))
			m.remove(dest)
		}
	case !m.inMarkedScratch(k.path):
		if m.exists(k.path) {
			out = append(out, m.want(inv, k.path, KindKept, reason, k.owner))
			m.remove(k.path)
			delete(m.touched, k.path)
			delete(m.used, k.path)
		}
	}
	delete(m.keeps, k.id)
	return out
}

// moveKept is the model of MoveKept.
func (m *gcModel) moveKept(owner string) {
	scratch := m.scratch(owner)
	// What each keep holds as the Session ends is promised until its date.
	for _, k := range m.sortedKeeps() {
		if k.owner == owner && within(k.path, scratch) && m.exists(k.path) && k.until.After(m.now) {
			m.dropPromise(k.id)
			m.promises = append(m.promises, gmPromise{keep: k.id, until: k.until, tree: m.tree(k.path)})
		}
	}
	for _, k := range m.sortedKeeps() {
		if k.owner != owner || !within(k.path, scratch) {
			continue
		}
		dest := m.keptPath(k)
		if k.moved && m.exists(dest) {
			continue
		}
		if !m.exists(k.path) {
			if m.exists(dest) {
				continue
			}
			delete(m.keeps, k.id)
			continue
		}
		k.moved = true
		m.move(k.path, dest)
	}
}

// ---- actions ----

func (m *gcModel) liveUnits(states ...string) []string {
	var out []string
	for u, state := range m.sessions {
		for _, s := range states {
			if state == s {
				out = append(out, u)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (m *gcModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": func(rt *rapid.T) { m.check(rt) },
		"start": func(rt *rapid.T) {
			// A unit is a Session's launch token: never reused.
			if len(m.sessions) >= 3 {
				return
			}
			m.units++
			unit := fmt.Sprintf("mewla-worker-%d", m.units)
			scratch := m.scratch(unit)
			if m.exists(scratch) {
				return
			}
			m.mkdir(scratch)
			m.write(filepath.Join(scratch, scratchMarker), unit+"\n")
			m.stampTree(scratch)
			m.sessions[unit] = "live"
		},
		"write": func(rt *rapid.T) {
			units := m.liveUnits("live")
			if len(units) == 0 {
				return
			}
			unit := rapid.SampledFrom(units).Draw(rt, "unit")
			rel := rapid.SampledFrom([]string{"d/f", "d/h", "g"}).Draw(rt, "rel")
			path := filepath.Join(m.scratch(unit), rel)
			if m.fs[path] == gmDir {
				return
			}
			m.seq++
			m.write(path, fmt.Sprintf("v%d", m.seq))
			m.stampTree(path)
		},
		"rm": func(rt *rapid.T) {
			units := m.liveUnits("live")
			if len(units) == 0 {
				return
			}
			unit := rapid.SampledFrom(units).Draw(rt, "unit")
			path := filepath.Join(m.scratch(unit), rapid.SampledFrom(gmRels).Draw(rt, "rel"))
			if err := os.RemoveAll(path); err != nil {
				rt.Fatalf("rm: %v", err)
			}
			m.remove(path)
		},
		"keep": func(rt *rapid.T) {
			units := m.liveUnits("live")
			if len(units) == 0 {
				return
			}
			unit := rapid.SampledFrom(units).Draw(rt, "unit")
			rel := rapid.SampledFrom(gmRels).Draw(rt, "rel")
			path := filepath.Join(m.scratch(unit), rel)
			if !m.exists(path) {
				// The CLI resolves the path, so it must be there: the Session
				// writes it first.
				file := path
				if rel == "d" {
					file = filepath.Join(path, "f")
				}
				m.seq++
				m.write(file, fmt.Sprintf("v%d", m.seq))
				m.stampTree(path)
			}
			m.addKeep(rt, path, unit)
		},
		"brain-keep": func(rt *rapid.T) {
			var items []string
			for _, p := range m.tItems() {
				if p != m.pre && !m.marked(p) {
					items = append(items, p)
				}
			}
			if len(items) == 0 {
				return
			}
			m.addKeep(rt, rapid.SampledFrom(items).Draw(rt, "item"), OwnerBrain)
		},
		"release": func(rt *rapid.T) {
			keeps := m.sortedKeeps()
			if len(keeps) == 0 {
				return
			}
			k := rapid.SampledFrom(keeps).Draw(rt, "keep")
			owner := k.owner
			if rapid.IntRange(0, 4).Draw(rt, "wrong-owner") == 0 {
				owner = "mewla-worker-z"
			}
			_, err := ReleaseKeep(m.root, k.id, owner, m.now)
			if owner != k.owner {
				if err == nil {
					rt.Fatalf("GC-KEEP: %s released another Session's keep %s", owner, k.id)
				}
				m.expectTrash("release", nil)
				return
			}
			if err != nil {
				rt.Fatalf("release: %v", err)
			}
			reason := ReasonReleased
			if owner == OwnerBrain {
				reason = ReasonReleasedByBrain
			}
			m.dropPromise(k.id)
			m.expectTrash("release", m.dropKeep("GC-KEEP", k, reason))
		},
		"end": func(rt *rapid.T) {
			units := m.liveUnits("live", "ending")
			if len(units) == 0 {
				return
			}
			unit := rapid.SampledFrom(units).Draw(rt, "unit")
			m.end(rt, unit, true)
		},
		"end-stops-after-moves": func(rt *rapid.T) {
			units := m.liveUnits("live", "ending")
			if len(units) == 0 {
				return
			}
			m.end(rt, rapid.SampledFrom(units).Draw(rt, "unit"), false)
		},
		"end-stops-after-record": func(rt *rapid.T) {
			// MoveKept wrote the first keep's record (Moved) and stopped
			// before the rename: the on-disk state that crash leaves.
			units := m.liveUnits("live")
			if len(units) == 0 {
				return
			}
			unit := rapid.SampledFrom(units).Draw(rt, "unit")
			for _, k := range m.sortedKeeps() {
				if k.owner != unit || !within(k.path, m.scratch(unit)) {
					continue
				}
				if k.moved || !m.exists(k.path) {
					return
				}
				records, err := ListKeeps(m.root)
				if err != nil {
					rt.Fatalf("list keeps: %v", err)
				}
				for _, record := range records {
					if record.ID == k.id {
						record.Moved = KeptPath(m.root, record)
						if err := writeKeep(m.root, record); err != nil {
							rt.Fatalf("write keep: %v", err)
						}
					}
				}
				k.moved = true
				m.sessions[unit] = "ending"
				return
			}
		},
		"drop": func(rt *rapid.T) {
			path := filepath.Join(m.tdir, rapid.SampledFrom(gmDrops).Draw(rt, "name"))
			if m.exists(path) {
				return
			}
			m.seq++
			if rapid.Bool().Draw(rt, "dir") {
				m.write(filepath.Join(path, "x"), fmt.Sprintf("v%d", m.seq))
			} else {
				m.write(path, fmt.Sprintf("v%d", m.seq))
			}
			m.stampTree(path)
			m.touched[path] = m.now
		},
		"use": func(rt *rapid.T) {
			var items []string
			for _, p := range m.tItems() {
				if p != m.pre && !m.marked(p) {
					items = append(items, p)
				}
			}
			if len(items) == 0 {
				return
			}
			p := rapid.SampledFrom(items).Draw(rt, "item")
			m.used[p] = rapid.Bool().Draw(rt, "in-use")
		},
		"advance": func(rt *rapid.T) {
			m.now = m.now.Add(time.Duration(rapid.IntRange(1, 120).Draw(rt, "hours")) * time.Hour)
		},
		"collect": func(rt *rapid.T) { m.collect(rt) },
		"restore": func(rt *rapid.T) {
			var ids []string
			for id := range m.trash {
				ids = append(ids, id)
			}
			for id := range m.unmoved {
				ids = append(ids, id)
			}
			if len(ids) == 0 {
				return
			}
			sort.Strings(ids)
			m.restore(rt, rapid.SampledFrom(ids).Draw(rt, "id"))
		},
		"trash-stops-after-record": func(rt *rapid.T) {
			// Trash wrote its record and stopped before the move.
			var items []string
			for _, p := range m.tItems() {
				if p != m.pre && !m.marked(p) {
					items = append(items, p)
				}
			}
			if len(items) == 0 {
				return
			}
			original := rapid.SampledFrom(items).Draw(rt, "item")
			m.seq++
			id := m.now.Format("20060102-150405") + fmt.Sprintf("-crash%d", m.seq)
			item := Item{ID: id, Kind: KindUnmarked, Original: original, Reason: ReasonUnmarked, TrashedAt: m.now}
			raw, _ := json.Marshal(item)
			day := filepath.Join(TrashRoot(m.root), m.now.Format("2006-01-02"))
			if err := os.MkdirAll(day, 0o700); err != nil {
				rt.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(day, id+".json"), raw, 0o600); err != nil {
				rt.Fatal(err)
			}
			m.unmoved[id] = m.now
		},
	}
}

func (m *gcModel) addKeep(rt *rapid.T, path, owner string) {
	until := m.now.Add(time.Duration(rapid.IntRange(1, int(KeepLimit/time.Hour)).Draw(rt, "keep-hours")) * time.Hour)
	nested := ""
	for _, k := range m.keeps {
		if !k.moved && k.path != path && (within(path, k.path) || within(k.path, path)) {
			nested = k.id
		}
	}
	k, err := AddKeep(m.root, path, owner, until, "rollback", m.now)
	if nested != "" {
		if !errors.Is(err, ErrNestedKeep) {
			rt.Fatalf("GC-KEEP: %s was kept around or inside keep %s: %v", path, nested, err)
		}
		return
	}
	if err != nil {
		rt.Fatalf("keep: %v", err)
	}
	if existing, ok := m.keeps[k.ID]; ok {
		existing.until = until.UTC()
		return
	}
	for _, other := range m.keeps {
		if other.owner == owner && other.path == path {
			rt.Fatalf("GC-KEEP: a second keep %s for %s by %s (already %s)", k.ID, path, owner, other.id)
		}
	}
	m.keeps[k.ID] = &gmKeep{id: k.ID, path: path, owner: owner, until: until.UTC()}
}

func (m *gcModel) dropPromise(keep string) {
	kept := m.promises[:0]
	for _, p := range m.promises {
		if p.keep != keep {
			kept = append(kept, p)
		}
	}
	m.promises = kept
}

// end is the watcher's release of a Session: MoveKept, then the scratch to
// the trash. Without trash it stops after MoveKept (a crash there).
func (m *gcModel) end(rt *rapid.T, unit string, trash bool) {
	scratch := m.scratch(unit)
	if _, err := MoveKept(m.root, unit, scratch); err != nil {
		rt.Fatalf("GC-KEEP: MoveKept: %v", err)
	}
	m.moveKept(unit)
	m.expectTrash("move kept", nil)
	if !trash {
		m.sessions[unit] = "ending"
		return
	}
	want := m.want("GC-TRASH", scratch, KindScratch, "its Session ended", unit)
	if _, err := Trash(m.root, KindScratch, scratch, unit, "its Session ended", m.now); err != nil {
		rt.Fatalf("trash scratch: %v", err)
	}
	m.remove(scratch)
	delete(m.sessions, unit)
	m.expectTrash("end", []gmWant{want})
}

// collect is the collector's hourly pass.
func (m *gcModel) collect(rt *rapid.T) {
	var want []gmWant
	for _, k := range m.sortedKeeps() {
		if m.now.Before(k.until) {
			continue
		}
		want = append(want, m.dropKeep("GC-KEEP", k, ReasonKeepEnded)...)
	}
	if _, err := ExpireKeeps(m.root, m.now); err != nil {
		rt.Fatalf("expire keeps: %v", err)
	}
	m.expectTrash("expire keeps", want)

	deleted, _, err := Finalize(m.root, m.now)
	if err != nil {
		rt.Fatalf("finalize: %v", err)
	}
	gone := map[string]bool{}
	for _, item := range deleted {
		gone[item.ID] = true
	}
	for id, item := range m.trash {
		due := !m.now.Before(item.at.Add(TrashGrace))
		if due != gone[id] {
			rt.Fatalf("GC-TRASH: Finalize at %s deleted %s=%v; trashed %s, grace ends %s", m.now, id, gone[id], item.at, item.at.Add(TrashGrace))
		}
		if due {
			delete(m.trash, id)
		}
	}
	for id, at := range m.unmoved {
		if m.now.Sub(at) > time.Hour {
			delete(m.unmoved, id)
		}
	}

	usage := map[string]int{}
	for p, on := range m.used {
		if on {
			usage[p] = 4242
		}
	}
	cutoff := m.now.Add(-UnmarkedGrace)
	want = nil
	for _, p := range m.tItems() {
		if p == m.pre || m.marked(p) || m.used[p] || m.touched[p].After(cutoff) {
			continue
		}
		kept := false
		for _, k := range m.keeps {
			if !k.moved && (k.path == p || within(k.path, p)) {
				kept = true
			}
		}
		if kept {
			continue
		}
		want = append(want, m.want("GC-SWEEP", p, KindUnmarked, ReasonUnmarked, ""))
		m.remove(p)
		delete(m.touched, p)
	}
	if _, _, err := SweepUnmarked(m.root, newUsage(usage), m.now); err != nil {
		rt.Fatalf("sweep: %v", err)
	}
	m.expectTrash("sweep", want)
}

func (m *gcModel) restore(rt *rapid.T, id string) {
	item, ok := m.trash[id]
	_, err := Restore(m.root, id)
	switch {
	case !ok:
		if err == nil {
			rt.Fatalf("GC-TRASH: restored %s, whose move never happened", id)
		}
		return
	case m.exists(item.original):
		if err == nil {
			rt.Fatalf("GC-TRASH: restored %s over %s, which is occupied", id, item.original)
		}
		return
	case err != nil:
		rt.Fatalf("GC-TRASH: restore %s within its grace: %v", id, err)
	}
	delete(m.trash, id)
	want := item.tree
	if filepath.Dir(item.original) == m.tdir {
		want = withoutMarker(want)
	}
	got, err := diskTree(item.original)
	if err != nil || !reflect.DeepEqual(got, want) {
		rt.Fatalf("GC-TRASH: restored %s to %s as %v (%v), trashed as %v", id, item.original, got, err, want)
	}
	if filepath.Dir(m.tdir) != filepath.Dir(item.original) && !within(item.original, m.root) {
		rt.Fatalf("restore outside the root: %s", item.original)
	}
	m.mkdir(filepath.Dir(item.original))
	for rel, v := range want {
		m.fs[filepath.Join(item.original, rel)] = v
	}
	if filepath.Dir(item.original) == m.tdir {
		_ = os.Chtimes(item.original, m.now, m.now)
		m.touched[item.original] = m.now
	}
}

// ---- invariants ----

func (m *gcModel) check(rt *rapid.T) {
	// GC-NEVER-LIVE: t/ is what the model says, unchanged.
	entries, err := os.ReadDir(m.tdir)
	if err != nil {
		rt.Fatalf("read t/: %v", err)
	}
	var onDisk []string
	for _, e := range entries {
		onDisk = append(onDisk, filepath.Join(m.tdir, e.Name()))
	}
	if items := m.tItems(); !reflect.DeepEqual(onDisk, items) {
		rt.Fatalf("GC-NEVER-LIVE: t/ holds %v, the model %v\n%s", onDisk, items, m.dump())
	}
	for _, p := range onDisk {
		got, err := diskTree(p)
		if want := m.tree(p); err != nil || !reflect.DeepEqual(got, want) {
			rt.Fatalf("GC-NEVER-LIVE: %s is %v (%v), the model %v", p, got, err, want)
		}
	}
	for unit, state := range m.sessions {
		if !hasMarker(m.scratch(unit)) {
			rt.Fatalf("GC-NEVER-LIVE: the %s Session %s lost its scratch marker", state, unit)
		}
	}
	// GC-KEEP: the records, and every moved path in place.
	keeps, err := ListKeeps(m.root)
	if err != nil {
		rt.Fatalf("list keeps: %v", err)
	}
	if len(keeps) != len(m.keeps) {
		rt.Fatalf("GC-KEEP: %d keep records, the model %d\n%s", len(keeps), len(m.keeps), m.dump())
	}
	for _, k := range keeps {
		mk, ok := m.keeps[k.ID]
		if !ok || mk.path != k.Path || mk.owner != k.Owner || !mk.until.Equal(k.Until) || mk.moved != (k.Moved != "") {
			rt.Fatalf("GC-KEEP: record %+v, the model %+v", k, mk)
		}
		if dest := m.keptPath(mk); mk.moved && m.exists(dest) {
			got, err := diskTree(dest)
			if want := m.tree(dest); err != nil || !reflect.DeepEqual(got, want) {
				rt.Fatalf("GC-KEEP: kept %s at %s is %v (%v), the model %v", k.Path, dest, got, err, want)
			}
		}
	}
	// GC-KEEP: a promised keep's content is outside the trash until its date.
	for _, p := range m.promises {
		if !m.now.Before(p.until) {
			continue
		}
		if !m.heldInKept(p.tree) {
			rt.Fatalf("GC-KEEP: keep %s promised its path until %s, but at %s its files %v are not all kept\n%s",
				p.keep, p.until, m.now, p.tree, m.dump())
		}
	}
	// GC-TRASH: the trash is the model's, unchanged.
	items, err := List(m.root)
	if err != nil {
		rt.Fatalf("list trash: %v", err)
	}
	seen := map[string]bool{}
	for _, item := range items {
		seen[item.ID] = true
		if !item.Moved {
			if _, ok := m.unmoved[item.ID]; !ok {
				rt.Fatalf("GC-TRASH: a record %s whose move never happened, unknown to the model", item.ID)
			}
			continue
		}
		want, ok := m.trash[item.ID]
		if !ok {
			rt.Fatalf("GC-TRASH: %s (%s) in the trash, unknown to the model", item.ID, item.Original)
		}
		got, err := diskTree(item.Path)
		if err != nil || !reflect.DeepEqual(got, want.tree) {
			rt.Fatalf("GC-TRASH: %s in the trash is %v (%v), trashed as %v", item.ID, got, err, want.tree)
		}
	}
	for id := range m.trash {
		if !seen[id] {
			rt.Fatalf("GC-TRASH: %s left the trash within its grace", id)
		}
	}
	for id := range m.unmoved {
		if !seen[id] {
			rt.Fatalf("GC-TRASH: the unmoved record %s went early", id)
		}
	}
}

// heldInKept says every file of tree is under gc/kept/ (each file the model
// writes has its own content, so a content names one file).
func (m *gcModel) heldInKept(tree map[string]string) bool {
	kept := filepath.Join(m.root, "gc", "kept") + string(filepath.Separator)
	there := map[string]bool{}
	for p, v := range m.fs {
		if strings.HasPrefix(p, kept) && v != gmDir {
			there[v] = true
		}
	}
	for _, v := range tree {
		if v != gmDir && !there[v] {
			return false
		}
	}
	return true
}

func (m *gcModel) dump() string {
	var b strings.Builder
	fmt.Fprintf(&b, "now %s\n", m.now.Format(time.RFC3339))
	for _, k := range m.sortedKeeps() {
		fmt.Fprintf(&b, "keep %s %s by %s until %s moved=%v\n", k.id, strings.TrimPrefix(k.path, m.root), k.owner, k.until.Format(time.RFC3339), k.moved)
	}
	var paths []string
	for p := range m.fs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		v := m.fs[p]
		if v == gmDir {
			v = "/"
		}
		fmt.Fprintf(&b, "fs %s %q\n", strings.TrimPrefix(p, m.root), v)
	}
	return b.String()
}

// GC-KEEP regression (D2's counterexample). A Session kept d until tomorrow
// and d/h, inside it, for 12 days (the CLI took both). When the Session ended
// MoveKept went in keep-ID order: d moved with h in it, so d/h's keep found
// its path gone and was dropped as "no longer there"; the next day d's keep
// ended and h went to the trash, 11 days before its own keep's date. Now the
// second keep is refused, either way round, and the first keeps its term.
func TestNestedKeepIsRefused(t *testing.T) {
	root := t.TempDir()
	scratch := filepath.Join(root, "t", ScratchName("mewla-worker-a"))
	inner := filepath.Join(scratch, "d", "h")
	if err := os.MkdirAll(filepath.Dir(inner), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{filepath.Join(scratch, scratchMarker): "mewla-worker-a\n", inner: "evidence"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, order := range [][2]string{{filepath.Dir(inner), inner}, {inner, filepath.Dir(inner)}} {
		first, err := AddKeep(root, order[0], "mewla-worker-a", now.Add(24*time.Hour), "first", now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := AddKeep(root, order[1], "mewla-worker-a", now.Add(12*24*time.Hour), "second", now.Add(time.Second)); !errors.Is(err, ErrNestedKeep) {
			t.Fatalf("GC-KEEP: keeping %s with %s kept: %v, want ErrNestedKeep", order[1], order[0], err)
		}
		// The same path again still moves its date.
		if _, err := AddKeep(root, order[0], "mewla-worker-a", now.Add(12*24*time.Hour), "longer", now.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
		keeps, _ := ListKeeps(root)
		if len(keeps) != 1 || keeps[0].ID != first.ID || keeps[0].Path != order[0] || !keeps[0].Until.Equal(now.Add(12*24*time.Hour)) {
			t.Fatalf("keeps %+v", keeps)
		}
		if _, err := ReleaseKeep(root, first.ID, "mewla-worker-a", now); err != nil {
			t.Fatal(err)
		}
	}
	// The kept tree outlives the Session until the date it was kept to.
	k, err := AddKeep(root, filepath.Dir(inner), "mewla-worker-a", now.Add(12*24*time.Hour), "the evidence", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MoveKept(root, "mewla-worker-a", scratch); err != nil {
		t.Fatal(err)
	}
	if _, err := Trash(root, KindScratch, scratch, "mewla-worker-a", "its Session ended", now); err != nil {
		t.Fatal(err)
	}
	if _, err := ExpireKeeps(root, now.Add(11*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(KeptPath(root, k), "h")); err != nil || string(raw) != "evidence" {
		t.Fatalf("GC-KEEP: %s gone before its date: %q %v", inner, raw, err)
	}
}
