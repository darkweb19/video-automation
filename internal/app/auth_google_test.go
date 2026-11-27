package app

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

const (
	syntheticGoogleClientID     = "synthetic-google-client.apps.exampleusercontent.com"
	syntheticGoogleClientSecret = "synthetic-google-secret"
	syntheticGoogleKeyID        = "synthetic-google-signing-key"
)

type syntheticGoogleCode struct {
	idToken          string
	challenge        string
	expectedRedirect string
}

type syntheticGoogleOIDC struct {
	mu                sync.Mutex
	privateKey        *rsa.PrivateKey
	codes             map[string]syntheticGoogleCode
	tokenCalls        int
	jwksCalls         int
	discoveryCalls    int
	invalidTokenForms int
}

type googleAuthTestFixture struct {
	server   *httptest.Server
	store    *Store
	app      *dashboardApp
	handler  http.Handler
	provider *syntheticGoogleOIDC
}

func newGoogleAuthTestFixture(t *testing.T) *googleAuthTestFixture {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := &syntheticGoogleOIDC{privateKey: privateKey, codes: make(map[string]syntheticGoogleCode)}
	server := httptest.NewServer(provider)
	t.Cleanup(server.Close)
	store := newTestStore(t)
	security, err := NewSecurity(store)
	if err != nil {
		t.Fatal(err)
	}
	app := &dashboardApp{
		store:                 store,
		security:              security,
		logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		googleAuth:            googleAuthConfig{clientID: syntheticGoogleClientID, clientSecret: syntheticGoogleClientSecret, baseURL: server.URL},
		googleOIDCEndpoints:   &googleOIDCEndpoints{issuer: server.URL, authorizeURL: "https://accounts.google.com/o/oauth2/v2/auth", tokenURL: server.URL + "/token", userInfoURL: server.URL + "/userinfo", jwksURL: server.URL + "/jwks"},
		googleOAuthHTTPClient: &http.Client{Timeout: googleAuthHTTPTimeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
		googleStartLimiter:    newGoogleAuthStartLimiter(),
		limiter:               newLoginThrottle(),
		recoveryLimiter:       newLoginThrottle(),
	}
	handler := newDashboardHandler(app)
	return &googleAuthTestFixture{server: server, store: store, app: app, handler: handler, provider: provider}
}

func (f *googleAuthTestFixture) start(t *testing.T, inviteCode string, remoteAddr string) (string, string, string, *http.Cookie, string) {
	t.Helper()
	body := "{}"
	if inviteCode != "" {
		encoded, err := json.Marshal(map[string]string{"invite_code": inviteCode})
		if err != nil {
			t.Fatal(err)
		}
		body = string(encoded)
	}
	request := httptest.NewRequest(http.MethodPost, f.server.URL+"/api/auth/google/start", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", f.server.URL)
	request.RemoteAddr = remoteAddr
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("Google start = %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		AuthorizationURL string `json:"authorization_url"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode Google start: %v", err)
	}
	parsed, err := url.Parse(response.AuthorizationURL)
	if err != nil {
		t.Fatalf("parse Google URL: %v", err)
	}
	query := parsed.Query()
	state, nonce := query.Get("state"), query.Get("nonce")
	if parsed.Scheme != "https" || parsed.Host != "accounts.google.com" || parsed.Path != "/o/oauth2/v2/auth" || query.Get("client_id") != syntheticGoogleClientID || query.Get("redirect_uri") != f.server.URL+googleAuthCallbackPath || query.Get("response_type") != "code" || query.Get("code_challenge_method") != "S256" || query.Get("scope") != "openid email profile" || state == "" || len(nonce) < 32 || query.Get("code_challenge") == "" {
		t.Fatalf("Google authorization request has unexpected fields: %v", query)
	}
	if inviteCode != "" && strings.Contains(response.AuthorizationURL, inviteCode) {
		t.Fatal("Google authorization URL exposed the invitation code")
	}
	cookieName := googleAuthCookieName(tokenHash(state))
	var binding *http.Cookie
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == cookieName {
			copy := *cookie
			binding = &copy
		}
	}
	if binding == nil || binding.Path != googleAuthCallbackPath || !binding.HttpOnly || binding.SameSite != http.SameSiteLaxMode || binding.MaxAge != int(googleAuthFlowLifetime.Seconds()) || binding.Secure {
		t.Fatalf("Google state binding cookie is invalid: %#v", binding)
	}
	return state, nonce, query.Get("code_challenge"), binding, response.AuthorizationURL
}

