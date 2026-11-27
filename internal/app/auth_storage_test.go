package app

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestInvitationRedemptionCreatesOneUserAndSessionAtomically(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().Unix()
	code := "ABCD-EFGH-JKLM-NPQR"
	inviteHash := authInviteCodeHash(code)
	if err := store.CreateAuthInvite(inviteHash, now-1, now+3600); err != nil {
		t.Fatal(err)
	}
	passwordHash, err := hashPassword("synthetic-account-password")
	if err != nil {
		t.Fatal(err)
	}

	const attempts = 12
	var wait sync.WaitGroup
	results := make(chan struct {
		username string
		err      error
	}, attempts)
	for index := 0; index < attempts; index++ {
		username := fmt.Sprintf("member_%02d", index)
		wait.Add(1)
		go func() {
			defer wait.Done()
			sessionHash := tokenHash("synthetic-session-" + username)
			err := store.RegisterUserWithInvite(inviteHash, username, passwordHash, sessionHash, now+3600, now)
			results <- struct {
				username string
				err      error
			}{username: username, err: err}
		}()
	}
	wait.Wait()
	close(results)
	var winner string
	successes := 0
	for result := range results {
		if result.err == nil {
			successes++
			winner = result.username
		} else if !errors.Is(result.err, errInvalidInvite) {
			t.Fatalf("unexpected concurrent signup error: %v", result.err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful invite redemptions = %d, want exactly one", successes)
	}
	var users, sessions, redeemed int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM auth_invites WHERE token_hash=? AND redeemed_at IS NOT NULL AND redeemed_by=?`, inviteHash, winner).Scan(&redeemed); err != nil {
		t.Fatal(err)
	}
	if users != 1 || sessions != 1 || redeemed != 1 {
		t.Fatalf("atomic redemption state users=%d sessions=%d redeemed=%d winner=%q", users, sessions, redeemed, winner)
	}
	var storedHash string
	if err := store.db.QueryRow(`SELECT token_hash FROM auth_invites LIMIT 1`).Scan(&storedHash); err != nil || storedHash != tokenHash(normalizeRecoveryCode(code)) {
		t.Fatalf("stored invitation hash=%q err=%v", storedHash, err)
	}
}

func TestInvitationConflictRollsBackAndExpirationIsEnforced(t *testing.T) {
	store := newTestStore(t)
	ownerHash, err := hashPassword("existing-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureUser("already_taken", ownerHash); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	code := "CDEF-GHJK-LMNP-QRST"
	inviteHash := authInviteCodeHash(code)
	if err := store.CreateAuthInvite(inviteHash, now-1, now+60); err != nil {
		t.Fatal(err)
	}
	passwordHash, err := hashPassword("new-account-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RegisterUserWithInvite(inviteHash, "already_taken", passwordHash, tokenHash("conflict-session"), now+60, now); !errors.Is(err, errUsernameExists) {
		t.Fatalf("duplicate username error=%v, want conflict", err)
	}
	if !store.AuthInviteValid(inviteHash, now) {
		t.Fatal("username conflict consumed its invitation")
	}
	if err := store.RegisterUserWithInvite(inviteHash, "new_member", passwordHash, tokenHash("valid-session"), now+60, now); err != nil {
		t.Fatalf("retry after username conflict: %v", err)
	}
	if err := store.CreateAuthInvite(tokenHash("expired-invite"), now-120, now-1); err != nil {
		t.Fatal(err)
	}
	if err := store.RegisterUserWithInvite(tokenHash("expired-invite"), "late_member", passwordHash, tokenHash("expired-session"), now+60, now); !errors.Is(err, errInvalidInvite) {
		t.Fatalf("expired invitation error=%v", err)
	}
	if store.AuthInviteValid(tokenHash("expired-invite"), now) {
		t.Fatal("expired invitation was considered valid")
	}
}

func TestGoogleIdentityUsesSubjectAndDoesNotLinkByEmail(t *testing.T) {
	store := newTestStore(t)
	ownerPassword, err := hashPassword("existing-local-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureUser("owner@example.com", ownerPassword); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	firstCode := tokenHash("first-google-invite")
	if err := store.CreateAuthInvite(firstCode, now-1, now+3600); err != nil {
		t.Fatal(err)
	}
	first, created, err := store.LoginGoogleIdentity("google-sub-1", "owner@example.com", "Google Owner", firstCode, "google_member_1", tokenHash("google-session-1"), now+3600, now)
	if err != nil || !created {
		t.Fatalf("first Google registration identity=%+v created=%t err=%v", first, created, err)
	}
	if first.Username == "owner@example.com" || first.HasPassword || first.Email != "owner@example.com" {
		t.Fatalf("Google account was linked by email or has unexpected fields: %+v", first)
	}
	if store.AuthInviteValid(tokenHash("unused-code"), now) {
		t.Fatal("unknown invitation was considered valid")
	}
	second, created, err := store.LoginGoogleIdentity("google-sub-1", "renamed@example.com", "New Display Name", "", "", tokenHash("google-session-2"), now+3600, now)
	if err != nil || created || second.Username != first.Username || second.Email != "renamed@example.com" {
		t.Fatalf("returning Google identity identity=%+v created=%t err=%v", second, created, err)
	}
	if _, _, err := store.LoginGoogleIdentity("google-sub-2", "owner@example.com", "Different Subject", "", "", tokenHash("google-session-3"), now+3600, now); !errors.Is(err, errInviteRequired) {
		t.Fatalf("different subject without invite error=%v, want invite required", err)
	}
	secondCode := tokenHash("second-google-invite")
	if err := store.CreateAuthInvite(secondCode, now-1, now+3600); err != nil {
		t.Fatal(err)
	}
	third, created, err := store.LoginGoogleIdentity("google-sub-2", "owner@example.com", "Different Subject", secondCode, "google_member_2", tokenHash("google-session-4"), now+3600, now)
	if err != nil || !created || third.Username == first.Username || third.Username == "owner@example.com" {
		t.Fatalf("second Google subject identity=%+v created=%t err=%v", third, created, err)
	}
}

func TestLegacyBootstrapPasswordRetirementIsOneTimeAndInvalidatesCredentials(t *testing.T) {
	store := newTestStore(t)
	legacyHash, err := hashPassword(legacyBootstrapPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureUser(bootstrapUsername, legacyHash); err != nil {
		t.Fatal(err)
	}
	oldSession := tokenHash("old-bootstrap-session")
	if err := store.CreateSession(oldSession, bootstrapUsername, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	oldRecovery := recoveryCodeHash("ABCD-EFGH-JKLM-NPQR")
	if err := store.CreateRecoveryCode(bootstrapUsername, oldRecovery, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	replacementPassword := "unexposed-random-placeholder"
	replacementHash, err := hashPassword(replacementPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RetireLegacyBootstrapPassword(bootstrapUsername, legacyBootstrapPassword, replacementHash); err != nil {
		t.Fatal(err)
	}
	passwordHash, mustChange, err := store.UserAuthentication(bootstrapUsername)
	if err != nil || !mustChange || checkPassword(passwordHash, legacyBootstrapPassword) || !checkPassword(passwordHash, replacementPassword) {
		t.Fatalf("legacy password retirement hash=%q must_change=%t err=%v", passwordHash, mustChange, err)
	}
	if _, _, err := store.SessionUser(oldSession, time.Now().Unix()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old session survived password retirement: %v", err)
	}
	if consumed, err := store.ConsumeRecoveryCode(bootstrapUsername, oldRecovery, replacementHash, time.Now().Unix()); err != nil || consumed {
		t.Fatalf("old recovery code survived password retirement: consumed=%t err=%v", consumed, err)
	}
	secondReplacement, err := hashPassword("different-placeholder")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RetireLegacyBootstrapPassword(bootstrapUsername, legacyBootstrapPassword, secondReplacement); err != nil {
		t.Fatal(err)
	}
	passwordHashAfter, _, err := store.UserAuthentication(bootstrapUsername)
	if err != nil || passwordHashAfter != passwordHash {
		t.Fatalf("bootstrap migration was not idempotent: hash=%q err=%v", passwordHashAfter, err)
	}
}

func TestLegacyBootstrapMigrationPreservesChangedPasswordAndSession(t *testing.T) {
	store := newTestStore(t)
	initialHash, err := hashPassword("temporary-installed-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureUser(bootstrapUsername, initialHash); err != nil {
		t.Fatal(err)
	}
	changedHash, err := hashPassword("changed-user-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ChangePassword(bootstrapUsername, changedHash); err != nil {
		t.Fatal(err)
	}
	session := tokenHash("preserved-session")
	if err := store.CreateSession(session, bootstrapUsername, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	replacement, err := hashPassword("new-placeholder")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RetireLegacyBootstrapPassword(bootstrapUsername, legacyBootstrapPassword, replacement); err != nil {
		t.Fatal(err)
	}
	storedHash, mustChange, err := store.UserAuthentication(bootstrapUsername)
	if err != nil || mustChange || storedHash != changedHash || !checkPassword(storedHash, "changed-user-password") {
		t.Fatalf("changed credential was not preserved: hash=%q must_change=%t err=%v", storedHash, mustChange, err)
	}
	if _, _, err := store.SessionUser(session, time.Now().Unix()); err != nil {
		t.Fatalf("valid user session was invalidated: %v", err)
	}
}

func TestGoogleOnlyAccountsCannotReceivePasswordRecoveryCodes(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.db.Exec(`INSERT INTO users(username,password_hash,must_change_password,updated_at) VALUES('google_only','',0,unixepoch())`); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRecoveryCode("google_only", recoveryCodeHash("ABCD-EFGH-JKLM-NPQR"), time.Now().Add(time.Minute).Unix()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("recovery code issuance error=%v, want no password account", err)
	}
}

func TestRuntimeCommandArguments(t *testing.T) {
	tests := []struct {
		args       []string
		mode, user string
		wantValid  bool
	}{
		{args: nil, mode: "", user: bootstrapUsername, wantValid: true},
		{args: []string{"storage-path"}, mode: "storage-path", user: bootstrapUsername, wantValid: true},
		{args: []string{"invite-code"}, mode: "invite-code", user: bootstrapUsername, wantValid: true},
		{args: []string{"recovery-code"}, mode: "recovery-code", user: bootstrapUsername, wantValid: true},
		{args: []string{"recovery-code", "  member  "}, mode: "recovery-code", user: "member", wantValid: true},
		{args: []string{"storage-path", "extra"}, user: bootstrapUsername, wantValid: false},
		{args: []string{"invite-code", "extra"}, user: bootstrapUsername, wantValid: false},
		{args: []string{"recovery-code", "extra", "excess"}, user: bootstrapUsername, wantValid: false},
		{args: []string{"recovery-code", "  "}, user: bootstrapUsername, wantValid: false},
	}
	for _, test := range tests {
		mode, username, ok := parseRuntimeCommand(test.args)
		if ok != test.wantValid || mode != test.mode || username != test.user {
			t.Fatalf("parseRuntimeCommand(%v) = (%q,%q,%t), want (%q,%q,%t)", test.args, mode, username, ok, test.mode, test.user, test.wantValid)
		}
	}
}
