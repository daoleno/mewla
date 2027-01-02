package feed

import (
	"errors"
	"testing"
	"time"
)

// A previous morning's failures must not spend today's retry. Keep the
// checkpoint, its bill and the hour of rest across a change of feed day.
func TestFeedDayRetry(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2030, 3, 5, 9, 11, 0, 0, zone)
	r := newRig(t)
	r.Now = func() time.Time { return now }
	if err := r.Store.change(func(s *state) error {
		s.Unopened = false
		s.Rounds = []Round{{ID: "previous", MadeAt: now.Add(-48 * time.Hour), SeenAt: &now}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.find.err = errors.New("HTTP 503")
	r.find.usage.CostUSD = 1
	start := now
	for _, tc := range []struct{ minutes, failures, find int }{
		{0, 1, 1}, {60, 2, 2}, {360, 2, 2}, {19 * 60, 1, 3}, {19*60 + 59, 1, 3}, {20 * 60, 2, 4}, {22 * 60, 2, 4},
	} {
		now = start.Add(time.Duration(tc.minutes) * time.Minute)
		r.Store = &Store{Dir: r.Store.Dir}
		r.look(t.Context(), nobodyWrote, zone)
		kept, err := r.Store.now()
		if err != nil {
			t.Fatal(err)
		}
		u := r.Store.readUnfinished()
		t.Logf("%v failures=%d read/search=%d/%d", now, kept.Failures, r.read.calls, r.find.calls)
		if kept.Failures != tc.failures || r.find.calls != tc.find || r.read.calls != 1 || r.hold.calls != 1 || u == nil || u.Cost.USD != float64(tc.find) {
			t.Error("wrong daily count, step repeated, or cost lost")
		}
	}
}

func TestTwoFailuresPauseUntilFourLocalTime(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*3600)
	at := func(day, hour, minute int) time.Time {
		return time.Date(2030, 3, day, hour, minute, 0, 0, zone)
	}
	r := newRig(t)
	if err := r.Store.change(func(s *state) error {
		s.Unopened = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.read.err = errors.New("HTTP 503")
	// Earlier starts make the next morning due at the Feed day boundary.
	wrote := func() []time.Time {
		return []time.Time{at(1, 4, 30), at(2, 4, 30), at(3, 4, 30)}
	}
	for _, tc := range []struct {
		now             time.Time
		calls, failures int
	}{
		{at(5, 7, 30), 1, 1},
		{at(5, 8, 30), 2, 2},
		{at(5, 11, 40), 2, 2},
		{at(5, 17, 40), 2, 2},
		{at(6, 3, 59), 2, 2},
		{at(6, 4, 0), 3, 1},
	} {
		r.Now = func() time.Time { return tc.now }
		r.look(t.Context(), wrote, zone)
		kept, err := r.Store.now()
		if err != nil {
			t.Fatal(err)
		}
		if r.read.calls != tc.calls || kept.Failures != tc.failures {
			t.Errorf("%v: attempts %d, failures %d, want %d and %d", tc.now, r.read.calls, kept.Failures, tc.calls, tc.failures)
		}
	}
}
