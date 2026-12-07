package proxy_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/proxy"
	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

func TestChaosProxyEndToEnd(t *testing.T) {
	var upstreamHits atomic.Int64

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"query": r.URL.RawQuery,
			})
		case "/todos/1":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        1,
				"title":     "Original title",
				"completed": false,
				"meta":      map[string]any{"source": "upstream", "version": 1},
			})
		case "/gzipped":
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			_, _ = gz.Write([]byte(`{"id":99,"status":"clean"}`))
			_ = gz.Close()
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(buf.Bytes())
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"default":true}`))
		}
	}))
	defer upstream.Close()

	yamlCfg := fmt.Sprintf(`
version: "1"
proxy:
  target: %q
  timeout: 5s
rules:
  - name: "latency-only"
    match:
      path: "/slow"
    probability: 1.0
    faults:
      latency:
        delay: 120ms

  - name: "rate-limit-429"
    match:
      methods: ["POST"]
      path: "/payments"
    probability: 1.0
    faults:
      status:
        code: 429
        headers:
          Retry-After: "7"
        body: '{"error":"rate_limited"}'

  - name: "abort-rst"
    match:
      path: "/drop-rst"
    probability: 1.0
    faults:
      abort:
        mode: "tcp_rst"

  - name: "abort-mid"
    match:
      path: "/drop-mid"
    probability: 1.0
    faults:
      abort:
        mode: "mid_stream"

  - name: "patch-todo"
    match:
      path: "/todos/1"
    probability: 1.0
    faults:
      json_override:
        mode: "patch"
        patch:
          completed: true
          meta:
            corrupted: true

  - name: "patch-gzip"
    match:
      path: "/gzipped"
    probability: 1.0
    faults:
      json_override:
        mode: "patch"
        patch:
          status: "tampered"

  - name: "replace-static"
    match:
      path: "/mock"
    probability: 1.0
    faults:
      json_override:
        mode: "replace"
        status_code: 201
        body:
          mocked: true
`, upstream.URL)

	cfg, err := config.Parse([]byte(yamlCfg))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	stats := telemetry.NewCollector()
	logger := telemetry.NewLogger(io.Discard)
	store := config.NewStore(cfg)

	chaosSrv := httptest.NewServer(proxy.NewHandler(proxy.Options{
		Store:  store,
		Stats:  stats,
		Logger: logger,
	}))
	defer chaosSrv.Close()

	client := &http.Client{Timeout: 3 * time.Second}

	t.Run("pass-through preserves query parameters", func(t *testing.T) {
		resp, err := client.Get(chaosSrv.URL + "/ok?page=2")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var data map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		if data["query"] != "page=2" {
			t.Fatalf("expected query='page=2', got %v", data["query"])
		}
	})

	t.Run("latency fault adds delay and respects client cancellation", func(t *testing.T) {
		start := time.Now()
		resp, err := client.Get(chaosSrv.URL + "/slow")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
			t.Fatalf("expected >=100ms delay, got %v", elapsed)
		}

		// Now cancel client after 25ms -> upstream must NOT be hit.
		beforeHits := upstreamHits.Load()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, chaosSrv.URL+"/slow", nil)
		_, err = client.Do(req)
		if err == nil {
			t.Fatal("expected context deadline exceeded error")
		}
		time.Sleep(40 * time.Millisecond)
		if afterHits := upstreamHits.Load(); afterHits != beforeHits {
			t.Fatalf("expected canceled request not to hit upstream (before=%d, after=%d)", beforeHits, afterHits)
		}
	})

	t.Run("status fault returns 429 with Retry-After without hitting upstream", func(t *testing.T) {
		beforeHits := upstreamHits.Load()
		resp, err := client.Post(chaosSrv.URL+"/payments", "application/json", bytes.NewReader([]byte(`{}`)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected 429, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Retry-After"); got != "7" {
			t.Fatalf("expected Retry-After=7, got %q", got)
		}
		if upstreamHits.Load() != beforeHits {
			t.Fatal("status fault should short-circuit before upstream")
		}
	})

	t.Run("abort tcp_rst drops connection before HTTP headers", func(t *testing.T) {
		_, err := client.Get(chaosSrv.URL + "/drop-rst")
		if err == nil {
			t.Fatal("expected transport error on tcp_rst abort, got nil")
		}
	})

	t.Run("abort mid_stream delivers HTTP 200 headers then unexpected EOF on body", func(t *testing.T) {
		resp, err := client.Get(chaosSrv.URL + "/drop-mid")
		if err != nil {
			t.Fatalf("expected initial HTTP 200 headers before mid-stream cut, got err: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200 before cut, got %d", resp.StatusCode)
		}
		_, readErr := io.ReadAll(resp.Body)
		if !errors.Is(readErr, io.ErrUnexpectedEOF) && readErr == nil {
			t.Fatalf("expected io.ErrUnexpectedEOF reading truncated body, got %v", readErr)
		}
	})

	t.Run("json_override patch deep-merges plain and gzipped upstream JSON", func(t *testing.T) {
		resp, err := client.Get(chaosSrv.URL + "/todos/1")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var todo map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&todo); err != nil {
			t.Fatal(err)
		}
		if todo["completed"] != true || todo["title"] != "Original title" {
			t.Fatalf("unexpected patched todo: %+v", todo)
		}
		meta, _ := todo["meta"].(map[string]any)
		if meta["source"] != "upstream" || meta["corrupted"] != true {
			t.Fatalf("expected deep-merged meta object, got %+v", meta)
		}

		// Verify gzipped upstream response is transparently decompressed and patched.
		gzResp, err := client.Get(chaosSrv.URL + "/gzipped")
		if err != nil {
			t.Fatal(err)
		}
		defer gzResp.Body.Close()
		var gzData map[string]any
		if err := json.NewDecoder(gzResp.Body).Decode(&gzData); err != nil {
			t.Fatal(err)
		}
		if gzData["status"] != "tampered" || gzData["id"] != float64(99) {
			t.Fatalf("unexpected patched gzipped payload: %+v", gzData)
		}
	})

	t.Run("json_override replace short-circuits upstream", func(t *testing.T) {
		beforeHits := upstreamHits.Load()
		resp, err := client.Get(chaosSrv.URL + "/mock")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected 201, got %d", resp.StatusCode)
		}
		if upstreamHits.Load() != beforeHits {
			t.Fatal("replace mode must not contact upstream")
		}
	})

	t.Run("telemetry stats endpoint reports accurate counters", func(t *testing.T) {
		resp, err := client.Get(chaosSrv.URL + "/__chaos/stats")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var snap telemetry.Snapshot
		if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
			t.Fatal(err)
		}
		if snap.TotalRequests == 0 || snap.FaultedRequests == 0 || snap.AbortedConnections < 2 {
			t.Fatalf("unexpected telemetry snapshot: %+v", snap)
		}
	})
}

func TestConcurrentHotSwapRaceSafety(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	makeCfg := func(code int) *config.Config {
		c, err := config.Parse([]byte(fmt.Sprintf(`
