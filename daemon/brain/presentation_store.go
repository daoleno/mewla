package brain

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"unsafe"

	"github.com/daoleno/mewla/daemon/sqlitedb"
)

// Brain's durable state beyond the lifecycle engine lives in one SQLite
// database, state/brain.db, next to the lifecycle tables:
//
//	pres_work       one row per Work projection (presentation of lifecycle state)
//	pres_event      one row per Work Event, indexed by work_id
//	pres_turn       one row per provider Turn, keyed (session_id, turn_id)
//	pres_admission  one row per Brain input admission, keyed (request_id, thread_id)
//	pres_meta       the host foreground Turn, next_event_sequence and the
//	                commit generation
//	timeline        the Brain chat and Work-card ledger, ordered by seq
//	timeline_archive  chat rows that earlier repairs removed from the live
//	                timeline, kept only so memory search can still find them
//	migration       one row, present only when the database was built from
//	                the pre-SQLite files: where they went and what was checked
//	                (created by the migration, see legacy_import.go)
//
// Every row is the JSON of the same struct the code already used, so no
// reader or writer changed shape. A commit rewrites only the rows that
// differ from the last committed image, in one transaction; nothing is ever
// rewritten as a whole file. The committed image stays resident, so a read is
// a memory copy, not a decode; only the events and Turns of Works long closed
// stay on disk (resting.go).
const brainSchemaComponent = "brain"

var brainSchemaSteps = []string{`
CREATE TABLE pres_work (
	id   TEXT PRIMARY KEY,
	body TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE pres_event (
	id      TEXT PRIMARY KEY,
	work_id TEXT NOT NULL,
	body    TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX pres_event_work ON pres_event(work_id);
CREATE TABLE pres_turn (
	session_id TEXT NOT NULL,
	turn_id    TEXT NOT NULL,
	body       TEXT NOT NULL,
	PRIMARY KEY (session_id, turn_id)
) WITHOUT ROWID;
CREATE TABLE pres_admission (
	request_id TEXT NOT NULL,
	thread_id  TEXT NOT NULL,
	body       TEXT NOT NULL,
	PRIMARY KEY (request_id, thread_id)
) WITHOUT ROWID;
CREATE TABLE pres_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;
INSERT INTO pres_meta(key, value) VALUES ('generation', '0'), ('next_event_sequence', '0'), ('host_foreground_turn', '');
CREATE TABLE timeline (
	seq       INTEGER PRIMARY KEY AUTOINCREMENT,
	id        TEXT NOT NULL UNIQUE,
	thread_id TEXT NOT NULL,
	body      TEXT NOT NULL
);
CREATE INDEX timeline_thread ON timeline(thread_id, seq);
CREATE TABLE timeline_archive (
	seq    INTEGER PRIMARY KEY AUTOINCREMENT,
	origin TEXT NOT NULL,
	id     TEXT NOT NULL,
	body   TEXT NOT NULL,
	UNIQUE (origin, id)
);
`}

const (
	metaGeneration   = "generation"
	metaNextEventSeq = "next_event_sequence"
	metaForegound    = "host_foreground_turn"
)

// errConcurrentWriter reports that another process committed to the database
// since this Store last read it. The daemon is the sole owner of a Brain
// state directory, so this means a second process opened the same one; the
// Store refuses to overwrite what it never saw.
var errConcurrentWriter = errors.New("brain: database was changed by another process")

// openBrainDatabase opens state/brain.db and brings the Brain tables to the
// current schema. The lifecycle engine adds its own tables to the same file.
// stateDatabaseName is Brain's database in its state directory.
const stateDatabaseName = "brain.db"

