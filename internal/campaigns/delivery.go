package campaigns

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/black-sight/lure/internal/fault"
	mail "github.com/wneessen/go-mail"
	"go.etcd.io/bbolt"
)

type Message struct{ FromName, FromEmail, To, Subject, Text, HTML, ID string }
type Sender interface {
	Send(context.Context, Profile, string, Message) string
}
type SMTPSender struct{}

func (SMTPSender) Send(ctx context.Context, p Profile, password string, m Message) string {
	message := mail.NewMsg()
	if message.FromFormat(m.FromName, m.FromEmail) != nil || message.To(m.To) != nil {
		return "failed"
	}
	message.Subject(m.Subject)
	message.SetMessageIDWithValue(m.ID)
	message.SetBodyString(mail.TypeTextPlain, m.Text)
	message.AddAlternativeString(mail.TypeTextHTML, m.HTML)
	options := []mail.Option{mail.WithPort(p.Port), mail.WithTimeout(20 * time.Second), mail.WithTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})}
	switch p.Security {
	case "tls":
		options = append(options, mail.WithSSL())
	case "starttls":
		options = append(options, mail.WithTLSPolicy(mail.TLSMandatory))
	case "local":
		options = append(options, mail.WithTLSPolicy(mail.NoTLS))
	default:
		return "failed"
	}
	if p.Username != "" {
		options = append(options, mail.WithUsername(p.Username), mail.WithPassword(password), mail.WithSMTPAuth(mail.SMTPAuthPlain))
	}
	client, e := mail.NewClient(p.Host, options...)
	if e != nil {
		return "failed"
	}
	connection, e := client.DialToSMTPClientWithContext(ctx)
	if e != nil {
		return "failed"
	}
	defer client.CloseWithSMTPClient(connection)
	// Once DATA may have reached the gateway, an error is ambiguous. Never auto-retry it.
	if client.SendWithSMTPClient(connection, message) != nil {
		return "uncertain"
	}
	return "sent"
}
func Link(c Campaign, r Recipient) string { return c.PublicURL + "/e/" + r.Token }
func replace(text string, r Recipient, link string, escape bool) string {
	values := []string{r.FirstName, r.LastName, r.Email, r.Position, link}
	if escape {
		for i := range values {
			values[i] = html.EscapeString(values[i])
		}
	}
	return strings.NewReplacer("{{.FirstName}}", values[0], "{{.LastName}}", values[1], "{{.Email}}", values[2], "{{.Position}}", values[3], "{{.URL}}", values[4]).Replace(text)
}
func Preview(c Campaign, r Recipient) Message {
	link := Link(c, r)
	subject := replace(c.Email.Subject, r, link, false)
	plain := replace(c.Email.Body, r, link, false)
	if !strings.Contains(plain, link) {
		plain += "\n\n" + link
	}
	plain += "\n\nReport this message: " + link + "/report"
	body := ""
	if c.Email.HTML != "" {
		body = SanitizeHTML(replace(c.Email.HTML, r, link, true))
	} else {
		body = "<p>" + strings.ReplaceAll(html.EscapeString(plain), "\n", "<br>") + "</p>"
	}
	label := c.Email.Button
	if label == "" {
		label = "Continue"
	}
	body += `<p><a href="` + html.EscapeString(link) + `">` + html.EscapeString(label) + `</a></p><p><a href="` + html.EscapeString(link) + `/report">Report this message</a></p><img src="` + html.EscapeString(link) + `/open.gif" width="1" height="1" alt="">`
	u, _ := url.Parse(c.PublicURL)
	host := u.Hostname()
	if host == "" {
		host = "localhost"
	}
	return Message{FromName: c.Profile.FromName, FromEmail: c.Profile.FromEmail, To: r.Email, Subject: subject, Text: plain, HTML: body, ID: r.Token + "@" + host}
}
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.WorkOnce(ctx)
		}
	}
}
func (s *Service) WorkOnce(ctx context.Context) error {
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	var selected Campaign
	index := -1
	e := s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte("campaigns_v1"))
		cursor := b.Cursor()
		now := time.Now().UTC()
		for k, v := cursor.First(); k != nil; k, v = cursor.Next() {
			var c Campaign
			if json.Unmarshal(v, &c) != nil {
				return fault.Unavailable
			}
			if c.Status != "running" && c.Status != "scheduled" {
				continue
			}
			if !now.Before(c.EndsAt) {
				c.Status = "finished"
				c.Version++
				if e := put(tx, "campaigns_v1", c.ID, c); e != nil {
					return e
				}
				continue
			}
			if c.Status == "scheduled" {
				if now.Before(c.StartsAt) {
					continue
				}
				c.Status = "running"
				c.Version++
				if e := put(tx, "campaigns_v1", c.ID, c); e != nil {
					return e
				}
			}
			if c.Channel != "email" || now.Before(c.NextSend) {
				continue
			}
			for i := range c.Recipients {
				if c.Recipients[i].Delivery == "pending" {
					c.Recipients[i].Delivery = "sending"
					c.NextSend = now.Add(time.Minute / time.Duration(c.Profile.Rate))
					selected, index = c, i
					return put(tx, "campaigns_v1", c.ID, c)
				}
			}
		}
		return nil
	})
	if e != nil {
		return faultOrNil(e)
	}
	if index < 0 {
		return nil
	}
	outcome := "previewed"
	if selected.Profile.Mode == "smtp" {
		password, e := s.Password(selected.Profile)
		if e != nil {
			outcome = "failed"
		} else {
			sendctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			outcome = s.Sender.Send(sendctx, selected.Profile, password, Preview(selected, selected.Recipients[index]))
			cancel()
		}
	}
	if outcome != "sent" && outcome != "previewed" && outcome != "failed" && outcome != "uncertain" {
		outcome = "uncertain"
	}
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		c, e := get[Campaign](tx, "campaigns_v1", selected.ID)
		if e != nil {
			return e
		}
		if index >= len(c.Recipients) || c.Recipients[index].Delivery != "sending" {
			return fault.Conflict
		}
		c.Recipients[index].Delivery = outcome
		if outcome == "sent" || outcome == "previewed" {
			c.Recipients[index].SentAt = time.Now().UTC()
		}
		return put(tx, "campaigns_v1", c.ID, c)
	}))
}

// TestProfile sends only an explicitly requested, plainly identified setup message.
func (s *Service) TestProfile(ctx context.Context, id uint64, to string) (string, error) {
	if !Address(to) {
		return "", fault.Invalid
	}
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	p, e := s.Profile(id)
	if e != nil {
		return "", e
	}
	if p.Mode != "smtp" {
		return "", fault.Invalid
	}
	if time.Now().Before(s.nextTest) {
		return "", fault.Conflict
	}
	s.nextTest = time.Now().Add(10 * time.Second)
	password, e := s.Password(p)
	if e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	message := Message{FromName: p.FromName, FromEmail: p.FromEmail, To: to, Subject: "Lure SMTP setup test", Text: "This is a test message from your Lure sending profile. No campaign has been launched.", HTML: "<p>This is a test message from your Lure sending profile. No campaign has been launched.</p>", ID: token() + "@localhost"}
	return s.Sender.Send(ctx, p, password, message), nil
}
