package runtime

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	packaging "github.com/artintensifies/acx/internal/package"
)

const (
	hostMaxEntries = 10000
	hostMaxEntrySize = 512 << 20
	hostMaxTotalSize = 2 << 30
)

type hostHealth struct {
	Status string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
	Container string `json:"container"`
	Tools int `json:"tools"`
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusRecorder) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func ServeContainer(version string, port int, packagePath string) error {
	if port < 1 || port > 65535 { return fmt.Errorf("port must be between 1 and 65535") }
	resolved, err := discoverPackage(packagePath)
	if err != nil { return err }
	containerName := strings.TrimSuffix(filepath.Base(resolved), filepath.Ext(resolved))
	if err := packaging.Inspect(resolved); err != nil { return fmt.Errorf("container validation failed: %w", err) }
	executable, cleanup, err := extractRuntime(resolved)
	if err != nil { return err }
	defer cleanup()

	command := exec.Command(executable)
	command.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name:"acx-host", Version:version}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command:command}, nil)
	if err != nil { return fmt.Errorf("start MCP container %q: %w", containerName, err) }
	defer session.Close()

	host := mcp.NewServer(&mcp.Implementation{Name:"acx-runtime", Version:version}, nil)
	toolCount := 0
	for tool, listErr := range session.Tools(ctx, nil) {
		if listErr != nil { return fmt.Errorf("discover tools from %q: %w", containerName, listErr) }
		if tool == nil || strings.TrimSpace(tool.Name) == "" { continue }
		toolCopy := *tool
		toolName := tool.Name
		host.AddTool(&toolCopy, func(callCtx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			started := time.Now()
			log.Printf("INFO  Tool execution started: %s", toolName)
			result, callErr := session.CallTool(callCtx, &mcp.CallToolParams{Name:toolName, Arguments:req.Params.Arguments, Meta:req.Params.Meta})
			elapsed := time.Since(started).Round(time.Millisecond)
			if callErr != nil {
				log.Printf("ERROR Tool execution failed: %s (%s): %v", toolName, elapsed, callErr)
				return nil, callErr
			}
			if result != nil && result.IsError {
				log.Printf("WARN  Tool execution returned an error result: %s (%s)", toolName, elapsed)
			} else {
				log.Printf("INFO  Tool execution completed: %s (%s) success", toolName, elapsed)
			}
			return result, nil
		})
		toolCount++
	}
	if toolCount == 0 { return fmt.Errorf("container %q started but exposes no MCP tools; refusing to serve an empty container", containerName) }

	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	listener, err := net.Listen("tcp", address)
	if err != nil { return fmt.Errorf("listen on %s: %w", address, err) }
	var ready atomic.Bool
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, r *http.Request, status int, state string) {
		if r.Method != http.MethodGet { w.Header().Set("Allow", http.MethodGet); http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(hostHealth{Status:state, Service:"acx-runtime", Version:version, Container:containerName, Tools:toolCount})
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { write(w, r, http.StatusOK, "ok") })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() { write(w, r, http.StatusServiceUnavailable, "not_ready"); return }
		write(w, r, http.StatusOK, "ready")
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return host }, nil)
	mux.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		log.Printf("INFO  MCP request received: %s %s", r.Method, r.URL.Path)
		recorder := &statusRecorder{ResponseWriter: w}
		mcpHandler.ServeHTTP(recorder, r)
		status := recorder.status
		if status == 0 {
			status = http.StatusOK
		}
		level := "INFO "
		if status >= 500 {
			level = "ERROR"
		} else if status >= 400 {
			level = "WARN "
		}
		log.Printf("%s MCP request completed: %s %s -> %d %s (%s)", level, r.Method, r.URL.Path, status, http.StatusText(status), time.Since(started).Round(time.Millisecond))
	}))
	httpServer := &http.Server{Addr:address, Handler:mux, ReadHeaderTimeout:5*time.Second, IdleTimeout:60*time.Second, MaxHeaderBytes:1<<20}
	ready.Store(true)
	log.Printf("ACX Runtime %s", version)
	log.Printf("Container %s (%s)", containerName, resolved)
	log.Printf("MCP tools loaded: %d", toolCount)
	log.Printf("HTTP   http://%s", address)
	log.Printf("Health http://%s/healthz", address)
	log.Printf("Ready  http://%s/readyz", address)
	log.Printf("MCP    http://%s/mcp", address)
	log.Print("Status READY (container running; loopback only; Ctrl+C to stop)")

	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.Serve(listener) }()
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case serveErr := <-errCh:
		ready.Store(false)
		if errors.Is(serveErr, http.ErrServerClosed) { return nil }
		return fmt.Errorf("ACX runtime server: %w", serveErr)
	case <-signalCtx.Done():
		ready.Store(false)
		log.Print("ACX Runtime shutting down...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil { _ = httpServer.Close(); return fmt.Errorf("graceful shutdown: %w", err) }
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) { return fmt.Errorf("ACX runtime server: %w", err) }
		log.Print("ACX Runtime stopped.")
		return nil
	}
}

