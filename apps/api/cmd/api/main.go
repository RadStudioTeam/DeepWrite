// DeepWrite API entry point. All wiring lives in internal/bootstrap; this file
// only starts the process and reports fatal startup errors.
package main

import (
	"log/slog"
	"os"

	"deepwrite/api/internal/bootstrap"
)

func main() {
	if err := bootstrap.Run(); err != nil {
		// The logger may not be configured yet (config error), so write a
		// single structured line to stderr without dumping config/secrets.
		slog.Error("deepwrite api failed to start", "error", err)
		os.Exit(1)
	}
}
