package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/csv"
	"fmt"
	"html/template"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/black-sight/lure/internal/campaigns"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/httpinput"
	"github.com/black-sight/lure/internal/qr"
)

type recipientRow struct {
	campaigns.Recipient
	Index int
}
type campaignPage struct {
	Campaign                     campaigns.Campaign
	Summary                      campaigns.Summary
	Campaigns                    []campaigns.Summary
	Groups                       []campaigns.Group
	Templates                    []campaigns.Template
	Profiles                     []campaigns.Profile
	Group                        campaigns.Group
	Template                     campaigns.Template
	Profile                      campaigns.Profile
	Kind, CSV, PublicURL         string
	Rows                         []recipientRow
	Page, NextPage, PreviousPage int
	Message                      campaigns.Message
	MessageHTML                  template.HTML
}

func (s *Server) campaignRoutes(private func(string, http.HandlerFunc)) {
	private("GET /campaigns", s.campaignList)
	private("POST /migration", s.migrationDownload)
	private("GET /campaigns/new", s.campaignEditor)
	private("POST /campaigns", s.saveCampaign)
	private("GET /campaigns/{id}", s.campaignDetail)
	private("GET /campaigns/{id}/page/{page}", s.campaignDetail)
	private("GET /campaigns/{id}/activity/{page}", s.campaignActivity)
	private("GET /campaigns/{id}/edit", s.campaignEditor)
	private("POST /campaigns/{id}/edit", s.saveCampaign)
	private("POST /campaigns/{id}/actions", s.campaignAction)
	private("GET /campaigns/{id}/message/{index}", s.campaignMessage)
	private("GET /campaigns/{id}/qr/{index}", s.campaignQR)
	private("GET /groups", s.groups)
	private("GET /groups/new", s.groupEditor)
	private("GET /groups/{id}/edit", s.groupEditor)
	private("POST /groups", s.saveGroup)
	private("POST /groups/{id}/edit", s.saveGroup)
	for _, path := range []string{"/email-templates", "/landing-pages"} {
		private("GET "+path, s.templatesList)
		private("GET "+path+"/new", s.templateEditor)
		private("GET "+path+"/{id}/edit", s.templateEditor)
		private("GET "+path+"/{id}/preview", s.templatePreview)
		private("POST "+path, s.saveTemplate)
		private("POST "+path+"/{id}/edit", s.saveTemplate)
	}
	private("GET /sending-profiles", s.profiles)
	private("GET /sending-profiles/new", s.profileEditor)
	private("GET /sending-profiles/{id}/edit", s.profileEditor)
	private("POST /sending-profiles", s.saveProfile)
	private("POST /sending-profiles/{id}/edit", s.saveProfile)
	private("GET /mailbox", s.mailbox)
	private("POST /sending-profiles/{id}/test", s.testProfile)
	private("POST /campaigns/{id}/profile", s.changeCampaignProfile)
	private("POST /resources/{kind}/{id}/delete", s.deleteResource)
}
func (s *Server) campaignRender(w http.ResponseWriter, r *http.Request, name, title, active string, data campaignPage) {
	data.PublicURL = s.campaigns.PublicURL
	s.render(w, r, name, page{Title: title, Active: active, CampaignData: data}, 200)
}
func (s *Server) editError(w http.ResponseWriter, r *http.Request, message, returnTo string) {
	s.render(w, r, "campaign-error.html", page{Title: "Review your changes", Error: message, CampaignData: campaignPage{Kind: returnTo}}, 400)
}
func recordID(r *http.Request) (uint64, error) {
	if r.PathValue("id") == "" {
		return 0, nil
	}
	return parseID(r.PathValue("id"))
}
func number(value string) uint64 { n, _ := strconv.ParseUint(value, 10, 64); return n }
func (s *Server) campaignForm(w http.ResponseWriter, r *http.Request, fields ...string) (url.Values, bool) {
	f, e := httpinput.FormLimit(w, r, 96<<10, append(fields, "csrf", "version")...)
	if e != nil {
		failure(w, e)
		return nil, false
	}
	if !s.validCSRF(r, f.Get("csrf")) {
		failure(w, fault.Forbidden)
		return nil, false
	}
	return f, true
}
func (s *Server) validCSRF(r *http.Request, token string) bool {
	return s.credential.ValidFormToken(token, time.Now()) && subtle.ConstantTimeCompare([]byte(token), []byte(s.sessions.GetString(r.Context(), "csrf"))) == 1
}
func (s *Server) campaignList(w http.ResponseWriter, r *http.Request) {
	cs, e := s.campaigns.Summaries()
	if e != nil {
		failure(w, e)
		return
	}
	data := campaignPage{}
	for _, c := range cs {
		v := c
		v.Recipients = nil
		data.Campaigns = append(data.Campaigns, v)
	}
	s.campaignRender(w, r, "campaigns.html", "Campaigns", "campaigns", data)
}
func (s *Server) campaignEditor(w http.ResponseWriter, r *http.Request) {
	data := campaignPage{Campaign: campaigns.Campaign{Channel: "email", EndsAt: time.Now().UTC().Add(7 * 24 * time.Hour)}}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if id != 0 {
		data.Campaign, e = s.campaigns.Campaign(id)
		if e != nil {
			failure(w, e)
			return
		}
		if !data.Campaign.Editable() {
			failure(w, fault.Conflict)
			return
		}
	}
	data.Groups, e = s.campaigns.Groups()
	if e != nil {
		failure(w, e)
		return
	}
	data.Templates, e = s.campaigns.Templates()
	if e != nil {
		failure(w, e)
		return
	}
	data.Profiles, e = s.campaigns.Profiles()
	if e != nil {
		failure(w, e)
		return
	}
	s.campaignRender(w, r, "campaign-form.html", "Create campaign", "campaigns", data)
}
func (s *Server) saveCampaign(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "name", "channel", "group_id", "email_id", "landing_id", "profile_id", "starts_at", "ends_at")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	starts := time.Time{}
	if f.Get("starts_at") != "" {
		starts, e = time.Parse("2006-01-02T15:04", f.Get("starts_at"))
		if e != nil {
			s.editError(w, r, "Choose a valid start time.", "/campaigns/new")
			return
		}
	}
	ends, e := time.Parse("2006-01-02T15:04", f.Get("ends_at"))
	if e != nil {
		s.editError(w, r, "Choose a valid end time.", "/campaigns/new")
		return
	}
	c, e := s.campaigns.SaveDraft(campaigns.Draft{ID: id, Version: number(f.Get("version")), Name: f.Get("name"), Channel: f.Get("channel"), GroupID: number(f.Get("group_id")), EmailID: number(f.Get("email_id")), LandingID: number(f.Get("landing_id")), ProfileID: number(f.Get("profile_id")), StartsAt: starts, EndsAt: ends})
	if e != nil {
		s.editError(w, r, "The draft could not be saved. Check the selected group, templates, sending profile and campaign dates. Reload an existing draft if it changed in another tab.", "/campaigns")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d", c.ID), 303)
}
func (s *Server) campaignData(r *http.Request) (campaignPage, error) {
	id, e := recordID(r)
	if e != nil {
		return campaignPage{}, e
	}
	c, e := s.campaigns.Campaign(id)
	if e != nil {
		return campaignPage{}, e
	}
	pageIndex := 0
	if value := r.PathValue("page"); value != "" {
		pageIndex, e = strconv.Atoi(value)
		if e != nil || pageIndex < 0 || pageIndex > 100 {
			return campaignPage{}, fault.NotFound
		}
	}
	start := pageIndex * 100
	if start > len(c.Recipients) {
		return campaignPage{}, fault.NotFound
	}
	data := campaignPage{Campaign: c, Summary: c.Summary(), Page: pageIndex, PreviousPage: pageIndex - 1}
	for i := start; i < min(start+100, len(c.Recipients)); i++ {
		data.Rows = append(data.Rows, recipientRow{Recipient: c.Recipients[i], Index: i})
	}
	if start+100 < len(c.Recipients) {
		data.NextPage = pageIndex + 1
	}
	data.Profiles, e = s.campaigns.Profiles()
	if e != nil {
		return campaignPage{}, e
	}
	return data, nil
}
func (s *Server) campaignDetail(w http.ResponseWriter, r *http.Request) {
	data, e := s.campaignData(r)
	if e != nil {
		failure(w, e)
		return
	}
	s.campaignRender(w, r, "campaign-detail.html", data.Campaign.Name, "campaigns", data)
}
func (s *Server) campaignActivity(w http.ResponseWriter, r *http.Request) {
	data, e := s.campaignData(r)
	if e != nil {
		failure(w, e)
		return
	}
	w.Header().Set("X-Campaign-Version", strconv.FormatUint(data.Campaign.Version, 10))
	w.Header().Set("X-Campaign-Status", data.Campaign.Status)
	s.campaignRender(w, r, "campaign-results", data.Campaign.Name, "campaigns", data)
}
func (s *Server) campaignAction(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "action", "confirmed")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if f.Get("action") == "duplicate" {
		copy, err := s.campaigns.Duplicate(id)
		if err != nil {
			failure(w, err)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/campaigns/%d", copy.ID), 303)
		return
	}
	if e = s.campaigns.Change(id, number(f.Get("version")), f.Get("action"), f.Get("confirmed") == "yes"); e != nil {
		s.editError(w, r, "The campaign changed, expired, or still needs confirmation. Review its current status before trying again.", fmt.Sprintf("/campaigns/%d", id))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d", id), 303)
}
func (s *Server) campaignRecipient(r *http.Request) (campaigns.Campaign, campaigns.Recipient, error) {
	id, e := recordID(r)
	if e != nil {
		return campaigns.Campaign{}, campaigns.Recipient{}, e
	}
	c, e := s.campaigns.Campaign(id)
	if e != nil {
		return c, campaigns.Recipient{}, e
	}
	i, e := strconv.Atoi(r.PathValue("index"))
	if e != nil || i < 0 || i >= len(c.Recipients) {
		return c, campaigns.Recipient{}, fault.NotFound
	}
	return c, c.Recipients[i], nil
}
func (s *Server) campaignMessage(w http.ResponseWriter, r *http.Request) {
	c, p, e := s.campaignRecipient(r)
	if e != nil {
		failure(w, e)
		return
	}
	if p.Token == "" {
		p.Token = "preview"
	}
	m := campaigns.Preview(c, p)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'none'; base-uri 'none'; frame-ancestors 'self'; form-action 'none'")
	s.campaignRender(w, r, "message.html", "Email preview", "campaigns", campaignPage{Message: m, MessageHTML: template.HTML(campaigns.SanitizeHTML(m.HTML))})
}
func (s *Server) campaignQR(w http.ResponseWriter, r *http.Request) {
	c, p, e := s.campaignRecipient(r)
	if e != nil {
		failure(w, e)
		return
	}
	if !c.Active() || p.Token == "" {
		failure(w, fault.Conflict)
		return
	}
	data, e := qr.Render(campaigns.Link(c, p), "png")
	if e != nil {
		failure(w, e)
		return
	}
	sendImage(w, data, "png")
}
func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	g, e := s.campaigns.Groups()
	if e != nil {
		failure(w, e)
		return
	}
	s.campaignRender(w, r, "groups.html", "Recipient groups", "groups", campaignPage{Groups: g})
}
func (s *Server) groupEditor(w http.ResponseWriter, r *http.Request) {
	data := campaignPage{CSV: "email,first_name,last_name,position\n"}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if id != 0 {
		data.Group, e = s.campaigns.Group(id)
		if e != nil {
			failure(w, e)
			return
		}
		var b bytes.Buffer
		csvWriter := csv.NewWriter(&b)
		_ = csvWriter.Write([]string{"participant_ref", "email", "first_name", "last_name", "position"})
		for _, p := range data.Group.People {
			_ = csvWriter.Write([]string{p.Reference, p.Email, p.FirstName, p.LastName, p.Position})
		}
		csvWriter.Flush()
		data.CSV = b.String()
	}
	s.campaignRender(w, r, "group-form.html", "Recipient group", "groups", data)
}
func csvForm(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	media, params, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil {
		return nil, fault.Invalid
	}
	if media == "application/x-www-form-urlencoded" {
		return httpinput.FormLimit(w, r, 3<<20, "csrf", "version", "name", "csv", "csv_file")
	}
	if media != "multipart/form-data" || r.URL.RawQuery != "" {
		return nil, fault.Invalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	defer r.Body.Close()
	reader := multipart.NewReader(r.Body, params["boundary"])
	f := url.Values{}
	for {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, fault.Invalid
		}
		name := part.FormName()
		if !slices.Contains([]string{"csrf", "version", "name", "csv", "csv_file"}, name) || f.Has(name) || (part.FileName() != "" && name != "csv_file") {
			part.Close()
			return nil, fault.Invalid
		}
		limit := int64(campaigns.MaxCSV)
		if name != "csv" && name != "csv_file" {
			limit = 512
		}
		data, e := io.ReadAll(io.LimitReader(part, limit+1))
		part.Close()
		if e != nil || int64(len(data)) > limit || !utf8.Valid(data) {
			return nil, fault.Invalid
		}
		f.Set(name, string(data))
	}
	return f, nil
}
func (s *Server) saveGroup(w http.ResponseWriter, r *http.Request) {
	f, e := csvForm(w, r)
	if e != nil {
		failure(w, e)
		return
	}
	if !s.validCSRF(r, f.Get("csrf")) {
		failure(w, fault.Forbidden)
		return
	}
	input := f.Get("csv")
	if f.Get("csv_file") != "" {
		input = f.Get("csv_file")
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	_, e = s.campaigns.SaveGroup(campaigns.Group{ID: id, Version: number(f.Get("version")), Name: f.Get("name")}, input)
	if e != nil {
		s.editError(w, r, "The group could not be saved. Use a CSV with an email column and optional first_name, last_name, position and participant_ref columns. Emails and references must be unique; the limit is 10,000 recipients and 2 MB.", "/groups")
		return
	}
	http.Redirect(w, r, "/groups", 303)
}
func templateKind(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, "/landing-pages") {
		return "landing"
	}
	return "email"
}
func templatePath(kind string) string {
	if kind == "landing" {
		return "/landing-pages"
	}
	return "/email-templates"
}
func (s *Server) templatesList(w http.ResponseWriter, r *http.Request) {
	values, e := s.campaigns.Templates()
	if e != nil {
		failure(w, e)
		return
	}
	kind := templateKind(r)
	data := campaignPage{Kind: kind}
	for _, v := range values {
		if v.Kind == kind {
			data.Templates = append(data.Templates, v)
		}
	}
	s.campaignRender(w, r, "templates.html", "Templates", strings.TrimPrefix(templatePath(kind), "/"), data)
}
func (s *Server) templateEditor(w http.ResponseWriter, r *http.Request) {
	kind := templateKind(r)
	data := campaignPage{Kind: kind, Template: campaigns.Template{Kind: kind, Button: "Continue", Feedback: "This was a security-awareness simulation. Verify the sender and destination before entering information. No entered information was collected."}}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if id != 0 {
		data.Template, e = s.campaigns.Template(id)
		if e != nil || data.Template.Kind != kind {
			failure(w, fault.NotFound)
			return
		}
	}
	s.campaignRender(w, r, "template-form.html", "Edit template", strings.TrimPrefix(templatePath(kind), "/"), data)
}
func (s *Server) saveTemplate(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "name", "subject", "body", "html", "button", "feedback", "prompt")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	kind := templateKind(r)
	_, e = s.campaigns.SaveTemplate(campaigns.Template{ID: id, Version: number(f.Get("version")), Kind: kind, Name: f.Get("name"), Subject: f.Get("subject"), Body: f.Get("body"), HTML: f.Get("html"), Button: f.Get("button"), Feedback: f.Get("feedback"), Prompt: f.Get("prompt") == "yes"})
	if e != nil {
		s.editError(w, r, "The template could not be saved. Check its name, subject or heading, body and feedback text. Reload it if another tab changed it.", templatePath(kind))
		return
	}
	http.Redirect(w, r, templatePath(kind), 303)
}
func (s *Server) templatePreview(w http.ResponseWriter, r *http.Request) {
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	t, e := s.campaigns.Template(id)
	if e != nil || t.Kind != templateKind(r) {
		failure(w, fault.NotFound)
		return
	}
	if t.Kind == "landing" {
		s.render(w, r, "landing-preview.html", page{Title: "Landing page preview", Active: "landing-pages", CampaignData: campaignPage{Template: t}}, 200)
		return
	}
	c := campaigns.Campaign{Email: t, Profile: campaigns.Profile{FromName: "Your team", FromEmail: "awareness@example.invalid"}, PublicURL: s.campaigns.PublicURL}
	m := campaigns.Preview(c, campaigns.Recipient{Person: campaigns.Person{FirstName: "Alex", Email: "alex@example.invalid"}, Token: "preview"})
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'none'; base-uri 'none'; frame-ancestors 'self'; form-action 'none'")
	s.campaignRender(w, r, "message.html", "Email preview", "email-templates", campaignPage{Message: m, MessageHTML: template.HTML(campaigns.SanitizeHTML(m.HTML))})
}
func (s *Server) profiles(w http.ResponseWriter, r *http.Request) {
	v, e := s.campaigns.Profiles()
	if e != nil {
		failure(w, e)
		return
	}
	s.campaignRender(w, r, "profiles.html", "Sending profiles", "sending-profiles", campaignPage{Profiles: v})
}
func (s *Server) profileEditor(w http.ResponseWriter, r *http.Request) {
	p := campaigns.Profile{Mode: "smtp", Port: 587, Security: "starttls", Rate: 30}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if id != 0 {
		p, e = s.campaigns.Profile(id)
		if e != nil {
			failure(w, e)
			return
		}
	}
	s.campaignRender(w, r, "profile-form.html", "Sending profile", "sending-profiles", campaignPage{Profile: p})
}
func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "name", "mode", "host", "port", "security", "username", "password", "from_name", "from_email", "rate")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	port, _ := strconv.Atoi(f.Get("port"))
	rate, _ := strconv.Atoi(f.Get("rate"))
	_, e = s.campaigns.SaveProfile(campaigns.Profile{ID: id, Version: number(f.Get("version")), Name: f.Get("name"), Mode: f.Get("mode"), Host: f.Get("host"), Port: port, Security: f.Get("security"), Username: f.Get("username"), FromName: f.Get("from_name"), FromEmail: f.Get("from_email"), Rate: rate}, f.Get("password"))
	if e != nil {
		s.editError(w, r, "The sending profile could not be saved. Check the sender, SMTP host, port, security and rate (1–120 emails per minute). Plain SMTP is available only for a loopback test server.", "/sending-profiles")
		return
	}
	http.Redirect(w, r, "/sending-profiles", 303)
}
func (s *Server) mailbox(w http.ResponseWriter, r *http.Request) {
	cs, e := s.campaigns.Summaries()
	if e != nil {
		failure(w, e)
		return
	}
	data := campaignPage{}
	for _, c := range cs {
		if c.Profile.Mode == "preview" {
			data.Campaigns = append(data.Campaigns, c)
		}
	}
	s.campaignRender(w, r, "mailbox.html", "Local mailbox", "mailbox", data)
}

