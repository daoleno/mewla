package applog

import (
	"context"
	"log/slog"
	"sync"
)

// Changes logs a state once per change instead of once per tick: a probe that
// fails the same way every ten seconds is one line, not a stream. The zero
// value is ready.
type Changes struct {
	mu   sync.Mutex
	last map[string]string
}

// Changed reports whether state differs from the one last seen for scope, and
// remembers it. Ids inside the state are ignored ("rw-1a2b..." and "rw-9f8e..."
// are the same state), so a failure that lists different Sessions each time
// but is the same problem is not announced again.
func (c *Changes) Changed(scope, state string) bool {
	state = idLike.ReplaceAllString(state, "·")
	c.mu.Lock()
	defer c.mu.Unlock()
	if previous, ok := c.last[scope]; ok && previous == state {
		return false
	}
	if c.last == nil {
		c.last = map[string]string{}
	}
	c.last[scope] = state
	return true
}

// Cleared forgets scope and reports whether it had a state: the moment to log
// that the problem is over.
func (c *Changes) Cleared(scope string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, had := c.last[scope]
	delete(c.last, scope)
	return had
}

// Err logs err at level through l when it differs from scope's last failure,
// and says whether it did. A nil err logs nothing; call Cleared when the
// scope succeeds.
func (c *Changes) Err(l *slog.Logger, level slog.Level, scope, msg string, err error, attrs ...any) bool {
	if err == nil {
		return false
	}
	if !c.Changed(scope, ErrorText(err)) {
		return false
	}
	l.Log(context.Background(), level, msg, append([]any{Err(err)}, attrs...)...)
	return true
}

// Fatal logs at error level and exits with status 1, the way log.Fatalf did.
func Fatal(component, msg string, err error) {
	Component(component).Error(msg, Err(err))
	Flush()
	exit(1)
}
