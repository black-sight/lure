package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/black-sight/lure/internal/auth"
	"github.com/black-sight/lure/internal/library"
)

func TestBrowserLoginDashboardAndExplicitLogout(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/", "/dashboard", "/qr", "/qr/1"} {
		w := f.browser("GET", path, "", nil)
		if w.Code != 303 || w.Header().Get("Location") != "/login" || w.Header().Get("WWW-Authenticate") != "" {
			t.Fatalf("private page did not use login page: %s", path)
		}
	}
	for _, path := range []string{"/", "/login"} {
		w := f.browser("GET", path, "", f.cookie)
		if w.Code != 303 || w.Header().Get("Location") != "/dashboard" {
			t.Fatal("signed-in entry missed dashboard")
		}
	}
	if !f.cookie.HttpOnly || f.cookie.MaxAge < 13*24*3600 || f.cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("login cookie is not private and persistent")
	}
	w := f.browser("GET", "/dashboard", "", f.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="saved-count">0`) || !strings.Contains(w.Body.String(), `aria-current="page">Dashboard`) {
		t.Fatal("dashboard overview missing")
	}
	if strings.Contains(w.Body.String(), `type="date"`) || strings.Contains(w.Body.String(), "A web address. A QR code.") {
		t.Fatal("dashboard still opens the generator or requires dates")
	}
	if f.browser("GET", "/logout", "", f.cookie).Code == 303 {
		t.Fatal("GET logged out the browser")
	}
	if f.browser("POST", "/logout", "", f.cookie).Code != 403 {
		t.Fatal("logout accepted without CSRF")
	}
	w = f.browser("POST", "/logout", url.Values{"csrf": {f.csrf}}.Encode(), f.cookie)
	if w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatal("logout failed")
	}
	if cookies := w.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge != -1 {
		t.Fatal("cookie not cleared")
	}
	if f.browser("GET", "/dashboard", "", f.cookie).Code != 303 {
		t.Fatal("old cookie still authenticates after logout")
	}
	if f.browser("GET", "/dashboard/activity", "", f.cookie).Code != 401 {
		t.Fatal("activity endpoint leaked after logout")
	}
}

func TestLoginCSRFIsolationRotationAndBadCredentials(t *testing.T) {
	f := setup(t)
	a := f.browser("GET", "/login", "", nil)
	b := f.browser("GET", "/login", "", nil)
	cookieA, cookieB := a.Result().Cookies()[0], b.Result().Cookies()[0]
	form := url.Values{"username": {"admin"}, "password": {f.token}, "csrf": {a.Header().Get("X-CSRF-Token")}}
	for _, cookie := range []*http.Cookie{nil, cookieB} {
		if f.browser("POST", "/login", form.Encode(), cookie).Code != 403 {
			t.Fatal("another session's CSRF token accepted")
		}
	}
	form.Set("password", "wrong-password-private-marker")
	w := f.browser("POST", "/login", form.Encode(), cookieA)
	if w.Code != 401 || strings.Contains(w.Body.String(), "wrong-password-private-marker") || w.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("bad login exposed password or browser dialog")
	}
	form.Set("password", f.token)
	form.Set("username", "somebody-else")
	if f.browser("POST", "/login", form.Encode(), cookieA).Code != 401 {
		t.Fatal("non-admin login accepted")
	}
	form.Set("username", "admin")
	w = f.browser("POST", "/login", form.Encode(), cookieA)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Value == cookieA.Value {
		t.Fatal("login did not rotate session")
	}
	if f.browser("GET", "/dashboard", "", cookieA).Code != 303 {
		t.Fatal("anonymous pre-login session gained access")
	}
	if f.browser("POST", "/qr", url.Values{"csrf": {f.csrf}, "url": {"https://example.invalid"}}.Encode(), w.Result().Cookies()[0]).Code != 403 {
		t.Fatal("form token from another authenticated session accepted")
	}
}

func TestSessionAndDashboardSurviveServerRestartAndCredentialRotation(t *testing.T) {
	f := setup(t)
	code, err := f.store.Save("https://example.invalid/survives-restart")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := library.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f.handler, err = New(f.credential, store, "127.0.0.1:3491", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	w := f.browser("GET", "/dashboard", "", f.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), code.URL) || !strings.Contains(w.Body.String(), "1.0.0") {
		t.Fatal("restart lost session or library")
	}
	path := filepath.Join(f.dir, "replacement.token")
	if err := auth.Create(path); err != nil {
		t.Fatal(err)
	}
	credential, err := auth.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f.handler, err = New(credential, store, "127.0.0.1:3491", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if f.browser("GET", "/dashboard", "", f.cookie).Code != 303 {
		t.Fatal("retired credential's session still accepted")
	}
}

func TestActiveSessionsRenewAndExpiredSessionsFailClosed(t *testing.T) {
	f := setup(t)
	manager := scs.New()
	manager.Store = f.store
	ctx, err := manager.Load(context.Background(), f.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	manager.Put(ctx, "renewed_at", time.Now().Add(-8*24*time.Hour).Unix())
	manager.SetDeadline(ctx, time.Now().Add(6*24*time.Hour))
	if _, _, err := manager.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	w := f.browser("GET", "/dashboard", "", f.cookie)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Value == f.cookie.Value {
		t.Fatal("active session not renewed")
	}
	if f.browser("GET", "/dashboard", "", f.cookie).Code != 303 {
		t.Fatal("rotated session reused")
	}
	current := w.Result().Cookies()[0]
	ctx, err = manager.Load(context.Background(), current.Value)
	if err != nil {
		t.Fatal(err)
	}
	manager.SetDeadline(ctx, time.Now().Add(-time.Minute))
	if _, _, err := manager.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if f.browser("GET", "/dashboard", "", current).Code != 303 {
		t.Fatal("expired session accepted")
	}
}

func TestDashboardActivityAndSavedDownloads(t *testing.T) {
	f := setup(t)
	urlValue := "https://example.invalid/?q=%3Cscript%3E&next=%2Fhome"
	form := url.Values{"url": {urlValue}, "csrf": {f.csrf}}
	w := f.browser("POST", "/qr", form.Encode(), f.cookie)
	if w.Code != 303 {
		t.Fatal("create failed")
	}
	w = f.browser("GET", "/dashboard/activity", "", f.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="saved-count">1`) || !strings.Contains(w.Body.String(), "&amp;next=%2Fhome") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("live overview missing or unsafe")
	}
	for _, format := range []string{"png", "svg"} {
		w = f.browser("POST", "/qr/1/download", url.Values{"format": {format}, "csrf": {f.csrf}}.Encode(), f.cookie)
		if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="lure-qr.`+format+`"` {
			t.Fatal("saved code download failed")
		}
	}
	for _, path := range []string{"/qr/0", "/qr/01", "/qr/999999", "/qr/18446744073709551616", "/qr/page/0", "/qr/page/garbage"} {
		if f.browser("GET", path, "", f.cookie).Code != 404 {
			t.Fatalf("invalid ID accepted: %s", path)
		}
	}
	if f.browser("GET", "/dashboard/activity", "", nil).Code != 401 {
		t.Fatal("public live overview")
	}
	// A browser session alone never authenticates the programmatic image API.
	if f.browser("POST", "/api/v1/qr", `{}`, f.cookie).Code != 401 {
		t.Fatal("API accepted implicit cookie authority")
	}
	for _, kind := range []string{"origin", "host", "fetch-site"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:3491/qr", strings.NewReader(form.Encode()))
		r.AddCookie(f.cookie)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		switch kind {
		case "origin":
			r.Header.Set("Origin", "https://external.invalid")
		case "host":
			r.Host = "external.invalid:3491"
		case "fetch-site":
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("cross-origin browser mutation accepted")
		}
	}
}

func TestLoginBudgetAndBoundedInputs(t *testing.T) {
	f := setup(t)
	w := f.browser("GET", "/login", "", nil)
	cookie := w.Result().Cookies()[0]
	csrf := w.Header().Get("X-CSRF-Token")
	for _, body := range []string{
		url.Values{"username": {"admin", "other"}, "password": {f.token}, "csrf": {csrf}}.Encode(),
		url.Values{"username": {"admin"}, "password": {f.token}, "csrf": {csrf}, "return_to": {"https://external.invalid"}}.Encode(),
		"password=" + strings.Repeat("x", 17<<10),
	} {
		if f.browser("POST", "/login", body, cookie).Code != 400 {
			t.Fatal("unbounded or ambiguous login accepted")
		}
	}
	for range 60 {
		w = f.browser("GET", "/login", "", nil)
	}
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" || len(w.Result().Cookies()) != 0 {
		t.Fatal("login budget missing or still creates sessions")
	}
	if f.browser("GET", "/dashboard", "", f.cookie).Code != 200 {
		t.Fatal("login throttling blocked signed-in dashboard")
	}
}
