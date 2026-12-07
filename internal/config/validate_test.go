package config_test

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

func withRule(rule string) string {
	return "proxy:\n  target: \"http://localhost:9\"\nrules:\n" + rule
}

func TestValidationEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{"empty document", "", "empty"},
		{"garbage", "::: not [ yaml", "decode yaml"},
		{"wrong type for probability", withRule("  - name: a\n    probability: high\n    faults: { status: { code: 500 } }\n"), "decode yaml"},
		{"unsupported version", "version: \"2\"\nproxy:\n  target: \"http://x\"\n", "unsupported config version"},
		{"ftp target", "proxy:\n  target: \"ftp://example.com\"\n", "proxy.target"},
		{"target without scheme", "proxy:\n  target: \"localhost:3000\"\n", "proxy.target"},
		{"missing rule name", withRule("  - probability: 1\n    faults: { status: { code: 500 } }\n"), "name is required"},
		{"negative probability", withRule("  - name: a\n    probability: -0.1\n    faults: { status: { code: 500 } }\n"), "probability must be between"},
		{"invalid method", withRule("  - name: a\n    match: { methods: [FETCH] }\n    probability: 1\n    faults: { status: { code: 500 } }\n"), "invalid HTTP method"},
		{"invalid regex", withRule("  - name: a\n    match: { path_regex: \"(\" }\n    probability: 1\n    faults: { status: { code: 500 } }\n"), "invalid path_regex"},
		{"no faults", withRule("  - name: a\n    probability: 1\n    faults: {}\n"), "at least one fault"},
		{"status code too low", withRule("  - name: a\n    probability: 1\n    faults: { status: { code: 99 } }\n"), "status.code must be between"},
		{"status code too high", withRule("  - name: a\n    probability: 1\n    faults: { status: { code: 600 } }\n"), "status.code must be between"},
		{"negative latency", withRule("  - name: a\n    probability: 1\n    faults: { latency: { delay: -5ms } }\n"), "latency.delay must be >= 0"},
		{"zero latency", withRule("  - name: a\n    probability: 1\n    faults: { latency: { delay: 0s } }\n"), "positive delay or jitter"},
		{"bad abort mode", withRule("  - name: a\n    probability: 1\n    faults: { abort: { mode: boom } }\n"), "abort.mode must be"},
		{"replace without body", withRule("  - name: a\n    probability: 1\n    faults: { json_override: { mode: replace } }\n"), "requires body"},
		{"patch without patch map", withRule("  - name: a\n    probability: 1\n    faults: { json_override: { mode: patch } }\n"), "non-empty patch"},
		{"bad json mode", withRule("  - name: a\n    probability: 1\n    faults: { json_override: { mode: merge } }\n"), "json_override.mode must be"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got valid config %+v", tc.wantSub, cfg)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected error containing %q, got %q", tc.wantSub, err.Error())
			}
		})
	}
}

func TestZeroRulesAndBoundaryValuesAreAccepted(t *testing.T) {
	if _, err := config.Parse([]byte("proxy:\n  target: \"http://x\"\nrules: []\n")); err != nil {
		t.Fatalf("zero rules (pure pass-through proxy) must be valid: %v", err)
	}
	boundary := withRule("  - name: a\n    probability: 0\n    faults: { status: { code: 100 } }\n" +
		"  - name: b\n    probability: 1\n    faults: { status: { code: 599 } }\n")
	if _, err := config.Parse([]byte(boundary)); err != nil {
		t.Fatalf("probability 0/1 and status 100/599 are legal boundaries: %v", err)
	}
}

func TestExampleConfigIsValidAndSurvivesRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("../../configs/chaos.example.yaml")
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatalf("shipped example config must always be valid: %v", err)
	}

	// The desktop UI marshals the active config, edits it, and re-parses it.
	// Anything that does not survive marshal -> parse would break "Save & Apply".
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	again, err := config.Parse(out)
	if err != nil {
		t.Fatalf("marshaled config failed to re-parse: %v\n%s", err, out)
	}
	if len(again.Rules) != len(cfg.Rules) {
		t.Fatalf("rule count changed in round trip: %d -> %d", len(cfg.Rules), len(again.Rules))
	}

	clone, err := cfg.CloneRaw()
	if err != nil {
		t.Fatalf("CloneRaw: %v", err)
	}
	if err := config.ValidateAndCompile(clone); err != nil {
		t.Fatalf("clone failed validation: %v", err)
	}
	for i := range cfg.Rules {
		if clone.Rules[i].Name != cfg.Rules[i].Name || clone.Rules[i].Probability != cfg.Rules[i].Probability {
			t.Fatalf("rule %d changed during clone: %+v vs %+v", i, cfg.Rules[i], clone.Rules[i])
		}
	}

	// Mutating the clone must never leak into the active (immutable) snapshot.
	clone.Rules[0].Disabled = true
	clone.Proxy.Target = "http://mutated.example"
	if cfg.Rules[0].Disabled || cfg.Proxy.Target == "http://mutated.example" {
		t.Fatal("clone shares state with the active config")
	}
}
