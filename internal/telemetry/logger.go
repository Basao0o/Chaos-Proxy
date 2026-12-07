package telemetry

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chaos-proxy/chaos-proxy/internal/ui"
)

// BannerInfo holds startup metadata rendered in the Chaos Proxy dashboard card.
type BannerInfo struct {
	Version      string
	ListenURL    string
	TargetURL    string
	DashboardURL string
	StatsURL     string
	ConfigPath   string
	RuleCount    int
	HotReload    bool
}

// Logger renders human-friendly, thread-safe live request and lifecycle logs.
type Logger struct {
	mu    sync.Mutex
	out   io.Writer
	style *ui.Styler
}

// NewLogger creates a Logger writing to out with automatic TTY / NO_COLOR detection.
func NewLogger(out io.Writer) *Logger {
	if out == nil {
		out = os.Stdout
	}
	return &Logger{
		out:   out,
		style: ui.NewStyler(out),
	}
}

// PrintBanner renders the startup dashboard box and live stream column headers.
func (l *Logger) PrintBanner(info BannerInfo) {
	s := l.style
	ver := info.Version
	if ver == "" {
		ver = "dev"
	}
	title := s.BoldMagenta("● CHAOS PROXY") + " " + s.Gray("v"+ver)

	reloadStatus := s.Gray("○ disabled")
	if info.HotReload {
		reloadStatus = s.BoldGreen("● active") + " " + s.Gray("("+info.ConfigPath+")")
	}

	rulesBadge := s.BoldCyan(fmt.Sprintf("%d loaded", info.RuleCount))
	if info.RuleCount == 0 {
		rulesBadge = s.Yellow("0 (pass-through mode)")
	}

	lines := []string{
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Proxy URL"), 12), s.BoldCyan(info.ListenURL)),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Upstream"), 12), s.White(info.TargetURL)),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("React UI"), 12), s.BoldMagenta(info.DashboardURL)),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Telemetry"), 12), s.Cyan(info.StatsURL)),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Hot-Reload"), 12), reloadStatus),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Chaos Rules"), 12), rulesBadge),
	}

	header := fmt.Sprintf("%s  %s  %s  %s  %s  %s  %s",
		ui.PadRight("TIME", 8),
		ui.PadRight("STATE", 7),
		ui.PadRight("METHOD", 6),
		ui.PadRight("ENDPOINT", 26),
		ui.PadRight("STATUS", 8),
		ui.PadLeft("LATENCY", 8),
		"RULE & INJECTED FAULTS",
	)

	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.out, "\n%s\n\n%s\n%s\n",
		s.Box(title, lines),
		s.Gray(header),
		s.RuleLine(98),
	)
}

// PrintSummary renders a graceful-shutdown session metrics card.
func (l *Logger) PrintSummary(snap Snapshot) {
	s := l.style
	title := s.BoldCyan("● SESSION SUMMARY")

	chaosRate := 0.0
	if snap.TotalRequests > 0 {
		chaosRate = (float64(snap.FaultedRequests) / float64(snap.TotalRequests)) * 100
	}

	lines := []string{
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Uptime"), 18), s.White(fmt.Sprintf("%.1fs", snap.UptimeSeconds))),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Total Requests"), 18), s.White(fmt.Sprintf("%d", snap.TotalRequests))),
		fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Passed Cleanly"), 18), s.BoldGreen(fmt.Sprintf("%d", snap.PassedRequests))),
		fmt.Sprintf("%s  %s %s",
			ui.PadRight(s.Gray("Faults Injected"), 18),
			s.BoldMagenta(fmt.Sprintf("%d", snap.FaultedRequests)),
			s.Gray(fmt.Sprintf("(%.0f%% of traffic)", chaosRate)),
		),
		fmt.Sprintf("%s  %s",
			ui.PadRight(s.Gray("Breakdown"), 18),
			s.Gray(fmt.Sprintf("latency=%d (+%dms) · status=%d · drops=%d · json=%d",
				snap.LatencyFaults, snap.TotalAddedLatencyMs, snap.StatusFaults, snap.AbortedConnections, snap.JSONOverrides)),
		),
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.out, "\n%s\n", s.Box(title, lines))
}

// Infof logs an informational lifecycle message.
func (l *Logger) Infof(format string, args ...any) {
	l.writeLine(l.style.BadgeInfo(), l.style.Cyan(fmt.Sprintf(format, args...)))
}

// Reloadf logs a highlighted hot-reload event.
func (l *Logger) Reloadf(format string, args ...any) {
	msg := l.style.BoldGreen("↻ ") + l.style.White(fmt.Sprintf(format, args...))
	l.writeLine(l.style.BadgeInfo(), msg)
}

