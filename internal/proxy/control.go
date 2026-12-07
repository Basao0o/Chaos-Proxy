package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
)

// maxControlBodyBytes caps control and YAML payloads so a runaway client cannot exhaust memory.
const maxControlBodyBytes = 1 << 20

func (h *Handler) serveChaosInternal(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/__chaos/stats":
		h.stats.ServeStats(w, r)
	case "/__chaos/logs":
		h.stats.ServeLogs(w, r)
	case "/__chaos/events":
		h.stats.ServeSSE(w, r)
	case "/__chaos/rules":
		h.serveRulesJSON(w)
	case "/__chaos/yaml":
		h.serveYAML(w, r)
	case "/__chaos/control":
		h.serveControl(w, r)
	case "/__chaos/health":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	case "/__chaos", "/__chaos/", "/__chaos/ui":
		http.Redirect(w, r, "/__chaos/ui/", http.StatusTemporaryRedirect)
	default:
		if strings.HasPrefix(r.URL.Path, "/__chaos/ui/") {
			h.uiHandler.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

type ruleDTO struct {
	Name        string   `json:"name"`
	Disabled    bool     `json:"disabled"`
	Methods     []string `json:"methods"`
	PathMatcher string   `json:"path_matcher"`
	Headers     int      `json:"headers_count"`
	Probability float64  `json:"probability"`
	Faults      []string `json:"faults"`
}

func (h *Handler) serveRulesJSON(w http.ResponseWriter) {
	cfg := h.store.Get()
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	rules := make([]ruleDTO, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		pathDesc := "/*"
		switch {
		case r.Match.Path != "":
			pathDesc = r.Match.Path
		case r.Match.PathPrefix != "":
			pathDesc = r.Match.PathPrefix + "*"
		case r.Match.PathRegex != "":
			pathDesc = "~" + r.Match.PathRegex
		}

		var faults []string
		if r.Faults.Latency != nil {
			if r.Faults.Latency.Jitter > 0 {
				faults = append(faults, fmt.Sprintf("latency %s±%s", r.Faults.Latency.Delay, r.Faults.Latency.Jitter))
			} else {
				faults = append(faults, fmt.Sprintf("latency %s", r.Faults.Latency.Delay))
			}
		}
		if r.Faults.Status != nil {
			faults = append(faults, fmt.Sprintf("status %d", r.Faults.Status.Code))
		}
		if r.Faults.Abort != nil {
			faults = append(faults, fmt.Sprintf("abort %s", r.Faults.Abort.Mode))
		}
		if r.Faults.JSONOverride != nil {
			faults = append(faults, fmt.Sprintf("json %s", r.Faults.JSONOverride.Mode))
		}

		rules = append(rules, ruleDTO{
			Name:        r.Name,
			Disabled:    r.Disabled,
			Methods:     r.Match.Methods,
			PathMatcher: pathDesc,
			Headers:     len(r.Match.Headers),
			Probability: r.Probability,
			Faults:      faults,
		})
	}

	preset, _ := h.activePreset.Load().(string)
	if preset == "" {
		preset = "default"
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"listen":  cfg.Proxy.Listen,
		"target":  cfg.Proxy.Target,
		"timeout": cfg.Proxy.Timeout.String(),
		"paused":  h.chaosPaused.Load(),
		"preset":  preset,
		"rules":   rules,
	})
}

type createRuleInput struct {
	Name        string  `json:"name"`
	Method      string  `json:"method"`
	PathMode    string  `json:"path_mode"` // "exact" | "prefix"
	Path        string  `json:"path"`
	Probability float64 `json:"probability"`
	FaultType   string  `json:"fault_type"` // "latency" | "status" | "abort" | "json_patch"
	DelayMs     int     `json:"delay_ms"`
	JitterMs    int     `json:"jitter_ms"`
	StatusCode  int     `json:"status_code"`
	AbortMode   string  `json:"abort_mode"`
	JSONPatch   string  `json:"json_patch"`
}

type controlRequest struct {
	Action      string           `json:"action"`
	Paused      bool             `json:"paused"`
	Target      string           `json:"target"`
	Name        string           `json:"name"`
	Disabled    bool             `json:"disabled"`
	Probability float64          `json:"probability"`
	Preset      string           `json:"preset"`
	Rule        *createRuleInput `json:"rule"`
}

func (h *Handler) serveControl(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	var req controlRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxControlBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid control payload"})
		return
	}

	h.controlMu.Lock()
	defer h.controlMu.Unlock()

	switch req.Action {
	case "set_paused":
		h.chaosPaused.Store(req.Paused)
		if req.Paused {
			h.activePreset.Store("clean")
			h.logger.Infof("Global Chaos PAUSED (clean pass-through mode)")
		} else {
			if cur, _ := h.activePreset.Load().(string); cur == "clean" {
				h.activePreset.Store("custom")
			}
			h.logger.Infof("Global Chaos RESUMED")
		}
		h.stats.NotifyStateChange()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "paused": req.Paused})
		return

	case "set_target":
		if err := h.mutateConfig(func(c *config.Config) error {
			c.Proxy.Target = strings.TrimSpace(req.Target)
			return nil
		}); err != nil {
			h.writeControlErr(w, err)
			return
		}
		h.logger.Reloadf("Upstream target switched to %s", req.Target)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return

	case "toggle_rule":
		if err := h.mutateConfig(func(c *config.Config) error {
			for i := range c.Rules {
				if c.Rules[i].Name == req.Name {
					c.Rules[i].Disabled = req.Disabled
					return nil
				}
			}
			return fmt.Errorf("rule %q not found", req.Name)
		}); err != nil {
			h.writeControlErr(w, err)
			return
		}
		h.activePreset.Store("custom")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return

	case "set_probability":
		if err := h.mutateConfig(func(c *config.Config) error {
			for i := range c.Rules {
				if c.Rules[i].Name == req.Name {
					c.Rules[i].Probability = req.Probability
					return nil
				}
			}
			return fmt.Errorf("rule %q not found", req.Name)
		}); err != nil {
			h.writeControlErr(w, err)
			return
		}
		h.activePreset.Store("custom")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return

	case "delete_rule":
		if err := h.mutateConfig(func(c *config.Config) error {
			out := make([]config.Rule, 0, len(c.Rules))
			for _, r := range c.Rules {
				if r.Name != req.Name {
					out = append(out, r)
				}
			}
			c.Rules = out
			return nil
		}); err != nil {
			h.writeControlErr(w, err)
			return
		}
		h.activePreset.Store("custom")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return

	case "create_rule":
		if req.Rule == nil {
			h.writeControlErr(w, fmt.Errorf("missing rule payload"))
			return
		}
		if err := h.mutateConfig(func(c *config.Config) error {
			newRule, buildErr := buildQuickRule(c.Rules, *req.Rule)
			if buildErr != nil {
				return buildErr
			}
			// Prepend so the newly created endpoint rule takes priority over broad catch-alls.
			c.Rules = append([]config.Rule{newRule}, c.Rules...)
			return nil
		}); err != nil {
			h.writeControlErr(w, err)
			return
		}
		h.chaosPaused.Store(false)
		h.activePreset.Store("custom")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return

	case "apply_preset":
		if err := h.applyNetworkPreset(req.Preset); err != nil {
			h.writeControlErr(w, err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "preset": req.Preset})
		return

	default:
		h.writeControlErr(w, fmt.Errorf("unknown action %q", req.Action))
	}
}

