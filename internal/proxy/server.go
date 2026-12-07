package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/dashboard"
	"github.com/chaos-proxy/chaos-proxy/internal/fault"
	"github.com/chaos-proxy/chaos-proxy/internal/matcher"
	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

const maxPreviewBytes = 3072

type ctxKey struct{}

type requestState struct {
	targetURL   *url.URL
	ruleName    string
	jsonPatch   *config.JSONOverrideFault
	mutated     bool
	origPreview string
	canceled    bool
}

// Options configures optional dependencies for Handler.
type Options struct {
	Store      *config.Store
	Stats      *telemetry.Collector
	Logger     *telemetry.Logger
	ConfigPath string
	Transport  http.RoundTripper
	RandFloat  func() float64
}

// Handler is the core HTTP handler orchestrating chaos fault injection and reverse proxying.
type Handler struct {
	store      *config.Store
	baseline   *config.Config
	stats      *telemetry.Collector
	logger     *telemetry.Logger
	configPath string
	randFloat  func() float64
	revProxy   *httputil.ReverseProxy
	uiHandler  http.Handler

	controlMu    sync.Mutex
	chaosPaused  atomic.Bool
	activePreset atomic.Value // string
}

// NewHandler constructs a Chaos Proxy HTTP handler.
func NewHandler(opts Options) *Handler {
	if opts.Stats == nil {
		opts.Stats = telemetry.NewCollector()
	}
	if opts.Logger == nil {
		opts.Logger = telemetry.NewLogger(nil)
	}
	if opts.RandFloat == nil {
		opts.RandFloat = rand.Float64
	}
	transport := opts.Transport
	if transport == nil {
		transport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}

	var initialBaseline *config.Config
	if opts.Store != nil && opts.Store.Get() != nil {
		if cloned, err := opts.Store.Get().CloneRaw(); err == nil {
			_ = config.ValidateAndCompile(cloned)
			initialBaseline = cloned
		}
	}

	h := &Handler{
		store:      opts.Store,
		baseline:   initialBaseline,
		stats:      opts.Stats,
		logger:     opts.Logger,
		configPath: opts.ConfigPath,
		randFloat:  opts.RandFloat,
		uiHandler:  dashboard.NewHandler("/__chaos/ui"),
	}
	h.activePreset.Store("default")

	h.revProxy = &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			st, _ := pr.In.Context().Value(ctxKey{}).(*requestState)
			if st == nil || st.targetURL == nil {
				return
			}
			pr.SetURL(st.targetURL)
			pr.Out.Host = st.targetURL.Host
			pr.SetXForwarded()
			if st.jsonPatch != nil {
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			st, _ := resp.Request.Context().Value(ctxKey{}).(*requestState)
			if st == nil || st.jsonPatch == nil {
				return nil
			}
			mutated, origPreview, err := fault.PatchUpstreamResponseWithPreview(resp, st.jsonPatch)
			if err != nil {
				return err
			}
			st.mutated = mutated
			st.origPreview = origPreview
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			st, _ := r.Context().Value(ctxKey{}).(*requestState)
			if errors.Is(r.Context().Err(), context.Canceled) {
				if st != nil {
					st.canceled = true
				}
				return
			}
			code := http.StatusBadGateway
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(r.Context().Err(), context.DeadlineExceeded) {
				code = http.StatusGatewayTimeout
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("X-Chaos-Proxy", "upstream-error")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":  "upstream_error",
				"status": code,
				"detail": err.Error(),
			})
		},
	}

	return h
}

