package participant

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/black-sight/lure/internal/campaigns"
	"github.com/black-sight/lure/internal/library"
)

func setup(t *testing.T) (*campaigns.Service, campaigns.Campaign, http.Handler, *library.Store) {
	t.Helper()
	db, e := library.Open(filepath.Join(t.TempDir(), "private"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	service, e := campaigns.New(db.Database(), "http://127.0.0.1:3492")
	if e != nil {
		t.Fatal(e)
	}
	group, e := service.SaveGroup(campaigns.Group{Name: "Test"}, "email,first_name\nperson@example.invalid,Person")
	if e != nil {
		t.Fatal(e)
	}
	c, e := service.SaveDraft(campaigns.Draft{Name: "Authorized test", Channel: "email", GroupID: group.ID, EmailID: 1, LandingID: 2, ProfileID: 1, EndsAt: time.Now().Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	if e = service.Change(c.ID, c.Version, "launch", true); e != nil {
		t.Fatal(e)
	}
	c, _ = service.Campaign(c.ID)
	handler, e := New(service)
	if e != nil {
		t.Fatal(e)
	}
	return service, c, handler, db
}
func request(h http.Handler, method, path, body, contentType string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:3492"+path, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestParticipantVisitsEntriesAndReportsAreSeparate(t *testing.T) {
	s, c, h, _ := setup(t)
	base := "/e/" + c.Recipients[0].Token
	w := request(h, "GET", base, "", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `name="password"`) || strings.Contains(w.Body.String(), `name="email"`) {
		t.Fatal("landing page unavailable or named fields could submit content")
	}
	if w.Header().Get("X-Robots-Tag") == "" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("participant privacy headers")
	}
	state, _ := s.Campaign(c.ID)
	if state.Summary().Totals.Viewed != 1 || state.Summary().Totals.Entered != 0 {
		t.Fatal("view confused with entry")
	}
	w = request(h, "POST", base+"/event", `{"event":"entered"}`, "application/json")
	if w.Code != 204 {
		t.Fatal("entry event failed")
	}
	request(h, "POST", base+"/event", `{"event":"entered"}`, "application/json")
	state, _ = s.Campaign(c.ID)
	if state.Summary().Totals.Entered != 1 {
		t.Fatal("event replay counted twice")
	}
	if request(h, "POST", base+"/event", `{"event":"submitted"}`, "application/json").Code != 204 {
		t.Fatal("submit event failed")
	}
	if request(h, "POST", base+"/report", "", "application/x-www-form-urlencoded").Code != 200 {
		t.Fatal("report failed")
	}
	state, _ = s.Campaign(c.ID)
	if state.Summary().Totals.Reported != 1 || state.Summary().Totals.Submitted != 1 {
		t.Fatal("fixed outcomes missing")
	}
}
func TestUnknownFieldsNeverReachStorageAndNoScriptHasNoNamedInputs(t *testing.T) {
	s, c, h, db := setup(t)
	base := "/e/" + c.Recipients[0].Token
	marker := "SECRET_CANARY_do_not_collect_12789"
	for _, body := range []string{`{"event":"entered","password":"` + marker + `"}`, `{"event":"entered","event":"submitted"}`, `{"event":"` + marker + `"}`, strings.Repeat(marker, 40)} {
		w := request(h, "POST", base+"/event", body, "application/json")
		if w.Code != 400 || strings.Contains(w.Body.String(), marker) {
			t.Fatal("arbitrary body accepted or reflected")
		}
	}
	for _, endpoint := range []string{"/continue", "/report"} {
		w := request(h, "POST", base+endpoint, "password="+marker, "application/x-www-form-urlencoded")
		if w.Code != 400 {
			t.Fatal("field submission accepted")
		}
	}
	state, _ := s.Campaign(c.ID)
	if state.Summary().Totals.Entered != 0 {
		t.Fatal("rejected body recorded")
	}
	raw, e := os.ReadFile(db.Database().Path())
	if e != nil || bytes.Contains(raw, []byte(marker)) {
		t.Fatal("participant value persisted")
	}
	if request(h, "POST", base+"/continue", "", "application/x-www-form-urlencoded").Code != 303 {
		t.Fatal("no-script action failed")
	}
	state, _ = s.Campaign(c.ID)
	if state.Summary().Totals.Submitted != 1 || state.Summary().Totals.Entered != 0 {
		t.Fatal("blank/no-script submit claimed typed information")
	}
}
func TestPublicListenerCannotAccessAdministrationAndBlocksCrossOriginPosts(t *testing.T) {
	_, c, h, _ := setup(t)
	for _, path := range []string{"/", "/login", "/dashboard", "/campaigns", "/groups", "/sending-profiles", "/api/v1/health", "/mailbox"} {
		if request(h, "GET", path, "", "").Code != 404 {
			t.Fatal("public administrator route", path)
		}
	}
	for _, variant := range []string{"host", "origin", "fetch-site", "query"} {
		base := "http://127.0.0.1:3492/e/" + c.Recipients[0].Token + "/event"
		if variant == "query" {
			base += "?password=secret"
		}
		r := httptest.NewRequest("POST", base, strings.NewReader(`{"event":"entered"}`))
		r.Header.Set("Content-Type", "application/json")
		switch variant {
		case "host":
			r.Host = "external.invalid"
		case "origin":
			r.Header.Set("Origin", "https://external.invalid")
		case "fetch-site":
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 && w.Code != 404 {
			t.Fatal("unexpected public request accepted", variant, w.Code)
		}
	}
}
func TestPauseAndFinishRevokeParticipantPagesAndTracking(t *testing.T) {
	s, c, h, _ := setup(t)
	base := "/e/" + c.Recipients[0].Token
	if e := s.Change(c.ID, c.Version, "pause", true); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{base, base + "/open.gif", base + "/feedback", base + "/report"} {
		if request(h, "GET", path, "", "").Code != 404 {
			t.Fatal("paused campaign exposed", path)
		}
	}
	if request(h, "POST", base+"/event", `{"event":"entered"}`, "application/json").Code != 404 {
		t.Fatal("paused event accepted")
	}
	s.WorkOnce(context.Background())
	current, _ := s.Campaign(c.ID)
	if current.Summary().Totals.Previewed != 0 {
		t.Fatal("paused campaign delivered")
	}
}
func TestPublicBudgetsBoundRepeatedRequests(t *testing.T) {
	_, c, h, _ := setup(t)
	var w *httptest.ResponseRecorder
	for range 121 {
		w = request(h, "GET", "/e/"+c.Recipients[0].Token, "", "")
	}
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatal("public budget absent")
	}
}
