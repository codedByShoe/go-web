package web

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"time"
)

// Middleware wraps an http.Handler with additional behavior.
type Middleware func(http.Handler) http.Handler

// Chain wraps h with mws in the order provided so Chain(h, m1, m2) executes
// m1 before m2 before h.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}

	return h
}

// RecoverPanic returns middleware that recovers from panics in downstream
// handlers, sets Connection: close, and passes the wrapped ErrPanic error to
// onError. http.ErrAbortHandler is re-panicked as required by net/http.
func RecoverPanic(onError func(w http.ResponseWriter, r *http.Request, err error)) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}

				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}

				w.Header().Set("Connection", "close")

				var panicErr error
				if err, ok := recovered.(error); ok {
					panicErr = fmt.Errorf("%w: %w", ErrPanic, err)
				} else {
					panicErr = fmt.Errorf("%w: %v", ErrPanic, recovered)
				}

				if onError == nil {
					http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
					return
				}

				onError(w, r, panicErr)
			}()

			next.ServeHTTP(w, r)
		})
	}
}

// RequestLogger returns middleware that logs each request's method, path,
// response status, bytes written, and duration using logger (or slog.Default()
// if logger is nil).
func RequestLogger(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sr := &statusRecorder{
				ResponseWriter: w,
				status:         http.StatusOK,
			}

			next.ServeHTTP(sr, r)

			level := slog.LevelInfo
			switch {
			case sr.status >= http.StatusInternalServerError:
				level = slog.LevelError
			case sr.status >= http.StatusBadRequest:
				level = slog.LevelWarn
			}

			logger.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", sr.status),
				slog.Int("bytes", sr.bytes),
				slog.Duration("duration", time.Since(start)),
			)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (sr *statusRecorder) WriteHeader(status int) {
	if !sr.wroteHeader {
		sr.status = status
		sr.wroteHeader = true
	}
	sr.ResponseWriter.WriteHeader(status)
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	sr.wroteHeader = true
	n, err := sr.ResponseWriter.Write(b)
	sr.bytes += n
	return n, err
}

// Unwrap exposes the underlying ResponseWriter for http.ResponseController.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// Static returns an http.Handler serving static files from directory on disk
// when debug is true, or from files otherwise. Directory listings are disabled
// unless the directory contains an index.html file.
func Static(debug bool, directory string, files fs.FS) http.Handler {
	var fileSystem http.FileSystem
	if debug {
		fileSystem = http.Dir(directory)
	} else {
		fileSystem = http.FS(files)
	}

	return http.FileServer(noDirListingFS{fs: fileSystem})
}

type noDirListingFS struct {
	fs http.FileSystem
}

func (nd noDirListingFS) Open(name string) (http.File, error) {
	f, err := nd.fs.Open(name)
	if err != nil {
		return nil, err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	if info.IsDir() {
		index, err := nd.fs.Open(path.Join(name, "index.html"))
		if err != nil {
			_ = f.Close()
			return nil, fs.ErrNotExist
		}
		_ = index.Close()
	}

	return f, nil
}
