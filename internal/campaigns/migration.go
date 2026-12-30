package campaigns

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/black-sight/lure/internal/fault"
	"go.etcd.io/bbolt"
)

const MigrationLimit = 5 * 1048576
const migrationBucket = "migration_identity_v1"

func migrationIdentity(tx *bbolt.Tx) error {
	b, err := tx.CreateBucketIfNotExists([]byte(migrationBucket))
	if err != nil {
		return err
	}
	if b.Get([]byte("source_id")) != nil {
		return nil
	}
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		return err
	}
	raw[6] = raw[6]&15 | 64
	raw[8] = raw[8]&63 | 128
	return b.Put([]byte("source_id"), []byte(uuidText(raw)))
}
func uuidText(raw []byte) string {
	h := hex.EncodeToString(raw)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
func migrationID(source, kind, value string) string {
	h := sha256.Sum256([]byte(source + "\x00" + kind + "\x00" + value))
	h[6] = h[6]&15 | 128
	h[8] = h[8]&63 | 128
	return uuidText(h[:16])
}
func validSourceID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' || s != strings.ToLower(s) {
		return false
	}
	raw, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	return err == nil && len(raw) == 16
}
func migrationDate(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// Migration creates a bounded historical snapshot from one consistent read transaction.
// It never exports credentials, active links, transport configuration or executable content.
// sourceID is only needed for older databases without a persisted installation identity.
func Migration(db *bbolt.DB, sourceID string) ([]byte, error) {
	tables := []string{"campaigns", "runs", "participants", "enrollments", "outcomes", "attempts", "assets"}
	data := map[string]any{"format": "lure-go-migration", "version": 1, "source_schema": 4}
	rows := map[string][]map[string]any{}
	for _, table := range tables {
		rows[table] = []map[string]any{}
	}
	seen := map[string]bool{}
	err := db.View(func(tx *bbolt.Tx) error {
		if b := tx.Bucket([]byte(migrationBucket)); b != nil {
			stored := string(b.Get([]byte("source_id")))
			if sourceID != "" && sourceID != stored {
				return fault.Conflict
			}
			sourceID = stored
		}
		if !validSourceID(sourceID) {
			return fault.Configuration
		}
		data["source_id"] = sourceID
		b := tx.Bucket([]byte("campaigns_v1"))
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, value []byte) error {
			if len(rows["campaigns"]) >= 500 || len(value) > 16<<20 {
				return fault.Invalid
			}
			var c Campaign
			if json.Unmarshal(value, &c) != nil || c.ID == 0 || c.CreatedAt.IsZero() {
				return fault.Unavailable
			}
			key := fmt.Sprint(c.ID)
			cid := migrationID(sourceID, "campaign", key)
			rid := migrationID(sourceID, "run", key)
			content := fmt.Sprintf("go-%s-email-%d-v%d-landing-%d-v%d", c.Channel, c.Email.ID, c.Email.Version, c.Landing.ID, c.Landing.Version)
			state := map[string]string{"draft": "draft", "scheduled": "draft", "running": "active", "paused": "paused", "finished": "completed", "cancelled": "cancelled"}[c.Status]
			if state == "" {
				return fault.Invalid
			}
			if c.LaunchedAt.IsZero() && (state == "active" || state == "paused" || state == "completed") {
				state = "draft"
			}
			cs := "ready"
			if c.Status == "finished" || c.Status == "cancelled" {
				cs = "archived"
			}
			rows["campaigns"] = append(rows["campaigns"], map[string]any{"id": cid, "name": c.Name, "content_version": content, "state": cs, "created_at": migrationDate(c.CreatedAt)})
			var count any
			if len(c.Recipients) > 0 {
				count = len(c.Recipients)
			}
			rows["runs"] = append(rows["runs"], map[string]any{"id": rid, "campaign_id": cid, "mode": "assigned", "state": state, "content_version": content, "participant_count": count, "created_at": migrationDate(c.CreatedAt), "activated_at": migrationDate(c.LaunchedAt), "ended_at": nil, "data_removed_at": nil})
			for _, r := range c.Recipients {
				if r.Reference == "" || len(r.Reference) > 254 {
					return fault.Invalid
				}
				pid := migrationID(sourceID, "participant", r.Reference)
				eid := migrationID(sourceID, "enrollment", key+"/"+r.Reference)
				if !seen[r.Reference] {
					rows["participants"] = append(rows["participants"], map[string]any{"id": pid, "reference": r.Reference, "label": strings.TrimSpace(r.FirstName + " " + r.LastName)})
					seen[r.Reference] = true
				}
				rows["enrollments"] = append(rows["enrollments"], map[string]any{"id": eid, "run_id": rid, "participant_id": pid})
				events := []struct {
					kind string
					at   time.Time
				}{{"email_opened", r.OpenedAt}, {"lesson_viewed", r.ViewedAt}, {"information_entry_attempted", r.EnteredAt}, {"sign_in_chosen", r.SubmittedAt}, {"reported", r.ReportedAt}}
				if r.Delivery == "sent" {
					events = append(events, struct {
						kind string
						at   time.Time
					}{"email_sent", r.SentAt})
				}
				if r.Delivery == "previewed" {
					events = append(events, struct {
						kind string
						at   time.Time
					}{"email_previewed", r.SentAt})
				}
				for _, event := range events {
					if !event.at.IsZero() {
						rows["outcomes"] = append(rows["outcomes"], map[string]any{"id": migrationID(sourceID, "outcome", eid+"/"+event.kind), "run_id": rid, "enrollment_id": eid, "action": event.kind, "occurred_at": migrationDate(event.at)})
					}
				}
				if len(rows["participants"]) > 5000 || len(rows["enrollments"]) > 10000 || len(rows["outcomes"]) > 20000 {
					return fault.Invalid
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	total := 0
	for _, table := range tables {
		sort.Slice(rows[table], func(i, j int) bool { return rows[table][i]["id"].(string) < rows[table][j]["id"].(string) })
		data[table] = rows[table]
		total += len(rows[table])
	}
	if total > 25000 {
		return nil, fault.Invalid
	}
	encoded, err := json.Marshal(data)
	if err != nil || len(encoded) > MigrationLimit {
		return nil, fault.Invalid
	}
	return encoded, nil
}
func (s *Service) Migration() ([]byte, error) { return Migration(s.db, "") }
