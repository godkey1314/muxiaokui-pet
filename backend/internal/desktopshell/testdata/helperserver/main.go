// Command helperserver is a test double for muxiaokui-server in lease mode. It uses the real
// lifecycle package (lease tracker + registration) but none of the business modules, so the desktop
// shell's backend management can be exercised against genuine child processes.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"muxiaokui-companion/internal/lifecycle"
)

func main() {
	switch os.Getenv("TEST_HELPER_MODE") {
	case "early-exit":
		fmt.Fprintln(os.Stderr, "FATAL_BOOT_DIAGNOSTIC")
		os.Exit(2)
	case "never-ready":
		// Sleep instead of `select {}`: an empty select trips Go's all-goroutines-asleep detector and exits.
		time.Sleep(time.Hour)
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serve() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	tracker := lifecycle.NewLeaseTracker(lifecycle.GraceFromEnv(2*time.Second), 10*time.Second, stop)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("GET "+lifecycle.LeaseRoute, tracker)
	srv := &http.Server{Handler: mux}

	regPath := filepath.Join(os.Getenv("RUNTIME_DIR"), lifecycle.RegistrationFileName)
	reg := lifecycle.Registration{
		URL:          "http://" + ln.Addr().String(),
		PID:          os.Getpid(),
		EnableStudio: os.Getenv("ENABLE_STUDIO") == "true",
	}
	if err := lifecycle.WriteRegistration(regPath, reg); err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
	case serveErr := <-errCh:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
	}
	lifecycle.RemoveRegistration(regPath, os.Getpid())
	tracker.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
