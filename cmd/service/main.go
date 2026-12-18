package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	"github.com/olgapark/avito-labs/internal/config"
	"github.com/olgapark/avito-labs/internal/container"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listen := net.ListenConfig{}
	grpcListener, err := listen.Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen gRPC: %w", err)
	}
	defer func() { _ = grpcListener.Close() }()
	app, err := container.New(ctx, cfg)
	if err != nil {
		return err
	}
	serverErrors := make(chan error, 2)
	go func() { serverErrors <- app.Server.ListenAndServe() }()
	go func() { serverErrors <- app.GRPC.Serve(grpcListener) }()
	app.Logger.InfoContext(ctx, "service started", "http_addr", cfg.HTTPAddr, "grpc_addr", cfg.GRPCAddr)
	select {
	case <-ctx.Done():
		stop()
	case err = <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) || errors.Is(err, grpc.ErrServerStopped) {
			err = nil
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- app.Shutdown(shutdownCtx) }()
	var shutdownErr error
	select {
	case shutdownErr = <-shutdownDone:
	case <-shutdownCtx.Done():
		shutdownErr = shutdownCtx.Err()
	}
	if shutdownErr != nil {
		app.Logger.ErrorContext(shutdownCtx, "service shutdown failed", "error", shutdownErr)
		return errors.Join(err, shutdownErr)
	}
	app.Logger.InfoContext(shutdownCtx, "service stopped")
	return err
}
