package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// One person, one account. An account has one or more sign-in methods
// (identities): a GitHub user, a Google or Apple account, or an email address
// proven by a code. A sign-in finds its account in this order:
//
//  1. the identity is already on an account: that account;
//  2. the sign-in was started by a signed-in computer to add a method: that
//     computer's account (refused when the identity is on another account);
//  3. the identity brings an email its provider verified, and exactly one
//     account has a method with that same verified email: that account;
//  4. otherwise a new account.
//
// An unverified email never links, and neither does an email two accounts
// share. GitHub users signed in before emails were read have none on record,
// so they link by adding a method from a signed-in computer. A method can be
// removed while the account keeps at least one.

const identitiesSchema = `
CREATE TABLE IF NOT EXISTS identities (
	provider TEXT NOT NULL,
	subject TEXT NOT NULL,
	account_id TEXT NOT NULL REFERENCES accounts(id),
	email TEXT NOT NULL DEFAULT '',
	email_verified INTEGER NOT NULL DEFAULT 0,
	display TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_used_at INTEGER NOT NULL,
	PRIMARY KEY (provider, subject)
);
CREATE INDEX IF NOT EXISTS identities_account ON identities(account_id);
CREATE INDEX IF NOT EXISTS identities_email ON identities(email) WHERE email_verified = 1;
CREATE TABLE IF NOT EXISTS signin_funnel (
	login_id TEXT PRIMARY KEY,
	started_at INTEGER NOT NULL,
	link INTEGER NOT NULL DEFAULT 0,
	page_at INTEGER NOT NULL DEFAULT 0,
	method TEXT NOT NULL DEFAULT '',
	method_at INTEGER NOT NULL DEFAULT 0,
	code_sent_at INTEGER NOT NULL DEFAULT 0,
	finished_at INTEGER NOT NULL DEFAULT 0,
	outcome TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	new_account INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS signin_funnel_started ON signin_funnel(started_at);
`

// Sign-in methods, as identities.provider and in the sign-in page.
const (
	MethodGoogle = "google"
	MethodApple  = "apple"
	MethodGitHub = "github"
	MethodEmail  = "email"
)

// Funnel outcomes besides the login statuses: a sign-in no one finished.
const outcomeAbandoned = "abandoned"

