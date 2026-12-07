package cli

import (
	"github.com/spf13/cobra"

	"github.com/chaos-proxy/chaos-proxy/internal/ui"
)

// NewRootCmd builds the root Cobra CLI command for chaos-proxy.
func NewRootCmd(version string) *cobra.Command {
	var noColor bool

	root := &cobra.Command{
		Use:   "chaos-proxy",
		Short: "Local fault-injection HTTP/HTTPS reverse proxy for resilience testing",
		Long: `chaos-proxy sits between your local frontend/backend and upstream APIs,
injecting configurable network chaos (latency, jitter, HTTP 429/5xx errors,
TCP connection resets, and JSON payload mutations) driven by a hot-reloaded YAML config.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			ui.SetNoColor(noColor)
		},
	}

	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "Disable colored terminal output")

	root.AddCommand(
		newRunCmd(version),
		newDesktopCmd(version),
		newValidateCmd(),
		newInitCmd(),
	)

	return root
}
