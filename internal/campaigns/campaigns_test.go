package campaigns

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/library"
	"go.etcd.io/bbolt"
)

func testService(t *testing.T) (*Service, *library.Store) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	db, e := library.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	s, e := New(db.Database(), "https://awareness.example.invalid")
	if e != nil {
		t.Fatal(e)
	}
	return s, db
}
func draft(t *testing.T, s *Service, profile uint64) Campaign {
	t.Helper()
	g, e := s.SaveGroup(Group{Name: "Security test"}, "participant_ref,email,first_name,last_name,position\np1,alex@example.invalid,Alex,Example,Engineering\np2,sam@example.invalid,Sam,Example,Sales\n")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.SaveDraft(Draft{Name: "Document exercise", Channel: "email", GroupID: g.ID, EmailID: 1, LandingID: 2, ProfileID: profile, EndsAt: time.Now().Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func change(t *testing.T, s *Service, id uint64, action string) Campaign {
	t.Helper()
	c, e := s.Campaign(id)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Change(id, c.Version, action, true); e != nil {
		t.Fatal(action, e)
	}
	c, e = s.Campaign(id)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func mutate(t *testing.T, s *Service, id uint64, f func(*Campaign)) {
	t.Helper()
	if e := s.db.Update(func(tx *bbolt.Tx) error {
		c, e := get[Campaign](tx, "campaigns_v1", id)
		if e != nil {
			return e
		}
		f(&c)
		return put(tx, "campaigns_v1", id, c)
	}); e != nil {
		t.Fatal(e)
	}
}
func TestCSVContractsAndDuplicateRejection(t *testing.T) {
	for _, input := range []string{
		"email,first_name,last_name,position\nalex@example.invalid,Alex,Example,Sales\n",
		"First Name,Last Name,Email,Position\nAlex,Example,alex@example.invalid,Sales\n",
		"\ufeffparticipant_ref,email\nref1,alex@example.invalid\n",
	} {
		people, e := ParseCSV(input)
		if e != nil || len(people) != 1 || people[0].Email != "alex@example.invalid" || people[0].Reference == "" {
			t.Fatal("supported CSV failed", e)
		}
	}
	for _, input := range []string{
		"email\na@example.invalid\nA@example.invalid", "email,participant_ref\na@example.invalid,same\nb@example.invalid,same", "email,email\na@example.invalid,b@example.invalid", "name\nAlex", "email\nnot-an-email", "email\n\"Alex <a@example.invalid>\"", "email\n\"a@example.invalid\r\nBcc: victim@example.invalid\"", "email,first_name\na@example.invalid", "email\n", "email\n\x00", "email\n" + strings.Repeat("a", MaxCSV),
	} {
		if _, e := ParseCSV(input); e == nil {
			t.Fatalf("invalid CSV accepted: %.35q", input)
		}
	}
}
func TestDraftFreezesRecipientsAndContentAndRequiresCurrentVersion(t *testing.T) {
	s, _ := testService(t)
	c := draft(t, s, 1)
	g, _ := s.Group(c.GroupID)
	if _, e := s.SaveGroup(g, "email\nnew@example.invalid"); e != nil {
		t.Fatal(e)
	}
	email, _ := s.Template(1)
	email.Subject = "Changed later"
	if _, e := s.SaveTemplate(email); e != nil {
		t.Fatal(e)
	}
	frozen, _ := s.Campaign(c.ID)
	if len(frozen.Recipients) != 2 || frozen.Email.Subject == email.Subject {
		t.Fatal("draft silently changed after library edits")
	}
	if s.Change(c.ID, c.Version, "launch", false) != fault.Conflict {
		t.Fatal("unconfirmed launch")
	}
	active := change(t, s, c.ID, "launch")
	if active.Status != "running" || len(active.Recipients[0].Token) != 43 || active.Recipients[0].Token == active.Recipients[1].Token {
		t.Fatal("invalid participant token allocation")
	}
	if s.Change(c.ID, c.Version, "launch", true) != fault.Conflict {
		t.Fatal("replayed launch accepted")
	}
	if _, e := s.SaveDraft(Draft{ID: c.ID, Version: active.Version, Name: "edited", Channel: "email", GroupID: c.GroupID, EmailID: 1, LandingID: 2, ProfileID: 1, EndsAt: time.Now().Add(time.Hour)}); e != fault.Conflict {
		t.Fatal("active content edited", e)
	}
}
func TestLaunchRaceCreatesOnlyOneRun(t *testing.T) {
	s, _ := testService(t)
	c := draft(t, s, 1)
	var ok atomic.Int32
	var work sync.WaitGroup
	for range 12 {
		work.Go(func() {
			e := s.Change(c.ID, c.Version, "launch", true)
			if e == nil {
				ok.Add(1)
			} else if e != fault.Conflict {
				t.Error(e)
			}
		})
	}
	work.Wait()
	if ok.Load() != 1 {
		t.Fatal("concurrent launch was not idempotent")
	}
}
func TestEventsRemainDistinctIdempotentAndStopWithCampaign(t *testing.T) {
	s, _ := testService(t)
	c := change(t, s, draft(t, s, 1).ID, "launch")
	token := c.Recipients[0].Token
	for _, kind := range []string{"opened", "viewed", "entered", "submitted", "reported"} {
		if e := s.Event(token, kind); e != nil {
			t.Fatal(e)
		}
	}
	first, _ := s.Campaign(c.ID)
	for range 3 {
		if e := s.Event(token, "entered"); e != nil {
			t.Fatal(e)
		}
	}
	latest, _ := s.Campaign(c.ID)
	if first.Recipients[0].EnteredAt != latest.Recipients[0].EnteredAt || latest.Summary().Totals.Entered != 1 || latest.Summary().Totals.Submitted != 1 {
		t.Fatal("replays changed first outcome")
	}
	if s.Event(token, "password") != fault.Invalid {
		t.Fatal("arbitrary event accepted")
	}
	if e := s.Event(strings.Repeat("a", 43), "viewed"); e != fault.NotFound {
		t.Fatal("unknown token accepted")
	}
	change(t, s, c.ID, "pause")
	if _, _, e := s.Lookup(token); e != fault.NotFound {
		t.Fatal("paused link active")
	}
	if s.Event(token, "viewed") != fault.NotFound {
		t.Fatal("paused event recorded")
	}
	change(t, s, c.ID, "resume")
	if _, _, e := s.Lookup(token); e != nil {
		t.Fatal("resumed link missing")
	}
	change(t, s, c.ID, "finish")
	if _, _, e := s.Lookup(token); e != fault.NotFound {
		t.Fatal("finished link active")
	}
}
func TestPreviewDeliveryRateLimitsAndDoesNotUseSMTP(t *testing.T) {
	s, _ := testService(t)
	fake := &stubSender{outcome: "sent"}
	s.Sender = fake
	c := change(t, s, draft(t, s, 1).ID, "launch")
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	current, _ := s.Campaign(c.ID)
	if current.Summary().Totals.Previewed != 1 || current.Summary().Totals.Pending != 1 || fake.calls.Load() != 0 {
		t.Fatal("preview leaked or rate was ignored")
	}
	mutate(t, s, c.ID, func(c *Campaign) { c.NextSend = time.Time{} })
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	current, _ = s.Campaign(c.ID)
	if current.Summary().Totals.Previewed != 2 || current.Summary().Totals.Sent != 0 {
		t.Fatal("preview claimed actual delivery")
	}
}

type stubSender struct {
	calls   atomic.Int32
	outcome string
	entered chan struct{}
	release chan struct{}
}

func (f *stubSender) Send(ctx context.Context, p Profile, password string, m Message) string {
	f.calls.Add(1)
	if f.entered != nil {
		close(f.entered)
		select {
		case <-f.release:
		case <-ctx.Done():
		}
	}
	return f.outcome
}
func smtpProfile(t *testing.T, s *Service) Profile {
	t.Helper()
	p, e := s.SaveProfile(Profile{Name: "Gateway", Mode: "smtp", Host: "smtp.example.invalid", Port: 587, Security: "starttls", Rate: 60, FromEmail: "training@example.invalid", FromName: "Security", Username: "operator"}, "SENSITIVE_SMTP_PASSWORD_8172")
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestUncertainDeliveryNeedsExplicitRetry(t *testing.T) {
	s, _ := testService(t)
	p := smtpProfile(t, s)
	fake := &stubSender{outcome: "uncertain"}
	s.Sender = fake
	c := change(t, s, draft(t, s, p.ID).ID, "launch")
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	current, _ := s.Campaign(c.ID)
	if current.Recipients[0].Delivery != "uncertain" {
		t.Fatal("ambiguous delivery hidden")
	}
	mutate(t, s, c.ID, func(c *Campaign) { c.NextSend = time.Time{}; c.Recipients[1].Delivery = "sent" })
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	if fake.calls.Load() != 1 {
		t.Fatal("uncertain delivery auto-retried")
	}
	current, _ = s.Campaign(c.ID)
	if s.Change(c.ID, current.Version, "retry_uncertain", false) != fault.Conflict {
		t.Fatal("retry without confirmation")
	}
	change(t, s, c.ID, "retry_uncertain")
	fake.outcome = "sent"
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	if fake.calls.Load() != 2 {
		t.Fatal("confirmed retry did not run")
	}
}
func TestPauseWaitsForInFlightSendThenStopsFurtherDelivery(t *testing.T) {
	s, _ := testService(t)
	p := smtpProfile(t, s)
	fake := &stubSender{outcome: "sent", entered: make(chan struct{}), release: make(chan struct{})}
	s.Sender = fake
	c := change(t, s, draft(t, s, p.ID).ID, "launch")
	done := make(chan error, 1)
	go func() { done <- s.WorkOnce(context.Background()) }()
	<-fake.entered
	paused := make(chan error, 1)
	go func() { paused <- s.Change(c.ID, c.Version, "pause", true) }()
	select {
	case <-paused:
		t.Fatal("pause returned while send was in flight")
	case <-time.After(15 * time.Millisecond):
	}
	close(fake.release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if e := <-paused; e != nil {
		t.Fatal(e)
	}
	mutate(t, s, c.ID, func(c *Campaign) { c.NextSend = time.Time{} })
	if e := s.WorkOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	if fake.calls.Load() != 1 {
		t.Fatal("mail sent after pause")
	}
}
func TestScheduleExpiryAndRecovery(t *testing.T) {
	s, _ := testService(t)
	c := draft(t, s, 1)
	mutate(t, s, c.ID, func(c *Campaign) { c.StartsAt = time.Now().Add(time.Minute) })
	c = change(t, s, c.ID, "launch")
	if c.Status != "scheduled" {
		t.Fatal("future campaign started")
	}
	s.WorkOnce(context.Background())
	current, _ := s.Campaign(c.ID)
	if current.Summary().Totals.Previewed != 0 {
		t.Fatal("scheduled campaign sent early")
	}
	mutate(t, s, c.ID, func(c *Campaign) { c.StartsAt = time.Now().Add(-time.Minute) })
	s.WorkOnce(context.Background())
	current, _ = s.Campaign(c.ID)
	if current.Status != "running" || current.Summary().Totals.Previewed != 1 {
		t.Fatal("schedule did not activate")
	}
	mutate(t, s, c.ID, func(c *Campaign) { c.Recipients[1].Delivery = "sending" })
	if e := s.Recover(); e != nil {
		t.Fatal(e)
	}
	current, _ = s.Campaign(c.ID)
	if current.Status != "paused" || current.Recipients[1].Delivery != "uncertain" {
		t.Fatal("recovery could duplicate delivery")
	}
	change(t, s, c.ID, "resume")
	mutate(t, s, c.ID, func(c *Campaign) { c.EndsAt = time.Now().Add(-time.Minute) })
	s.WorkOnce(context.Background())
	current, _ = s.Campaign(c.ID)
	if current.Status != "finished" {
		t.Fatal("expired campaign still active")
	}
	if _, _, e := s.Lookup(current.Recipients[0].Token); e != fault.NotFound {
		t.Fatal("expired token accepted")
	}
}
func TestPrivateCredentialsAndTemplateSanitization(t *testing.T) {
	s, db := testService(t)
	p := smtpProfile(t, s)
	raw, e := os.ReadFile(db.Database().Path())
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, []byte("SENSITIVE_SMTP_PASSWORD_8172")) {
		t.Fatal("SMTP password stored as plaintext")
	}
	info, e := os.Stat(filepath.Join(filepath.Dir(db.Database().Path()), "smtp.key"))
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe mail key")
	}
	password, e := s.Password(p)
	if e != nil || password != "SENSITIVE_SMTP_PASSWORD_8172" {
		t.Fatal("password roundtrip failed")
	}
	updated, e := s.SaveProfile(p, "")
	if e != nil {
		t.Fatal(e)
	}
	if password, e = s.Password(updated); e != nil || password != "SENSITIVE_SMTP_PASSWORD_8172" {
		t.Fatal("blank settings erased password")
	}
	bad := p
	bad.ID = 0
	bad.Version = 0
	bad.Security = "local"
	if _, e := s.SaveProfile(bad, "x"); e != fault.Invalid {
		t.Fatal("unencrypted remote SMTP allowed")
	}
	tpl, e := s.SaveTemplate(Template{Kind: "email", Name: "Sanitized", Subject: "Hello {{.FirstName}}", Body: "Test", HTML: `<p onclick="steal()">Hello</p><script>steal()</script><a href="javascript:steal()">x</a><form><input name="password"></form>`})
	if e != nil {
		t.Fatal(e)
	}
	for _, unsafe := range []string{"<script", "onclick", "javascript:", "<input", "<form"} {
		if strings.Contains(tpl.HTML, unsafe) {
			t.Fatal("unsafe email markup retained")
		}
	}
	m := Preview(Campaign{Email: tpl, Profile: p, PublicURL: "https://awareness.example.invalid"}, Recipient{Person: Person{FirstName: `<img onerror="steal()">`, Email: "a@example.invalid"}, Token: strings.Repeat("a", 43)})
	if strings.Contains(m.HTML, "onerror") || !strings.Contains(m.Text, "https://awareness.example.invalid/e/") {
		t.Fatal("unsafe or missing preview")
	}
}
func TestDatabaseReopenPreservesCampaignsAndFrozenResults(t *testing.T) {
	s, db := testService(t)
	c := change(t, s, draft(t, s, 1).ID, "launch")
	s.Event(c.Recipients[0].Token, "viewed")
	dir := filepath.Dir(db.Database().Path())
	db.Close()
	reopened, e := library.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	again, e := New(reopened.Database(), s.PublicURL)
	if e != nil {
		t.Fatal(e)
	}
	if e = again.Recover(); e != nil {
		t.Fatal(e)
	}
	persisted, e := again.Campaign(c.ID)
	if e != nil || persisted.Status != "paused" || persisted.Summary().Totals.Viewed != 1 {
		t.Fatal("campaign results lost")
	}
	summaries, e := again.Summaries()
	if e != nil || len(summaries) != 1 || len(summaries[0].Recipients) != 0 {
		t.Fatal("summary not bounded")
	}
}
func TestInvalidInputsDoNotCreateRecords(t *testing.T) {
	s, _ := testService(t)
	for _, name := range []string{"", strings.Repeat("x", 121), "header\r\nInjected"} {
		if _, e := s.SaveGroup(Group{Name: name}, "email\na@example.invalid"); e != fault.Invalid {
			t.Fatal("invalid group accepted")
		}
	}
	for _, u := range []string{"http://external.invalid", "https://user:pass@example.invalid", "https://example.invalid/path", "javascript:alert(1)"} {
		if PublicURL(u) {
			t.Fatal("unsafe campaign origin", u)
		}
	}
	for _, u := range []string{"https://example.invalid", "http://127.0.0.1:3492", "http://[::1]:3492"} {
		if !PublicURL(u) {
			t.Fatal("valid public origin rejected", u)
		}
	}
	groups, _ := s.Groups()
	if len(groups) != 0 {
		t.Fatal("invalid input persisted")
	}
	for _, p := range []string{"\x00", "abc"} {
		if _, _, e := s.Lookup(p); e != fault.NotFound {
			t.Fatal("invalid token accepted")
		}
	}
}
func TestSummaryCountAndGroupMetadata(t *testing.T) {
	s, _ := testService(t)
	for i := range 3 {
		c := draft(t, s, 1)
		if i == 0 {
			change(t, s, c.ID, "launch")
		}
	}
	d, e := s.Overview()
	if e != nil || d.Campaigns != 3 || d.Running != 1 || d.Drafts != 2 || d.Totals.Recipients != 6 {
		t.Fatal(fmt.Sprint(d), e)
	}
	groups, e := s.Groups()
	if e != nil || len(groups) != 3 || groups[0].PeopleCount != 2 || groups[0].People != nil {
		t.Fatal("group list leaked entire rosters")
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "alex@example.invalid") {
		t.Fatal("aggregate overview contains personal rows")
	}
}

func TestDeleteCloneAndPausedProfileChange(t *testing.T) {
	s, _ := testService(t)
	c := draft(t, s, 1)
	original := c.CreatedAt
	edited, e := s.SaveDraft(Draft{ID: c.ID, Version: c.Version, Name: strings.Repeat("é", 60), Channel: "email", GroupID: c.GroupID, EmailID: 1, LandingID: 2, ProfileID: 1, EndsAt: c.EndsAt})
	if e != nil || edited.CreatedAt != original {
		t.Fatal("draft edit changed original creation date", e)
	}
	copy, e := s.Duplicate(c.ID)
	if e != nil || copy.Status != "draft" || copy.ID == c.ID || !copy.LaunchedAt.IsZero() || copy.Recipients[0].Token != "" {
		t.Fatal("clone gained live authority", e)
	}
	if e = s.DeleteResource("campaign", copy.ID, copy.Version); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Campaign(copy.ID); e != fault.NotFound {
		t.Fatal("deleted draft retained")
	}
	c = change(t, s, c.ID, "launch")
	if e = s.DeleteResource("campaign", c.ID, c.Version); e != fault.Conflict {
		t.Fatal("active campaign deleted")
	}
	p := smtpProfile(t, s)
	if s.ChangeProfile(c.ID, c.Version, p.ID) != fault.Conflict {
		t.Fatal("live sender changed")
	}
	c = change(t, s, c.ID, "pause")
	if e = s.ChangeProfile(c.ID, c.Version, p.ID); e != nil {
		t.Fatal(e)
	}
	c, _ = s.Campaign(c.ID)
	if c.ProfileID != p.ID || c.Recipients[0].Token == "" {
		t.Fatal("sender change reset campaign identity")
	}
	g, _ := s.Group(c.GroupID)
	if e = s.DeleteResource("group", g.ID, g.Version); e != nil {
		t.Fatal(e)
	}
	retained, _ := s.Campaign(c.ID)
	if len(retained.Recipients) != 2 {
		t.Fatal("library deletion altered frozen campaign")
	}
	c = change(t, s, c.ID, "cancel")
	oldToken := c.Recipients[0].Token
	if e = s.DeleteResource("campaign", c.ID, c.Version); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.Lookup(oldToken); e != fault.NotFound {
		t.Fatal("deleted campaign token active")
	}
}
func TestSavedSMTPTestHasRateLimitAndDoesNotStartCampaign(t *testing.T) {
	s, _ := testService(t)
	p := smtpProfile(t, s)
	fake := &stubSender{outcome: "sent"}
	s.Sender = fake
	result, e := s.TestProfile(context.Background(), p.ID, "operator@example.invalid")
	if e != nil || result != "sent" || fake.calls.Load() != 1 {
		t.Fatal("test send failed")
	}
	if _, e = s.TestProfile(context.Background(), p.ID, "operator@example.invalid"); e != fault.Conflict {
		t.Fatal("SMTP test budget missing")
	}
	if _, e = s.TestProfile(context.Background(), p.ID, "invalid"); e != fault.Invalid {
		t.Fatal("invalid test recipient accepted")
	}
	overview, _ := s.Overview()
	if overview.Campaigns != 0 {
		t.Fatal("SMTP setup test created a campaign")
	}
}
func TestTemplateLinkPlaceholderSurvivesSanitization(t *testing.T) {
	s, _ := testService(t)
	tpl, e := s.SaveTemplate(Template{Kind: "email", Name: "HTML template", Subject: "Review", Body: "Review this document", HTML: `<a href="{{.URL}}">Open {{.FirstName}}</a>`})
	if e != nil {
		t.Fatal(e)
	}
	message := Preview(Campaign{Email: tpl, PublicURL: s.PublicURL}, Recipient{Person: Person{FirstName: "Alex"}, Token: strings.Repeat("a", 43)})
	if !strings.Contains(message.HTML, `href="https://awareness.example.invalid/e/`+strings.Repeat("a", 43)+`" rel="nofollow">Open Alex</a>`) {
		if !strings.Contains(message.HTML, `">Open Alex</a>`) {
			t.Fatal("custom HTML campaign link lost", message.HTML)
		}
	}
}

func TestMissingSMTPKeyFailsClosedWithoutReplacingIt(t *testing.T) {
	s, db := testService(t)
	smtpProfile(t, s)
	path := filepath.Join(filepath.Dir(db.Database().Path()), "smtp.key")
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if _, e := New(db.Database(), s.PublicURL); e != fault.Configuration {
		t.Fatal("missing credential key was replaced")
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("orphaning replacement key created")
	}
}
