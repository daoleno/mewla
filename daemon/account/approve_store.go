package account

import (
	"context"
	"database/sql"
	"errors"
)

var (
	// errNotPending: the login already ended (its status says how).
	errNotPending = errors.New("login is no longer pending")
	// errOtherAccount: the computer is signed in to a different account; a
	// machine's approval never moves it across accounts.
	errOtherAccount = errors.New("that computer is signed in to another account")
)

// approveLoginParams describes a pending login a signed-in machine approves
// for its own account.
type approveLoginParams struct {
	LoginID     string
	AccountID   string
	MaxMachines int
	NowMS       int64
	NewID       func() (string, error)
	NewLabel    func(name string) (string, error)
}

func getLoginQ(ctx context.Context, q queryer, id string) (loginRecord, error) {
	return getLoginWhere(ctx, q, `id = ?`, id)
}

func getLoginWhere(ctx context.Context, q queryer, where string, arg any) (loginRecord, error) {
	var record loginRecord
	err := q.QueryRowContext(
		ctx,
		`SELECT id, daemon_public_key, machine_name, route_id, provider, provider_handle,
			status, interval_ms, next_poll_at_ms, expires_at_ms, account_id,
			user_code, link_account_id, email, code_hash, code_expires_at_ms, code_attempts, code_sends,
			oidc_state, oidc_secret, browser_hash
		FROM logins WHERE `+where,
		arg,
	).Scan(
		&record.ID,
		&record.DaemonPublicKey,
		&record.MachineName,
		&record.RouteID,
		&record.Provider,
		&record.ProviderHandle,
		&record.Status,
		&record.IntervalMS,
		&record.NextPollAtMS,
		&record.ExpiresAtMS,
		&record.AccountID,
		&record.UserCode,
		&record.LinkAccountID,
		&record.Email,
		&record.CodeHash,
		&record.CodeExpiresAtMS,
		&record.CodeAttempts,
		&record.CodeSends,
		&record.OIDCState,
		&record.OIDCSecret,
		&record.BrowserHash,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return loginRecord{}, errNotFound
	}
	return record, err
}

// approveLogin completes a pending login into an existing account, in one
// transaction. Unlike completeLogin it never creates an account and never
// moves a machine from another account. An approval that already happened
// for the same account answers again with its machine (a retry after a lost
// answer); any other ended login returns errNotPending with the record.
func (s *Store) approveLogin(ctx context.Context, p approveLoginParams) (machineRecord, accountRecord, loginRecord, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return machineRecord{}, accountRecord{}, loginRecord{}, false, err
	}
	defer tx.Rollback()
	fail := func(login loginRecord, err error) (machineRecord, accountRecord, loginRecord, bool, error) {
		return machineRecord{}, accountRecord{}, login, false, err
	}

	account, err := getAccount(ctx, tx, `id = ?`, p.AccountID)
	if err != nil {
		return fail(loginRecord{}, err)
	}
	if account.Disabled {
		return fail(loginRecord{}, errDisabled)
	}
	login, err := getLoginQ(ctx, tx, p.LoginID)
	if err != nil {
		return fail(loginRecord{}, err)
	}
	machine, machineErr := getMachine(ctx, tx, `daemon_public_key = ?`, login.DaemonPublicKey)
	if machineErr != nil && !errors.Is(machineErr, errNotFound) {
		return fail(login, machineErr)
	}
	if login.Status != loginPending {
		if login.Status == loginComplete && login.AccountID == account.ID && machineErr == nil && machine.AccountID == account.ID {
			return machine, account, login, false, tx.Commit()
		}
		return fail(login, errNotPending)
	}
	if p.NowMS >= login.ExpiresAtMS {
		return fail(login, errNotPending)
	}
	routeMachine, err := getMachine(ctx, tx, `route_id = ?`, login.RouteID)
	if err == nil && routeMachine.DaemonPublicKey != login.DaemonPublicKey {
		return fail(login, errRouteConflict)
	}
	if err != nil && !errors.Is(err, errNotFound) {
		return fail(login, err)
	}

	created := false
	switch {
	case errors.Is(machineErr, errNotFound):
		if err := checkQuota(ctx, tx, account.ID, p.MaxMachines); err != nil {
			return fail(login, err)
		}
		machine, err = insertMachine(ctx, tx, completeLoginParams{
			Login: login, NowMS: p.NowMS, NewID: p.NewID, NewLabel: p.NewLabel,
		}, account.ID)
		if err != nil {
			return fail(login, err)
		}
		created = true
	case machine.AccountID != account.ID:
		return fail(login, errOtherAccount)
	default:
		machine.RouteID = login.RouteID
		machine.Name = login.MachineName
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE machines SET route_id = ?, name = ?, last_seen_at = ? WHERE id = ?`,
			machine.RouteID, machine.Name, p.NowMS, machine.ID,
		); err != nil {
			return fail(login, err)
		}
	}
	result, err := tx.ExecContext(
		ctx,
		`UPDATE logins SET status = ?, provider_handle = '', subject = ?, account_id = ? WHERE id = ? AND status = ?`,
		loginComplete, account.Subject, account.ID, login.ID, loginPending,
	)
	if err != nil {
		return fail(login, err)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		if err == nil {
			err = errNotPending
		}
		return fail(login, err)
	}
	if err := funnelFinish(ctx, tx, login.ID, loginComplete, "approve", false, p.NowMS); err != nil {
		return fail(login, err)
	}
	if err := tx.Commit(); err != nil {
		return fail(login, err)
	}
	login.Status, login.AccountID = loginComplete, account.ID
	return machine, account, login, created, nil
}
