package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"
)

// HandlerFunc handles an HTTP request and returns a response value or an error.
// Values implementing Responder control their own HTTP output; all other non-nil
// values are serialized as 200 OK JSON.
type HandlerFunc[T any] = func(w http.ResponseWriter, r *http.Request) (T, error)

// RouterOption configures a Router created by NewRouter.
type RouterOption func(*Router)

// WithErrorHandler registers a callback invoked for 5xx errors or errors
// returned after response headers have already been written.
func WithErrorHandler(fn func(r *http.Request, err error)) RouterOption {
	return func(r *Router) {
		r.onError = fn
	}
}

// Router wraps http.ServeMux with middleware support, route groups, typed
// JSON/Responder handlers, and structured error serialization.
type Router struct {
	mux         *http.ServeMux
	handler     http.Handler
	middlewares []Middleware
	onError     func(r *http.Request, err error)
}

// NewRouter creates a Router configured with opts.
func NewRouter(opts ...RouterOption) *Router {
	mux := http.NewServeMux()
	r := &Router{
		mux:     mux,
		handler: mux,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}

	return r
}

// Use appends middleware to run around all routes handled by the Router.
func (r *Router) Use(mws ...Middleware) {
	r.middlewares = append(r.middlewares, mws...)
	r.handler = Chain(r.mux, r.middlewares...)
}

// Handle registers a standard http.Handler for pattern.
func (r *Router) Handle(pattern string, h http.Handler) {
	r.mux.Handle(pattern, h)
}

// HandleFunc registers a standard http.HandlerFunc for pattern.
func (r *Router) HandleFunc(pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(pattern, h)
}

// Get registers a GET handler for path.
func (r *Router) Get[T any](path string, h HandlerFunc[T]) {
	r.mux.HandleFunc("GET "+path, wrap(r, h))
}

// Post registers a POST handler for path.
func (r *Router) Post[T any](path string, h HandlerFunc[T]) {
	r.mux.HandleFunc("POST "+path, wrap(r, h))
}

// Put registers a PUT handler for path.
func (r *Router) Put[T any](path string, h HandlerFunc[T]) {
	r.mux.HandleFunc("PUT "+path, wrap(r, h))
}

// Patch registers a PATCH handler for path.
func (r *Router) Patch[T any](path string, h HandlerFunc[T]) {
	r.mux.HandleFunc("PATCH "+path, wrap(r, h))
}

// Delete registers a DELETE handler for path.
func (r *Router) Delete[T any](path string, h HandlerFunc[T]) {
	r.mux.HandleFunc("DELETE "+path, wrap(r, h))
}

// Group creates a route group sharing a URL prefix and optional middleware.
func (r *Router) Group(prefix string, mws ...Middleware) *Group {
	return &Group{
		router:      r,
		prefix:      normalizePrefix(prefix),
		middlewares: slices.Clone(mws),
	}
}

// ServeHTTP dispatches req through the router's cached middleware chain and mux.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.handler.ServeHTTP(w, req)
}

// Group registers routes under a shared prefix and middleware stack.
type Group struct {
	router      *Router
	prefix      string
	middlewares []Middleware
}

// Group creates a nested Group inheriting the parent's prefix and middleware.
func (g *Group) Group(prefix string, mws ...Middleware) *Group {
	combined := append(slices.Clone(g.middlewares), mws...)
	return &Group{
		router:      g.router,
		prefix:      normalizePrefix(joinPath(g.prefix, prefix)),
		middlewares: combined,
	}
}

// Use appends middleware to routes subsequently registered on this Group.
func (g *Group) Use(mws ...Middleware) {
	g.middlewares = append(g.middlewares, mws...)
}

// Handle registers a standard http.Handler under the group's prefix and middleware.
func (g *Group) Handle(pattern string, h http.Handler) {
	g.router.mux.Handle(joinPattern(g.prefix, pattern), Chain(h, g.middlewares...))
}

// HandleFunc registers a standard http.HandlerFunc under the group's prefix and middleware.
func (g *Group) HandleFunc(pattern string, h http.HandlerFunc) {
	g.Handle(pattern, h)
}

// Get registers a GET handler under the group's prefix and middleware.
func (g *Group) Get[T any](path string, h HandlerFunc[T]) {
	g.Handle("GET "+path, wrap(g.router, h))
}

// Post registers a POST handler under the group's prefix and middleware.
func (g *Group) Post[T any](path string, h HandlerFunc[T]) {
	g.Handle("POST "+path, wrap(g.router, h))
}

// Put registers a PUT handler under the group's prefix and middleware.
func (g *Group) Put[T any](path string, h HandlerFunc[T]) {
	g.Handle("PUT "+path, wrap(g.router, h))
}

// Patch registers a PATCH handler under the group's prefix and middleware.
func (g *Group) Patch[T any](path string, h HandlerFunc[T]) {
	g.Handle("PATCH "+path, wrap(g.router, h))
}

// Delete registers a DELETE handler under the group's prefix and middleware.
func (g *Group) Delete[T any](path string, h HandlerFunc[T]) {
	g.Handle("DELETE "+path, wrap(g.router, h))
}

func normalizePrefix(prefix string) string {
	trimmed := strings.Trim(prefix, "/")
	if trimmed == "" {
		return ""
	}
	return "/" + trimmed
}

func joinPath(prefix, p string) string {
	if prefix == "" {
		return p
	}
	if p == "" {
		return prefix
	}
	if strings.HasPrefix(p, "/") {
		return prefix + p
	}
	return prefix + "/" + p
}

func joinPattern(prefix, pattern string) string {
	if prefix == "" {
		return pattern
	}
	if method, rest, ok := strings.Cut(pattern, " "); ok {
		return method + " " + joinPath(prefix, rest)
	}
	return joinPath(prefix, pattern)
}

type responseTracker struct {
	http.ResponseWriter
	wroteHeader bool
}

func (rt *responseTracker) WriteHeader(status int) {
	rt.wroteHeader = true
	rt.ResponseWriter.WriteHeader(status)
}

func (rt *responseTracker) Write(b []byte) (int, error) {
	rt.wroteHeader = true
	return rt.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying ResponseWriter for http.ResponseController.
func (rt *responseTracker) Unwrap() http.ResponseWriter {
	return rt.ResponseWriter
}

func wrap[T any](r *Router, h HandlerFunc[T]) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		rt := &responseTracker{ResponseWriter: w}

		result, err := h(rt, req)
		if err != nil {
			if !rt.wroteHeader {
				r.writeError(w, req, err)
			} else if r.onError != nil {
				r.onError(req, err)
			}
			return
		}

		if rt.wroteHeader {
			return
		}

		if responder, ok := any(result).(Responder); ok {
			if err := responder.Respond(w, req); err != nil {
				r.writeError(w, req, err)
			}
			return
		}

		if any(result) == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if err := JSON(http.StatusOK, result).Respond(w, req); err != nil {
			r.writeError(w, req, err)
		}
	}
}

func (r *Router) writeError(w http.ResponseWriter, req *http.Request, err error) {
	status := http.StatusInternalServerError
	payload := StatusError{
		Code:    status,
		Message: http.StatusText(status),
	}

	var se *StatusError
	if errors.As(err, &se) && se != nil {
		status = se.Code
		payload = *se
	}

	if status == 0 {
		status = http.StatusInternalServerError
	}

	if payload.Message == "" {
		payload.Message = http.StatusText(status)
	}

	if status >= http.StatusInternalServerError && r.onError != nil {
		r.onError(req, err)
	}

	_ = JSON(status, payload).Respond(w, req)
}
