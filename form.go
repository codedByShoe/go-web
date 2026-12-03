package web

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// UsernameRegexp matches usernames composed of ASCII letters, digits, dots, underscores, and hyphens.
var UsernameRegexp = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// EmailRegexp matches standard email address syntax.
var EmailRegexp = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+\\/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")

// Form validates decoded JSON or URL-encoded form field data and collects errors in Errors.
type Form struct {
	Data   map[string]any
	Errors Bag
}

// NewForm creates a Form initialized with data (or an empty map if data is nil).
func NewForm(data map[string]any) *Form {
	if data == nil {
		data = map[string]any{}
	}

	return &Form{
		Data:   data,
		Errors: Bag{},
	}
}

// NewFormFromRequest decodes either an application/x-www-form-urlencoded or JSON
// request body into a Form.
func NewFormFromRequest(w http.ResponseWriter, r *http.Request) (*Form, error) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err == nil && mediaType == "application/x-www-form-urlencoded" {
			r.Body = http.MaxBytesReader(w, r.Body, DefaultMaxBodyBytes)
			if err := r.ParseForm(); err != nil {
				if errors.As(err, new(*http.MaxBytesError)) {
					return nil, NewStatusError(http.StatusRequestEntityTooLarge, "Request body must not be larger than 1MB")
				}
				return nil, BadRequest("Request body contains invalid form data")
			}

			data := make(map[string]any, len(r.PostForm))
			for k, vals := range r.PostForm {
				if len(vals) > 0 {
					data[k] = vals[0]
				}
			}

			return NewForm(data), nil
		}
	}

	var data map[string]any

	if err := DecodeBody(w, r, &data); err != nil {
		return nil, err
	}

	return NewForm(data), nil
}

// String returns the string value for field, or "" if missing or not a string.
func (f *Form) String(field string) string {
	if s, ok := f.Data[field].(string); ok {
		return s
	}

	return ""
}

// Int returns the integer value for field from numeric or string form values, or 0.
func (f *Form) Int(field string) int {
	switch v := f.Data[field].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}

	return 0
}

// Float returns the float64 value for field from numeric or string form values, or 0.
func (f *Form) Float(field string) float64 {
	if n, ok := numericValue(f.Data[field]); ok {
		return n
	}

	if s, ok := f.Data[field].(string); ok {
		if n, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return n
		}
	}

	return 0
}

// Bool returns the boolean value for field from bool or string values ("true", "1", "on", "yes", etc.), or false.
func (f *Form) Bool(field string) bool {
	switch v := f.Data[field].(type) {
	case bool:
		return v
	case string:
		s := strings.TrimSpace(v)
		if strings.EqualFold(s, "on") || strings.EqualFold(s, "yes") {
			return true
		}
		b, err := strconv.ParseBool(s)
		return err == nil && b
	default:
		return false
	}
}

// Required adds an error for each field that is missing, nil, or blank whitespace.
func (f *Form) Required(fields ...string) {
	for _, field := range fields {
		if f.Data[field] == nil || strings.TrimSpace(fmt.Sprintf("%v", f.Data[field])) == "" {
			f.Errors.Add(field, "The field is required.")
		}
	}
}

// MatchesPattern validates that a non-empty string field matches pattern.
func (f *Form) MatchesPattern(field string, pattern *regexp.Regexp) {
	if pattern == nil || f.Data[field] == nil {
		return
	}

	value, ok := f.Data[field].(string)
	if !ok || value == "" {
		return
	}

	if !pattern.MatchString(value) {
		f.Errors.Add(field, "The field format is invalid.")
	}
}

// Min validates that a numeric field is at least min or a non-empty string has at least min runes.
func (f *Form) Min(field string, min float64) {
	raw := f.Data[field]
	if raw == nil {
		return
	}

	if n, ok := numericValue(raw); ok {
		if n < min {
			f.Errors.Add(field, fmt.Sprintf("The field must be at least %v.", min))
		}
		return
	}

	if s, ok := raw.(string); ok && s != "" {
		if float64(utf8.RuneCountInString(s)) < min {
			f.Errors.Add(field, fmt.Sprintf("The field must be at least %v characters.", min))
		}
	}
}

// Max validates that a numeric field is at most max or a non-empty string has at most max runes.
func (f *Form) Max(field string, max float64) {
	raw := f.Data[field]
	if raw == nil {
		return
	}

	if n, ok := numericValue(raw); ok {
		if n > max {
			f.Errors.Add(field, fmt.Sprintf("The field may not be greater than %v.", max))
		}
		return
	}

	if s, ok := raw.(string); ok && s != "" {
		if float64(utf8.RuneCountInString(s)) > max {
			f.Errors.Add(field, fmt.Sprintf("The field may not be greater than %v characters.", max))
		}
	}
}

// IsValid reports whether the form has no validation errors.
func (f *Form) IsValid() bool {
	return len(f.Errors) == 0
}

// ValidationError returns nil if the form is valid, or a 422 Unprocessable Entity
// StatusError containing the form's field errors.
func (f *Form) ValidationError() *StatusError {
	if f.IsValid() {
		return nil
	}

	return UnprocessableEntity("Validation failed", f.Errors)
}

func numericValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}