func (f *googleAuthTestFixture) issueCode(t *testing.T, code, nonce, challenge, sub, email, name string, expires time.Time, audience string, verified bool) {
	t.Helper()
	claims := map[string]any{
		"iss":            f.server.URL,
		"sub":            sub,
		"aud":            audience,
		"exp":            expires.Unix(),
		"iat":            time.Now().Add(-time.Minute).Unix(),
		"nonce":          nonce,
		"email":          email,
		"email_verified": verified,
		"name":           name,
	}
	encoded, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	options := (&jose.SignerOptions{}).WithType("JWT").WithHeader(jose.HeaderKey("kid"), syntheticGoogleKeyID)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.provider.privateKey}, options)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := signer.Sign(encoded)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	f.provider.mu.Lock()
	f.provider.codes[code] = syntheticGoogleCode{idToken: raw, challenge: challenge, expectedRedirect: f.server.URL + googleAuthCallbackPath}
	f.provider.mu.Unlock()
}

func (f *googleAuthTestFixture) callback(state string, binding *http.Cookie, code string) *httptest.ResponseRecorder {
	target := f.server.URL + googleAuthCallbackPath + "?" + url.Values{"state": {state}, "code": {code}}.Encode()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	if binding != nil {
		request.AddCookie(binding)
	}
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, request)
	return response
}

func (f *syntheticGoogleOIDC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/token":
		f.mu.Lock()
		f.tokenCalls++
		f.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		code, ok := f.codes[r.Form.Get("code")]
		f.mu.Unlock()
		if !ok || r.Form.Get("client_id") != syntheticGoogleClientID || r.Form.Get("client_secret") != syntheticGoogleClientSecret || r.Form.Get("redirect_uri") != code.expectedRedirect || pkceChallenge(r.Form.Get("code_verifier")) != code.challenge || r.Form.Get("grant_type") != "authorization_code" {
			f.mu.Lock()
			f.invalidTokenForms++
			f.mu.Unlock()
			http.Error(w, "invalid token exchange", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "synthetic-access-token", "token_type": "Bearer", "expires_in": 3600, "id_token": code.idToken})
	case "/jwks":
		f.mu.Lock()
		f.jwksCalls++
		f.mu.Unlock()
		set := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.privateKey.PublicKey, KeyID: syntheticGoogleKeyID, Algorithm: "RS256", Use: "sig"}}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(set)
	case "/.well-known/openid-configuration":
		f.mu.Lock()
		f.discoveryCalls++
		f.mu.Unlock()
		http.Error(w, "discovery must not be used", http.StatusInternalServerError)
	default:
		http.NotFound(w, r)
	}
}

