// Command jarvis is the local core: project sheets and process lifecycle.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"jarvis.local/core/internal/config"
	"jarvis.local/core/internal/core"
	"jarvis.local/core/internal/module"
	"jarvis.local/core/internal/modules/databases"
	"jarvis.local/core/internal/version"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Parse(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if cfg.Version {
		fmt.Println(version.Version)
		os.Exit(0)
	}
	// Modules are registered here, not inside the core packages.
	// Example: app, err := core.Open(cfg, log, []module.Module{hello.New()})
	app, err := core.Open(cfg, log, []module.Module{databases.New()})
	if err != nil {
		log.Error("démarrage", "err", err)
		os.Exit(1)
	}
	if cfg.PrintToken {
		fmt.Println(app.Token())
	}
	log.Info("jarvis",
		"version", version.Version,
		"listen", cfg.Listen,
		"data", cfg.DataDir,
		"token_file", cfg.DataDir+"/token",
	)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Error("arrêt", "err", err)
		os.Exit(1)
	}
}
