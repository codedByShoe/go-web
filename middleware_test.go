package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestChain(t *testing.T) {
	t.Run("ZeroMiddlewares", func(t *testing.T) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("MultipleMiddlewaresOrderAndNil", func(t *testing.T) {
		var order []string
		mw := func(name string) Middleware {
			return func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					order = append(order, name+":before")
					next.ServeHTTP(w, r)
					order = append(order, name+":after")
				})
			}
		}

		h := Chain(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, "handler")
			}),
			mw("m1"),
			nil,
			mw("m2"),
		)

		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

		expected := "m1:before,m2:before,handler,m2:after,m1:after"
		if got := strings.Join(order, ","); got != expected {
			t.Errorf("expected %q, got %q", expected, got)
		}
	})
}

func TestRecoverPanic(t *testing.T) {
	t.Run("NormalPassThrough", func(t *testing.T) {
		called := false
		h := RecoverPanic(func(w http.ResponseWriter, r *http.Request, err error) {
			called = true
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if called {
			t.Error("expected onError not to be called")
		}
		if rec.Code != http.StatusCreated {
			t.Errorf("expected 201, got %d", rec.Code)
		}
	})

	t.Run("PanicWithError", func(t *testing.T) {
		cause := errors.New("boom")
		var gotErr error

		h := RecoverPanic(func(w http.ResponseWriter, r *http.Request, err error) {
			gotErr = err
			w.WriteHeader(http.StatusInternalServerError)
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic(cause)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if rec.Header().Get("Connection") != "close" {
			t.Errorf("expected Connection: close, got %q", rec.Header().Get("Connection"))
		}
		if !errors.Is(gotErr, ErrPanic) {
			t.Errorf("expected ErrPanic in chain, got %v", gotErr)
		}
		if !errors.Is(gotErr, cause) {
			t.Errorf("expected cause in chain, got %v", gotErr)
		}
	})

	t.Run("PanicWithStringValue", func(t *testing.T) {
		var gotErr error

		h := RecoverPanic(func(w http.ResponseWriter, r *http.Request, err error) {
			gotErr = err
			w.WriteHeader(http.StatusInternalServerError)
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("unexpected failure")
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if !errors.Is(gotErr, ErrPanic) {
			t.Errorf("expected ErrPanic, got %v", gotErr)
		}
		if !strings.Contains(gotErr.Error(), "unexpected failure") {
			t.Errorf("expected panic message in error, got %q", gotErr.Error())
		}
	})

	t.Run("PanicWithErrAbortHandlerRepanics", func(t *testing.T) {
		h := RecoverPanic(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		}))

		defer func() {
			r := recover()
			if r != http.ErrAbortHandler {
				t.Fatalf("expected http.ErrAbortHandler re-panic, got %v", r)
			}
		}()

		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})

	t.Run("NilOnErrorFallback", func(t *testing.T) {
		h := RecoverPanic(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("kaboom")
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

		if rec.Code != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", rec.Code)
		}
		if rec.Header().Get("Connection") != "close" {
			t.Errorf("expected Connection: close, got %q", rec.Header().Get("Connection"))
		}
	})
}

type failingStatFS struct{}

type failingStatFile struct{ http.File }

func (failingStatFS) Open(name string) (http.File, error) {
	return failingStatFile{}, nil
}

func (failingStatFile) Stat() (os.FileInfo, error) {
	return nil, errors.New("stat failed")
}

func (failingStatFile) Close() error {
	return nil
}

func TestStatic(t *testing.T) {
	t.Run("DebugDiskDirectory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1);"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sub", "index.html"), []byte("<h1>sub</h1>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "bare"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bare", "secret.txt"), []byte("hidden"), 0o644); err != nil {
			t.Fatal(err)
		}

		h := Static(true, dir, nil)

		recFile := httptest.NewRecorder()
		h.ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, "/app.js", nil))
		if recFile.Code != http.StatusOK || recFile.Body.String() != "console.log(1);" {
			t.Errorf("expected app.js served, got %d %q", recFile.Code, recFile.Body.String())
		}

		recIndex := httptest.NewRecorder()
		h.ServeHTTP(recIndex, httptest.NewRequest(http.MethodGet, "/sub/", nil))
		if recIndex.Code != http.StatusOK || recIndex.Body.String() != "<h1>sub</h1>" {
			t.Errorf("expected sub/index.html served, got %d %q", recIndex.Code, recIndex.Body.String())
		}

		recBare := httptest.NewRecorder()
		h.ServeHTTP(recBare, httptest.NewRequest(http.MethodGet, "/bare/", nil))
		if recBare.Code != http.StatusNotFound {
			t.Errorf("expected 404 for bare directory listing, got %d", recBare.Code)
		}

		recMissing := httptest.NewRecorder()
		h.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/missing.txt", nil))
		if recMissing.Code != http.StatusNotFound {
			t.Errorf("expected 404 for missing file, got %d", recMissing.Code)
		}
	})

	t.Run("EmbeddedFS", func(t *testing.T) {
		files := fstest.MapFS{
			"style.css":      {Data: []byte("body{}")},
			"docs/index.html": {Data: []byte("<p>docs</p>")},
			"private/a.txt":  {Data: []byte("a")},
		}

		h := Static(false, "", files)

		recFile := httptest.NewRecorder()
		h.ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, "/style.css", nil))
		if recFile.Code != http.StatusOK || recFile.Body.String() != "body{}" {
			t.Errorf("expected style.css served, got %d %q", recFile.Code, recFile.Body.String())
		}

		recIndex := httptest.NewRecorder()
		h.ServeHTTP(recIndex, httptest.NewRequest(http.MethodGet, "/docs/", nil))
		if recIndex.Code != http.StatusOK || recIndex.Body.String() != "<p>docs</p>" {
			t.Errorf("expected docs/index.html served, got %d %q", recIndex.Code, recIndex.Body.String())
		}

		recBare := httptest.NewRecorder()
		h.ServeHTTP(recBare, httptest.NewRequest(http.MethodGet, "/private/", nil))
		if recBare.Code != http.StatusNotFound {
			t.Errorf("expected 404 for bare directory in MapFS, got %d", recBare.Code)
		}

		recMissing := httptest.NewRecorder()
		h.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/nope.css", nil))
		if recMissing.Code != http.StatusNotFound {
			t.Errorf("expected 404 for missing file in MapFS, got %d", recMissing.Code)
		}
	})

	t.Run("StatErrorClosed", func(t *testing.T) {
		nd := noDirListingFS{fs: failingStatFS{}}
		f, err := nd.Open("/anything")
		if f != nil || err == nil || err.Error() != "stat failed" {
			t.Fatalf("expected stat failed error, got file=%v err=%v", f, err)
		}
		var _ fs.File = f
	})
}

