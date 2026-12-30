// Package campaigns implements the local phishing-simulation workflow.
package campaigns

import (
	"encoding/csv"
	"io"
	"net/mail"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/black-sight/lure/internal/fault"
	"github.com/microcosm-cc/bluemonday"
)

const MaxRecipients = 10000
const MaxCSV = 2 << 20

type Person struct{ Reference, Email, FirstName, LastName, Position string }
type Group struct {
	ID, Version uint64
	Name        string
	People      []Person
	PeopleCount int
}
type Template struct {
	ID, Version                                       uint64
	Kind, Name, Subject, Body, HTML, Button, Feedback string
	Prompt                                            bool
}
type Profile struct {
	ID, Version                                               uint64
	Name, Mode, Host, Username, FromName, FromEmail, Security string
	Port, Rate                                                int
	Secret                                                    []byte
}
type Recipient struct {
	Person
	Token, Delivery                                                string
	SentAt, OpenedAt, ViewedAt, EnteredAt, SubmittedAt, ReportedAt time.Time
}
type Campaign struct {
	ID, Version                                       uint64
	Name, Channel, Status, Note, PublicURL            string
	GroupID, EmailID, LandingID, ProfileID            uint64
	GroupName                                         string
	Email, Landing                                    Template
	Profile                                           Profile
	Recipients                                        []Recipient
	CreatedAt, StartsAt, EndsAt, LaunchedAt, NextSend time.Time
}
type Draft struct {
	ID, Version                            uint64
	Name, Channel                          string
	GroupID, EmailID, LandingID, ProfileID uint64
	StartsAt, EndsAt                       time.Time
}
type Totals struct{ Recipients, Pending, Sending, Sent, Previewed, Failed, Uncertain, Opened, Viewed, Entered, Submitted, Reported int }
type Summary struct {
	Campaign
	Totals Totals
}
type Dashboard struct {
	Campaigns, Running, Drafts, Paused int
	Totals                             Totals
	Recent                             []Summary
}

func (p Profile) HasPassword() bool { return len(p.Secret) > 0 }
func (c Campaign) Editable() bool   { return c.Status == "draft" }
func (c Campaign) Active() bool     { return c.Status == "running" && time.Now().Before(c.EndsAt) }
func (c Campaign) Summary() Summary {
	t := Totals{Recipients: len(c.Recipients)}
	for _, r := range c.Recipients {
		switch r.Delivery {
		case "pending":
			t.Pending++
		case "sending":
			t.Sending++
		case "sent":
			t.Sent++
		case "previewed":
			t.Previewed++
		case "failed":
			t.Failed++
		case "uncertain":
			t.Uncertain++
		}
		if !r.OpenedAt.IsZero() {
			t.Opened++
		}
		if !r.ViewedAt.IsZero() {
			t.Viewed++
		}
		if !r.EnteredAt.IsZero() {
			t.Entered++
		}
		if !r.SubmittedAt.IsZero() {
			t.Submitted++
		}
		if !r.ReportedAt.IsZero() {
			t.Reported++
		}
	}
	return Summary{Campaign: c, Totals: t}
}
func clean(s string, max int, multiline bool) bool {
	if len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 32 && !(multiline && (r == '\n' || r == '\r' || r == '\t')) || r == 127 {
			return false
		}
	}
	return true
}
func Address(s string) bool {
	if !clean(s, 254, false) || strings.TrimSpace(s) != s {
		return false
	}
	a, e := mail.ParseAddress(s)
	return e == nil && a.Address == s && a.Name == "" && strings.Contains(s, "@")
}
func PublicURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip, e := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && (u.Hostname() == "localhost" || (e == nil && ip.IsLoopback()))
}
func ParseCSV(input string) ([]Person, error) {
	if len(input) > MaxCSV || !utf8.ValidString(input) || strings.ContainsRune(input, 0) {
		return nil, fault.Invalid
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(input, "\ufeff")))
	r.FieldsPerRecord = -1
	columns, e := r.Read()
	if e != nil || len(columns) > 5 {
		return nil, fault.Invalid
	}
	indexes := map[string]int{}
	for i, column := range columns {
		column = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(column), " ", "_"), "-", "_"))
		switch column {
		case "firstname":
			column = "first_name"
		case "lastname":
			column = "last_name"
		}
		switch column {
		case "participant_ref", "email", "first_name", "last_name", "position":
		default:
			return nil, fault.Invalid
		}
		if _, ok := indexes[column]; ok {
			return nil, fault.Invalid
		}
		indexes[column] = i
	}
	if _, ok := indexes["email"]; !ok {
		return nil, fault.Invalid
	}
	var people []Person
	seenEmail, seenRef := map[string]bool{}, map[string]bool{}
	for {
		row, e := r.Read()
		if e == io.EOF {
			break
		}
		if e != nil || len(row) != len(columns) || len(people) >= MaxRecipients {
			return nil, fault.Invalid
		}
		get := func(k string) string {
			if i, ok := indexes[k]; ok {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		p := Person{Reference: get("participant_ref"), Email: get("email"), FirstName: get("first_name"), LastName: get("last_name"), Position: get("position")}
		if p.Reference == "" {
			p.Reference = strings.ToLower(p.Email)
		}
		if !Address(p.Email) || !clean(p.Reference, 254, false) || !clean(p.FirstName, 100, false) || !clean(p.LastName, 100, false) || !clean(p.Position, 100, false) {
			return nil, fault.Invalid
		}
		if seenEmail[strings.ToLower(p.Email)] || seenRef[p.Reference] {
			return nil, fault.Conflict
		}
		seenEmail[strings.ToLower(p.Email)], seenRef[p.Reference] = true, true
		people = append(people, p)
	}
	if len(people) == 0 {
		return nil, fault.Invalid
	}
	return people, nil
}

var htmlPolicy = bluemonday.UGCPolicy()

func SanitizeHTML(value string) string { return htmlPolicy.Sanitize(value) }
func validateTemplate(t Template) bool {
	if (t.Kind != "email" && t.Kind != "landing") || strings.TrimSpace(t.Name) == "" || !clean(t.Name, 120, false) || !clean(t.Subject, 180, false) || !clean(t.Body, 12000, true) || !clean(t.HTML, 24000, true) || !clean(t.Button, 60, false) || !clean(t.Feedback, 2000, true) {
		return false
	}
	if t.Kind == "email" {
		return t.Subject != "" && (t.Body != "" || t.HTML != "")
	}
	return t.Subject != "" && t.Body != "" && t.Feedback != ""
}