func openBrainDatabase(path string) (*sql.DB, error) {
	db, err := sqlitedb.Open(path)
	if err != nil {
		return nil, err
	}
	if err := sqlitedb.Migrate(db, brainSchemaComponent, brainSchemaSteps); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// readPresentationImage loads the committed presentation image and its
// generation. The image is validated exactly as every commit validates it.
func readPresentationImage(db *sql.DB) (presentationDatabase, int64, error) {
	return readPresentationRows(db, func(_ []Work, database *presentationDatabase) (err error) {
		if database.BrainWorkEvents, err = decodeRows[WorkEvent](db, `SELECT body FROM pres_event`); err != nil {
			return fmt.Errorf("read Brain Work events: %w", err)
		}
		if database.BrainTurns, err = decodeRows[TurnRecord](db, `SELECT body FROM pres_turn`); err != nil {
			return fmt.Errorf("read Brain turns: %w", err)
		}
		return nil
	})
}

// readPresentationRows reads the image, its events and Turns by history.
func readPresentationRows(db *sql.DB, history func(works []Work, database *presentationDatabase) error) (presentationDatabase, int64, error) {
	database := presentationDatabase{SchemaVersion: presentationSchemaVersion}
	records, err := decodeRows[workRecord](db, `SELECT body FROM pres_work`)
	if err != nil {
		return presentationDatabase{}, 0, fmt.Errorf("read Brain Work: %w", err)
	}
	database.BrainWork = worksFromRecords(records)
	if err := history(database.BrainWork, &database); err != nil {
		return presentationDatabase{}, 0, err
	}
	if database.BrainInputAdmissions, err = decodeRows[BrainInputAdmission](db, `SELECT body FROM pres_admission`); err != nil {
		return presentationDatabase{}, 0, fmt.Errorf("read Brain input admissions: %w", err)
	}
	meta := map[string]string{}
	if err := scanPairs(db, `SELECT key, value FROM pres_meta`, func(key, value string) { meta[key] = value }); err != nil {
		return presentationDatabase{}, 0, err
	}
	next, err := strconv.ParseUint(meta[metaNextEventSeq], 10, 64)
	if err != nil {
		return presentationDatabase{}, 0, fmt.Errorf("read next_event_sequence: %w", err)
	}
	database.NextEventSequence = next
	if raw := meta[metaForegound]; raw != "" {
		var foreground HostForegroundTurn
		if err := json.Unmarshal([]byte(raw), &foreground); err != nil {
			return presentationDatabase{}, 0, fmt.Errorf("read host foreground turn: %w", err)
		}
		database.HostForegroundTurn = &foreground
	}
	generation, err := strconv.ParseInt(meta[metaGeneration], 10, 64)
	if err != nil {
		return presentationDatabase{}, 0, fmt.Errorf("read generation: %w", err)
	}
	sortPresentation(&database)
	if err := validatePresentationDatabase(database); err != nil {
		return presentationDatabase{}, 0, fmt.Errorf("validate Brain presentation database: %w", err)
	}
	return database, generation, nil
}

// decodeRows decodes the JSON body column of query's rows into a T each, in
// row order. Each batch of rows is decoded on every core while the next batch
// is read: a start of a long-lived Brain decodes hundreds of MB of rows, and
// decoding, not reading, is most of it.
func decodeRows[T any](db *sql.DB, query string) ([]T, error) {
	return decodeRowsWith(db, query, decodeRow[T])
}

func decodeRowsWith[T any](db *sql.DB, query string, decodeOne func([]byte) (T, error)) ([]T, error) {
	const batch = 2048
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		decoded [][]T
		failure error
	)
	decode := func(bodies [][]byte) {
		out := make([]T, len(bodies))
		decoded = append(decoded, out)
		workers := min(runtime.GOMAXPROCS(0), (len(bodies)+63)/64)
		for worker := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for index := worker; index < len(bodies); index += workers {
					var err error
					if out[index], err = decodeOne(bodies[index]); err != nil {
						mu.Lock()
						failure = errors.Join(failure, err)
						mu.Unlock()
						return
					}
				}
			}()
		}
	}
	bodies := make([][]byte, 0, batch)
	err := scanBodies(db, query, func(body []byte) error {
		bodies = append(bodies, body)
		if len(bodies) == batch {
			decode(bodies)
			bodies = make([][]byte, 0, batch)
		}
		return nil
	})
	decode(bodies)
	wg.Wait()
	if err = errors.Join(err, failure); err != nil {
		return nil, err
	}
	total := 0
	for _, part := range decoded {
		total += len(part)
	}
	out := make([]T, 0, total)
	for _, part := range decoded {
		out = append(out, part...)
	}
	return out, nil
}

func scanBodies(db *sql.DB, query string, each func(body []byte) error, args ...any) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return err
		}
		if err := each([]byte(body)); err != nil {
			return err
		}
	}
	return rows.Err()
}

func scanPairs(db *sql.DB, query string, each func(key, value string)) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return err
		}
		each(key, value)
	}
	return rows.Err()
}

// sortPresentation puts each collection in the order readers rely on.
func sortPresentation(database *presentationDatabase) {
	sort.Slice(database.BrainWork, func(left, right int) bool {
		if database.BrainWork[left].CreatedAt.Equal(database.BrainWork[right].CreatedAt) {
			return database.BrainWork[left].ID < database.BrainWork[right].ID
		}
		return database.BrainWork[left].CreatedAt.Before(database.BrainWork[right].CreatedAt)
	})
	sort.Slice(database.BrainInputAdmissions, func(left, right int) bool {
		if database.BrainInputAdmissions[left].CreatedAt.Equal(database.BrainInputAdmissions[right].CreatedAt) {
			if database.BrainInputAdmissions[left].RequestID == database.BrainInputAdmissions[right].RequestID {
				return database.BrainInputAdmissions[left].ThreadID < database.BrainInputAdmissions[right].ThreadID
			}
			return database.BrainInputAdmissions[left].RequestID < database.BrainInputAdmissions[right].RequestID
		}
		return database.BrainInputAdmissions[left].CreatedAt.Before(database.BrainInputAdmissions[right].CreatedAt)
	})
	sortWorkEvents(database.BrainWorkEvents)
	sortTurns(database.BrainTurns)
}

