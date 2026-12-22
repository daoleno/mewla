package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	subject TEXT NOT NULL UNIQUE,
	login TEXT NOT NULL,
	disabled INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS machines (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id),
	daemon_public_key TEXT NOT NULL UNIQUE,
	route_id TEXT NOT NULL UNIQUE,
	label TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS machines_account ON machines(account_id);
CREATE TABLE IF NOT EXISTS retired_labels (
	label TEXT PRIMARY KEY
);
CREATE TABLE IF NOT EXISTS logins (
	id TEXT PRIMARY KEY,
	daemon_public_key TEXT NOT NULL,
	machine_name TEXT NOT NULL,
	route_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	provider_handle TEXT NOT NULL,
	status TEXT NOT NULL,
	interval_ms INTEGER NOT NULL,
	next_poll_at_ms INTEGER NOT NULL,
	expires_at_ms INTEGER NOT NULL,
	subject TEXT NOT NULL DEFAULT '',
	account_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS logins_key ON logins(daemon_public_key);
CREATE TABLE IF NOT EXISTS machine_relays (
	machine_id TEXT PRIMARY KEY REFERENCES machines(id) ON DELETE CASCADE,
	relay TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// Login statuses stored in logins.status.
const (
	loginPending  = "pending"
	loginComplete = "complete"
	loginDenied   = "denied"
	loginExpired  = "expired"
	loginQuota    = "quota"
	loginConflict = "conflict"
	// loginTaken: the method signed in with belongs to another account, and
	// the sign-in was to add it to this one.
	loginTaken = "taken"
)

var (
	errNotFound      = errors.New("not found")
	errRouteConflict = errors.New("route is bound to another machine")
	errQuota         = errors.New("machine quota exceeded")
	errDisabled      = errors.New("account disabled")
)

// Store is the account service's SQLite database.
type Store struct {
	db *sql.DB
}

type accountRecord struct {
	ID       string
	Provider string
	Subject  string
	Login    string
	Disabled bool
}

type machineRecord struct {
	ID              string
	AccountID       string
	DaemonPublicKey string
	RouteID         string
	Label           string
	Name            string
}

type loginRecord struct {
	ID              string
	DaemonPublicKey string
	MachineName     string
	RouteID         string
	Provider        string
	ProviderHandle  string
	Status          string
	IntervalMS      int64
	NextPollAtMS    int64
	ExpiresAtMS     int64
	AccountID       string
	// UserCode is the code the person checks on the sign-in page.
	UserCode string
	// LinkAccountID, when set, adds the method signed in with to this
	// account (a signed-in computer started it) instead of signing in.
	LinkAccountID string
	// Email sign-in: the address a code went to, the code's hash, until when
	// it holds, wrong tries and codes sent.
	Email           string
	CodeHash        string
	CodeExpiresAtMS int64
	CodeAttempts    int
	CodeSends       int
	// A browser's Google or Apple sign-in: its state, PKCE verifier and
	// nonce, and the hash of the browser's cookie.
	OIDCState   string
	OIDCSecret  string
	BrowserHash string
}

// OpenStore opens (and migrates) the SQLite database at path.
func OpenStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is empty")
	}
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection serializes writers; the service's load is tiny.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate account database: %w", err)
	}
	if err := addColumn(db, "accounts", "provider_created_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate account database: %w", err)
	}
	if err := migrateIdentities(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate account database: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// addColumn adds a column to an existing table when it is not there yet.
func addColumn(db *sql.DB, table, column, definition string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

// Identity is a signed-in account as other services on the same host see it.
type Identity struct {
	ID string
	// Login is what the owner sees, which may be an email address; it is
	// never shown to anyone else. PublicName is the account's GitHub login,
	// "" when it has none: the only name other people may be shown.
	Login      string
	PublicName string
	// ProviderCreatedAt is when the identity provider account was made; zero
	// when the provider did not say (accounts that signed in earlier).
	ProviderCreatedAt time.Time
	// CreatedAt is when this Mewla account was made.
	CreatedAt time.Time
	Disabled  bool
	// Relay is the relay the computer that asked last reported, "" when it
	// never has.
	Relay string
}

// IdentityForKey returns the account a computer's daemon key is signed in
// to. The bool is false when the key belongs to no machine.
func (s *Store) IdentityForKey(ctx context.Context, key string) (Identity, bool, error) {
	var record Identity
	var disabled, providerCreated, created int64
	err := s.db.QueryRowContext(ctx,
		`SELECT a.id, a.login, a.disabled, a.provider_created_at, a.created_at, COALESCE(r.relay, '')
		 FROM machines m JOIN accounts a ON a.id = m.account_id LEFT JOIN machine_relays r ON r.machine_id = m.id
		 WHERE m.daemon_public_key = ?`, key,
	).Scan(&record.ID, &record.Login, &disabled, &providerCreated, &created, &record.Relay)
	if errors.Is(err, sql.ErrNoRows) {
		return Identity{}, false, nil
	}
	if err != nil {
		return Identity{}, false, err
	}
	record.Disabled = disabled != 0
	if providerCreated > 0 {
		record.ProviderCreatedAt = time.UnixMilli(providerCreated)
	}
	record.CreatedAt = time.UnixMilli(created)
	err = s.db.QueryRowContext(ctx,
		`SELECT display FROM identities WHERE account_id = ? AND provider IN ('github', 'dev') ORDER BY created_at LIMIT 1`, record.ID,
	).Scan(&record.PublicName)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Identity{}, false, err
	}
	return record, true, nil
}

// SetAccountDisabled bans or unbans an account. A ban takes effect for a
// running daemon when its current route grant expires (at most the grant TTL).
func (s *Store) SetAccountDisabled(ctx context.Context, accountID string, disabled bool) error {
	result, err := s.db.ExecContext(
		ctx,
		`UPDATE accounts SET disabled = ? WHERE id = ?`,
		boolInt(disabled),
		accountID,
	)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return errNotFound
	}
	return nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getAccount(ctx context.Context, q queryer, query string, arg string) (accountRecord, error) {
	var record accountRecord
	var disabled int64
	err := q.QueryRowContext(
		ctx,
		`SELECT id, provider, subject, login, disabled FROM accounts WHERE `+query,
		arg,
	).Scan(&record.ID, &record.Provider, &record.Subject, &record.Login, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return accountRecord{}, errNotFound
	}
	record.Disabled = disabled != 0
	return record, err
}

func getMachine(ctx context.Context, q queryer, query string, arg string) (machineRecord, error) {
	var record machineRecord
	err := q.QueryRowContext(
		ctx,
		`SELECT id, account_id, daemon_public_key, route_id, label, name FROM machines WHERE `+query,
		arg,
	).Scan(
		&record.ID,
		&record.AccountID,
		&record.DaemonPublicKey,
		&record.RouteID,
		&record.Label,
		&record.Name,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return machineRecord{}, errNotFound
	}
	return record, err
}

// machineForKey returns the machine and its account for a daemon key.
func (s *Store) machineForKey(ctx context.Context, key string) (machineRecord, accountRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return machineRecord{}, accountRecord{}, err
	}
	defer tx.Rollback()
	machine, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	if err != nil {
		return machineRecord{}, accountRecord{}, err
	}
	account, err := getAccount(ctx, tx, `id = ?`, machine.AccountID)
	if err != nil {
		return machineRecord{}, accountRecord{}, err
	}
	return machine, account, tx.Commit()
}

