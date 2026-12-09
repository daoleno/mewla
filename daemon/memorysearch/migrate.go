package memorysearch

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// migrateSuffix names the file Migrate builds next to the index.
const migrateSuffix = ".next"

// migrateBuilt runs between the build and the swap (a test's hook).
var migrateBuilt = func() {}

// Migrate brings an index of previousSchemaVersion in stateDir to this
// schema without a stall: it builds the new index in a file of its own from
// the old one's rows (no re-read of the chat), while the old one keeps
// answering every Use, then swaps it in. Rows the chat gains meanwhile are
// indexed by the old file and, from the copied cursors, again by the new one
// on its first refresh. It reports whether it migrated; any other index is
// left alone (Use rebuilds an older one). A Migrate cut short leaves the old
// index answering and runs again from the start.
func Migrate(ctx context.Context, stateDir string) (bool, error) {
	path := filepath.Join(stateDir, IndexName)
	if version, err := fileVersion(path); err != nil || version != previousSchemaVersion {
		return false, err
	}
	next := path + migrateSuffix
	if err := removeIndexFiles(next); err != nil {
		return false, err
	}
	if err := buildFromPrevious(ctx, next, path); err != nil {
		_ = removeIndexFiles(next)
		return false, err
	}
	migrateBuilt()
	useMu.Lock()
	defer useMu.Unlock()
	// Nothing in this process has the index open while useMu is held. The old
	// file's -wal and -shm go first (the new file must never read them), then
	// the new file replaces the old one in one rename.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return false, err
		}
	}
	if err := os.Rename(next, path); err != nil {
		return false, err
	}
	// The new file's own -wal is empty (checkpointed before it moved).
	_ = removeIndexFiles(next)
	return true, nil
}

// buildFromPrevious writes a complete index at next from the index at old.
func buildFromPrevious(ctx context.Context, next, old string) error {
	nx, err := Open(next)
	if err != nil {
		return err
	}
	defer nx.Close()
	conn, err := nx.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, old); err != nil {
		return err
	}
	// One transaction: the rows and the cursors are one snapshot of the old
	// index, however it is written to meanwhile. Deferred, not IMMEDIATE: that
	// would lock the old index against the refreshes that keep it answering.
	if _, err := conn.ExecContext(ctx, `BEGIN`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO msg(seq, id, at, who, work_id, body, dedupe, backfilled, conv, shown)
		 SELECT seq, id, at, who, work_id, body, dedupe, backfilled, conv, CASE WHEN who IN (?, ?) THEN '' ELSE body END
		 FROM old.msg ORDER BY seq`, WhoBrain, WhoWork); err != nil {
		return fmt.Errorf("copy messages: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO cursors(source, seq) SELECT source, seq FROM old.cursors`); err != nil {
		return fmt.Errorf("copy cursors: %w", err)
	}
	if err := fillShown(ctx, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO msg_fts(msg_fts) VALUES('rebuild')`); err != nil {
		return fmt.Errorf("index text: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true
	if _, err := conn.ExecContext(ctx, `DETACH DATABASE old`); err != nil {
		return err
	}
	// The new file whole, without a -wal beside it, before it is moved.
	_, err = conn.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// fillShown renders Brain's and Work's rows as the app draws them.
func fillShown(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `SELECT seq, who, body FROM msg WHERE who IN (?, ?)`, WhoBrain, WhoWork)
	if err != nil {
		return err
	}
	type row struct {
		seq   int64
		shown string
	}
	var rendered []row
	for rows.Next() {
		var r row
		var who, body string
		if err := rows.Scan(&r.seq, &who, &body); err != nil {
			_ = rows.Close()
			return err
		}
		r.shown = strings.TrimSpace(Shown(who, body))
		rendered = append(rendered, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	update, err := conn.PrepareContext(ctx, `UPDATE msg SET shown = ? WHERE seq = ?`)
	if err != nil {
		return err
	}
	defer update.Close()
	for _, r := range rendered {
		if _, err := update.ExecContext(ctx, r.shown, r.seq); err != nil {
			return err
		}
	}
	return nil
}

// fileVersion is the schema of the index at path, 0 when there is none.
func fileVersion(path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var version int
	err = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	return version, err
}

func removeIndexFiles(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
