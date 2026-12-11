package brain

import (
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// Measurements on a copy of a real Brain, skipped otherwise:
//   mkdir -p $T/state && sqlite3 "file:$HOME/.mewla/brain/state/brain.db?mode=ro" ".backup '$T/state/brain.db'"
//   MEWLA_BRAIN_COPY=$T go test ./brain/ -run OnACopy -v
//
// TestPersistCostOnACopy times one presentation write.
func TestPersistCostOnACopy(t *testing.T) {
	root := os.Getenv("MEWLA_BRAIN_COPY")
	if root == "" {
		t.Skip("MEWLA_BRAIN_COPY not set")
	}
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.mu.Lock()
	defer store.mu.Unlock()
	db, _ := store.loadPresentationLocked()
	t.Logf("rows: work=%d events=%d turns=%d admissions=%d", len(db.BrainWork), len(db.BrainWorkEvents), len(db.BrainTurns), len(db.BrainInputAdmissions))
	for i := 0; i < 3; i++ {
		db, _ := store.loadPresentationLocked()
		start := time.Now()
		sortPresentation(&db)
		sorted := time.Since(start)
		start = time.Now()
		if err := validatePresentationDatabase(db); err != nil {
			t.Fatal(err)
		}
		validated := time.Since(start)
		db2, _ := store.loadPresentationLocked()
		start = time.Now()
		if err := store.persistPresentationLocked(db2); err != nil {
			t.Fatal(err)
		}
		t.Logf("sort %s  validate %s  whole persist (unchanged) %s", sorted, validated, time.Since(start))
	}
}

// TestSweepClosesRevisionGapsOnACopy shows, on such a copy, the Works whose row
// revision lags the engine's and how long each sweep takes.
func TestSweepClosesRevisionGapsOnACopy(t *testing.T) {
	root := os.Getenv("MEWLA_BRAIN_COPY")
	if root == "" {
		t.Skip("MEWLA_BRAIN_COPY not set")
	}
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	gaps := func() []string {
		store.mu.Lock()
		db, _ := store.loadPresentationLocked()
		store.mu.Unlock()
		rev := map[string]uint64{}
		for _, w := range db.BrainWork {
			rev[w.ID] = w.Revision
		}
		var out []string
		store.fsm.Each(func(st *lifecycle.State) {
			if r, ok := rev[string(st.ID)]; ok && r != st.Revision {
				out = append(out, fmt.Sprintf("%s pres=%d fsm=%d", st.ID, r, st.Revision))
			}
		})
		return out
	}
	before := gaps()
	sort.Strings(before)
	t.Logf("before: %d gaps %v", len(before), before)
	for i := 0; i < 3; i++ {
		start := time.Now()
		err := store.SweepLifecycle()
		g := gaps()
		sort.Strings(g)
		t.Logf("sweep %d: %s err=%v, gaps after: %d %v", i, time.Since(start), err, len(g), g)
	}
}
