package app

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"modernc.org/sqlite"
	"strings"
	"time"
)

const (
	authInviteLifetime      = 24 * time.Hour
	googleAuthFlowLifetime  = 10 * time.Minute
	bootstrapUsername       = "sujanshrestha"
	legacyBootstrapPassword = "Sujan@123"
)

var (
	errInvalidInvite          = errors.New("invalid or expired invitation code")
	errInviteRequired         = errors.New("an invitation code is required")
	errUsernameExists         = errors.New("username is already in use")
	errGoogleIdentityConflict = errors.New("Google identity is already connected")
	errInvalidGoogleFlow      = errors.New("invalid or expired Google sign-in flow")
	errGoogleFlowLimit        = errors.New("too many pending Google sign-in attempts")
)

// GoogleAuthFlow contains only hashes or encrypted values for short-lived
// browser-bound OIDC state. Raw state, nonce, invitation, and verifier values
// are never persisted.
type GoogleAuthFlow struct {
	StateHash         string
	BindingHash       string
	NonceHash         string
	EncryptedVerifier string
	InviteHash        string
	ClientID          string
	RedirectURI       string
	Signup            bool
	ExpiresAt         int64
}

func (s *Store) migrateAuth() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS auth_invites (
			token_hash TEXT PRIMARY KEY,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			redeemed_at INTEGER,
			redeemed_by TEXT REFERENCES users(username) ON DELETE SET NULL
		);
		CREATE INDEX IF NOT EXISTS auth_invites_expiry ON auth_invites(expires_at,redeemed_at);
		CREATE TABLE IF NOT EXISTS google_identities (
			google_sub TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE REFERENCES users(username) ON DELETE CASCADE,
			email TEXT NOT NULL,
			display_name TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS google_auth_flows (
			state_hash TEXT PRIMARY KEY,
			binding_hash TEXT NOT NULL,
			nonce_hash TEXT NOT NULL,
			encrypted_verifier TEXT NOT NULL,
			invite_hash TEXT NOT NULL DEFAULT '',
			client_id TEXT NOT NULL,
			redirect_uri TEXT NOT NULL,
			signup INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		);
		DELETE FROM google_auth_flows WHERE expires_at <= unixepoch();
		DELETE FROM auth_invites WHERE expires_at <= unixepoch() AND redeemed_at IS NULL;
	`)
	if err != nil {
		return fmt.Errorf("initialize authentication storage: %w", err)
	}
	return nil
}

func (s *Store) CreateAuthInvite(tokenHash string, createdAt, expiresAt int64) error {
	if tokenHash == "" || expiresAt <= createdAt {
		return errors.New("invalid invitation code")
	}
	_, err := s.db.Exec(`INSERT INTO auth_invites(token_hash,created_at,expires_at) VALUES(?,?,?)`, tokenHash, createdAt, expiresAt)
	return err
}

func authInviteCodeHash(code string) string {
	normalized := normalizeRecoveryCode(code)
	if len(normalized) != 16 {
		return ""
	}
	for _, character := range normalized {
		if !strings.ContainsRune(recoveryAlphabet, character) {
			return ""
		}
	}
	return tokenHash(normalized)
}

func (s *Store) AuthInviteValid(tokenHash string, now int64) bool {
	if tokenHash == "" {
		return false
	}
	var count int
	err := s.db.QueryRow(`SELECT 1 FROM auth_invites WHERE token_hash=? AND redeemed_at IS NULL AND expires_at>?`, tokenHash, now).Scan(&count)
	return err == nil
}

func (s *Store) InsertGoogleAuthFlow(flow GoogleAuthFlow, now int64) error {
	if flow.StateHash == "" || flow.BindingHash == "" || flow.NonceHash == "" || flow.EncryptedVerifier == "" || flow.ClientID == "" || flow.RedirectURI == "" || flow.ExpiresAt <= now {
		return errors.New("invalid Google sign-in flow")
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM google_auth_flows WHERE expires_at<=?`, now); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM google_auth_flows`).Scan(&count); err != nil {
		return err
	}
	if count >= 1000 {
		return errGoogleFlowLimit
	}
	_, err = tx.Exec(`INSERT INTO google_auth_flows(state_hash,binding_hash,nonce_hash,encrypted_verifier,invite_hash,client_id,redirect_uri,signup,created_at,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, flow.StateHash, flow.BindingHash, flow.NonceHash, flow.EncryptedVerifier, flow.InviteHash, flow.ClientID, flow.RedirectURI, flow.Signup, now, flow.ExpiresAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ConsumeGoogleAuthFlow(stateHash, bindingHash string, now int64) (GoogleAuthFlow, error) {
	if stateHash == "" || bindingHash == "" {
		return GoogleAuthFlow{}, errInvalidGoogleFlow
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return GoogleAuthFlow{}, err
	}
	defer tx.Rollback()
	var flow GoogleAuthFlow
	var signup int
	err = tx.QueryRow(`SELECT state_hash,binding_hash,nonce_hash,encrypted_verifier,invite_hash,client_id,redirect_uri,signup,expires_at
		FROM google_auth_flows WHERE state_hash=?`, stateHash).
		Scan(&flow.StateHash, &flow.BindingHash, &flow.NonceHash, &flow.EncryptedVerifier, &flow.InviteHash, &flow.ClientID, &flow.RedirectURI, &signup, &flow.ExpiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return GoogleAuthFlow{}, errInvalidGoogleFlow
		}
		return GoogleAuthFlow{}, err
	}
	if subtle.ConstantTimeCompare([]byte(flow.BindingHash), []byte(bindingHash)) != 1 || flow.ExpiresAt <= now {
		return GoogleAuthFlow{}, errInvalidGoogleFlow
	}
	flow.Signup = signup != 0
	result, err := tx.Exec(`DELETE FROM google_auth_flows WHERE state_hash=? AND binding_hash=? AND expires_at>?`, stateHash, bindingHash, now)
	if err != nil {
		return GoogleAuthFlow{}, err
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return GoogleAuthFlow{}, errInvalidGoogleFlow
	}
	if err := tx.Commit(); err != nil {
		return GoogleAuthFlow{}, err
	}
	return flow, nil
}

