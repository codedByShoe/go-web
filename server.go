package web

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	// DefaultReadHeaderTimeout is the default maximum duration for reading request headers.
	DefaultReadHeaderTimeout = 5 * time.Second
	// DefaultReadTimeout is the default maximum duration for reading the entire request.
	DefaultReadTimeout = 15 * time.Second
	// DefaultWriteTimeout is the default maximum duration before timing out writes of the response.
	DefaultWriteTimeout = 30 * time.Second
	// DefaultIdleTimeout is the default maximum amount of time to wait for the next keep-alive request.
	DefaultIdleTimeout = 60 * time.Second
	// DefaultShutdownTimeout is the default maximum duration to wait for active requests during shutdown.
	DefaultShutdownTimeout = 10 * time.Second
)

type serverConfig struct {
	server          *http.Server
	shutdownTimeout time.Duration
}

// ServerOption configures an *http.Server and graceful shutdown behavior.
type ServerOption func(*serverConfig)

// WithShutdownTimeout sets the maximum duration to wait for graceful shutdown.
func WithShutdownTimeout(d time.Duration) ServerOption {
	return func(cfg *serverConfig) {
		cfg.shutdownTimeout = d
	}
}

// WithReadHeaderTimeout sets ReadHeaderTimeout on the underlying http.Server.
func WithReadHeaderTimeout(d time.Duration) ServerOption {
	return func(cfg *serverConfig) {
		cfg.server.ReadHeaderTimeout = d
	}
}

// WithReadTimeout sets ReadTimeout on the underlying http.Server.
func WithReadTimeout(d time.Duration) ServerOption {
	return func(cfg *serverConfig) {
		cfg.server.ReadTimeout = d
	}
}

// WithWriteTimeout sets WriteTimeout on the underlying http.Server.
func WithWriteTimeout(d time.Duration) ServerOption {
	return func(cfg *serverConfig) {
		cfg.server.WriteTimeout = d
	}
}

// WithIdleTimeout sets IdleTimeout on the underlying http.Server.
func WithIdleTimeout(d time.Duration) ServerOption {
	return func(cfg *serverConfig) {
		cfg.server.IdleTimeout = d
	}
}

// WithServerLogger configures srv.ErrorLog to emit error-level messages to logger.
func WithServerLogger(logger *slog.Logger) ServerOption {
	return func(cfg *serverConfig) {
		if logger != nil {
			cfg.server.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
		}
	}
}

func buildServerConfig(addr string, handler http.Handler, opts ...ServerOption) *serverConfig {
	cfg := &serverConfig{
		server: &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: DefaultReadHeaderTimeout,
			ReadTimeout:       DefaultReadTimeout,
			WriteTimeout:      DefaultWriteTimeout,
			IdleTimeout:       DefaultIdleTimeout,
		},
		shutdownTimeout: DefaultShutdownTimeout,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}

	return cfg
}

// NewServer constructs an *http.Server with safe default timeouts and opts applied.
func NewServer(addr string, handler http.Handler, opts ...ServerOption) *http.Server {
	return buildServerConfig(addr, handler, opts...).server
}

var listen = net.Listen

// Serve binds addr, serves handler, and shuts down gracefully on ctx cancellation,
// SIGINT, or SIGTERM.
func Serve(ctx context.Context, addr string, handler http.Handler, opts ...ServerOption) error {
	cfg := buildServerConfig(addr, handler, opts...)

	ln, err := listen("tcp", addr)
	if err != nil {
		return err
	}

	return ServeListener(ctx, ln, cfg.server, cfg.shutdownTimeout)
}

// ServeListener serves srv on ln and gracefully shuts down on ctx cancellation,
// SIGINT, or SIGTERM, waiting at most shutdownTimeout for in-flight requests.
func ServeListener(ctx context.Context, ln net.Listener, srv *http.Server, shutdownTimeout time.Duration) error {
	if shutdownTimeout <= 0 {
		shutdownTimeout = DefaultShutdownTimeout
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-sigCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		shutdownErr := srv.Shutdown(shutdownCtx)
		<-errCh
		return shutdownErr
	}
}