// commitPresentation writes the difference between two images in one
// transaction and advances the generation. It fails, writing nothing, when the
// generation on disk is not the one prev was read at. It returns the committed
// image as the next start will read it: every row that was written is the
// decode of what was stored, so the resident image never differs from the
// durable one in representation (nil against empty, omitted fields).
func commitPresentation(db *sql.DB, generation int64, prev, next presentationDatabase) (presentationDatabase, error) {
	committed := next
	if next.HostForegroundTurn != nil {
		foreground := *next.HostForegroundTurn
		committed.HostForegroundTurn = &foreground
	}
	err := sqlitedb.Tx(db, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`UPDATE pres_meta SET value = ? WHERE key = ? AND value = ?`,
			strconv.FormatInt(generation+1, 10), metaGeneration, strconv.FormatInt(generation, 10),
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return errConcurrentWriter
		}
		// A row of a Work that rests was changed by a writer that has not read
		// the rest of it.
		awake := func(workID string) error {
			if next.resting.of(workID) != nil {
				return fmt.Errorf("%w: %s", errWorkResting, workID)
			}
			return nil
		}
		if committed.BrainWork, err = diffTable(tx, prev.BrainWork, next.BrainWork,
			func(item Work) string { return item.ID },
			func(body []byte) (Work, error) {
				var record workRecord
				if err := json.Unmarshal(body, &record); err != nil {
					return Work{}, err
				}
				return worksFromRecords([]workRecord{record})[0], nil
			},
			func(item Work) error { return awake(item.ID) },
			`INSERT INTO pres_work(id, body) VALUES(?, ?)`, ` ON CONFLICT(id) DO UPDATE SET body = excluded.body`,
			func(item Work, body string) []any { return []any{item.ID, body} },
			`DELETE FROM pres_work WHERE id = ?`,
			func(key string) []any { return []any{key} },
		); err != nil {
			return fmt.Errorf("write Brain Work: %w", err)
		}
		if committed.BrainWorkEvents, err = diffTable(tx, prev.BrainWorkEvents, next.BrainWorkEvents,
			func(event WorkEvent) string { return event.ID },
			decodeRow[WorkEvent],
			func(event WorkEvent) error { return awake(event.WorkID) },
			`INSERT INTO pres_event(id, work_id, body) VALUES(?, ?, ?)`, ` ON CONFLICT(id) DO UPDATE SET work_id = excluded.work_id, body = excluded.body`,
			func(event WorkEvent, body string) []any { return []any{event.ID, event.WorkID, body} },
			"", nil,
		); err != nil {
			return fmt.Errorf("write Brain Work events: %w", err)
		}
		if committed.BrainTurns, err = diffTable(tx, prev.BrainTurns, next.BrainTurns,
			func(turn TurnRecord) string { return turnRecordKey(turn.SessionID, turn.TurnID) },
			decodeRow[TurnRecord],
			func(turn TurnRecord) error { return awake(turn.WorkID) },
			`INSERT INTO pres_turn(session_id, turn_id, body) VALUES(?, ?, ?)`, ` ON CONFLICT(session_id, turn_id) DO UPDATE SET body = excluded.body`,
			func(turn TurnRecord, body string) []any { return []any{turn.SessionID, turn.TurnID, body} },
			"", nil,
		); err != nil {
			return fmt.Errorf("write Brain turns: %w", err)
		}
		if committed.BrainInputAdmissions, err = diffTable(tx, prev.BrainInputAdmissions, next.BrainInputAdmissions,
			func(admission BrainInputAdmission) string { return admission.RequestID + "\x00" + admission.ThreadID },
			decodeRow[BrainInputAdmission],
			func(BrainInputAdmission) error { return nil },
			`INSERT INTO pres_admission(request_id, thread_id, body) VALUES(?, ?, ?)`, ` ON CONFLICT(request_id, thread_id) DO UPDATE SET body = excluded.body`,
			func(admission BrainInputAdmission, body string) []any {
				return []any{admission.RequestID, admission.ThreadID, body}
			},
			`DELETE FROM pres_admission WHERE request_id = ? AND thread_id = ?`,
			func(key string) []any { request, thread := splitTurnRecordKey(key); return []any{request, thread} },
		); err != nil {
			return fmt.Errorf("write Brain input admissions: %w", err)
		}
		if prev.NextEventSequence != next.NextEventSequence {
			if _, err := tx.Exec(`UPDATE pres_meta SET value = ? WHERE key = ?`,
				strconv.FormatUint(next.NextEventSequence, 10), metaNextEventSeq); err != nil {
				return err
			}
		}
		if !reflect.DeepEqual(prev.HostForegroundTurn, next.HostForegroundTurn) {
			value := ""
			if next.HostForegroundTurn != nil {
				raw, err := json.Marshal(next.HostForegroundTurn)
				if err != nil {
					return err
				}
				value = string(raw)
				var stored HostForegroundTurn
				if err := json.Unmarshal(raw, &stored); err != nil {
					return err
				}
				committed.HostForegroundTurn = &stored
			}
			if _, err := tx.Exec(`UPDATE pres_meta SET value = ? WHERE key = ?`, value, metaForegound); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return presentationDatabase{}, err
	}
	return committed, nil
}

