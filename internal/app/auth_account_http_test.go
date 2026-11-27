package app

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func authHTTPTestHandler(t *testing.T) (http.Handler, *Store, *Security) {
	t.Helper()
	store := newTestStore(t)
	security, err := NewSecurity(store)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewDashboardHandler(store, security, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return handler, store, security
}

func authHTTPTestRequest(handler http.Handler, method, target string, body []byte, origin, remoteAddr string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if remoteAddr != "" {
		request.RemoteAddr = remoteAddr
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func assertAuthHTTPHeaders(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") || !strings.Contains(got, "frame-ancestors 'none'") {
		t.Fatalf("CSP = %q, want same-origin content and frame protection", got)
	}
	if response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", response.Header().Get("X-Content-Type-Options"))
	}
}

func TestAuthPublicPagesAndAssets(t *testing.T) {
	handler, _, _ := authHTTPTestHandler(t)

	pages := []struct {
		path string
		want string
	}{
		{path: "/", want: "YOUR NEXT STORY STARTS HERE"},
		{path: "/login", want: "Sign in"},
		{path: "/signup", want: "Create an account"},
	}
	for _, page := range pages {
		t.Run(page.path, func(t *testing.T) {
			response := authHTTPTestRequest(handler, http.MethodGet, "https://framevault.test"+page.path, nil, "", "", nil)
			if response.Code != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", page.path, response.Code, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Fatalf("GET %s Content-Type = %q, want HTML", page.path, got)
			}
			assertAuthHTTPHeaders(t, response)
			body := response.Body.String()
			if !strings.Contains(body, page.want) {
				t.Fatalf("GET %s body is missing %q", page.path, page.want)
			}
			for _, dashboardMarker := range []string{`id="app-shell"`, `id="recent-list"`, `id="history-grid"`} {
				if strings.Contains(body, dashboardMarker) {
					t.Fatalf("public page %s exposed dashboard markup %q", page.path, dashboardMarker)
				}
			}
			if response.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("public page %s unexpectedly enables cross-origin access", page.path)
			}
		})
	}

	assets := []struct {
		path        string
		contentType string
	}{
		{path: "/static/public.css", contentType: "text/css"},
		{path: "/static/account.js", contentType: "application/javascript"},
		{path: "/static/shoreline.webp", contentType: "image/webp"},
		{path: "/static/logo.png", contentType: "image/png"},
	}
	for _, asset := range assets {
		t.Run(asset.path, func(t *testing.T) {
			response := authHTTPTestRequest(handler, http.MethodGet, "https://framevault.test"+asset.path, nil, "", "", nil)
			if response.Code != http.StatusOK {
				t.Fatalf("GET %s = %d: %s", asset.path, response.Code, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, asset.contentType) {
				t.Fatalf("GET %s Content-Type = %q, want %q", asset.path, got, asset.contentType)
			}
			assertAuthHTTPHeaders(t, response)
			if response.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("public asset %s unexpectedly enables cross-origin access", asset.path)
			}
		})
	}
}

func TestStudioShellLoadsButDashboardAPIsRequireSession(t *testing.T) {
	handler, _, _ := authHTTPTestHandler(t)

	studio := authHTTPTestRequest(handler, http.MethodGet, "https://framevault.test/studio", nil, "", "", nil)
	if studio.Code != http.StatusOK {
		t.Fatalf("GET /studio = %d: %s", studio.Code, studio.Body.String())
	}
	if got := studio.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("GET /studio Content-Type = %q, want HTML", got)
	}
	assertAuthHTTPHeaders(t, studio)
	if body := studio.Body.String(); !strings.Contains(body, `id="app-shell"`) || !strings.Contains(body, `/static/app.js`) {
		t.Fatal("/studio did not return the dashboard bootstrap shell")
	}

	for _, path := range []string{"/api/session", "/api/generations", "/api/settings"} {
		response := authHTTPTestRequest(handler, http.MethodGet, "https://framevault.test"+path, nil, "", "", nil)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without a session = %d: %s", path, response.Code, response.Body.String())
		}
		assertAuthHTTPHeaders(t, response)
	}
}

