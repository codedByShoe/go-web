package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type customResponder struct {
	err error
}

func (c customResponder) Respond(w http.ResponseWriter, r *http.Request) error {
	if c.err != nil {
		return c.err
	}

	w.Header().Set("X-Custom-Responder", "true")
	w.WriteHeader(http.StatusAccepted)
	_, err := w.Write([]byte("custom"))
	return err
}

func TestRouterHTTPMethodsAndRouting(t *testing.T) {
	r := NewRouter()

	r.Get("/items/{id}", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		return map[string]string{"method": "GET", "id": req.PathValue("id")}, nil
	})
	r.Post("/items", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		return map[string]string{"method": "POST"}, nil
	})
	r.Put("/items/{id}", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		return map[string]string{"method": "PUT", "id": req.PathValue("id")}, nil
	})
	r.Patch("/items/{id}", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		return map[string]string{"method": "PATCH", "id": req.PathValue("id")}, nil
	})
	r.Delete("/items/{id}", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return NoContent(), nil
	})

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantMethod string
		wantID     string
	}{
		{"GetWithParam", http.MethodGet, "/items/42", http.StatusOK, "GET", "42"},
		{"Post", http.MethodPost, "/items", http.StatusOK, "POST", ""},
		{"PutWithParam", http.MethodPut, "/items/42", http.StatusOK, "PUT", "42"},
		{"PatchWithParam", http.MethodPatch, "/items/42", http.StatusOK, "PATCH", "42"},
		{"DeleteNoContent", http.MethodDelete, "/items/42", http.StatusNoContent, "", ""},
		{"MethodMismatch", http.MethodPost, "/items/42", http.StatusMethodNotAllowed, "", ""},
		{"UnknownPath", http.MethodGet, "/missing", http.StatusNotFound, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.target, nil))

			if rec.Code != tt.wantStatus {
				t.Fatalf("expected status %d, got %d (%s)", tt.wantStatus, rec.Code, rec.Body.String())
			}

			if tt.wantMethod == "" {
				return
			}

			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode JSON: %v", err)
			}
			if body["method"] != tt.wantMethod || body["id"] != tt.wantID {
				t.Errorf("unexpected body: %+v", body)
			}
		})
	}
}

