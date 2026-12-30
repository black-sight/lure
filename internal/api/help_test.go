package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/black-sight/lure/internal/campaigns"
)

func TestHelpIsPublicWithoutExposingSetupOrCreatingAnonymousSessions(t *testing.T) {
	f := setup(t)
	w := f.browser("GET", "/help", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Create your first test campaign") {
		t.Fatal("public manual missing")
	}
	if strings.Contains(w.Body.String(), `id="setup-checklist"`) || len(w.Result().Cookies()) != 0 || w.Header().Get("X-CSRF-Token") != "" {
		t.Fatal("public help exposed setup or allocated an anonymous session")
	}
	if f.browser("POST", "/help", "", f.cookie).Code == http.StatusOK {
		t.Fatal("help accepted a mutation")
	}
	w = f.browser("GET", "/help/recipients.csv", "", nil)
	people, err := campaigns.ParseCSV(w.Body.String())
	if w.Code != 200 || err != nil || len(people) != 1 || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal("example download cannot be imported")
	}
	if !strings.HasSuffix(people[0].Email, "@example.invalid") {
		t.Fatal("example has a real delivery address")
	}
}

func TestHelpChecksReflectSetupWithoutClaimingDeliveryOrExposingSecrets(t *testing.T) {
	f := setup(t)
	svc, err := campaigns.New(f.store.Database(), "https://awareness.example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.SaveGroup(campaigns.Group{Name: "PRIVATE_GROUP_MARKER"}, "email\nprivate-recipient@example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.SaveProfile(campaigns.Profile{Name: "PRIVATE_PROFILE_MARKER", Mode: "smtp", Host: "smtp.example.invalid", Port: 587, Security: "starttls", Username: "PRIVATE_USERNAME_MARKER", FromEmail: "training@example.invalid", Rate: 10}, "PRIVATE_PASSWORD_MARKER")
	if err != nil {
		t.Fatal(err)
	}
	f.handler, err = New(f.credential, f.store, "127.0.0.1:3491", "1.0.0", svc)
	if err != nil {
		t.Fatal(err)
	}
	w := f.browser("GET", "/help", "", f.cookie)
	for _, text := range []string{`id="setup-checklist"`, "Configured · test reachability", "Configured · test delivery", "awareness.example.invalid"} {
		if !strings.Contains(w.Body.String(), text) {
			t.Fatalf("missing setup guidance: %s", text)
		}
	}
	for _, text := range []string{"PRIVATE_", "private-recipient@example.invalid", "smtp.example.invalid"} {
		if strings.Contains(w.Body.String(), text) {
			t.Fatal("help exposed private details", text)
		}
	}
	if list, err := svc.Summaries(); err != nil || len(list) != 0 {
		t.Fatal("help created a campaign")
	}
	for _, article := range helpArticles() {
		if article.URL == "" || strings.Contains(article.URL, "#") {
			continue
		}
		if w := f.browser("GET", article.URL, "", f.cookie); w.Code != 200 && w.Code != 303 {
			t.Fatalf("manual action has no usable route: %s (%d)", article.URL, w.Code)
		}
	}
	if f.browser("GET", "/dashboard", "", f.cookie).Code != 200 {
		t.Fatal("help disrupted login")
	}
}

func TestHelpDoesNotTreatLocalHTTPSAsPubliclyReachable(t *testing.T) {
	f := setup(t)
	for _, origin := range []string{"http://127.0.0.1:3492", "https://localhost", "https://127.0.0.1", "https://192.168.1.2"} {
		svc, err := campaigns.New(f.store.Database(), origin)
		if err != nil {
			t.Fatal(err)
		}
		f.handler, err = New(f.credential, f.store, "127.0.0.1:3491", "1.0.0", svc)
		if err != nil {
			t.Fatal(err)
		}
		w := f.browser("GET", "/help", "", f.cookie)
		if !strings.Contains(w.Body.String(), "Local preview only") {
			t.Fatal("local address claimed public readiness", origin)
		}
	}
}
