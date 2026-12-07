package telemetry

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Collector aggregates lock-free global and per-rule chaos metrics and streams live log events.
type Collector struct {
	startedAt time.Time
	nextID    atomic.Uint64
	hub       *Hub

	totalRequests       atomic.Uint64
	passedRequests      atomic.Uint64
	faultedRequests     atomic.Uint64
	abortedConnections  atomic.Uint64
	statusFaults        atomic.Uint64
	jsonOverrides       atomic.Uint64
	latencyFaults       atomic.Uint64
	totalAddedLatencyMs atomic.Uint64
	clientCanceled      atomic.Uint64
	configReloads       atomic.Uint64
	configReloadErrors  atomic.Uint64

	rules sync.Map // map[string]*ruleCounters
}

type ruleCounters struct {
	matched       atomic.Uint64
	triggered     atomic.Uint64
	latency       atomic.Uint64
	status        atomic.Uint64
	aborted       atomic.Uint64
	jsonOverrides atomic.Uint64
}

// Event describes the outcome of a single HTTP request processed by Chaos Proxy.
type Event struct {
	Timestamp       time.Time
	Method          string
	Path            string
	Query           string
	RemoteAddr      string
	RequestHeaders  map[string]string
	StatusCode      int
	Duration        time.Duration
	RuleName        string
	RuleMatched     bool
	Triggered       bool
	AddedLatency    time.Duration
	StatusFault     bool
	Aborted         bool
	AbortMode       string
	JSONMutated     bool
	JSONMode        string
	Canceled        bool
	ResponsePreview string
	OriginalPreview string
}

// Snapshot is the JSON-serializable view returned by /__chaos/stats.
type Snapshot struct {
	UptimeSeconds       float64                 `json:"uptime_seconds"`
	TotalRequests       uint64                  `json:"total_requests"`
	PassedRequests      uint64                  `json:"passed_requests"`
	FaultedRequests     uint64                  `json:"faulted_requests"`
	LatencyFaults       uint64                  `json:"latency_faults"`
	TotalAddedLatencyMs uint64                  `json:"total_added_latency_ms"`
	StatusFaults        uint64                  `json:"status_faults"`
	AbortedConnections  uint64                  `json:"aborted_connections"`
	JSONOverrides       uint64                  `json:"json_overrides"`
	ClientCanceled      uint64                  `json:"client_canceled"`
	ConfigReloads       uint64                  `json:"config_reloads"`
	ConfigReloadErrors  uint64                  `json:"config_reload_errors"`
	Rules               map[string]RuleSnapshot `json:"rules"`
}

// RuleSnapshot reports counters for an individual chaos rule.
type RuleSnapshot struct {
	Matched       uint64 `json:"matched"`
	Triggered     uint64 `json:"triggered"`
	Latency       uint64 `json:"latency"`
	Status        uint64 `json:"status"`
	Aborted       uint64 `json:"aborted"`
	JSONOverrides uint64 `json:"json_overrides"`
}

// NewCollector creates a new telemetry collector anchored at the current start time.
func NewCollector() *Collector {
	return &Collector{
		startedAt: time.Now(),
		hub:       NewHub(defaultRingCapacity),
	}
}

// Record updates global and per-rule atomic counters and broadcasts the event to live UI subscribers.
func (c *Collector) Record(ev Event) {
	id := c.nextID.Add(1)
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}

	c.totalRequests.Add(1)
	if ev.Canceled {
		c.clientCanceled.Add(1)
	}

	if ev.RuleMatched && ev.RuleName != "" {
		rc := c.getOrCreateRule(ev.RuleName)
		rc.matched.Add(1)
		if ev.Triggered {
			rc.triggered.Add(1)
			if ev.AddedLatency > 0 {
				rc.latency.Add(1)
			}
			if ev.StatusFault {
				rc.status.Add(1)
			}
			if ev.Aborted {
				rc.aborted.Add(1)
			}
			if ev.JSONMutated {
				rc.jsonOverrides.Add(1)
			}
		}
	}

	if !ev.Triggered {
		c.passedRequests.Add(1)
	} else {
		c.faultedRequests.Add(1)
		if ev.AddedLatency > 0 {
			c.latencyFaults.Add(1)
			c.totalAddedLatencyMs.Add(uint64(ev.AddedLatency.Milliseconds()))
		}
		if ev.StatusFault {
			c.statusFaults.Add(1)
		}
		if ev.Aborted {
			c.abortedConnections.Add(1)
		}
		if ev.JSONMutated {
			c.jsonOverrides.Add(1)
		}
	}

	entry := LogEntry{
		ID:              id,
		Timestamp:       ts,
		Method:          ev.Method,
		Path:            ev.Path,
		Query:           ev.Query,
		RemoteAddr:      ev.RemoteAddr,
		RequestHeaders:  ev.RequestHeaders,
		StatusCode:      ev.StatusCode,
		DurationMs:      float64(ev.Duration.Microseconds()) / 1000.0,
		RuleName:        ev.RuleName,
		RuleMatched:     ev.RuleMatched,
		Triggered:       ev.Triggered,
		AddedLatencyMs:  ev.AddedLatency.Milliseconds(),
		StatusFault:     ev.StatusFault,
		Aborted:         ev.Aborted,
		AbortMode:       ev.AbortMode,
		JSONMutated:     ev.JSONMutated,
		JSONMode:        ev.JSONMode,
		Canceled:        ev.Canceled,
		ResponsePreview: ev.ResponsePreview,
		OriginalPreview: ev.OriginalPreview,
	}

	c.hub.Append(entry, c.Snapshot())
}

