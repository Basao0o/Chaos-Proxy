package fault

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

// WriteReplacedJSON writes a static replacement JSON payload directly to w without contacting upstream.
func WriteReplacedJSON(w http.ResponseWriter, cfg *config.JSONOverrideFault) (int, error) {
	payload, err := encodeOverrideBody(cfg.Body)
	if err != nil {
		return 0, err
	}

	for k, v := range cfg.Headers {
		w.Header().Set(k, v)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.Header().Set("X-Chaos-Proxy", "json-replace")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))

	code := cfg.StatusCode
	if code == 0 {
		code = http.StatusOK
	}
	w.WriteHeader(code)
	_, _ = w.Write(payload)
	return code, nil
}

// PatchUpstreamResponse intercepts an upstream HTTP response, decodes JSON (including gzip if present),
// deep-merges cfg.Patch into object(s), and replaces resp.Body with updated Content-Length.
func PatchUpstreamResponse(resp *http.Response, cfg *config.JSONOverrideFault) (bool, error) {
	mutated, _, err := PatchUpstreamResponseWithPreview(resp, cfg)
	return mutated, err
}

// PatchUpstreamResponseWithPreview patches upstream JSON and also returns a bounded preview of the original JSON.
func PatchUpstreamResponseWithPreview(resp *http.Response, cfg *config.JSONOverrideFault) (bool, string, error) {
	if resp == nil || resp.Body == nil || cfg == nil || len(cfg.Patch) == 0 {
		return false, "", nil
	}

	origBody := resp.Body
	rawBytes, err := io.ReadAll(origBody)
	_ = origBody.Close()
	if err != nil {
		return false, "", fmt.Errorf("read upstream body: %w", err)
	}

	decodedBytes := rawBytes
	wasGzipped := strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip")
	if wasGzipped && len(rawBytes) > 0 {
		gzReader, gzErr := gzip.NewReader(bytes.NewReader(rawBytes))
		if gzErr != nil {
			resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
			return false, "", nil
		}
		decodedBytes, gzErr = io.ReadAll(gzReader)
		_ = gzReader.Close()
		if gzErr != nil {
			resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
			return false, "", nil
		}
	}

	var parsed any
	if err := json.Unmarshal(decodedBytes, &parsed); err != nil {
		// Upstream did not return valid JSON; restore untouched payload safely.
		resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
		return false, "", nil
	}

	origPreview := truncatePreview(decodedBytes, 3072)

	normalizedPatch, ok := normalizeYAMLValue(cfg.Patch).(map[string]any)
	if !ok {
		resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
		return false, "", nil
	}

	mutated := false
	switch root := parsed.(type) {
	case map[string]any:
		deepMerge(root, normalizedPatch)
		mutated = true
	case []any:
		for _, item := range root {
			if obj, isObj := item.(map[string]any); isObj {
				deepMerge(obj, normalizedPatch)
				mutated = true
			}
		}
	}

	if !mutated {
		resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
		return false, "", nil
	}

	outBytes, err := json.Marshal(parsed)
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(rawBytes))
		return false, "", fmt.Errorf("marshal patched json: %w", err)
	}

	for k, v := range cfg.Headers {
		resp.Header.Set(k, v)
	}
	resp.Header.Del("Content-Encoding")
	resp.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp.Header.Set("Content-Length", strconv.Itoa(len(outBytes)))
	resp.Header.Set("X-Chaos-Proxy", "json-patch")
	resp.ContentLength = int64(len(outBytes))
	resp.Body = io.NopCloser(bytes.NewReader(outBytes))
	return true, origPreview, nil
}

func truncatePreview(b []byte, maxBytes int) string {
	if len(b) <= maxBytes {
		return string(b)
	}
	return string(b[:maxBytes]) + "…"
}

func encodeOverrideBody(body any) ([]byte, error) {
	if s, ok := body.(string); ok {
		trimmed := strings.TrimSpace(s)
		if json.Valid([]byte(trimmed)) {
			return []byte(trimmed), nil
		}
	}
	normalized := normalizeYAMLValue(body)
	b, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("marshal json_override.body: %w", err)
	}
	return b, nil
}

func deepMerge(dst, src map[string]any) {
	for k, v := range src {
		if srcMap, ok := v.(map[string]any); ok {
			if dstMap, dstOk := dst[k].(map[string]any); dstOk {
				deepMerge(dstMap, srcMap)
				continue
			}
		}
		dst[k] = v
	}
}

func normalizeYAMLValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = normalizeYAMLValue(item)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[fmt.Sprint(k)] = normalizeYAMLValue(item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = normalizeYAMLValue(item)
		}
		return out
	default:
		return val
	}
}
