package ui_test

import (
	"strings"
	"testing"

	"github.com/chaos-proxy/chaos-proxy/internal/ui"
)

func TestBoxAndTableAlignmentWithANSI(t *testing.T) {
	for _, enableColor := range []bool{false, true} {
		s := ui.NewColorStyler(enableColor)

		box := s.Box(s.BoldGreen("✔ CONFIGURATION VALID"), []string{
			s.Gray("Listen") + "   " + s.BoldCyan(":8080"),
			s.Gray("Upstream") + " " + s.White("https://jsonplaceholder.typicode.com"),
		})
		assertUniformWidth(t, "Box", box)

		table := s.Table(
			[]string{"#", "RULE", "PROBABILITY", "FAULTS"},
			[][]string{
				{s.Gray("1"), s.White("slow-users"), s.ProbBar(0.75, 8), s.Yellow("latency 1.2s±400ms")},
				{s.Gray("2"), s.White("drop-tcp"), s.ProbBar(0.35, 8), s.BoldRed("abort tcp_rst")},
			},
		)
		assertUniformWidth(t, "Table", table)
	}
}

func assertUniformWidth(t *testing.T, label, rendered string) {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) < 3 {
		t.Fatalf("%s: expected >=3 lines, got %d", label, len(lines))
	}
	want := ui.VisibleLen(lines[0])
	for i, line := range lines {
		got := ui.VisibleLen(line)
		if got != want {
			t.Fatalf("%s line %d visible width = %d, want %d\nline: %q\nfull:\n%s",
				label, i, got, want, line, rendered)
		}
	}
}