func (s *Store) RegisterUserWithInvite(inviteHash, username, passwordHash, sessionHash string, sessionExpiresAt, now int64) error {
	if inviteHash == "" || username == "" || passwordHash == "" || sessionHash == "" || sessionExpiresAt <= now {
		return errInvalidInvite
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE auth_invites SET redeemed_at=? WHERE token_hash=? AND redeemed_at IS NULL AND expires_at>?`, now, inviteHash, now)
	if err != nil {
		return err
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return errInvalidInvite
	}
	if _, err := tx.Exec(`INSERT INTO users(username,password_hash,must_change_password,updated_at) VALUES(?,?,0,?)`, username, passwordHash, now); err != nil {
		if isSQLiteUniqueError(err) {
			return errUsernameExists
		}
		return err
	}
	if _, err := tx.Exec(`INSERT INTO sessions(token_hash,username,expires_at) VALUES(?,?,?)`, sessionHash, username, sessionExpiresAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE auth_invites SET redeemed_by=? WHERE token_hash=?`, username, inviteHash); err != nil {
		return err
	}
	return tx.Commit()
}

// LoginGoogleIdentity either signs in a subject already linked to a Google
// identity or consumes an invitation and atomically creates a new Google-only
// account, identity mapping, and application session. Email is profile data;
// it is deliberately never used to link accounts.
func (s *Store) LoginGoogleIdentity(googleSub, email, displayName, inviteHash, username, sessionHash string, sessionExpiresAt, now int64) (SessionIdentity, bool, error) {
	if googleSub == "" || email == "" || sessionHash == "" || sessionExpiresAt <= now {
		return SessionIdentity{}, false, errors.New("invalid Google identity")
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return SessionIdentity{}, false, err
	}
	defer tx.Rollback()

	var identity SessionIdentity
	err = tx.QueryRow(`SELECT u.username,u.must_change_password,(length(u.password_hash)>0),g.email,g.display_name
		FROM google_identities g JOIN users u ON u.username=g.username WHERE g.google_sub=?`, googleSub).
		Scan(&identity.Username, &identity.MustChangePassword, &identity.HasPassword, &identity.Email, &identity.DisplayName)
	if err == nil {
		if _, err = tx.Exec(`UPDATE google_identities SET email=?,display_name=?,updated_at=? WHERE google_sub=?`, email, displayName, now, googleSub); err != nil {
			return SessionIdentity{}, false, err
		}
		identity.Email, identity.DisplayName = email, displayName
		if _, err = tx.Exec(`INSERT INTO sessions(token_hash,username,expires_at) VALUES(?,?,?)`, sessionHash, identity.Username, sessionExpiresAt); err != nil {
			return SessionIdentity{}, false, err
		}
		if err = tx.Commit(); err != nil {
			return SessionIdentity{}, false, err
		}
		return identity, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SessionIdentity{}, false, err
	}
	if inviteHash == "" {
		return SessionIdentity{}, false, errInviteRequired
	}
	if username == "" {
		return SessionIdentity{}, false, errors.New("Google account username is required")
	}
	result, err := tx.Exec(`UPDATE auth_invites SET redeemed_at=? WHERE token_hash=? AND redeemed_at IS NULL AND expires_at>?`, now, inviteHash, now)
	if err != nil {
		return SessionIdentity{}, false, err
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return SessionIdentity{}, false, errInvalidInvite
	}
	if _, err := tx.Exec(`INSERT INTO users(username,password_hash,must_change_password,updated_at) VALUES(?,'',0,?)`, username, now); err != nil {
		if isSQLiteUniqueError(err) {
			return SessionIdentity{}, false, errUsernameExists
		}
		return SessionIdentity{}, false, err
	}
	if _, err := tx.Exec(`INSERT INTO google_identities(google_sub,username,email,display_name,created_at,updated_at) VALUES(?,?,?,?,?,?)`, googleSub, username, email, displayName, now, now); err != nil {
		if isSQLiteUniqueError(err) {
			return SessionIdentity{}, false, errGoogleIdentityConflict
		}
		return SessionIdentity{}, false, err
	}
	if _, err := tx.Exec(`INSERT INTO sessions(token_hash,username,expires_at) VALUES(?,?,?)`, sessionHash, username, sessionExpiresAt); err != nil {
		return SessionIdentity{}, false, err
	}
	if _, err := tx.Exec(`UPDATE auth_invites SET redeemed_by=? WHERE token_hash=?`, username, inviteHash); err != nil {
		return SessionIdentity{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SessionIdentity{}, false, err
	}
	return SessionIdentity{Username: username, HasPassword: false, Email: email, DisplayName: displayName}, true, nil
}

// RetireLegacyBootstrapPassword is a one-time compatibility migration for
// databases created before password login was exposed. New installs receive a
// random placeholder from Run and never receive the historical credential.
func (s *Store) RetireLegacyBootstrapPassword(username, legacyPassword, replacementHash string) error {
	if username == "" || replacementHash == "" {
		return errors.New("invalid bootstrap password migration")
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var completed string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key='auth_legacy_bootstrap_retired'`).Scan(&completed)
	if err == nil {
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var currentHash string
	err = tx.QueryRow(`SELECT password_hash FROM users WHERE username=?`, username).Scan(&currentHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && checkPassword(currentHash, legacyPassword) {
		result, updateErr := tx.Exec(`UPDATE users SET password_hash=?,must_change_password=1,updated_at=unixepoch() WHERE username=? AND password_hash=?`, replacementHash, username, currentHash)
		if updateErr != nil {
			return updateErr
		}
		if rows, _ := result.RowsAffected(); rows == 1 {
			if _, err = tx.Exec(`DELETE FROM sessions WHERE username=?`, username); err != nil {
				return err
			}
			if _, err = tx.Exec(`DELETE FROM password_recovery_codes WHERE username=?`, username); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('auth_legacy_bootstrap_retired','1',unixepoch())`); err != nil {
		return err
	}
	return tx.Commit()
}

func isSQLiteUniqueError(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	const (
		sqliteConstraintPrimaryKey = 1555
		sqliteConstraintUnique     = 2067
	)
	return sqliteErr.Code() == sqliteConstraintPrimaryKey || sqliteErr.Code() == sqliteConstraintUnique
}
