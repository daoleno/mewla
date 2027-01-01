package watcher

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// answerReplay plays what the Sessions' agents recorded back to a Watcher that
// polls every half second: each Session's state is its newest record by then.
type answerReplay struct {
	now     time.Time
	records []answerRecord
}

type answerRecord struct {
	at      time.Time
	session string
	kind    string // answer, ended, refused
}

func (r *answerReplay) ObserveProviderActivity(worker classifier.Worker, _ time.Time) ProviderActivityObservation {
	out := ProviderActivityObservation{}
	for _, record := range r.records {
		if record.session != worker.ID || record.at.After(r.now) {
			continue
		}
		switch record.kind {
		case "answer":
			out = ProviderActivityObservation{ID: "running", Status: "running", ProbeState: ProbeStateOK}
		case "ended":
			out = answered(record.at)
		case "refused":
			out = refused(record.at)
		}
	}
	return out
}

func (*answerReplay) ForgetProviderActivity(string) {}

func (r *answerReplay) LastProviderAnswer(workers []classifier.Worker, _ time.Time) time.Time {
	var last time.Time
	for _, record := range r.records {
		for _, worker := range workers {
			if record.session == worker.ID && record.kind != "refused" && !record.at.After(r.now) && record.at.After(last) {
				last = record.at
			}
		}
	}
	return last
}

type outageChange struct {
	at   time.Duration
	down bool
}

// replay runs the records of testdata/name and returns when the family became
// unavailable and when it answered again, from the records' start.
func replay(t *testing.T, name string, more ...answerRecord) []outageChange {
	t.Helper()
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	file, err := os.Open(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := &answerReplay{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "#") {
			continue
		}
		var ms int
		var record answerRecord
		if _, err := fmt.Sscanf(lines.Text(), "%d %s %s", &ms, &record.session, &record.kind); err != nil {
			t.Fatal(err)
		}
		record.at = start.Add(time.Duration(ms) * time.Millisecond)
		r.records = append(r.records, record)
	}
	r.records = append(r.records, more...)
	end := r.records[len(r.records)-1].at.Add(5 * time.Second)
	w := New(0)
	w.SetProviderActivityProbe(r)
	w.availability().now = func() time.Time { return r.now }
	var sessions []preparedPollWorker
	known := map[string]bool{}
	for _, record := range r.records {
		if !known[record.session] {
			known[record.session] = true
			sessions = append(sessions, preparedPollWorker{id: record.session, workerSnap: classifier.Worker{ID: record.session, Command: "claude"}})
		}
	}
	var changes []outageChange
	down := false
	for r.now = start; r.now.Before(end); r.now = r.now.Add(500 * time.Millisecond) {
		w.noteProviderAnswers(sessions)
		for _, session := range sessions {
			w.noteProviderObservation(session.workerSnap.Command, r.ObserveProviderActivity(session.workerSnap, r.now))
			if _, is := w.ProviderOutage("claude"); is != down {
				down = is
				changes = append(changes, outageChange{at: r.now.Sub(start), down: is})
			}
		}
	}
	return changes
}

// 2027-01-01 10:49 to 11:05: five 524s in four Sessions, three minutes apart,
// while the Sessions of this computer got 250 answers and hardly any of them
// ended a turn. Brain's Chat said "Claude hasn't answered since 10:50", and
// deliveries to Brain and cut-off turns were held.
func TestScatteredTimeoutsAmongAnswersAreNoOutage(t *testing.T) {
	if changes := replay(t, "provider-answers-0101-morning"); len(changes) != 0 {
		t.Fatalf("a provider that answered every few seconds was called down: %+v", changes)
	}
}

// The same night the account reached its limit at 00:46:09 (6m10s into the
// records): every request was refused from 00:46:15 on.
func TestARealOutageIsSeenWithinSecondsAndEndsOnAnAnswerInTheMiddleOfATurn(t *testing.T) {
	refusals := 6*time.Minute + 10*time.Second
	changes := replay(t, "provider-answers-0101-night")
	if len(changes) == 0 || !changes[len(changes)-1].down || changes[len(changes)-1].at < refusals || changes[len(changes)-1].at > refusals+15*time.Second {
		t.Fatalf("the outage that began 6m10s in was seen at %+v", changes)
	}
	// Then one Session's request is answered with a tool call.
	back := time.Date(2027, 1, 1, 0, 12, 30, 0, time.UTC)
	changes = replay(t, "provider-answers-0101-night", answerRecord{at: back, session: "0", kind: "answer"})
	last := changes[len(changes)-1]
	if last.down || last.at > 12*time.Minute+30*time.Second+answersEvery+time.Second {
		t.Fatalf("an answer in the middle of a turn did not end the outage at once: %+v", changes)
	}
}

// A daemon that starts anew finds two Sessions sitting on refusals of the last
// half hour, and others answered since.
func TestARestartDoesNotMakeAnOutageOfRefusalsThatWereAnsweredSince(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 54, 43, 0, time.UTC)
	r := &answerReplay{now: now, records: []answerRecord{
		{now.Add(-4 * time.Minute), "a", "refused"}, {now.Add(-3 * time.Minute), "b", "refused"}, {now.Add(-10 * time.Second), "c", "answer"},
	}}
	w := New(0)
	w.SetProviderActivityProbe(r)
	w.availability().now = func() time.Time { return now }
	sessions := []preparedPollWorker{}
	for _, id := range []string{"a", "b", "c"} {
		sessions = append(sessions, preparedPollWorker{id: id, workerSnap: classifier.Worker{ID: id, Command: "claude"}})
	}
	w.noteProviderAnswers(sessions)
	for _, session := range sessions {
		w.noteProviderObservation("claude", r.ObserveProviderActivity(session.workerSnap, now))
	}
	if outage, down := w.ProviderOutage("claude"); down {
		t.Fatalf("outage after a restart: %+v", outage)
	}
}