func TestGoogleOIDCRegistrationAndReturningLogin(t *testing.T) {
	f := newGoogleAuthTestFixture(t)
	inviteCode := "ABCD-EFGH-JKLM-NPQR"
	now := time.Now()
	inviteHash := authInviteCodeHash(inviteCode)
	if err := f.store.CreateAuthInvite(inviteHash, now.Unix(), now.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	state, nonce, challenge, binding, authURL := f.start(t, inviteCode, "127.0.0.1:23001")
	code := "first-auth-code"
	f.issueCode(t, code, nonce, challenge, "google-subject-1", "member@example.com", "Frame Member", now.Add(5*time.Minute), syntheticGoogleClientID, true)
	callback := f.callback(state, binding, code)
	if callback.Code != http.StatusSeeOther || callback.Header().Get("Location") != "/studio" {
		t.Fatalf("Google signup callback = %d location %q body %q", callback.Code, callback.Header().Get("Location"), callback.Body.String())
	}
	var sessionCookieValue *http.Cookie
	var clearedBinding bool
	for _, cookie := range callback.Result().Cookies() {
		if cookie.Name == sessionCookie {
			copy := *cookie
			sessionCookieValue = &copy
		}
		if cookie.Name == binding.Name && cookie.Value == "" && cookie.MaxAge < 0 && cookie.Path == googleAuthCallbackPath {
			clearedBinding = true
		}
	}
	if !clearedBinding || sessionCookieValue == nil || !sessionCookieValue.HttpOnly || sessionCookieValue.SameSite != http.SameSiteStrictMode || sessionCookieValue.Secure {
		t.Fatalf("Google callback cookies are not correctly scoped: %#v", callback.Result().Cookies())
	}
	var username, email, displayName string
	var passwordHash string
	if err := f.store.db.QueryRow(`SELECT u.username,u.password_hash,g.email,g.display_name FROM users u JOIN google_identities g ON g.username=u.username WHERE g.google_sub=?`, "google-subject-1").Scan(&username, &passwordHash, &email, &displayName); err != nil {
		t.Fatal(err)
	}
	if username == "" || email != "member@example.com" || displayName != "Frame Member" || passwordHash != "" || f.store.AuthInviteValid(inviteHash, time.Now().Unix()) {
		t.Fatalf("Google account state username=%q passwordHash=%q email=%q display=%q inviteValid=%t authURL=%q", username, passwordHash, email, displayName, f.store.AuthInviteValid(inviteHash, time.Now().Unix()), authURL)
	}
	sessionRequest := httptest.NewRequest(http.MethodGet, f.server.URL+"/api/session", nil)
	sessionRequest.AddCookie(sessionCookieValue)
	sessionResponse := httptest.NewRecorder()
	f.handler.ServeHTTP(sessionResponse, sessionRequest)
	var sessionData map[string]any
	if sessionResponse.Code != http.StatusOK || json.Unmarshal(sessionResponse.Body.Bytes(), &sessionData) != nil || sessionData["username"] != username || sessionData["display_name"] != "Frame Member" || sessionData["email"] != "member@example.com" || sessionData["has_password"] != false {
		t.Fatalf("Google session response = %d %s", sessionResponse.Code, sessionResponse.Body.String())
	}
	if _, _, err := f.store.SessionUser(tokenHash(sessionCookieValue.Value), time.Now().Unix()); err != nil {
		t.Fatalf("Google session cookie did not establish a session: %v", err)
	}
	replay := f.callback(state, binding, code)
	replayURL, err := url.Parse(replay.Header().Get("Location"))
	if replay.Code != http.StatusSeeOther || err != nil || replayURL.Path != "/login" || replayURL.Query().Get("google_error") != "invalid" {
		t.Fatalf("replayed Google callback = %d location %q", replay.Code, replay.Header().Get("Location"))
	}
	if f.provider.invalidTokenForms != 0 || f.provider.discoveryCalls != 0 {
		t.Fatalf("fake provider invalid token forms=%d discovery calls=%d", f.provider.invalidTokenForms, f.provider.discoveryCalls)
	}

	loginState, loginNonce, loginChallenge, loginBinding, _ := f.start(t, "", "127.0.0.1:23001")
	loginCode := "returning-auth-code"
	f.issueCode(t, loginCode, loginNonce, loginChallenge, "google-subject-1", "renamed@example.com", "Updated Name", time.Now().Add(5*time.Minute), syntheticGoogleClientID, true)
	loginCallback := f.callback(loginState, loginBinding, loginCode)
	if loginCallback.Code != http.StatusSeeOther || loginCallback.Header().Get("Location") != "/studio" {
		t.Fatalf("returning Google callback = %d %q %s", loginCallback.Code, loginCallback.Header().Get("Location"), loginCallback.Body.String())
	}
	var mappedUsername, mappedEmail, mappedName string
	if err := f.store.db.QueryRow(`SELECT username,email,display_name FROM google_identities WHERE google_sub=?`, "google-subject-1").Scan(&mappedUsername, &mappedEmail, &mappedName); err != nil {
		t.Fatal(err)
	}
	if mappedUsername != username || mappedEmail != "renamed@example.com" || mappedName != "Updated Name" {
		t.Fatalf("returning identity mapping username=%q email=%q display=%q", mappedUsername, mappedEmail, mappedName)
	}
}

func TestGoogleOIDCRequiresInvitationForNewSubject(t *testing.T) {
	f := newGoogleAuthTestFixture(t)
	state, nonce, challenge, binding, _ := f.start(t, "", "127.0.0.1:23002")
	code := "uninvited-auth-code"
	f.issueCode(t, code, nonce, challenge, "uninvited-subject", "new@example.com", "New Member", time.Now().Add(5*time.Minute), syntheticGoogleClientID, true)
	response := f.callback(state, binding, code)
	location, err := url.Parse(response.Header().Get("Location"))
	if response.Code != http.StatusSeeOther || err != nil || location.Path != "/signup" || location.Query().Get("google_error") != "invite_required" {
		t.Fatalf("new Google account without invite = %d location %q", response.Code, response.Header().Get("Location"))
	}
	var count int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM google_identities`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("uninvited Google account count=%d err=%v", count, err)
	}
}

func TestGoogleOIDCRejectsInvalidIDTokens(t *testing.T) {
	tests := []struct {
		name     string
		audience string
		expires  time.Time
		nonce    string
		verified bool
	}{
		{name: "wrong audience", audience: "another-client", expires: time.Now().Add(5 * time.Minute), verified: true},
		{name: "expired", audience: syntheticGoogleClientID, expires: time.Now().Add(-time.Minute), verified: true},
		{name: "wrong nonce", audience: syntheticGoogleClientID, expires: time.Now().Add(5 * time.Minute), nonce: "attacker-controlled", verified: true},
		{name: "unverified email", audience: syntheticGoogleClientID, expires: time.Now().Add(5 * time.Minute), verified: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newGoogleAuthTestFixture(t)
			state, nonce, challenge, binding, _ := f.start(t, "", "127.0.0.1:23003")
			code := "invalid-" + strings.ReplaceAll(test.name, " ", "-")
			if test.nonce == "" {
				test.nonce = nonce
			}
			f.issueCode(t, code, test.nonce, challenge, "invalid-subject", "unverified@example.com", "Invalid", test.expires, test.audience, test.verified)
			response := f.callback(state, binding, code)
			location, err := url.Parse(response.Header().Get("Location"))
			if response.Code != http.StatusSeeOther || err != nil || location.Query().Get("google_error") != "invalid" {
				t.Fatalf("invalid OIDC token callback = %d %q", response.Code, response.Header().Get("Location"))
			}
			var sessions, accounts int
			if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil {
				t.Fatal(err)
			}
			if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&accounts); err != nil {
				t.Fatal(err)
			}
			if sessions != 0 || accounts != 0 {
				t.Fatalf("invalid token created state: sessions=%d accounts=%d", sessions, accounts)
			}
		})
	}
}

func TestGoogleOIDCCookiesAreIndependentAndBindingMismatchDoesNotConsumeFlow(t *testing.T) {
	f := newGoogleAuthTestFixture(t)
	stateOne, nonceOne, challengeOne, cookieOne, _ := f.start(t, "", "127.0.0.1:23004")
	stateTwo, nonceTwo, challengeTwo, cookieTwo, _ := f.start(t, "", "127.0.0.1:23004")
	if cookieOne.Name == cookieTwo.Name {
		t.Fatalf("parallel Google flows share a browser cookie: %q", cookieOne.Name)
	}
	wrongBinding := f.callback(stateOne, cookieTwo, "unused-code")
	if wrongBinding.Code != http.StatusSeeOther || !strings.Contains(wrongBinding.Header().Get("Location"), "google_error=invalid") {
		t.Fatalf("mismatched flow cookie response=%d %q", wrongBinding.Code, wrongBinding.Header().Get("Location"))
	}
	for _, cookie := range wrongBinding.Result().Cookies() {
		if cookie.Name == cookieOne.Name || cookie.Name == cookieTwo.Name {
			t.Fatalf("mismatched flow cleared a pending cookie: %#v", cookie)
		}
	}
	var flows int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM google_auth_flows`).Scan(&flows); err != nil || flows != 2 {
		t.Fatalf("mismatched flow count=%d err=%v, want 2", flows, err)
	}
	codeOne, codeTwo := "independent-code-one", "independent-code-two"
	f.issueCode(t, codeOne, nonceOne, challengeOne, "first-subject", "first@example.com", "First", time.Now().Add(5*time.Minute), syntheticGoogleClientID, true)
	f.issueCode(t, codeTwo, nonceTwo, challengeTwo, "second-subject", "second@example.com", "Second", time.Now().Add(5*time.Minute), syntheticGoogleClientID, true)
	responseOne := f.callback(stateOne, cookieOne, codeOne)
	responseTwo := f.callback(stateTwo, cookieTwo, codeTwo)
	for index, response := range []*httptest.ResponseRecorder{responseOne, responseTwo} {
		if response.Code != http.StatusSeeOther || !strings.Contains(response.Header().Get("Location"), "google_error=invite_required") {
			t.Fatalf("uninvited parallel callback %d = %d %q", index, response.Code, response.Header().Get("Location"))
		}
	}
	if f.provider.discoveryCalls != 0 || f.provider.invalidTokenForms != 0 {
		t.Fatalf("unexpected discovery=%d invalid token forms=%d", f.provider.discoveryCalls, f.provider.invalidTokenForms)
	}
}

