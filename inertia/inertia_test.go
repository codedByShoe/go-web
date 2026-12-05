package inertia_test

import (
	"encoding/json"
	"errors"
	"html"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/codedbyshoe/go-web"
	"github.com/codedbyshoe/go-web/inertia"
	"github.com/codedbyshoe/go-web/vite"
)

const scriptTemplate = `<!DOCTYPE html>
<html>
<head>
	<title>{{ .title }}</title>
	{{ if .ssr }}{{ raw .ssr.Head }}{{ end }}
	{{ viteTags "resources/js/app.js" }}
</head>
<body>
	{{ if .ssr }}
		{{ raw .ssr.Body }}
	{{ else }}
		<script data-page="app" type="application/json">{{ marshal .page }}</script>
		<div id="app"></div>
	{{ end }}
</body>
</html>`

const divTemplate = `<!DOCTYPE html>
<html>
<body>
	<div id="app" data-page="{{ marshal .page }}"></div>
</body>
</html>`

func newTestInertia(t *testing.T) *inertia.Inertia {
	t.Helper()
	fsys := fstest.MapFS{
		"templates/app.gohtml":   &fstest.MapFile{Data: []byte(scriptTemplate)},
		"templates/div.gohtml":   &fstest.MapFile{Data: []byte(divTemplate)},
		"templates/bad.gohtml":   &fstest.MapFile{Data: []byte(`{{ if }}`)},
		"templates/exec.gohtml":  &fstest.MapFile{Data: []byte(`{{ call .fail }}`)},
		"public/build/manifest.json": &fstest.MapFile{Data: []byte(`{
			"resources/js/app.js": {
				"file": "assets/app.js",
				"css": ["assets/app.css"],
				"isEntry": true
			}
		}`)},
	}

	v := vite.New("public", "build", fsys)
	im := inertia.New("https://example.com/", "templates/app.gohtml", "v1", fsys)
	im.ShareViewData("title", "Default Title")
	im.ShareFunc("viteTags", v.Tags)
	return im
}

