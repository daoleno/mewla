package lifecycle

import (
	"database/sql"
	"time"
)

// Which sources a Work has seen is asked only by a command on it. A Work that
// ended gets hardly any, and its sources were most of what the engine kept in
// memory (12-31: 304 thousand of 372 thousand ids), so they stay in the log's
// index until a command comes. A command that ran without them could write
// nothing twice: the index is unique, so its commit would fail.

// sourcesKept is how long an ended Work's sources stay after a command on it.
const sourcesKept = time.Hour

// needSourcesLocked reads an ended Work's sources back before a command on it.
func (e *Engine) needSourcesLocked(st *State) error {
	if e.sourcesAway[st.ID] {
		seen, err := sourcesOf(e.db, st.ID)
		if err != nil {
			return err
		}
		st.SeenSources = seen
		delete(e.sourcesAway, st.ID)
	}
	e.sourcesUsed[st.ID] = e.nowUTC()
	return nil
}

// putSourcesAway lets go of the sources of Works that ended and had no
// command for a while.
func (e *Engine) putSourcesAway(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, used := range e.sourcesUsed {
		if st := e.works[id]; now.Sub(used) >= sourcesKept && terminal(st) {
			st.SeenSources = nil
			e.sourcesAway[id] = true
			delete(e.sourcesUsed, id)
		}
	}
}

// sourcesOf reads one Work's sources from the log's index.
func sourcesOf(db *sql.DB, id WorkID) (map[string]bool, error) {
	rows, err := db.Query(`SELECT source_id FROM lc_event WHERE work_id = ? AND source_id <> ''`, string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			return nil, err
		}
		seen[source] = true
	}
	return seen, rows.Err()
}
