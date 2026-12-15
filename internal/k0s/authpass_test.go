package k0s

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Corium-OS/Corium/internal/config"
)

func TestLoadAuthPass(t *testing.T) {
	t.Parallel()

	// The fixture is a real render, not a hand-written one: the read-back has
	// to find what the writer actually writes, in the shape it writes it.
	cfg, err := config.Parse([]byte(
		"role: controller\n" +
			"cluster:\n" +
			"  name: prod\n" +
			"  endpoint: 10.0.0.200\n" +
			"ha:\n" +
			"  enabled: true\n" +
			"  virtualIP: 10.0.0.200/24\n" +
			"  authPass: sekret\n"))
	if err != nil {
		t.Fatalf("parsing the fixture configuration: %v", err)
	}

	rendered, err := Render(cfg)
	if err != nil {
		t.Fatalf("rendering the fixture configuration: %v", err)
	}

	path := filepath.Join(t.TempDir(), "k0s.yaml")

	if err := os.WriteFile(path, rendered, 0o600); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	got, err := LoadAuthPass(path)
	if err != nil {
		t.Fatalf("LoadAuthPass() error = %v", err)
	}

	if got != "sekret" {
		t.Errorf("LoadAuthPass() = %q, want the password the render wrote", got)
	}
}

func TestLoadAuthPassReportsAbsentFilesAndPasswords(t *testing.T) {
	t.Parallel()

	_, err := LoadAuthPass(filepath.Join(t.TempDir(), "absent.yaml"))
	if err == nil || !strings.Contains(err.Error(), "reading") {
		t.Errorf("an absent file should be a read error, got %v", err)
	}

	// HA off renders no keepalived section at all; the answer is an absent
	// password, not an error, and the caller decides what that means.
	cfg, err := config.Parse([]byte("role: single\n"))
	if err != nil {
		t.Fatalf("parsing the fixture configuration: %v", err)
	}

	rendered, err := Render(cfg)
	if err != nil {
		t.Fatalf("rendering the fixture configuration: %v", err)
	}

	path := filepath.Join(t.TempDir(), "k0s.yaml")

	if err := os.WriteFile(path, rendered, 0o600); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	got, err := LoadAuthPass(path)
	if err != nil {
		t.Fatalf("LoadAuthPass() error = %v", err)
	}

	if got != "" {
		t.Errorf("LoadAuthPass() = %q, want no password from a configuration without keepalived", got)
	}
}
