package web

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read failed")
}

func TestDecodeBody(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		expectErr   bool
		errStatus   int
		errMsg      string
	}{
		{
			name:        "ValidJSON",
			contentType: "application/json",
			body:        `{"name":"John"}`,
		},
		{
			name:        "ValidJSONWithCharset",
			contentType: "application/json; charset=utf-8",
			body:        `{"name":"John"}`,
		},
		{
			name:        "ValidProblemJSON",
			contentType: "application/problem+json",
			body:        `{"name":"John"}`,
		},
		{
			name:        "NoContentType",
			contentType: "",
			body:        `{"name":"John"}`,
		},
		{
			name:        "InvalidContentType",
			contentType: "text/plain",
			body:        `{"name":"John"}`,
			expectErr:   true,
			errStatus:   http.StatusUnsupportedMediaType,
			errMsg:      "Content-Type header contains an invalid value",
		},
		{
			name:        "MalformedContentType",
			contentType: ";;;",
			body:        `{"name":"John"}`,
			expectErr:   true,
			errStatus:   http.StatusUnsupportedMediaType,
			errMsg:      "Content-Type header contains an invalid value",
		},
		{
			name:        "EmptyBody",
			contentType: "application/json",
			body:        "",
			expectErr:   true,
			errStatus:   http.StatusBadRequest,
			errMsg:      "Request body must not be empty",
		},
		{
			name:        "MalformedJSONSyntaxError",
			contentType: "application/json",
			body:        `{"name":}`,
			expectErr:   true,
			errStatus:   http.StatusBadRequest,
			errMsg:      "Request body contains badly-formed JSON (at position",
		},
		{
			name:        "TruncatedJSONUnexpectedEOF",
			contentType: "application/json",
			body:        `{"name": "John"`,
			expectErr:   true,
			errStatus:   http.StatusBadRequest,
			errMsg:      "Request body contains badly-formed JSON",
		},
		{
			name:        "MultipleJSONObjects",
			contentType: "application/json",
			body:        `{"name":"John"}{"name":"Jane"}`,
			expectErr:   true,
			errStatus:   http.StatusBadRequest,
			errMsg:      "Request body must only contain a single JSON object",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			if tt.contentType != "" {
				r.Header.Set("Content-Type", tt.contentType)
			}
			w := httptest.NewRecorder()

			var dst map[string]any
			err := DecodeBody(w, r, &dst)

			if !tt.expectErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if dst["name"] != "John" {
					t.Errorf("expected dst[name]=John, got %v", dst["name"])
				}
				return
			}

			if err == nil {
				t.Fatal("expected error, got nil")
			}

			var se *StatusError
			if !errors.As(err, &se) {
				t.Fatalf("expected *StatusError, got %T", err)
			}
			if se.Code != tt.errStatus {
				t.Errorf("expected status %d, got %d", tt.errStatus, se.Code)
			}
			if !strings.Contains(se.Message, tt.errMsg) {
				t.Errorf("expected message containing %q, got %q", tt.errMsg, se.Message)
			}
		})
	}
}

func TestDecodeBodyConcreteStruct(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
		Age  int    `json:"age"`
	}

	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Alice","age":30}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	var dst payload
	if err := DecodeBody(w, r, &dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dst.Name != "Alice" || dst.Age != 30 {
		t.Errorf("expected {Alice 30}, got %+v", dst)
	}
}

func TestDecodeBodyTypeMismatch(t *testing.T) {
	t.Run("NamedField", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"age":"not a number"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		var dst struct {
			Age int `json:"age"`
		}

		err := DecodeBody(w, r, &dst)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", se.Code)
		}
		if !strings.Contains(se.Message, `"age"`) {
			t.Errorf("expected field name in error message, got %q", se.Message)
		}
	})

	t.Run("RootValue", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`"not an object"`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		var dst struct {
			Age int `json:"age"`
		}

		err := DecodeBody(w, r, &dst)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", se.Code)
		}
		if !strings.Contains(se.Message, "invalid value (at position") {
			t.Errorf("expected root invalid value message, got %q", se.Message)
		}
	})
}

func TestDecodeBodyOversizedAndRawErrors(t *testing.T) {
	t.Run("BodyTooLarge", func(t *testing.T) {
		oversized := `{"data":"` + strings.Repeat("a", DefaultMaxBodyBytes) + `"}`
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(oversized))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		var dst map[string]any
		err := DecodeBody(w, r, &dst)

		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("expected 413, got %d", se.Code)
		}
	})

	t.Run("UnderlyingReaderError", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", io.NopCloser(failingReader{}))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		var dst map[string]any
		err := DecodeBody(w, r, &dst)
		if err == nil || err.Error() != "read failed" {
			t.Fatalf("expected raw read error, got %v", err)
		}
	})
}
