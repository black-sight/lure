package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/black-sight/lure/internal/campaigns"
)

func TestCampaignScreensAndLaunchWorkflow(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/campaigns", "/campaigns/new", "/groups", "/groups/new", "/email-templates", "/email-templates/new", "/email-templates/1/edit", "/email-templates/1/preview", "/landing-pages", "/landing-pages/2/edit", "/landing-pages/2/preview", "/sending-profiles", "/sending-profiles/new", "/sending-profiles/1/edit", "/mailbox"} {
		if w := f.browser("GET", path, "", f.cookie); w.Code != 200 {
			t.Fatalf("screen %s failed: %d", path, w.Code)
		}
		if f.browser("GET", path, "", nil).Code != 303 {
			t.Fatal("campaign management unauthenticated", path)
		}
	}
	form := url.Values{"name": {"Engineering"}, "csv": {"email,first_name\nalex@example.invalid,Alex"}, "csrf": {f.csrf}, "version": {"0"}}
	w := f.browser("POST", "/groups", form.Encode(), f.cookie)
	if w.Code != 303 {
		t.Fatal("group import failed", w.Code)
	}
	form = url.Values{"name": {"Email campaign"}, "channel": {"email"}, "group_id": {"1"}, "email_id": {"1"}, "landing_id": {"2"}, "profile_id": {"1"}, "starts_at": {""}, "ends_at": {time.Now().UTC().Add(time.Hour).Format("2006-01-02T15:04")}, "csrf": {f.csrf}, "version": {"0"}}
	w = f.browser("POST", "/campaigns", form.Encode(), f.cookie)
	if w.Code != 303 || w.Header().Get("Location") != "/campaigns/1" {
		t.Fatal("campaign create failed", w.Code)
	}
	w = f.browser("GET", "/campaigns/1", "", f.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Start local preview") || !strings.Contains(w.Body.String(), "alex@example.invalid") {
		t.Fatal("review missing frozen recipients")
	}
	form = url.Values{"csrf": {f.csrf}, "version": {"1"}, "action": {"launch"}}
	if f.browser("POST", "/campaigns/1/actions", form.Encode(), f.cookie).Code != 400 {
		t.Fatal("unconfirmed launch accepted")
	}
	form.Set("confirmed", "yes")
	w = f.browser("POST", "/campaigns/1/actions", form.Encode(), f.cookie)
	if w.Code != 303 {
		t.Fatal("launch failed")
	}
	for _, path := range []string{"/campaigns/1", "/campaigns/1/activity/0", "/campaigns/1/message/0", "/mailbox"} {
		if f.browser("GET", path, "", f.cookie).Code != 200 {
			t.Fatal("launched view failed", path)
		}
	}
	if f.browser("GET", "/campaigns/1/qr/0", "", f.cookie).Code != 200 {
		t.Fatal("participant QR download failed")
	}
	w = f.browser("GET", "/dashboard/activity", "", f.cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Email campaign") || !strings.Contains(w.Body.String(), "Active campaigns") {
		t.Fatal("dashboard not showing campaigns")
	}
	if f.browser("GET", "/campaigns/1/edit", "", f.cookie).Code != 409 {
		t.Fatal("active campaign edit enabled")
	}
}
func TestCSVUploadIsBoundedAndUsesSameCSRFAndParsing(t *testing.T) {
	f := setup(t)
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	writer.WriteField("csrf", f.csrf)
	writer.WriteField("version", "0")
	writer.WriteField("name", "Uploaded group")
	part, _ := writer.CreateFormFile("csv_file", "../../ignored-path.csv")
	part.Write([]byte("First Name,Last Name,Email,Position\nAlex,Example,alex@example.invalid,IT"))
	writer.Close()
	r := httptest.NewRequest("POST", "http://127.0.0.1:3491/groups", &buffer)
	r.AddCookie(f.cookie)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal("valid CSV upload failed", w.Code)
	}
	for _, body := range []url.Values{
		{"name": {"Missing CSRF"}, "csv": {"email\na@example.invalid"}},
		{"name": {"Duplicate column"}, "csv": {"email,email\na@example.invalid,b@example.invalid"}, "csrf": {f.csrf}},
		{"name": {"Extra field"}, "csv": {"email\na@example.invalid"}, "csrf": {f.csrf}, "unexpected": {"x"}},
	} {
		w = f.browser("POST", "/groups", body.Encode(), f.cookie)
		if w.Code != 400 && w.Code != 403 {
			t.Fatal("invalid upload accepted")
		}
	}
}
func TestSMTPSecretsStayOutOfHTMLAndFailedRequests(t *testing.T) {
	f := setup(t)
	marker := "SMTP_PRIVATE_DO_NOT_RENDER_199"
	form := url.Values{"csrf": {f.csrf}, "version": {"0"}, "name": {"Test gateway"}, "mode": {"smtp"}, "host": {"smtp.example.invalid"}, "port": {"587"}, "security": {"starttls"}, "username": {"operator"}, "password": {marker}, "from_name": {"Team"}, "from_email": {"training@example.invalid"}, "rate": {"30"}}
	if f.browser("POST", "/sending-profiles", form.Encode(), f.cookie).Code != 303 {
		t.Fatal("SMTP profile creation failed")
	}
	for _, path := range []string{"/sending-profiles", "/sending-profiles/2/edit"} {
		w := f.browser("GET", path, "", f.cookie)
		if w.Code != 200 || strings.Contains(w.Body.String(), marker) {
			t.Fatal("SMTP password reflected")
		}
	}
	form.Set("host", "unsafe/host")
	w := f.browser("POST", "/sending-profiles", form.Encode(), f.cookie)
	if w.Code != 400 || strings.Contains(w.Body.String(), marker) {
		t.Fatal("invalid profile leaked a secret")
	}
}
func TestTemplateInjectionIsEscapedAndPreviewIsIsolated(t *testing.T) {
	f := setup(t)
	form := url.Values{"csrf": {f.csrf}, "version": {"0"}, "name": {`<script>private()</script>`}, "subject": {`Document " onmouseover="private()`}, "body": {"Hello {{.FirstName}}"}, "html": {`<script>private()</script><p onclick="private()">Hi</p><img src="https://external.invalid/track">`}, "button": {"Continue"}}
	w := f.browser("POST", "/email-templates", form.Encode(), f.cookie)
	if w.Code != 303 {
		t.Fatal("template save failed")
	}
	w = f.browser("GET", "/email-templates", "", f.cookie)
	if strings.Contains(w.Body.String(), "<script>private()") {
		t.Fatal("stored template XSS")
	}
	w = f.browser("GET", "/email-templates/3/preview", "", f.cookie)
	if w.Code != 200 || strings.Contains(w.Body.String(), "onclick") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "img-src 'none'") {
		t.Fatal("unsafe preview")
	}
}
func TestCampaignPaginationAndCrossCampaignIndices(t *testing.T) {
	f := setup(t)
	s, e := campaigns.New(f.store.Database(), "http://127.0.0.1:3492")
	if e != nil {
		t.Fatal(e)
	}
	var csv strings.Builder
	csv.WriteString("email\n")
	for i := range 105 {
		fmt.Fprintf(&csv, "p%d@example.invalid\n", i)
	}
	g, e := s.SaveGroup(campaigns.Group{Name: "Large group"}, csv.String())
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.SaveDraft(campaigns.Draft{Name: "Pagination", Channel: "email", GroupID: g.ID, EmailID: 1, LandingID: 2, ProfileID: 1, EndsAt: time.Now().Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	for path, want := range map[string]int{"/campaigns/1": 100, "/campaigns/1/page/1": 5} {
		w := f.browser("GET", path, "", f.cookie)
		if w.Code != 200 {
			t.Fatal("pagination response", w.Code)
		}
		rows := regexp.MustCompile(`<tr><td><strong>`).FindAllString(w.Body.String(), -1)
		if len(rows) != want {
			t.Fatalf("unbounded recipient table: %d", len(rows))
		}
	}
	for _, path := range []string{"/campaigns/1/message/105", "/campaigns/1/message/-1", "/campaigns/1/page/999", "/campaigns/0", "/campaigns/0001"} {
		if f.browser("GET", path, "", f.cookie).Code != 404 {
			t.Fatal("invalid campaign reference accepted", path)
		}
	}
	summaries, _ := s.Summaries()
	encoded, _ := json.Marshal(summaries)
	if strings.Contains(string(encoded), c.Recipients[0].Email) {
		t.Fatal("summaries retain recipient rows")
	}
}

func TestMigrationDownloadRequiresLoginCSRFAndConfirmation(t *testing.T) {
	f := setup(t)
	form := url.Values{"csrf": {f.csrf}, "confirmed": {"true"}}
	if f.browser("POST", "/migration", form.Encode(), nil).Code != 303 {
		t.Fatal("anonymous migration allowed")
	}
	if f.browser("POST", "/migration", "confirmed=true", f.cookie).Code != 403 {
		t.Fatal("missing CSRF accepted")
	}
	form.Set("confirmed", "false")
	if f.browser("POST", "/migration", form.Encode(), f.cookie).Code != 400 {
		t.Fatal("unconfirmed participant transfer accepted")
	}
	form.Set("confirmed", "true")
	w := f.browser("POST", "/migration", form.Encode(), f.cookie)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal("migration download failed", w.Code)
	}
	var data map[string]any
	if json.Unmarshal(w.Body.Bytes(), &data) != nil || data["source_schema"] != float64(4) {
		t.Fatal("wrong migration format")
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("private migration response was cacheable")
	}
}