func TestGoogleAuthOriginAndActiveFlowLimits(t *testing.T) {
	f := newGoogleAuthTestFixture(t)
	badOriginRequest := httptest.NewRequest(http.MethodPost, f.server.URL+"/api/auth/google/start", strings.NewReader(`{}`))
	badOriginRequest.Header.Set("Content-Type", "application/json")
	badOriginRequest.Header.Set("Origin", "https://elsewhere.example")
	badOrigin := httptest.NewRecorder()
	f.handler.ServeHTTP(badOrigin, badOriginRequest)
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin Google start = %d", badOrigin.Code)
	}
	canonicalMismatch := httptest.NewRequest(http.MethodPost, "https://alias.framevault.example/api/auth/google/start", strings.NewReader(`{}`))
	canonicalMismatch.Header.Set("Content-Type", "application/json")
	canonicalMismatch.Header.Set("Origin", "https://alias.framevault.example")
	mismatch := httptest.NewRecorder()
	f.handler.ServeHTTP(mismatch, canonicalMismatch)
	if mismatch.Code != http.StatusConflict || !strings.Contains(mismatch.Body.String(), "configured public URL") {
		t.Fatalf("canonical origin mismatch = %d %s", mismatch.Code, mismatch.Body.String())
	}
	for index := 0; index < 12; index++ {
		f.start(t, "", "127.0.0.1:23005")
	}
	for index := 0; index < 988; index++ {
		flowHash := tokenHash(fmt.Sprintf("seed-state-%d", index))
		if _, err := f.store.db.Exec(`INSERT INTO google_auth_flows(state_hash,binding_hash,nonce_hash,encrypted_verifier,client_id,redirect_uri,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?)`, flowHash, tokenHash("binding-"+flowHash), tokenHash("nonce-"+flowHash), "synthetic-encrypted-verifier", syntheticGoogleClientID, f.server.URL+googleAuthCallbackPath, time.Now().Unix(), time.Now().Add(googleAuthFlowLifetime).Unix()); err != nil {
			t.Fatalf("seed pending auth flow %d: %v", index, err)
		}
	}
	tooManyRequest := httptest.NewRequest(http.MethodPost, f.server.URL+"/api/auth/google/start", strings.NewReader(`{}`))
	tooManyRequest.Header.Set("Content-Type", "application/json")
	tooManyRequest.Header.Set("Origin", f.server.URL)
	tooManyRequest.RemoteAddr = "127.0.0.1:23005"
	tooMany := httptest.NewRecorder()
	f.handler.ServeHTTP(tooMany, tooManyRequest)
	if tooMany.Code != http.StatusTooManyRequests {
		t.Fatalf("Google start with saturated flow table = %d %s", tooMany.Code, tooMany.Body.String())
	}
	var flows int
	if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM google_auth_flows`).Scan(&flows); err != nil || flows != 1000 {
		t.Fatalf("saturated pending flow count=%d err=%v, want 1000", flows, err)
	}
}

func TestGoogleAuthStartGlobalTokenBucket(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limiter := newGoogleAuthStartLimiter()
	limiter.now = func() time.Time { return now }
	for attempt := 0; attempt < googleAuthStartBurst; attempt++ {
		if !limiter.allow() {
			t.Fatalf("global start token %d was unexpectedly denied", attempt+1)
		}
	}
	if limiter.allow() {
		t.Fatal("global start limiter admitted a request beyond its burst")
	}
	now = now.Add(999 * time.Millisecond)
	if limiter.allow() {
		t.Fatal("global start limiter refilled before one full second")
	}
	now = now.Add(time.Millisecond)
	if !limiter.allow() {
		t.Fatal("global start limiter did not refill one token after one second")
	}
	now = now.Add(time.Minute)
	for attempt := 0; attempt < googleAuthStartBurst; attempt++ {
		if !limiter.allow() {
			t.Fatalf("global start limiter failed to cap refilled burst at attempt %d", attempt+1)
		}
	}
	if limiter.allow() {
		t.Fatal("global start limiter exceeded its configured burst after refill")
	}
}

func TestAuthBaseURLValidationCanonicalizesAndRejectsEncodedPathOrQuery(t *testing.T) {
	valid, err := validateAuthBaseURL(" HTTPS://FrameVault.Example:8443/ ")
	if err != nil || valid != "https://framevault.example:8443" {
		t.Fatalf("canonical auth origin = %q err=%v", valid, err)
	}
	for _, raw := range []string{
		"https://framevault.example/path",
		"https://framevault.example/%2f",
		"https://framevault.example/?",
		"https://user@framevault.example",
		"http://framevault.example",
		"http://192.168.2.10",
	} {
		if _, err := validateAuthBaseURL(raw); err == nil {
			t.Errorf("validateAuthBaseURL(%q) accepted an unsafe origin", raw)
		}
	}
}

func TestGoogleAuthFlowStorageRejectsInvalidAndConsumedBindings(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().Unix()
	flow := GoogleAuthFlow{
		StateHash:         tokenHash("state-value"),
		BindingHash:       tokenHash("binding-value"),
		NonceHash:         tokenHash("nonce-value"),
		EncryptedVerifier: "encrypted-test-verifier",
		ClientID:          "test-client",
		RedirectURI:       "https://framevault.example/api/auth/google/callback",
		ExpiresAt:         now + 60,
	}
	if err := store.InsertGoogleAuthFlow(flow, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeGoogleAuthFlow(flow.StateHash, tokenHash("wrong-binding"), now); !errors.Is(err, errInvalidGoogleFlow) {
		t.Fatalf("mismatched binding error=%v", err)
	}
	if _, err := store.ConsumeGoogleAuthFlow(flow.StateHash, flow.BindingHash, now); err != nil {
		t.Fatalf("valid binding failed after mismatch: %v", err)
	}
	if _, err := store.ConsumeGoogleAuthFlow(flow.StateHash, flow.BindingHash, now); !errors.Is(err, errInvalidGoogleFlow) {
		t.Fatalf("consumed binding replay error=%v", err)
	}
}

func TestAuthInviteCodeRequiresExpectedAlphabetAndLength(t *testing.T) {
	if got := authInviteCodeHash("ABCD-EFGH-JKLM-NPQR"); got == "" || got != tokenHash("ABCDEFGHJKLMNPQR") {
		t.Fatalf("valid invitation hash = %q", got)
	}
	for _, code := range []string{"", "ABCD-EFGH-JKLM-NPQ", "ABCD-EFGH-JKLM-NPQ0", "ABCD-EFGH-JKLM-NPQ!"} {
		if got := authInviteCodeHash(code); got != "" {
			t.Errorf("invalid invitation %q produced hash %q", code, got)
		}
	}
}