func TestRouterHandleHandleFuncAndUse(t *testing.T) {
	r := NewRouter()

	var order []string
	r.Use(
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				order = append(order, "mw1")
				w.Header().Set("X-MW-1", "1")
				next.ServeHTTP(w, req)
			})
		},
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				order = append(order, "mw2")
				w.Header().Set("X-MW-2", "2")
				next.ServeHTTP(w, req)
			})
		},
	)

	r.HandleFunc("GET /health", func(w http.ResponseWriter, req *http.Request) {
		order = append(order, "health")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	files := fstest.MapFS{
		"static/app.txt": {Data: []byte("asset")},
	}
	r.Handle("GET /static/", Static(false, "", files))

	recHealth := httptest.NewRecorder()
	r.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recHealth.Code != http.StatusOK || recHealth.Body.String() != "ok" {
		t.Fatalf("unexpected health response: %d %q", recHealth.Code, recHealth.Body.String())
	}
	if strings.Join(order, ",") != "mw1,mw2,health" {
		t.Errorf("unexpected middleware order: %v", order)
	}
	if recHealth.Header().Get("X-MW-1") != "1" || recHealth.Header().Get("X-MW-2") != "2" {
		t.Error("expected middleware headers on response")
	}

	recStatic := httptest.NewRecorder()
	r.ServeHTTP(recStatic, httptest.NewRequest(http.MethodGet, "/static/app.txt", nil))
	if recStatic.Code != http.StatusOK || recStatic.Body.String() != "asset" {
		t.Errorf("unexpected static response: %d %q", recStatic.Code, recStatic.Body.String())
	}
}

func TestRouterFlexibleResponsesAndDirectWrites(t *testing.T) {
	var reported []error
	r := NewRouter(nil, WithErrorLogger(func(req *http.Request, err error) {
		reported = append(reported, err)
	}))

	r.Get("/response", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return JSON(http.StatusCreated, map[string]string{"created": "yes"}).
			WithHeader("X-Item", "123"), nil
	})

	r.Get("/text", func(w http.ResponseWriter, req *http.Request) (Responder, error) {
		return Text(http.StatusOK, "hello text"), nil
	})

	r.Get("/html", func(w http.ResponseWriter, req *http.Request) (Responder, error) {
		return HTML(http.StatusOK, "<b>hi</b>"), nil
	})

	r.Get("/redirect", func(w http.ResponseWriter, req *http.Request) (Responder, error) {
		return Redirect(http.StatusTemporaryRedirect, "/target"), nil
	})

	r.Get("/custom", func(w http.ResponseWriter, req *http.Request) (Responder, error) {
		return customResponder{}, nil
	})

	r.Get("/custom-err", func(w http.ResponseWriter, req *http.Request) (Responder, error) {
		return customResponder{err: errors.New("responder boom")}, nil
	})

	r.Get("/nil-result", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, nil
	})

	r.Get("/direct-write", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("streamed"))
		rc := http.NewResponseController(w)
		if err := rc.Flush(); err != nil {
			return nil, err
		}
		return map[string]string{"ignored": "true"}, nil
	})

	r.Get("/direct-write-err", func(w http.ResponseWriter, req *http.Request) (string, error) {
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("partial"))
		return "", errors.New("post-write error")
	})

	r.Get("/marshal-fail", func(w http.ResponseWriter, req *http.Request) (chan int, error) {
		return make(chan int), nil
	})

	t.Run("Response201WithHeader", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/response", nil))
		if rec.Code != http.StatusCreated || rec.Header().Get("X-Item") != "123" {
			t.Errorf("unexpected response: %d %v", rec.Code, rec.Header())
		}
	})

	t.Run("Text", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/text", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "hello text" {
			t.Errorf("unexpected text response: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("HTML", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/html", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "<b>hi</b>" {
			t.Errorf("unexpected html response: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("Redirect", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/redirect", nil))
		if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/target" {
			t.Errorf("unexpected redirect: %d %q", rec.Code, rec.Header().Get("Location"))
		}
	})

	t.Run("CustomResponder", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/custom", nil))
		if rec.Code != http.StatusAccepted || rec.Header().Get("X-Custom-Responder") != "true" || rec.Body.String() != "custom" {
			t.Errorf("unexpected custom response: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("CustomResponderError", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/custom-err", nil))
		if rec.Code != http.StatusInternalServerError || len(reported) != 1 {
			t.Errorf("expected 500 and error handler call, got %d reported=%d", rec.Code, len(reported))
		}
	})

	t.Run("NilResultNoContent", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nil-result", nil))
		if rec.Code != http.StatusNoContent {
			t.Errorf("expected 204, got %d", rec.Code)
		}
	})

	t.Run("DirectWriteAndResponseController", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/direct-write", nil))
		if !rec.Flushed || rec.Code != http.StatusAccepted || rec.Body.String() != "streamed" {
			t.Errorf("unexpected direct write: flushed=%v code=%d body=%q", rec.Flushed, rec.Code, rec.Body.String())
		}
	})

	t.Run("DirectWriteThenError", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/direct-write-err", nil))
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "partial" {
			t.Errorf("expected 206 partial, got %d %q", rec.Code, rec.Body.String())
		}
		if len(reported) != 1 || reported[0].Error() != "post-write error" {
			t.Errorf("expected post-write error passed to error handler, got %v", reported)
		}
	})

	t.Run("JSONMarshalFailure", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/marshal-fail", nil))
		if rec.Code != http.StatusInternalServerError || len(reported) != 1 {
			t.Errorf("expected 500 and 1 reported error, got %d reported=%d", rec.Code, len(reported))
		}
		if strings.Contains(rec.Body.String(), "unsupported type") {
			t.Errorf("expected generic 500 body without leaking marshal internals, got %q", rec.Body.String())
		}
	})
}

