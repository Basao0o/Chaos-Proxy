package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/chaos-proxy/chaos-proxy/internal/ui"
)

const starterConfigYAML = `version: "1"

proxy:
  listen: ":8080"
  target: "https://jsonplaceholder.typicode.com"
  timeout: 15s

rules:
  # 1. Inject latency + symmetric jitter to test loading states and client timeouts
  - name: "slow-users-list"
    match:
      methods: ["GET"]
      path_prefix: "/users"
    probability: 0.75
    faults:
      latency:
        delay: 1200ms
        jitter: 400ms

  # 2. Simulate rate-limiting (HTTP 429) or server errors (HTTP 500/503)
  - name: "rate-limit-posts"
    match:
      methods: ["POST"]
      path: "/posts"
    probability: 0.50
    faults:
      latency:
        delay: 250ms
      status:
        code: 429
        headers:
          Retry-After: "5"
        body: '{"error": "rate_limit_exceeded", "message": "Too many requests"}'

  # 3. Drop TCP connections abruptly (tcp_rst or mid_stream truncation)
  - name: "drop-comments-connection"
    match:
      methods: ["GET"]
      path_regex: "^/posts/[0-9]+/comments$"
    probability: 0.30
    faults:
      abort:
        mode: "tcp_rst"

  # 4. Patch JSON fields returned by the real upstream API on the fly
  - name: "tamper-todo-payload"
    match:
      methods: ["GET"]
      path_prefix: "/todos/"
    probability: 1.0
    faults:
      json_override:
        mode: "patch"
        patch:
          completed: true
          title: "[CHAOS INJECTED] Mutated response payload"
`

func newInitCmd() *cobra.Command {
	var (
		outPath string
		force   bool
	)

	cmd := &cobra.Command{
		Use:     "init",
		Short:   "Generate a starter chaos.yaml configuration file",
		Example: `  chaos-proxy init -o chaos.yaml`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !force {
				if _, err := os.Stat(outPath); err == nil {
					return fmt.Errorf("file %q already exists (use --force to overwrite)", outPath)
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}

			if err := os.WriteFile(outPath, []byte(starterConfigYAML), 0o644); err != nil {
				return fmt.Errorf("write %q: %w", outPath, err)
			}

			out := cmd.OutOrStdout()
			s := ui.NewStyler(out)

			title := s.BoldGreen("✔ STARTER CONFIG CREATED")
			lines := []string{
				fmt.Sprintf("%s  %s", ui.PadRight(s.Gray("Saved To"), 12), s.White(outPath)),
				"",
				s.Gray("Next steps:"),
				fmt.Sprintf("  %s %s", s.BoldCyan("1."), s.White(fmt.Sprintf("chaos-proxy validate -c %s", outPath))),
				fmt.Sprintf("  %s %s", s.BoldCyan("2."), s.White(fmt.Sprintf("chaos-proxy run -c %s", outPath))),
				fmt.Sprintf("  %s %s", s.BoldCyan("3."), s.Cyan("curl -i http://localhost:8080/todos/1")),
			}
			_, _ = fmt.Fprintf(out, "\n%s\n\n", s.Box(title, lines))
			return nil
		},
	}

	cmd.Flags().StringVarP(&outPath, "output", "o", "chaos.yaml", "Output path for generated YAML file")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Overwrite output file if it already exists")
	return cmd
}
