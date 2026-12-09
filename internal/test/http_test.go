package internaltest

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"shareserver/internal/ent/session"
	httpx "shareserver/internal/http"
	"shareserver/internal/share"
)

var (
	markupSpace    = regexp.MustCompile(`\s+`)
	markupTagSpace = regexp.MustCompile(` ?([<>]) ?`)
)

// normalizeMarkup collapses whitespace runs and drops whitespace next to
// tag brackets, so assertions do not depend on how Biome wraps a template.
func normalizeMarkup(s string) string {
	return markupTagSpace.ReplaceAllString(markupSpace.ReplaceAllString(s, " "), "$1")
}

func assertBodyContains(t *testing.T, body string, wants ...string) {
	t.Helper()
	normalized := normalizeMarkup(body)
	for _, want := range wants {
		if !strings.Contains(normalized, normalizeMarkup(want)) {
			t.Fatalf("body missing %q in:\n%s", want, body)
		}
	}
}

func TestAdminLoginAcceptsOnlyPasswordHash(t *testing.T) {
	a, router := newRouter(t)
	insertLoginAdmin(t, a.DB, "admin", "correct")
	now := time.Now().UTC()
	if _, err := a.DB.Session.Create().
		SetID("admin-login-sid").
		SetCsrf("admin-login-csrf").
		SetCreatedAt(now.Format(time.RFC3339Nano)).
		SetExpiresAt(now.Add(time.Hour).Format(time.RFC3339Nano)).
		Save(context.Background()); err != nil {
		t.Fatal(err)
	}

	page := httptest.NewRecorder()
	router.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/admin/login", nil))
	if strings.Contains(page.Body.String(), `name="password"`) {
		t.Fatal("admin login form submits plaintext password")
	}
	assertBodyContains(t, page.Body.String(), `name="password_hash"`, `/static/js/admin-login.js`)

	request := func(values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Add("Cookie", "sid=admin-login-sid")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	plaintext := request(url.Values{
		"csrf": {"admin-login-csrf"}, "username": {"admin"}, "password": {"correct"},
	})
	if plaintext.Code != http.StatusUnauthorized {
		t.Fatalf("plaintext admin login status = %d, want 401", plaintext.Code)
	}
	assertBodyContains(t, plaintext.Body.String(), `class="paper"`, `data-i18n="admin.loginFailed"`, `id="adminLoginForm"`, `value="admin-login-csrf"`)
	wrong := request(url.Values{
		"csrf": {"admin-login-csrf"}, "username": {"admin"}, "password_hash": {testAdminPasswordHash("wrong")},
	})
	if wrong.Code != http.StatusUnauthorized || wrong.Header().Get("Content-Type") != "text/html; charset=utf-8" || wrong.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("failed login must return uncached HTML with status 401: %d %v", wrong.Code, wrong.Header())
	}
	assertBodyContains(t, wrong.Body.String(), `class="paper"`, `role="alert"`, `data-i18n="admin.loginFailed"`, `id="adminLoginForm"`, `value="admin-login-csrf"`)
	if strings.Contains(wrong.Body.String(), testAdminPasswordHash("wrong")) {
		t.Fatal("failed login reflected the submitted password hash")
	}
	hashed := request(url.Values{
		"csrf": {"admin-login-csrf"}, "username": {"admin"}, "password_hash": {testAdminPasswordHash("correct")},
	})
	if hashed.Code != http.StatusSeeOther || hashed.Header().Get("Location") != "/admin" {
		t.Fatalf("hashed admin login response = %d %q", hashed.Code, hashed.Header().Get("Location"))
	}
	loginResponse := hashed.Result()
	defer closeTestResource(t, loginResponse.Body)
	var adminCookie *http.Cookie
	for _, cookie := range loginResponse.Cookies() {
		if cookie.Name == "sid" {
			adminCookie = cookie
		}
	}
	if adminCookie == nil || adminCookie.Value == "admin-login-sid" {
		t.Fatal("successful login did not rotate the session cookie")
	}
	for _, path := range []string{"/admin", "/upload", "/api/", "/", "/admin"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(adminCookie)
		page := httptest.NewRecorder()
		router.ServeHTTP(page, req)
		if page.Code != http.StatusOK {
			t.Fatalf("authenticated navigation to %s returned %d", path, page.Code)
		}
		assertBodyContains(t, page.Body.String(), `action="/admin/logout"`)
		if page.Header().Get("Set-Cookie") != "" {
			t.Fatalf("navigation to %s replaced the admin cookie", path)
		}
		if path == "/upload" {
			assertBodyContains(t, page.Body.String(), `<option value="2160"`)
			assertBodyContains(t, page.Body.String(), `name="security_warning"`)
			assertBodyContains(t, page.Body.String(), `name="admin_message"`)
		}
	}
	sess, ok := httpx.NewSessions(a.DB).Get(context.Background(), adminCookie.Value)
	if !ok {
		t.Fatal("navigation invalidated the admin session")
	}
	logout := httptest.NewRequest(http.MethodPost, "/admin/logout", strings.NewReader(url.Values{"csrf": {sess.CSRF}}.Encode()))
	logout.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	logout.AddCookie(adminCookie)
	loggedOut := httptest.NewRecorder()
	router.ServeHTTP(loggedOut, logout)
	if loggedOut.Code != http.StatusSeeOther || existsSession(t, a.DB, adminCookie.Value) {
		t.Fatal("explicit logout did not revoke the admin session")
	}
	anonymousUpload := httptest.NewRecorder()
	router.ServeHTTP(anonymousUpload, httptest.NewRequest(http.MethodGet, "/upload", nil))
	body := anonymousUpload.Body.String()
	if anonymousUpload.Code != http.StatusOK || strings.Contains(body, `name="security_warning"`) || strings.Contains(body, `name="admin_message"`) || strings.Contains(body, `id="source"`) {
		t.Fatal("anonymous upload must hide admin notices and have no input-mode selector")
	}
	assertBodyContains(t, body, `<section id="fileSource" class="field-row">`)
	assertBodyContains(t, body, `<section id="clipSource" class="field-row">`)
}

