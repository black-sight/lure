package campaigns

import (
	"bytes"
	"encoding/json"
	"github.com/black-sight/lure/internal/fault"
	"go.etcd.io/bbolt"
	"strings"
	"testing"
	"time"
)

func TestMigrationSnapshotIsStableAndExcludesAuthority(t *testing.T) {
	s, db := testService(t)
	c := draft(t, s, 1)
	c = change(t, s, c.ID, "launch")
	c.Recipients[0].ViewedAt = time.Now().UTC()
	c.Recipients[0].EnteredAt = time.Now().UTC()
	c.Recipients[0].Delivery = "previewed"
	c.Recipients[0].SentAt = time.Now().UTC()
	c.Recipients[1].Delivery = "sent"
	c.Recipients[1].SentAt = time.Now().UTC()
	c.Profile.Secret = []byte("transport-secret-canary")
	c.Email.HTML = "<p>template-canary</p>"
	c.Note = "private-note-canary"
	if e := db.Database().Update(func(tx *bbolt.Tx) error { return put(tx, "campaigns_v1", c.ID, c) }); e != nil {
		t.Fatal(e)
	}
	first, e := s.Migration()
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.Migration()
	if e != nil || !bytes.Equal(first, second) {
		t.Fatal("unstable snapshot", e)
	}
	for _, secret := range []string{"transport-secret-canary", "template-canary", "private-note-canary", c.Recipients[0].Token, "FromEmail", "PublicURL", "Secret"} {
		if strings.Contains(string(first), secret) {
			t.Fatal("authority leaked", secret)
		}
	}
	var data map[string]any
	if e = json.Unmarshal(first, &data); e != nil {
		t.Fatal(e)
	}
	if data["source_schema"] != float64(4) || len(data["campaigns"].([]any)) != 1 || len(data["participants"].([]any)) != 2 || len(data["outcomes"].([]any)) != 4 {
		t.Fatal("wrong historical counts")
	}
	outcomes := data["outcomes"].([]any)
	counts := map[string]int{}
	for _, outcome := range outcomes {
		counts[outcome.(map[string]any)["action"].(string)]++
	}
	if counts["email_sent"] != 1 || counts["email_previewed"] != 1 {
		t.Fatal("preview counted as real delivery")
	}
	if _, e = Migration(db.Database(), "00000000-0000-0000-0000-000000000000"); e != fault.Conflict {
		t.Fatal("changed installation identity accepted")
	}
	c = change(t, s, c.ID, "finish")
	if e = s.DeleteResource("campaign", c.ID, c.Version); e != nil {
		t.Fatal(e)
	}
	erased, e := s.Migration()
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(erased, []byte(c.Name)) {
		t.Fatal("deleted campaign resurrected")
	}
}
func TestMigrationRejectsOversizedDataWithoutTruncating(t *testing.T) {
	s, db := testService(t)
	c := draft(t, s, 1)
	c.Name = strings.Repeat("x", MigrationLimit)
	if e := db.Database().Update(func(tx *bbolt.Tx) error { return put(tx, "campaigns_v1", c.ID, c) }); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Migration(); e != fault.Invalid {
		t.Fatal("oversized snapshot", e)
	}
	if _, e := s.Campaign(c.ID); e != nil {
		t.Fatal("source mutated", e)
	}
}
