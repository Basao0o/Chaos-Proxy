package config

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	defaultListen  = ":8080"
	defaultTimeout = 30 * time.Second
)

var validHTTPMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodHead:    {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodConnect: {},
	http.MethodOptions: {},
	http.MethodTrace:   {},
}

// ValidateAndCompile applies defaults, checks semantic invariants, and pre-compiles regexes/URLs.
func ValidateAndCompile(cfg *Config) error {
	if cfg == nil {
		return errors.New("config is nil")
	}

	if cfg.Version == "" {
		cfg.Version = "1"
	}
	if cfg.Version != "1" {
		return fmt.Errorf("unsupported config version %q (expected \"1\")", cfg.Version)
	}

	if strings.TrimSpace(cfg.Proxy.Listen) == "" {
		cfg.Proxy.Listen = defaultListen
	}
	if cfg.Proxy.Timeout <= 0 {
		cfg.Proxy.Timeout = defaultTimeout
	}
	if err := CompileTargetURL(&cfg.Proxy); err != nil {
		return err
	}

	seenNames := make(map[string]struct{}, len(cfg.Rules))
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("rules[%d]: name is required", i)
		}
		if _, exists := seenNames[r.Name]; exists {
			return fmt.Errorf("rules[%d] (%s): duplicate rule name", i, r.Name)
		}
		seenNames[r.Name] = struct{}{}

		if math.IsNaN(r.Probability) || math.IsInf(r.Probability, 0) || r.Probability < 0 || r.Probability > 1 {
			return fmt.Errorf("rule %q: probability must be between 0.0 and 1.0, got %v", r.Name, r.Probability)
		}

		if err := validateMatch(r.Name, &r.Match); err != nil {
			return err
		}
		if err := validateFaults(r.Name, &r.Faults); err != nil {
			return err
		}
	}

	return nil
}

// CompileTargetURL parses and validates ProxyConfig.Target.
func CompileTargetURL(p *ProxyConfig) error {
	raw := strings.TrimSpace(p.Target)
	if raw == "" {
		return errors.New("proxy.target is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("proxy.target %q is invalid: %w", raw, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("proxy.target %q must include http:// or https:// scheme and host", raw)
	}
	p.targetURL = u
	return nil
}

func validateMatch(ruleName string, m *MatchConfig) error {
	if len(m.Methods) > 0 {
		m.methodSet = make(map[string]struct{}, len(m.Methods))
		for _, rawMethod := range m.Methods {
			upper := strings.ToUpper(strings.TrimSpace(rawMethod))
			if _, ok := validHTTPMethods[upper]; !ok {
				return fmt.Errorf("rule %q: invalid HTTP method %q", ruleName, rawMethod)
			}
			m.methodSet[upper] = struct{}{}
		}
	}

	pathMatchers := 0
	if m.Path != "" {
		pathMatchers++
	}
	if m.PathPrefix != "" {
		pathMatchers++
	}
	if m.PathRegex != "" {
		pathMatchers++
		re, err := regexp.Compile(m.PathRegex)
		if err != nil {
			return fmt.Errorf("rule %q: invalid path_regex %q: %w", ruleName, m.PathRegex, err)
		}
		m.compiledRegex = re
	}

	if pathMatchers > 1 {
		return fmt.Errorf("rule %q: specify at most one of path, path_prefix, or path_regex", ruleName)
	}
	return nil
}

func validateFaults(ruleName string, f *FaultsConfig) error {
	hasLatency := f.Latency != nil
	hasStatus := f.Status != nil
	hasAbort := f.Abort != nil
	hasJSON := f.JSONOverride != nil

	if !hasLatency && !hasStatus && !hasAbort && !hasJSON {
		return fmt.Errorf("rule %q: at least one fault (latency, status, abort, json_override) must be configured", ruleName)
	}

	terminalCount := 0
	if hasStatus {
		terminalCount++
	}
	if hasAbort {
		terminalCount++
	}
	if hasJSON {
		terminalCount++
	}
	if terminalCount > 1 {
		return fmt.Errorf("rule %q: status, abort, and json_override faults are mutually exclusive (latency may be combined with any of them)", ruleName)
	}

	if hasLatency {
		if f.Latency.Delay < 0 {
			return fmt.Errorf("rule %q: latency.delay must be >= 0", ruleName)
		}
		if f.Latency.Jitter < 0 {
			return fmt.Errorf("rule %q: latency.jitter must be >= 0", ruleName)
		}
		if f.Latency.Delay == 0 && f.Latency.Jitter == 0 {
			return fmt.Errorf("rule %q: latency fault requires positive delay or jitter", ruleName)
		}
	}

	if hasStatus {
		if f.Status.Code < 100 || f.Status.Code > 599 {
			return fmt.Errorf("rule %q: status.code must be between 100 and 599, got %d", ruleName, f.Status.Code)
		}
	}

	if hasAbort {
		if f.Abort.Mode == "" {
			f.Abort.Mode = AbortModeTCPRST
		}
		if f.Abort.Mode != AbortModeTCPRST && f.Abort.Mode != AbortModeMidStream {
			return fmt.Errorf("rule %q: abort.mode must be %q or %q, got %q", ruleName, AbortModeTCPRST, AbortModeMidStream, f.Abort.Mode)
		}
	}

	if hasJSON {
		if f.JSONOverride.Mode == "" {
			f.JSONOverride.Mode = JSONModePatch
		}
		switch f.JSONOverride.Mode {
		case JSONModeReplace:
			if f.JSONOverride.Body == nil {
				return fmt.Errorf("rule %q: json_override with mode %q requires body", ruleName, JSONModeReplace)
			}
			if f.JSONOverride.StatusCode == 0 {
				f.JSONOverride.StatusCode = http.StatusOK
			}
			if f.JSONOverride.StatusCode < 100 || f.JSONOverride.StatusCode > 599 {
				return fmt.Errorf("rule %q: json_override.status_code must be between 100 and 599", ruleName)
			}
		case JSONModePatch:
			if len(f.JSONOverride.Patch) == 0 {
				return fmt.Errorf("rule %q: json_override with mode %q requires non-empty patch map", ruleName, JSONModePatch)
			}
		default:
			return fmt.Errorf("rule %q: json_override.mode must be %q or %q, got %q", ruleName, JSONModeReplace, JSONModePatch, f.JSONOverride.Mode)
		}
	}

	return nil
}