func TestAdminLoginMalformedAttemptsCountTowardBan(t *testing.T) {
	for _, tc := range []struct {
		malformed int
		want      int
	}{
		{malformed: 19, want: http.StatusSeeOther},
		{malformed: 20, want: http.StatusTooManyRequests},
	} {
		a, router := newRouter(t)
		insertLoginAdmin(t, a.DB, "admin", "correct")
		now := time.Now().UTC()
		if _, err := a.DB.Session.Create().
			SetID("malformed-login-sid").
			SetCsrf("malformed-login-csrf").
			SetCreatedAt(now.Format(time.RFC3339Nano)).
			SetExpiresAt(now.Add(time.Hour).Format(time.RFC3339Nano)).
			Save(context.Background()); err != nil {
			t.Fatal(err)
		}
		request := func(values url.Values) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(values.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Add("Cookie", "sid=malformed-login-sid")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			return response
		}
		for attempt := 1; attempt <= tc.malformed; attempt++ {
			response := request(url.Values{"csrf": {"malformed-login-csrf"}, "username": {"admin"}, "password": {"guess"}})
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("malformed attempt %d status = %d, want 401", attempt, response.Code)
			}
		}
		response := request(url.Values{
			"csrf": {"malformed-login-csrf"}, "username": {"admin"}, "password_hash": {testAdminPasswordHash("correct")},
		})
		if response.Code != tc.want {
			t.Fatalf("login after %d malformed attempts status = %d, want %d", tc.malformed, response.Code, tc.want)
		}
		if tc.want == http.StatusTooManyRequests {
			assertBodyContains(t, response.Body.String(), `class="paper"`, `role="alert"`, `data-i18n="admin.loginThrottled"`, `id="adminLoginForm"`)
		}
	}
}

func TestAssetRequestsDoNotReplaceLoginSession(t *testing.T) {
	a, router := newRouter(t)
	sessions := httpx.NewSessions(a.DB)
	old, _ := sessions.GetOrCreate(context.Background(), "", "en")
	admin := sessions.Rotate(context.Background(), old.ID, 42)
	for _, path := range []string{"/static/css/app.css", "/static/js/upload.js", "/static/i18n/en.json", "/static/img/favicon.ico", "/download-sw.js"} {
		for _, state := range []struct{ name, sid string }{{"anonymous", ""}, {"pre-login", old.ID}, {"admin", admin.ID}} {
			t.Run(path+"/"+state.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if state.sid != "" {
					req.Header.Set("Cookie", "sid="+state.sid)
				}
				response := httptest.NewRecorder()
				router.ServeHTTP(response, req)
				if response.Code != http.StatusOK {
					t.Fatalf("asset status = %d, want 200", response.Code)
				}
				if response.Header().Get("Set-Cookie") != "" {
					t.Error("asset response can overwrite the current admin cookie")
				}
			})
		}
	}
	if count, err := a.DB.Session.Query().Count(context.Background()); err != nil || count != 1 {
		t.Fatalf("asset requests created sessions: count=%d, err=%v", count, err)
	}
}