func TestPasswordSignupConsumesInviteAndCreatesNormalizedSession(t *testing.T) {
	handler, store, _ := authHTTPTestHandler(t)
	now := time.Now()
	codes := []string{
		"ABCD-EFGH-JKLM-NPQR",
		"CDEF-GHJK-LMNP-QRST",
		"EFGH-JKLM-NPQR-STUV",
	}
	for _, code := range codes {
		if err := store.CreateAuthInvite(authInviteCodeHash(code), now.Unix(), now.Add(time.Hour).Unix()); err != nil {
			t.Fatalf("create synthetic invite: %v", err)
		}
	}

	makeBody := func(username, password, inviteCode string) []byte {
		t.Helper()
		body, err := json.Marshal(map[string]string{"username": username, "password": password, "invite_code": inviteCode})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	endpoint := "https://framevault.test/api/signup"
	origin := "https://framevault.test"
	signup := authHTTPTestRequest(handler, http.MethodPost, endpoint,
		makeBody("  Studio.Owner_1  ", "a-strong-password-123", codes[0]), origin, "203.0.113.10:1234", nil)
	if signup.Code != http.StatusCreated {
		t.Fatalf("valid signup = %d: %s", signup.Code, signup.Body.String())
	}
	assertAuthHTTPHeaders(t, signup)
	var created map[string]any
	if err := json.Unmarshal(signup.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode signup response: %v", err)
	}
	if created["username"] != "studio.owner_1" || created["display_name"] != "studio.owner_1" || created["must_change_password"] != false || created["has_password"] != true {
		t.Fatalf("signup identity shape = %#v", created)
	}
	if _, exists := created["password"]; exists {
		t.Fatal("signup response echoed a password")
	}
	cookies := signup.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("signup cookies = %#v, want one session cookie", cookies)
	}
	cookie := cookies[0]
	if cookie.Name != sessionCookie || len(cookie.Value) < 32 || cookie.Path != "/" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge != int(sessionLifetime.Seconds()) {
		t.Fatalf("unsafe signup session cookie: %#v", cookie)
	}
	if strings.Contains(signup.Body.String(), cookie.Value) {
		t.Fatal("signup response body exposed the session token")
	}
	if store.AuthInviteValid(authInviteCodeHash(codes[0]), time.Now().Unix()) {
		t.Fatal("successful signup left its invitation redeemable")
	}

	session := authHTTPTestRequest(handler, http.MethodGet, "https://framevault.test/api/session", nil, "", "", cookie)
	if session.Code != http.StatusOK {
		t.Fatalf("GET /api/session with signup cookie = %d: %s", session.Code, session.Body.String())
	}
	var sessionData map[string]any
	if err := json.Unmarshal(session.Body.Bytes(), &sessionData); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	if sessionData["username"] != "studio.owner_1" || sessionData["display_name"] != "studio.owner_1" || sessionData["has_password"] != true || sessionData["must_change_password"] != false {
		t.Fatalf("signup session shape = %#v", sessionData)
	}

	duplicate := authHTTPTestRequest(handler, http.MethodPost, endpoint,
		makeBody("STUDIO.OWNER_1", "a-strong-password-456", codes[1]), origin, "203.0.113.11:1234", nil)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate username signup = %d: %s", duplicate.Code, duplicate.Body.String())
	}
	if !store.AuthInviteValid(authInviteCodeHash(codes[1]), time.Now().Unix()) {
		t.Fatal("duplicate username signup consumed its invitation")
	}

	replay := authHTTPTestRequest(handler, http.MethodPost, endpoint,
		makeBody("another.owner", "a-strong-password-789", codes[0]), origin, "203.0.113.12:1234", nil)
	if replay.Code != http.StatusForbidden {
		t.Fatalf("replayed invite signup = %d: %s", replay.Code, replay.Body.String())
	}

	crossOrigin := authHTTPTestRequest(handler, http.MethodPost, endpoint,
		makeBody("blocked.owner", "a-strong-password-000", codes[2]), "https://attacker.example", "203.0.113.13:1234", nil)
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin signup = %d: %s", crossOrigin.Code, crossOrigin.Body.String())
	}
	if !store.AuthInviteValid(authInviteCodeHash(codes[2]), time.Now().Unix()) {
		t.Fatal("cross-origin signup consumed its invitation")
	}
}
