package web

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"sync"
)

var currentGOOS = runtime.GOOS

// LoggerOptions configures a structured slog.Logger created by NewLogger.
type LoggerOptions struct {
	Level slog.Leveler
	JSON  bool
}

// NewLogger creates a structured *slog.Logger writing to w (defaulting to os.Stdout).
// When opts.JSON is true, logs are emitted as JSON; otherwise a colored human-readable
// development format is used.
func NewLogger(w io.Writer, opts *LoggerOptions) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}

	var level slog.Leveler = slog.LevelInfo
	if opts != nil && opts.Level != nil {
		level = opts.Level
	}

	if opts != nil && opts.JSON {
		return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
	}

	return slog.New(newPrettyHandler(w, level))
}

type prettyHandler struct {
	w     io.Writer
	mu    *sync.Mutex
	level slog.Leveler
	attrs []slog.Attr
	group string
}

func newPrettyHandler(w io.Writer, level slog.Leveler) *prettyHandler {
	return &prettyHandler{
		w:     w,
		mu:    &sync.Mutex{},
		level: level,
	}
}

func (h *prettyHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level.Level()
}

func (h *prettyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cloned := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(cloned, h.attrs)

	for _, a := range attrs {
		if h.group != "" {
			a.Key = h.group + "." + a.Key
		}
		cloned = append(cloned, a)
	}

	return &prettyHandler{
		w:     h.w,
		mu:    h.mu,
		level: h.level,
		attrs: cloned,
		group: h.group,
	}
}

func (h *prettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	group := name
	if h.group != "" {
		group = h.group + "." + name
	}

	return &prettyHandler{
		w:     h.w,
		mu:    h.mu,
		level: h.level,
		attrs: h.attrs,
		group: group,
	}
}

func (h *prettyHandler) Handle(_ context.Context, r slog.Record) error {
	var buf bytes.Buffer

	if !r.Time.IsZero() {
		buf.WriteString(r.Time.Format("15:04:05"))
		buf.WriteByte(' ')
	}

	buf.WriteString(colorLevel(r.Level))
	buf.WriteByte(' ')
	buf.WriteString(r.Message)

	for _, a := range h.attrs {
		appendAttr(&buf, "", a)
	}

	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&buf, h.group, a)
		return true
	})

	buf.WriteByte('\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.w.Write(buf.Bytes())
	return err
}

func appendAttr(buf *bytes.Buffer, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}

	key := a.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	}

	if a.Value.Kind() == slog.KindGroup {
		for _, sub := range a.Value.Group() {
			appendAttr(buf, key, sub)
		}
		return
	}

	buf.WriteByte(' ')
	buf.WriteString(Gray(key + "="))
	fmt.Fprint(buf, a.Value.Any())
}

func colorLevel(l slog.Level) string {
	switch {
	case l < slog.LevelInfo:
		return Gray("DEBUG")
	case l < slog.LevelWarn:
		return Cyan("INFO ")
	case l < slog.LevelError:
		return Yellow("WARN ")
	default:
		return Red("ERROR")
	}
}

// Red wraps text in ANSI red escape codes when color output is enabled.
func Red(text string) string {
	return colorize("\033[31m", text)
}

// Green wraps text in ANSI green escape codes when color output is enabled.
func Green(text string) string {
	return colorize("\033[32m", text)
}

// Yellow wraps text in ANSI yellow escape codes when color output is enabled.
func Yellow(text string) string {
	return colorize("\033[33m", text)
}

// Blue wraps text in ANSI blue escape codes when color output is enabled.
func Blue(text string) string {
	return colorize("\033[34m", text)
}

// Purple wraps text in ANSI purple escape codes when color output is enabled.
func Purple(text string) string {
	return colorize("\033[35m", text)
}

// Cyan wraps text in ANSI cyan escape codes when color output is enabled.
func Cyan(text string) string {
	return colorize("\033[36m", text)
}

// Gray wraps text in ANSI gray escape codes when color output is enabled.
func Gray(text string) string {
	return colorize("\033[37m", text)
}

// White wraps text in ANSI bright white escape codes when color output is enabled.
func White(text string) string {
	return colorize("\033[97m", text)
}

func colorEnabled() bool {
	return currentGOOS != "windows" && os.Getenv("NO_COLOR") == ""
}

func colorize(color, text string) string {
	if !colorEnabled() {
		return text
	}

	return color + text + "\033[0m"
}