// migrateIdentities adds the login columns the sign-in page needs, the
// identities table (every existing account gets its provider identity) and
// the funnel. It is additive: nothing existing changes.
func migrateIdentities(db *sql.DB) error {
	if _, err := db.Exec(identitiesSchema); err != nil {
		return err
	}
	for _, column := range [][2]string{
		{"user_code", "TEXT NOT NULL DEFAULT ''"},
		{"link_account_id", "TEXT NOT NULL DEFAULT ''"},
		{"email", "TEXT NOT NULL DEFAULT ''"},
		{"code_hash", "TEXT NOT NULL DEFAULT ''"},
		{"code_expires_at_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"code_attempts", "INTEGER NOT NULL DEFAULT 0"},
		{"code_sends", "INTEGER NOT NULL DEFAULT 0"},
		{"oidc_state", "TEXT NOT NULL DEFAULT ''"},
		{"oidc_secret", "TEXT NOT NULL DEFAULT ''"},
		{"browser_hash", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, "logins", column[0], column[1]); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS logins_user_code ON logins(user_code) WHERE user_code != ''`); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS logins_oidc_state ON logins(oidc_state) WHERE oidc_state != ''`); err != nil {
		return err
	}
	// accounts.subject is "<provider>:<id>" of the method an account first
	// signed in with. Every account that has no identity yet gets that one.
	_, err := db.Exec(`
		INSERT OR IGNORE INTO identities (provider, subject, account_id, display, created_at, last_used_at)
		SELECT a.provider, substr(a.subject, length(a.provider) + 2), a.id,
			CASE WHEN a.provider IN ('github', 'dev') THEN a.login ELSE '' END,
			a.created_at, a.created_at
		FROM accounts a
		WHERE a.subject LIKE a.provider || ':%'
			AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.account_id = a.id)`)
	return err
}

// identityRecord is one sign-in method of an account.
type identityRecord struct {
	Provider      string
	Subject       string
	AccountID     string
	Email         string
	EmailVerified bool
	Display       string
	CreatedAtMS   int64
	LastUsedAtMS  int64
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// resolveAccount finds or creates the account a completed sign-in belongs to
// (the rule at the top of this file) and records the identity on it. created
// reports a new account.
func resolveAccount(ctx context.Context, tx *sql.Tx, p completeLoginParams) (accountRecord, bool, error) {
	subject := p.Subject
	email := normalizeEmail(subject.Email)
	verified := subject.EmailVerified && email != ""
	display := strings.TrimSpace(subject.Login)

	var accountID string
	err := tx.QueryRowContext(ctx, `SELECT account_id FROM identities WHERE provider = ? AND subject = ?`, p.Provider, subject.ID).Scan(&accountID)
	switch {
	case err == nil:
		if link := p.Login.LinkAccountID; link != "" && link != accountID {
			return accountRecord{}, false, errIdentityTaken
		}
	case !errors.Is(err, sql.ErrNoRows):
		return accountRecord{}, false, err
	default:
		// An account the service made before identities (or an older copy
		// made during a deploy's overlap) names its first method only in
		// accounts.subject: that is the account, and its identity is added below.
		var legacy string
		legacyErr := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE subject = ?`, p.Provider+":"+subject.ID).Scan(&legacy)
		switch {
		case legacyErr == nil:
			if link := p.Login.LinkAccountID; link != "" && link != legacy {
				return accountRecord{}, false, errIdentityTaken
			}
			accountID = legacy
		case !errors.Is(legacyErr, sql.ErrNoRows):
			return accountRecord{}, false, legacyErr
		}
	}
	switch {
	case accountID != "":
	case p.Login.LinkAccountID != "":
		accountID = p.Login.LinkAccountID
	case verified:
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT account_id FROM identities WHERE email = ? AND email_verified = 1 LIMIT 2`, email)
		if err != nil {
			return accountRecord{}, false, err
		}
		var matches []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return accountRecord{}, false, err
			}
			matches = append(matches, id)
		}
		if err := rows.Close(); err != nil {
			return accountRecord{}, false, err
		}
		if len(matches) == 1 {
			accountID = matches[0]
		}
	}

	created := false
	var account accountRecord
	if accountID == "" {
		id, err := p.NewID()
		if err != nil {
			return accountRecord{}, false, err
		}
		login := display
		if p.Provider != MethodGitHub && p.Provider != "dev" && email != "" {
			// What the person sees ("Signed in as"); never made public.
			login = email
		}
		if login == "" {
			login = subject.ID
		}
		account = accountRecord{ID: id, Provider: p.Provider, Subject: p.Provider + ":" + subject.ID, Login: login}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO accounts (id, provider, subject, login, disabled, created_at, provider_created_at) VALUES (?, ?, ?, ?, 0, ?, ?)`,
			account.ID, account.Provider, account.Subject, account.Login, p.NowMS, providerCreatedMS(subject),
		); err != nil {
			return accountRecord{}, false, err
		}
		created = true
	} else {
		account, err = getAccount(ctx, tx, `id = ?`, accountID)
		if err != nil {
			return accountRecord{}, false, err
		}
		// The account's name follows its GitHub login when it has one, as it
		// always has; other methods never rename an account.
		if p.Provider == account.Provider && (p.Provider == MethodGitHub || p.Provider == "dev") && display != "" && display != account.Login &&
			account.Subject == p.Provider+":"+subject.ID {
			account.Login = display
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET login = ? WHERE id = ?`, display, account.ID); err != nil {
				return accountRecord{}, false, err
			}
		}
		if createdMS := providerCreatedMS(subject); createdMS > 0 && account.Subject == p.Provider+":"+subject.ID {
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET provider_created_at = ? WHERE id = ?`, createdMS, account.ID); err != nil {
				return accountRecord{}, false, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO identities (provider, subject, account_id, email, email_verified, display, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, subject) DO UPDATE SET
			email = CASE WHEN excluded.email != '' THEN excluded.email ELSE identities.email END,
			email_verified = CASE WHEN excluded.email != '' THEN excluded.email_verified ELSE identities.email_verified END,
			display = CASE WHEN excluded.display != '' THEN excluded.display ELSE identities.display END,
			last_used_at = excluded.last_used_at`,
		p.Provider, subject.ID, account.ID, email, boolInt(verified), display, p.NowMS, p.NowMS,
	); err != nil {
		return accountRecord{}, false, err
	}
	return account, created, nil
}

var (
	errIdentityTaken = errors.New("that sign-in method belongs to another Mewla account")
	errLastIdentity  = errors.New("an account keeps at least one sign-in method")
)

