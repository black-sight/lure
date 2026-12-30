package campaigns

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/black-sight/lure/internal/fault"
	"go.etcd.io/bbolt"
)

var bucketNames = []string{"campaigns_v1", "groups_v1", "templates_v1", "profiles_v1", "campaign_tokens_v1"}

type Service struct {
	db        *bbolt.DB
	PublicURL string
	secret    cipher.AEAD
	dispatch  sync.Mutex
	Sender    Sender
	nextTest  time.Time
}

func New(db *bbolt.DB, publicURL string) (*Service, error) {
	if db == nil || !PublicURL(publicURL) {
		return nil, fault.Configuration
	}
	keyPath := filepath.Join(filepath.Dir(db.Path()), "smtp.key")
	if _, err := os.Lstat(keyPath); os.IsNotExist(err) {
		// A missing key for existing encrypted credentials is configuration loss,
		// not a request to create a replacement key and orphan those credentials.
		err = db.View(func(tx *bbolt.Tx) error {
			bucket := tx.Bucket([]byte("profiles_v1"))
			if bucket == nil {
				return nil
			}
			return bucket.ForEach(func(k, v []byte) error {
				var p Profile
				if json.Unmarshal(v, &p) != nil {
					return fault.Configuration
				}
				if len(p.Secret) > 0 {
					return fault.Configuration
				}
				return nil
			})
		})
		if err != nil {
			return nil, fault.Configuration
		}
	}
	secret, err := loadSecret(keyPath)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, fault.Configuration
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fault.Configuration
	}
	s := &Service{db: db, PublicURL: strings.TrimRight(publicURL, "/"), secret: aead, Sender: SMTPSender{}}
	err = db.Update(func(tx *bbolt.Tx) error {
		if err := migrationIdentity(tx); err != nil {
			return err
		}
		for _, name := range bucketNames {
			if _, e := tx.CreateBucketIfNotExists([]byte(name)); e != nil {
				return e
			}
		}
		if tx.Bucket([]byte("templates_v1")).Sequence() == 0 {
			for _, t := range []Template{
				{Kind: "email", Name: "Shared document", Subject: "A document has been shared with you", Body: "Hello {{.FirstName}},\n\nA document is ready for you to review.\n\n{{.URL}}", Button: "Review document"},
				{Kind: "landing", Name: "Document sign-in", Subject: "View shared document", Body: "Sign in to continue to your shared document.", Button: "Continue", Prompt: true, Feedback: "This was a security-awareness simulation. Check the sender and destination before entering information. Open your usual work portal directly when you are unsure. No entered information was collected."},
			} {
				id, _ := tx.Bucket([]byte("templates_v1")).NextSequence()
				t.ID, t.Version = id, 1
				if e := put(tx, "templates_v1", id, t); e != nil {
					return e
				}
			}
		}
		if tx.Bucket([]byte("profiles_v1")).Sequence() == 0 {
			p := Profile{ID: 1, Version: 1, Name: "Local preview", Mode: "preview", FromName: "Your team", FromEmail: "awareness@example.invalid", Security: "starttls", Port: 587, Rate: 60}
			tx.Bucket([]byte("profiles_v1")).SetSequence(1)
			if e := put(tx, "profiles_v1", 1, p); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, fault.Unavailable
	}
	return s, nil
}
func loadSecret(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, fault.Configuration
		}
		_, e = f.Write(key)
		if e == nil {
			e = f.Sync()
		}
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			return nil, fault.Configuration
		}
		return key, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return nil, fault.Configuration
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, fault.Configuration
	}
	return data, nil
}
func key(id uint64) []byte { return binary.BigEndian.AppendUint64(nil, id) }
func get[T any](tx *bbolt.Tx, bucket string, id uint64) (T, error) {
	var v T
	data := tx.Bucket([]byte(bucket)).Get(key(id))
	if data == nil {
		return v, fault.NotFound
	}
	if json.Unmarshal(data, &v) != nil {
		return v, fault.Unavailable
	}
	return v, nil
}
func put(tx *bbolt.Tx, bucket string, id uint64, value any) error {
	data, e := json.Marshal(value)
	if e != nil {
		return fault.Unavailable
	}
	return tx.Bucket([]byte(bucket)).Put(key(id), data)
}
func read[T any](s *Service, bucket string, id uint64) (T, error) {
	var v T
	e := s.db.View(func(tx *bbolt.Tx) error { var err error; v, err = get[T](tx, bucket, id); return err })
	if e != nil {
		return v, fault.Code(e)
	}
	return v, nil
}
func list[T any](s *Service, bucket string) ([]T, error) {
	var values []T
	e := s.db.View(func(tx *bbolt.Tx) error {
		c := tx.Bucket([]byte(bucket)).Cursor()
		for k, v := c.Last(); k != nil; k, v = c.Prev() {
			var value T
			if json.Unmarshal(v, &value) != nil {
				return fault.Unavailable
			}
			values = append(values, value)
		}
		return nil
	})
	if e != nil {
		return nil, fault.Code(e)
	}
	return values, nil
}
func (s *Service) Groups() ([]Group, error) {
	var groups []Group
	e := s.db.View(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte("groups_v1")).ForEach(func(k, v []byte) error {
			var group Group
			if json.Unmarshal(v, &group) != nil {
				return fault.Unavailable
			}
			group.PeopleCount = len(group.People)
			group.People = nil
			groups = append(groups, group)
			return nil
		})
	})
	return groups, faultOrNil(e)
}
func (s *Service) Group(id uint64) (Group, error)       { return read[Group](s, "groups_v1", id) }
func (s *Service) Templates() ([]Template, error)       { return list[Template](s, "templates_v1") }
func (s *Service) Template(id uint64) (Template, error) { return read[Template](s, "templates_v1", id) }
func (s *Service) Profiles() ([]Profile, error)         { return list[Profile](s, "profiles_v1") }
func (s *Service) Profile(id uint64) (Profile, error)   { return read[Profile](s, "profiles_v1", id) }
func (s *Service) Campaign(id uint64) (Campaign, error) { return read[Campaign](s, "campaigns_v1", id) }
func (s *Service) Summaries() ([]Summary, error) {
	var values []Summary
	e := s.db.View(func(tx *bbolt.Tx) error {
		cursor := tx.Bucket([]byte("campaigns_v1")).Cursor()
		for k, v := cursor.Last(); k != nil; k, v = cursor.Prev() {
			var c Campaign
			if json.Unmarshal(v, &c) != nil {
				return fault.Unavailable
			}
			summary := c.Summary()
			summary.Recipients = nil
			summary.Email.Body = ""
			summary.Email.HTML = ""
			summary.Profile.Secret = nil
			values = append(values, summary)
		}
		return nil
	})
	return values, faultOrNil(e)
}
func saveVersion(tx *bbolt.Tx, bucket string, id, version *uint64) error {
	b := tx.Bucket([]byte(bucket))
	if *id == 0 {
		if b.Stats().KeyN >= 1000 {
			return fault.Invalid
		}
		next, e := b.NextSequence()
		if e != nil {
			return e
		}
		*id, *version = next, 1
		return nil
	}
	old, e := get[struct{ Version uint64 }](tx, bucket, *id)
	if e != nil {
		return e
	}
	if old.Version != *version {
		return fault.Conflict
	}
	*version++
	return nil
}
func (s *Service) SaveGroup(g Group, csv string) (Group, error) {
	if strings.TrimSpace(g.Name) == "" || !clean(g.Name, 120, false) {
		return g, fault.Invalid
	}
	p, e := ParseCSV(csv)
	if e != nil {
		return g, e
	}
	g.People = p
	g.PeopleCount = len(p)
	e = s.db.Update(func(tx *bbolt.Tx) error {
		if e := saveVersion(tx, "groups_v1", &g.ID, &g.Version); e != nil {
			return e
		}
		return put(tx, "groups_v1", g.ID, g)
	})
	return g, faultOrNil(e)
}
func (s *Service) SaveTemplate(t Template) (Template, error) {
	if !validateTemplate(t) {
		return t, fault.Invalid
	}
	t.HTML = strings.ReplaceAll(SanitizeHTML(strings.ReplaceAll(t.HTML, "{{.URL}}", "https://lure.invalid/campaign-placeholder")), "https://lure.invalid/campaign-placeholder", "{{.URL}}")
	e := s.db.Update(func(tx *bbolt.Tx) error {
		if t.ID != 0 {
			old, e := get[Template](tx, "templates_v1", t.ID)
			if e != nil {
				return e
			}
			if old.Kind != t.Kind {
				return fault.Invalid
			}
		}
		if e := saveVersion(tx, "templates_v1", &t.ID, &t.Version); e != nil {
			return e
		}
		return put(tx, "templates_v1", t.ID, t)
	})
	return t, faultOrNil(e)
}
func (s *Service) SaveProfile(p Profile, password string) (Profile, error) {
	if strings.TrimSpace(p.Name) == "" || !clean(p.Name, 120, false) || !Address(p.FromEmail) || !clean(p.FromName, 120, false) || p.Rate < 1 || p.Rate > 120 || (p.Mode != "preview" && p.Mode != "smtp") || !clean(p.Username, 254, false) || !clean(password, 1024, false) {
		return p, fault.Invalid
	}
	if p.Mode == "smtp" {
		if p.Port < 1 || p.Port > 65535 || !clean(p.Host, 253, false) || p.Host == "" || strings.ContainsAny(p.Host, "/@?# ") || (p.Security != "starttls" && p.Security != "tls" && p.Security != "local") {
			return p, fault.Invalid
		}
		if p.Security == "local" {
			ip, e := netip.ParseAddr(p.Host)
			if e != nil || !ip.IsLoopback() {
				return p, fault.Invalid
			}
		}
	}
	e := s.db.Update(func(tx *bbolt.Tx) error {
		if p.ID != 0 {
			old, e := get[Profile](tx, "profiles_v1", p.ID)
			if e != nil {
				return e
			}
			p.Secret = old.Secret
		}
		if password != "" {
			nonce := make([]byte, s.secret.NonceSize())
			_, _ = rand.Read(nonce)
			p.Secret = s.secret.Seal(nonce, nonce, []byte(password), []byte("lure-smtp-v1"))
		}
		if p.Mode == "smtp" && p.Username != "" && len(p.Secret) == 0 {
			return fault.Invalid
		}
		if e := saveVersion(tx, "profiles_v1", &p.ID, &p.Version); e != nil {
			return e
		}
		return put(tx, "profiles_v1", p.ID, p)
	})
	return p, faultOrNil(e)
}
func (s *Service) Password(p Profile) (string, error) {
	if len(p.Secret) == 0 {
		return "", nil
	}
	n := s.secret.NonceSize()
	if len(p.Secret) < n {
		return "", fault.Configuration
	}
	value, e := s.secret.Open(nil, p.Secret[:n], p.Secret[n:], []byte("lure-smtp-v1"))
	if e != nil {
		return "", fault.Configuration
	}
	return string(value), nil
}
func faultOrNil(e error) error {
	if e == nil {
		return nil
	}
	return fault.Code(e)
}
func token() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (s *Service) SaveDraft(d Draft) (Campaign, error) {
	var c Campaign
	if strings.TrimSpace(d.Name) == "" || !clean(d.Name, 120, false) || (d.Channel != "email" && d.Channel != "qr") || !d.EndsAt.After(time.Now()) || (!d.StartsAt.IsZero() && !d.EndsAt.After(d.StartsAt)) || d.EndsAt.After(time.Now().Add(366*24*time.Hour)) {
		return c, fault.Invalid
	}
	e := s.db.Update(func(tx *bbolt.Tx) error {
		createdAt := time.Now().UTC()
		if d.ID != 0 {
			old, e := get[Campaign](tx, "campaigns_v1", d.ID)
			if e != nil {
				return e
			}
			if old.Status != "draft" {
				return fault.Conflict
			}
			createdAt = old.CreatedAt
		}
		group, e := get[Group](tx, "groups_v1", d.GroupID)
		if e != nil {
			return e
		}
		email, e := get[Template](tx, "templates_v1", d.EmailID)
		if e != nil {
			return e
		}
		landing, e := get[Template](tx, "templates_v1", d.LandingID)
		if e != nil {
			return e
		}
		profile, e := get[Profile](tx, "profiles_v1", d.ProfileID)
		if e != nil {
			return e
		}
		if email.Kind != "email" || landing.Kind != "landing" {
			return fault.Invalid
		}
		c = Campaign{ID: d.ID, Version: d.Version, Name: d.Name, Channel: d.Channel, Status: "draft", PublicURL: s.PublicURL, GroupID: d.GroupID, EmailID: d.EmailID, LandingID: d.LandingID, ProfileID: d.ProfileID, GroupName: group.Name, Email: email, Landing: landing, Profile: profile, CreatedAt: createdAt, StartsAt: d.StartsAt, EndsAt: d.EndsAt}
		for _, p := range group.People {
			c.Recipients = append(c.Recipients, Recipient{Person: p, Delivery: "pending"})
		}
		if e := saveVersion(tx, "campaigns_v1", &c.ID, &c.Version); e != nil {
			return e
		}
		return put(tx, "campaigns_v1", c.ID, c)
	})
	return c, faultOrNil(e)
}
func (s *Service) Change(id, version uint64, action string, confirmed bool) error {
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		c, e := get[Campaign](tx, "campaigns_v1", id)
		if e != nil {
			return e
		}
		if c.Version != version {
			return fault.Conflict
		}
		now := time.Now().UTC()
		switch action {
		case "launch":
			if !confirmed || c.Status != "draft" || !now.Before(c.EndsAt) || c.PublicURL != s.PublicURL {
				return fault.Conflict
			}
			c.Status = "running"
			if c.StartsAt.After(now) {
				c.Status = "scheduled"
			}
			c.LaunchedAt = now
			for i := range c.Recipients {
				r := &c.Recipients[i]
				r.Token = token()
				if c.Channel == "qr" {
					r.Delivery = "ready"
				}
				location, _ := json.Marshal([2]uint64{c.ID, uint64(i)})
				if e := tx.Bucket([]byte("campaign_tokens_v1")).Put([]byte(r.Token), location); e != nil {
					return e
				}
			}
		case "pause":
			if c.Status != "running" && c.Status != "scheduled" {
				return fault.Conflict
			}
			c.Status = "paused"
		case "resume":
			if !confirmed || c.Status != "paused" || !now.Before(c.EndsAt) || c.PublicURL != s.PublicURL {
				return fault.Conflict
			}
			c.Status = "running"
			if c.StartsAt.After(now) {
				c.Status = "scheduled"
			}
		case "finish":
			if c.Status != "running" && c.Status != "paused" && c.Status != "scheduled" {
				return fault.Conflict
			}
			c.Status = "finished"
		case "cancel":
			if !confirmed || c.Status == "finished" || c.Status == "cancelled" {
				return fault.Conflict
			}
			c.Status = "cancelled"
		case "retry_failed", "retry_uncertain":
			if !confirmed || (c.Status != "running" && c.Status != "paused") {
				return fault.Conflict
			}
			wanted := "failed"
			if action == "retry_uncertain" {
				wanted = "uncertain"
			}
			for i := range c.Recipients {
				if c.Recipients[i].Delivery == wanted {
					c.Recipients[i].Delivery = "pending"
				}
			}
		default:
			return fault.Invalid
		}
		c.Version++
		c.Note = ""
		return put(tx, "campaigns_v1", c.ID, c)
	}))
}
func (s *Service) Recover() error {
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte("campaigns_v1"))
		return b.ForEach(func(k, v []byte) error {
			var c Campaign
			if json.Unmarshal(v, &c) != nil {
				return fault.Unavailable
			}
			changed := false
			if c.Status == "running" || c.Status == "scheduled" {
				c.Status = "paused"
				c.Note = "Paused after the server restarted. Review and resume when ready."
				changed = true
			}
			for i := range c.Recipients {
				if c.Recipients[i].Delivery == "sending" {
					c.Recipients[i].Delivery = "uncertain"
					changed = true
				}
			}
			if changed {
				c.Version++
				return put(tx, "campaigns_v1", c.ID, c)
			}
			return nil
		})
	}))
}
func (s *Service) Overview() (Dashboard, error) {
	cs, e := s.Summaries()
	if e != nil {
		return Dashboard{}, e
	}
	d := Dashboard{Campaigns: len(cs)}
	for _, c := range cs {
		v := c
		switch c.Status {
		case "running", "scheduled":
			d.Running++
		case "draft":
			d.Drafts++
		case "paused":
			d.Paused++
		}
		d.Totals.Recipients += v.Totals.Recipients
		d.Totals.Sent += v.Totals.Sent
		d.Totals.Previewed += v.Totals.Previewed
		d.Totals.Failed += v.Totals.Failed
		d.Totals.Uncertain += v.Totals.Uncertain
		d.Totals.Viewed += v.Totals.Viewed
		d.Totals.Entered += v.Totals.Entered
		d.Totals.Reported += v.Totals.Reported
		d.Totals.Opened += v.Totals.Opened
		if len(d.Recent) < 8 {
			v.Recipients = nil
			d.Recent = append(d.Recent, v)
		}
	}
	return d, nil
}
func (s *Service) Lookup(token string) (Campaign, int, error) {
	var c Campaign
	index := 0
	if len(token) != 43 {
		return c, 0, fault.NotFound
	}
	e := s.db.View(func(tx *bbolt.Tx) error {
		data := tx.Bucket([]byte("campaign_tokens_v1")).Get([]byte(token))
		var loc [2]uint64
		if data == nil || json.Unmarshal(data, &loc) != nil {
			return fault.NotFound
		}
		var e error
		c, e = get[Campaign](tx, "campaigns_v1", loc[0])
		if e != nil || loc[1] >= uint64(len(c.Recipients)) {
			return fault.NotFound
		}
		index = int(loc[1])
		if !c.Active() || c.Recipients[index].Token != token {
			return fault.NotFound
		}
		return nil
	})
	return c, index, faultOrNil(e)
}
func (s *Service) Event(token, kind string) error {
	if kind != "opened" && kind != "viewed" && kind != "entered" && kind != "submitted" && kind != "reported" {
		return fault.Invalid
	}
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		var loc [2]uint64
		data := tx.Bucket([]byte("campaign_tokens_v1")).Get([]byte(token))
		if len(token) != 43 || data == nil || json.Unmarshal(data, &loc) != nil {
			return fault.NotFound
		}
		c, e := get[Campaign](tx, "campaigns_v1", loc[0])
		if e != nil || !c.Active() || loc[1] >= uint64(len(c.Recipients)) {
			return fault.NotFound
		}
		r := &c.Recipients[loc[1]]
		var stamp *time.Time
		switch kind {
		case "opened":
			stamp = &r.OpenedAt
		case "viewed":
			stamp = &r.ViewedAt
		case "entered":
			stamp = &r.EnteredAt
		case "submitted":
			stamp = &r.SubmittedAt
		case "reported":
			stamp = &r.ReportedAt
		}
		if !stamp.IsZero() {
			return nil
		}
		*stamp = time.Now().UTC()
		return put(tx, "campaigns_v1", c.ID, c)
	}))
}

