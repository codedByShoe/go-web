package web

import (
	"errors"
	"net/http"
)

// ErrPanic is wrapped around values recovered by RecoverPanic.
var ErrPanic = errors.New("web: panic")

// Bag stores validation error messages keyed by field name.
type Bag map[string][]string

// Add appends a validation error message for field.
func (b Bag) Add(field, message string) {
	b[field] = append(b[field], message)
}

// Get returns the first validation error message for field, or an empty string if none exist.
func (b Bag) Get(field string) string {
	if msgs := b[field]; len(msgs) > 0 {
		return msgs[0]
	}

	return ""
}

// Has reports whether field has at least one validation error message.
func (b Bag) Has(field string) bool {
	return len(b[field]) > 0
}

// StatusError represents an HTTP error response with an optional underlying cause and field errors.
type StatusError struct {
	Code    int    `json:"-"`
	Message string `json:"error"`
	Fields  Bag    `json:"fields,omitempty"`
	Err     error  `json:"-"`
}

// Error implements the error interface.
func (e *StatusError) Error() string {
	if e.Message != "" {
		return e.Message
	}

	if e.Err != nil {
		return e.Err.Error()
	}

	if text := http.StatusText(e.Code); text != "" {
		return text
	}

	return "unknown error"
}

// Unwrap returns the underlying error, if any.
func (e *StatusError) Unwrap() error {
	return e.Err
}

// NewStatusError creates a StatusError with the given HTTP status code and message.
func NewStatusError(code int, msg string) *StatusError {
	return &StatusError{
		Code:    code,
		Message: msg,
	}
}

// BadRequest returns a 400 Bad Request StatusError.
func BadRequest(msg string) *StatusError {
	return NewStatusError(http.StatusBadRequest, msg)
}

// Unauthorized returns a 401 Unauthorized StatusError.
func Unauthorized(msg string) *StatusError {
	return NewStatusError(http.StatusUnauthorized, msg)
}

// Forbidden returns a 403 Forbidden StatusError.
func Forbidden(msg string) *StatusError {
	return NewStatusError(http.StatusForbidden, msg)
}

// NotFound returns a 404 Not Found StatusError.
func NotFound(msg string) *StatusError {
	return NewStatusError(http.StatusNotFound, msg)
}

// UnprocessableEntity returns a 422 Unprocessable Entity StatusError with optional field errors.
func UnprocessableEntity(msg string, fields Bag) *StatusError {
	return &StatusError{
		Code:    http.StatusUnprocessableEntity,
		Message: msg,
		Fields:  fields,
	}
}

// ErrorStatus returns the HTTP status code associated with err, or 0 if err is nil.
// Non-StatusError errors and StatusErrors with Code == 0 map to 500 Internal Server Error.
func ErrorStatus(err error) int {
	if err == nil {
		return 0
	}

	var se *StatusError
	if errors.As(err, &se) && se != nil && se.Code != 0 {
		return se.Code
	}

	return http.StatusInternalServerError
}
