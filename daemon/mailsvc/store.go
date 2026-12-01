package mailsvc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS mailboxes (
	address TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	machine_id TEXT NOT NULL,
	created_ms INTEGER NOT NULL,
	expires_ms INTEGER NOT NULL,
	released_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS mailboxes_machine ON mailboxes(machine_id, released_ms);
CREATE INDEX IF NOT EXISTS mailboxes_account ON mailboxes(account_id, released_ms);
CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	address TEXT NOT NULL,
	account_id TEXT NOT NULL,
	machine_id TEXT NOT NULL,
	received_ms INTEGER NOT NULL,
	mail_from TEXT NOT NULL,
	size INTEGER NOT NULL,
	raw BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_machine ON messages(machine_id, received_ms);
CREATE INDEX IF NOT EXISTS messages_received ON messages(received_ms);
CREATE TABLE IF NOT EXISTS standing_acks (
	message_id TEXT NOT NULL,
	machine_id TEXT NOT NULL,
	PRIMARY KEY (message_id, machine_id)
);
CREATE TABLE IF NOT EXISTS daily_counts (
	address TEXT NOT NULL,
	day INTEGER NOT NULL,
	count INTEGER NOT NULL,
	PRIMARY KEY (address, day)
);
`

var errNotFound = errors.New("not found")

// Store is the mail service's SQLite database: mailboxes (a released one stays
// as a tombstone so its address is never given out again) and messages that
// wait for their computer to fetch them.
type Store struct {
	db *sql.DB
}

// OpenStore opens (and creates) the database at path.
func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create mail database directory: %w", err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mail schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

type mailboxRow struct {
	Address    string
	AccountID  string
	MachineID  string
	CreatedMS  int64
	ExpiresMS  int64
	ReleasedMS int64
}

func (r mailboxRow) activeAt(nowMS int64) bool {
	return r.ReleasedMS == 0 && nowMS < r.ExpiresMS
}

// insertMailbox adds a mailbox unless the address was ever used.
func (s *Store) insertMailbox(ctx context.Context, row mailboxRow) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO mailboxes(address, account_id, machine_id, created_ms, expires_ms) VALUES(?,?,?,?,?) ON CONFLICT(address) DO NOTHING`,
		row.Address, row.AccountID, row.MachineID, row.CreatedMS, row.ExpiresMS)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) mailbox(ctx context.Context, address string) (mailboxRow, error) {
	var row mailboxRow
	err := s.db.QueryRowContext(ctx,
		`SELECT address, account_id, machine_id, created_ms, expires_ms, released_ms FROM mailboxes WHERE address = ?`, address).
		Scan(&row.Address, &row.AccountID, &row.MachineID, &row.CreatedMS, &row.ExpiresMS, &row.ReleasedMS)
	if errors.Is(err, sql.ErrNoRows) {
		return mailboxRow{}, errNotFound
	}
	return row, err
}

// OwnerOf says which account and computer an address belongs to; both are
// empty once the service has forgotten them (ForgetAfter a mailbox closes).
func (s *Store) OwnerOf(ctx context.Context, address string) (accountID, machineID string, err error) {
	row, err := s.mailbox(ctx, address)
	return row.AccountID, row.MachineID, err
}

// machineMailboxes lists a computer's mailboxes that are not released.
func (s *Store) machineMailboxes(ctx context.Context, machineID string) ([]mailboxRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT address, account_id, machine_id, created_ms, expires_ms, released_ms FROM mailboxes WHERE machine_id = ? AND released_ms = 0 ORDER BY created_ms`, machineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mailboxRow
	for rows.Next() {
		var row mailboxRow
		if err := rows.Scan(&row.Address, &row.AccountID, &row.MachineID, &row.CreatedMS, &row.ExpiresMS, &row.ReleasedMS); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) countActiveForAccount(ctx context.Context, accountID string, nowMS int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM mailboxes WHERE account_id = ? AND released_ms = 0 AND expires_ms > ?`, accountID, nowMS).Scan(&n)
	return n, err
}

func (s *Store) setExpiry(ctx context.Context, address, machineID string, expiresMS int64) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE mailboxes SET expires_ms = ? WHERE address = ? AND machine_id = ? AND released_ms = 0`, expiresMS, address, machineID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errNotFound
	}
	return nil
}

// release marks the mailbox released and drops its waiting messages.
func (s *Store) release(ctx context.Context, address, machineID string, nowMS int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx,
		`UPDATE mailboxes SET released_ms = ? WHERE address = ? AND machine_id = ? AND released_ms = 0`, nowMS, address, machineID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE address = ?`, address); err != nil {
		return err
	}
	return tx.Commit()
}

type messageRow struct {
	ID         string
	Address    string
	AccountID  string
	MachineID  string
	ReceivedMS int64
	MailFrom   string
	Size       int64
	Raw        []byte
}

