// Package auth owns the local QR generator's administrator credential.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"os"
	"strings"

	"github.com/black-sight/lure/internal/fault"
)

type Credential struct{ digest [32]byte }

// Fingerprint binds browser sessions to the current credential without retaining it.
func (c *Credential) Fingerprint() string {
	return base64.RawURLEncoding.EncodeToString(c.digest[:])
}

func Create(path string) error {
	if _, err := os.Lstat(path); err == nil {
		_, err = Load(path)
		return err
	} else if !os.IsNotExist(err) {
		return fault.Configuration
	}
	var random [32]byte
	_, _ = rand.Read(random[:])
	value := base64.RawURLEncoding.EncodeToString(random[:]) + "\n"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fault.Configuration
	}
	_, err = f.WriteString(value)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return fault.Configuration
	}
	return nil
}

func Read(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128 {
		return "", fault.Configuration
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fault.Configuration
	}
	value := strings.TrimSpace(string(b))
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return "", fault.Configuration
	}
	return value, nil
}

func Load(path string) (*Credential, error) {
	value, err := Read(path)
	if err != nil {
		return nil, err
	}
	return &Credential{digest: sha256.Sum256([]byte(value))}, nil
}

func (c *Credential) Verify(value string) bool {
	if c == nil {
		return false
	}
	actual := sha256.Sum256([]byte(value))
	return subtle.ConstantTimeCompare(c.digest[:], actual[:]) == 1
}
