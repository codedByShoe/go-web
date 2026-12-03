package web

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	conns     chan net.Conn
	closed    chan struct{}
	acceptErr error
	once      sync.Once
}

func newPipeListener(acceptErr error) *pipeListener {
	return &pipeListener{
		conns:     make(chan net.Conn),
		closed:    make(chan struct{}),
		acceptErr: acceptErr,
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	if l.acceptErr != nil {
		return nil, l.acceptErr
	}

	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeAddr("pipe://test")
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		_ = client.Close()
		_ = server.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()
		return nil, ctx.Err()
	}
}

func TestNewServerAndOptions(t *testing.T) {
	h := http.NewServeMux()
	srv := NewServer(":0", h)

	if srv.Addr != ":0" || srv.Handler != h {
		t.Errorf("unexpected Addr/Handler: %q %v", srv.Addr, srv.Handler)
	}
	if srv.ReadHeaderTimeout != DefaultReadHeaderTimeout ||
		srv.ReadTimeout != DefaultReadTimeout ||
		srv.WriteTimeout != DefaultWriteTimeout ||
		srv.IdleTimeout != DefaultIdleTimeout {
		t.Error("expected default timeouts on NewServer")
	}

	var logBuf bytes.Buffer
	logger := NewLogger(&logBuf, &LoggerOptions{JSON: true})

	cfg := buildServerConfig(
		":9090",
		h,
		nil,
		WithShutdownTimeout(2*time.Second),
		WithReadHeaderTimeout(1*time.Second),
		WithReadTimeout(3*time.Second),
		WithWriteTimeout(4*time.Second),
		WithIdleTimeout(5*time.Second),
		WithServerLogger(nil),
		WithServerLogger(logger),
	)

	if cfg.shutdownTimeout != 2*time.Second ||
		cfg.server.ReadHeaderTimeout != 1*time.Second ||
		cfg.server.ReadTimeout != 3*time.Second ||
		cfg.server.WriteTimeout != 4*time.Second ||
		cfg.server.IdleTimeout != 5*time.Second ||
		cfg.server.ErrorLog == nil {
		t.Errorf("expected custom options applied, got %+v", cfg)
	}
}

func TestServeAndServeListener(t *testing.T) {
	t.Run("ServeListenError", func(t *testing.T) {
		origListen := listen
		listen = func(network, address string) (net.Listener, error) {
			return nil, errors.New("bind failed")
		}
		t.Cleanup(func() { listen = origListen })

		err := Serve(context.Background(), ":0", http.NewServeMux())
		if err == nil || err.Error() != "bind failed" {
			t.Fatalf("expected bind failed error, got %v", err)
		}
	})

	t.Run("ServeHandlesRequestAndGracefulShutdown", func(t *testing.T) {
		ln := newPipeListener(nil)
		origListen := listen
		listen = func(network, address string) (net.Listener, error) {
			return ln, nil
		}
		t.Cleanup(func() { listen = origListen })

		r := NewRouter()
		r.Get("/ping", func(w http.ResponseWriter, req *http.Request) (Response, error) {
			return Text(http.StatusOK, "pong"), nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- Serve(ctx, "pipe", r, WithShutdownTimeout(time.Second))
		}()

		client := &http.Client{
			Transport: &http.Transport{
				DialContext: ln.dial,
			},
		}
		defer client.CloseIdleConnections()

		resp, err := client.Get("http://pipe/ping")
		if err != nil {
			t.Fatalf("GET failed: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK || string(body) != "pong" {
			t.Errorf("unexpected response: %d %q", resp.StatusCode, string(body))
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatalf("expected nil shutdown error, got %v", err)
		}
	})

	t.Run("ServeListenerServerClosedReturnsNil", func(t *testing.T) {
		ln := newPipeListener(nil)
		srv := NewServer("pipe", http.NewServeMux())

		done := make(chan error, 1)
		go func() {
			done <- ServeListener(context.Background(), ln, srv, 0)
		}()

		time.Sleep(10 * time.Millisecond)
		_ = srv.Close()

		if err := <-done; err != nil {
			t.Fatalf("expected nil on ErrServerClosed, got %v", err)
		}
	})

	t.Run("ServeListenerUnexpectedAcceptError", func(t *testing.T) {
		ln := newPipeListener(errors.New("accept boom"))
		srv := NewServer("pipe", http.NewServeMux())

		err := ServeListener(context.Background(), ln, srv, time.Second)
		if err == nil || err.Error() != "accept boom" {
			t.Fatalf("expected accept boom error, got %v", err)
		}
	})

	t.Run("ServeListenerShutdownTimeoutWithBlockedRequest", func(t *testing.T) {
		ln := newPipeListener(nil)
		started := make(chan struct{})
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		srv := NewServer("pipe", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
			w.WriteHeader(http.StatusOK)
		}))

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- ServeListener(ctx, ln, srv, 15*time.Millisecond)
		}()

		client := &http.Client{
			Transport: &http.Transport{
				DialContext: ln.dial,
			},
		}
		defer client.CloseIdleConnections()

		reqDone := make(chan struct{})
		go func() {
			defer close(reqDone)
			resp, err := client.Get("http://pipe/slow")
			if err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-started
		cancel()

		err := <-done
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded on shutdown timeout, got %v", err)
		}
		_ = srv.Close()
		<-reqDone
	})
}
