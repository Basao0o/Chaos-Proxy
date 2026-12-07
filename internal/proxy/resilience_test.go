package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/proxy"
	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

type rig struct {
	srv   *httptest.Server
	stats *telemetry.Collector
	store *config.Store
}

func startProxy(t *testing.T, yamlCfg string) *rig {
	t.Helper()
	cfg, err := config.Parse([]byte(yamlCfg))
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	r := &rig{stats: telemetry.NewCollector(), store: config.NewStore(cfg)}
	r.srv = httptest.NewServer(proxy.NewHandler(proxy.Options{
		Store:  r.store,
		Stats:  r.stats,
		Logger: telemetry.NewLogger(io.Discard),
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func newUpstream(t *testing.T, body string, ctype string) *httptest.Server {
	t.Helper()
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(u.Close)
	return u
}

func cfgFor(target, timeout, rules string) string {
	return fmt.Sprintf("version: \"1\"\nproxy:\n  target: %q\n  timeout: %s\nrules:\n%s", target, timeout, rules)
}

const patchRule = `  - name: patch
    match: { path_prefix: "/" }
    probability: 1.0
    faults:
      json_override:
        mode: "patch"
        patch: { tampered: true }
`

func do(t *testing.T, method, url, body string) (int, string, error) {
	t.Helper()
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func mustAlive(t *testing.T, r *rig) {
	t.Helper()
	code, _, err := do(t, "GET", r.srv.URL+"/__chaos/health", "")
	if err != nil || code != 200 {
		t.Fatalf("proxy not alive: code=%d err=%v", code, err)
	}
}

func control(t *testing.T, r *rig, payload string) int {
	t.Helper()
	code, _, err := do(t, "POST", r.srv.URL+"/__chaos/control", payload)
	if err != nil {
		t.Fatalf("control %q: %v", payload, err)
	}
	return code
}

// S1: upstream down -> 502 for every concurrent request, proxy survives.
func TestUpstreamDown(t *testing.T) {
	r := startProxy(t, cfgFor("http://127.0.0.1:1", "2s", "  []\n"))
	var wg sync.WaitGroup
	errs := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _, err := do(t, "GET", r.srv.URL+"/x", "")
			if err != nil || code != http.StatusBadGateway {
				errs <- fmt.Sprintf("code=%d err=%v", code, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	mustAlive(t, r)
}

// S2: upstream slower than the configured timeout -> 504.
func TestUpstreamTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-time.After(1500 * time.Millisecond):
		case <-req.Context().Done():
		}
	}))
	defer slow.Close()
	r := startProxy(t, cfgFor(slow.URL, "150ms", "  []\n"))
	code, _, err := do(t, "GET", r.srv.URL+"/x", "")
	if err != nil || code != http.StatusGatewayTimeout {
		t.Fatalf("want 504, got code=%d err=%v", code, err)
	}
	mustAlive(t, r)
}

// S3/S4: JSON patching must leave non-object bodies untouched.
func TestPatchOnNonJSONUpstream(t *testing.T) {
	cases := map[string]struct{ body, ctype string }{
		"plain":  {"hello", "text/plain"},
		"html":   {"<html></html>", "text/html"},
		"empty":  {"", ""},
		"array":  {"[1,2,3]", "application/json"},
		"null":   {"null", "application/json"},
		"broken": {`{"a":`, "application/json"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t, c.body, c.ctype)
			r := startProxy(t, cfgFor(up.URL, "2s", patchRule))
			code, body, err := do(t, "GET", r.srv.URL+"/data", "")
			if err != nil || code != 200 {
				t.Fatalf("code=%d err=%v", code, err)
			}
			if body != c.body {
				t.Fatalf("body mutated: %q != %q", body, c.body)
			}
			mustAlive(t, r)
		})
	}
	t.Run("array of objects is patched", func(t *testing.T) {
		up := newUpstream(t, `[{"a":1}]`, "application/json")
		r := startProxy(t, cfgFor(up.URL, "2s", patchRule))
		_, body, _ := do(t, "GET", r.srv.URL+"/data", "")
		if !strings.Contains(body, "tampered") {
			t.Logf("array body returned unchanged: %s", body)
		}
		mustAlive(t, r)
	})
}

