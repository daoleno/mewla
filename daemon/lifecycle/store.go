package lifecycle

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/daoleno/mewla/daemon/sqlitedb"
)

// The durable model is two tables and one counter.
//
//	lc_work   one row per Work: the reduced State as JSON, minus the internal
//	          source-dedupe index (see below).
//	lc_event  the append-only Event log, one row per Event, keyed by Seq.
//	lc_meta   next_seq, the next Event Seq to allocate.
//
// A command commits its new Events, the Work row they reduce into and
// next_seq in one transaction, so a crash leaves either the old Work or the
// new one, never a Work whose log disagrees. The log is never rewritten or
// compacted; indexed lookups keep reads independent of its length.
//
// State.SeenSources is exactly the set of SourceIDs of a Work's Events. The
// unique index on (work_id, source_id) is that set's durable form: it makes
// exactly-once source admission a database constraint, and the in-memory index
// is rebuilt from it instead of storing it a second time in the row: at Open
// for a Work that is open, when a command needs it for one that ended
// (sources.go).
const schemaComponent = "lifecycle"

var schemaSteps = []string{`
CREATE TABLE lc_work (
	id    TEXT PRIMARY KEY,
	state TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE lc_event (
	seq        INTEGER PRIMARY KEY,
	work_id    TEXT NOT NULL,
	kind       TEXT NOT NULL,
	turn_token TEXT NOT NULL DEFAULT '',
	source_id  TEXT NOT NULL DEFAULT '',
	body       TEXT NOT NULL
);
CREATE INDEX lc_event_work_kind ON lc_event(work_id, kind, turn_token);
CREATE UNIQUE INDEX lc_event_source ON lc_event(work_id, source_id) WHERE source_id <> '';
CREATE TABLE lc_meta (
	key   TEXT PRIMARY KEY,
	value INTEGER NOT NULL
) WITHOUT ROWID;
INSERT INTO lc_meta(key, value) VALUES('next_seq', 1);
`}

const metaNextSeq = "next_seq"

// orphanEvents finds a Work the log has sources for and no row. It steps from
// one Work to the next in the source index; a DISTINCT reads the whole log.
const orphanEvents = `
WITH RECURSIVE logged(id) AS (
	SELECT MIN(work_id) FROM lc_event INDEXED BY lc_event_source WHERE source_id <> ''
	UNION ALL
	SELECT (SELECT MIN(work_id) FROM lc_event INDEXED BY lc_event_source WHERE source_id <> '' AND work_id > logged.id)
	FROM logged WHERE logged.id IS NOT NULL
)
SELECT id FROM logged WHERE id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM lc_work WHERE lc_work.id = logged.id) LIMIT 1`