func (s *Store) touchMachine(ctx context.Context, id string, nowMS int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE machines SET last_seen_at = ? WHERE id = ?`, nowMS, id)
	return err
}

// deleteMachine removes the machine for key and its logins.
func (s *Store) deleteMachine(ctx context.Context, key string) (machineRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return machineRecord{}, err
	}
	defer tx.Rollback()
	machine, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	if err != nil {
		return machineRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machines WHERE id = ?`, machine.ID); err != nil {
		return machineRecord{}, err
	}
	if err := retireLabel(ctx, tx, machine.Label); err != nil {
		return machineRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM logins WHERE daemon_public_key = ?`, key); err != nil {
		return machineRecord{}, err
	}
	return machine, tx.Commit()
}

// deleteAccount removes the account that owns key's machine, every machine
// of that account and their logins. The labels are retired like a logout's.
func (s *Store) deleteAccount(ctx context.Context, key string) (accountRecord, []machineRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return accountRecord{}, nil, err
	}
	defer tx.Rollback()
	current, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	if err != nil {
		return accountRecord{}, nil, err
	}
	account, err := getAccount(ctx, tx, `id = ?`, current.AccountID)
	if err != nil {
		return accountRecord{}, nil, err
	}
	if account.Disabled {
		return accountRecord{}, nil, errDisabled
	}
	rows, err := tx.QueryContext(
		ctx,
		`SELECT id, account_id, daemon_public_key, route_id, label, name FROM machines WHERE account_id = ?`,
		account.ID,
	)
	if err != nil {
		return accountRecord{}, nil, err
	}
	var machines []machineRecord
	for rows.Next() {
		var machine machineRecord
		if err := rows.Scan(
			&machine.ID,
			&machine.AccountID,
			&machine.DaemonPublicKey,
			&machine.RouteID,
			&machine.Label,
			&machine.Name,
		); err != nil {
			rows.Close()
			return accountRecord{}, nil, err
		}
		machines = append(machines, machine)
	}
	if err := rows.Close(); err != nil {
		return accountRecord{}, nil, err
	}
	for _, machine := range machines {
		if err := retireLabel(ctx, tx, machine.Label); err != nil {
			return accountRecord{}, nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM logins WHERE daemon_public_key = ?`, machine.DaemonPublicKey); err != nil {
			return accountRecord{}, nil, err
		}
	}
	// Logins from computers that never got a machine still name the account.
	if _, err := tx.ExecContext(ctx, `DELETE FROM logins WHERE account_id = ?`, account.ID); err != nil {
		return accountRecord{}, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM machines WHERE account_id = ?`, account.ID); err != nil {
		return accountRecord{}, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM identities WHERE account_id = ?`, account.ID); err != nil {
		return accountRecord{}, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, account.ID); err != nil {
		return accountRecord{}, nil, err
	}
	return account, machines, tx.Commit()
}