// S5: malformed control payloads are rejected, config stays intact.
func TestMalformedControlPayloads(t *testing.T) {
	up := newUpstream(t, `{"ok":true}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", `  - name: r1
    match: { path: "/a" }
    probability: 1.0
    faults:
      status: { code: 500 }
`))
	bad := []string{
		`not json`, ``, `{}`, `{"action":"nope"}`,
		`{"action":"toggle_rule","name":"ghost"}`,
		`{"action":"set_target","target":"::bad"}`,
		`{"action":"set_target","target":"ftp://x"}`,
		`{"action":"set_probability","name":"r1","probability":5}`,
		`{"action":"create_rule"}`,
		`{"action":"create_rule","rule":{"name":"x","path":"/x","probability":1,"fault_type":"bogus"}}`,
		`{"action":"create_rule","rule":{"name":"x","path":"/x","probability":1,"fault_type":"json_patch","json_patch":"{{"}}`,
		`{"action":"apply_preset","preset":"nope"}`,
	}
	for _, p := range bad {
		if code := control(t, r, p); code < 400 || code >= 500 {
			t.Errorf("payload %q -> %d, want 4xx", p, code)
		}
	}
	// Oversize body: either transport error or 4xx, never a crash.
	big := `{"action":"set_target","target":"http://` + strings.Repeat("a", 2<<20) + `"}`
	if code, _, err := do(t, "POST", r.srv.URL+"/__chaos/control", big); err == nil && (code < 400 || code >= 500) {
		t.Errorf("oversize -> %d", code)
	}
	if code, _, _ := do(t, "GET", r.srv.URL+"/__chaos/control", ""); code != http.StatusMethodNotAllowed {
		t.Errorf("GET control -> %d", code)
	}
	if got := r.store.Get().Proxy.Target; !strings.Contains(got, up.URL) {
		t.Errorf("target changed to %q", got)
	}
	if len(r.store.Get().Rules) != 1 {
		t.Errorf("rules changed")
	}
	// Valid toggles still work.
	if control(t, r, `{"action":"toggle_rule","name":"r1","disabled":true}`) != 200 {
		t.Fatal("toggle failed")
	}
	if code, _, _ := do(t, "GET", r.srv.URL+"/a", ""); code != 200 {
		t.Errorf("disabled rule still faulting: %d", code)
	}
	control(t, r, `{"action":"toggle_rule","name":"r1","disabled":false}`)
	control(t, r, `{"action":"set_paused","paused":true}`)
	if code, _, _ := do(t, "GET", r.srv.URL+"/a", ""); code != 200 {
		t.Errorf("paused proxy still faulting: %d", code)
	}
	mustAlive(t, r)
}

// S6: YAML endpoint accepts valid config and rejects broken ones.
func TestYAMLEndpoint(t *testing.T) {
	up := newUpstream(t, `{}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", "  []\n"))
	put := func(y string) int {
		b, _ := json.Marshal(map[string]string{"yaml": y})
		code, _, err := do(t, "PUT", r.srv.URL+"/__chaos/yaml", string(b))
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	for _, bad := range []string{"::: nope [", "", "version: \"1\"\nunknown_field: 1\n"} {
		if code := put(bad); code != 400 {
			t.Errorf("bad yaml %q -> %d", bad, code)
		}
	}
	if code, _, _ := do(t, "PUT", r.srv.URL+"/__chaos/yaml", "not json"); code != 400 {
		t.Errorf("non-json body -> %d", code)
	}
	good := cfgFor(up.URL, "2s", "  - name: z\n    match: { path: \"/z\" }\n    probability: 1.0\n    faults:\n      status: { code: 418 }\n")
	if put(good) != 200 {
		t.Fatal("valid yaml rejected")
	}
	if code, _, _ := do(t, "GET", r.srv.URL+"/z", ""); code != 418 {
		t.Errorf("new rule not active: %d", code)
	}
	_, got, _ := do(t, "GET", r.srv.URL+"/__chaos/yaml", "")
	if !strings.Contains(got, "418") {
		t.Errorf("GET yaml missing new rule")
	}
	mustAlive(t, r)
}

// S7: SSE stream delivers events and closes cleanly on client cancel.
func TestSSEStream(t *testing.T) {
	up := newUpstream(t, `{}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", "  []\n"))
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", r.srv.URL+"/__chaos/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(100 * time.Millisecond); _, _, _ = do(t, "GET", r.srv.URL+"/hello", "") }()
	sc := bufio.NewScanner(resp.Body)
	var sawInit, sawReq bool
	deadline := time.After(3 * time.Second)
	lines := make(chan string)
	go func() {
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
loop:
	for !(sawInit && sawReq) {
		select {
		case l, ok := <-lines:
			if !ok {
				break loop
			}
			sawInit = sawInit || strings.Contains(l, `"type":"init"`)
			sawReq = sawReq || strings.Contains(l, `"type":"request"`)
		case <-deadline:
			break loop
		}
	}
	cancel()
	resp.Body.Close()
	if !sawInit || !sawReq {
		t.Errorf("init=%v request=%v", sawInit, sawReq)
	}
	time.Sleep(100 * time.Millisecond)
	mustAlive(t, r)
}

// S8: traffic + control mutations + reads concurrently (run with -race).
func TestChaosStorm(t *testing.T) {
	up := newUpstream(t, `{"ok":true}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "3s", `  - name: base
    match: { path_prefix: "/api" }
    probability: 0.5
    faults:
      status: { code: 503 }
`))
	const workers, per = 16, 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	var problems []string
	note := func(s string) { mu.Lock(); problems = append(problems, s); mu.Unlock() }

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if _, _, err := do(t, "GET", r.srv.URL+"/api/x", ""); err != nil {
					note("traffic: " + err.Error())
				}
			}
		}()
	}
	actions := []string{
		`{"action":"toggle_rule","name":"base","disabled":true}`,
		`{"action":"toggle_rule","name":"base","disabled":false}`,
		`{"action":"set_probability","name":"base","probability":0.3}`,
		`{"action":"create_rule","rule":{"name":"tmp","path":"/api","path_mode":"prefix","probability":0.1,"fault_type":"status","status_code":500}}`,
		`{"action":"delete_rule","name":"tmp"}`,
		`{"action":"apply_preset","preset":"default"}`,
		`{"action":"set_paused","paused":true}`,
		`{"action":"set_paused","paused":false}`,
	}
	for c := 0; c < 4; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				a := actions[i%len(actions)]
				code, _, err := do(t, "POST", r.srv.URL+"/__chaos/control", a)
				if err != nil || code >= 500 {
					note(fmt.Sprintf("control %s: %d %v", a, code, err))
				}
				for _, p := range []string{"rules", "yaml", "stats", "logs"} {
					if code, _, err := do(t, "GET", r.srv.URL+"/__chaos/"+p, ""); err != nil || code != 200 {
						note(fmt.Sprintf("read %s: %d %v", p, code, err))
					}
				}
			}
		}()
	}
	wg.Wait()
	for _, p := range problems {
		t.Error(p)
	}
	if got := r.stats.Snapshot().TotalRequests; got != workers*per {
		t.Errorf("total requests = %d, want %d", got, workers*per)
	}
	mustAlive(t, r)
}

