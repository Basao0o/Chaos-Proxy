package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chaos-proxy/chaos-proxy/internal/cli"
)

func execCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := cli.NewRootCmd("test")
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestValidateRejectsMissingAndBrokenFiles(t *testing.T) {
	if _, err := execCLI(t, "validate", "-c", filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("validate must fail for a missing file")
	}

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(bad, []byte("proxy: [unclosed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := execCLI(t, "validate", "-c", bad); err == nil {
		t.Fatal("validate must fail for broken YAML")
	}
}

func TestValidateAcceptsShippedExampleConfig(t *testing.T) {
	out, err := execCLI(t, "validate", "-c", "../../configs/chaos.example.yaml")
	if err != nil {
		t.Fatalf("example config should validate: %v", err)
	}
	if !strings.Contains(out, "CONFIGURATION VALID") {
		t.Fatalf("missing success banner, got:\n%s", out)
	}
}

func TestInitGeneratesValidConfigAndProtectsExistingFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chaos.yaml")

	if _, err := execCLI(t, "init", "-o", path); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("init did not create the file: %v", err)
	}

	// The scaffolded config must pass our own validator out of the box.
	if out, err := execCLI(t, "validate", "-c", path); err != nil {
		t.Fatalf("scaffolded starter config is invalid: %v\n%s", err, out)
	}

	// A second init must refuse to clobber user edits...
	if err := os.WriteFile(path, []byte("# my precious edits\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := execCLI(t, "init", "-o", path); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected 'already exists' error, got %v", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "precious") {
		t.Fatal("init overwrote the file without --force")
	}

	// ...unless explicitly forced.
	if _, err := execCLI(t, "init", "-o", path, "--force"); err != nil {
		t.Fatalf("init --force failed: %v", err)
	}
}

func TestRunAndDesktopFailFastWithoutConfig(t *testing.T) {
	if _, err := execCLI(t, "run", "-c", filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("run with an explicit missing config must fail")
	}
	if _, err := execCLI(t, "desktop", "-c", filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("desktop with an explicit missing config must fail before opening a window")
	}

	// Default config path does not exist in this package directory and no --target is given.
	if _, err := execCLI(t, "run"); err == nil || !strings.Contains(err.Error(), "chaos-proxy init") {
		t.Fatalf("expected a helpful hint pointing to 'init', got %v", err)
	}
}

func TestRunRejectsInvalidTargetOverride(t *testing.T) {
	if _, err := execCLI(t, "run", "-c", "../../configs/chaos.example.yaml", "--target", "not-a-url"); err == nil {
		t.Fatal("invalid --target override must be rejected during config validation")
	}
}

func TestUnknownCommandIsAnError(t *testing.T) {
	if _, err := execCLI(t, "definitely-not-a-command"); err == nil {
		t.Fatal("unknown command must return an error")
	}
}
