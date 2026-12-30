package api

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"github.com/black-sight/lure/internal/auth"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/library"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type fixture struct {
	handler    http.Handler
	credential *auth.Credential
	token, dir string
	store      *library.Store
	cookie     *http.Cookie
	csrf       string
}

func setup(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "admin.token")
	if err := auth.Create(path); err != nil {
		t.Fatal(err)
	}
	credential, err := auth.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err := library.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	handler, err := New(credential, store, "127.0.0.1:3491", "test")
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{handler: handler, credential: credential, token: token, dir: dir, store: store}
	w := f.browser("GET", "/login", "", nil)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("login page unavailable: %d", w.Code)
	}
	form := url.Values{"username": {"admin"}, "password": {token}, "csrf": {w.Header().Get("X-CSRF-Token")}}
	w = f.browser("POST", "/login", form.Encode(), w.Result().Cookies()[0])
	if w.Code != 303 || w.Header().Get("Location") != "/dashboard" {
		t.Fatalf("login did not open dashboard: %d", w.Code)
	}
	f.cookie = w.Result().Cookies()[0]
	w = f.browser("GET", "/dashboard", "", f.cookie)
	if w.Code != 200 {
		t.Fatalf("dashboard unavailable: %d", w.Code)
	}
	f.csrf = w.Header().Get("X-CSRF-Token")
	return f
}

func (f fixture) browser(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:3491"+path, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}
func (f fixture) request(method, path, body, token, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:3491"+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if !strings.HasPrefix(path, "/api/") && token == f.token {
		r.AddCookie(f.cookie)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}
func TestAuthenticationAndLocalBoundary(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/dashboard", "/qr", "/api/v1/health"} {
		for _, token := range []string{"", "incorrect"} {
			want := 303
			if strings.HasPrefix(path, "/api/") {
				want = 401
			}
			if f.request("GET", path, "", token, "").Code != want {
				t.Fatal("authentication not required")
			}
		}
		w := f.request("GET", path, "", f.token, "")
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("authenticated request failed")
		}
	}
	for _, path := range []string{"/qr", "/qr/1/download", "/api/v1/qr"} {
		want := 303
		if strings.HasPrefix(path, "/api/") {
			want = 401
		}
		if f.request("POST", path, `{}`, "", "application/json").Code != want {
			t.Fatal("generation without authentication")
		}
	}
	for _, kind := range []string{"host", "origin", "fetch-site"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:3491/api/v1/qr", strings.NewReader(`{}`))
		r.SetBasicAuth("admin", f.token)
		switch kind {
		case "host":
			r.Host = "external.invalid:3491"
		case "origin":
			r.Header.Set("Origin", "https://external.invalid")
		case "fetch-site":
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("cross-origin request accepted")
		}
	}
	if _, err := New(nil, f.store, "127.0.0.1:3491", "test"); err != fault.Configuration {
		t.Fatal("missing credential accepted")
	}
	if _, err := New(f.credential, f.store, "0.0.0.0:3491", "test"); err != fault.Configuration {
		t.Fatal("public listener accepted")
	}
}

func TestGeneratorSavesExactDestinationOnceWithoutFetching(t *testing.T) {
	f := setup(t)
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer remote.Close()
	destination := remote.URL + "/private-example?value=SAVED_LOCALLY_29b3&next=%2Fhome"
	before, err := os.ReadFile(filepath.Join(f.dir, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"png", "svg"} {
		body, _ := json.Marshal(map[string]string{"url": destination, "format": format})
		w := f.request("POST", "/api/v1/qr", string(body), f.token, "application/json")
		if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="lure-qr.`+format+`"` {
			t.Fatal("image download failed")
		}
		if format == "png" {
			img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
			if err != nil {
				t.Fatal(err)
			}
			code, err := qrcode.NewQRCodeReader().Decode(bitmap, nil)
			if err != nil || code.GetText() != destination {
				t.Fatal("API QR destination differs")
			}
		} else {
			var doc struct {
				Text []string `xml:"text"`
			}
			if xml.Unmarshal(w.Body.Bytes(), &doc) != nil || strings.Join(doc.Text[1:], "") != destination {
				t.Fatal("SVG destination differs")
			}
		}
	}
	overview, err := f.store.Overview(0, 10)
	if err != nil || overview.Total != 1 || overview.Codes[0].URL != destination {
		t.Fatal("QR generation did not save the exact destination idempotently")
	}
	info, err := os.Stat(filepath.Join(f.dir, "library.db"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("database is not private")
	}
	after, err := os.ReadFile(filepath.Join(f.dir, "admin.token"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("generation changed credential")
	}
	if requests.Load() != 0 {
		t.Fatal("destination was fetched")
	}
}

func TestGoHasNoCloudServicesOrLegacyRoutes(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/runs", "/runs/example", "/learn/example", "/learn/example/actions", "/learn/example/quiz", "/training", "/privacy", "/privacy/run/example", "/admin/exercises", "/admin/privacy/delete", "/admin/privacy/backups", "/api/v1/exercises", "/api/v1/runs", "/api/v1/scenarios", "/api/v1/lessons", "/api/v1/runs/example/report", "/api/v1/runs/example/training", "/api/v1/links/example", "/api/v1/privacy", "/api/v1/privacy/deletions", "/api/v1/privacy/backups", "/api/v1/export", "/api/v1/audit", "/api/v1/inspect"} {
		for _, method := range []string{"GET", "POST"} {
			if f.request(method, path, `{}`, f.token, "application/json").Code != 404 {
				t.Fatalf("Cloud-only route exists: %s %s", method, path)
			}
		}
	}
	w := f.request("GET", "/dashboard", "", f.token, "")
	for _, label := range []string{"Create exercise", "Create run", "Training results", "Retention policy", "Participant roster", "Passing score", "Inspect QR"} {
		if strings.Contains(w.Body.String(), label) {
			t.Fatal("Go advertises a removed feature")
		}
	}
}

func TestBoundedInputAndFormConfirmation(t *testing.T) {
	f := setup(t)
	marker := "REJECTED_PRIVATE_MARKER_d239"
	for _, body := range []string{`{"url":"file:///` + marker + `","format":"png"}`, `{"url":"https://example.invalid","format":"png","extra":"` + marker + `"}`, `{} {"extra":"` + marker + `"}`, `{"url":"` + strings.Repeat("x", 17<<10) + marker + `"}`} {
		w := f.request("POST", "/api/v1/qr", body, f.token, "application/json")
		if w.Code != 400 || strings.Contains(w.Body.String(), marker) {
			t.Fatal("invalid input accepted or reflected")
		}
	}
	form := url.Values{"url": {"https://example.invalid/?q=%3Cexample%3E&x=1"}}
	if f.request("POST", "/qr", form.Encode(), f.token, "application/x-www-form-urlencoded").Code != 403 {
		t.Fatal("missing form token accepted")
	}
	form.Set("csrf", f.csrf)
	w := f.request("POST", "/qr", form.Encode(), f.token, "application/x-www-form-urlencoded")
	if w.Code != 303 || w.Header().Get("Location") != "/qr/1" {
		t.Fatal("create did not redirect to saved code")
	}
	w = f.request("GET", w.Header().Get("Location"), "", f.token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "data:image/png;base64,") || !strings.Contains(w.Body.String(), "&amp;x=1") {
		t.Fatal("preview failed or URL was not escaped")
	}
	form.Add("url", "https://another.invalid")
	if f.request("POST", "/qr", form.Encode(), f.token, "application/x-www-form-urlencoded").Code != 400 {
		t.Fatal("duplicate form field accepted")
	}
}