// ServeHTTP intercepts incoming HTTP requests, serves internal telemetry & React UI endpoints,
// evaluates chaos rules, injects faults, or proxies traffic to the target upstream.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__chaos") {
		h.serveChaosInternal(w, r)
		return
	}

	start := time.Now()
	cfg := h.store.Get()

	ev := telemetry.Event{
		Timestamp:      start,
		Method:         r.Method,
		Path:           r.URL.Path,
		Query:          r.URL.RawQuery,
		RemoteAddr:     r.RemoteAddr,
		RequestHeaders: captureSafeHeaders(r.Header),
	}

	var rule *config.Rule
	if !h.chaosPaused.Load() {
		rule = matcher.FindMatchingRule(cfg.Rules, r)
		if rule != nil {
			ev.RuleMatched = true
			ev.RuleName = rule.Name
			ev.Triggered = matcher.ShouldTrigger(rule.Probability, h.randFloat)
		}
	}

	rec := &responseRecorder{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
		previewLimit:   maxPreviewBytes,
	}

	if ev.Triggered {
		// 1. Optional latency fault (can be combined with any terminal fault or upstream proxy).
		if rule.Faults.Latency != nil {
			slept, err := fault.ApplyLatency(r.Context(), rule.Faults.Latency, h.randFloat)
			ev.AddedLatency = slept
			if err != nil {
				ev.Canceled = true
				ev.Duration = time.Since(start)
				h.finalize(ev)
				return
			}
		}

		// 2. Connection abort fault (TCP RST or mid-stream truncation).
		if rule.Faults.Abort != nil {
			if err := fault.AbortConnection(w, rule.Faults.Abort); err != nil {
				h.logger.Errorf("abort connection failed on %s: %v", r.URL.Path, err)
			}
			ev.Aborted = true
			ev.AbortMode = rule.Faults.Abort.Mode
			ev.Duration = time.Since(start)
			h.finalize(ev)
			return
		}

		// 3. Synthetic HTTP status error fault (500, 429, 503, etc.).
		if rule.Faults.Status != nil {
			ev.StatusCode = fault.WriteStatus(rec, rule.Faults.Status)
			ev.StatusFault = true
			ev.ResponsePreview = rec.PreviewString()
			ev.Duration = time.Since(start)
			h.finalize(ev)
			return
		}

		// 4. Static JSON replacement fault (short-circuits upstream).
		if rule.Faults.JSONOverride != nil && rule.Faults.JSONOverride.Mode == config.JSONModeReplace {
			code, err := fault.WriteReplacedJSON(rec, rule.Faults.JSONOverride)
			if err != nil {
				h.logger.Errorf("json replace failed on %s: %v", r.URL.Path, err)
				http.Error(rec, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
				ev.StatusCode = http.StatusInternalServerError
			} else {
				ev.StatusCode = code
				ev.JSONMutated = true
				ev.JSONMode = config.JSONModeReplace
			}
			ev.ResponsePreview = rec.PreviewString()
			ev.Duration = time.Since(start)
			h.finalize(ev)
			return
		}
	}

	// Forward to upstream via ReverseProxy (with optional JSON patch in ModifyResponse).
	st := &requestState{
		targetURL: cfg.Proxy.TargetURL(),
	}
	if ev.Triggered && rule.Faults.JSONOverride != nil && rule.Faults.JSONOverride.Mode == config.JSONModePatch {
		st.ruleName = rule.Name
		st.jsonPatch = rule.Faults.JSONOverride
	}

	proxyCtx := context.WithValue(r.Context(), ctxKey{}, st)
	var cancel context.CancelFunc
	if cfg.Proxy.Timeout > 0 {
		proxyCtx, cancel = context.WithTimeout(proxyCtx, cfg.Proxy.Timeout)
		defer cancel()
	}

	h.revProxy.ServeHTTP(rec, r.WithContext(proxyCtx))

	ev.StatusCode = rec.statusCode
	ev.Canceled = st.canceled
	if st.mutated {
		ev.JSONMutated = true
		ev.JSONMode = config.JSONModePatch
		ev.OriginalPreview = st.origPreview
	}
	ev.ResponsePreview = rec.PreviewString()
	ev.Duration = time.Since(start)
	h.finalize(ev)
}

func (h *Handler) finalize(ev telemetry.Event) {
	h.stats.Record(ev)
	h.logger.LogEvent(ev)
}

func captureSafeHeaders(hdr http.Header) map[string]string {
	if len(hdr) == 0 {
		return nil
	}
	out := make(map[string]string)
	for k, vals := range hdr {
		if len(vals) == 0 {
			continue
		}
		lower := strings.ToLower(k)
		if lower == "authorization" || lower == "cookie" || lower == "x-api-key" {
			out[k] = "[REDACTED]"
			continue
		}
		if strings.HasPrefix(lower, "x-") || lower == "content-type" || lower == "accept" || lower == "user-agent" {
			out[k] = vals[0]
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// responseRecorder captures status code and a bounded UTF-8 response preview while preserving Hijacker/Flusher.
type responseRecorder struct {
	http.ResponseWriter
	statusCode   int
	wroteHeader  bool
	previewBuf   bytes.Buffer
	previewLimit int
	truncated    bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.statusCode = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
	}
	if r.previewLimit > 0 && r.previewBuf.Len() < r.previewLimit {
		rem := r.previewLimit - r.previewBuf.Len()
		if len(b) > rem {
			r.previewBuf.Write(b[:rem])
			r.truncated = true
		} else {
			r.previewBuf.Write(b)
		}
	}
	return r.ResponseWriter.Write(b)
}

func (r *responseRecorder) PreviewString() string {
	raw := r.previewBuf.Bytes()
	if len(raw) == 0 {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(r.Header().Get("Content-Encoding")), "gzip") && !r.truncated {
		if gz, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
			if decoded, readErr := io.ReadAll(io.LimitReader(gz, int64(r.previewLimit))); readErr == nil {
				raw = decoded
			}
			_ = gz.Close()
		}
	}
	if !utf8.Valid(raw) {
		return "[binary payload]"
	}
	s := strings.TrimSpace(string(raw))
	if r.truncated {
		return s + "…"
	}
	return s
}

func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying ResponseWriter does not implement http.Hijacker")
	}
	return hj.Hijack()
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
