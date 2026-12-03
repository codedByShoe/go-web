package web

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestBag(t *testing.T) {
	b := Bag{}

	if b.Has("name") {
		t.Error("expected Has(\"name\") to be false on empty bag")
	}
	if got := b.Get("name"); got != "" {
		t.Errorf("expected empty string, got %q", got)
	}

	b.Add("name", "is required")
	b.Add("name", "is too short")
	b.Add("email", "is invalid")

	if !b.Has("name") {
		t.Error("expected Has(\"name\") to be true")
	}
	if got := b.Get("name"); got != "is required" {
		t.Errorf("expected first message %q, got %q", "is required", got)
	}
	if len(b["name"]) != 2 {
		t.Errorf("expected 2 errors for name, got %d", len(b["name"]))
	}
	if got := b.Get("email"); got != "is invalid" {
		t.Errorf("expected %q, got %q", "is invalid", got)
	}
}

func TestStatusErrorMethods(t *testing.T) {
	cause := errors.New("db connection failed")

	tests := []struct {
		name     string
		err      *StatusError
		expected string
	}{
		{
			name:     "ExplicitMessage",
			err:      &StatusError{Code: http.StatusBadRequest, Message: "bad input", Err: cause},
			expected: "bad input",
		},
		{
			name:     "WrappedErrorFallback",
			err:      &StatusError{Code: http.StatusInternalServerError, Err: cause},
			expected: "db connection failed",
		},
		{
			name:     "HTTPStatusTextFallback",
			err:      &StatusError{Code: http.StatusNotFound},
			expected: "Not Found",
		},
		{
			name:     "ZeroValueFallback",
			err:      &StatusError{},
			expected: "unknown error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}

	wrapped := fmt.Errorf("outer: %w", &StatusError{Code: http.StatusInternalServerError, Err: cause})
	if !errors.Is(wrapped, cause) {
		t.Error("expected errors.Is to match underlying cause via Unwrap")
	}

	var se *StatusError
	if !errors.As(wrapped, &se) {
		t.Error("expected errors.As to match *StatusError")
	}
}

func TestStatusErrorConstructors(t *testing.T) {
	fields := Bag{"email": {"required"}}

	tests := []struct {
		name   string
		err    *StatusError
		code   int
		msg    string
		fields Bag
	}{
		{"NewStatusError", NewStatusError(http.StatusConflict, "conflict"), http.StatusConflict, "conflict", nil},
		{"BadRequest", BadRequest("bad request"), http.StatusBadRequest, "bad request", nil},
		{"Unauthorized", Unauthorized("unauthorized"), http.StatusUnauthorized, "unauthorized", nil},
		{"Forbidden", Forbidden("forbidden"), http.StatusForbidden, "forbidden", nil},
		{"NotFound", NotFound("not found"), http.StatusNotFound, "not found", nil},
		{"UnprocessableEntity", UnprocessableEntity("invalid", fields), http.StatusUnprocessableEntity, "invalid", fields},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Code != tt.code {
				t.Errorf("expected code %d, got %d", tt.code, tt.err.Code)
			}
			if tt.err.Message != tt.msg {
				t.Errorf("expected message %q, got %q", tt.msg, tt.err.Message)
			}
			if len(tt.err.Fields) != len(tt.fields) {
				t.Errorf("expected %d field entries, got %d", len(tt.fields), len(tt.err.Fields))
			}
		})
	}
}

func TestErrorStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"Nil", nil, 0},
		{"StatusErrorWithCode", NotFound("missing"), http.StatusNotFound},
		{"StatusErrorZeroCode", &StatusError{Message: "oops"}, http.StatusInternalServerError},
		{"WrappedStatusError", fmt.Errorf("wrap: %w", Forbidden("nope")), http.StatusForbidden},
		{"PlainError", errors.New("boom"), http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ErrorStatus(tt.err); got != tt.want {
				t.Errorf("ErrorStatus(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}