// A label is a browser origin: whoever holds it next could read what an
// earlier browser stored there, such as its paired device key. Labels are
// therefore never handed out again once a machine renames or signs out.
func retireLabel(ctx context.Context, tx *sql.Tx, label string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO retired_labels (label) VALUES (?)`, label)
	return err
}

func labelTaken(ctx context.Context, tx *sql.Tx, label string) (bool, error) {
	var taken int
	err := tx.QueryRowContext(
		ctx,
		`SELECT (SELECT COUNT(*) FROM machines WHERE label = ?) + (SELECT COUNT(*) FROM retired_labels WHERE label = ?)`,
		label,
		label,
	).Scan(&taken)
	return taken != 0, err
}

// renameMachine replaces the label of the machine for key with a unique
// label built from name.
func (s *Store) renameMachine(ctx context.Context, key, name string, newLabel func(string) (string, error)) (machineRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return machineRecord{}, err
	}
	defer tx.Rollback()
	machine, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	if err != nil {
		return machineRecord{}, err
	}
	for attempt := 0; attempt < 8; attempt++ {
		label, err := newLabel(name)
		if err != nil {
			return machineRecord{}, err
		}
		taken, err := labelTaken(ctx, tx, label)
		if err != nil {
			return machineRecord{}, err
		}
		if taken {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET label = ?, name = ? WHERE id = ?`, label, name, machine.ID); err != nil {
			return machineRecord{}, err
		}
		if err := retireLabel(ctx, tx, machine.Label); err != nil {
			return machineRecord{}, err
		}
		machine.Label, machine.Name = label, name
		return machine, tx.Commit()
	}
	return machineRecord{}, errors.New("could not allocate a unique hostname label")
}

// routeOwner returns the daemon key bound to routeID, or "" when unbound.
func (s *Store) routeOwner(ctx context.Context, routeID string) (string, error) {
	machine, err := getMachine(ctx, s.db, `route_id = ?`, routeID)
	if errors.Is(err, errNotFound) {
		return "", nil
	}
	return machine.DaemonPublicKey, err
}

// createLogin prunes stale logins and inserts login unless key already has
// maxPending unexpired pending logins.
func (s *Store) createLogin(ctx context.Context, login loginRecord, nowMS int64, maxPending int) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	stale := nowMS - staleLoginRetention.Milliseconds()
	if _, err := tx.ExecContext(ctx, `
		UPDATE signin_funnel SET outcome = ?, finished_at = ?
		WHERE outcome = '' AND login_id IN (SELECT id FROM logins WHERE expires_at_ms < ? AND status = ?)`,
		outcomeAbandoned, nowMS, stale, loginPending,
	); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM logins WHERE expires_at_ms < ?`,
		stale,
	); err != nil {
		return false, err
	}
	var pending int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM logins WHERE daemon_public_key = ? AND status = ? AND expires_at_ms > ?`,
		login.DaemonPublicKey,
		loginPending,
		nowMS,
	).Scan(&pending); err != nil {
		return false, err
	}
	if pending >= maxPending {
		return false, nil
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO logins (id, daemon_public_key, machine_name, route_id, provider,
			provider_handle, status, interval_ms, next_poll_at_ms, expires_at_ms, created_at,
			user_code, link_account_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		login.ID,
		login.DaemonPublicKey,
		login.MachineName,
		login.RouteID,
		login.Provider,
		login.ProviderHandle,
		loginPending,
		login.IntervalMS,
		login.NextPollAtMS,
		login.ExpiresAtMS,
		nowMS,
		login.UserCode,
		login.LinkAccountID,
	); err != nil {
		return false, err
	}
	if err := funnelStart(ctx, tx, login.ID, login.LinkAccountID != "", nowMS); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) getLogin(ctx context.Context, id string) (loginRecord, error) {
	return getLoginQ(ctx, s.db, id)
}