func discoverPackage(path string) (string, error) {
	if path != "" && path != "." {
		abs, err := filepath.Abs(path)
		if err != nil { return "", err }
		info, err := os.Stat(abs)
		if err != nil { return "", fmt.Errorf("cannot access ACX package: %w", err) }
		if info.IsDir() { return discoverPackageInDir(abs) }
		if strings.EqualFold(filepath.Ext(abs), ".acx") { return abs, nil }
		return "", fmt.Errorf("container must be an .acx package: %s", abs)
	}
	cwd, err := os.Getwd()
	if err != nil { return "", err }
	return discoverPackageInDir(cwd)
}

func discoverPackageInDir(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil { return "", err }
	var packages []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".acx") { continue }
		packages = append(packages, filepath.Join(dir, entry.Name()))
	}
	if len(packages) == 0 { return "", fmt.Errorf("no .acx container found in %s; run acx build . first", dir) }
	if len(packages) > 1 {
		names := make([]string, 0, len(packages))
		for _, p := range packages { names = append(names, filepath.Base(p)) }
		return "", fmt.Errorf("multiple .acx containers found in %s (%s); choose one with acx serve --file <name>.acx", dir, strings.Join(names, ", "))
	}
	return packages[0], nil
}

func extractRuntime(packagePath string) (string, func(), error) {
	r, err := zip.OpenReader(packagePath)
	if err != nil { return "", nil, fmt.Errorf("open ACX container: %w", err) }
	defer r.Close()
	if len(r.File) > hostMaxEntries { return "", nil, fmt.Errorf("container exceeds maximum entry count") }
	temp, err := os.MkdirTemp("", "acx-host-*")
	if err != nil { return "", nil, err }
	fail := func(err error) (string, func(), error) { _ = os.RemoveAll(temp); return "", nil, err }
	var total uint64
	var executable string
	for _, f := range r.File {
		n := f.Name
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(n)))
		if n == "" || strings.Contains(n, "\\") || filepath.IsAbs(n) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") { return fail(fmt.Errorf("unsafe package path: %q", n)) }
		if f.UncompressedSize64 > hostMaxEntrySize { return fail(fmt.Errorf("package entry exceeds size limit: %s", n)) }
		total += f.UncompressedSize64
		if total > hostMaxTotalSize { return fail(fmt.Errorf("container exceeds extraction size limit")) }
		if f.FileInfo().IsDir() || !strings.HasPrefix(n, "runtime/") || strings.Contains(strings.TrimPrefix(n, "runtime/"), "/") { continue }
		if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(n), ".exe") { continue }
		if runtime.GOOS != "windows" && strings.HasSuffix(strings.ToLower(n), ".exe") { continue }
		if executable != "" { return fail(fmt.Errorf("container has multiple runtime executables for this platform")) }
		target := filepath.Join(temp, filepath.Base(n))
		src, err := f.Open()
		if err != nil { return fail(err) }
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil { _ = src.Close(); return fail(err) }
		written, copyErr := io.Copy(dst, io.LimitReader(src, int64(hostMaxEntrySize)+1))
		srcErr, dstErr := src.Close(), dst.Close()
		if copyErr != nil { return fail(copyErr) }
		if uint64(written) > hostMaxEntrySize { return fail(fmt.Errorf("runtime payload exceeds size limit")) }
		if srcErr != nil { return fail(srcErr) }
		if dstErr != nil { return fail(dstErr) }
		executable = target
	}
	if executable == "" { return fail(fmt.Errorf("container has no executable compatible with %s/%s", runtime.GOOS, runtime.GOARCH)) }
	return executable, func() { _ = os.RemoveAll(temp) }, nil
}