func TestRenderHTMLAndJSON(t *testing.T) {
	t.Run("InitialScriptTemplateWithXSSSafeJSON", func(t *testing.T) {
		im := newTestInertia(t)

		req := httptest.NewRequest(http.MethodGet, "/dashboard?tab=1", nil)
		ctx := im.WithViewData(req.Context(), "title", "Dashboard")
		req = req.WithContext(ctx)

		rec := httptest.NewRecorder()
		err := im.Render(rec, req, "Dashboard/Index", inertia.Props{
			"message": "<script>alert(1)</script>",
		})
		if err != nil {
			t.Fatalf("unexpected Render error: %v", err)
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Fatalf("unexpected Content-Type: %q", ct)
		}
		if vary := rec.Header().Get("Vary"); vary != inertia.HeaderInertia {
			t.Fatalf("unexpected Vary header: %q", vary)
		}

		body := rec.Body.String()
		if !strings.Contains(body, "<title>Dashboard</title>") {
			t.Errorf("expected overridden view data title, got:\n%s", body)
		}
		if !strings.Contains(body, `<link rel="stylesheet" href="/build/assets/app.css">`) {
			t.Errorf("expected Vite CSS tag, got:\n%s", body)
		}
		if !strings.Contains(body, `<script type="module" src="/build/assets/app.js"></script>`) {
			t.Errorf("expected Vite JS tag, got:\n%s", body)
		}
		if strings.Contains(body, "<script>alert(1)</script>") {
			t.Fatalf("XSS payload was not escaped in script tag:\n%s", body)
		}

		re := regexp.MustCompile(`<script data-page="app" type="application/json">(.*?)</script>`)
		m := re.FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatalf("could not find script data-page JSON in:\n%s", body)
		}
		var page inertia.Page
		if err := json.Unmarshal([]byte(m[1]), &page); err != nil {
			t.Fatalf("unmarshal script data-page failed: %v\nraw: %s", err, m[1])
		}
		if page.Component != "Dashboard/Index" || page.URL != "/dashboard?tab=1" || page.Version != "v1" {
			t.Fatalf("unexpected page metadata: %+v", page)
		}
		if page.Props["message"] != "<script>alert(1)</script>" {
			t.Fatalf("unexpected message prop: %v", page.Props["message"])
		}
	})

	t.Run("InitialDivDataPageAttribute", func(t *testing.T) {
		im := newTestInertia(t)

		req := httptest.NewRequest(http.MethodGet, "/profile", nil)
		req = req.WithContext(im.WithRootTemplate(req.Context(), "templates/div.gohtml"))

		rec := httptest.NewRecorder()
		if err := im.Render(rec, req, "Profile", inertia.Props{"name": `Ada "L"`}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		re := regexp.MustCompile(`data-page="([^"]*)"`)
		m := re.FindStringSubmatch(rec.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing data-page attribute in:\n%s", rec.Body.String())
		}

		var page inertia.Page
		if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &page); err != nil {
			t.Fatalf("failed to parse attribute JSON: %v", err)
		}
		if page.Props["name"] != `Ada "L"` {
			t.Fatalf("unexpected name prop: %v", page.Props["name"])
		}
	})

	t.Run("DiskTemplateWithoutSlash", func(t *testing.T) {
		dir := t.TempDir()
		tmplPath := filepath.Join(dir, "root.gohtml")
		if err := os.WriteFile(tmplPath, []byte(`<div>{{ .page.Component }}</div>`), 0o600); err != nil {
			t.Fatal(err)
		}

		im := inertia.New("", tmplPath, "1")
		rec := httptest.NewRecorder()
		if err := im.Render(rec, httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err != nil {
			t.Fatalf("unexpected disk template error: %v", err)
		}
		if rec.Body.String() != "<div>Home</div>" {
			t.Fatalf("unexpected body: %q", rec.Body.String())
		}

		imSimple := inertia.New("", "nonexistent.gohtml", "1")
		if err := imSimple.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Home", nil); err == nil {
			t.Fatal("expected error for missing disk template")
		}
	})

	t.Run("InertiaJSONResponseAndVaryDedup", func(t *testing.T) {
		im := newTestInertia(t)

		req := httptest.NewRequest(http.MethodGet, "/users", nil)
		req.Header.Set(inertia.HeaderInertia, "true")

		rec := httptest.NewRecorder()
		rec.Header().Add("Vary", "Accept-Encoding, x-inertia")

		err := im.RenderWithStatus(rec, req, http.StatusCreated, "Users/Index", nil)
		if err != nil {
			t.Fatalf("unexpected RenderWithStatus error: %v", err)
		}

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", rec.Code)
		}
		if rec.Header().Get(inertia.HeaderInertia) != "true" {
			t.Fatalf("expected X-Inertia: true")
		}
		if rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("expected application/json, got %q", rec.Header().Get("Content-Type"))
		}
		if len(rec.Header().Values("Vary")) != 1 {
			t.Fatalf("expected Vary not to be duplicated, got %v", rec.Header().Values("Vary"))
		}

		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		props, ok := raw["props"].(map[string]any)
		if !ok || len(props) != 0 {
			t.Fatalf("expected non-nil empty props object, got %#v", raw["props"])
		}
	})

	t.Run("RenderErrors", func(t *testing.T) {
		im := newTestInertia(t)

		// JSON marshal error on Inertia request
		reqJSON := httptest.NewRequest(http.MethodGet, "/", nil)
		reqJSON.Header.Set(inertia.HeaderInertia, "true")
		if err := im.Render(httptest.NewRecorder(), reqJSON, "Bad", inertia.Props{"ch": make(chan int)}); err == nil {
			t.Fatal("expected JSON marshal error")
		}

		// Template parse error on FS
		reqBadTmpl := httptest.NewRequest(http.MethodGet, "/", nil)
		reqBadTmpl = reqBadTmpl.WithContext(im.WithRootTemplate(reqBadTmpl.Context(), "templates/bad.gohtml"))
		if err := im.Render(httptest.NewRecorder(), reqBadTmpl, "Bad", nil); err == nil {
			t.Fatal("expected template parse error")
		}

		// Template execute error (including marshal error inside template)
		imExec := inertia.New("", "templates/exec.gohtml", "1", fstest.MapFS{
			"templates/exec.gohtml": &fstest.MapFile{Data: []byte(`{{ marshal .bad }}`)},
		})
		imExec.ShareViewData("bad", make(chan int))
		if err := imExec.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Bad", nil); err == nil {
			t.Fatal("expected template execute error")
		}

		// Prop evaluation error
		evalErr := errors.New("db offline")
		if err := im.Render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), "Bad", inertia.Props{
			"fail": func() (any, error) { return nil, evalErr },
		}); !errors.Is(err, evalErr) {
			t.Fatalf("expected prop eval error, got %v", err)
		}
	})
}

