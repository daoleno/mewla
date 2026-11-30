package agentmail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const localSchema = `
CREATE TABLE IF NOT EXISTS mailboxes (
	address TEXT PRIMARY KEY,
	purpose TEXT NOT NULL DEFAULT '',
	owner TEXT NOT NULL DEFAULT '',
	created_ms INTEGER NOT NULL,
	expires_ms INTEGER NOT NULL,
	released_ms INTEGER NOT NULL DEFAULT 0,
	kept INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	address TEXT NOT NULL,
	received_ms INTEGER NOT NULL,
	mail_from TEXT NOT NULL,
	from_header TEXT NOT NULL,
	subject TEXT NOT NULL,
	size INTEGER NOT NULL,
	codes TEXT NOT NULL DEFAULT '[]',
	seen_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS messages_address ON messages(address, received_ms);
`

// localStore keeps this computer's mailboxes and the mail they received. The
// raw messages are files next to the database.
type localStore struct {
	dir string
	db  *sql.DB
}

func openLocalStore(dir string) (*localStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, "raw"), 0o700); err != nil {
		return nil, fmt.Errorf("create mail directory: %w", err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "mail.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(localSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mail schema: %w", err)
	}
	return &localStore{dir: dir, db: db}, nil
}

func (s *localStore) close() error { return s.db.Close() }

// Mailbox is a mailbox of this computer.
type Mailbox struct {
	Address    string `json:"address"`
	Purpose    string `json:"purpose,omitempty"`
	Owner      string `json:"owner,omitempty"`
	CreatedMS  int64  `json:"created_at_ms"`
	ExpiresMS  int64  `json:"expires_at_ms"`
	ReleasedMS int64  `json:"released_at_ms,omitempty"`
	// Kept: an agent kept it, so it stays open past the end of its Session.
	Kept     bool `json:"kept,omitempty"`
	Messages int  `json:"messages"`
	Unread   int  `json:"unread"`
}

// Summary is one received message in a list.
type Summary struct {
	ID         string   `json:"id"`
	Address    string   `json:"address"`
	ReceivedMS int64    `json:"received_at_ms"`
	From       string   `json:"from"`
	Subject    string   `json:"subject"`
	Size       int64    `json:"size"`
	Codes      []string `json:"codes,omitempty"`
	Seen       bool     `json:"seen"`
}

func (s *localStore) putMailbox(ctx context.Context, m Mailbox) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mailboxes(address, purpose, owner, created_ms, expires_ms, released_ms) VALUES(?,?,?,?,?,?)
		 ON CONFLICT(address) DO UPDATE SET expires_ms = excluded.expires_ms, released_ms = excluded.released_ms`,
		m.Address, m.Purpose, m.Owner, m.CreatedMS, m.ExpiresMS, m.ReleasedMS)
	return err
}

func (s *localStore) setExpiry(ctx context.Context, address string, expiresMS int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mailboxes SET expires_ms = ?, kept = 1 WHERE address = ?`, expiresMS, address)
	return err
}

func (s *localStore) markReleased(ctx context.Context, address string, nowMS int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mailboxes SET released_ms = ? WHERE address = ? AND released_ms = 0`, nowMS, address)
	return err
}

const mailboxColumns = `m.address, m.purpose, m.owner, m.created_ms, m.expires_ms, m.released_ms, m.kept,
	(SELECT COUNT(*) FROM messages g WHERE g.address = m.address),
	(SELECT COUNT(*) FROM messages g WHERE g.address = m.address AND g.seen_ms = 0)`

func scanMailbox(scanner interface{ Scan(...any) error }) (Mailbox, error) {
	var m Mailbox
	err := scanner.Scan(&m.Address, &m.Purpose, &m.Owner, &m.CreatedMS, &m.ExpiresMS, &m.ReleasedMS, &m.Kept, &m.Messages, &m.Unread)
	return m, err
}

func (s *localStore) mailbox(ctx context.Context, address string) (Mailbox, error) {
	m, err := scanMailbox(s.db.QueryRowContext(ctx, `SELECT `+mailboxColumns+` FROM mailboxes m WHERE m.address = ?`, address))
	if errors.Is(err, sql.ErrNoRows) {
		return Mailbox{}, ErrNoMailbox
	}
	return m, err
}

// mailboxes lists open mailboxes (and released ones too when all is set),
// newest first.
func (s *localStore) mailboxes(ctx context.Context, all bool) ([]Mailbox, error) {
	query := `SELECT ` + mailboxColumns + ` FROM mailboxes m`
	if !all {
		query += ` WHERE m.released_ms = 0`
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY m.created_ms DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mailbox
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// sessionHeld lists open mailboxes that belong to a Session and were not kept:
// address and owner.
func (s *localStore) sessionHeld(ctx context.Context, nowMS int64) ([][2]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT address, owner FROM mailboxes WHERE released_ms = 0 AND kept = 0 AND owner != '' AND expires_ms > ?`, nowMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		out = append(out, pair)
	}
	return out, rows.Err()
}

