package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type healthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
}

func Serve(version string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", address, err)
	}

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "acx-runtime",
		Version: version,
	}, nil)
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return mcpServer },
		nil,
	)

	var ready atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeHealth(w, r, http.StatusOK, "ok", version)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			writeHealth(w, r, http.StatusServiceUnavailable, "not_ready", version)
			return
		}
		writeHealth(w, r, http.StatusOK, "ready", version)
	})
	mux.Handle("/mcp", mcpHandler)

	httpServer := &http.Server{
		Addr:              address,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ready.Store(true)
	log.Printf("ACX Runtime %s", version)
	log.Printf("HTTP   http://%s", address)
	log.Printf("Health http://%s/healthz", address)
	log.Printf("Ready  http://%s/readyz", address)
	log.Printf("MCP    http://%s/mcp", address)
	log.Printf("Status READY (loopback only; Ctrl+C to stop)",)

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.Serve(listener)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		ready.Store(false)
		if errors.Is(err, http.ErrServerClosed) { return nil }
		return fmt.Errorf("ACX runtime server: %w", err)
	case <-ctx.Done():
		ready.Store(false)
		log.Print("ACX Runtime shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			_ = httpServer.Close()
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("ACX runtime server: %w", err)
		}
		log.Print("ACX Runtime stopped.")
		return nil
	}
}

func writeHealth(w http.ResponseWriter, r *http.Request, status int, state, version string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(healthResponse{
		Status: state, Service: "acx-runtime", Version: version,
	})
}