proxy:
  target: %q
rules:
  - name: "dynamic-rule"
    match:
      path: "/flaky"
    probability: 0.5
    faults:
      status:
        code: %d
`, upstream.URL, code)))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	store := config.NewStore(makeCfg(500))
	stats := telemetry.NewCollector()
	srv := httptest.NewServer(proxy.NewHandler(proxy.Options{
		Store:  store,
		Stats:  stats,
		Logger: telemetry.NewLogger(io.Discard),
	}))
	defer srv.Close()

	var wg sync.WaitGroup
	// Writer goroutine swapping configs rapidly.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if i%2 == 0 {
				store.Swap(makeCfg(500))
			} else {
				store.Swap(makeCfg(429))
			}
			stats.RecordConfigReload()
		}
	}()

	// 25 concurrent HTTP worker goroutines hitting both /flaky and /__chaos/stats.
	client := &http.Client{Timeout: 2 * time.Second}
	for w := 0; w < 25; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				if resp, err := client.Get(srv.URL + "/flaky"); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				if resp, err := client.Get(srv.URL + "/__chaos/stats"); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
			}
		}()
	}

	wg.Wait()
	if got := stats.Snapshot().TotalRequests; got != 250 {
		t.Fatalf("expected exactly 250 recorded requests under concurrency, got %d", got)
	}
}

func TestInteractiveControlAndBodyPreviews(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"price":100,"status":"ok"}`))
	}))
	defer upstream.Close()

	cfg, err := config.Parse([]byte(fmt.Sprintf(`
proxy:
  target: %q
rules:
  - name: "patch-price"
    match:
      path: "/checkout"
    probability: 1.0
    faults:
      json_override:
        mode: "patch"
        patch:
          price: 9999
`, upstream.URL)))
	if err != nil {
		t.Fatal(err)
	}

	stats := telemetry.NewCollector()
	srv := httptest.NewServer(proxy.NewHandler(proxy.Options{
		Store:  config.NewStore(cfg),
		Stats:  stats,
		Logger: telemetry.NewLogger(io.Discard),
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 2 * time.Second}

	// 1. Verify before/after JSON preview capture.
	resp, err := client.Get(srv.URL + "/checkout")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	logs := stats.Logs()
	if len(logs) != 1 || logs[0].OriginalPreview == "" || logs[0].ResponsePreview == "" {
		t.Fatalf("expected original and mutated previews, got %+v", logs)
	}

	// 2. Global pause disables faults immediately.
	ctrl := func(payload string) {
		t.Helper()
		r, err := client.Post(srv.URL+"/__chaos/control", "application/json", bytes.NewReader([]byte(payload)))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(r.Body)
			t.Fatalf("control failed (%d): %s", r.StatusCode, string(b))
		}
	}

	ctrl(`{"action":"set_paused","paused":true}`)
	resp2, err := client.Get(srv.URL + "/checkout")
	if err != nil {
		t.Fatal(err)
	}
	var cleanBody map[string]any
	_ = json.NewDecoder(resp2.Body).Decode(&cleanBody)
	_ = resp2.Body.Close()
	if cleanBody["price"] != float64(100) {
		t.Fatalf("expected unmutated price 100 while paused, got %+v", cleanBody)
	}

	// 3. Visual create_rule unpauses and breaks new route without YAML.
	ctrl(`{"action":"create_rule","rule":{"method":"POST","path_mode":"exact","path":"/orders","probability":1.0,"fault_type":"status","status_code":429}}`)
	resp3, err := client.Post(srv.URL+"/orders", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 from quick-created rule, got %d", resp3.StatusCode)
	}
}