func TestCleanExpiredSessionsRemovesOnlyExpired(t *testing.T) {
	h, client := newTestHandler(t)
	now := time.Now().UTC()
	past := now.Add(-time.Hour).Format(time.RFC3339Nano)
	future := now.Add(time.Hour).Format(time.RFC3339Nano)

	_, err := client.Session.Create().
		SetID("expired-sid").
		SetCsrf("c1").
		SetCreatedAt(past).
		SetExpiresAt(past).
		Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Session.Create().
		SetID("live-sid").
		SetCsrf("c2").
		SetCreatedAt(past).
		SetExpiresAt(future).
		Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	n := h.CleanExpiredSessions()
	if n != 1 {
		t.Fatalf("expected 1 expired session removed, got %d", n)
	}
	if existsSession(t, client, "expired-sid") {
		t.Fatalf("expired session row still present")
	}
	if !existsSession(t, client, "live-sid") {
		t.Fatalf("live session row was removed; expected to survive")
	}
}

func TestCleanExpiredSessionsNoneExpired(t *testing.T) {
	h, _ := newTestHandler(t)
	n := h.CleanExpiredSessions()
	if n != 0 {
		t.Fatalf("expected 0 removed when no expired rows, got %d", n)
	}
}

func TestSessionLifecycleRotateDeletesOldAndCreatesAdmin(t *testing.T) {
	_, client := newTestHandler(t)
	ctx := context.Background()
	now := time.Now().UTC()
	_, err := client.Session.Create().
		SetID("pre-login-sid").
		SetCsrf("pre-login-csrf").
		SetLanguage("ko").
		SetCreatedAt(now.Add(-time.Minute).Format(time.RFC3339Nano)).
		SetExpiresAt(now.Add(time.Hour).Format(time.RFC3339Nano)).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sessions := httpx.NewSessions(client)
	sessions.Now = func() time.Time { return now }

	rotated := sessions.Rotate(ctx, "pre-login-sid", 42)
	if rotated.ID == "" || rotated.ID == "pre-login-sid" {
		t.Fatalf("expected fresh session id, got %q", rotated.ID)
	}
	if rotated.AdminID != 42 {
		t.Fatalf("expected admin id 42 on rotated session, got %d", rotated.AdminID)
	}
	if rotated.CSRF == "" {
		t.Fatalf("expected rotated session csrf")
	}
	if rotated.Language != "ko" {
		t.Fatalf("rotated session language = %q, want ko", rotated.Language)
	}
	if existsSession(t, client, "pre-login-sid") {
		t.Fatalf("old session survived rotation")
	}
	row, err := client.Session.Get(ctx, rotated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.AdminID == nil || *row.AdminID != 42 {
		t.Fatalf("rotated row admin id = %v, want 42", row.AdminID)
	}
	if row.Csrf != rotated.CSRF {
		t.Fatalf("rotated row csrf = %q, want %q", row.Csrf, rotated.CSRF)
	}
}

func TestSessionLifecycleGetOrCreateReusesValidAndDropsExpired(t *testing.T) {
	_, client := newTestHandler(t)
	ctx := context.Background()
	now := time.Now().UTC()
	past := now.Add(-time.Hour).Format(time.RFC3339Nano)
	future := now.Add(time.Hour).Format(time.RFC3339Nano)
	_, err := client.Session.Create().
		SetID("valid-sid").
		SetCsrf("valid-csrf").
		SetCreatedAt(past).
		SetExpiresAt(future).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Session.Create().
		SetID("expired-browser-sid").
		SetCsrf("expired-csrf").
		SetCreatedAt(past).
		SetExpiresAt(now.Add(-time.Minute).Format(time.RFC3339Nano)).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sessions := httpx.NewSessions(client)
	sessions.Now = func() time.Time { return now }

	got, created := sessions.GetOrCreate(ctx, "valid-sid", "ko")
	if created {
		t.Fatalf("valid session was recreated")
	}
	if got.ID != "valid-sid" || got.CSRF != "valid-csrf" {
		t.Fatalf("valid session not reused: %+v", got)
	}
	if !existsSession(t, client, "valid-sid") {
		t.Fatalf("valid session row was removed")
	}

	got, created = sessions.GetOrCreate(ctx, "expired-browser-sid", "ko")
	if !created {
		t.Fatalf("expired session was not replaced")
	}
	if got.ID == "" || got.ID == "expired-browser-sid" || got.CSRF == "" {
		t.Fatalf("replacement session invalid: %+v", got)
	}
	if existsSession(t, client, "expired-browser-sid") {
		t.Fatalf("expired session row survived get/create")
	}
	if !existsSession(t, client, got.ID) {
		t.Fatalf("replacement session row missing")
	}
}

func TestSessionCookieAlwaysRequiresHTTPSWithoutHSTS(t *testing.T) {
	_, router := newRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/upload", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if !strings.Contains(w.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatalf("session cookie missing Secure: %q", w.Header().Get("Set-Cookie"))
	}
	if w.Header().Get("Strict-Transport-Security") != "" {
		t.Fatalf("application must not configure HSTS: %q", w.Header().Get("Strict-Transport-Security"))
	}
}

