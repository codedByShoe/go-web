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

// ErrorHandler writes an HTTP error response for err.
type ErrorHandler func(w http.ResponseWriter, r *http.Request, err error)

// DefaultErrorHandler serializes StatusError values with their HTTP status code
// and message (plus optional validation fields), and renders all other errors as
// a generic 500 Internal Server Error JSON payload.
func DefaultErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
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

	_ = JSON(status, payload).Respond(w, r)
}

// RouterOption configures a Router created by NewRouter.
type RouterOption func(*Router)

// WithErrorHandler configures the top-level ErrorHandler used to render errors
// from typed handlers, intercepted 4xx/5xx responses, and mux 404/405 responses.
func WithErrorHandler(fn ErrorHandler) RouterOption {
	return func(r *Router) {
		if fn != nil {
			r.errorHandler = fn
		}
	}
}

// WithErrorLogger registers a callback invoked for 5xx errors or errors
// returned after response headers have already been written.
func WithErrorLogger(fn func(r *http.Request, err error)) RouterOption {
	return func(r *Router) {
		r.onError = fn
	}
}

// WithInterceptStatus configures raw http.Handler routes (registered via Handle
// or HandleFunc) to route matching 400–599 status codes through the router's
// ErrorHandler. Passing no codes intercepts all 400–599 statuses; passing
// specific codes intercepts only those within 400–599.
func WithInterceptStatus(codes ...int) RouterOption {
	return func(r *Router) {
		if len(codes) == 0 {
			r.interceptMatch = isErrorStatus
			return
		}

		allowed := make(map[int]struct{}, len(codes))
		for _, c := range codes {
			if isErrorStatus(c) {
				allowed[c] = struct{}{}
			}
		}

		r.interceptMatch = func(code int) bool {
			_, ok := allowed[code]
			return ok
		}
	}
}

// Router wraps http.ServeMux with middleware support, route groups, typed
// JSON/Responder handlers, and a configurable top-level ErrorHandler.
type Router struct {
	mux            *http.ServeMux
	handler        http.Handler
	middlewares    []Middleware
	errorHandler   ErrorHandler
	onError        func(r *http.Request, err error)
	interceptMatch func(int) bool
}

// NewRouter creates a Router configured with opts.
func NewRouter(opts ...RouterOption) *Router {
	r := &Router{
		mux:          http.NewServeMux(),
		errorHandler: DefaultErrorHandler,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}

	r.handler = http.HandlerFunc(r.dispatch)
	return r
}

// ErrorHandler returns an ErrorHandler that invokes the router's error logger
// (for 5xx errors) and configured ErrorHandler. It can be passed directly to
// RecoverPanic(r.ErrorHandler()).
func (r *Router) ErrorHandler() ErrorHandler {
	return r.handleError
}

// Use appends middleware to run around all routes handled by the Router.
func (r *Router) Use(mws ...Middleware) {
	r.middlewares = append(r.middlewares, mws...)
	r.handler = Chain(http.HandlerFunc(r.dispatch), r.middlewares...)
}

// Handle registers a standard http.Handler for pattern.
func (r *Router) Handle(pattern string, h http.Handler) {
	r.mux.Handle(pattern, r.wrapRaw(h))
}

// HandleFunc registers a standard http.HandlerFunc for pattern.
func (r *Router) HandleFunc(pattern string, h http.HandlerFunc) {
	r.Handle(pattern, h)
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

func (r *Router) dispatch(w http.ResponseWriter, req *http.Request) {
	_, pattern := r.mux.Handler(req)
	if pattern != "" {
		r.mux.ServeHTTP(w, req)
		return
	}

	r.serveIntercepted(w, req, r.mux, isMuxErrorStatus)
}

func (r *Router) wrapRaw(h http.Handler) http.Handler {
	if r.interceptMatch == nil {
		return h
	}

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveIntercepted(w, req, h, r.interceptMatch)
	})
}

func (r *Router) serveIntercepted(w http.ResponseWriter, req *http.Request, h http.Handler, match func(int) bool) {
	si := &statusInterceptor{
		ResponseWriter: w,
		match:          match,
	}

	h.ServeHTTP(si, req)
	if si.intercepted != 0 {
		w.Header().Del("Content-Type")
		w.Header().Del("Content-Length")
		w.Header().Del("X-Content-Type-Options")
		r.handleError(w, req, NewStatusError(si.intercepted, ""))
	}
}

func (r *Router) handleError(w http.ResponseWriter, req *http.Request, err error) {
	if ErrorStatus(err) >= http.StatusInternalServerError && r.onError != nil {
		r.onError(req, err)
	}

	r.errorHandler(w, req, err)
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
	g.router.mux.Handle(joinPattern(g.prefix, pattern), Chain(g.router.wrapRaw(h), g.middlewares...))
}

// HandleFunc registers a standard http.HandlerFunc under the group's prefix and middleware.
func (g *Group) HandleFunc(pattern string, h http.HandlerFunc) {
	g.Handle(pattern, h)
}

func (g *Group) handleTyped(pattern string, h http.Handler) {
	g.router.mux.Handle(joinPattern(g.prefix, pattern), Chain(h, g.middlewares...))
}

// Get registers a GET handler under the group's prefix and middleware.
func (g *Group) Get[T any](path string, h HandlerFunc[T]) {
	g.handleTyped("GET "+path, wrap(g.router, h))
}

// Post registers a POST handler under the group's prefix and middleware.
func (g *Group) Post[T any](path string, h HandlerFunc[T]) {
	g.handleTyped("POST "+path, wrap(g.router, h))
}

// Put registers a PUT handler under the group's prefix and middleware.
func (g *Group) Put[T any](path string, h HandlerFunc[T]) {
	g.handleTyped("PUT "+path, wrap(g.router, h))
}

// Patch registers a PATCH handler under the group's prefix and middleware.
func (g *Group) Patch[T any](path string, h HandlerFunc[T]) {
	g.handleTyped("PATCH "+path, wrap(g.router, h))
}

// Delete registers a DELETE handler under the group's prefix and middleware.
func (g *Group) Delete[T any](path string, h HandlerFunc[T]) {
	g.handleTyped("DELETE "+path, wrap(g.router, h))
}

func isErrorStatus(code int) bool {
	return code >= http.StatusBadRequest && code <= 599
}

func isMuxErrorStatus(code int) bool {
	return code == http.StatusNotFound || code == http.StatusMethodNotAllowed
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

type statusInterceptor struct {
	http.ResponseWriter
	match       func(int) bool
	wroteHeader bool
	intercepted int
}

func (si *statusInterceptor) WriteHeader(code int) {
	if si.wroteHeader {
		return
	}
	si.wroteHeader = true

	if si.match(code) {
		si.intercepted = code
		return
	}

	si.ResponseWriter.WriteHeader(code)
}

func (si *statusInterceptor) Write(b []byte) (int, error) {
	if !si.wroteHeader {
		si.WriteHeader(http.StatusOK)
	}
	if si.intercepted != 0 {
		return len(b), nil
	}

	return si.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying ResponseWriter for http.ResponseController.
func (si *statusInterceptor) Unwrap() http.ResponseWriter {
	return si.ResponseWriter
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
				r.handleError(w, req, err)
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
				r.handleError(w, req, err)
			}
			return
		}

		if any(result) == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if err := JSON(http.StatusOK, result).Respond(w, req); err != nil {
			r.handleError(w, req, err)
		}
	}
}
