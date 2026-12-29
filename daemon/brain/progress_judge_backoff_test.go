package brain

import (
	"errors"
	"testing"
	"time"
)

// A judgment that keeps failing on a Work nobody touches backs off to once a
// week. Each attempt may be a paid call (the model answered, the answer was
// unusable); at a flat 10 minutes one such Work was asked 3312 times in 23
// idle days. A success ends the back-off.
func TestAFailingJudgmentBacksOffOnAnIdleWork(t *testing.T) {
	f := newProgressJudgeFixture(t, answerOneOfThree)
	f.reportVia(t, "running", "working", "one report, then nothing for weeks")
	f.model.err = errors.New("no structured output")
	calls := func() int {
		f.model.mu.Lock()
		defer f.model.mu.Unlock()
		return len(f.model.prompts)
	}
	lastDay := 0
	for minute := 0; minute < 23*24*60; minute++ {
		f.advance(time.Minute)
		f.service.requestChanged() // the loop's sweep of Brain's dispositions
		for f.judgeDue(t) {
		}
		if minute == 22*24*60 {
			lastDay = calls()
		}
	}
	total := calls()
	if total > 40 {
		t.Fatalf("a failing judgment was asked %d times in 23 idle days", total)
	}
	if day := total - lastDay; day > 1 {
		t.Fatalf("still asked %d times on day 23; want at most once a day", day)
	}
	if retryWait(1, idleRetryMax) != progressRetryAfter || retryWait(100, idleRetryMax) != idleRetryMax {
		t.Fatalf("waits %s .. %s", retryWait(1, idleRetryMax), retryWait(100, idleRetryMax))
	}
	// A success clears the failures: the next failure waits the first wait.
	f.model.err = nil
	f.advance(idleRetryMax)
	f.service.requestChanged()
	for f.judgeDue(t) {
	}
	f.service.progress.mu.Lock()
	_, failing := f.service.progress.failed.Works[f.workID]
	f.service.progress.mu.Unlock()
	if failing {
		t.Fatal("a success left the Work backing off")
	}
	t.Logf("failing judgment over 23 idle days: %d calls", total)
}
