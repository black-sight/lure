// Package library stores local QR destinations and browser sessions in a private database.
package library

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/black-sight/lure/internal/config"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/qr"
	"go.etcd.io/bbolt"
)

var codes = []byte("qr_codes_v1")
var destinations = []byte("qr_destinations_v1")
var sessions = []byte("browser_sessions_v1")

type Store struct{ db *bbolt.DB }

type Code struct {
	ID        uint64    `json:"id"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

type Overview struct {
	Total uint64
	Codes []Code
	Next  uint64
}

func Open(directory string) (*Store, error) {
	if err := config.PrepareDirectory(directory); err != nil {
		return nil, err
	}
	name := filepath.Join(directory, "library.db")
	if info, err := os.Lstat(name); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, fault.Configuration
		}
	} else if !os.IsNotExist(err) {
		return nil, fault.Configuration
	}
	db, err := bbolt.Open(name, 0600, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, fault.Configuration
	}
	err = db.Update(func(tx *bbolt.Tx) error {
		for _, name := range [][]byte{codes, destinations, sessions} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, fault.Unavailable
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Database shares the private transaction store with local application contexts.
func (s *Store) Database() *bbolt.DB { return s.db }

func key(id uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, id)
}

// Save keeps one code per exact destination. Repeated previews/downloads are idempotent.
func (s *Store) Save(destination string) (Code, error) {
	var code Code
	if !qr.ValidDestination(destination) {
		return code, fault.Invalid
	}
	err := s.db.Update(func(tx *bbolt.Tx) error {
		entries, index := tx.Bucket(codes), tx.Bucket(destinations)
		if id := index.Get([]byte(destination)); id != nil {
			return json.Unmarshal(entries.Get(id), &code)
		}
		id, err := entries.NextSequence()
		if err != nil {
			return err
		}
		code = Code{ID: id, URL: destination, CreatedAt: time.Now().UTC()}
		data, err := json.Marshal(code)
		if err != nil {
			return err
		}
		if err = entries.Put(key(id), data); err != nil {
			return err
		}
		return index.Put([]byte(destination), key(id))
	})
	if err != nil {
		return Code{}, fault.Unavailable
	}
	return code, nil
}

func (s *Store) Get(id uint64) (Code, error) {
	var code Code
	err := s.db.View(func(tx *bbolt.Tx) error {
		data := tx.Bucket(codes).Get(key(id))
		if data == nil {
			return fault.NotFound
		}
		return json.Unmarshal(data, &code)
	})
	if err != nil {
		return Code{}, fault.Code(err)
	}
	return code, nil
}

// Overview uses a bounded cursor, independent of the number of saved codes.
func (s *Store) Overview(before uint64, limit int) (Overview, error) {
	var result Overview
	if limit < 1 || limit > 50 {
		return result, fault.Invalid
	}
	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(codes)
		// Saved codes are append-only and IDs are allocated in the same transaction.
		result.Total = bucket.Sequence()
		cursor := bucket.Cursor()
		k, v := cursor.Last()
		if before != 0 {
			k, v = cursor.Seek(key(before))
			if k == nil {
				k, v = cursor.Last()
			} else {
				k, v = cursor.Prev()
			}
		}
		for ; k != nil && len(result.Codes) < limit; k, v = cursor.Prev() {
			var code Code
			if err := json.Unmarshal(v, &code); err != nil {
				return err
			}
			result.Codes = append(result.Codes, code)
		}
		if k != nil {
			result.Next = result.Codes[len(result.Codes)-1].ID
		}
		return nil
	})
	if err != nil {
		return Overview{}, fault.Unavailable
	}
	return result, nil
}

// These three methods implement scs.Store; SCS owns session tokens and their lifecycle.
// Copy data inside the read transaction: bbolt's mapped values expire with the transaction.
func (s *Store) Find(token string) ([]byte, bool, error) {
	var data []byte
	err := s.db.View(func(tx *bbolt.Tx) error {
		value := tx.Bucket(sessions).Get([]byte(token))
		if len(value) > 8 && binary.BigEndian.Uint64(value[:8]) > uint64(time.Now().UnixNano()) {
			data = append([]byte(nil), value[8:]...)
		}
		return nil
	})
	return data, data != nil, err
}

func (s *Store) Commit(token string, data []byte, expiry time.Time) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(sessions)
		cursor := bucket.Cursor()
		now := uint64(time.Now().UnixNano())
		for k, v := cursor.First(); k != nil; k, v = cursor.Next() {
			if len(v) < 9 || binary.BigEndian.Uint64(v[:8]) <= now {
				if err := cursor.Delete(); err != nil {
					return err
				}
			}
		}
		value := append(binary.BigEndian.AppendUint64(nil, uint64(expiry.UnixNano())), data...)
		return bucket.Put([]byte(token), value)
	})
}

func (s *Store) Delete(token string) error {
	return s.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(sessions).Delete([]byte(token))
	})
}
