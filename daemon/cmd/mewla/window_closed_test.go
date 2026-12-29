package main

import (
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A window closed because nobody used it is a line in the Work's record and
// no notification: four of them in a day rang the phone with nothing to do
// (owner, 12-29).
func TestOnlyAWindowTakenFromAnAgentRingsThePhone(t *testing.T) {
	for _, test := range []struct {
		why, recorded, rang string
	}{
		{vdisplay.WhyIdle, "Franklin's browser window closed: nobody used it for an hour.", ""},
		{"another agent needed its display", "", "Franklin's browser window closed: another agent needed its display."},
		{vdisplay.WhyDone, "", ""},
	} {
		var forgotten, recorded, rang []string
		closed := windowClosed{
			forget: func(worker string) { forgotten = append(forgotten, worker) },
			record: func(worker, line string, at time.Time) error { recorded = append(recorded, worker, line); return nil },
			notify: func(worker, title, body string) error { rang = append(rang, worker, title, body); return nil },
			logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		closed.tell("mh-1", " Franklin ", test.why)
		var wantRecorded, wantRang []string
		if test.recorded != "" {
			wantRecorded = []string{"mh-1", test.recorded}
		}
		if test.rang != "" {
			wantRang = []string{"mh-1", "Screen", test.rang}
		}
		if !slices.Equal(forgotten, []string{"mh-1"}) || !slices.Equal(recorded, wantRecorded) || !slices.Equal(rang, wantRang) {
			t.Fatalf("%q: forgotten %q, recorded %q, rang %q", test.why, forgotten, recorded, rang)
		}
	}
}