func (h *Handler) mutateConfig(fn func(*config.Config) error) error {
	cur := h.store.Get()
	cloned, err := cur.CloneRaw()
	if err != nil {
		return err
	}
	cloned.Proxy.Listen = cur.Proxy.Listen
	if err := fn(cloned); err != nil {
		return err
	}
	if err := config.ValidateAndCompile(cloned); err != nil {
		return err
	}
	h.store.Swap(cloned)
	h.stats.NotifyStateChange()
	return nil
}

func (h *Handler) applyNetworkPreset(preset string) error {
	cur := h.store.Get()

	switch preset {
	case "clean":
		h.chaosPaused.Store(true)
		h.activePreset.Store("clean")
		h.logger.Infof("Preset activated: Clean Network (Pass-Through)")
		h.stats.NotifyStateChange()
		return nil

	case "slow_3g":
		next := &config.Config{
			Version: "1",
			Proxy: config.ProxyConfig{
				Listen:  cur.Proxy.Listen,
				Target:  cur.Proxy.Target,
				Timeout: cur.Proxy.Timeout,
			},
			Rules: []config.Rule{
				{
					Name:        "preset-3g-latency",
					Match:       config.MatchConfig{PathPrefix: "/"},
					Probability: 0.95,
					Faults: config.FaultsConfig{
						Latency: &config.LatencyFault{
							Delay:  950 * time.Millisecond,
							Jitter: 450 * time.Millisecond,
						},
					},
				},
			},
		}
		if err := config.ValidateAndCompile(next); err != nil {
			return err
		}
		h.chaosPaused.Store(false)
		h.activePreset.Store("slow_3g")
		h.store.Swap(next)
		h.logger.Reloadf("Preset activated: Mobile 3G / High Jitter")
		h.stats.NotifyStateChange()
		return nil

	case "error_storm":
		next := &config.Config{
			Version: "1",
			Proxy: config.ProxyConfig{
				Listen:  cur.Proxy.Listen,
				Target:  cur.Proxy.Target,
				Timeout: cur.Proxy.Timeout,
			},
			Rules: []config.Rule{
				{
					Name: "preset-write-ratelimit-429",
					Match: config.MatchConfig{
						Methods:    []string{"POST", "PUT", "PATCH", "DELETE"},
						PathPrefix: "/",
					},
					Probability: 0.50,
					Faults: config.FaultsConfig{
						Latency: &config.LatencyFault{Delay: 200 * time.Millisecond},
						Status: &config.StatusFault{
							Code:    http.StatusTooManyRequests,
							Headers: map[string]string{"Retry-After": "3"},
							Body:    `{"error":"rate_limit_storm","message":"Simulated 429 burst"}`,
						},
					},
				},
				{
					Name:        "preset-api-503-storm",
					Match:       config.MatchConfig{PathPrefix: "/"},
					Probability: 0.35,
					Faults: config.FaultsConfig{
						Latency: &config.LatencyFault{Delay: 300 * time.Millisecond},
						Status: &config.StatusFault{
							Code: http.StatusServiceUnavailable,
							Body: `{"error":"service_unavailable","message":"Simulated 503 storm"}`,
						},
					},
				},
			},
		}
		if err := config.ValidateAndCompile(next); err != nil {
			return err
		}
		h.chaosPaused.Store(false)
		h.activePreset.Store("error_storm")
		h.store.Swap(next)
		h.logger.Reloadf("Preset activated: API 429/503 Error Storm")
		h.stats.NotifyStateChange()
		return nil

	case "default":
		var restored *config.Config
		if h.configPath != "" {
			if fromDisk, err := config.LoadFile(h.configPath); err == nil {
				restored = fromDisk
			}
		}
		if restored == nil && h.baseline != nil {
			if cloned, err := h.baseline.CloneRaw(); err == nil {
				_ = config.ValidateAndCompile(cloned)
				restored = cloned
			}
		}
		if restored == nil {
			return fmt.Errorf("no baseline configuration available to restore")
		}
		restored.Proxy.Listen = cur.Proxy.Listen
		restored.Proxy.Target = cur.Proxy.Target
		if err := config.CompileTargetURL(&restored.Proxy); err != nil {
			return err
		}
		h.chaosPaused.Store(false)
		h.activePreset.Store("default")
		h.store.Swap(restored)
		h.logger.Reloadf("Preset restored: YAML Configuration (%d rules)", len(restored.Rules))
		h.stats.NotifyStateChange()
		return nil

	default:
		return fmt.Errorf("unknown preset %q", preset)
	}
}

