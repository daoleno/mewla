package brain

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// A background judge's wait after failed calls doubles up to a week: about
// fourteen calls in a month of failures. What the person does ends the wait,
// and the progress and acceptance judges ask about what is new sooner, so the
// long end of it is only reached with nothing happening.
const idleRetryMax = 7 * 24 * time.Hour

// newsRetryMax is the longest the progress and acceptance judges wait for
// something new: a Work that is moving, or a claim just made.
const newsRetryMax = time.Hour

// Judges whose failed calls are kept, by the name of their file.
const (
	closureJudge    = "closure"
	kindsJudge      = "kind"
	progressOfWorks = "progress"
	acceptanceReads = "acceptance"
)

// judgeRetry is one judge's failed model calls in a row. It is kept in the
// state directory: the daemon starts often, and a wait held only in memory
// would never grow.
type judgeRetry struct {
	Failures int       `json:"failures"`
	At       time.Time `json:"at"` // the newest failed call
	// Works are each Work's own failures (the closure judge keys them by
	// failureKey), or each claim's.
	Works judgeFailures `json:"works,omitempty"`
}

func (r judgeRetry) wait() time.Duration { return retryWait(r.Failures, idleRetryMax) }

// holds says the progress or acceptance judge must not ask about key yet.
// Two calls failing in a row are the route's doing, and every key waits on it;
// one is only its own. news is when something new last came to key: what came
// after a failure waits at most newsRetryMax for it.
func (r judgeRetry) holds(key string, news, now time.Time) bool {
	held := func(failures int, at time.Time) bool {
		longest := idleRetryMax
		if news.After(at) {
			longest = newsRetryMax
		}
		return now.Sub(at) < retryWait(failures, longest)
	}
	if r.Failures > 1 && held(r.Failures-1, r.At) {
		return true
	}
	own, failed := r.Works[key]
	return failed && held(own.Count, own.At)
}

// fail notes a failed call about key.
func (r *judgeRetry) fail(key string, now time.Time) {
	r.Failures, r.At = r.Failures+1, now
	r.Works = r.Works.note(key, now)
}

// succeed ends the route's wait and key's own, and says whether there was one.
// Another key's own failures stay.
func (r *judgeRetry) succeed(key string) bool {
	_, failed := r.Works[key]
	if !failed && r.Failures == 0 {
		return false
	}
	r.Failures = 0
	delete(r.Works, key)
	return true
}

// ease is the person doing something: every key is asked again, and a failing
// route ten minutes after its last failure. It says whether anything waited.
func (r *judgeRetry) ease() bool {
	if r.Failures == 0 && len(r.Works) == 0 {
		return false
	}
	r.Failures, r.Works = min(r.Failures, 2), nil
	return true
}

func (s *Store) judgeRetryPath(judge string) string {
	return filepath.Join(s.statePath(), judge+"_judge_retry.json")
}

// loadJudgeRetry reads what saveJudgeRetry kept; a file that cannot be read
// only costs one early call.
func (s *Store) loadJudgeRetry(judge string) judgeRetry {
	var retry judgeRetry
	raw, err := os.ReadFile(s.judgeRetryPath(judge))
	if err == nil {
		err = json.Unmarshal(raw, &retry)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("could not read a judge's failed calls", "judge", judge, applog.Err(err))
		return judgeRetry{}
	}
	return retry
}

// saveJudgeRetry keeps retry, without the Works that failed too long ago to
// still be waiting.
func (s *Store) saveJudgeRetry(judge string, retry judgeRetry) {
	for key, failure := range retry.Works {
		if retry.At.Sub(failure.At) > 2*idleRetryMax {
			delete(retry.Works, key)
		}
	}
	var err error
	if retry.Failures == 0 && len(retry.Works) == 0 {
		if err = os.Remove(s.judgeRetryPath(judge)); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		err = writeJSONFile(s.judgeRetryPath(judge), retry)
	}
	if err != nil {
		logger.Warn("could not keep a judge's failed calls", "judge", judge, applog.Err(err))
	}
}
