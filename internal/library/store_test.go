package library

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/black-sight/lure/internal/fault"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(privateDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func privateDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestConcurrentSaveAndPersistence(t *testing.T) {
	dir := privateDirectory(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	var jobs sync.WaitGroup
	for range 20 {
		jobs.Go(func() {
			if _, err := s.Save("https://example.invalid/exact?next=%2Fhome&x=2"); err != nil {
				t.Error(err)
			}
		})
	}
	jobs.Wait()
	first, err := s.Overview(0, 6)
	if err != nil || first.Total != 1 {
		t.Fatal("concurrent duplicate save", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.Get(first.Codes[0].ID)
	if err != nil || code != first.Codes[0] {
		t.Fatal("destination or creation time changed on restart", err)
	}
	if _, err := s.Get(99); err != fault.NotFound {
		t.Fatal("missing record exposed", err)
	}
}

func TestBoundedNewestFirstPagination(t *testing.T) {
	s := openTest(t)
	for n := range 55 {
		if _, err := s.Save(fmt.Sprintf("https://example.invalid/%d", n)); err != nil {
			t.Fatal(err)
		}
	}
	var cursor, last uint64 = 0, 56
	count := 0
	for {
		page, err := s.Overview(cursor, 24)
		if err != nil || page.Total != 55 || len(page.Codes) > 24 {
			t.Fatal("unbounded or invalid overview", err)
		}
		for _, code := range page.Codes {
			if code.ID != last-1 {
				t.Fatal("pagination skipped or duplicated a record")
			}
			last, count = code.ID, count+1
		}
		cursor = page.Next
		if cursor == 0 {
			break
		}
	}
	if count != 55 {
		t.Fatal("missing records")
	}
	for _, limit := range []int{-1, 0, 51} {
		if _, err := s.Overview(0, limit); err != fault.Invalid {
			t.Fatal("unbounded limit accepted")
		}
	}
	for _, destination := range []string{"javascript:alert(1)", "file:///secret", "https://user:password@example.invalid"} {
		if _, err := s.Save(destination); err != fault.Invalid {
			t.Fatal("invalid destination saved")
		}
	}
	page, _ := s.Overview(0, 1)
	if page.Total != 55 {
		t.Fatal("rejected input persisted")
	}
}

func TestPrivateDatabaseAndExistingDataPreserved(t *testing.T) {
	for _, kind := range []string{"public-directory", "public-file", "symlink", "invalid-database"} {
		t.Run(kind, func(t *testing.T) {
			dir := privateDirectory(t)
			path := filepath.Join(dir, "library.db")
			switch kind {
			case "public-directory":
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
			case "public-file":
				if err := os.WriteFile(path, nil, 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(filepath.Join(dir, "outside"), path); err != nil {
					t.Fatal(err)
				}
			case "invalid-database":
				if err := os.WriteFile(path, []byte("operator-owned-existing-data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if s, err := Open(dir); err == nil {
				s.Close()
				t.Fatal("unsafe database accepted")
			}
			if kind == "invalid-database" {
				data, _ := os.ReadFile(path)
				if string(data) != "operator-owned-existing-data" {
					t.Fatal("existing file altered")
				}
			}
		})
	}
	dir := privateDirectory(t)
	old := []byte("legacy-operator-data")
	path := filepath.Join(dir, "exercises.sqlite")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, old) {
		t.Fatal("legacy data changed")
	}
}

func TestSessionStorageExpiryDeletionAndIndependentBytes(t *testing.T) {
	s := openTest(t)
	if err := s.Commit("session-a", []byte("private-session"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	data, found, err := s.Find("session-a")
	if err != nil || !found || string(data) != "private-session" {
		t.Fatal("missing session")
	}
	data[0] = 'X'
	stored, _, _ := s.Find("session-a")
	if string(stored) != "private-session" {
		t.Fatal("mapped storage bytes escaped transaction")
	}
	if err := s.Commit("expired", []byte("expired-session"), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Find("expired"); err != nil || found {
		t.Fatal("expired session allowed")
	}
	if err := s.Delete("session-a"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.Find("session-a"); err != nil || found {
		t.Fatal("deleted session allowed")
	}
	if err := s.Commit("session-b", []byte("new-session"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Find("session-b"); err == nil {
		t.Fatal("closed storage accepted")
	}
}
