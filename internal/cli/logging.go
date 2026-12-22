package cli

import (
	"io"
	"log/slog"
)

func enableDebugLoggingTo(w io.Writer) {
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})))
}