func TestMiddlewareLocationAndBack(t *testing.T) {
	t.Run("PassthroughNonInertia", func(t *testing.T) {
		im := newTestInertia(t)
		h := im.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusTeapot {
			t.Fatalf("expected 418, got %d", rec.Code)
		}
	})

	t.Run("VersionConflict", func(t *testing.T) {
		im := newTestInertia(t)
		im.SetVersion("v2")
		if im.Version() != "v2" {
			t.Fatalf("expected version v2, got %q", im.Version())
		}

		h := im.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("handler should not run on version mismatch")
		}))

		req := httptest.NewRequest(http.MethodGet, "/items?page=2", nil)
		req.Header.Set(inertia.HeaderInertia, "true")
		req.Header.Set(inertia.HeaderVersion, "v1")

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict, got %d", rec.Code)
		}
		if loc := rec.Header().Get(inertia.HeaderLocation); loc != "https://example.com/items?page=2" {
			t.Fatalf("unexpected X-Inertia-Location: %q", loc)
		}
		if rec.Header().Get("Vary") != inertia.HeaderInertia {
			t.Fatalf("expected Vary: X-Inertia")
		}

		// Empty base URL uses request URI directly.
		imNoBase := inertia.New("", "templates/app.gohtml", "v2")
		rec2 := httptest.NewRecorder()
		imNoBase.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(rec2, req)
		if loc := rec2.Header().Get(inertia.HeaderLocation); loc != "/items?page=2" {
			t.Fatalf("unexpected relative X-Inertia-Location: %q", loc)
		}
	})

	t.Run("Redirect302To303ForPutPatchDelete", func(t *testing.T) {
		im := newTestInertia(t)
		h := im.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/updated", http.StatusFound)
		}))

		for _, tc := range []struct {
			method string
			want   int
		}{
			{http.MethodPost, http.StatusFound},
			{http.MethodPut, http.StatusSeeOther},
			{http.MethodPatch, http.StatusSeeOther},
			{http.MethodDelete, http.StatusSeeOther},
		} {
			req := httptest.NewRequest(tc.method, "/items/1", nil)
			req.Header.Set(inertia.HeaderInertia, "true")
			req.Header.Set(inertia.HeaderVersion, "v1")

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("%s: expected %d, got %d", tc.method, tc.want, rec.Code)
			}
		}
	})

	t.Run("EmptyHandlerFallsBackToBackAndUnwrap", func(t *testing.T) {
		im := newTestInertia(t)

		var unwrapped bool
		hEmpty := im.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rc := http.NewResponseController(w)
			_ = rc
			if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok && u.Unwrap() != nil {
				unwrapped = true
			}
		}))

		req := httptest.NewRequest(http.MethodDelete, "/items/1", nil)
		req.Header.Set(inertia.HeaderInertia, "true")
		req.Header.Set("Referer", "/items")

		rec := httptest.NewRecorder()
		hEmpty.ServeHTTP(rec, req)

		if !unwrapped {
			t.Error("expected middlewareWriter to implement Unwrap")
		}
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/items" {
			t.Fatalf("expected 303 to /items, got %d %q", rec.Code, rec.Header().Get("Location"))
		}

		// Handler writing body without explicit WriteHeader marks wroteHeader.
		hWrite := im.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}))
		rec2 := httptest.NewRecorder()
		hWrite.ServeHTTP(rec2, req)
		if rec2.Code != http.StatusOK || rec2.Body.String() != "ok" {
			t.Fatalf("unexpected write-only response: %d %q", rec2.Code, rec2.Body.String())
		}
	})

	t.Run("LocationAndBackHelpers", func(t *testing.T) {
		im := newTestInertia(t)

		// Inertia Location -> 409 + header
		reqInertia := httptest.NewRequest(http.MethodGet, "/", nil)
		reqInertia.Header.Set(inertia.HeaderInertia, "true")
		rec1 := httptest.NewRecorder()
		im.Location(rec1, reqInertia, "https://oauth.example.com")
		if rec1.Code != http.StatusConflict || rec1.Header().Get(inertia.HeaderLocation) != "https://oauth.example.com" {
			t.Fatalf("unexpected Inertia Location: %d %v", rec1.Code, rec1.Header())
		}

		// Non-Inertia Location -> 302
		rec2 := httptest.NewRecorder()
		im.Location(rec2, httptest.NewRequest(http.MethodGet, "/", nil), "https://oauth.example.com")
		if rec2.Code != http.StatusFound || rec2.Header().Get("Location") != "https://oauth.example.com" {
			t.Fatalf("unexpected standard Location: %d %v", rec2.Code, rec2.Header())
		}

		// Back with fallback and default "/"
		rec3 := httptest.NewRecorder()
		im.Back(rec3, httptest.NewRequest(http.MethodPost, "/", nil), "/login")
		if rec3.Code != http.StatusFound || rec3.Header().Get("Location") != "/login" {
			t.Fatalf("unexpected Back with fallback: %d %q", rec3.Code, rec3.Header().Get("Location"))
		}

		rec4 := httptest.NewRecorder()
		im.Back(rec4, httptest.NewRequest(http.MethodPost, "/", nil))
		if rec4.Code != http.StatusFound || rec4.Header().Get("Location") != "/" {
			t.Fatalf("unexpected Back default: %d %q", rec4.Code, rec4.Header().Get("Location"))
		}
	})
}

