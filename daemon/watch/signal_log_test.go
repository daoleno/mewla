package watch

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func bodiesInMemory(s *Store) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for index := range s.refs {
		if s.refs[index].body != nil {
			n++
		}
	}
	return n
}

// everyRead is what any reader of the store can be told, as text.
func everyRead(s *Store, ids []string, at time.Time) string {
	out := map[string]any{
		"unjudged": s.Unjudged(), "unplaced": s.Unplaced(), "tally": s.Tally(), "count": s.SignalCount(),
		"links": s.linearLinks(), "unsettled": s.UnsettledNotifications(),
	}
	total, han := s.directMessages()
	out["messages"] = []int{total, han}
	for index, filter := range []Filter{
		{}, {Limit: 3}, {Source: SourceHuman}, {Source: SourceHuman, Kind: kindUserMessage, Limit: 5}, {ProjectID: "p1"},
		{Source: SourceExternal, Kind: kindCIFailed}, {Since: at}, {Since: at.Add(-20 * 24 * time.Hour), Limit: 7}, {Source: SourceNotification},
	} {
		out[fmt.Sprint("filter ", index)] = s.Signals(filter)
	}
	for _, id := range ids {
		signal, ok := s.Signal(id)
		out["signal "+id] = []any{signal, ok}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// Whether a signal's body is in memory or only in the log, every read says the
// same: now, after more is learned about it, and after a restart.
func TestPropAReadDoesNotDependOnWhatIsInMemory(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(rt *rapid.T) {
		open := func(dir string, now time.Time) *Store {
			s, err := OpenStore(dir)
			if err != nil {
				rt.Fatal(err)
			}
			s.now = func() time.Time { return now }
			s.Rest()
			return s
		}
		// To the first store the signals are new; to the second a year old.
		dirs := []string{t.TempDir(), t.TempDir()}
		nows := []time.Time{at, at.Add(365 * 24 * time.Hour)}
		stores := []*Store{open(dirs[0], nows[0]), open(dirs[1], nows[1])}
		both := func(do func(*Store) error) {
			for _, s := range stores {
				if err := do(s); err != nil {
					rt.Fatal(err)
				}
			}
		}
		var ids []string
		same := func(step string) {
			if a, b := everyRead(stores[0], ids, at), everyRead(stores[1], ids, at); a != b {
				rt.Fatalf("after %s the reads differ:\nin memory %s\nfrom disk %s", step, a, b)
			}
		}
		sources := []string{SourceHuman, SourceProcess, SourceExternal, SourceNotification, SourceRuntime}
		pick := func(label string) string { return rapid.SampledFrom(ids).Draw(rt, label) }
		rt.Repeat(map[string]func(*rapid.T){
			"": func(*rapid.T) {},
			"append": func(rt *rapid.T) {
				var batch []Signal
				for range rapid.IntRange(1, 6).Draw(rt, "signals") {
					source := rapid.SampledFrom(sources).Draw(rt, "source")
					kind := map[string]string{SourceHuman: kindUserMessage, SourceProcess: "stalled", SourceExternal: kindCIFailed, SourceNotification: "worker_done", SourceRuntime: "error"}[source]
					signal := Signal{
						ID: fmt.Sprintf("s%d", rapid.IntRange(0, 40).Draw(rt, "id")), Source: source, Kind: kind,
						ProjectID: rapid.SampledFrom([]string{"", "p1", "p2"}).Draw(rt, "project"),
						Time:      at.Add(-time.Duration(rapid.IntRange(0, 40*24).Draw(rt, "hours")) * time.Hour), CollectedAt: at,
						Excerpt: rapid.SampledFrom([]string{"继续", "go on", "see https://linear.app/acme/issue/ABC-12", ""}).Draw(rt, "excerpt"),
						Refs:    map[string]string{"author": "user", "session_role": "direct", "turn": "t1", "cwd": "/x"},
					}
					batch = append(batch, signal)
					ids = append(ids, signal.ID)
				}
				both(func(s *Store) error { _, err := s.Append(batch); return err })
				same("append")
			},
			"annotate": func(rt *rapid.T) {
				if len(ids) == 0 {
					rt.Skip()
				}
				change := Annotation{Run: rapid.SampledFrom([]string{"", "r1", "r2"}).Draw(rt, "run")}
				if rapid.Bool().Draw(rt, "place") {
					change.ProjectID, change.PlacedBy, change.PlaceReason = "p3", PlacedByJudgment, "why"
				}
				if rapid.Bool().Draw(rt, "author") {
					change.Author, change.AuthorReason = "human", "typed"
				}
				if rapid.Bool().Draw(rt, "notified") {
					change.Notification = &NotificationState{SettledAt: at, Responses: []NotificationResponse{{Action: ResponseTapped, At: at}}}
				}
				id := pick("annotated")
				both(func(s *Store) error { return s.Annotate(map[string]Annotation{id: change}) })
				same("annotate")
			},
			"retract": func(rt *rapid.T) {
				if len(ids) == 0 {
					rt.Skip()
				}
				id := pick("retracted")
				both(func(s *Store) error { return s.Retract([]string{id}, "not one") })
				same("retract")
			},
			"rest": func(*rapid.T) {
				both(func(s *Store) error { s.Rest(); return nil })
				same("rest")
			},
			"restart": func(*rapid.T) {
				for index := range stores {
					stores[index] = open(dirs[index], nows[index])
				}
				same("restart")
			},
		})
	})
}

func TestOnlySignalsInUseStayInMemory(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	old := at.Add(-30 * 24 * time.Hour)
	signal := func(id, source, kind string, when time.Time) Signal {
		return Signal{ID: id, Source: source, Kind: kind, ProjectID: "p", Time: when, CollectedAt: when, Excerpt: "words of " + id, Refs: map[string]string{"work": "w-" + id}}
	}
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return at }
	if _, err := s.Append([]Signal{
		signal("recent", SourceProcess, "stalled", at.Add(-time.Hour)), signal("old", SourceProcess, "stalled", old),
		signal("unjudged", SourceProcess, "stalled", old), signal("red", SourceExternal, kindCIFailed, old),
		signal("evidence", SourceProcess, "stalled", old), signal("unsettled", SourceNotification, "worker_done", old),
	}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]Annotation{}
	for _, id := range []string{"recent", "old", "red", "evidence", "unsettled"} {
		seen[id] = Annotation{Run: "r1"}
	}
	if err := s.Annotate(seen); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RecordJudged([]JudgedProblem{{ProjectID: "p", Title: "t", Evidence: []string{"evidence"}, Run: "r1"}}); err != nil {
		t.Fatal(err)
	}
	s.Rest()
	if n := bodiesInMemory(s); n != 5 {
		t.Fatalf("%d signals in memory, want every one but the old one", n)
	}
	if got, ok := s.Signal("old"); !ok || got.Excerpt != "words of old" || got.Refs["work"] != "w-old" {
		t.Fatalf("the old signal reads %+v, %v", got, ok)
	}
	if n := bodiesInMemory(s); n != 5 {
		t.Fatalf("a read took a signal into memory: %d", n)
	}

	// A line that is not where it was is an error in the daemon's log and no
	// signal, never another one.
	raw, err := os.ReadFile(filepath.Join(dir, signalsFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, signalsFile), append([]byte("{}\n"), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Signal("old"); ok {
		t.Fatalf("read %+v from a log that moved", got)
	}
}

// The phone and the command line read a list with nothing in it as null.
func TestNoSignalsIsNil(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if found := s.Signals(Filter{ProjectID: "none"}); found != nil {
		t.Fatalf("%#v, want nil", found)
	}
}