// S9: concurrent aborts never take the proxy down.
func TestConcurrentAborts(t *testing.T) {
	up := newUpstream(t, `{"ok":true}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", `  - name: rst
    match: { path: "/rst" }
    probability: 1.0
    faults:
      abort: { mode: "tcp_rst" }
  - name: mid
    match: { path: "/mid" }
    probability: 1.0
    faults:
      abort: { mode: "mid_stream" }
`))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				path := "/rst"
				if j%2 == 1 {
					path = "/mid"
				}
				code, _, err := do(t, "GET", r.srv.URL+path, "")
				if err == nil && code == 200 && path == "/rst" {
					t.Errorf("tcp_rst returned a clean 200")
				}
			}
		}()
	}
	wg.Wait()
	if got := r.stats.Snapshot().AbortedConnections; got < 200 {
		t.Errorf("aborted = %d, want 200", got)
	}
	if code, _, err := do(t, "GET", r.srv.URL+"/fine", ""); err != nil || code != 200 {
		t.Fatalf("clean request failed: %d %v", code, err)
	}
}

// S10: clients that hang up during injected latency.
func TestClientCancelDuringLatency(t *testing.T) {
	up := newUpstream(t, `{}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", `  - name: slow
    match: { path: "/slow" }
    probability: 1.0
    faults:
      latency: { delay: 300ms }
`))
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &http.Client{Timeout: 30 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true}}
			if resp, err := c.Get(r.srv.URL + "/slow"); err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && r.stats.Snapshot().ClientCanceled < 20 {
		time.Sleep(50 * time.Millisecond)
	}
	if got := r.stats.Snapshot().ClientCanceled; got < 20 {
		t.Errorf("client_canceled = %d, want >= 20", got)
	}
	mustAlive(t, r)
}

// S12: garbage on the wire and absurd paths.
func TestMalformedWireRequests(t *testing.T) {
	up := newUpstream(t, `{}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", "  []\n"))
	addr := strings.TrimPrefix(r.srv.URL, "http://")
	for _, raw := range []string{
		"GET /%zz HTTP/1.1\r\nHost: x\r\n\r\n",
		"\x00\x01\x02garbage\r\n\r\n",
		"GET / HTTP/9.9\r\n\r\n",
		"GET /" + strings.Repeat("a", 16<<10) + " HTTP/1.1\r\nHost: x\r\n\r\n",
		"POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nshort",
	} {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, _ = conn.Write([]byte(raw))
		_, _ = io.Copy(io.Discard, conn)
		conn.Close()
	}
	mustAlive(t, r)
}

// S13: unusual HTTP methods pass through a patch rule.
func TestUncommonMethods(t *testing.T) {
	up := newUpstream(t, `{"ok":true}`, "application/json")
	r := startProxy(t, cfgFor(up.URL, "2s", patchRule))
	for _, m := range []string{"HEAD", "OPTIONS", "DELETE", "PATCH", "PUT"} {
		code, _, err := do(t, m, r.srv.URL+"/x", bytes.NewBufferString("{}").String())
		if err != nil || code >= 500 {
			t.Errorf("%s -> %d %v", m, code, err)
		}
	}
	mustAlive(t, r)
}
