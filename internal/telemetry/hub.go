package telemetry

import (
	"sync"
	"time"
)

const defaultRingCapacity = 500

// LogEntry is the JSON-serializable representation of a request event streamed to the React UI.
type LogEntry struct {
	ID              uint64            `json:"id"`
	Timestamp       time.Time         `json:"timestamp"`
	Method          string            `json:"method"`
	Path            string            `json:"path"`
	Query           string            `json:"query,omitempty"`
	RemoteAddr      string            `json:"remote_addr,omitempty"`
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	StatusCode      int               `json:"status_code"`
	DurationMs      float64           `json:"duration_ms"`
	RuleName        string            `json:"rule_name,omitempty"`
	RuleMatched     bool              `json:"rule_matched"`
	Triggered       bool              `json:"triggered"`
	AddedLatencyMs  int64             `json:"added_latency_ms"`
	StatusFault     bool              `json:"status_fault"`
	Aborted         bool              `json:"aborted"`
	AbortMode       string            `json:"abort_mode,omitempty"`
	JSONMutated     bool              `json:"json_mutated"`
	JSONMode        string            `json:"json_mode,omitempty"`
	Canceled        bool              `json:"canceled"`
	ResponsePreview string            `json:"response_preview,omitempty"`
	OriginalPreview string            `json:"original_preview,omitempty"`
}

// StreamMessage represents a real-time Server-Sent Event pushed to connected dashboard clients.
type StreamMessage struct {
	Type  string    `json:"type"` // "request" | "reload" | "clear"
	Entry *LogEntry `json:"entry,omitempty"`
	Stats Snapshot  `json:"stats"`
}

// Hub maintains a bounded ring buffer of recent LogEntry items and fans out real-time SSE messages.
type Hub struct {
	mu       sync.RWMutex
	capacity int
	entries  []LogEntry
	subs     map[chan StreamMessage]struct{}
}

// NewHub initializes a log ring buffer and SSE pub/sub hub.
func NewHub(capacity int) *Hub {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	return &Hub{
		capacity: capacity,
		entries:  make([]LogEntry, 0, capacity),
		subs:     make(map[chan StreamMessage]struct{}),
	}
}

// Append stores entry in the ring buffer and broadcasts msg to all active SSE subscribers without blocking.
func (h *Hub) Append(entry LogEntry, stats Snapshot) {
	msg := StreamMessage{
		Type:  "request",
		Entry: &entry,
		Stats: stats,
	}

	h.mu.Lock()
	if len(h.entries) >= h.capacity {
		copy(h.entries, h.entries[1:])
		h.entries[len(h.entries)-1] = entry
	} else {
		h.entries = append(h.entries, entry)
	}
	for ch := range h.subs {
		select {
		case ch <- msg:
		default:
			// Slow UI subscriber: drop frame rather than stalling proxy traffic.
		}
	}
	h.mu.Unlock()
}

// Broadcast sends a non-request lifecycle event (such as config reload or log clear) to subscribers.
func (h *Hub) Broadcast(msgType string, stats Snapshot) {
	msg := StreamMessage{
		Type:  msgType,
		Stats: stats,
	}
	h.mu.RLock()
	for ch := range h.subs {
		select {
		case ch <- msg:
		default:
		}
	}
	h.mu.RUnlock()
}

// Entries returns a copy of buffered log entries ordered oldest to newest.
func (h *Hub) Entries() []LogEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]LogEntry, len(h.entries))
	copy(out, h.entries)
	return out
}

// Clear empties the buffered log entries.
func (h *Hub) Clear() {
	h.mu.Lock()
	h.entries = h.entries[:0]
	h.mu.Unlock()
}

// Subscribe registers a buffered channel for live StreamMessages and returns an unsubscribe closure.
func (h *Hub) Subscribe() (<-chan StreamMessage, func()) {
	ch := make(chan StreamMessage, 64)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			close(ch)
			h.mu.Unlock()
		})
	}
	return ch, unsubscribe
}
