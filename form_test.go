package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestNewFormAndFromRequest(t *testing.T) {
	t.Run("NewFormWithData", func(t *testing.T) {
		f := NewForm(map[string]any{"name": "John"})
		if f.Data["name"] != "John" {
			t.Errorf("expected John, got %v", f.Data["name"])
		}
		if !f.IsValid() {
			t.Error("expected form to be valid")
		}
	})

	t.Run("NewFormWithNilData", func(t *testing.T) {
		f := NewForm(nil)
		if f.Data == nil {
			t.Fatal("expected non-nil Data map")
		}
		if !f.IsValid() {
			t.Error("expected form to be valid")
		}
	})

	t.Run("NewFormFromRequestValid", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"John"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		f, err := NewFormFromRequest(w, r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.Data["name"] != "John" {
			t.Errorf("expected John, got %v", f.Data["name"])
		}
	})

	t.Run("NewFormFromRequestNullJSON", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`null`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		f, err := NewFormFromRequest(w, r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.Data == nil {
			t.Error("expected non-nil Data map for JSON null")
		}
	})

	t.Run("NewFormFromRequestDecodeError", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		_, err := NewFormFromRequest(w, r)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", se.Code)
		}
	})
}

func TestFormValidationError(t *testing.T) {
	f := NewForm(map[string]any{})
	if err := f.ValidationError(); err != nil {
		t.Fatalf("expected nil when valid, got %v", err)
	}

	f.Required("email")
	if f.IsValid() {
		t.Fatal("expected form to be invalid")
	}

	se := f.ValidationError()
	if se == nil {
		t.Fatal("expected non-nil StatusError")
	}
	if se.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422, got %d", se.Code)
	}
	if !se.Fields.Has("email") {
		t.Error("expected email error in Fields")
	}
}

func TestFormRequired(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]any
		field   string
		isValid bool
	}{
		{"ValidString", map[string]any{"name": "John"}, "name", true},
		{"MissingField", map[string]any{}, "name", false},
		{"NilField", map[string]any{"name": nil}, "name", false},
		{"EmptyString", map[string]any{"name": ""}, "name", false},
		{"WhitespaceOnly", map[string]any{"name": "   "}, "name", false},
		{"NumberValue", map[string]any{"age": float64(25)}, "age", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewForm(tt.data)
			f.Required(tt.field)

			if tt.isValid != f.IsValid() {
				t.Errorf("expected valid=%v, got %v", tt.isValid, f.IsValid())
			}
		})
	}

	t.Run("MultipleFields", func(t *testing.T) {
		f := NewForm(map[string]any{"name": "John"})
		f.Required("name", "email")

		if f.Errors.Has("name") {
			t.Error("expected no error for name")
		}
		if !f.Errors.Has("email") {
			t.Error("expected error for email")
		}
	})
}

func TestFormMatchesPattern(t *testing.T) {
	pattern := regexp.MustCompile(`^[a-z]+$`)

	tests := []struct {
		name    string
		data    map[string]any
		pattern *regexp.Regexp
		isValid bool
	}{
		{"MatchingPattern", map[string]any{"field": "abc"}, pattern, true},
		{"NonMatchingPattern", map[string]any{"field": "ABC123"}, pattern, false},
		{"NilField", map[string]any{}, pattern, true},
		{"EmptyString", map[string]any{"field": ""}, pattern, true},
		{"NonStringType", map[string]any{"field": float64(123)}, pattern, true},
		{"NilPattern", map[string]any{"field": "abc"}, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewForm(tt.data)
			f.MatchesPattern("field", tt.pattern)

			if tt.isValid != f.IsValid() {
				t.Errorf("expected valid=%v, got %v", tt.isValid, f.IsValid())
			}
		})
	}
}

func TestFormMin(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]any
		min     float64
		isValid bool
	}{
		{"Float64BelowMin", map[string]any{"field": float64(3)}, 5, false},
		{"Float64AtMin", map[string]any{"field": float64(5)}, 5, true},
		{"Float64AboveMin", map[string]any{"field": float64(10)}, 5, true},
		{"IntBelowMin", map[string]any{"field": int(4)}, 5, false},
		{"IntAtMin", map[string]any{"field": int(5)}, 5, true},
		{"Int64BelowMin", map[string]any{"field": int64(4)}, 5, false},
		{"Int64AtMin", map[string]any{"field": int64(5)}, 5, true},
		{"StringShorterThanMin", map[string]any{"field": "ab"}, 3, false},
		{"StringAtMinLength", map[string]any{"field": "abc"}, 3, true},
		{"MultibyteStringShorterThanMin", map[string]any{"field": "Ádá"}, 4, false},
		{"StringAboveMinLength", map[string]any{"field": "abcdef"}, 3, true},
		{"NilField", map[string]any{}, 5, true},
		{"EmptyString", map[string]any{"field": ""}, 5, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewForm(tt.data)
			f.Min("field", tt.min)

			if tt.isValid != f.IsValid() {
				t.Errorf("expected valid=%v, got %v", tt.isValid, f.IsValid())
			}
		})
	}
}

