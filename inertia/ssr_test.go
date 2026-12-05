package inertia

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const ssrTemplate = `<!DOCTYPE html>
<html>
<head>{{ if .ssr }}{{ .ssr.HeadHTML }}{{ end }}</head>
<body>{{ if .ssr }}{{ .ssr.BodyHTML }}{{ else }}<div id="app"></div>{{ end }}</body>
</html>`

func newSSRHandlerClient(h http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			rec := httptest.NewRecorder()
			h(rec, r)
			return rec.Result(), nil
		}),
	}
}

func TestSSR(t *testing.T) {
	t.Run("SuccessAndBypassedOnInertiaXHR", func(t *testing.T) {
		ssrCalls := 0
		client := newSSRHandlerClient(func(w http.ResponseWriter, r *http.Request) {
			ssrCalls++
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("unexpected SSR request: %s %v", r.Method, r.Header)
			}
			body, _ := io.ReadAll(r.Body)
			var page Page
			if err := json.Unmarshal(body, &page); err != nil {
				t.Errorf("invalid page JSON sent to SSR: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"head":["<title>SSR</title>","<meta name=\"x\" content=\"1\">"],"body":"<div id=\"app\" data-server-rendered=\"true\">Hello</div>"}`))
		})

		im := New("", "app.gohtml", "v1", fstest.MapFS{
			"app.gohtml": &fstest.MapFile{Data: []byte(ssrTemplate)},
		})
		im.EnableSSR("http://ssr.local/render", client)

		// Initial HTML request invokes SSR.
		rec := httptest.NewRecorder()
		err := im.Render(rec, httptest.NewRequest(http.MethodGet, "/hello", nil), "Hello", Props{"name": "Ada"})
		if err != nil {
			t.Fatalf("unexpected SSR render error: %v", err)
		}
		if ssrCalls != 1 {
			t.Fatalf("expected 1 SSR call, got %d", ssrCalls)
		}
		htmlBody := rec.Body.String()
		if !strings.Contains(htmlBody, "<title>SSR</title>") || !strings.Contains(htmlBody, `data-server-rendered="true"`) {
			t.Fatalf("unexpected SSR HTML output:\n%s", htmlBody)
		}

		// Inertia XHR request bypasses SSR.
		reqXHR := httptest.NewRequest(http.MethodGet, "/hello", nil)
		reqXHR.Header.Set(HeaderInertia, "true")
		recXHR := httptest.NewRecorder()
		if err := im.Render(recXHR, reqXHR, "Hello", Props{"name": "Ada"}); err != nil {
			t.Fatalf("unexpected XHR render error: %v", err)
		}
		if ssrCalls != 1 {
			t.Fatalf("expected SSR not to run on Inertia XHR request, calls=%d", ssrCalls)
		}
	})

	t.Run("NilSSRMethods", func(t *testing.T) {
		var s *SSR
		if s.HeadHTML() != template.HTML("") || s.BodyHTML() != template.HTML("") {
			t.Fatal("expected empty HTML for nil *SSR")
		}
	})

	t.Run("EnableSSRWithDefault", func(t *testing.T) {
		im := New("", "app.gohtml", "v1", fstest.MapFS{
			"app.gohtml": &fstest.MapFile{Data: []byte(ssrTemplate)},
		})
		im.EnableSSRWithDefault()
		if im.ssrURL != DefaultSSRURL || im.ssrClient == nil {
			t.Fatalf("unexpected default SSR config: url=%q client=%v", im.ssrURL, im.ssrClient)
		}
	})

	t.Run("SSRErrors", func(t *testing.T) {
		im := New("", "app.gohtml", "v1", fstest.MapFS{
			"app.gohtml": &fstest.MapFile{Data: []byte(ssrTemplate)},
		})

		// Non-200 status
		im.EnableSSR("http://ssr.local/render", newSSRHandlerClient(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err == nil {
			t.Fatal("expected error on 500 SSR response")
		}

		// Invalid JSON response
		im.EnableSSR("http://ssr.local/render", newSSRHandlerClient(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{bad`))
		}))
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err == nil {
			t.Fatal("expected error on invalid SSR JSON")
		}

		// Read body error
		badReadClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       errReadCloser{},
				}, nil
			}),
		}
		im.EnableSSR("http://ssr.local/render", badReadClient)
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err == nil {
			t.Fatal("expected read body error")
		}

		// Invalid SSR URL
		im.EnableSSR("://bad-url")
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err == nil {
			t.Fatal("expected invalid URL error")
		}

		// Canceled context / transport error
		im.EnableSSR("http://ssr.local/render", newSSRHandlerClient(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		reqCanceled := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
		if err := im.Render(httptest.NewRecorder(), reqCanceled, "Home", nil); err == nil {
			t.Fatal("expected canceled context error")
		}

		// Marshal error in renderSSR
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", Props{"ch": make(chan int)}); err == nil {
			t.Fatal("expected marshal error in renderSSR")
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (errReadCloser) Close() error             { return nil }
