# go-web

Minimal, zero-dependency boilerplate for building web servers in Go.

## Install

```sh
go get github.com/codedbyshoe/go-web
```

Requires Go 1.27 or newer.

## Features

- **Typed Router & Route Groups**: `Get`, `Post`, `Put`, `Patch`, `Delete`, `Group`, `Use`, `Handle`, `HandleFunc`, and automatic `Responder` / JSON / error serialization.
- **Flexible Responses**: `JSON`, `Text`, `HTML`, `Bytes`, `NoContent`, `Redirect`, and immutable `WithHeader` chaining.
- **Structured HTTP Errors**: `StatusError` with `errors.As`/`errors.Unwrap` support, `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, `UnprocessableEntity`, and safe `500` handling.
- **Middleware & Static Files**: `Chain`, `RecoverPanic`, `RequestLogger`, and `Static` (with directory listings disabled unless `index.html` is present).
- **Body Decoding & Form Validation**: `DecodeBody` with media-type and size checks, plus `Form` supporting JSON and `application/x-www-form-urlencoded` requests, typed accessors (`String`, `Int`, `Float`, `Bool`), and `Bag` errors.
- **Structured Logging**: `NewLogger` built on `log/slog` with colored dev output (`NO_COLOR` aware) or JSON output.
- **Graceful Server Runner**: `NewServer`, `Serve`, and `ServeListener` with safe default timeouts and `SIGINT`/`SIGTERM` shutdown.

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

	r := web.NewRouter(web.WithErrorHandler(func(r *http.Request, err error) {
		logger.Error("request error", "method", r.Method, "path", r.URL.Path, "err", err)
	}))
	r.Use(
		web.RequestLogger(logger),
		web.RecoverPanic(func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}),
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

## Testing

```sh
go vet ./...
go test -v -race -cover ./...
```
