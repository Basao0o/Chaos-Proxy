package matcher_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/matcher"
)

func TestFindMatchingRule(t *testing.T) {
	cfg, err := config.Parse([]byte(`
proxy:
  target: "https://example.com"
rules:
  - name: "header-force"
    match:
      headers:
        X-Chaos: "yes"
        X-Request-Id: "*"
    probability: 1.0
    faults: { status: { code: 503 } }
  - name: "exact-posts"
    match:
      methods: ["POST"]
      path: "/v1/posts"
    probability: 1.0
    faults: { status: { code: 429 } }
  - name: "regex-comments"
    match:
      methods: ["GET"]
      path_regex: "^/v1/posts/[0-9]+/comments$"
    probability: 1.0
    faults: { status: { code: 500 } }
  - name: "prefix-v1"
    match:
      path_prefix: "/v1/"
    probability: 1.0
    faults: { latency: { delay: 10ms } }
`))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	t.Run("header exact and wildcard match wins first", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/anything", nil)
		req.Header.Set("X-Chaos", "yes")
		req.Header.Set("X-Request-Id", "req-123")
		r := matcher.FindMatchingRule(cfg.Rules, req)
		if r == nil || r.Name != "header-force" {
			t.Fatalf("expected header-force, got %+v", r)
		}
	})

	t.Run("exact method and path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/posts", nil)
		r := matcher.FindMatchingRule(cfg.Rules, req)
		if r == nil || r.Name != "exact-posts" {
			t.Fatalf("expected exact-posts, got %+v", r)
		}
	})

	t.Run("regex path match", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/posts/42/comments", nil)
		r := matcher.FindMatchingRule(cfg.Rules, req)
		if r == nil || r.Name != "regex-comments" {
			t.Fatalf("expected regex-comments, got %+v", r)
		}
	})

	t.Run("fallback prefix match", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/v1/users/9", nil)
		r := matcher.FindMatchingRule(cfg.Rules, req)
		if r == nil || r.Name != "prefix-v1" {
			t.Fatalf("expected prefix-v1, got %+v", r)
		}
	})

	t.Run("no match returns nil", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		if r := matcher.FindMatchingRule(cfg.Rules, req); r != nil {
			t.Fatalf("expected nil, got %+v", r)
		}
	})
}

func TestShouldTrigger(t *testing.T) {
	if matcher.ShouldTrigger(0.0, func() float64 { return 0.0 }) {
		t.Fatal("probability 0.0 must never trigger")
	}
	if !matcher.ShouldTrigger(1.0, func() float64 { return 0.99999 }) {
		t.Fatal("probability 1.0 must always trigger")
	}
	if !matcher.ShouldTrigger(0.3, func() float64 { return 0.29 }) {
		t.Fatal("expected 0.29 < 0.30 to trigger")
	}
	if matcher.ShouldTrigger(0.3, func() float64 { return 0.30 }) {
		t.Fatal("expected 0.30 < 0.30 to not trigger")
	}
}
