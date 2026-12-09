// Command api starts the Wiremit transfers HTTP service.
//
// It reads its settings from environment variables (see .env.example),
// connects to PostgreSQL and serves the API until it receives Ctrl+C or a
// stop signal from Docker.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MrRings/graduate-wireremit/internal/api"
	"github.com/MrRings/graduate-wireremit/internal/config"
	"github.com/MrRings/graduate-wireremit/internal/store"
)

func main() {
	// Structured logs, one JSON object per line, which log tools can search.
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if err := run(logger); err != nil {
		logger.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

// run holds the real work of main. Returning an error, instead of calling
// os.Exit deep inside, means deferred clean-up (like closing the pool)
// always runs.
func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// ctx is cancelled when the process receives Ctrl+C (SIGINT) or
	// "docker stop" (SIGTERM). That is our signal to shut down.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: api.NewServer(store.New(pool), logger),
		// Timeouts stop slow or stuck clients from holding connections
		// open forever.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Serve in the background, so this function can wait for a stop signal.
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("listening", "port", cfg.Port)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		// The server failed to start, for example because the port is taken.
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
	}

	// Graceful shutdown: stop accepting new requests and give the ones in
	// progress up to 10 seconds to finish.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