// Duplicate creates an unapproved draft using current library selections.
func (s *Service) Duplicate(id uint64) (Campaign, error) {
	c, e := s.Campaign(id)
	if e != nil {
		return Campaign{}, e
	}
	name := c.Name
	for len(name) > 110 {
		runes := []rune(name)
		name = string(runes[:len(runes)-1])
	}
	return s.SaveDraft(Draft{Name: name + " (copy)", Channel: c.Channel, GroupID: c.GroupID, EmailID: c.EmailID, LandingID: c.LandingID, ProfileID: c.ProfileID, EndsAt: time.Now().UTC().Add(7 * 24 * time.Hour)})
}
func (s *Service) DeleteResource(kind string, id, version uint64) error {
	bucket := ""
	switch kind {
	case "group":
		bucket = "groups_v1"
	case "email", "landing":
		bucket = "templates_v1"
	case "profile":
		bucket = "profiles_v1"
	case "campaign":
		bucket = "campaigns_v1"
	default:
		return fault.Invalid
	}
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		row, e := get[struct {
			Version      uint64
			Kind, Status string
		}](tx, bucket, id)
		if e != nil {
			return e
		}
		if row.Version != version {
			return fault.Conflict
		}
		if (kind == "email" || kind == "landing") && row.Kind != kind {
			return fault.NotFound
		}
		if kind == "campaign" {
			if row.Status != "draft" && row.Status != "finished" && row.Status != "cancelled" {
				return fault.Conflict
			}
			c, e := get[Campaign](tx, bucket, id)
			if e != nil {
				return e
			}
			for _, r := range c.Recipients {
				if r.Token != "" {
					if e := tx.Bucket([]byte("campaign_tokens_v1")).Delete([]byte(r.Token)); e != nil {
						return e
					}
				}
			}
		}
		return tx.Bucket([]byte(bucket)).Delete(key(id))
	}))
}
func (s *Service) ChangeProfile(id, version, profileID uint64) error {
	s.dispatch.Lock()
	defer s.dispatch.Unlock()
	return faultOrNil(s.db.Update(func(tx *bbolt.Tx) error {
		c, e := get[Campaign](tx, "campaigns_v1", id)
		if e != nil {
			return e
		}
		if c.Status != "paused" || c.Version != version {
			return fault.Conflict
		}
		profile, e := get[Profile](tx, "profiles_v1", profileID)
		if e != nil {
			return e
		}
		c.Profile, c.ProfileID = profile, profileID
		c.Version++
		return put(tx, "campaigns_v1", id, c)
	}))
}