func TestRouterErrorHandling(t *testing.T) {
	var reported []error
	r := NewRouter(WithErrorLogger(func(req *http.Request, err error) {
		reported = append(reported, err)
	}))

	r.Get("/ptr-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, NotFound("user not found")
	})
	r.Get("/custom-status-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, &StatusError{Code: http.StatusForbidden, Message: "denied"}
	})
	r.Get("/wrapped-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, fmt.Errorf("handler failed: %w", BadRequest("invalid id"))
	})
	r.Post("/validation-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		f, err := NewFormFromRequest(w, req)
		if err != nil {
			return nil, err
		}
		f.Required("email")
		if err := f.ValidationError(); err != nil {
			return nil, err
		}
		return map[string]string{"ok": "true"}, nil
	})
	r.Get("/zero-status-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, &StatusError{}
	})
	r.Get("/internal-err", func(w http.ResponseWriter, req *http.Request) (any, error) {
		return nil, errors.New("postgres password invalid")
	})

	t.Run("PointerStatusError", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ptr-err", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
		if rec.Body.String() != `{"error":"user not found"}` {
			t.Errorf("unexpected body %q", rec.Body.String())
		}
		if len(reported) != 0 {
			t.Errorf("expected no 5xx error callback, got %d", len(reported))
		}
	})

	t.Run("CustomStatusError", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/custom-status-err", nil))
		if rec.Code != http.StatusForbidden || rec.Body.String() != `{"error":"denied"}` {
			t.Errorf("unexpected response: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("WrappedStatusError", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wrapped-err", nil))
		if rec.Code != http.StatusBadRequest || rec.Body.String() != `{"error":"invalid id"}` {
			t.Errorf("unexpected response: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("FormValidationError", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/validation-err", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d", rec.Code)
		}
		var payload struct {
			Error  string `json:"error"`
			Fields Bag    `json:"fields"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("failed to unmarshal body: %v", err)
		}
		if payload.Error != "Validation failed" || !payload.Fields.Has("email") {
			t.Errorf("unexpected validation payload: %+v", payload)
		}
	})

	t.Run("ZeroStatusErrorDefaultsTo500", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/zero-status-err", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if rec.Body.String() != `{"error":"Internal Server Error"}` {
			t.Errorf("unexpected body %q", rec.Body.String())
		}
		if len(reported) != 1 {
			t.Errorf("expected 1 reported error, got %d", len(reported))
		}
	})

	t.Run("InternalErrorDoesNotLeak", func(t *testing.T) {
		reported = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal-err", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "postgres") {
			t.Fatalf("internal error leaked to client: %q", rec.Body.String())
		}
		if rec.Body.String() != `{"error":"Internal Server Error"}` {
			t.Errorf("unexpected body %q", rec.Body.String())
		}
		if len(reported) != 1 || reported[0].Error() != "postgres password invalid" {
			t.Errorf("expected internal error passed to onError, got %v", reported)
		}
	})
}

func TestRouterGroupAndMiddlewareCaching(t *testing.T) {
	r := NewRouter()

	var mwCalls int
	r.Use(func(next http.Handler) http.Handler {
		mwCalls++
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-Root", "1")
			next.ServeHTTP(w, req)
		})
	})

	// Empty / root-only prefixes and nested group from root prefix.
	rootGroup := r.Group("/")
	rootGroup.Handle("GET /ping", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte("pong"))
	}))
	rootGroup.HandleFunc("GET /healthz", func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte("healthy"))
	})
	rootNested := rootGroup.Group("/nested")
	rootNested.Get("/ok", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return Text(http.StatusOK, "nested-ok"), nil
	})

	api := r.Group("/api/", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-API", "true")
			next.ServeHTTP(w, req)
		})
	})
	api.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-API-Extra", "yes")
			next.ServeHTTP(w, req)
		})
	})

	api.HandleFunc("/raw", func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte("raw"))
	})
	api.Get("", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return Text(http.StatusOK, "api-root"), nil
	})
	api.Post("/items", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return Text(http.StatusCreated, "created"), nil
	})

	v2 := api.Group("v2", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("X-V2", "2")
			next.ServeHTTP(w, req)
		})
	})
	v2.Get("/items/{id}", func(w http.ResponseWriter, req *http.Request) (map[string]string, error) {
		return map[string]string{"id": req.PathValue("id")}, nil
	})
	v2.Put("items/{id}", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return Text(http.StatusOK, "put-"+req.PathValue("id")), nil
	})
	v2.Patch("/items/{id}", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return Text(http.StatusOK, "patch-"+req.PathValue("id")), nil
	})
	v2.Delete("/items/{id}", func(w http.ResponseWriter, req *http.Request) (Response, error) {
		return NoContent(), nil
	})

	// Unmatched pattern without space.
	bareGroup := r.Group("/assets")
	bareGroup.Handle("/info", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte("info"))
	}))

	// Verify router middleware was built once in Use, not per ServeHTTP call.
	for _, path := range []string{"/ping", "/healthz", "/nested/ok", "/api", "/api/raw", "/assets/info"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed with %d", path, rec.Code)
		}
		if rec.Header().Get("X-Root") != "1" {
			t.Errorf("GET %s missing X-Root header", path)
		}
	}
	if mwCalls != 1 {
		t.Errorf("expected root middleware factory called once, got %d", mwCalls)
	}

	// Verify group middleware isolation on non-grouped route.
	recPing := httptest.NewRecorder()
	r.ServeHTTP(recPing, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if recPing.Header().Get("X-API") != "" {
		t.Error("expected /ping not to receive /api group middleware")
	}

	// Verify nested group verbs and inherited headers.
	recPost := httptest.NewRecorder()
	r.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/items", nil))
	if recPost.Code != http.StatusCreated || recPost.Header().Get("X-API") != "true" || recPost.Header().Get("X-API-Extra") != "yes" {
		t.Errorf("unexpected POST /api/items response: %d %v", recPost.Code, recPost.Header())
	}

	recV2Get := httptest.NewRecorder()
	r.ServeHTTP(recV2Get, httptest.NewRequest(http.MethodGet, "/api/v2/items/9", nil))
	if recV2Get.Code != http.StatusOK || recV2Get.Body.String() != `{"id":"9"}` || recV2Get.Header().Get("X-V2") != "2" || recV2Get.Header().Get("X-API") != "true" {
		t.Errorf("unexpected GET /api/v2/items/9: %d %q %v", recV2Get.Code, recV2Get.Body.String(), recV2Get.Header())
	}

	recV2Put := httptest.NewRecorder()
	r.ServeHTTP(recV2Put, httptest.NewRequest(http.MethodPut, "/api/v2/items/9", nil))
	if recV2Put.Code != http.StatusOK || recV2Put.Body.String() != "put-9" {
		t.Errorf("unexpected PUT /api/v2/items/9: %d %q", recV2Put.Code, recV2Put.Body.String())
	}

	recV2Patch := httptest.NewRecorder()
	r.ServeHTTP(recV2Patch, httptest.NewRequest(http.MethodPatch, "/api/v2/items/9", nil))
	if recV2Patch.Code != http.StatusOK || recV2Patch.Body.String() != "patch-9" {
		t.Errorf("unexpected PATCH /api/v2/items/9: %d %q", recV2Patch.Code, recV2Patch.Body.String())
	}

	recV2Del := httptest.NewRecorder()
	r.ServeHTTP(recV2Del, httptest.NewRequest(http.MethodDelete, "/api/v2/items/9", nil))
	if recV2Del.Code != http.StatusNoContent {
		t.Errorf("unexpected DELETE /api/v2/items/9: %d", recV2Del.Code)
	}
}

func TestRouterCustomErrorHandlerAndStatusInterception(t *testing.T) {
	t.Run("CustomHTMLPagesMux404_405_RedirectAndRecoverPanic", func(t *testing.T) {
		var logged []error
		r := NewRouter(
			WithErrorLogger(func(req *http.Request, err error) {
				logged = append(logged, err)
			}),
			WithErrorHandler(func(w http.ResponseWriter, req *http.Request, err error) {
				switch ErrorStatus(err) {
				case http.StatusNotFound:
					_ = HTML(http.StatusNotFound, "<h1>404 Page</h1>").Respond(w, req)
				case http.StatusInternalServerError:
					_ = HTML(http.StatusInternalServerError, "<h1>500 Page</h1>").Respond(w, req)
				default:
					DefaultErrorHandler(w, req, err)
				}
			}),
		)
		r.Use(RecoverPanic(r.ErrorHandler()))

		r.Get("/only-get", func(w http.ResponseWriter, req *http.Request) (Response, error) {
			return Text(http.StatusOK, "ok"), nil
		})
		r.Get("/dir/", func(w http.ResponseWriter, req *http.Request) (Response, error) {
			return Text(http.StatusOK, "dir"), nil
		})
		r.Get("/teapot", func(w http.ResponseWriter, req *http.Request) (any, error) {
			return nil, NewStatusError(http.StatusTeapot, "short and stout")
		})
		r.Get("/panic", func(w http.ResponseWriter, req *http.Request) (any, error) {
			panic("kaboom")
		})

		// 404 from http.ServeMux renders custom HTML 404 page.
		rec404 := httptest.NewRecorder()
		r.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec404.Code)
		}
		if ct := rec404.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("expected HTML Content-Type, got %q", ct)
		}
		if rec404.Body.String() != "<h1>404 Page</h1>" {
			t.Errorf("expected custom 404 HTML, got %q", rec404.Body.String())
		}

		// 405 from http.ServeMux preserves Allow header and falls back to DefaultErrorHandler JSON.
		rec405 := httptest.NewRecorder()
		r.ServeHTTP(rec405, httptest.NewRequest(http.MethodPost, "/only-get", nil))
		if rec405.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rec405.Code)
		}
		if allow := rec405.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
			t.Errorf("expected Allow header containing GET, got %q", allow)
		}
		if rec405.Body.String() != `{"error":"Method Not Allowed"}` {
			t.Errorf("expected JSON 405 body, got %q", rec405.Body.String())
		}

		// Trailing-slash redirect (307 for method-specific ServeMux route) must NOT be intercepted.
		recRedirect := httptest.NewRecorder()
		r.ServeHTTP(recRedirect, httptest.NewRequest(http.MethodGet, "/dir", nil))
		if recRedirect.Code != http.StatusTemporaryRedirect || recRedirect.Header().Get("Location") != "/dir/" {
			t.Errorf("expected 307 redirect to /dir/, got %d %q", recRedirect.Code, recRedirect.Header().Get("Location"))
		}

		// Fallback to DefaultErrorHandler for custom status.
		recTeapot := httptest.NewRecorder()
		r.ServeHTTP(recTeapot, httptest.NewRequest(http.MethodGet, "/teapot", nil))
		if recTeapot.Code != http.StatusTeapot || recTeapot.Body.String() != `{"error":"short and stout"}` {
			t.Errorf("unexpected teapot response: %d %q", recTeapot.Code, recTeapot.Body.String())
		}

		// Panic goes through RecoverPanic(r.ErrorHandler()) -> WithErrorLogger + custom 500 HTML page.
		logged = nil
		recPanic := httptest.NewRecorder()
		r.ServeHTTP(recPanic, httptest.NewRequest(http.MethodGet, "/panic", nil))
		if recPanic.Code != http.StatusInternalServerError || recPanic.Body.String() != "<h1>500 Page</h1>" {
			t.Errorf("expected custom 500 HTML, got %d %q", recPanic.Code, recPanic.Body.String())
		}
		if len(logged) != 1 || !errors.Is(logged[0], ErrPanic) {
			t.Errorf("expected ErrPanic passed to WithErrorLogger, got %v", logged)
		}
	})

	t.Run("WithInterceptStatusSpecificCodes", func(t *testing.T) {
		r := NewRouter(
			WithErrorHandler(nil), // should safely preserve DefaultErrorHandler
			WithInterceptStatus(http.StatusNotFound, http.StatusForbidden, http.StatusOK),
		)

		files := fstest.MapFS{"app.txt": {Data: []byte("asset")}}
		r.Handle("GET /static/", http.StripPrefix("/static/", Static(false, "", files)))

		r.HandleFunc("GET /raw-forbidden", func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			w.WriteHeader(http.StatusOK) // second WriteHeader must be ignored
			_, _ = w.Write([]byte("raw forbidden text"))
		})
		r.HandleFunc("GET /raw-bad-request", func(w http.ResponseWriter, req *http.Request) {
			http.Error(w, "raw bad request", http.StatusBadRequest)
		})
		r.HandleFunc("GET /raw-ok", func(w http.ResponseWriter, req *http.Request) {
			rc := http.NewResponseController(w)
			_ = rc.Flush()
			_, _ = w.Write([]byte("raw ok"))
		})

		// Intercepted 404 from Static.
		recStatic404 := httptest.NewRecorder()
		r.ServeHTTP(recStatic404, httptest.NewRequest(http.MethodGet, "/static/missing.txt", nil))
		if recStatic404.Code != http.StatusNotFound || recStatic404.Body.String() != `{"error":"Not Found"}` {
			t.Errorf("expected intercepted JSON 404, got %d %q", recStatic404.Code, recStatic404.Body.String())
		}

		// Intercepted 403 from raw HandleFunc.
		rec403 := httptest.NewRecorder()
		r.ServeHTTP(rec403, httptest.NewRequest(http.MethodGet, "/raw-forbidden", nil))
		if rec403.Code != http.StatusForbidden || rec403.Body.String() != `{"error":"Forbidden"}` {
			t.Errorf("expected intercepted JSON 403, got %d %q", rec403.Code, rec403.Body.String())
		}

		// Unlisted 400 passes through untouched.
		rec400 := httptest.NewRecorder()
		r.ServeHTTP(rec400, httptest.NewRequest(http.MethodGet, "/raw-bad-request", nil))
		if rec400.Code != http.StatusBadRequest || strings.TrimSpace(rec400.Body.String()) != "raw bad request" {
			t.Errorf("expected raw 400 passthrough, got %d %q", rec400.Code, rec400.Body.String())
		}

		// 200 is ignored by WithInterceptStatus and ResponseController.Unwrap works.
		recOK := httptest.NewRecorder()
		r.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/raw-ok", nil))
		if recOK.Code != http.StatusOK || recOK.Body.String() != "raw ok" || !recOK.Flushed {
			t.Errorf("expected raw 200 passthrough with flush, got %d %q flushed=%v", recOK.Code, recOK.Body.String(), recOK.Flushed)
		}
	})

	t.Run("WithInterceptStatusAll400To599", func(t *testing.T) {
		var logged []error
		r := NewRouter(
			WithErrorLogger(func(req *http.Request, err error) {
				logged = append(logged, err)
			}),
			WithInterceptStatus(),
		)

		g := r.Group("/raw")
		g.HandleFunc("GET /unavailable", func(w http.ResponseWriter, req *http.Request) {
			http.Error(w, "downstream down", http.StatusServiceUnavailable)
		})
		g.HandleFunc("GET /plain", func(w http.ResponseWriter, req *http.Request) {
			_, _ = w.Write([]byte("plain"))
		})

		rec503 := httptest.NewRecorder()
		r.ServeHTTP(rec503, httptest.NewRequest(http.MethodGet, "/raw/unavailable", nil))
		if rec503.Code != http.StatusServiceUnavailable || rec503.Body.String() != `{"error":"Service Unavailable"}` {
			t.Errorf("expected intercepted 503 JSON, got %d %q", rec503.Code, rec503.Body.String())
		}
		if len(logged) != 1 || ErrorStatus(logged[0]) != http.StatusServiceUnavailable {
			t.Errorf("expected 503 logged, got %v", logged)
		}

		recPlain := httptest.NewRecorder()
		r.ServeHTTP(recPlain, httptest.NewRequest(http.MethodGet, "/raw/plain", nil))
		if recPlain.Code != http.StatusOK || recPlain.Body.String() != "plain" {
			t.Errorf("expected 200 plain, got %d %q", recPlain.Code, recPlain.Body.String())
		}
	})
}
