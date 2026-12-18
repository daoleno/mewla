package account

import (
	"context"
	"strings"
)

// pendingByUserCode is the open sign-in a code names on the sign-in page.
func (s *Store) pendingByUserCode(ctx context.Context, userCode string, nowMS int64) (loginRecord, error) {
	login, err := getLoginWhere(ctx, s.db, `user_code = ? AND status = '`+loginPending+`' ORDER BY created_at DESC LIMIT 1`, userCode)
	if err != nil {
		return loginRecord{}, err
	}
	if nowMS >= login.ExpiresAtMS {
		return loginRecord{}, errNotFound
	}
	return login, nil
}

// loginByState is the sign-in a browser's Google or Apple return names.
func (s *Store) loginByState(ctx context.Context, state string) (loginRecord, error) {
	if strings.TrimSpace(state) == "" {
		return loginRecord{}, errNotFound
	}
	return getLoginWhere(ctx, s.db, `oidc_state = ?`, state)
}

// startBrowserSignIn keeps a browser sign-in's state, secret and cookie hash
// on a pending login; a newer one replaces an older one.
func (s *Store) startBrowserSignIn(ctx context.Context, id, state, secret, browserHash string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE logins SET oidc_state = ?, oidc_secret = ?, browser_hash = ? WHERE id = ? AND status = ?`,
		state, secret, browserHash, id, loginPending)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// endBrowserSignIn forgets a browser sign-in's state so its return is used once.
func (s *Store) endBrowserSignIn(ctx context.Context, id, state string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE logins SET oidc_state = '', oidc_secret = '' WHERE id = ? AND oidc_state = ?`, id, state)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// setEmailCode records a code sent for a pending login: the address, the
// code's hash and expiry; wrong tries start over. False when the login has
// sent as many codes as it may.
func (s *Store) setEmailCode(ctx context.Context, id, email, hash string, expiresAtMS int64, maxSends int) (bool, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE logins SET email = ?, code_hash = ?, code_expires_at_ms = ?, code_attempts = 0, code_sends = code_sends + 1
		WHERE id = ? AND status = ? AND code_sends < ?`,
		email, hash, expiresAtMS, id, loginPending, maxSends)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// countCodeAttempt counts one try of a code and reports the tries so far.
func (s *Store) countCodeAttempt(ctx context.Context, id string) (int, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE logins SET code_attempts = code_attempts + 1 WHERE id = ?`, id); err != nil {
		return 0, err
	}
	var attempts int
	err := s.db.QueryRowContext(ctx, `SELECT code_attempts FROM logins WHERE id = ?`, id).Scan(&attempts)
	return attempts, err
}

// dropEmailCode ends a code (used up or tried too often).
func (s *Store) dropEmailCode(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE logins SET code_hash = '', code_expires_at_ms = 0 WHERE id = ?`, id)
	return err
}
