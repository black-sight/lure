package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"
)

// FormToken creates an expiring credential-bound token. Browser handlers also
// bind it to the current session so a token from another browser is not accepted.
func (c *Credential) FormToken(now time.Time) string {
	var payload [24]byte
	binary.BigEndian.PutUint64(payload[:8], uint64(now.Add(time.Hour).Unix()))
	_, _ = rand.Read(payload[8:])
	mac := hmac.New(sha256.New, c.digest[:])
	_, _ = mac.Write([]byte("lure-admin-form-v1\x00"))
	_, _ = mac.Write(payload[:])
	return base64.RawURLEncoding.EncodeToString(append(payload[:], mac.Sum(nil)...))
}

func (c *Credential) ValidFormToken(token string, now time.Time) bool {
	if c == nil || len(token) != 75 {
		return false
	}
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(data) != 56 {
		return false
	}
	expires := binary.BigEndian.Uint64(data[:8])
	if expires <= uint64(now.Unix()) || expires > uint64(now.Add(time.Hour).Unix()) {
		return false
	}
	mac := hmac.New(sha256.New, c.digest[:])
	_, _ = mac.Write([]byte("lure-admin-form-v1\x00"))
	_, _ = mac.Write(data[:24])
	return hmac.Equal(mac.Sum(nil), data[24:])
}
