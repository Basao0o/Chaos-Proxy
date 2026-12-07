package config_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

func TestParseValidAndDefaults(t *testing.T) {
	yamlData := []byte(`
proxy:
  target: "https://api.example.com"
rules:
  - name: "delay-users"
    match:
      methods: ["get", "POST"]
      path_regex: "^/v1/users/[0-9]+$"
    probability: 0.5
    faults:
      latency:
        delay: 200ms
        jitter: 50ms
`)
	cfg, err := config.Parse(yamlData)
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}
	if cfg.Version != "1" {
		t.Errorf("expected default version '1', got %q", cfg.Version)
	}
	if cfg.Proxy.Listen != ":8080" {
		t.Errorf("expected default listen ':8080', got %q", cfg.Proxy.Listen)
	}
	if cfg.Proxy.Timeout != 30*time.Second {
		t.Errorf("expected default timeout 30s, got %v", cfg.Proxy.Timeout)
	}
	if cfg.Proxy.TargetURL() == nil || cfg.Proxy.TargetURL().Host != "api.example.com" {
		t.Fatalf("expected compiled TargetURL host 'api.example.com', got %+v", cfg.Proxy.TargetURL())
	}
	if !cfg.Rules[0].Match.HasMethod("GET") || !cfg.Rules[0].Match.HasMethod("post") || cfg.Rules[0].Match.HasMethod("DELETE") {
		t.Errorf("method set compiled unexpectedly")
	}
	if cfg.Rules[0].Match.CompiledRegex() == nil {
		t.Errorf("expected compiled regex to be non-nil")
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name: "unknown yaml field",
			yaml: `
proxy:
  target: "https://example.com"
  unknown_key: true
`,
			wantSub: "field unknown_key not found",
		},
		{
			name: "missing target",
			yaml: `
proxy:
  listen: ":8080"
`,
			wantSub: "proxy.target is required",
		},
		{
			name: "invalid probability",
			yaml: `
proxy:
  target: "https://example.com"
rules:
  - name: "r1"
    probability: 1.5
    faults:
      status:
        code: 500
`,
			wantSub: "probability must be between 0.0 and 1.0",
		},
		{
			name: "duplicate rule name",
			yaml: `
proxy:
  target: "https://example.com"
rules:
  - name: "dup"
    probability: 1
    faults: { status: { code: 500 } }
  - name: "dup"
    probability: 1
    faults: { status: { code: 503 } }
`,
			wantSub: "duplicate rule name",
		},
		{
			name: "mutually exclusive terminal faults",
			yaml: `
proxy:
  target: "https://example.com"
rules:
  - name: "conflict"
    probability: 1
    faults:
      status:
        code: 500
      abort:
        mode: "tcp_rst"
`,
			wantSub: "mutually exclusive",
		},
		{
			name: "multiple path matchers",
			yaml: `
proxy:
  target: "https://example.com"
rules:
  - name: "multi-path"
    match:
      path: "/a"
      path_prefix: "/a"
    probability: 1
    faults:
      status:
        code: 500
`,
			wantSub: "specify at most one",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected error containing %q, got %q", tc.wantSub, err.Error())
			}
		})
	}
}

func TestWatchHotReloadAndAtomicRename(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "chaos.yaml")

	initialYAML := `
proxy:
  target: "http://localhost:9001"
rules:
  - name: "rule-v1"
    probability: 1.0
    faults:
      status:
        code: 500
`
	if err := os.WriteFile(cfgPath, []byte(initialYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	initialCfg, err := config.LoadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(initialCfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var reloads atomic.Int32
	var reloadErrors atomic.Int32
	reloadCh := make(chan struct{}, 4)
	errCh := make(chan struct{}, 4)

	go func() {
		_ = config.Watch(ctx, cfgPath, store, 30*time.Millisecond, config.WatchCallbacks{
			OnReload: func(_, _ *config.Config) {
				reloads.Add(1)
				select {
				case reloadCh <- struct{}{}:
				default:
				}
			},
			OnError: func(_ error) {
				reloadErrors.Add(1)
				select {
				case errCh <- struct{}{}:
				default:
				}
			},
		})
	}()

	// Allow fsnotify watcher to register directory watch.
	time.Sleep(80 * time.Millisecond)

	// 1. Write invalid YAML -> must keep previous config intact.
	if err := os.WriteFile(cfgPath, []byte("invalid: [yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for invalid config error callback")
	}
	if got := store.Get().Rules[0].Name; got != "rule-v1" {
		t.Fatalf("expected previous config 'rule-v1' to remain active, got %q", got)
	}

	// 2. Simulate Vim/VSCode atomic save (write temp file -> rename over target).
	updatedYAML := `
proxy:
  target: "http://localhost:9002"
rules:
  - name: "rule-v2"
    probability: 0.25
    faults:
      status:
        code: 429
`
	tmpPath := filepath.Join(dir, ".chaos.yaml.tmp")
	if err := os.WriteFile(tmpPath, []byte(updatedYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		t.Fatal(err)
	}

	select {
	case <-reloadCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for hot-reload after atomic file rename")
	}

	active := store.Get()
	if active.Proxy.Target != "http://localhost:9002" || active.Rules[0].Name != "rule-v2" {
		t.Fatalf("unexpected active config after reload: %+v", active)
	}
}
