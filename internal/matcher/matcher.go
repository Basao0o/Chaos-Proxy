package matcher

import (
	"math/rand/v2"
	"net/http"
	"strings"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

// FindMatchingRule returns a pointer to the first enabled rule in rules that matches r, or nil if none match.
func FindMatchingRule(rules []config.Rule, r *http.Request) *config.Rule {
	for i := range rules {
		if rules[i].Disabled {
			continue
		}
		if MatchRequest(&rules[i], r) {
			return &rules[i]
		}
	}
	return nil
}

// MatchRequest evaluates whether r satisfies all predicates defined in rule.Match.
func MatchRequest(rule *config.Rule, r *http.Request) bool {
	m := &rule.Match

	if !m.HasMethod(r.Method) {
		return false
	}

	reqPath := r.URL.Path
	if reqPath == "" {
		reqPath = "/"
	}

	if m.Path != "" && reqPath != m.Path {
		return false
	}
	if m.PathPrefix != "" && !strings.HasPrefix(reqPath, m.PathPrefix) {
		return false
	}
	if re := m.CompiledRegex(); re != nil && !re.MatchString(reqPath) {
		return false
	}

	for k, expected := range m.Headers {
		if expected == "*" {
			if len(r.Header.Values(k)) == 0 {
				return false
			}
			continue
		}
		if r.Header.Get(k) != expected {
			return false
		}
	}

	return true
}

// ShouldTrigger decides whether a matched rule should fire based on probability in [0.0, 1.0].
// If randFloat is nil, Go's lock-free math/rand/v2 Float64 is used.
func ShouldTrigger(probability float64, randFloat func() float64) bool {
	if probability <= 0 {
		return false
	}
	if probability >= 1 {
		return true
	}
	if randFloat == nil {
		randFloat = rand.Float64
	}
	return randFloat() < probability
}
