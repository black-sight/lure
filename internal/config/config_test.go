package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyLoopbackAdministration(t *testing.T) {
	for _, address := range []string{"127.0.0.1:3491", "[::1]:3491", "127.0.0.1:0"} {
		if ValidateListen(address) != nil {
			t.Fatal("valid local address rejected")
		}
	}
	for _, address := range []string{"0.0.0.0:3491", "[::]:3491", "192.0.2.1:3491", "localhost:3491", "127.0.0.1:70000", "127.0.0.1:http", "127.0.0.1"} {
		if ValidateListen(address) == nil {
			t.Fatal("non-loopback or invalid address accepted")
		}
	}
}
func TestPrivateConfigurationDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := PrepareDirectory(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("configuration permissions")
	}
	if err = os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
	if PrepareDirectory(path) == nil {
		t.Fatal("public directory accepted")
	}
}
