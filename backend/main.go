package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Punto de entrada: arranca el servidor y espera una señal para apagarlo.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := run(ctx)
	if err != nil {
		slog.Error("in main function: ", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	// .env variables
	DATABASE_URL := os.Getenv("DATABASE_URL")
	if DATABASE_URL == "" {
		return fmt.Errorf("DATABASE_URL not set")
	}

	MEDIA_ROOT := getenv("MEDIA_ROOT", "./media")
	PORT := getenv("PORT", "8080")

	// App
	pool, err := composeDatabase(ctx, DATABASE_URL)
	if err != nil {
		return err
	}
	defer pool.Close()

	app := buildApp(pool, MEDIA_ROOT)

	errCh := make(chan error, 1) // Size 1 para evitar bloqueo
	go func() {
		errCh <- app.Listen(":" + PORT)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("servidor: %w", err)
	case <-ctx.Done():
		slog.Info("apagando servidor...")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		return app.ShutdownWithContext(shutdownCtx)
	}
}

func getenv(key string, def string) string {
	env := os.Getenv(key)
	if env == "" {
		return def
	}

	return env
}