// identitiesOf lists an account's sign-in methods, oldest first.
func identitiesOf(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, accountID string) ([]identityRecord, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT provider, subject, account_id, email, email_verified, display, created_at, last_used_at
		FROM identities WHERE account_id = ? ORDER BY created_at, provider`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []identityRecord
	for rows.Next() {
		var record identityRecord
		var verified int64
		if err := rows.Scan(&record.Provider, &record.Subject, &record.AccountID, &record.Email, &verified,
			&record.Display, &record.CreatedAtMS, &record.LastUsedAtMS); err != nil {
			return nil, err
		}
		record.EmailVerified = verified != 0
		out = append(out, record)
	}
	return out, rows.Err()
}

// accountIdentities is the account of key's machine with its methods.
func (s *Store) accountIdentities(ctx context.Context, key string) (accountRecord, []identityRecord, error) {
	machine, account, err := s.machineForKey(ctx, key)
	if err != nil {
		return accountRecord{}, nil, err
	}
	_ = machine
	identities, err := identitiesOf(ctx, s.db, account.ID)
	return account, identities, err
}

// removeIdentity removes one sign-in method of key's account, never its last.
func (s *Store) removeIdentity(ctx context.Context, key, provider, subject string) (identityRecord, accountRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return identityRecord{}, accountRecord{}, err
	}
	defer tx.Rollback()
	machine, err := getMachine(ctx, tx, `daemon_public_key = ?`, key)
	if err != nil {
		return identityRecord{}, accountRecord{}, err
	}
	account, err := getAccount(ctx, tx, `id = ?`, machine.AccountID)
	if err != nil {
		return identityRecord{}, accountRecord{}, err
	}
	if account.Disabled {
		return identityRecord{}, accountRecord{}, errDisabled
	}
	identities, err := identitiesOf(ctx, tx, account.ID)
	if err != nil {
		return identityRecord{}, accountRecord{}, err
	}
	found := false
	var removed identityRecord
	for _, identity := range identities {
		if identity.Provider == provider && (subject == "" || identity.Subject == subject) {
			removed = identity
			if found {
				// Two of one provider and no subject named: ambiguous.
				return identityRecord{}, accountRecord{}, fmt.Errorf("%w: name the subject", errNotFound)
			}
			found = true
			subject = identity.Subject
		}
	}
	if !found {
		return identityRecord{}, accountRecord{}, errNotFound
	}
	if len(identities) < 2 {
		return identityRecord{}, accountRecord{}, errLastIdentity
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM identities WHERE provider = ? AND subject = ? AND account_id = ?`, provider, subject, account.ID); err != nil {
		return identityRecord{}, accountRecord{}, err
	}
	// accounts.subject is unique: once the method it names is gone, a later
	// sign-in with it may make a new account, so it no longer names it.
	if account.Subject == provider+":"+subject {
		account.Subject = "account:" + account.ID
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET subject = ? WHERE id = ?`, account.Subject, account.ID); err != nil {
			return identityRecord{}, accountRecord{}, err
		}
	}
	return removed, account, tx.Commit()
}

// funnelStart records a started sign-in.
func funnelStart(ctx context.Context, tx *sql.Tx, loginID string, link bool, nowMS int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO signin_funnel (login_id, started_at, link) VALUES (?, ?, ?)`, loginID, nowMS, boolInt(link))
	return err
}

// funnelStep records a step of a sign-in; only the first time of each counts.
func (s *Store) funnelStep(ctx context.Context, loginID, step, method string, nowMS int64) {
	var query string
	switch step {
	case "page":
		query = `UPDATE signin_funnel SET page_at = ? WHERE login_id = ? AND page_at = 0`
	case "method":
		query = `UPDATE signin_funnel SET method_at = CASE WHEN method_at = 0 THEN ? ELSE method_at END, method = ? WHERE login_id = ?`
		_, _ = s.db.ExecContext(ctx, query, nowMS, method, loginID)
		return
	case "code":
		query = `UPDATE signin_funnel SET code_sent_at = ? WHERE login_id = ? AND code_sent_at = 0`
	default:
		return
	}
	_, _ = s.db.ExecContext(ctx, query, nowMS, loginID)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// funnelFinish records how a sign-in ended, once.
func funnelFinish(ctx context.Context, q execer, loginID, outcome, provider string, newAccount bool, nowMS int64) error {
	_, err := q.ExecContext(ctx, `
		UPDATE signin_funnel SET outcome = ?, provider = ?, new_account = ?, finished_at = ?
		WHERE login_id = ? AND outcome = ''`, outcome, provider, boolInt(newAccount), nowMS, loginID)
	return err
}

// FunnelRow is one sign-in as the growth dashboard reads it: when it started,
// how far it got and how it ended. It holds no account, email or computer.
type FunnelRow struct {
	LoginID    string
	StartedAt  int64
	Link       bool
	PageAt     int64
	Method     string
	MethodAt   int64
	CodeSentAt int64
	FinishedAt int64
	Outcome    string
	Provider   string
	NewAccount bool
}

// Funnel lists sign-ins started at or after sinceMS, oldest first.
func (s *Store) Funnel(ctx context.Context, sinceMS int64) ([]FunnelRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT login_id, started_at, link, page_at, method, method_at, code_sent_at, finished_at, outcome, provider, new_account
		FROM signin_funnel WHERE started_at >= ? ORDER BY started_at`, sinceMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FunnelRow
	for rows.Next() {
		var row FunnelRow
		var link, fresh int64
		if err := rows.Scan(&row.LoginID, &row.StartedAt, &link, &row.PageAt, &row.Method, &row.MethodAt,
			&row.CodeSentAt, &row.FinishedAt, &row.Outcome, &row.Provider, &fresh); err != nil {
			return nil, err
		}
		row.Link, row.NewAccount = link != 0, fresh != 0
		out = append(out, row)
	}
	return out, rows.Err()
}

// verifiedEmails are the addresses an account's methods verified, to tell its
// owner about a change.
func (s *Store) verifiedEmails(ctx context.Context, accountID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT email FROM identities WHERE account_id = ? AND email_verified = 1 AND email != ''`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		out = append(out, email)
	}
	return out, rows.Err()
}
