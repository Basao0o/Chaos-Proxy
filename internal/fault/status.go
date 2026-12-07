package fault

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

// WriteStatus writes a synthetic HTTP status response configured by cfg and returns the status code written.
func WriteStatus(w http.ResponseWriter, cfg *config.StatusFault) int {
	for k, v := range cfg.Headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("X-Chaos-Proxy", "status-fault")

	body := cfg.Body
	if body == "" {
		body = fmt.Sprintf(`{"error":"chaos_fault_injected","status":%d,"message":%q}`, cfg.Code, http.StatusText(cfg.Code))
	}

	if w.Header().Get("Content-Type") == "" {
		trimmed := strings.TrimSpace(body)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
	}

	w.WriteHeader(cfg.Code)
	_, _ = w.Write([]byte(body))
	return cfg.Code
}