func decodeRow[T any](body []byte) (T, error) {
	var row T
	err := json.Unmarshal(body, &row)
	return row, err
}

// splitTurnRecordKey undoes a "<first>\x00<second>" key.
func splitTurnRecordKey(key string) (string, string) {
	for index := 0; index < len(key); index++ {
		if key[index] == 0 {
			return key[:index], key[index+1:]
		}
	}
	return key, ""
}

// diffTable writes the rows of next that are new or changed against prev,
// deletes the rows prev has that next lacks, and returns the table as now
// committed. A row prev lacks is only ever inserted: one the database holds
// all the same is not written over but fails the commit. may refuses a row, and
// a table without a remove statement has every row for good. Rows are compared as values, so an untouched row costs no write.
// Each written row is the decode of the JSON that was stored.
//
// A write touches a few rows of tables that hold the whole history, so what
// did not change costs nothing here either: an unchanged table is prev itself
// (a committed image is never changed in place), and only the span between the
// first and the last row that differ is looked at by key.
func diffTable[T any](
	tx *sql.Tx, prev, next []T,
	key func(T) string,
	decode func([]byte) (T, error),
	may func(T) error,
	insert, orUpdate string, writeArgs func(T, string) []any,
	remove string, removeArgs func(string) []any,
) ([]T, error) {
	from, prevEnd, nextEnd := 0, len(prev), len(next)
	for from < prevEnd && from < nextEnd && sameBytes(&prev[from], &next[from]) {
		from++
	}
	for prevEnd > from && nextEnd > from && sameBytes(&prev[prevEnd-1], &next[nextEnd-1]) {
		prevEnd--
		nextEnd--
	}
	if from == prevEnd && from == nextEnd {
		if prev == nil {
			return next, nil
		}
		return prev, nil
	}
	old := make(map[string]*T, prevEnd-from)
	for index := from; index < prevEnd; index++ {
		old[key(prev[index])] = &prev[index]
	}
	// The writer keeps next, so a changed table is committed as a copy of it.
	var committed []T
	changed := func() {
		if committed == nil {
			committed = append(make([]T, 0, len(next)), next...)
		}
	}
	if len(prev) != len(next) {
		changed()
	}
	for index := from; index < nextEnd; index++ {
		row := next[index]
		k := key(row)
		write := insert
		if before, ok := old[k]; ok {
			write += orUpdate
			delete(old, k)
			if sameBytes(before, &next[index]) || reflect.DeepEqual(*before, row) {
				if index >= len(prev) || before != &prev[index] {
					changed()
				}
				continue
			}
		}
		if err := may(row); err != nil {
			return nil, err
		}
		body, err := json.Marshal(row)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(write, writeArgs(row, string(body))...); err != nil {
			return nil, err
		}
		stored, err := decode(body)
		if err != nil {
			return nil, err
		}
		changed()
		committed[index] = stored
	}
	for k := range old {
		if remove == "" {
			return nil, fmt.Errorf("row %q is gone from the image", k)
		}
		if _, err := tx.Exec(remove, removeArgs(k)...); err != nil {
			return nil, err
		}
	}
	if committed == nil {
		return prev, nil
	}
	return committed, nil
}

// sameTable: the two committed tables are one and the same slice.
func sameTable[T any](a, b []T) bool {
	return len(a) == len(b) && unsafe.SliceData(a) == unsafe.SliceData(b)
}

// sameBytes: the two rows are the same bytes, pointers and slice headers
// included. A write's copy shares its rows' pointees with the committed image
// and never writes through them (loadPresentationLocked), so a row with the
// same bytes is an untouched row; any other row is compared by value.
func sameBytes[T any](a, b *T) bool {
	size := unsafe.Sizeof(*a)
	return unsafe.String((*byte)(unsafe.Pointer(a)), size) == unsafe.String((*byte)(unsafe.Pointer(b)), size)
}