func TestNotFoundPageShowsCountdownRedirect(t *testing.T) {
	_, router := newRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/s/nope", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 page status, got %d", w.Code)
	}
	assertBodyContains(t, w.Body.String(),
		"<span>404</span>",
		"data-redirect-countdown",
		"data-seconds=\"5\"",
		"data-redirect-to=\"/\"",
		"/static/js/redirect-countdown.js",
	)
}

func TestArchivePageReconcilesDatabaseAndBlobFilesBeforeRendering(t *testing.T) {
	a, router := newRouter(t)
	store := share.NewStore(a.DB)
	orphan := filepath.Join(a.C.BlobDir, "public-page-orphan.blob")
	if err := os.WriteFile(orphan, []byte("orphan"), 0600); err != nil {
		t.Fatal(err)
	}
	missing := sampleShare("00000000-0000-0000-0000-000000000112", "public", futureTS(time.Hour))
	missing.BlobPath = filepath.Join(a.C.BlobDir, "missing-public.blob")
	mustInsertShare(t, store, missing)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected home 200, got %d", w.Code)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan blob survived archive page render: %v", err)
	}
	if _, ok := store.Get(missing.ID); ok {
		t.Fatal("missing-blob database row survived archive page render")
	}
}

func TestSharePageDropsDatabaseRowWhenBlobIsMissing(t *testing.T) {
	a, router := newRouter(t)
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000113"
	sh := sampleShare(id, "public", futureTS(time.Hour))
	sh.BlobPath = filepath.Join(a.C.BlobDir, "missing-detail.blob")
	mustInsertShare(t, store, sh)

	req := httptest.NewRequest(http.MethodGet, "/s/"+id, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("missing-blob Share page status = %d, want 404", w.Code)
	}
	if _, ok := store.Get(id); ok {
		t.Fatal("missing-blob Share database row survived detail request")
	}
}

func TestLegacyShareWithoutDownloadVerifierIsHidden(t *testing.T) {
	a, router := newRouter(t)
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000114"
	path := filepath.Join(a.C.BlobDir, id+".blob")
	if err := os.WriteFile(path, []byte("legacy-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	sh := sampleShare(id, "public", futureTS(time.Hour))
	sh.BlobPath = path
	sh.DownloadPasswordHash = ""
	mustInsertShare(t, store, sh)

	home := httptest.NewRequest(http.MethodGet, "/", nil)
	homeResponse := httptest.NewRecorder()
	router.ServeHTTP(homeResponse, home)
	if strings.Contains(homeResponse.Body.String(), id) {
		t.Fatal("legacy Share without download verifier appeared in public list")
	}

	detail := httptest.NewRequest(http.MethodGet, "/s/"+id, nil)
	detailResponse := httptest.NewRecorder()
	router.ServeHTTP(detailResponse, detail)
	if detailResponse.Code != http.StatusNotFound {
		t.Fatalf("legacy Share detail status = %d, want 404", detailResponse.Code)
	}
}

func TestExpiredSharePageShowsCountdownRedirect(t *testing.T) {
	a, router := newRouter(t)
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000001"
	sh := sampleShare(id, "public", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano))
	sh.BlobPath = filepath.Join(a.C.BlobDir, id+".blob")
	if err := os.WriteFile(sh.BlobPath, []byte("expired"), 0600); err != nil {
		t.Fatal(err)
	}
	mustInsertShare(t, store, sh)

	req := httptest.NewRequest(http.MethodGet, "/s/"+id, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected expired page status 200, got %d", w.Code)
	}
	assertBodyContains(t, w.Body.String(),
		"기한이 지나서 버렸읍니다.",
		`class="numbered-page"`,
		"data-redirect-countdown",
		"data-seconds=\"5\"",
		"data-redirect-to=\"/\"",
		"/static/js/redirect-countdown.js",
	)
}

func TestBrowserDownloadExpiredReturns410AfterPasswordCheck(t *testing.T) {
	a, router := newRouter(t)
	id := "00000000-0000-0000-0000-000000000001"
	insertProtectedShare(t, a, id, "expired", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano), "correct")

	req := httptest.NewRequest(http.MethodPost, "/s/"+id+"/download", strings.NewReader(downloadPasswordJSON("correct")))
	attachBrowserSession(t, a, req)
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusGone {
		t.Fatalf("expected 410 for expired blob, got %d (body=%q)", w.Code, w.Body.String())
	}
	if w.Body.String() != "expired\n" {
		t.Fatalf("expected body 'expired', got %q", w.Body.String())
	}
}

