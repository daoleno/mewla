package brain

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// The closure and kind judges have nobody waiting on them, so their wait after
// failed calls doubles past the progress judge's day, up to a week: about
// fourteen calls in a month of failures. What the person does ends the wait, so
// its long end is only reached with nobody there.
const idleRetryMax = 7 * 24 * time.Hour

// Judges whose failed calls are kept, by the name of their file.
const (
	closureJudge = "closure"
	kindsJudge   = "kind"
)

// judgeRetry is one judge's failed model calls in a row. It is kept in the
// state directory: the daemon starts often, and a wait held only in memory
// would never grow.
type judgeRetry struct {
	Failures int       `json:"failures"`
	At       time.Time `json:"at"` // the newest failed call
	// Works are the closure judge's failures of each Work (failureKey).
	Works judgeFailures `json:"works,omitempty"`
}

func (r judgeRetry) wait() time.Duration { return retryWait(r.Failures, idleRetryMax) }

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
