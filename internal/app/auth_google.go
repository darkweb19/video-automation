package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	googleOIDCIssuer           = "https://accounts.google.com"
	googleAuthCallbackPath     = "/api/auth/google/callback"
	googleAuthCookiePrefix     = "video_google_oauth_"
	googleAuthHTTPTimeout      = 12 * time.Second
	googleAuthMaxIDTokenLength = 64 * 1024
)

type googleAuthConfig struct {
	clientID     string
	clientSecret string
	baseURL      string
}

type googleOIDCEndpoints struct {
	issuer       string
	authorizeURL string
	tokenURL     string
	userInfoURL  string
	jwksURL      string
}

type googleAuthStartWindow struct {
	count     int
	expiresAt time.Time
}

type googleAuthStartLimiter struct {
	mu      sync.Mutex
	windows map[string]googleAuthStartWindow
	now     func() time.Time
}

func newGoogleAuthStartLimiter() *googleAuthStartLimiter {
	return &googleAuthStartLimiter{windows: make(map[string]googleAuthStartWindow), now: time.Now}
}

func (l *googleAuthStartLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.now == nil {
		l.now = time.Now
	}
	if l.windows == nil {
		l.windows = make(map[string]googleAuthStartWindow)
	}
	now := l.now()
	for ip, window := range l.windows {
		if !window.expiresAt.After(now) {
			delete(l.windows, ip)
		}
	}
	if key == "" {
		key = "unknown"
	}
	window := l.windows[key]
	if !window.expiresAt.After(now) {
		if _, exists := l.windows[key]; !exists && len(l.windows) >= 4096 {
			return false
		}
		window = googleAuthStartWindow{expiresAt: now.Add(15 * time.Minute)}
	}
	if window.count >= 10 {
		l.windows[key] = window
		return false
	}
	window.count++
	l.windows[key] = window
	return true
}

func defaultGoogleOIDCEndpoints() googleOIDCEndpoints {
	return googleOIDCEndpoints{
		issuer:       googleOIDCIssuer,
		authorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
		tokenURL:     "https://oauth2.googleapis.com/token",
		userInfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
		jwksURL:      "https://www.googleapis.com/oauth2/v3/certs",
	}
}

func googleAuthConfigFromEnv(getenv func(string) string) googleAuthConfig {
	if getenv == nil {
		return googleAuthConfig{}
	}
	config := googleAuthConfig{
		clientID:     strings.TrimSpace(getenv("GOOGLE_CLIENT_ID")),
		clientSecret: strings.TrimSpace(getenv("GOOGLE_CLIENT_SECRET")),
	}
	baseURL, err := validateAuthBaseURL(getenv("AUTH_BASE_URL"))
	if err == nil {
		config.baseURL = baseURL
	}
	return config
}

func (c googleAuthConfig) enabled() bool {
	return c.clientID != "" && c.clientSecret != "" && c.baseURL != ""
}

func (c googleAuthConfig) redirectURI() string {
	if !c.enabled() {
		return ""
	}
	return c.baseURL + googleAuthCallbackPath
}

func validateAuthBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.Host == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", errors.New("AUTH_BASE_URL must be this app's HTTPS origin; HTTP is allowed only for loopback development")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.ContainsAny(parsed.Host, "\r\n\t ") {
		return "", errors.New("AUTH_BASE_URL must be a valid origin")
	}
	ip := net.ParseIP(host)
	loopback := host == "localhost" || ip != nil && ip.IsLoopback()
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && !(scheme == "http" && loopback) {
		return "", errors.New("AUTH_BASE_URL must use HTTPS; HTTP is allowed only for localhost")
	}
	if !loopback && (ip != nil && (ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()) || !strings.Contains(host, ".")) {
		return "", errors.New("AUTH_BASE_URL must use a public dashboard hostname")
	}
	return scheme + "://" + strings.ToLower(parsed.Host), nil
}

func (a *dashboardApp) authOptions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"google_enabled": a.googleAuth.enabled()})
}