func TestBrowserDownloadCorrectPasswordReturnsEncryptedPayloadWithoutWaiting(t *testing.T) {
	a, router := newRouter(t)
	id := "00000000-0000-0000-0000-000000000002"
	insertProtectedShare(t, a, id, "encrypted-payload", time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), "correct")

	req := httptest.NewRequest(http.MethodPost, "/s/"+id+"/download", strings.NewReader(downloadPasswordJSON("correct")))
	attachBrowserSession(t, a, req)
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	started := time.Now()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for authorized payload, got %d (body=%q)", w.Code, w.Body.String())
	}
	if w.Body.String() != "encrypted-payload" {
		t.Fatalf("expected encrypted payload, got %q", w.Body.String())
	}
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Fatalf("authorized download took %v, want less than 1s", elapsed)
	}
}

func TestBrowserDownloadWrongPasswordLeaksNoPayload(t *testing.T) {
	a, router := newRouter(t)
	id := "00000000-0000-0000-0000-000000000003"
	insertProtectedShare(t, a, id, "must-not-leak", "", "correct")

	req := httptest.NewRequest(http.MethodPost, "/s/"+id+"/download", strings.NewReader(downloadPasswordJSON("wrong")))
	attachBrowserSession(t, a, req)
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-password status = %d, want 401", w.Code)
	}
	if strings.Contains(w.Body.String(), "must-not-leak") {
		t.Fatalf("wrong-password response leaked payload: %q", w.Body.String())
	}
}

func TestLegacyBlobGETLeaksNoPayload(t *testing.T) {
	a, router := newRouter(t)
	id := "00000000-0000-0000-0000-000000000004"
	insertProtectedShare(t, a, id, "must-not-leak", futureTS(time.Hour), "correct")
	req := httptest.NewRequest(http.MethodGet, "/blob/"+id, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("legacy payload route status = %d, want 404", w.Code)
	}
	if strings.Contains(w.Body.String(), "must-not-leak") {
		t.Fatalf("legacy GET leaked payload: %q", w.Body.String())
	}
}

func TestAnonymousSessionCreatedThroughRouter(t *testing.T) {
	a, router := newRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	cookies := w.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "sid" {
		t.Fatalf("session cookie missing: %+v", cookies)
	}
	exists, err := a.DB.Session.Query().Where(session.ID(cookies[0].Value)).Exist(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatalf("session row missing for cookie")
	}
}

func TestDebugConfigStillRendersProductionPage(t *testing.T) {
	a := newTestApp(t)
	a.C.Dev = true
	router := httpx.New(a)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected dev home 200, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "# Dev Mode") || strings.Contains(w.Body.String(), "/dev/") {
		t.Fatalf("debug config changed production page:\n%s", w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/dev/debug.js", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected removed debug route 404, got %d", w.Code)
	}
}

func TestAPIIndexShowsArchiveListAndUsageGuide(t *testing.T) {
	a, router := newRouter(t)
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000121"
	blob := filepath.Join(a.C.BlobDir, id+".blob")
	if err := os.WriteFile(blob, []byte("api archive"), 0600); err != nil {
		t.Fatal(err)
	}
	sh := sampleShare(id, "public", futureTS(time.Hour))
	sh.Title = "API archive fixture"
	sh.BlobPath = blob
	mustInsertShare(t, store, sh)

	req := httptest.NewRequest(http.MethodGet, "/api/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("API index status = %d, want 200", w.Code)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("API index created session cookie: %q", w.Header().Get("Set-Cookie"))
	}
	if !httpx.APIEnabled {
		assertBodyContains(t, w.Body.String(), "기계주민은 전멸했습니다", `class="api-extinct"`, `data-tab="api"`)
		if strings.Contains(w.Body.String(), "API archive fixture") || strings.Contains(w.Body.String(), "/api/v0/") {
			t.Fatal("disabled API page must not expose the API guide or archive listing")
		}
		return
	}
	assertBodyContains(t, w.Body.String(),
		"창고 목록",
		"API archive fixture",
		"기계주민 안내서",
		`class="method-label method-post">POST</span>`,
		"/api/v0/upload",
		"/api/v0/list",
		"아직 살아있는 비공개 보따리",
		// The template writes the braces as entities; see api.html.
		"/api/v0/download/&#123;uuid&#125;",
		"SHA-256",
		"23–29시간 동안 출입금지",
	)
}