func (s *Server) deleteResource(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "confirmed")
	if !ok {
		return
	}
	if f.Get("confirmed") != "yes" {
		failure(w, fault.Forbidden)
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	kind := r.PathValue("kind")
	paths := map[string]string{"group": "/groups", "email": "/email-templates", "landing": "/landing-pages", "profile": "/sending-profiles", "campaign": "/campaigns"}
	returnTo, ok := paths[kind]
	if !ok {
		failure(w, fault.NotFound)
		return
	}
	if e = s.campaigns.DeleteResource(kind, id, number(f.Get("version"))); e != nil {
		s.editError(w, r, "The item changed or the campaign is still active. Review it before deleting.", returnTo)
		return
	}
	http.Redirect(w, r, returnTo, 303)
}
func (s *Server) changeCampaignProfile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "profile_id")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	if e = s.campaigns.ChangeProfile(id, number(f.Get("version")), number(f.Get("profile_id"))); e != nil {
		failure(w, e)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/campaigns/%d", id), 303)
}
func (s *Server) testProfile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.campaignForm(w, r, "to")
	if !ok {
		return
	}
	id, e := recordID(r)
	if e != nil {
		failure(w, e)
		return
	}
	outcome, e := s.campaigns.TestProfile(r.Context(), id, f.Get("to"))
	if e != nil {
		s.editError(w, r, "The test could not be sent. Check the recipient and SMTP settings, or wait a few seconds before retrying.", "/sending-profiles")
		return
	}
	message := "The SMTP server accepted the test email."
	if outcome == "failed" {
		message = "The SMTP connection or authentication failed. Check the sending profile."
	}
	if outcome == "uncertain" {
		message = "Delivery is uncertain. Check the SMTP server or mailbox before trying again."
	}
	s.render(w, r, "profile-test.html", page{Title: "SMTP test", Active: "sending-profiles", CampaignData: campaignPage{Kind: message}}, 200)
}

func (s *Server) migrationDownload(w http.ResponseWriter, r *http.Request) {
	f, ok := s.form(w, r, "confirmed")
	if !ok {
		return
	}
	if f.Get("confirmed") != "true" {
		failure(w, fault.Invalid)
		return
	}
	bytes, err := s.campaigns.Migration()
	if err != nil {
		s.editError(w, r, "The migration snapshot exceeds the supported limits or is unavailable. No records were changed. See Help for migration limits.", "/help#migration")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="lure-cloud-migration.json"`)
	_, _ = w.Write(bytes)
}