// loadWorks reads every Work row, restores each open Work's source index from
// the log and checks the invariants a reader relies on.
func loadWorks(db *sql.DB) (map[WorkID]*State, uint64, error) {
	works := map[WorkID]*State{}
	rows, err := db.Query(`SELECT id, state FROM lc_work`)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		st := &State{}
		if err := json.Unmarshal([]byte(raw), st); err != nil {
			_ = rows.Close()
			return nil, 0, fmt.Errorf("decode lifecycle Work %q: %w", id, err)
		}
		if st.ID != WorkID(id) {
			_ = rows.Close()
			return nil, 0, fmt.Errorf("lifecycle: Work row %q has mismatched identity", id)
		}
		works[st.ID] = st
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for _, st := range works {
		if terminal(st) {
			continue // sources.go
		}
		if st.SeenSources, err = sourcesOf(db, st.ID); err != nil {
			return nil, 0, err
		}
	}
	var orphan string
	switch err := db.QueryRow(orphanEvents).Scan(&orphan); {
	case err == nil:
		return nil, 0, fmt.Errorf("lifecycle: Event for unknown Work %q", orphan)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, 0, err
	}
	var nextSeq, maxSeq uint64
	if err := db.QueryRow(`SELECT value FROM lc_meta WHERE key = ?`, metaNextSeq).Scan(&nextSeq); err != nil {
		return nil, 0, err
	}
	if err := db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM lc_event`).Scan(&maxSeq); err != nil {
		return nil, 0, err
	}
	if err := validateWorks(works, nextSeq, maxSeq); err != nil {
		return nil, 0, err
	}
	return works, nextSeq, nil
}

func validateWorks(works map[WorkID]*State, nextSeq, maxSeq uint64) error {
	if nextSeq <= maxSeq {
		return fmt.Errorf("lifecycle: next event sequence is stale")
	}
	for id, work := range works {
		if work == nil || work.ID != id {
			return fmt.Errorf("lifecycle: Work row %q has mismatched identity", id)
		}
		if work.Status.Terminal() && work.Wake != nil {
			return fmt.Errorf("lifecycle: terminal Work %q retains a wake", id)
		}
		if work.Attempt != nil && (work.Attempt.SessionID == "" || work.Attempt.TurnToken == "" || work.Attempt.Generation == 0) {
			return fmt.Errorf("lifecycle: Work %q has incomplete active Attempt identity", id)
		}
		prepared := 0
		acceptedSequences := make(map[uint64]bool)
		for token, admission := range work.Admissions {
			if admission == nil || token == "" || token != admission.TurnToken || admission.SessionID == "" || admission.AttemptedAt.IsZero() {
				return fmt.Errorf("lifecycle: Work %q has incomplete Attempt admission", id)
			}
			// Ambiguous outcomes remain evidence across model-directed retries.
			// Only a prepared transaction still owns submission serialization.
			if admission.Status == AdmissionPrepared {
				prepared++
			}
			if admission.Status == AdmissionAccepted {
				if admission.AcceptedSeq == 0 || admission.AcceptedSeq >= nextSeq || acceptedSequences[admission.AcceptedSeq] {
					return fmt.Errorf("lifecycle: Work %q has invalid admission acceptance sequence", id)
				}
				acceptedSequences[admission.AcceptedSeq] = true
			}
		}
		if prepared > 1 {
			return fmt.Errorf("lifecycle: Work %q has multiple prepared admissions", id)
		}
	}
	return nil
}

// commit makes one command durable: its new Events, the Work they reduce
// into and the advanced sequence counter.
func commit(db *sql.DB, states []*State, events []Event, nextSeq uint64) error {
	rows := make([][]byte, len(states))
	for i, next := range states {
		row, err := json.Marshal(next.cloneView())
		if err != nil {
			return err
		}
		rows[i] = row
	}
	return sqlitedb.Tx(db, func(tx *sql.Tx) error {
		for _, event := range events {
			body, err := json.Marshal(event)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(
				`INSERT INTO lc_event(seq, work_id, kind, turn_token, source_id, body) VALUES(?,?,?,?,?,?)`,
				event.Seq, string(event.WorkID), string(event.Kind), string(event.TurnToken), event.SourceID, string(body),
			); err != nil {
				return err
			}
		}
		for i, next := range states {
			if _, err := tx.Exec(
				`INSERT INTO lc_work(id, state) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET state = excluded.state`,
				string(next.ID), string(rows[i]),
			); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE lc_meta SET value = ? WHERE key = ?`, nextSeq, metaNextSeq)
		return err
	})
}

// eventsOf reads one Work's Events of one kind, oldest first, optionally
// narrowed to one turn token.
func eventsOf(db *sql.DB, id WorkID, kind Kind, token TurnToken) ([]Event, error) {
	query := `SELECT body FROM lc_event WHERE work_id = ? AND kind = ?`
	args := []any{string(id), string(kind)}
	if token != "" {
		query += ` AND turn_token = ?`
		args = append(args, string(token))
	}
	rows, err := db.Query(query+` ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var event Event
		if err := json.Unmarshal([]byte(body), &event); err != nil {
			return nil, fmt.Errorf("decode lifecycle Event: %w", err)
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
