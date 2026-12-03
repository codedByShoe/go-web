package web

import (
	"encoding/json"
	"net/http"
)

// Responder writes an HTTP response for a handler return value.
type Responder interface {
	Respond(w http.ResponseWriter, r *http.Request) error
}

type responseKind uint8

const (
	responseJSON responseKind = iota
	responseRaw
	responseNoContent
	responseRedirect
)

// Response is a configurable Responder supporting JSON, text, HTML, raw bytes,
// 204 No Content, redirects, and custom headers.
type Response struct {
	Status      int
	ContentType string
	Header      http.Header
	Body        any

	rawBody     []byte
	redirectURL string
	kind        responseKind
}

// JSON returns a Response that encodes data as JSON with status.
func JSON(status int, data any) Response {
	return Response{
		Status:      status,
		ContentType: "application/json",
		Body:        data,
		kind:        responseJSON,
	}
}

// Text returns a plain-text Response with status.
func Text(status int, body string) Response {
	return Bytes(status, "text/plain; charset=utf-8", []byte(body))
}

// HTML returns an HTML Response with status.
func HTML(status int, body string) Response {
	return Bytes(status, "text/html; charset=utf-8", []byte(body))
}

// Bytes returns a raw byte-slice Response with the given status and Content-Type.
func Bytes(status int, contentType string, data []byte) Response {
	return Response{
		Status:      status,
		ContentType: contentType,
		rawBody:     data,
		kind:        responseRaw,
	}
}

// NoContent returns a 204 No Content Response.
func NoContent() Response {
	return Response{
		Status: http.StatusNoContent,
		kind:   responseNoContent,
	}
}

// Redirect returns a redirect Response to url with status (defaulting to 302 Found if 0).
func Redirect(status int, url string) Response {
	return Response{
		Status:      status,
		redirectURL: url,
		kind:        responseRedirect,
	}
}

// WithHeader returns a copy of Response with key/value set on its headers.
func (res Response) WithHeader(key, value string) Response {
	cloned := make(http.Header, len(res.Header)+1)
	for k, vals := range res.Header {
		cloned[k] = append([]string(nil), vals...)
	}

	cloned.Set(key, value)
	res.Header = cloned

	return res
}

// Respond writes the configured response to w.
func (res Response) Respond(w http.ResponseWriter, r *http.Request) error {
	for k, vals := range res.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}

	switch res.kind {
	case responseRedirect:
		status := res.Status
		if status == 0 {
			status = http.StatusFound
		}

		http.Redirect(w, r, res.redirectURL, status)
		return nil

	case responseNoContent:
		w.WriteHeader(http.StatusNoContent)
		return nil

	case responseRaw:
		status := res.Status
		if status == 0 {
			status = http.StatusOK
		}

		if res.ContentType != "" && w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", res.ContentType)
		}

		w.WriteHeader(status)
		_, err := w.Write(res.rawBody)
		return err

	default:
		payload, err := json.Marshal(res.Body)
		if err != nil {
			return err
		}

		status := res.Status
		if status == 0 {
			status = http.StatusOK
		}

		contentType := res.ContentType
		if contentType == "" {
			contentType = "application/json"
		}

		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", contentType)
		}

		w.WriteHeader(status)
		_, err = w.Write(payload)
		return err
	}
}
