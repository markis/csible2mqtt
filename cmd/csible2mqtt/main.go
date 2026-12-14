// Package main is the entry point for the csible2mqtt bridge, which reads
// Chandler Systems BLE water treatment devices and publishes them to MQTT.
package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"csible2mqtt/internal/config"
	"csible2mqtt/internal/controller"
	"csible2mqtt/pkg/version"
)

func main() {
	// Parse command line flags
	var (
		configPath     = flag.String("config", "", "Path to configuration file")
		showVersion    = flag.Bool("version", false, "Show version and exit")
		showHelp       = flag.Bool("help", false, "Show help and exit")
		runHealthcheck = flag.Bool("healthcheck", false, "Check the heartbeat file freshness and exit")
	)
	flag.Parse()

	// Container health check: the shell-free runtime image invokes the
	// binary directly. Verify the application is delivering updates.
	if *runHealthcheck {
		os.Exit(healthcheck(os.Getenv("HEALTHCHECK_FILE"), time.Now()))
	}

	// Show version
	if *showVersion {
		if _, err := os.Stdout.WriteString(version.BuildInfo() + "\n"); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to write version: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Show help
	if *showHelp {
		if err := showUsage(); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to show usage: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Load configuration
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	// Setup logger based on configuration
	logger := setupLogger(cfg.General.Verbosity)

	logger.Info("Starting application", "version", version.Version)
	logger.Debug("Configuration loaded",
		"devices", len(cfg.Devices),
		"mqtt_host", cfg.MQTT.Host,
		"adapter", cfg.BLE.Adapter)

	// Create and run controller
	ctrl, err := controller.New(cfg, logger)
	if err != nil {
		logger.Error("Failed to create controller", "error", err)
		os.Exit(1)
	}

	// Run the application
	if err := ctrl.Run(); err != nil {
		logger.Error("Application error", "error", err)
		os.Exit(1)
	}
}

// healthcheckMaxAge bounds the heartbeat file age for the container health
// check: no device update for five minutes means self-recovery failed.
const healthcheckMaxAge = 5 * time.Minute

// writeStatusf writes a human-readable health verdict to stdout. The exit code
// is the contract the container runtime reads, so a failed write is reported
// on stderr without changing the verdict.
func writeStatusf(format string, args ...any) {
	if _, err := fmt.Fprintf(os.Stdout, format, args...); err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: failed to write status: %v\n", err)
	}
}

// healthcheck reports the container health from the heartbeat file's
// freshness. The application touches HEALTHCHECK_FILE on every device
// update and device acquisition; an empty path disables the check.
func healthcheck(path string, now time.Time) int {
	if path == "" {
		writeStatusf("healthcheck disabled (HEALTHCHECK_FILE not set)\n")
		return 0
	}

	info, err := os.Stat(filepath.Clean(path)) //nolint:gosec // operator-provided env var, cleaned before use
	if err != nil {
		writeStatusf("healthcheck file not found\n")
		return 1
	}

	age := now.Sub(info.ModTime())
	if age > healthcheckMaxAge {
		writeStatusf("may be stalled (last update: %s ago)\n", age.Round(time.Second))
		return 1
	}

	writeStatusf("healthy (last update: %s ago)\n", age.Round(time.Second))
	return 0
}

// setupLogger configures the logger based on verbosity level.
func setupLogger(verbosity string) *slog.Logger {
	var level slog.Level
	var output io.Writer = os.Stdout

	switch strings.ToLower(verbosity) {
	case "none":
		output = io.Discard
		level = slog.LevelDebug // Doesn't matter since output is discarded
	case "error", "critical":
		level = slog.LevelError
	case "warning":
		level = slog.LevelWarn
	case "info":
		level = slog.LevelInfo
	case "debug":
		level = slog.LevelDebug
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{
		Level: level,
	}

	handler := slog.NewTextHandler(output, opts)
	return slog.New(handler)
}

// showUsage displays usage information.
func showUsage() error {
	usage := version.BuildInfo() + `
Chandler Systems BLE to MQTT Bridge for Home Assistant

Usage: csible2mqtt [OPTIONS]

Options:
  -config string    Path to configuration file
  -version         Show version information and exit
  -help            Show this help message and exit

Configuration file search order:
  1. /data/options.json (Home Assistant add-on)
  2. /data/options.yaml
  3. /data/options.yml
  4. /etc/csible2mqtt.yaml
  5. Path specified by -config flag

For more information, visit: https://github.com/markis/csible2mqtt
`
	if _, err := os.Stdout.WriteString(usage); err != nil {
		return fmt.Errorf("failed to write usage: %w", err)
	}

	return nil
}