func (s *localStore) activeCount(ctx context.Context, nowMS int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mailboxes WHERE released_ms = 0 AND expires_ms > ?`, nowMS).Scan(&n)
	return n, err
}

func (s *localStore) rawPath(id string) string {
	return filepath.Join(s.dir, "raw", id+".eml")
}

// putMessage keeps one received message. It is idempotent: a message the
// service hands out twice is stored once.
func (s *localStore) putMessage(ctx context.Context, f Fetched, parsed Parsed) (bool, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE id = ?`, f.ID).Scan(&exists); err != nil {
		return false, err
	}
	if exists > 0 {
		return false, nil
	}
	if err := writeFileAtomic(s.rawPath(f.ID), f.Raw); err != nil {
		return false, err
	}
	codes, _ := json.Marshal(nonNil(parsed.Codes))
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO messages(id, address, received_ms, mail_from, from_header, subject, size, codes) VALUES(?,?,?,?,?,?,?,?)`,
		f.ID, f.Address, f.ReceivedAt.UnixMilli(), f.MailFrom, parsed.From, parsed.Subject, len(f.Raw), string(codes))
	return err == nil, err
}

const summaryColumns = `id, address, received_ms, mail_from, from_header, subject, size, codes, seen_ms`

func scanSummary(scanner interface{ Scan(...any) error }) (Summary, error) {
	var m Summary
	var mailFrom, codes string
	var seen int64
	if err := scanner.Scan(&m.ID, &m.Address, &m.ReceivedMS, &mailFrom, &m.From, &m.Subject, &m.Size, &codes, &seen); err != nil {
		return Summary{}, err
	}
	if m.From == "" {
		m.From = mailFrom
	}
	_ = json.Unmarshal([]byte(codes), &m.Codes)
	m.Seen = seen != 0
	return m, nil
}

func (s *localStore) message(ctx context.Context, id string) (Summary, error) {
	m, err := scanSummary(s.db.QueryRowContext(ctx, `SELECT `+summaryColumns+` FROM messages WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Summary{}, ErrNoMessage
	}
	return m, err
}

// messages lists a mailbox's mail (every mailbox's when address is ""),
// newest first.
func (s *localStore) messages(ctx context.Context, address string, limit int) ([]Summary, error) {
	query := `SELECT ` + summaryColumns + ` FROM messages`
	args := []any{}
	if address != "" {
		query += ` WHERE address = ?`
		args = append(args, address)
	}
	query += ` ORDER BY received_ms DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		m, err := scanSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// unseen lists a mailbox's unseen mail received at or after sinceMS, oldest
// first.
func (s *localStore) unseen(ctx context.Context, address string, sinceMS int64) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+summaryColumns+` FROM messages WHERE address = ? AND seen_ms = 0 AND received_ms >= ? ORDER BY received_ms, id`, address, sinceMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		m, err := scanSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *localStore) markSeen(ctx context.Context, id string, nowMS int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET seen_ms = ? WHERE id = ? AND seen_ms = 0`, nowMS, id)
	return err
}

// prune deletes mail received before cutoffMS and released mailboxes
// released before cutoffMS, with their raw files.
func (s *localStore) prune(ctx context.Context, cutoffMS int64) (int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM messages WHERE received_ms < ? OR address IN (SELECT address FROM mailboxes WHERE released_ms > 0 AND released_ms < ?)`, cutoffMS, cutoffMS)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, id); err != nil {
			return 0, err
		}
		_ = os.Remove(s.rawPath(id))
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mailboxes WHERE released_ms > 0 AND released_ms < ?`, cutoffMS); err != nil {
		return len(ids), err
	}
	return len(ids), nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