// RecordConfigReload increments the hot-reload counter and notifies live UI clients.
func (c *Collector) RecordConfigReload() {
	c.configReloads.Add(1)
	c.hub.Broadcast("reload", c.Snapshot())
}

// NotifyStateChange broadcasts a live configuration/control update to UI clients.
func (c *Collector) NotifyStateChange() {
	c.hub.Broadcast("reload", c.Snapshot())
}

// RecordConfigReloadError increments the failed hot-reload counter.
func (c *Collector) RecordConfigReloadError() {
	c.configReloadErrors.Add(1)
}

// Logs returns buffered recent log entries.
func (c *Collector) Logs() []LogEntry {
	return c.hub.Entries()
}

// ClearLogs empties the buffered log ring buffer and notifies live UI subscribers.
func (c *Collector) ClearLogs() {
	c.hub.Clear()
	c.hub.Broadcast("clear", c.Snapshot())
}

// Snapshot builds a point-in-time metrics view.
func (c *Collector) Snapshot() Snapshot {
	rulesMap := make(map[string]RuleSnapshot)
	var names []string
	c.rules.Range(func(key, _ any) bool {
		if name, ok := key.(string); ok {
			names = append(names, name)
		}
		return true
	})
	sort.Strings(names)
	for _, name := range names {
		if raw, ok := c.rules.Load(name); ok {
			rc := raw.(*ruleCounters)
			rulesMap[name] = RuleSnapshot{
				Matched:       rc.matched.Load(),
				Triggered:     rc.triggered.Load(),
				Latency:       rc.latency.Load(),
				Status:        rc.status.Load(),
				Aborted:       rc.aborted.Load(),
				JSONOverrides: rc.jsonOverrides.Load(),
			}
		}
	}

	return Snapshot{
		UptimeSeconds:       time.Since(c.startedAt).Seconds(),
		TotalRequests:       c.totalRequests.Load(),
		PassedRequests:      c.passedRequests.Load(),
		FaultedRequests:     c.faultedRequests.Load(),
		LatencyFaults:       c.latencyFaults.Load(),
		TotalAddedLatencyMs: c.totalAddedLatencyMs.Load(),
		StatusFaults:        c.statusFaults.Load(),
		AbortedConnections:  c.abortedConnections.Load(),
		JSONOverrides:       c.jsonOverrides.Load(),
		ClientCanceled:      c.clientCanceled.Load(),
		ConfigReloads:       c.configReloads.Load(),
		ConfigReloadErrors:  c.configReloadErrors.Load(),
		Rules:               rulesMap,
	}
}

// ServeStats writes the JSON metrics snapshot to w.
func (c *Collector) ServeStats(w http.ResponseWriter, _ *http.Request) {
	setCORSHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(c.Snapshot())
}

// ServeLogs writes the buffered recent log history as JSON, or clears it on POST/DELETE.
func (c *Collector) ServeLogs(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodDelete || r.Method == http.MethodPost {
		c.ClearLogs()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"cleared":true}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"entries": c.Logs(),
		"stats":   c.Snapshot(),
	})
}

// ServeSSE streams real-time log and metrics updates using Server-Sent Events (text/event-stream).
func (c *Collector) ServeSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	setCORSHeaders(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsubscribe := c.hub.Subscribe()
	defer unsubscribe()

	// Send initial history + snapshot burst immediately on connect.
	initPayload, _ := json.Marshal(map[string]any{
		"type":    "init",
		"entries": c.Logs(),
		"stats":   c.Snapshot(),
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", initPayload)
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			data, err := json.Marshal(msg)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
}

func (c *Collector) getOrCreateRule(name string) *ruleCounters {
	if existing, ok := c.rules.Load(name); ok {
		return existing.(*ruleCounters)
	}
	actual, _ := c.rules.LoadOrStore(name, &ruleCounters{})
	return actual.(*ruleCounters)
}