func TestReaderPagesUseVillageFrame(t *testing.T) {
	_, router := newRouter(t)
	pages := map[string]string{"/": "archive", "/upload": "upload", "/admin/login": "admin", "/s/nope": "archive"}
	tabCount := 8
	if httpx.APIEnabled {
		pages["/api/"] = "api"
	}
	for path, section := range pages {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if path == "/s/nope" && w.Code != http.StatusNotFound {
				t.Fatalf("error page status = %d", w.Code)
			}
			if path != "/s/nope" && w.Code != http.StatusOK {
				t.Fatalf("page status = %d", w.Code)
			}
			if !strings.HasPrefix(strings.TrimSpace(w.Body.String()), "<!doctype html>") {
				t.Fatal("page must start with the doctype to render in standards mode")
			}
			assertBodyContains(t, w.Body.String(),
				`class="stage"`,
				`class="paper"`,
				`data-section="`+section+`"`,
				`class="drawn-heading"`,
				`<svg data-lang="ko"`,
				`<svg data-lang="en"`,
				`href='/static/css/village-art.css?v=`,
				`<meta name="color-scheme" content="only light">`,
				`href='/static/css/app.css?v=`,
			)
			if strings.Count(w.Body.String(), `class="d tab"`) != tabCount || !strings.Contains(w.Body.String(), `class="d title"`) || strings.Contains(w.Body.String(), `/static/js/draw/`) || strings.Contains(w.Body.String(), `/static/js/village.js`) {
				t.Fatal("navigation and headings must be delivered as finished artwork, without a browser drawing script")
			}
			if !regexp.MustCompile(`<a\b[^>]*data-tab="` + section + `"[^>]*aria-current="page"`).MatchString(w.Body.String()) {
				t.Fatal("active navigation must be rendered before JavaScript runs")
			}
			if path == "/" || path == "/api/" {
				assertBodyContains(t, w.Body.String(), `class="api-doc-layout`)
			}
		})
	}
}

func TestHTMLPagesHaveNoStoreCacheControl(t *testing.T) {
	_, router := newRouter(t)

	// Home page (200) must not be cached: the Dev flag and CSRF token are
	// per-request and a stale cached HTML can embed a <script> tag for a
	// route that no longer exists (e.g. debug.js after switching to prod),
	// causing the browser to fetch a 404 HTML page as JavaScript/CSS.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("home Cache-Control = %q, want no-store", cc)
	}

	// 404 page must also be no-store so the browser does not cache a stale
	// error page and miss a newly-created share at the same path.
	req = httptest.NewRequest(http.MethodGet, "/s/nope", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("404 Cache-Control = %q, want no-store", cc)
	}
}

func TestStaticFilesHaveRevalidateCacheControl(t *testing.T) {
	_, router := newRouter(t)

	// Static JS/CSS must revalidate so a browser that cached an old
	// progress.js (before a server-side update) always re-checks with
	// If-Modified-Since instead of serving a stale API mismatch. The
	// repoFile-based root resolves web/static from the test's working
	// directory too, so app.css is served as a real 200.
	req := httptest.NewRequest(http.MethodGet, "/static/css/app.css", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected static CSS 200, got %d", w.Code)
	}
	assertBodyContains(t, w.Body.String(), "color-scheme: only light;")
	if cc := w.Header().Get("Cache-Control"); cc != "no-cache, must-revalidate" {
		t.Fatalf("static Cache-Control = %q, want no-cache, must-revalidate", cc)
	}

	for _, path := range []string{"/static/img/favicon.ico", "/static/img/favicon.svg"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		w = httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected %s 200, got %d", path, w.Code)
		}
	}
}

func TestRobotsTxtAllowsOnlyAPIWithoutCreatingSession(t *testing.T) {
	_, router := newRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("robots.txt status = %d, want 200", w.Code)
	}
	want := "User-agent: *\nDisallow: /\n"
	if httpx.APIEnabled {
		want += "Allow: /api/\n"
	}
	if w.Body.String() != want {
		t.Fatalf("robots.txt body = %q", w.Body.String())
	}
	if contentType := w.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/plain") {
		t.Fatalf("robots.txt Content-Type = %q", contentType)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("robots.txt created session cookie: %q", w.Header().Get("Set-Cookie"))
	}
}

