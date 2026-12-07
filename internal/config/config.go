package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the root YAML configuration for Chaos Proxy.
type Config struct {
	Version string      `yaml:"version"`
	Proxy   ProxyConfig `yaml:"proxy"`
	Rules   []Rule      `yaml:"rules"`
}

// ProxyConfig holds network listener and upstream settings.
type ProxyConfig struct {
	Listen  string        `yaml:"listen"`
	Target  string        `yaml:"target"`
	Timeout time.Duration `yaml:"timeout"`

	targetURL *url.URL
}

// TargetURL returns the parsed upstream URL populated during validation.
func (p *ProxyConfig) TargetURL() *url.URL {
	return p.targetURL
}

// Rule defines matching criteria, activation probability, and faults to inject.
type Rule struct {
	Name        string       `yaml:"name"`
	Disabled    bool         `yaml:"disabled,omitempty"`
	Match       MatchConfig  `yaml:"match"`
	Probability float64      `yaml:"probability"`
	Faults      FaultsConfig `yaml:"faults"`
}

// MatchConfig defines HTTP request predicates for a rule.
type MatchConfig struct {
	Methods    []string          `yaml:"methods"`
	Path       string            `yaml:"path"`
	PathPrefix string            `yaml:"path_prefix"`
	PathRegex  string            `yaml:"path_regex"`
	Headers    map[string]string `yaml:"headers"`

	methodSet     map[string]struct{}
	compiledRegex *regexp.Regexp
}

// HasMethod checks whether an HTTP method satisfies the rule's method filter.
func (m *MatchConfig) HasMethod(method string) bool {
	if len(m.methodSet) == 0 {
		return true
	}
	_, ok := m.methodSet[strings.ToUpper(method)]
	return ok
}

// CompiledRegex returns the pre-compiled path regular expression, if configured.
func (m *MatchConfig) CompiledRegex() *regexp.Regexp {
	return m.compiledRegex
}

// FaultsConfig groups all fault injectors that can run when a rule triggers.
type FaultsConfig struct {
	Latency      *LatencyFault      `yaml:"latency"`
	Status       *StatusFault       `yaml:"status"`
	Abort        *AbortFault        `yaml:"abort"`
	JSONOverride *JSONOverrideFault `yaml:"json_override"`
}

// LatencyFault injects fixed delay plus optional symmetric random jitter.
type LatencyFault struct {
	Delay  time.Duration `yaml:"delay"`
	Jitter time.Duration `yaml:"jitter"`
}

// StatusFault short-circuits the request with a synthetic HTTP status response.
type StatusFault struct {
	Code    int               `yaml:"code"`
	Headers map[string]string `yaml:"headers"`
	Body    string            `yaml:"body"`
}

const (
	AbortModeTCPRST    = "tcp_rst"
	AbortModeMidStream = "mid_stream"
)

// AbortFault terminates the underlying TCP connection abruptly.
type AbortFault struct {
	Mode string `yaml:"mode"`
}

const (
	JSONModeReplace = "replace"
	JSONModePatch   = "patch"
)

// JSONOverrideFault replaces or patches JSON responses.
type JSONOverrideFault struct {
	Mode       string            `yaml:"mode"`
	StatusCode int               `yaml:"status_code"`
	Headers    map[string]string `yaml:"headers"`
	Body       any               `yaml:"body"`
	Patch      map[string]any    `yaml:"patch"`
}

// LoadFile reads, parses, and validates a YAML configuration file.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(data)
}

// Parse decodes raw YAML bytes with strict field checking and validates the result.
func Parse(data []byte) (*Config, error) {
	cfg, err := decodeRaw(data)
	if err != nil {
		return nil, err
	}
	if err := ValidateAndCompile(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func decodeRaw(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("YAML configuration is empty")
		}
		return nil, fmt.Errorf("decode yaml: %w", err)
	}
	return &cfg, nil
}

// CloneRaw creates a deep uncompiled copy of Config via YAML serialization so UI mutations
// never modify the active immutable snapshot in place.
func (c *Config) CloneRaw() (*Config, error) {
	data, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	return decodeRaw(data)
}