func TestWebRouterIntegration(t *testing.T) {
	im := newTestInertia(t)

	r := web.NewRouter(
		web.WithErrorHandler(func(w http.ResponseWriter, req *http.Request, err error) {
			status := web.ErrorStatus(err)
			_ = im.RenderWithStatus(w, req, status, "Error", inertia.Props{
				"status":  status,
				"message": err.Error(),
			})
		}),
	)
	r.Use(im.Middleware)

	r.Get("/home", func(w http.ResponseWriter, req *http.Request) (web.Response, error) {
		return web.Text(http.StatusOK, "not reached"), nil
	})
	r.Get("/dashboard", func(w http.ResponseWriter, req *http.Request) (*inertia.Response, error) {
		return im.Response("Dashboard", inertia.Props{"ok": true}).
			WithStatus(http.StatusCreated).
			WithHeader("X-Custom", "yes"), nil
	})
	r.Get("/empty-status", func(w http.ResponseWriter, req *http.Request) (*inertia.Response, error) {
		return im.Response("Empty").WithStatus(0), nil
	})
	r.Post("/external", func(w http.ResponseWriter, req *http.Request) (*inertia.LocationResponse, error) {
		return im.LocationResponse("https://billing.example.com"), nil
	})
	r.Put("/settings", func(w http.ResponseWriter, req *http.Request) (*inertia.BackResponse, error) {
		return im.BackResponse("/settings"), nil
	})

	// Typed Responder route
	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	req.Header.Set(inertia.HeaderInertia, "true")
	req.Header.Set(inertia.HeaderVersion, "v1")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Header().Get("X-Custom") != "yes" {
		t.Fatalf("unexpected Router response: %d %v", rec.Code, rec.Header())
	}

	// Zero status falls back to 200 OK
	reqZero := httptest.NewRequest(http.MethodGet, "/empty-status", nil)
	reqZero.Header.Set(inertia.HeaderInertia, "true")
	reqZero.Header.Set(inertia.HeaderVersion, "v1")
	recZero := httptest.NewRecorder()
	r.ServeHTTP(recZero, reqZero)
	if recZero.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for zero status, got %d", recZero.Code)
	}

	// LocationResponse
	reqLoc := httptest.NewRequest(http.MethodPost, "/external", nil)
	reqLoc.Header.Set(inertia.HeaderInertia, "true")
	recLoc := httptest.NewRecorder()
	r.ServeHTTP(recLoc, reqLoc)
	if recLoc.Code != http.StatusConflict || recLoc.Header().Get(inertia.HeaderLocation) != "https://billing.example.com" {
		t.Fatalf("unexpected LocationResponse: %d %v", recLoc.Code, recLoc.Header())
	}

	// BackResponse
	reqBack := httptest.NewRequest(http.MethodPut, "/settings", nil)
	reqBack.Header.Set(inertia.HeaderInertia, "true")
	recBack := httptest.NewRecorder()
	r.ServeHTTP(recBack, reqBack)
	if recBack.Code != http.StatusSeeOther || recBack.Header().Get("Location") != "/settings" {
		t.Fatalf("unexpected BackResponse: %d %v", recBack.Code, recBack.Header())
	}

	// 404 handled by Inertia error handler
	req404 := httptest.NewRequest(http.MethodGet, "/nope", nil)
	req404.Header.Set(inertia.HeaderInertia, "true")
	req404.Header.Set(inertia.HeaderVersion, "v1")
	rec404 := httptest.NewRecorder()
	r.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec404.Code)
	}
	var errPage inertia.Page
	if err := json.Unmarshal(rec404.Body.Bytes(), &errPage); err != nil {
		t.Fatal(err)
	}
	if errPage.Component != "Error" || errPage.Props["status"] != float64(404) {
		t.Fatalf("unexpected error page: %+v", errPage)
	}
}

func TestConcurrencyAndTemplateHelpers(t *testing.T) {
	im := newTestInertia(t)
	im.ShareProp("app", "go-web")
	im.ShareFunc("safe", func(s string) template.HTML { return template.HTML(s) })

	var wg sync.WaitGroup
	for idx := range 20 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if n%2 == 0 {
				req.Header.Set(inertia.HeaderInertia, "true")
			}
			rec := httptest.NewRecorder()
			if err := im.Render(rec, req, "Home", inertia.Props{"n": n}); err != nil {
				t.Error(err)
			}
		}(idx)
	}
	wg.Wait()
}