func buildQuickRule(existing []config.Rule, in createRuleInput) (config.Rule, error) {
	pathVal := strings.TrimSpace(in.Path)
	if pathVal == "" {
		pathVal = "/"
	}
	if !strings.HasPrefix(pathVal, "/") {
		pathVal = "/" + pathVal
	}

	baseName := strings.TrimSpace(in.Name)
	if baseName == "" {
		slug := strings.Trim(strings.ReplaceAll(pathVal, "/", "-"), "-")
		if slug == "" {
			slug = "root"
		}
		baseName = fmt.Sprintf("%s-%s", in.FaultType, slug)
	}

	// Ensure unique rule name automatically.
	name := baseName
	existingNames := make(map[string]struct{}, len(existing))
	for _, r := range existing {
		existingNames[r.Name] = struct{}{}
	}
	for n := 2; ; n++ {
		if _, taken := existingNames[name]; !taken {
			break
		}
		name = fmt.Sprintf("%s-%d", baseName, n)
	}

	prob := in.Probability
	if prob <= 0 || prob > 1 {
		prob = 1.0
	}

	var match config.MatchConfig
	if m := strings.ToUpper(strings.TrimSpace(in.Method)); m != "" && m != "ANY" && m != "ALL" {
		match.Methods = []string{m}
	}
	if in.PathMode == "prefix" {
		match.PathPrefix = pathVal
	} else {
		match.Path = pathVal
	}

	var faults config.FaultsConfig
	if in.DelayMs > 0 || in.FaultType == "latency" {
		delay := in.DelayMs
		if delay <= 0 {
			delay = 1000
		}
		faults.Latency = &config.LatencyFault{
			Delay:  time.Duration(delay) * time.Millisecond,
			Jitter: time.Duration(max(0, in.JitterMs)) * time.Millisecond,
		}
	}

	switch in.FaultType {
	case "latency":
		// Already populated above
	case "status":
		code := in.StatusCode
		if code == 0 {
			code = http.StatusServiceUnavailable
		}
		hdrs := map[string]string{}
		if code == http.StatusTooManyRequests {
			hdrs["Retry-After"] = "5"
		}
		faults.Status = &config.StatusFault{
			Code:    code,
			Headers: hdrs,
		}
	case "abort":
		mode := in.AbortMode
		if mode == "" {
			mode = config.AbortModeTCPRST
		}
		faults.Abort = &config.AbortFault{Mode: mode}
	case "json_patch":
		var patchMap map[string]any
		if strings.TrimSpace(in.JSONPatch) != "" {
			if err := json.Unmarshal([]byte(in.JSONPatch), &patchMap); err != nil {
				return config.Rule{}, fmt.Errorf("invalid JSON patch object: %w", err)
			}
		}
		if len(patchMap) == 0 {
			patchMap = map[string]any{"chaos_injected": true}
		}
		faults.JSONOverride = &config.JSONOverrideFault{
			Mode:  config.JSONModePatch,
			Patch: patchMap,
		}
	default:
		return config.Rule{}, fmt.Errorf("unknown fault_type %q", in.FaultType)
	}

	return config.Rule{
		Name:        name,
		Match:       match,
		Probability: prob,
		Faults:      faults,
	}, nil
}

