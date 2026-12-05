// Package web provides minimal, zero-dependency boilerplate for Go web servers,
// including a generic JSON/responder router with route groups and a
// configurable top-level ErrorHandler (supporting 400–599 status interception),
// structured HTTP errors, panic-recovery and request-logging middleware, static
// file serving without directory listings, JSON and URL-encoded form
// decoding/validation, slog-based logging helpers, and a graceful HTTP server
// runner.
//
// Companion subpackages in this module provide zero-dependency helpers for
// database/sql (github.com/codedbyshoe/go-web/db), Vite asset management
// (github.com/codedbyshoe/go-web/vite), and Inertia.js responses
// (github.com/codedbyshoe/go-web/inertia).
package web