func TestPagesListEverySiteAssetForCaching(t *testing.T) {
	_, router := newRouter(t)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	// Every page gives prefetch.js the modules of all pages, including
	// imports no template names, and the language catalogs.
	assetList := regexp.MustCompile(`data-assets="([^"]+)"`)
	var urls []string
	for _, path := range []string{"/upload", "/s/nope", "/api/"} {
		list := assetList.FindStringSubmatch(get(path).Body.String())
		if list == nil {
			t.Fatalf("%s lacks the asset list", path)
		}
		assertBodyContains(t, regexp.MustCompile(`\?v=[0-9a-f]{12}`).ReplaceAllString(list[1], ""),
			"/static/js/share.js", "/static/js/admin-login.js", "/static/js/upload.js",
			"/static/js/download.js", "/static/vendor/fflate.mjs",
			"/static/i18n/en.json", "/static/i18n/ko.json",
		)
		urls = strings.Fields(list[1])
	}

	// Every listed URL is versioned and cacheable without revalidation.
	for _, url := range urls {
		w := get(url)
		if w.Code != http.StatusOK || !strings.Contains(url, "?v=") {
			t.Fatalf("hinted asset %s status = %d", url, w.Code)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Fatalf("hinted asset %s Cache-Control = %q", url, cc)
		}
	}
}

func TestVersionedStaticModulesImportVersionedURLs(t *testing.T) {
	_, router := newRouter(t)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}

	// A module served under one version must import the exact versioned
	// URLs, so an immutable copy never pairs with another module version.
	upload := get("/static/js/upload.js").Body.String()
	imports := regexp.MustCompile(`from\s*"(\./[^"]+)"`).FindAllStringSubmatch(upload, -1)
	if len(imports) == 0 {
		t.Fatal("upload.js has no relative imports")
	}
	for _, match := range imports {
		if !regexp.MustCompile(`\.m?js\?v=[0-9a-f]{12}$`).MatchString(match[1]) {
			t.Fatalf("upload.js import %q is not versioned", match[1])
		}
		target := "/static/js/" + strings.TrimPrefix(match[1], "./")
		if cc := get(target).Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Fatalf("import %s Cache-Control = %q", target, cc)
		}
	}

	// An outdated version must revalidate instead of being kept.
	if cc := get("/static/js/upload.js?v=000000000000").Header().Get("Cache-Control"); cc != "no-cache, must-revalidate" {
		t.Fatalf("stale version Cache-Control = %q", cc)
	}
	if w := get("/static/js/"); w.Code != http.StatusNotFound {
		t.Fatalf("static directory listing status = %d", w.Code)
	}
}

func TestBaseTemplateIncludesFavicon(t *testing.T) {
	_, router := newRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected home 200, got %d", w.Code)
	}
	for _, icon := range []string{
		`<link rel="icon" href='/static/img/favicon\.ico\?v=[0-9a-f]{12}' sizes="32x32">`,
		`<link rel="icon" href='/static/img/favicon\.svg\?v=[0-9a-f]{12}' type="image/svg\+xml">`,
	} {
		if !regexp.MustCompile(icon).MatchString(normalizeMarkup(w.Body.String())) {
			t.Fatalf("home page lacks %s", icon)
		}
	}
}

func TestAdminDashboardOmitsManualStorageCleanupAction(t *testing.T) {
	a, router := newRouter(t)
	insertAdminSession(t, a.DB, "admin-sid", "admin-csrf")

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Add("Cookie", "sid=admin-sid")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected admin dashboard 200, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "admin.cleanStorage") || strings.Contains(w.Body.String(), "/admin/storage/cleanup") {
		t.Fatalf("admin dashboard still exposes manual storage cleanup:\n%s", w.Body.String())
	}
}

func TestAdminSharesReconcilesDatabaseAndBlobFilesBeforeRendering(t *testing.T) {
	a, router := newRouter(t)
	insertAdminSession(t, a.DB, "cleanup-admin-sid", "cleanup-csrf")
	if err := os.MkdirAll(a.C.BlobDir, 0700); err != nil {
		t.Fatal(err)
	}
	registered := filepath.Join(a.C.BlobDir, "registered.file")
	orphan := filepath.Join(a.C.BlobDir, "unregistered.tmp")
	for _, path := range []string{registered, orphan} {
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := share.NewStore(a.DB)
	sh := sampleShare("00000000-0000-0000-0000-000000000104", "public", futureTS(time.Hour))
	sh.BlobPath = registered
	mustInsertShare(t, store, sh)
	missing := sampleShare("00000000-0000-0000-0000-000000000107", "public", futureTS(time.Hour))
	missing.BlobPath = filepath.Join(a.C.BlobDir, "missing.blob")
	mustInsertShare(t, store, missing)

	req := httptest.NewRequest(http.MethodGet, "/admin/shares", nil)
	req.Header.Add("Cookie", "sid=cleanup-admin-sid")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected admin shares 200, got %d", w.Code)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan file survived admin shares render: %v", err)
	}
	if _, err := os.Stat(registered); err != nil {
		t.Fatalf("registered file was removed: %v", err)
	}
	if _, ok := store.Get(missing.ID); ok {
		t.Fatal("database row with missing blob survived admin shares render")
	}
	if _, ok := store.Get(sh.ID); !ok {
		t.Fatal("synchronized Share row was removed")
	}
}

