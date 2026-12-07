package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/chaos-proxy/chaos-proxy/internal/config"
	"github.com/chaos-proxy/chaos-proxy/internal/desktop"
	"github.com/chaos-proxy/chaos-proxy/internal/proxy"
	"github.com/chaos-proxy/chaos-proxy/internal/telemetry"
)

func newDesktopCmd(version string) *cobra.Command {
	var (
		cfgPath        string
		listenOverride string
		targetOverride string
		noWatch        bool
		width          int
		height         int
	)

	cmd := &cobra.Command{
		Use:   "desktop",
		Short: "Launch Chaos Proxy as a native macOS desktop application",
		Example: `  chaos-proxy desktop
  chaos-proxy desktop -c configs/chaos.example.yaml`,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedCfgPath, err := resolveDesktopConfigPath(cfgPath, cmd.Flags().Changed("config"))
			if err != nil {
				return err
			}

			applyOverrides := func(c *config.Config) error {
				if listenOverride != "" {
					c.Proxy.Listen = listenOverride
				}
				if targetOverride != "" {
					c.Proxy.Target = targetOverride
				}
				return nil
			}

			cfg, err := config.LoadFileWithTransform(resolvedCfgPath, applyOverrides)
			if err != nil {
				return err
			}

			logger := telemetry.NewLogger(os.Stdout)
			stats := telemetry.NewCollector()

			ln, err := net.Listen("tcp", cfg.Proxy.Listen)
			if err != nil && listenOverride == "" {
				// Fallback to an available local port if :8080 is already occupied
				// so launching the .app bundle from Finder never fails silently.
				logger.Warnf("Port %s busy (%v), binding to an available local port...", cfg.Proxy.Listen, err)
				ln, err = net.Listen("tcp", "127.0.0.1:0")
			}
			if err != nil {
				return fmt.Errorf("listen on %s: %w", cfg.Proxy.Listen, err)
			}

			actualAddr := displayAddr(ln.Addr().String())
			cfg.Proxy.Listen = actualAddr
			store := config.NewStore(cfg)

			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()

			// Forward terminal SIGINT/SIGTERM to close the native Cocoa window cleanly.
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
			go func() {
				select {
				case <-sigCh:
					desktop.RequestQuit()
				case <-ctx.Done():
				}
			}()
			defer signal.Stop(sigCh)

			watchEnabled := false
			if !noWatch {
				watchEnabled = true
				go func() {
					_ = config.Watch(ctx, resolvedCfgPath, store, 100*time.Millisecond, config.WatchCallbacks{
						Transform: func(c *config.Config) error {
							c.Proxy.Listen = actualAddr
							if targetOverride != "" {
								c.Proxy.Target = targetOverride
							}
							return nil
						},
						OnReload: func(_, next *config.Config) {
							stats.RecordConfigReload()
							logger.Reloadf("Config reloaded from %s (target=%s, rules=%d)", resolvedCfgPath, next.Proxy.Target, len(next.Rules))
						},
						OnError: func(err error) {
							stats.RecordConfigReloadError()
							logger.Warnf("Config reload rejected: %v", err)
						},
					})
				}()
			}

			handler := proxy.NewHandler(proxy.Options{
				Store:      store,
				Stats:      stats,
				Logger:     logger,
				ConfigPath: resolvedCfgPath,
			})

			srv := &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: 10 * time.Second,
				BaseContext: func(_ net.Listener) context.Context {
					return ctx
				},
			}

			uiURL := "http://" + actualAddr + "/__chaos/ui/"
			logger.PrintBanner(telemetry.BannerInfo{
				Version:      version,
				ListenURL:    "http://" + actualAddr,
				TargetURL:    cfg.Proxy.Target,
				DashboardURL: "Native macOS Desktop Window",
				StatsURL:     "http://" + actualAddr + "/__chaos/stats",
				ConfigPath:   resolvedCfgPath,
				RuleCount:    len(cfg.Rules),
				HotReload:    watchEnabled,
			})

			go func() {
				if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
					logger.Errorf("HTTP server error: %v", serveErr)
					desktop.RequestQuit()
				}
			}()

			winTitle := fmt.Sprintf("Chaos Proxy v%s — http://%s → %s", version, actualAddr, cfg.Proxy.Target)
			return desktop.Run(winTitle, uiURL, width, height, func() {
				cancel()
				shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer shutCancel()
				_ = srv.Shutdown(shutCtx)
				logger.PrintSummary(stats.Snapshot())
			})
		},
	}

	cmd.Flags().StringVarP(&cfgPath, "config", "c", "chaos.yaml", "Path to YAML configuration file")
	cmd.Flags().StringVarP(&listenOverride, "listen", "l", "", "Override listen address (e.g. :8080)")
	cmd.Flags().StringVarP(&targetOverride, "target", "t", "", "Override upstream target URL")
	cmd.Flags().BoolVar(&noWatch, "no-watch", false, "Disable automatic YAML hot-reload")
	cmd.Flags().IntVar(&width, "width", 1320, "Initial desktop window width")
	cmd.Flags().IntVar(&height, "height", 840, "Initial desktop window height")

	return cmd
}

func resolveDesktopConfigPath(cfgPath string, explicit bool) (string, error) {
	if explicit {
		if _, err := os.Stat(cfgPath); err != nil {
			return "", fmt.Errorf("config %q: %w", cfgPath, err)
		}
		return cfgPath, nil
	}

	// 1. Prefer ./chaos.yaml or ./configs/chaos.example.yaml in current workspace.
	for _, candidate := range []string{cfgPath, "configs/chaos.example.yaml"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}

	// 2. Fall back to writable ~/Library/Application Support/ChaosProxy/chaos.yaml (for .app bundle launches).
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	appSupportDir := filepath.Join(home, "Library", "Application Support", "ChaosProxy")
	if err := os.MkdirAll(appSupportDir, 0o755); err != nil {
		return "", err
	}
	userCfg := filepath.Join(appSupportDir, "chaos.yaml")
	if _, err := os.Stat(userCfg); err == nil {
		return userCfg, nil
	}

	// Seed from bundled Contents/Resources/chaos.yaml if present, else starterConfigYAML.
	seed := []byte(starterConfigYAML)
	if exe, exeErr := os.Executable(); exeErr == nil {
		bundled := filepath.Join(filepath.Dir(exe), "..", "Resources", "chaos.yaml")
		if data, readErr := os.ReadFile(bundled); readErr == nil {
			seed = data
		}
	}
	if err := os.WriteFile(userCfg, seed, 0o644); err != nil {
		return "", err
	}
	return userCfg, nil
}