func googleOAuthHTTPClient(a *dashboardApp) *http.Client {
	if a.googleOAuthHTTPClient != nil {
		return a.googleOAuthHTTPClient
	}
	return &http.Client{
		Timeout: googleAuthHTTPTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (a *dashboardApp) googleProviderContext(ctx context.Context) (context.Context, *oidc.Provider) {
	endpoints := defaultGoogleOIDCEndpoints()
	if a.googleOIDCEndpoints != nil {
		endpoints = *a.googleOIDCEndpoints
	}
	ctx = oidc.ClientContext(ctx, googleOAuthHTTPClient(a))
	provider := (&oidc.ProviderConfig{
		IssuerURL:   endpoints.issuer,
		AuthURL:     endpoints.authorizeURL,
		TokenURL:    endpoints.tokenURL,
		UserInfoURL: endpoints.userInfoURL,
		JWKSURL:     endpoints.jwksURL,
		Algorithms:  []string{"RS256"},
	}).NewProvider(ctx)
	return ctx, provider
}

func (a *dashboardApp) googleAuthStart(w http.ResponseWriter, r *http.Request) {
	if !mutationAllowed(w, r) {
		return
	}
	if !isJSON(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	if !a.googleAuth.enabled() || a.security == nil {
		writeError(w, http.StatusServiceUnavailable, "Google sign-in is unavailable")
		return
	}
	if a.googleStartLimiter == nil {
		a.googleStartLimiter = newGoogleAuthStartLimiter()
	}
	if !a.googleStartLimiter.allow(clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "too many Google sign-in attempts; try again later")
		return
	}
	if !requestOriginMatchesAuthBaseURL(r, a.googleAuth.baseURL) {
		writeError(w, http.StatusConflict, "Open this studio at its configured public URL to use Google sign-in")
		return
	}
	var input struct {
		InviteCode string `json:"invite_code"`
	}
	if decodeJSONBody(w, r, &input) != nil {
		return
	}
	inviteHash := ""
	if strings.TrimSpace(input.InviteCode) != "" {
		inviteHash = authInviteCodeHash(input.InviteCode)
		if inviteHash == "" || !a.store.AuthInviteValid(inviteHash, time.Now().Unix()) {
			writeError(w, http.StatusForbidden, "invalid or expired invitation code")
			return
		}
	}
	redirectURI := a.googleAuth.redirectURI()
	ctx, cancel := context.WithTimeout(r.Context(), googleAuthHTTPTimeout)
	defer cancel()
	_, provider := a.googleProviderContext(ctx)
	state, err := newYouTubeOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	binding, err := newYouTubeOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	nonce, err := newYouTubeOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	verifier, err := newYouTubeOpaqueToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	stateHash := tokenHash(state)
	cookieName := googleAuthCookieName(stateHash)
	encryptedVerifier, err := a.security.EncryptSetting("google_oauth_verifier_"+stateHash, verifier)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	expiresAt := time.Now().Add(googleAuthFlowLifetime)
	flow := GoogleAuthFlow{
		StateHash:         stateHash,
		BindingHash:       tokenHash(binding),
		NonceHash:         tokenHash(nonce),
		EncryptedVerifier: encryptedVerifier,
		InviteHash:        inviteHash,
		ClientID:          a.googleAuth.clientID,
		RedirectURI:       redirectURI,
		Signup:            inviteHash != "",
		ExpiresAt:         expiresAt.Unix(),
	}
	if err := a.store.InsertGoogleAuthFlow(flow, time.Now().Unix()); err != nil {
		if errors.Is(err, errGoogleFlowLimit) {
			writeError(w, http.StatusTooManyRequests, "too many pending Google sign-in attempts; try again later")
			return
		}
		writeError(w, http.StatusInternalServerError, "unable to start Google sign-in")
		return
	}
	oauthConfig := oauth2.Config{
		ClientID:     a.googleAuth.clientID,
		ClientSecret: a.googleAuth.clientSecret,
		RedirectURL:  redirectURI,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
	authorizationURL := oauthConfig.AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.SetAuthURLParam("prompt", "select_account"),
		oauth2.S256ChallengeOption(verifier),
	)
	secure := strings.HasPrefix(a.googleAuth.baseURL, "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    binding,
		Path:     googleAuthCallbackPath,
		Expires:  expiresAt,
		MaxAge:   int(googleAuthFlowLifetime.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"authorization_url": authorizationURL})
}

func (a *dashboardApp) googleAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	secureCookie := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	if a.googleAuth.baseURL != "" {
		secureCookie = strings.HasPrefix(a.googleAuth.baseURL, "https://")
	}
	state := singleQueryValue(r, "state")
	if state == "" || len(state) < 32 || len(state) > 128 {
		redirectGoogleAuthError(w, r, false, "invalid")
		return
	}
	cookieName := googleAuthCookieName(tokenHash(state))
	binding, cookieErr := r.Cookie(cookieName)
	if cookieErr != nil || len(binding.Value) < 32 || len(binding.Value) > 128 {
		redirectGoogleAuthError(w, r, false, "invalid")
		return
	}
	flow, err := a.store.ConsumeGoogleAuthFlow(tokenHash(state), tokenHash(binding.Value), time.Now().Unix())
	if err != nil {
		redirectGoogleAuthError(w, r, false, "invalid")
		return
	}
	clearGoogleAuthCookie(w, cookieName, secureCookie)
	if oauthError := singleQueryValue(r, "error"); oauthError != "" {
		if oauthError == "access_denied" {
			redirectGoogleAuthError(w, r, flow.Signup, "cancelled")
		} else {
			redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		}
		return
	}
	code := singleQueryValue(r, "code")
	if code == "" || !a.googleAuth.enabled() || a.security == nil || a.googleAuth.clientID != flow.ClientID || a.googleAuth.redirectURI() != flow.RedirectURI {
		redirectGoogleAuthError(w, r, flow.Signup, "unavailable")
		return
	}
	verifier, err := a.security.DecryptSetting("google_oauth_verifier_"+flow.StateHash, flow.EncryptedVerifier)
	if err != nil {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), googleAuthHTTPTimeout)
	defer cancel()
	providerCtx, provider := a.googleProviderContext(ctx)
	oauthConfig := oauth2.Config{
		ClientID:     a.googleAuth.clientID,
		ClientSecret: a.googleAuth.clientSecret,
		RedirectURL:  flow.RedirectURI,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
	token, err := oauthConfig.Exchange(providerCtx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" || len(rawIDToken) > googleAuthMaxIDTokenLength {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: a.googleAuth.clientID}).Verify(providerCtx, rawIDToken)
	if err != nil || idToken == nil || idToken.Subject == "" || subtle.ConstantTimeCompare([]byte(tokenHash(idToken.Nonce)), []byte(flow.NonceHash)) != 1 {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := idToken.Claims(&claims); err != nil || !claims.EmailVerified {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" || len(email) > 320 || strings.ContainsAny(email, "\r\n\x00") {
		redirectGoogleAuthError(w, r, flow.Signup, "invalid")
		return
	}
	displayName := strings.TrimSpace(claims.Name)
	if len(displayName) > 200 {
		displayName = displayName[:200]
	}
	username := ""
	if flow.InviteHash != "" {
		username, err = newGoogleUsername()
		if err != nil {
			redirectGoogleAuthError(w, r, flow.Signup, "unavailable")
			return
		}
	}
	credential, err := a.security.newSessionCredential()
	if err != nil {
		redirectGoogleAuthError(w, r, flow.Signup, "unavailable")
		return
	}
	identity, _, err := a.store.LoginGoogleIdentity(idToken.Subject, email, displayName, flow.InviteHash, username, credential.hash, credential.expiresAt.Unix(), time.Now().Unix())
	if err != nil {
		switch err {
		case errInviteRequired:
			redirectGoogleAuthError(w, r, true, "invite_required")
		case errInvalidInvite:
			redirectGoogleAuthError(w, r, true, "invalid")
		case errUsernameExists, errGoogleIdentityConflict:
			redirectGoogleAuthError(w, r, true, "invalid")
		default:
			redirectGoogleAuthError(w, r, flow.Signup, "unavailable")
		}
		return
	}
	_ = identity
	a.security.setSessionCookieSecure(w, credential, secureCookie)
	http.Redirect(w, r, "/studio", http.StatusSeeOther)
}

func requestOriginMatchesAuthBaseURL(r *http.Request, baseURL string) bool {
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.User == nil && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" && strings.EqualFold(parsed.Scheme, base.Scheme) && strings.EqualFold(parsed.Host, base.Host)
}

func newGoogleUsername() (string, error) {
	token, err := newYouTubeOpaqueToken()
	if err != nil {
		return "", err
	}
	return "google_" + token[:24], nil
}

func googleAuthCookieName(stateHash string) string {
	if len(stateHash) > 16 {
		stateHash = stateHash[:16]
	}
	return googleAuthCookiePrefix + stateHash
}

func clearGoogleAuthCookie(w http.ResponseWriter, name string, secure bool) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: googleAuthCallbackPath, MaxAge: -1, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func redirectGoogleAuthError(w http.ResponseWriter, r *http.Request, signup bool, code string) {
	allowed := map[string]bool{"cancelled": true, "invalid": true, "invite_required": true, "unavailable": true}
	if !allowed[code] {
		code = "invalid"
	}
	path := "/login"
	if signup || code == "invite_required" {
		path = "/signup"
	}
	query := url.Values{"google_error": {code}}
	http.Redirect(w, r, path+"?"+query.Encode(), http.StatusSeeOther)
}
