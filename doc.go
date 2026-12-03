// Package web provides minimal, zero-dependency boilerplate for Go web servers,
// including a generic JSON/responder router with route groups and a
// configurable top-level ErrorHandler (supporting 400–599 status interception),
// structured HTTP errors, panic-recovery and request-logging middleware, static
// file serving without directory listings, JSON and URL-encoded form
// decoding/validation, slog-based logging helpers, a graceful HTTP server
// runner, and driver-agnostic database/sql helpers.
package web
