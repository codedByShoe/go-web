package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResponseBuildersAndRespond(t *testing.T) {
	t.Run("JSON", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		err := JSON(http.StatusCreated, map[string]string{"ok": "yes"}).Respond(rec, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusCreated {
			t.Errorf("expected status 201, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected application/json, got %q", ct)
		}
		if body := rec.Body.String(); body != `{"ok":"yes"}` {
			t.Errorf("expected JSON body, got %q", body)
		}
	})

	t.Run("JSONZeroStatusDefault", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		err := (Response{Body: map[string]int{"a": 1}}).Respond(rec, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("expected status 200, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected application/json, got %q", ct)
		}
	})

	t.Run("JSONMarshalErrorBeforeWritingHeaders", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		err := JSON(http.StatusOK, make(chan int)).Respond(rec, req)
		if err == nil {
			t.Fatal("expected marshal error, got nil")
		}
		if rec.Body.Len() != 0 {
			t.Errorf("expected empty body on marshal error, got %q", rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "" {
			t.Errorf("expected no Content-Type header written on marshal error, got %q", ct)
		}
	})

	t.Run("Text", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		if err := Text(http.StatusAccepted, "hello").Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusAccepted {
			t.Errorf("expected 202, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
			t.Errorf("unexpected Content-Type %q", ct)
		}
		if rec.Body.String() != "hello" {
			t.Errorf("expected %q, got %q", "hello", rec.Body.String())
		}
	})

	t.Run("TextZeroStatusDefault", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		if err := Text(0, "default-ok").Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("HTML", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		if err := HTML(http.StatusOK, "<h1>hi</h1>").Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("unexpected Content-Type %q", ct)
		}
		if rec.Body.String() != "<h1>hi</h1>" {
			t.Errorf("expected %q, got %q", "<h1>hi</h1>", rec.Body.String())
		}
	})

	t.Run("Bytes", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()

		if err := Bytes(http.StatusOK, "application/octet-stream", []byte{1, 2, 3}).Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("unexpected Content-Type %q", ct)
		}
		if len(rec.Body.Bytes()) != 3 {
			t.Errorf("expected 3 bytes, got %d", len(rec.Body.Bytes()))
		}
	})

	t.Run("NoContent", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/", nil)
		rec := httptest.NewRecorder()

		if err := NoContent().Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusNoContent {
			t.Errorf("expected 204, got %d", rec.Code)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("expected empty body, got %q", rec.Body.String())
		}
	})

	t.Run("RedirectExplicitAndDefault", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/old", nil)

		rec := httptest.NewRecorder()
		if err := Redirect(http.StatusMovedPermanently, "/new").Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusMovedPermanently {
			t.Errorf("expected 301, got %d", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/new" {
			t.Errorf("expected /new, got %q", loc)
		}

		recDefault := httptest.NewRecorder()
		if err := Redirect(0, "/next").Respond(recDefault, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if recDefault.Code != http.StatusFound {
			t.Errorf("expected 302, got %d", recDefault.Code)
		}
	})

	t.Run("WithHeaderChainingAndImmutability", func(t *testing.T) {
		base := JSON(http.StatusOK, map[string]string{"v": "1"}).
			WithHeader("X-First", "one")

		derived := base.
			WithHeader("X-Second", "two").
			WithHeader("Content-Type", "application/problem+json")

		if base.Header.Get("X-Second") != "" {
			t.Error("expected base Response headers to remain immutable")
		}

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		if err := derived.Respond(rec, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if rec.Header().Get("X-First") != "one" {
			t.Errorf("expected X-First=one, got %q", rec.Header().Get("X-First"))
		}
		if rec.Header().Get("X-Second") != "two" {
			t.Errorf("expected X-Second=two, got %q", rec.Header().Get("X-Second"))
		}
		if rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("expected custom Content-Type, got %q", rec.Header().Get("Content-Type"))
		}
	})
}