// Warnf logs a warning message (e.g. rejected invalid config reload).
func (l *Logger) Warnf(format string, args ...any) {
	l.writeLine(l.style.BadgeWarn(), l.style.Yellow(fmt.Sprintf(format, args...)))
}

// Errorf logs an error message.
func (l *Logger) Errorf(format string, args ...any) {
	l.writeLine(l.style.BadgeError(), l.style.BoldRed(fmt.Sprintf(format, args...)))
}

// LogEvent formats and prints a completed HTTP request event in aligned columns.
func (l *Logger) LogEvent(ev Event) {
	s := l.style

	badge := s.BadgePass()
	if ev.Aborted {
		badge = s.BadgeDrop()
	} else if ev.Triggered {
		badge = s.BadgeFault()
	}

	methodCol := s.Method(ev.Method, 6)
	pathCol := ui.PadRight(truncatePath(ev.Path, 26), 26)
	if ev.Triggered {
		pathCol = s.White(pathCol)
	}

	statusCol := formatStatus(ev, s)
	durCol := formatLatency(ev.Duration, s)

	var chips []string
	if ev.Triggered {
		if ev.AddedLatency > 0 {
			chips = append(chips, s.Yellow(fmt.Sprintf("+%dms", ev.AddedLatency.Milliseconds())))
		}
		if ev.StatusFault {
			chips = append(chips, s.BoldRed(fmt.Sprintf("status:%d", ev.StatusCode)))
		}
		if ev.Aborted {
			chips = append(chips, s.BoldRed(fmt.Sprintf("abort:%s", ev.AbortMode)))
		}
		if ev.JSONMutated {
			chips = append(chips, s.BoldMagenta(fmt.Sprintf("json:%s", ev.JSONMode)))
		}
	}
	if ev.Canceled {
		chips = append(chips, s.Yellow("client:canceled"))
	}

	row := fmt.Sprintf("%s  %s  %s  %s", methodCol, pathCol, statusCol, durCol)
	if ev.Triggered && ev.RuleName != "" {
		ruleTag := s.BoldMagenta("▸ " + ev.RuleName)
		if len(chips) > 0 {
			row += fmt.Sprintf("  %s %s%s%s", ruleTag, s.Gray("["), strings.Join(chips, s.Gray(" · ")), s.Gray("]"))
		} else {
			row += "  " + ruleTag
		}
	} else if len(chips) > 0 {
		row += fmt.Sprintf("  %s%s%s", s.Gray("["), strings.Join(chips, s.Gray(" · ")), s.Gray("]"))
	}

	l.writeLine(badge, row)
}

func formatStatus(ev Event, s *ui.Styler) string {
	if ev.Aborted {
		if ev.AbortMode == "mid_stream" {
			return s.BoldRed(ui.PadRight("--- CUT", 8))
		}
		return s.BoldRed(ui.PadRight("--- RST", 8))
	}
	if ev.Canceled && ev.StatusCode == 0 {
		return s.Yellow(ui.PadRight("499 CANC", 8))
	}
	code := ev.StatusCode
	if code == 0 {
		code = http.StatusOK
	}

	switch {
	case code >= 500:
		return s.BoldRed(fmt.Sprintf("%3d %-4s", code, "ERR"))
	case code == http.StatusTooManyRequests:
		return s.Yellow(fmt.Sprintf("%3d %-4s", code, "RATE"))
	case code >= 400:
		return s.Yellow(fmt.Sprintf("%3d %-4s", code, "WARN"))
	case code >= 300:
		return s.Cyan(fmt.Sprintf("%3d %-4s", code, "REDR"))
	default:
		return s.BoldGreen(fmt.Sprintf("%3d %-4s", code, "OK"))
	}
}

func formatLatency(d time.Duration, s *ui.Styler) string {
	ms := d.Milliseconds()
	raw := ui.PadLeft(fmt.Sprintf("%dms", ms), 8)
	switch {
	case ms >= 1000:
		return s.BoldRed(raw)
	case ms >= 300:
		return s.Yellow(raw)
	default:
		return s.Gray(raw)
	}
}

func truncatePath(p string, maxLen int) string {
	if len(p) <= maxLen {
		return p
	}
	if maxLen <= 3 {
		return p[:maxLen]
	}
	return p[:maxLen-3] + "..."
}

func (l *Logger) writeLine(badge, msg string) {
	ts := l.style.Gray(time.Now().Format("15:04:05"))
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.out, "%s  %s  %s\n", ts, badge, msg)
}
