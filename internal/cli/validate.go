package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/ui"
)

func newValidateCmd() *cobra.Command {
	var cfgPath string

	cmd := &cobra.Command{
		Use:     "validate",
		Short:   "Validate syntax and rules of a chaos YAML configuration file",
		Example: `  chaos-proxy validate -c chaos.yaml`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.LoadFile(cfgPath)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			s := ui.NewStyler(out)

			title := s.BoldGreen("✔ CONFIGURATION VALID")
			summaryLines := []string{
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Config File"), 13), s.White(cfgPath)),
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Listen"), 13), s.BoldCyan(cfg.Proxy.Listen)),
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Upstream"), 13), s.White(cfg.Proxy.Target)),
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Timeout"), 13), s.Cyan(cfg.Proxy.Timeout.String())),
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Total Rules"), 13), s.BoldMagenta(fmt.Sprintf("%d", len(cfg.Rules)))),
			}

			_, _ = fmt.Fprintf(out, "\n%s\n", s.Box(title, summaryLines))

			if len(cfg.Rules) > 0 {
				headers := []string{"#", "RULE NAME", "MATCH", "PROBABILITY", "INJECTED FAULTS"}
				rows := make([][]string, 0, len(cfg.Rules))
				for i, r := range cfg.Rules {
					rows = append(rows, []string{
						s.Gray(fmt.Sprintf("%d", i+1)),
						s.White(r.Name),
						summarizeMatch(r.Match, s),
						s.ProbBar(r.Probability, 8),
						summarizeFaultsStyled(r.Faults, s),
					})
				}
				_, _ = fmt.Fprintf(out, "\n%s\n\n", s.Table(headers, rows))
			}

			return nil
		},
	}

	cmd.Flags().StringVarP(&cfgPath, "config", "c", "chaos.yaml", "Path to YAML configuration file to validate")
	return cmd
}

func summarizeMatch(m config.MatchConfig, s *ui.Styler) string {
	var parts []string
	if len(m.Methods) > 0 {
		parts = append(parts, s.BoldCyan(strings.ToUpper(strings.Join(m.Methods, "|"))))
	} else {
		parts = append(parts, s.Gray("ANY"))
	}

	switch {
	case m.Path != "":
		parts = append(parts, m.Path)
	case m.PathPrefix != "":
		parts = append(parts, m.PathPrefix+"*")
	case m.PathRegex != "":
		parts = append(parts, s.Cyan("~"+m.PathRegex))
	default:
		parts = append(parts, s.Gray("/*"))
	}

	if len(m.Headers) > 0 {
		parts = append(parts, s.Yellow(fmt.Sprintf("+%d hdr", len(m.Headers))))
	}
	return strings.Join(parts, " ")
}

func summarizeFaultsStyled(f config.FaultsConfig, s *ui.Styler) string {
	var parts []string
	if f.Latency != nil {
		if f.Latency.Jitter > 0 {
			parts = append(parts, s.Yellow(fmt.Sprintf("latency %s±%s", f.Latency.Delay, f.Latency.Jitter)))
		} else {
			parts = append(parts, s.Yellow(fmt.Sprintf("latency %s", f.Latency.Delay)))
		}
	}
	if f.Status != nil {
		parts = append(parts, s.BoldRed(fmt.Sprintf("status %d", f.Status.Code)))
	}
	if f.Abort != nil {
		parts = append(parts, s.BoldRed(fmt.Sprintf("abort %s", f.Abort.Mode)))
	}
	if f.JSONOverride != nil {
		parts = append(parts, s.BoldMagenta(fmt.Sprintf("json %s", f.JSONOverride.Mode)))
	}
	return strings.Join(parts, s.Gray(" · "))
}
