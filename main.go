package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	defaultHTTPAddress = ":8080"
	shutdownTimeout    = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	signalCtx, stopSignals := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stopSignals()

	service := NewService(NewStore())
	pool, err := NewWorkerPool(service, 3, 5)
	if err != nil {
		return fmt.Errorf("start worker pool: %w", err)
	}

	handler, err := NewHTTPHandler(service, pool)
	if err != nil {
		return fmt.Errorf("create HTTP handler: %w", err)
	}

	address := os.Getenv("SIS_HTTP_ADDR")
	if address == "" {
		address = defaultHTTPAddress
	}
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      35 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	var serverErr error
	select {
	case <-signalCtx.Done():
		log.Println("shutdown signal received")
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			serverErr = fmt.Errorf("HTTP server: %w", err)
		}
	}

	pool.BeginShutdown()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	httpErr := server.Shutdown(shutdownCtx)
	if httpErr != nil {
		_ = server.Close()
	}
	workerErr := pool.Shutdown(shutdownCtx)

	if httpErr != nil || workerErr != nil {
		return errors.Join(serverErr, wrapShutdownErrors(httpErr, workerErr))
	}
	return serverErr
}

func wrapShutdownErrors(serverErr, workerErr error) error {
	var errs []error
	if serverErr != nil {
		errs = append(errs, fmt.Errorf("HTTP graceful shutdown: %w", serverErr))
	}
	if workerErr != nil {
		errs = append(errs, fmt.Errorf("worker pool shutdown: %w", workerErr))
	}
	return errors.Join(errs...)
}
