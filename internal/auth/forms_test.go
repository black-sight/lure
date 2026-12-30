package auth

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFormCredentialBindingAndExpiry(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := Create(a); err != nil {
		t.Fatal(err)
	}
	if err := Create(b); err != nil {
		t.Fatal(err)
	}
	first, _ := Load(a)
	second, _ := Load(b)
	now := time.Now()
	token := first.FormToken(now)
	if !first.ValidFormToken(token, now) || second.ValidFormToken(token, now) || first.ValidFormToken(token, now.Add(time.Hour)) || first.ValidFormToken("", now) {
		t.Fatal("form token validity")
	}
}