// claimPoll reserves the next identity provider poll for a pending login. It
// returns false when the interval has not elapsed or another request won.
func (s *Store) claimPoll(ctx context.Context, login loginRecord, nowMS int64) (bool, error) {
	result, err := s.db.ExecContext(
		ctx,
		`UPDATE logins SET next_poll_at_ms = ?
		WHERE id = ? AND status = ? AND next_poll_at_ms = ? AND next_poll_at_ms <= ?`,
		nowMS+login.IntervalMS,
		login.ID,
		loginPending,
		login.NextPollAtMS,
		nowMS,
	)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) slowDown(ctx context.Context, id string, intervalMS, nextPollAtMS int64) error {
	_, err := s.db.ExecContext(
		ctx,
		`UPDATE logins SET interval_ms = ?, next_poll_at_ms = ? WHERE id = ? AND status = ?`,
		intervalMS,
		nextPollAtMS,
		id,
		loginPending,
	)
	return err
}

func (s *Store) finishLogin(ctx context.Context, id, status string) error {
	result, err := s.db.ExecContext(
		ctx,
		`UPDATE logins SET status = ?, provider_handle = '', code_hash = '', oidc_state = '', oidc_secret = '' WHERE id = ? AND status = ?`,
		status,
		id,
		loginPending,
	)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 1 {
		return funnelFinish(ctx, s.db, id, status, "", false, time.Now().UnixMilli())
	}
	return nil
}

// completeLoginParams describes a successful identity provider login.
type completeLoginParams struct {
	Login       loginRecord
	Provider    string
	Subject     Subject
	MaxMachines int
	NowMS       int64
	NewID       func() (string, error)
	NewLabel    func(name string) (string, error)
}

func providerCreatedMS(subject Subject) int64 {
	if subject.CreatedAt.IsZero() {
		return 0
	}
	return subject.CreatedAt.UnixMilli()
}

// completeLogin upserts the account, binds the login's daemon key to one
// machine and marks the login complete, atomically. created reports whether
// a new machine row was inserted.
func (s *Store) completeLogin(ctx context.Context, p completeLoginParams) (machineRecord, accountRecord, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	defer tx.Rollback()

	subject := p.Provider + ":" + p.Subject.ID
	account, newAccount, err := resolveAccount(ctx, tx, p)
	if errors.Is(err, errIdentityTaken) {
		return s.failLogin(ctx, tx, p.Login.ID, loginTaken, errIdentityTaken)
	}
	if err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	if account.Disabled {
		return s.failLogin(ctx, tx, p.Login.ID, loginDenied, errDisabled)
	}

	key := p.Login.DaemonPublicKey
	routeMachine, err := getMachine(ctx, tx, `route_id = ?`, p.Login.RouteID)
	if err == nil && routeMachine.DaemonPublicKey != key {
		return s.failLogin(ctx, tx, p.Login.ID, loginConflict, errRouteConflict)
	}
	if err != nil && !errors.Is(err, errNotFound) {
		return machineRecord{}, accountRecord{}, false, err
	}

	machine, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	created := false
	switch {
	case errors.Is(err, errNotFound):
		if quotaErr := checkQuota(ctx, tx, account.ID, p.MaxMachines); quotaErr != nil {
			if errors.Is(quotaErr, errQuota) {
				return s.failLogin(ctx, tx, p.Login.ID, loginQuota, errQuota)
			}
			return machineRecord{}, accountRecord{}, false, quotaErr
		}
		machine, err = insertMachine(ctx, tx, p, account.ID)
		if err != nil {
			return machineRecord{}, accountRecord{}, false, err
		}
		created = true
	case err != nil:
		return machineRecord{}, accountRecord{}, false, err
	default:
		if machine.AccountID != account.ID {
			if quotaErr := checkQuota(ctx, tx, account.ID, p.MaxMachines); quotaErr != nil {
				if errors.Is(quotaErr, errQuota) {
					return s.failLogin(ctx, tx, p.Login.ID, loginQuota, errQuota)
				}
				return machineRecord{}, accountRecord{}, false, quotaErr
			}
		}
		machine.AccountID = account.ID
		machine.RouteID = p.Login.RouteID
		machine.Name = p.Login.MachineName
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE machines SET account_id = ?, route_id = ?, name = ?, last_seen_at = ? WHERE id = ?`,
			machine.AccountID,
			machine.RouteID,
			machine.Name,
			p.NowMS,
			machine.ID,
		); err != nil {
			return machineRecord{}, accountRecord{}, false, err
		}
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE logins SET status = ?, provider_handle = '', code_hash = '', oidc_state = '', oidc_secret = '',
			subject = ?, account_id = ? WHERE id = ?`,
		loginComplete,
		subject,
		account.ID,
		p.Login.ID,
	); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	if err := funnelFinish(ctx, tx, p.Login.ID, loginComplete, p.Provider, newAccount, p.NowMS); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	return machine, account, created, nil
}