// insertMessages stores one delivery (one row per mailbox) and counts it, in
// one transaction: the sender hears 250 only after this commits.
func (s *Store) insertMessages(ctx context.Context, rows []messageRow, day int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO messages(id, address, account_id, machine_id, received_ms, mail_from, size, raw) VALUES(?,?,?,?,?,?,?,?)`,
			row.ID, row.Address, row.AccountID, row.MachineID, row.ReceivedMS, row.MailFrom, row.Size, row.Raw); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO daily_counts(address, day, count) VALUES(?,?,1) ON CONFLICT(address, day) DO UPDATE SET count = count + 1`,
			row.Address, day); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) dailyCount(ctx context.Context, address string, day int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count FROM daily_counts WHERE address = ? AND day = ?`, address, day).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// pendingBytesForAccount sums the account's unfetched bytes: its computers'
// mail, or with standing true the standing addresses' mail (kept apart so a
// flood to postmaster@ never starves the account's ordinary mailboxes).
func (s *Store) pendingBytesForAccount(ctx context.Context, accountID string, standing bool) (int64, error) {
	var n sql.NullInt64
	clause := `machine_id != ''`
	if standing {
		clause = `machine_id = ''`
	}
	err := s.db.QueryRowContext(ctx, `SELECT SUM(size) FROM messages WHERE account_id = ? AND `+clause, accountID).Scan(&n)
	return n.Int64, err
}

// mineClause selects the messages a computer may fetch: its own, and, for the
// operator's account, the standing addresses' mail it has not acknowledged
// (that mail is one copy every computer of the account reads for itself).
func mineClause(machineID, accountID string, standing []string) (string, []any) {
	if len(standing) == 0 || accountID == "" {
		return `machine_id = ?`, []any{machineID}
	}
	args := []any{machineID, accountID}
	for _, address := range standing {
		args = append(args, address)
	}
	args = append(args, machineID)
	return `(machine_id = ? OR (machine_id = '' AND account_id = ? AND address IN (` +
		strings.TrimSuffix(strings.Repeat("?,", len(standing)), ",") +
		`) AND NOT EXISTS (SELECT 1 FROM standing_acks a WHERE a.message_id = messages.id AND a.machine_id = ?)))`, args
}

// pending returns a computer's waiting messages, oldest first, up to limit
// messages and about maxBytes (always at least one message when any wait).
func (s *Store) pending(ctx context.Context, machineID, accountID string, standing []string, limit int, maxBytes int64) ([]messageRow, error) {
	clause, args := mineClause(machineID, accountID, standing)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, address, account_id, machine_id, received_ms, mail_from, size, raw FROM messages WHERE `+clause+` ORDER BY received_ms, id LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []messageRow
	var total int64
	for rows.Next() {
		var row messageRow
		if err := rows.Scan(&row.ID, &row.Address, &row.AccountID, &row.MachineID, &row.ReceivedMS, &row.MailFrom, &row.Size, &row.Raw); err != nil {
			return nil, err
		}
		if len(out) > 0 && total+row.Size > maxBytes {
			break
		}
		total += row.Size
		out = append(out, row)
	}
	return out, rows.Err()
}

// ack deletes fetched messages of one computer. A standing message is not
// deleted: the computer is recorded as having it, so the others still get
// their copy until the message's retention ends.
func (s *Store) ack(ctx context.Context, machineID, accountID string, standing []string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	idList := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{machineID}
	for _, id := range ids {
		args = append(args, id)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE machine_id = ? AND id IN (`+idList+`)`, args...)
	if err != nil {
		return 0, err
	}
	total, _ := result.RowsAffected()
	if len(standing) > 0 && accountID != "" {
		args = []any{machineID, accountID}
		for _, address := range standing {
			args = append(args, address)
		}
		for _, id := range ids {
			args = append(args, id)
		}
		result, err = tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO standing_acks(message_id, machine_id) SELECT id, ? FROM messages
			 WHERE machine_id = '' AND account_id = ? AND address IN (`+strings.TrimSuffix(strings.Repeat("?,", len(standing)), ",")+`) AND id IN (`+idList+`)`, args...)
		if err != nil {
			return 0, err
		}
		n, _ := result.RowsAffected()
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(total), nil
}

// expire deletes messages no computer fetched: those received before
// cutoffMS, and standing ones (no computer) received before standingCutoffMS;
// and day counts older than oldestDay.
func (s *Store) expire(ctx context.Context, cutoffMS, standingCutoffMS, oldestDay int64) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM messages WHERE (machine_id != '' AND received_ms < ?) OR (machine_id = '' AND received_ms < ?)`, cutoffMS, standingCutoffMS)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM standing_acks WHERE message_id NOT IN (SELECT id FROM messages)`); err != nil {
		return n, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM daily_counts WHERE day < ?`, oldestDay); err != nil {
		return n, err
	}
	return n, nil
}

// forget clears whose a mailbox was once it has been closed (released or
// expired) since before cutoffMS. The address stays, so it is never given out
// again, but nothing links it to an account or a computer any more.
func (s *Store) forget(ctx context.Context, cutoffMS int64) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE mailboxes SET account_id = '', machine_id = ''
		WHERE (account_id != '' OR machine_id != '')
		AND ((released_ms > 0 AND released_ms < ?) OR (released_ms = 0 AND expires_ms < ?))`, cutoffMS, cutoffMS)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
