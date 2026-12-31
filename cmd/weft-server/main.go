package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/omegaatt36/weft/internal/handler/httpapi"
	"github.com/omegaatt36/weft/internal/repository/serverfs"
	"github.com/omegaatt36/weft/internal/service/backup"
)

const serverVersion = "0.1.0"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cmd := &cli.Command{
		Name:    "weft-server",
		Usage:   "Weft sync and backup HTTP server",
		Version: serverVersion,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "addr",
				Value:   ":8080",
				Usage:   "HTTP listen address",
				Sources: cli.EnvVars("WEFT_SERVER_ADDR"),
			},
			&cli.StringFlag{
				Name:    "data",
				Value:   "./data/weft-server",
				Usage:   "Server vault and backup storage directory",
				Sources: cli.EnvVars("WEFT_SERVER_DATA"),
			},
			&cli.StringFlag{
				Name:    "token",
				Usage:   "Bearer token for API auth",
				Sources: cli.EnvVars("WEFT_SERVER_TOKEN"),
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runServer(ctx, cmd, logger)
		},
	}

	if err := cmd.Run(ctx, os.Args); err != nil {
		logger.Error("weft-server failed", "err", err)
		os.Exit(1)
	}
}

func runServer(ctx context.Context, cmd *cli.Command, logger *slog.Logger) error {
	addr := cmd.String("addr")
	dataDir := cmd.String("data")
	authToken := cmd.String("token")

	store, err := serverfs.NewStore(dataDir)
	if err != nil {
		return fmt.Errorf("initialize server store %q: %w", dataDir, err)
	}
	backupSvc, err := backup.New(backup.Params{
		Vaults:    store,
		Snapshots: store,
		Logger:    logger,
	})
	if err != nil {
		return fmt.Errorf("initialize backup service: %w", err)
	}
	handler, err := httpapi.NewHandler(httpapi.Params{
		Service:   backupSvc,
		AuthToken: authToken,
		Version:   serverVersion,
		Logger:    logger,
	})
	if err != nil {
		return fmt.Errorf("initialize http handler: %w", err)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("weft-server listening", "addr", addr, "data", dataDir, "auth_enabled", authToken != "")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("listen and serve: %w", err)
	case <-ctx.Done():
		logger.Info("shutting down weft-server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		return nil
	}
}
