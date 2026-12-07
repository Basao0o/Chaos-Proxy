package telemetry_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

func TestHubRingBufferKeepsOnlyNewestEntries(t *testing.T) {
	h := telemetry.NewHub(3)
	for i := 1; i <= 5; i++ {
		h.Append(telemetry.LogEntry{ID: uint64(i)}, telemetry.Snapshot{})
	}
	entries := h.Entries()
	if len(entries) != 3 || entries[0].ID != 3 || entries[2].ID != 5 {
		t.Fatalf("ring buffer should hold IDs 3..5, got %+v", entries)
	}

	h.Clear()
	if len(h.Entries()) != 0 {
		t.Fatal("Clear must empty the buffer")
	}
	h.Append(telemetry.LogEntry{ID: 9}, telemetry.Snapshot{})
	if got := h.Entries(); len(got) != 1 || got[0].ID != 9 {
		t.Fatalf("buffer unusable after Clear: %+v", got)
	}
}

func TestHubSlowSubscriberNeverBlocksProducers(t *testing.T) {
	h := telemetry.NewHub(50)
	_, unsubscribe := h.Subscribe() // never read from: simulates a frozen browser tab
	defer unsubscribe()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			h.Append(telemetry.LogEntry{ID: uint64(i)}, telemetry.Snapshot{})
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("producer blocked by a slow subscriber: proxy traffic would stall")
	}
}

func TestHubUnsubscribeIsIdempotentAndClosesChannel(t *testing.T) {
	h := telemetry.NewHub(5)
	ch, unsubscribe := h.Subscribe()
	unsubscribe()
	unsubscribe() // must not panic (double close)

	if _, open := <-ch; open {
		t.Fatal("channel should be closed after unsubscribe")
	}
	// Broadcasting after unsubscribe must not hit the closed channel.
	h.Append(telemetry.LogEntry{ID: 1}, telemetry.Snapshot{})
	h.Broadcast("reload", telemetry.Snapshot{})
}

func TestHubConcurrentSubscribeAppendClearIsRaceFree(t *testing.T) {
	h := telemetry.NewHub(100)
	var wg sync.WaitGroup

	for p := 0; p < 8; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				h.Append(telemetry.LogEntry{ID: uint64(i)}, telemetry.Snapshot{})
				if i%50 == 0 {
					h.Broadcast("reload", telemetry.Snapshot{})
				}
			}
		}()
	}
	for s := 0; s < 8; s++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				ch, unsub := h.Subscribe()
				select {
				case <-ch:
				default:
				}
				_ = h.Entries()
				if i%25 == 0 {
					h.Clear()
				}
				unsub()
			}
		}()
	}
	wg.Wait()
}

func TestCollectorCountsExactlyUnderConcurrency(t *testing.T) {
	c := telemetry.NewCollector()
	var wg sync.WaitGroup
	for g := 0; g < 50; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				c.Record(telemetry.Event{
					Method:       "GET",
					Path:         "/x",
					RuleMatched:  true,
					RuleName:     "r",
					Triggered:    g%2 == 0,
					AddedLatency: 10 * time.Millisecond,
				})
			}
		}(g)
	}
	wg.Wait()

	snap := c.Snapshot()
	if snap.TotalRequests != 1000 {
		t.Fatalf("expected 1000 requests, got %d", snap.TotalRequests)
	}
	if snap.FaultedRequests != 500 || snap.PassedRequests != 500 {
		t.Fatalf("faulted/passed split wrong: %d/%d", snap.FaultedRequests, snap.PassedRequests)
	}
	if snap.Rules["r"].Matched != 1000 || snap.Rules["r"].Triggered != 500 {
		t.Fatalf("per-rule counters wrong: %+v", snap.Rules["r"])
	}
	if got := len(c.Logs()); got != 500 {
		t.Fatalf("log buffer should be capped at 500, got %d", got)
	}
}

func TestServeLogsSupportsReadClearAndPreflight(t *testing.T) {
	c := telemetry.NewCollector()
	c.Record(telemetry.Event{Method: "GET", Path: "/a"})

	rec := httptest.NewRecorder()
	c.ServeLogs(rec, httptest.NewRequest(http.MethodGet, "/__chaos/logs", nil))
	if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("GET logs: code=%d headers=%v", rec.Code, rec.Header())
	}

	rec = httptest.NewRecorder()
	c.ServeLogs(rec, httptest.NewRequest(http.MethodOptions, "/__chaos/logs", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS should be 204, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	c.ServeLogs(rec, httptest.NewRequest(http.MethodPost, "/__chaos/logs", nil))
	if rec.Code != 200 || len(c.Logs()) != 0 {
		t.Fatalf("POST should clear logs: code=%d remaining=%d", rec.Code, len(c.Logs()))
	}
}
