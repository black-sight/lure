package config

import (
	"github.com/black-sight/lure/internal/fault"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
)

const DefaultListen = "127.0.0.1:3491"

func DefaultDirectory() string {
	root, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "lure")
}
func PrepareDirectory(path string) error {
	if path == "" {
		return fault.Configuration
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return fault.Configuration
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fault.Configuration
	}
	return nil
}
func ValidateListen(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fault.Configuration
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return fault.Configuration
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fault.Configuration
	}
	return nil
}

// Participant pages may be bound to a public interface; administrator routes may not.
func ValidateParticipantListen(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fault.Configuration
	}
	if _, err = netip.ParseAddr(host); err != nil {
		return fault.Configuration
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return fault.Configuration
	}
	return nil
}
