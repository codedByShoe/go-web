package inertia_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/codedbyshoe/go-web"
	"github.com/codedbyshoe/go-web/inertia"
)

func ExampleNew() {
	fsys := fstest.MapFS{
		"app.gohtml": &fstest.MapFile{
			Data: []byte(`<div id="app" data-page="{{ marshal .page }}"></div>`),
		},
	}

	im := inertia.New("http://localhost:8080", "app.gohtml", "v1", fsys)

	r := web.NewRouter()
	r.Use(im.Middleware)
	r.Get("/hello", func(w http.ResponseWriter, r *http.Request) (*inertia.Response, error) {
		return im.Response("Hello", inertia.Props{"name": "Ada"}), nil
	})

	req := httptest.NewRequest(http.MethodGet, "/hello", nil)
	req.Header.Set(inertia.HeaderInertia, "true")
	req.Header.Set(inertia.HeaderVersion, "v1")

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	fmt.Println(rec.Code, rec.Body.String())
	// Output:
	// 200 {"component":"Hello","props":{"name":"Ada"},"url":"/hello","version":"v1"}
}
