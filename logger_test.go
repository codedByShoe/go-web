package web

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func TestColorFunctions(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	origGOOS := currentGOOS
	currentGOOS = "linux"
	t.Cleanup(func() { currentGOOS = origGOOS })

	tests := []struct {
		name     string
		expected string
		got      string
	}{
		{"Red", "\u001B[31mtext\u001B[0m", Red("text")},
		{"Green", "\u001B[32mtext\u001B[0m", Green("text")},
		{"Yellow", "\u001B[33mtext\u001B[0m", Yellow("text")},
		{"Blue", "\u001B[34mtext\u001B[0m", Blue("text")},
		{"Purple", "\u001B[35mtext\u001B[0m", Purple("text")},
		{"Cyan", "\u001B[36mtext\u001B[0m", Cyan("text")},
		{"Gray", "\u001B[37mtext\u001B[0m", Gray("text")},
		{"White", "\u001B[97mtext\u001B[0m", White("text")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.expected != tt.got {
				t.Errorf("expected %q, got %q", tt.expected, tt.got)
			}
		})
	}
}

func TestColorDisabledOnNoColorAndWindows(t *testing.T) {
	t.Run("NO_COLOR", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		origGOOS := currentGOOS
		currentGOOS = "darwin"
		t.Cleanup(func() { currentGOOS = origGOOS })

		if got := Red("plain"); got != "plain" {
			t.Errorf("expected plain text when NO_COLOR is set, got %q", got)
		}
	})

	t.Run("Windows", func(t *testing.T) {
		t.Setenv("NO_COLOR", "")
		origGOOS := currentGOOS
		currentGOOS = "windows"
		t.Cleanup(func() { currentGOOS = origGOOS })

		if got := Cyan("plain"); got != "plain" {
			t.Errorf("expected plain text on windows, got %q", got)
		}
	})
}

func TestNewLogger(t *testing.T) {
	t.Run("PrettyModeLevelsAndAttributes", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		var buf bytes.Buffer
		l := NewLogger(&buf, &LoggerOptions{Level: slog.LevelDebug})

		l.Debug("dbg", "k", "v")
		l.Info("inf")
		l.Warn("wrn")
		l.Error("err", slog.Group("req", slog.Int("code", 500)), slog.Attr{})

		out := buf.String()
		for _, want := range []string{"DEBUG dbg k=v", "INFO  inf", "WARN  wrn", "ERROR err req.code=500"} {
			if !strings.Contains(out, want) {
				t.Errorf("expected %q in pretty output %q", want, out)
			}
		}
	})

	t.Run("PrettyHandlerWithAttrsWithGroupAndZeroTime", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		var buf bytes.Buffer
		base := newPrettyHandler(&buf, slog.LevelInfo)

		if base.Enabled(context.Background(), slog.LevelDebug) {
			t.Error("expected debug disabled at Info level")
		}
		if base.WithGroup("") != base {
			t.Error("expected empty group name to return same handler")
		}

		h := base.WithGroup("api").WithGroup("v1").WithAttrs([]slog.Attr{slog.String("env", "test")})
		rec := slog.NewRecord(time.Time{}, slog.LevelInfo, "handled", 0)
		rec.AddAttrs(slog.Int("status", 200))

		if err := h.Handle(context.Background(), rec); err != nil {
			t.Fatalf("unexpected handle error: %v", err)
		}

		got := buf.String()
		if got != "INFO  handled api.v1.env=test api.v1.status=200\n" {
			t.Errorf("unexpected zero-time formatted line: %q", got)
		}
	})

	t.Run("JSONMode", func(t *testing.T) {
		var buf bytes.Buffer
		l := NewLogger(&buf, &LoggerOptions{Level: slog.LevelWarn, JSON: true})

		l.Info("ignored")
		l.Warn("disk full", "pct", 95)

		if strings.Contains(buf.String(), "ignored") {
			t.Errorf("expected info log filtered out, got %q", buf.String())
		}

		var entry map[string]any
		if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
			t.Fatalf("expected valid JSON log, got %v (%q)", err, buf.String())
		}
		if entry["msg"] != "disk full" || entry["pct"] != float64(95) {
			t.Errorf("unexpected JSON log fields: %+v", entry)
		}
	})

	t.Run("DefaultWriterAndOptions", func(t *testing.T) {
		l := NewLogger(nil, nil)
		ph, ok := l.Handler().(*prettyHandler)
		if !ok {
			t.Fatalf("expected *prettyHandler, got %T", l.Handler())
		}
		if ph.w != os.Stdout {
			t.Error("expected nil writer to default to os.Stdout")
		}
		if ph.level.Level() != slog.LevelInfo {
			t.Errorf("expected default level Info, got %v", ph.level.Level())
		}
	})
}
