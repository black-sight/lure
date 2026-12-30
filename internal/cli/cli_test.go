package cli

import (
	"bytes"
	"context"
	"github.com/black-sight/lure/internal/auth"
	"github.com/black-sight/lure/internal/fault"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func execute(t *testing.T, ctx context.Context, dir string, args ...string) (string, error) {
	t.Helper()
	var buffer bytes.Buffer
	root := New("test")
	root.SetOut(&buffer)
	root.SetErr(&buffer)
	root.SetArgs(append([]string{"--data-dir", dir}, args...))
	err := root.ExecuteContext(ctx)
	return buffer.String(), err
}

func TestInitializationOnlyCreatesCredentialAndPreservesExistingFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	ctx := context.Background()
	output, err := execute(t, ctx, dir, "init")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "admin.token" {
		t.Fatal("init created exercise state")
	}
	token, err := auth.Read(filepath.Join(dir, "admin.token"))
	if err != nil || strings.Contains(output, token) {
		t.Fatal("credential printed")
	}
	old := []byte("existing-development-data-unchanged")
	path := filepath.Join(dir, "exercises.sqlite")
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = execute(t, ctx, dir, "init"); err != nil {
		t.Fatal(err)
	}
	current, err := auth.Read(filepath.Join(dir, "admin.token"))
	if err != nil || current != token {
		t.Fatal("credential replaced")
	}
	retained, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(retained, old) {
		t.Fatal("existing data changed")
	}
}

func TestQRCommandNeedsNoWorkspaceAndNeverOverwrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unused-config")
	ctx := context.Background()
	destination := "https://example.invalid/qr?value=PRIVATE_EXAMPLE_913"
	for _, format := range []string{"png", "svg"} {
		output := filepath.Join(t.TempDir(), "code."+format)
		text, err := execute(t, ctx, dir, "qr", "--url", destination, "--format", format, "--output", output)
		if err != nil || strings.Contains(text, destination) {
			t.Fatal("QR command failed or printed destination")
		}
		info, err := os.Stat(output)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("image permissions")
		}
		data, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if format == "png" {
			if _, err = png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = execute(t, ctx, dir, "qr", "--url", "https://changed.invalid", "--format", format, "--output", output); err == nil {
			t.Fatal("existing image overwritten")
		}
		after, _ := os.ReadFile(output)
		if !bytes.Equal(data, after) {
			t.Fatal("existing image changed")
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("CLI generation created persistent state")
	}
	output := filepath.Join(t.TempDir(), "invalid.png")
	if _, err := execute(t, ctx, dir, "qr", "--url", "javascript:invalid", "--output", output); err != fault.Invalid {
		t.Fatal("invalid URL accepted")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("invalid request created file")
	}
}

func TestRemovedCommandsAndParticipantFlags(t *testing.T) {
	for _, args := range [][]string{{"exercise", "list"}, {"run", "list"}, {"scenarios"}, {"lessons"}, {"link", "list"}, {"privacy", "status"}, {"backup", "create"}, {"upgrade"}, {"audit"}, {"export"}, {"inspect"}, {"serve", "--participant-listen", "127.0.0.1:3492"}, {"--exercise-url", "https://example.invalid", "version"}} {
		if _, err := execute(t, context.Background(), t.TempDir(), args...); err == nil {
			t.Fatalf("removed command accepted: %v", args)
		}
	}
}

func TestServeRequiresLocalCredentialAndStopsCleanly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	if _, err := execute(t, context.Background(), dir, "serve", "--listen", "127.0.0.1:0"); err != fault.Configuration {
		t.Fatal("serve without credentials")
	}
	if _, err := execute(t, context.Background(), dir, "init"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, context.Background(), dir, "serve", "--listen", "0.0.0.0:0"); err != fault.Configuration {
		t.Fatal("public server accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if output, err := execute(t, ctx, dir, "serve", "--listen", "127.0.0.1:0", "--participant-listen", "127.0.0.1:0"); err != nil || !strings.Contains(output, "Local Lure dashboard:") {
		t.Fatal("server did not shut down cleanly")
	}
}
