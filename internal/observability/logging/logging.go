// Package logging builds Veyra's structured logger. Every component uses
// the same slog.Logger construction so log shape (fields, level
// filtering, output format) is consistent across cmd/veyra-server,
// cmd/veyra-cli, and every internal package.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Options configures the logger New builds. Zero value is not generally
// useful; callers typically derive Options from a loaded config.Config.
type Options struct {
	// Level is one of "debug", "info", "warn", "error" (case-insensitive).
	Level string
	// Format is one of "json" or "text" (case-insensitive).
	Format string
	// Output is where log records are written. Defaults to os.Stderr if nil.
	Output io.Writer
}

// New builds a *slog.Logger per opts. It returns an error if Level or
// Format is not a recognized value, so misconfiguration is caught at
// startup rather than silently falling back to a default.
func New(opts Options) (*slog.Logger, error) {
	level, err := parseLevel(opts.Level)
	if err != nil {
		return nil, err
	}

	out := opts.Output
	if out == nil {
		out = os.Stderr
	}

	handlerOpts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	switch strings.ToLower(opts.Format) {
	case "json":
		handler = slog.NewJSONHandler(out, handlerOpts)
	case "text", "":
		handler = slog.NewTextHandler(out, handlerOpts)
	default:
		return nil, fmt.Errorf("logging: unknown format %q (want json or text)", opts.Format)
	}

	return slog.New(handler), nil
}

func parseLevel(level string) (slog.Level, error) {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging: unknown level %q (want debug, info, warn, or error)", level)
	}
}
