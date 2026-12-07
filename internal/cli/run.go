package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/proxy"
	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

func newRunCmd(version string) *cobra.Command {
	var (
		cfgPath        string
		listenOverride string
		targetOverride string
		noWatch        bool
	)

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Start the Chaos Proxy HTTP server",
		Example: `  chaos-proxy run -c chaos.yaml
  chaos-proxy run -c configs/chaos.example.yaml --listen :9090
  chaos-proxy run -c chaos.yaml --target http://localhost:3000`,
		RunE: func(cmd *cobra.Command, args []string) error {
			applyOverrides := func(c *config.Config) error {
				if listenOverride != "" {
					c.Proxy.Listen = listenOverride
				}
				if targetOverride != "" {
					c.Proxy.Target = targetOverride
				}
				return nil
			}

			cfg, err := loadInitialConfig(cfgPath, cmd.Flags().Changed("config"), listenOverride, targetOverride, applyOverrides)
			if err != nil {
				return err
			}

			logger := telemetry.NewLogger(os.Stdout)
			stats := telemetry.NewCollector()
			store := config.NewStore(cfg)

			ln, err := net.Listen("tcp", cfg.Proxy.Listen)
			if err != nil {
				return fmt.Errorf("listen on %s: %w", cfg.Proxy.Listen, err)
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			watchEnabled := false
			if !noWatch {
				if _, statErr := os.Stat(cfgPath); statErr == nil {
					watchEnabled = true
					go func() {
						watchErr := config.Watch(ctx, cfgPath, store, 100*time.Millisecond, config.WatchCallbacks{
							Transform: applyOverrides,
							OnReload: func(_, next *config.Config) {
								stats.RecordConfigReload()
								logger.Reloadf("Config reloaded from %s (target=%s, rules=%d)", cfgPath, next.Proxy.Target, len(next.Rules))
							},
							OnError: func(err error) {
								stats.RecordConfigReloadError()
								logger.Warnf("Config reload rejected, keeping previous config: %v", err)
							},
						})
						if watchErr != nil {
							logger.Warnf("Hot-reload watcher stopped: %v", watchErr)
						}
					}()
				}
			}

			handler := proxy.NewHandler(proxy.Options{
				Store:      store,
				Stats:      stats,
				Logger:     logger,
				ConfigPath: cfgPath,
			})

			srv := &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: 10 * time.Second,
				BaseContext: func(_ net.Listener) context.Context {
					return ctx
				},
			}

			addr := displayAddr(ln.Addr().String())
			logger.PrintBanner(telemetry.BannerInfo{
				Version:      version,
				ListenURL:    "http://" + addr,
				TargetURL:    cfg.Proxy.Target,
				DashboardURL: "http://" + addr + "/__chaos/ui/",
				StatsURL:     "http://" + addr + "/__chaos/stats",
				ConfigPath:   cfgPath,
				RuleCount:    len(cfg.Rules),
				HotReload:    watchEnabled,
			})

			errCh := make(chan error, 1)
			go func() {
				if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
					errCh <- serveErr
				}
				close(errCh)
			}()

			select {
			case <-ctx.Done():
				logger.Infof("Shutting down gracefully...")
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if shutErr := srv.Shutdown(shutCtx); shutErr != nil {
					return fmt.Errorf("graceful shutdown: %w", shutErr)
				}
				logger.PrintSummary(stats.Snapshot())
				return nil
			case serveErr := <-errCh:
				return serveErr
			}
		},
	}

	cmd.Flags().StringVarP(&cfgPath, "config", "c", "chaos.yaml", "Path to YAML configuration file")
	cmd.Flags().StringVarP(&listenOverride, "listen", "l", "", "Override listen address (e.g. :8080)")
	cmd.Flags().StringVarP(&targetOverride, "target", "t", "", "Override upstream target URL (e.g. https://api.example.com)")
	cmd.Flags().BoolVar(&noWatch, "no-watch", false, "Disable automatic YAML hot-reload")

	return cmd
}

func loadInitialConfig(
	cfgPath string,
	explicitCfg bool,
	listenOverride string,
	targetOverride string,
	transform func(*config.Config) error,
) (*config.Config, error) {
	if _, err := os.Stat(cfgPath); err == nil {
		return config.LoadFileWithTransform(cfgPath, transform)
	} else if !errors.Is(err, os.ErrNotExist) || explicitCfg {
		return nil, fmt.Errorf("load config %q: %w (run 'chaos-proxy init' to generate a starter config)", cfgPath, err)
	}

	if targetOverride == "" {
		return nil, fmt.Errorf("config file %q not found; run 'chaos-proxy init' or pass --target <url>", cfgPath)
	}

	cfg := &config.Config{
		Version: "1",
		Proxy: config.ProxyConfig{
			Listen: listenOverride,
			Target: targetOverride,
		},
	}
	if err := config.ValidateAndCompile(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func displayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "localhost:" + port
	}
	return addr
}
