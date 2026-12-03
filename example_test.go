package web_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/codedbyshoe/go-web"
)

func ExampleNewRouter() {
	r := web.NewRouter()
	r.Get("/hello/{name}", func(w http.ResponseWriter, r *http.Request) (map[string]string, error) {
		return map[string]string{"hello": r.PathValue("name")}, nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/hello/world", nil))

	fmt.Println(rec.Code, rec.Body.String())
	// Output:
	// 200 {"hello":"world"}
}

func ExampleRouter_Group() {
	r := web.NewRouter()
	api := r.Group("/api", func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-API", "v1")
			next.ServeHTTP(w, r)
		})
	})

	api.Get("/ping", func(w http.ResponseWriter, r *http.Request) (web.Response, error) {
		return web.Text(http.StatusOK, "pong"), nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ping", nil))

	fmt.Println(rec.Code, rec.Header().Get("X-API"), rec.Body.String())
	// Output:
	// 200 v1 pong
}

func ExampleRecoverPanic() {
	r := web.NewRouter()
	r.Use(web.RecoverPanic(func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))

	r.Get("/boom", func(w http.ResponseWriter, r *http.Request) (string, error) {
		panic("unexpected failure")
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))

	fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	// Output:
	// 500 internal error
}

func ExampleDecodeBody() {
	type payload struct {
		Name string `json:"name"`
	}

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Ada"}`))
	req.Header.Set("Content-Type", "application/json")

	var p payload
	err := web.DecodeBody(httptest.NewRecorder(), req, &p)
	fmt.Println(err, p.Name)
	// Output:
	// <nil> Ada
}

func ExampleForm() {
	form := web.NewForm(map[string]any{
		"username": "ada_lovelace",
		"age":      "36",
		"active":   "on",
	})
	form.Required("username")
	form.MatchesPattern("username", web.UsernameRegexp)

	fmt.Println(form.IsValid(), form.String("username"), form.Int("age"), form.Bool("active"))
	// Output:
	// true ada_lovelace 36 true
}

func ExampleWithErrorHandler() {
	r := web.NewRouter(
		web.WithErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
			switch web.ErrorStatus(err) {
			case http.StatusNotFound:
				_ = web.HTML(http.StatusNotFound, "<h1>Not Found</h1>").Respond(w, r)
			case http.StatusInternalServerError:
				_ = web.HTML(http.StatusInternalServerError, "<h1>Server Error</h1>").Respond(w, r)
			default:
				web.DefaultErrorHandler(w, r, err)
			}
		}),
	)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))

	fmt.Println(rec.Code, rec.Body.String())
	// Output:
	// 404 <h1>Not Found</h1>
}

func ExampleMapNotFound() {
	err := web.MapNotFound(sql.ErrNoRows, "user not found")
	fmt.Println(web.ErrorStatus(err), err)
	// Output:
	// 404 user not found
}
