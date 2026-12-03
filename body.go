package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// DefaultMaxBodyBytes is the maximum request body size accepted by DecodeBody (1 MiB).
const DefaultMaxBodyBytes = 1 << 20

// DecodeBody parses a single JSON value from r.Body into dst, returning a
// *StatusError for client-caused failures such as invalid Content-Type,
// malformed JSON, empty bodies, oversized payloads, or trailing data.
func DecodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || (mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json")) {
			return NewStatusError(http.StatusUnsupportedMediaType, "Content-Type header contains an invalid value")
		}
	}

	r.Body = http.MaxBytesReader(w, r.Body, DefaultMaxBodyBytes)
	dec := json.NewDecoder(r.Body)

	if err := dec.Decode(dst); err != nil {
		var syntaxError *json.SyntaxError
		var unmarshalTypeError *json.UnmarshalTypeError

		switch {
		case errors.As(err, &syntaxError):
			return BadRequest(fmt.Sprintf("Request body contains badly-formed JSON (at position %d)", syntaxError.Offset))

		case errors.Is(err, io.ErrUnexpectedEOF):
			return BadRequest("Request body contains badly-formed JSON")

		case errors.As(err, &unmarshalTypeError):
			if unmarshalTypeError.Field != "" {
				return BadRequest(fmt.Sprintf(
					"Request body contains an invalid value for the %q field (at position %d)",
					unmarshalTypeError.Field,
					unmarshalTypeError.Offset,
				))
			}

			return BadRequest(fmt.Sprintf(
				"Request body contains an invalid value (at position %d)",
				unmarshalTypeError.Offset,
			))

		case errors.Is(err, io.EOF):
			return BadRequest("Request body must not be empty")

		case errors.As(err, new(*http.MaxBytesError)):
			return NewStatusError(http.StatusRequestEntityTooLarge, "Request body must not be larger than 1MB")

		default:
			return err
		}
	}

	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return BadRequest("Request body must only contain a single JSON object")
	}

	return nil
}