func (h *Handler) writeControlErr(w http.ResponseWriter, err error) {
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
}

func (h *Handler) serveYAML(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	if r.Method == http.MethodGet {
		var raw string
		// Marshal current active in-memory configuration so visual builder edits also appear in YAML!
		if data, err := yaml.Marshal(h.store.Get()); err == nil {
			raw = string(data)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path": h.configPath,
			"yaml": raw,
		})
		return
	}

	if r.Method == http.MethodPut {
		var req struct {
			YAML string `json:"yaml"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxControlBodyBytes)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid request payload"})
			return
		}
		nextCfg, err := config.Parse([]byte(req.YAML))
		if err != nil {
			h.stats.RecordConfigReloadError()
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if prev := h.store.Get(); prev != nil {
			nextCfg.Proxy.Listen = prev.Proxy.Listen
		}
		if h.configPath != "" {
			_ = os.WriteFile(h.configPath, []byte(req.YAML), 0o644)
		}
		h.chaosPaused.Store(false)
		h.activePreset.Store("default")
		h.store.Swap(nextCfg)
		h.stats.RecordConfigReload()
		h.logger.Reloadf("Config updated via UI (target=%s, rules=%d)", nextCfg.Proxy.Target, len(nextCfg.Rules))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"saved": true,
			"rules": len(nextCfg.Rules),
		})
		return
	}

	w.WriteHeader(http.StatusMethodNotAllowed)
}