func TestFormMax(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]any
		max     float64
		isValid bool
	}{
		{"Float64AboveMax", map[string]any{"field": float64(10)}, 5, false},
		{"Float64AtMax", map[string]any{"field": float64(5)}, 5, true},
		{"Float64BelowMax", map[string]any{"field": float64(3)}, 5, true},
		{"IntAboveMax", map[string]any{"field": int(6)}, 5, false},
		{"IntAtMax", map[string]any{"field": int(5)}, 5, true},
		{"Int64AboveMax", map[string]any{"field": int64(6)}, 5, false},
		{"Int64AtMax", map[string]any{"field": int64(5)}, 5, true},
		{"StringLongerThanMax", map[string]any{"field": "abcdef"}, 3, false},
		{"StringAtMaxLength", map[string]any{"field": "abc"}, 3, true},
		{"MultibyteStringAtMaxLength", map[string]any{"field": "Ádám"}, 4, true},
		{"StringBelowMaxLength", map[string]any{"field": "ab"}, 3, true},
		{"NilField", map[string]any{}, 5, true},
		{"EmptyString", map[string]any{"field": ""}, 5, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewForm(tt.data)
			f.Max("field", tt.max)

			if tt.isValid != f.IsValid() {
				t.Errorf("expected valid=%v, got %v", tt.isValid, f.IsValid())
			}
		})
	}
}

func TestUsernameRegexp(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"ValidAlphanumeric", "john123", true},
		{"ValidWithDots", "john.doe", true},
		{"ValidWithHyphens", "john-doe", true},
		{"ValidWithUnderscores", "john_doe", true},
		{"ValidMixed", "john.doe_123_test", true},
		{"EmptyString", "", false},
		{"WithSpaces", "john doe", false},
		{"WithSpecialChars", "john@doe", false},
		{"WithBackslash", "john\\doe", false},
		{"WithBracket", "john]doe", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UsernameRegexp.MatchString(tt.input); tt.expected != got {
				t.Errorf("expected %v, got %v for %q", tt.expected, got, tt.input)
			}
		})
	}
}

func TestEmailRegexp(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"ValidSimple", "test@example.com", true},
		{"ValidWithDots", "test.name@example.com", true},
		{"ValidWithPlus", "test+tag@example.com", true},
		{"ValidSubdomain", "test@sub.example.com", true},
		{"EmptyString", "", false},
		{"NoAtSign", "testexample.com", false},
		{"NoDomain", "test@", false},
		{"NoLocalPart", "@example.com", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EmailRegexp.MatchString(tt.input); tt.expected != got {
				t.Errorf("expected %v, got %v for %q", tt.expected, got, tt.input)
			}
		})
	}
}

func TestFormTypedAccessors(t *testing.T) {
	f := NewForm(map[string]any{
		"str":        "hello",
		"intVal":     int(7),
		"int64Val":   int64(42),
		"floatInt":   float64(9),
		"floatVal":   float64(3.14),
		"intStr":     " 123 ",
		"badIntStr":  "abc",
		"floatStr":   " 2.5 ",
		"badFloat":   "xyz",
		"boolVal":    true,
		"boolTrue":   "true",
		"boolOn":     "ON",
		"boolYes":    "Yes",
		"boolZero":   "0",
		"boolInvalid": "maybe",
	})

	if got := f.String("str"); got != "hello" {
		t.Errorf("String(str)=%q, want hello", got)
	}
	if got := f.String("intVal"); got != "" {
		t.Errorf("String(intVal)=%q, want empty", got)
	}

	if got := f.Int("intVal"); got != 7 {
		t.Errorf("Int(intVal)=%d, want 7", got)
	}
	if got := f.Int("int64Val"); got != 42 {
		t.Errorf("Int(int64Val)=%d, want 42", got)
	}
	if got := f.Int("floatInt"); got != 9 {
		t.Errorf("Int(floatInt)=%d, want 9", got)
	}
	if got := f.Int("intStr"); got != 123 {
		t.Errorf("Int(intStr)=%d, want 123", got)
	}
	if got := f.Int("badIntStr"); got != 0 {
		t.Errorf("Int(badIntStr)=%d, want 0", got)
	}
	if got := f.Int("missing"); got != 0 {
		t.Errorf("Int(missing)=%d, want 0", got)
	}

	if got := f.Float("floatVal"); got != 3.14 {
		t.Errorf("Float(floatVal)=%v, want 3.14", got)
	}
	if got := f.Float("intVal"); got != 7 {
		t.Errorf("Float(intVal)=%v, want 7", got)
	}
	if got := f.Float("floatStr"); got != 2.5 {
		t.Errorf("Float(floatStr)=%v, want 2.5", got)
	}
	if got := f.Float("badFloat"); got != 0 {
		t.Errorf("Float(badFloat)=%v, want 0", got)
	}
	if got := f.Float("missing"); got != 0 {
		t.Errorf("Float(missing)=%v, want 0", got)
	}

	if !f.Bool("boolVal") || !f.Bool("boolTrue") || !f.Bool("boolOn") || !f.Bool("boolYes") {
		t.Error("expected truthy Bool values to return true")
	}
	if f.Bool("boolZero") || f.Bool("boolInvalid") || f.Bool("missing") {
		t.Error("expected falsy/invalid/missing Bool values to return false")
	}
}

func TestNewFormFromRequestURLEncoded(t *testing.T) {
	t.Run("ValidURLEncodedForm", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("username=ada&age=36&active=on"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
		w := httptest.NewRecorder()

		f, err := NewFormFromRequest(w, r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.String("username") != "ada" || f.Int("age") != 36 || !f.Bool("active") {
			t.Errorf("unexpected parsed form data: %+v", f.Data)
		}
	})

	t.Run("InvalidPercentEncoding", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("username=%ZZ"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		_, err := NewFormFromRequest(w, r)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", se.Code)
		}
	})

	t.Run("OversizedURLEncodedForm", func(t *testing.T) {
		body := "data=" + strings.Repeat("a", DefaultMaxBodyBytes)
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()

		_, err := NewFormFromRequest(w, r)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StatusError, got %T (%v)", err, err)
		}
		if se.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("expected 413, got %d", se.Code)
		}
	})
}