func TestRequestLogger(t *testing.T) {
	t.Run("LevelsStatusBytesAndResponseController", func(t *testing.T) {
		var buf bytes.Buffer
		logger := NewLogger(&buf, &LoggerOptions{Level: slog.LevelDebug, JSON: true})

		mux := http.NewServeMux()
		mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			_ = rc.Flush()
			_, _ = w.Write([]byte("hello"))
		})
		mux.HandleFunc("GET /warn", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			w.WriteHeader(http.StatusTeapot) // second WriteHeader should not overwrite status
		})
		mux.HandleFunc("GET /err", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("fail"))
		})

		h := RequestLogger(logger)(mux)

		for _, tc := range []struct {
			path      string
			wantLevel string
			wantCode  float64
			wantBytes float64
		}{
			{"/ok", "INFO", 200, 5},
			{"/warn", "WARN", 404, 0},
			{"/err", "ERROR", 500, 4},
		} {
			buf.Reset()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))

			var entry map[string]any
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
				t.Fatalf("GET %s invalid JSON log: %v (%q)", tc.path, err, buf.String())
			}
			if entry["level"] != tc.wantLevel || entry["status"] != tc.wantCode || entry["bytes"] != tc.wantBytes {
				t.Errorf("GET %s unexpected log entry: %+v", tc.path, entry)
			}
			if entry["method"] != "GET" || entry["path"] != tc.path {
				t.Errorf("GET %s unexpected method/path in log: %+v", tc.path, entry)
			}
		}
	})

	t.Run("NilLoggerUsesDefault", func(t *testing.T) {
		var buf bytes.Buffer
		origDefault := slog.Default()
		slog.SetDefault(NewLogger(&buf, &LoggerOptions{JSON: true}))
		t.Cleanup(func() { slog.SetDefault(origDefault) })

		h := RequestLogger(nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/item", nil))

		if !strings.Contains(buf.String(), `"status":204`) {
			t.Errorf("expected default logger to record status 204, got %q", buf.String())
		}
	})
}