// failLogin records a terminal login failure in tx and commits it, so the
// outcome is stable for later polls, then returns cause.
func (s *Store) failLogin(
	ctx context.Context,
	tx *sql.Tx,
	loginID string,
	status string,
	cause error,
) (machineRecord, accountRecord, bool, error) {
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE logins SET status = ?, provider_handle = '', code_hash = '', oidc_state = '', oidc_secret = '' WHERE id = ?`,
		status,
		loginID,
	); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	if err := funnelFinish(ctx, tx, loginID, status, "", false, time.Now().UnixMilli()); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return machineRecord{}, accountRecord{}, false, err
	}
	return machineRecord{}, accountRecord{}, false, cause
}

func checkQuota(ctx context.Context, tx *sql.Tx, accountID string, maxMachines int) error {
	var count int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM machines WHERE account_id = ?`,
		accountID,
	).Scan(&count); err != nil {
		return err
	}
	if count >= maxMachines {
		return errQuota
	}
	return nil
}

func insertMachine(ctx context.Context, tx *sql.Tx, p completeLoginParams, accountID string) (machineRecord, error) {
	id, err := p.NewID()
	if err != nil {
		return machineRecord{}, err
	}
	for attempt := 0; attempt < 8; attempt++ {
		label, err := p.NewLabel(p.Login.MachineName)
		if err != nil {
			return machineRecord{}, err
		}
		taken, err := labelTaken(ctx, tx, label)
		if err != nil {
			return machineRecord{}, err
		}
		if taken {
			continue
		}
		machine := machineRecord{
			ID:              id,
			AccountID:       accountID,
			DaemonPublicKey: p.Login.DaemonPublicKey,
			RouteID:         p.Login.RouteID,
			Label:           label,
			Name:            p.Login.MachineName,
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO machines (id, account_id, daemon_public_key, route_id, label, name, created_at, last_seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			machine.ID,
			machine.AccountID,
			machine.DaemonPublicKey,
			machine.RouteID,
			machine.Label,
			machine.Name,
			p.NowMS,
			p.NowMS,
		); err != nil {
			return machineRecord{}, err
		}
		return machine, nil
	}
	return machineRecord{}, errors.New("could not allocate a unique hostname label")
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// setMachineRelay records the relay a machine reports it is connected to.
func (s *Store) setMachineRelay(ctx context.Context, machineID, relay string, nowMS int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO machine_relays (machine_id, relay, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(machine_id) DO UPDATE SET relay = excluded.relay, updated_at = excluded.updated_at`,
		machineID, relay, nowMS)
	return err
}

// machineRelay is the relay a machine last reported, "" when it never has.
func (s *Store) machineRelay(ctx context.Context, machineID string) (string, error) {
	var relay string
	err := s.db.QueryRowContext(ctx, `SELECT relay FROM machine_relays WHERE machine_id = ?`, machineID).Scan(&relay)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return relay, err
}

// relayReports lists every machine's label with the relay it reported.
func (s *Store) relayReports(ctx context.Context) ([]relayReport, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.label, r.relay FROM machine_relays r JOIN machines m ON m.id = r.machine_id ORDER BY m.label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []relayReport
	for rows.Next() {
		var report relayReport
		if err := rows.Scan(&report.Label, &report.Relay); err != nil {
			return nil, err
		}
		out = append(out, report)
	}
	return out, rows.Err()
}

type relayReport struct{ Label, Relay string }
