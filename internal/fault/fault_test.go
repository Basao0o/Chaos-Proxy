package fault_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/fault"
)

func newResp(body string, hdr map[string]string) *http.Response {
	h := http.Header{}
	for k, v := range hdr {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

func patchCfg(patch map[string]any) *config.JSONOverrideFault {
	return &config.JSONOverrideFault{Mode: config.JSONModePatch, Patch: patch}
}

func TestComputeDelayClampsAndNeverGoesNegative(t *testing.T) {
	cfg := &config.LatencyFault{Delay: 100 * time.Millisecond, Jitter: 500 * time.Millisecond}

	if d := fault.ComputeDelay(nil, nil); d != 0 {
		t.Fatalf("nil config must yield 0, got %v", d)
	}
	// rand=0 -> offset -jitter -> 100ms-500ms < 0 -> clamped to 0.
	if d := fault.ComputeDelay(cfg, func() float64 { return 0 }); d != 0 {
		t.Fatalf("expected clamp to 0, got %v", d)
	}
	// rand=0.5 -> zero offset.
	if d := fault.ComputeDelay(cfg, func() float64 { return 0.5 }); d != 100*time.Millisecond {
		t.Fatalf("expected exactly 100ms, got %v", d)
	}
	if d := fault.ComputeDelay(cfg, func() float64 { return 0.999999 }); d <= 100*time.Millisecond || d > 600*time.Millisecond {
		t.Fatalf("delay out of expected range: %v", d)
	}
}

func TestApplyLatencyReturnsPromptlyWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := fault.ApplyLatency(ctx, &config.LatencyFault{Delay: 5 * time.Second}, nil)
	if err == nil {
		t.Fatal("expected context error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("latency fault ignored cancellation, blocked for %v", elapsed)
	}
}

func TestWriteStatusDefaultsAndCustomBodies(t *testing.T) {
	rec := httptest.NewRecorder()
	if code := fault.WriteStatus(rec, &config.StatusFault{Code: 503}); code != 503 || rec.Code != 503 {
		t.Fatalf("expected 503, got %d / %d", code, rec.Code)
	}
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("default body must be valid JSON, got %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Fatalf("expected JSON content type, got %q", ct)
	}

	rec = httptest.NewRecorder()
	fault.WriteStatus(rec, &config.StatusFault{
		Code:    429,
		Headers: map[string]string{"Retry-After": "7"},
		Body:    "slow down",
	})
	if rec.Header().Get("Retry-After") != "7" {
		t.Fatal("custom header lost")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("plain body should be text/plain, got %q", ct)
	}
}

func TestWriteReplacedJSONHandlesStringMapAndUnmarshalableBodies(t *testing.T) {
	rec := httptest.NewRecorder()
	code, err := fault.WriteReplacedJSON(rec, &config.JSONOverrideFault{Mode: config.JSONModeReplace, Body: `{"x":1}`})
	if err != nil || code != 200 || strings.TrimSpace(rec.Body.String()) != `{"x":1}` {
		t.Fatalf("string body: code=%d err=%v body=%q", code, err, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	code, err = fault.WriteReplacedJSON(rec, &config.JSONOverrideFault{
		Mode: config.JSONModeReplace, StatusCode: 201,
		Body: map[any]any{"nested": map[any]any{"k": "v"}},
	})
	if err != nil || code != 201 || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("yaml-style map body: code=%d err=%v body=%q", code, err, rec.Body.String())
	}

	// A channel cannot be marshaled: must return an error, never panic.
	rec = httptest.NewRecorder()
	if _, err := fault.WriteReplacedJSON(rec, &config.JSONOverrideFault{Mode: config.JSONModeReplace, Body: make(chan int)}); err == nil {
		t.Fatal("expected marshal error for unsupported body type")
	}
}

func TestAbortConnectionWithoutHijackerReturnsErrorInsteadOfPanicking(t *testing.T) {
	rec := httptest.NewRecorder() // does not implement http.Hijacker
	if err := fault.AbortConnection(rec, &config.AbortFault{Mode: config.AbortModeTCPRST}); err == nil {
		t.Fatal("expected error when writer cannot be hijacked")
	}
}

func TestPatchUpstreamResponseNeverCorruptsUnpatchablePayloads(t *testing.T) {
	cases := []struct {
		name string
		body string
		hdr  map[string]string
	}{
		{"html", "<html>broken", nil},
		{"empty body", "", nil},
		{"scalar number", "42", nil},
		{"json null", "null", nil},
		{"array of scalars", "[1,2,3]", nil},
		{"truncated json", `{"a":`, nil},
		{"fake gzip", "definitely not gzip", map[string]string{"Content-Encoding": "gzip"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := newResp(tc.body, tc.hdr)
			mutated, preview, err := fault.PatchUpstreamResponseWithPreview(resp, patchCfg(map[string]any{"chaos": true}))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if mutated || preview != "" {
				t.Fatalf("payload must not be reported as mutated (mutated=%v preview=%q)", mutated, preview)
			}
			if got := readAll(t, resp); got != tc.body {
				t.Fatalf("body was altered: want %q got %q", tc.body, got)
			}
		})
	}
}

func TestPatchUpstreamResponseNilAndEmptyPatchAreNoOps(t *testing.T) {
	if m, err := fault.PatchUpstreamResponse(nil, patchCfg(map[string]any{"a": 1})); m || err != nil {
		t.Fatal("nil response must be a no-op")
	}
	resp := newResp(`{"a":1}`, nil)
	if m, err := fault.PatchUpstreamResponse(resp, nil); m || err != nil {
		t.Fatal("nil config must be a no-op")
	}
	if m, err := fault.PatchUpstreamResponse(resp, patchCfg(nil)); m || err != nil {
		t.Fatal("empty patch must be a no-op")
	}
	if got := readAll(t, resp); got != `{"a":1}` {
		t.Fatalf("body must remain readable and untouched, got %q", got)
	}
}

func TestPatchUpstreamResponseDeepMergesObjectsAndArrays(t *testing.T) {
	resp := newResp(`{"user":{"name":"ann","age":30},"tags":["x"]}`, nil)
	mutated, preview, err := fault.PatchUpstreamResponseWithPreview(resp, patchCfg(map[string]any{
		"user": map[string]any{"age": 99},
	}))
	if err != nil || !mutated {
		t.Fatalf("expected mutation, got mutated=%v err=%v", mutated, err)
	}
	if !strings.Contains(preview, `"age":30`) {
		t.Fatalf("preview should hold the original payload, got %q", preview)
	}
	body := readAll(t, resp)
	var out map[string]map[string]any
	_ = json.Unmarshal([]byte(body), &struct{}{})
	var generic map[string]any
	if err := json.Unmarshal([]byte(body), &generic); err != nil {
		t.Fatalf("patched body is not valid JSON: %v", err)
	}
	_ = out
	user := generic["user"].(map[string]any)
	if user["age"] != float64(99) || user["name"] != "ann" {
		t.Fatalf("deep merge lost or failed to override fields: %+v", user)
	}
	if resp.ContentLength != int64(len(body)) {
		t.Fatalf("Content-Length not updated: %d vs %d", resp.ContentLength, len(body))
	}

	arr := newResp(`[{"a":1},{"a":2},"skip-me"]`, nil)
	if m, err := fault.PatchUpstreamResponse(arr, patchCfg(map[string]any{"chaos": true})); err != nil || !m {
		t.Fatalf("array of mixed items should patch object entries: m=%v err=%v", m, err)
	}
	if got := readAll(t, arr); strings.Count(got, `"chaos":true`) != 2 {
		t.Fatalf("expected both objects patched, got %s", got)
	}
}
