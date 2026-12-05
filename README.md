# go-web

Minimal, zero-dependency boilerplate for building web servers in Go.

## Install

```sh
go get github.com/codedbyshoe/go-web
```

Requires Go 1.27 or newer.

## Features

- **Typed Router & Route Groups**: `Get`, `Post`, `Put`, `Patch`, `Delete`, `Group`, `Use`, `Handle`, `HandleFunc`, and automatic `Responder` / JSON serialization.
- **Top-Level `ErrorHandler` & Status Interception**: Fiber-style `WithErrorHandler`, `DefaultErrorHandler`, `WithErrorLogger`, and `WithInterceptStatus` to render custom error pages (such as static 404/500 HTML) across typed routes, mux `404`/`405` responses, and raw `400`–`599` handlers.
- **Flexible Responses**: `JSON`, `Text`, `HTML`, `Bytes`, `NoContent`, `Redirect`, and immutable `WithHeader` chaining.
- **Structured HTTP Errors**: `StatusError` with `errors.As`/`errors.Unwrap`, `ErrorStatus`, `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, `UnprocessableEntity`, and safe `500` handling.
- **Middleware & Static Files**: `Chain`, `RecoverPanic`, `RequestLogger`, and `Static` (with directory listings disabled unless `index.html` is present).
- **Body Decoding & Form Validation**: `DecodeBody` with media-type and size checks, plus `Form` supporting JSON and `application/x-www-form-urlencoded` requests, typed accessors (`String`, `Int`, `Float`, `Bool`), and `Bag` errors.
- **Structured Logging**: `NewLogger` built on `log/slog` with colored dev output (`NO_COLOR` aware) or JSON output.
- **Graceful Server Runner**: `NewServer`, `Serve`, and `ServeListener` with safe default timeouts and `SIGINT`/`SIGTERM` shutdown.
- **Database Helpers (`go-web/db`)**: `db.Open` with pool defaults and ping timeout, `db.DBTX`, `db.Scanner`, `db.WithTx` / `db.WithTxOptions` (panic-safe rollback), `db.QueryOne`, `db.QueryAll`, and `db.MapNotFound`.
- **Vite Asset Integration (`go-web/vite`)**: Dev-server HMR detection via `hot` file (`IsRunningHot`, `HotURL`), production manifest resolution (`Asset`, `CSS`, `Preload`, `ManifestHash`) for both `manifest.json` and `.vite/manifest.json` on disk or `fs.FS`, HTML tag helpers (`Tags`, `ReactRefresh`), and `InertiaSSRURL`.
- **Inertia.js Adapter (`go-web/inertia`)**: Full HTML root template and JSON XHR responses (`Render`, `RenderWithStatus`, `Response` `web.Responder`), asset-version & redirect middleware (`Middleware`), `Location` / `Back`, shared/view/template-func helpers, partial reloads, deferred/rescued/optional/always/merge/deep-merge/prepend/scroll/once props, flash & history controls, and optional Node SSR (`EnableSSR`, `EnableSSRWithDefault`).

## Quickstart

```go
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/codedbyshoe/go-web"
)

func main() {
	logger := web.NewLogger(nil, nil)

	r := web.NewRouter(
		web.WithErrorLogger(func(r *http.Request, err error) {
			logger.Error("request error", "method", r.Method, "path", r.URL.Path, "err", err)
		}),
		web.WithErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
			if web.ErrorStatus(err) == http.StatusNotFound {
				_ = web.HTML(http.StatusNotFound, "<h1>Page not found</h1>").Respond(w, r)
				return
			}
			web.DefaultErrorHandler(w, r, err)
		}),
		web.WithInterceptStatus(), // intercept 400–599 from raw handlers (e.g. Static)
	)
	r.Use(
		web.RequestLogger(logger),
		web.RecoverPanic(r.ErrorHandler()),
	)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) (web.Response, error) {
		return web.Text(http.StatusOK, "ok"), nil
	})

	api := r.Group("/api")
	api.Post("/users", func(w http.ResponseWriter, r *http.Request) (web.Response, error) {
		form, err := web.NewFormFromRequest(w, r)
		if err != nil {
			return web.Response{}, err
		}

		form.Required("username", "email")
		form.MatchesPattern("username", web.UsernameRegexp)
		form.MatchesPattern("email", web.EmailRegexp)
		if err := form.ValidationError(); err != nil {
			return web.Response{}, err
		}

		return web.JSON(http.StatusCreated, map[string]string{
			"username": form.String("username"),
		}), nil
	})

	if err := web.Serve(context.Background(), ":8080", r, web.WithServerLogger(logger)); err != nil {
		log.Fatal(err)
	}
}
```

## Vite & Inertia.js Example

```go
package main

import (
	"embed"
	"net/http"

	"github.com/codedbyshoe/go-web"
	"github.com/codedbyshoe/go-web/inertia"
	"github.com/codedbyshoe/go-web/vite"
)

//go:embed public templates
var assetsFS embed.FS

func setupRouter() (*web.Router, error) {
	v := vite.New("public", "build", assetsFS)
	version, err := v.ManifestHash()
	if err != nil && !v.IsRunningHot() {
		return nil, err
	}

	im := inertia.New("http://localhost:8080", "templates/app.gohtml", version, assetsFS)
	im.ShareFunc("vite", v.Tags)
	im.ShareFunc("reactRefresh", v.ReactRefresh)

	r := web.NewRouter()
	r.Use(im.Middleware)

	r.Get("/", func(w http.ResponseWriter, r *http.Request) (*inertia.Response, error) {
		return im.Response("Home", inertia.Props{
			"greeting": "Hello from go-web",
			"stats":    inertia.Defer(func() any { return map[string]int{"users": 42} }),
		}), nil
	})

	r.Handle("/build/", web.Static(v.IsRunningHot(), "public", assetsFS))
	return r, nil
}
```

Root template (`templates/app.gohtml`):

```html
<!DOCTYPE html>
<html lang="en">
<head>
	<meta charset="utf-8">
	<meta name="viewport" content="width=device-width, initial-scale=1">
	{{ if .ssr }}{{ raw .ssr.Head }}{{ end }}
	{{ reactRefresh }}
	{{ vite "resources/js/app.tsx" }}
</head>
<body>
	{{ if .ssr }}
		{{ raw .ssr.Body }}
	{{ else }}
		<script data-page="app" type="application/json">{{ marshal .page }}</script>
		<div id="app"></div>
	{{ end }}
</body>
</html>
```

## Database Helpers Example

```go
import "github.com/codedbyshoe/go-web/db"

sqlDB, err := db.Open(ctx, "pgx", dsn)
if err != nil {
	log.Fatal(err)
}
defer sqlDB.Close()

user, err := db.QueryOne(ctx, sqlDB, func(s db.Scanner) (User, error) {
	var u User
	err := s.Scan(&u.ID, &u.Email)
	return u, err
}, "SELECT id, email FROM users WHERE id = $1", id)
if err != nil {
	return nil, db.MapNotFound(err, "user not found")
}

err = db.WithTx(ctx, sqlDB, func(tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE accounts SET balance = balance - $1 WHERE id = $2", 100, fromID)
	return err
})
```

## Testing

```sh
go vet ./...
go test -v -race -cover ./...
```