func TestAdminSharesOffersBulkSelection(t *testing.T) {
	a, router := newRouter(t)
	insertAdminSession(t, a.DB, "bulk-ui-admin-sid", "bulk-ui-csrf")
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000108"
	blob := filepath.Join(a.C.BlobDir, id+".blob")
	if err := os.WriteFile(blob, []byte("select me"), 0600); err != nil {
		t.Fatal(err)
	}
	sh := sampleShare(id, "public", futureTS(time.Hour))
	sh.BlobPath = blob
	mustInsertShare(t, store, sh)

	req := httptest.NewRequest(http.MethodGet, "/admin/shares", nil)
	req.Header.Add("Cookie", "sid=bulk-ui-admin-sid")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected admin shares 200, got %d", w.Code)
	}
	assertBodyContains(t, w.Body.String(),
		`class="numbered-page"`,
		`action="/admin/shares/delete"`,
		`id="selectAllShares"`,
		`name="ids" value="`+id+`"`,
		`data-i18n="admin.deleteSelected"`,
		`/static/js/admin-shares.js`,
	)
}

func TestAdminBulkDeleteRemovesSelectedBlobAndDatabasePairs(t *testing.T) {
	a, router := newRouter(t)
	insertAdminSession(t, a.DB, "bulk-delete-admin-sid", "bulk-delete-csrf")
	store := share.NewStore(a.DB)
	selected := []string{
		"00000000-0000-0000-0000-000000000109",
		"00000000-0000-0000-0000-000000000110",
	}
	unselected := "00000000-0000-0000-0000-000000000111"
	paths := map[string]string{}
	for _, id := range append(selected, unselected) {
		blob := filepath.Join(a.C.BlobDir, id+".blob")
		if err := os.WriteFile(blob, []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
		sh := sampleShare(id, "public", futureTS(time.Hour))
		sh.BlobPath = blob
		mustInsertShare(t, store, sh)
		paths[id] = blob
	}

	body := "csrf=bulk-delete-csrf&ids=" + selected[0] + "&ids=" + selected[1]
	req := httptest.NewRequest(http.MethodPost, "/admin/shares/delete", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Add("Cookie", "sid=bulk-delete-admin-sid")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/shares?delete=done&removed=2&failed=0" {
		t.Fatalf("bulk delete response = %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, id := range selected {
		if _, ok := store.Get(id); ok {
			t.Fatalf("selected database row %s remains", id)
		}
		if _, err := os.Stat(paths[id]); !os.IsNotExist(err) {
			t.Fatalf("selected blob %s remains: %v", id, err)
		}
	}
	if _, ok := store.Get(unselected); !ok {
		t.Fatal("unselected database row was removed")
	}
	if _, err := os.Stat(paths[unselected]); err != nil {
		t.Fatalf("unselected blob was removed: %v", err)
	}
}

func TestAdminBulkDeleteDropsMetadataWhenRegisteredPathIsNotAFile(t *testing.T) {
	a, router := newRouter(t)
	insertAdminSession(t, a.DB, "failed-delete-admin-sid", "failed-delete-admin-csrf")
	store := share.NewStore(a.DB)
	id := "00000000-0000-0000-0000-000000000106"
	sh := sampleShare(id, "public", futureTS(time.Hour))
	sh.BlobPath = filepath.Join(a.C.BlobDir, "directory-not-blob")
	if err := os.Mkdir(sh.BlobPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sh.BlobPath, "child"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	mustInsertShare(t, store, sh)

	req := httptest.NewRequest(http.MethodPost, "/admin/shares/delete", strings.NewReader("csrf=failed-delete-admin-csrf&ids="+id))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Add("Cookie", "sid=failed-delete-admin-sid")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/shares?delete=done&removed=1&failed=0" {
		t.Fatalf("bulk delete response = %d %q", w.Code, w.Header().Get("Location"))
	}
	if _, ok := store.Get(id); ok {
		t.Fatal("database row survived after registered blob path was not a file")
	}
	if _, err := os.Stat(filepath.Join(sh.BlobPath, "child")); !os.IsNotExist(err) {
		t.Fatalf("orphan child file survived: %v", err)
	}
}
