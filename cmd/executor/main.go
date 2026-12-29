package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/varadisthedev/go-execution-engine/internal/api"
	"github.com/varadisthedev/go-execution-engine/internal/engine"
)

func setting(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func number(name string, fallback int, minimum int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < minimum {
		log.Fatalf("%s must be an integer >= %d", name, minimum)
	}
	return n
}

func main() {
	key := os.Getenv("EXECUTION_SERVICE_API_KEY")
	if key == "" {
		log.Fatal("EXECUTION_SERVICE_API_KEY is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	executor := engine.New(setting("SANDBOX_IMAGE", "go-executor:local"))
	server := &http.Server{
		Addr: setting("LISTEN_ADDR", "127.0.0.1:"+setting("PORT", "3000")),
		Handler: api.New(api.Config{
			APIKey:           key,
			MaxConcurrent:    number("MAX_CONCURRENT_EXECUTIONS", max(2, runtime.NumCPU()), 1),
			MaxQueue:         number("MAX_QUEUE_SIZE", 64, 0),
			MaxBatch:         number("MAX_BATCH_RUNS", 50, 1),
			DefaultTimeoutMs: number("DEFAULT_TIMEOUT_MS", 5000, 1),
			HardMaxTimeoutMs: number("HARD_MAX_TIMEOUT_MS", 15000, 1),
			Version:          "0.1.0",
		}, executor),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	done := make(chan error, 1)
	go func() {
		log.Printf("Engine listening on %s", server.Addr)
		done <- server.ListenAndServe()
	}()

	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
			_ = server.Close()
		}
	}
}
