package ui

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	reset = "\033[0m"
	bold  = "\033[1m"
	dim   = "\033[2m"

	fgRed     = "\033[31m"
	fgGreen   = "\033[32m"
	fgYellow  = "\033[33m"
	fgBlue    = "\033[34m"
	fgMagenta = "\033[35m"
	fgCyan    = "\033[36m"
	fgWhite   = "\033[97m"
	fgGray    = "\033[90m"

	// High-contrast pill badges (foreground + background)
	bgGreenBadge   = "\033[1;30;42m"
	bgMagentaBadge = "\033[1;97;45m"
	bgRedBadge     = "\033[1;97;41m"
	bgYellowBadge  = "\033[1;30;43m"
	bgCyanBadge    = "\033[1;30;46m"
)

var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;]*m`)

var forceNoColor bool

// SetNoColor globally disables ANSI colors when --no-color is passed on the CLI.
func SetNoColor(disable bool) {
	forceNoColor = disable
}

// Styler formats terminal text, badges, boxes, and tables with optional ANSI colors.
type Styler struct {
	color bool
}

// NewStyler creates a Styler that enables ANSI styling when out is a TTY (or FORCE_COLOR is set)
// and neither NO_COLOR nor --no-color is active.
func NewStyler(out io.Writer) *Styler {
	return &Styler{color: shouldUseColor(out)}
}

// NewColorStyler creates a Styler with an explicit color toggle.
func NewColorStyler(enableColor bool) *Styler {
	return &Styler{color: enableColor}
}

// ColorEnabled reports whether ANSI escape sequences are active.
func (s *Styler) ColorEnabled() bool {
	return s.color
}

func shouldUseColor(out io.Writer) bool {
	if forceNoColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if os.Getenv("FORCE_COLOR") != "" {
		return true
	}
	if out == nil {
		out = os.Stdout
	}
	if f, ok := out.(*os.File); ok {
		if st, err := f.Stat(); err == nil && (st.Mode()&os.ModeCharDevice) != 0 {
			return true
		}
	}
	return false
}

func (s *Styler) wrap(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return code + text + reset
}

func (s *Styler) Bold(t string) string    { return s.wrap(bold, t) }
func (s *Styler) Dim(t string) string     { return s.wrap(dim, t) }
func (s *Styler) Gray(t string) string    { return s.wrap(fgGray, t) }
func (s *Styler) White(t string) string   { return s.wrap(bold+fgWhite, t) }
func (s *Styler) Cyan(t string) string    { return s.wrap(fgCyan, t) }
func (s *Styler) BoldCyan(t string) string { return s.wrap(bold+fgCyan, t) }
func (s *Styler) Green(t string) string   { return s.wrap(fgGreen, t) }
func (s *Styler) BoldGreen(t string) string { return s.wrap(bold+fgGreen, t) }
func (s *Styler) Yellow(t string) string  { return s.wrap(fgYellow, t) }
func (s *Styler) Red(t string) string     { return s.wrap(fgRed, t) }
func (s *Styler) BoldRed(t string) string { return s.wrap(bold+fgRed, t) }
func (s *Styler) Magenta(t string) string { return s.wrap(fgMagenta, t) }
func (s *Styler) BoldMagenta(t string) string { return s.wrap(bold+fgMagenta, t) }
func (s *Styler) Blue(t string) string    { return s.wrap(fgBlue, t) }

// Pill badges for log levels and outcomes (fixed 7-column visible width).
func (s *Styler) BadgePass() string {
	if !s.color {
		return "[PASS] "
	}
	return s.wrap(bgGreenBadge, " PASS  ")
}

func (s *Styler) BadgeFault() string {
	if !s.color {
		return "[FAULT]"
	}
	return s.wrap(bgMagentaBadge, " FAULT ")
}

func (s *Styler) BadgeDrop() string {
	if !s.color {
		return "[DROP] "
	}
	return s.wrap(bgRedBadge, " DROP  ")
}

func (s *Styler) BadgeInfo() string {
	if !s.color {
		return "[INFO] "
	}
	return s.wrap(bgCyanBadge, " INFO  ")
}

func (s *Styler) BadgeWarn() string {
	if !s.color {
		return "[WARN] "
	}
	return s.wrap(bgYellowBadge, " WARN  ")
}

func (s *Styler) BadgeError() string {
	if !s.color {
		return "[ERROR]"
	}
	return s.wrap(bgRedBadge, " ERROR ")
}

// Method colors an HTTP method name and pads it to width columns.
func (s *Styler) Method(method string, width int) string {
	m := strings.ToUpper(method)
	padded := PadRight(m, width)
	switch m {
	case http.MethodGet:
		return s.BoldCyan(padded)
	case http.MethodPost:
		return s.BoldGreen(padded)
	case http.MethodPut, http.MethodPatch:
		return s.Yellow(padded)
	case http.MethodDelete:
		return s.BoldRed(padded)
	default:
		return s.White(padded)
	}
}

// ProbBar renders a visual probability gauge (e.g. "██████░░░░  60%").
func (s *Styler) ProbBar(prob float64, barWidth int) string {
	if prob < 0 {
		prob = 0
	}
	if prob > 1 {
		prob = 1
	}
	filled := int(math.Round(prob * float64(barWidth)))
	empty := barWidth - filled

	filledPart := strings.Repeat("█", filled)
	emptyPart := strings.Repeat("░", empty)
	pct := fmt.Sprintf("%3.0f%%", prob*100)

	if !s.color {
		return filledPart + emptyPart + " " + pct
	}

	var barColor string
	switch {
	case prob >= 0.75:
		barColor = fgMagenta
	case prob >= 0.40:
		barColor = fgYellow
	case prob > 0:
		barColor = fgCyan
	default:
		barColor = fgGray
	}

	return s.wrap(barColor, filledPart) + s.Gray(emptyPart) + " " + s.Bold(pct)
}

// Box renders a rounded Unicode card with an optional title embedded in the top border.
func (s *Styler) Box(title string, lines []string) string {
	maxWidth := VisibleLen(title) + 4
	for _, line := range lines {
		if w := VisibleLen(line); w > maxWidth {
			maxWidth = w
		}
	}

	innerWidth := maxWidth + 4 // 2 spaces padding on left and right
	var b strings.Builder

	// Top border
	if title != "" {
		titleVis := VisibleLen(title)
		dashes := innerWidth - titleVis - 3
		if dashes < 1 {
			dashes = 1
		}
		topLeft := s.Gray("╭─ ")
		topRight := s.Gray(" " + strings.Repeat("─", dashes) + "╮")
		b.WriteString(topLeft + title + topRight + "\n")
	} else {
		b.WriteString(s.Gray("╭"+strings.Repeat("─", innerWidth)+"╮") + "\n")
	}

	borderVert := s.Gray("│")
	for _, line := range lines {
		padded := PadRight(line, maxWidth)
		b.WriteString(borderVert + "  " + padded + "  " + borderVert + "\n")
	}

	// Bottom border
	b.WriteString(s.Gray("╰" + strings.Repeat("─", innerWidth) + "╯"))
	return b.String()
}

// Table renders a rounded Unicode table with ANSI-aware column sizing.
func (s *Styler) Table(headers []string, rows [][]string) string {
	colCount := len(headers)
	widths := make([]int, colCount)
	for i, h := range headers {
		widths[i] = VisibleLen(h)
	}
	for _, row := range rows {
		for i := 0; i < colCount && i < len(row); i++ {
			if w := VisibleLen(row[i]); w > widths[i] {
				widths[i] = w
			}
		}
	}

	buildHorizontal := func(left, mid, right string) string {
		parts := make([]string, colCount)
		for i, w := range widths {
			parts[i] = strings.Repeat("─", w+2)
		}
		return s.Gray(left + strings.Join(parts, mid) + right)
	}

	sep := s.Gray("│")
	var b strings.Builder
	b.WriteString(buildHorizontal("╭", "┬", "╮") + "\n")

	// Header row
	b.WriteString(sep)
	for i, h := range headers {
		cell := PadRight(s.Bold(h), widths[i])
		b.WriteString(" " + cell + " " + sep)
	}
	b.WriteString("\n")
	b.WriteString(buildHorizontal("├", "┼", "┤") + "\n")

	// Data rows
	for _, row := range rows {
		b.WriteString(sep)
		for i := 0; i < colCount; i++ {
			val := ""
			if i < len(row) {
				val = row[i]
			}
			b.WriteString(" " + PadRight(val, widths[i]) + " " + sep)
		}
		b.WriteString("\n")
	}

	b.WriteString(buildHorizontal("╰", "┴", "╯"))
	return b.String()
}

// RuleLine renders a subtle horizontal divider line of width columns.
func (s *Styler) RuleLine(width int) string {
	return s.Gray(strings.Repeat("─", width))
}

// VisibleLen returns the printable rune count of str after stripping ANSI escape codes.
func VisibleLen(str string) int {
	clean := ansiRegexp.ReplaceAllString(str, "")
	return utf8.RuneCountInString(clean)
}

// PadRight pads str with trailing spaces so its visible width reaches width.
func PadRight(str string, width int) string {
	vis := VisibleLen(str)
	if vis >= width {
		return str
	}
	return str + strings.Repeat(" ", width-vis)
}

// PadLeft pads str with leading spaces so its visible width reaches width.
func PadLeft(str string, width int) string {
	vis := VisibleLen(str)
	if vis >= width {
		return str
	}
	return strings.Repeat(" ", width-vis) + str
}
