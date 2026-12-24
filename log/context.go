package log

import (
	"context"
	"log/slog"
	"slices"
)

// ContextExtractor extracts structured log attributes dynamically from a context.
// It enables decoupling the core log package from external tracing or metadata libraries
// (such as OpenTelemetry trace_id/span_id extraction).
type ContextExtractor func(ctx context.Context) []slog.Attr

type contextAttrsKey struct{}

// ContextWithAttrs returns a derived context with attrs appended to any existing
// log attributes in ctx. It allocates a fresh backing slice via slices.Concat so
// concurrent goroutines sharing the parent context never race or overwrite each other.
func ContextWithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(attrs) == 0 {
		return ctx
	}
	oldAttrs, _ := ctx.Value(contextAttrsKey{}).([]slog.Attr)
	newAttrs := slices.Concat(oldAttrs, attrs)
	return context.WithValue(ctx, contextAttrsKey{}, newAttrs)
}

// AttrsFromContext returns a cloned slice of the log attributes stored in ctx,
// or nil if no attributes are attached.
func AttrsFromContext(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	attrs, ok := ctx.Value(contextAttrsKey{}).([]slog.Attr)
	if !ok || len(attrs) == 0 {
		return nil
	}
	return slices.Clone(attrs)
}

// contextHandler decorates a terminal slog.Handler to automatically attach
// context-scoped attributes and dynamic ContextExtractor attributes to every record.
type contextHandler struct {
	inner      slog.Handler
	extractors []ContextExtractor
}

// Enabled reports whether the underlying handler handles records at the given level.
func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

// Handle attaches attributes stored in ctx and returned by registered extractors,
// then forwards the record to the underlying handler.
//
// It reads context attributes directly without cloning the slice (read-only usage)
// and calls r.Clone() lazily only when extra attributes must be added.
// Record.Clone clips r.back so concurrent handlers cannot mutate a shared backing array.
func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		ctx = context.Background()
	}

	ctxAttrs, _ := ctx.Value(contextAttrsKey{}).([]slog.Attr)
	cloned := false
	if len(ctxAttrs) > 0 {
		r = r.Clone()
		cloned = true
		r.AddAttrs(ctxAttrs...)
	}

	for _, extractor := range h.extractors {
		if extractor == nil {
			continue
		}
		if extra := extractor(ctx); len(extra) > 0 {
			if !cloned {
				r = r.Clone()
				cloned = true
			}
			r.AddAttrs(extra...)
		}
	}

	return h.inner.Handle(ctx, r)
}

// WithAttrs returns a new contextHandler wrapping the inner handler with attrs,
// preserving context extraction on derived loggers.
func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &contextHandler{
		inner:      h.inner.WithAttrs(attrs),
		extractors: h.extractors,
	}
}

// WithGroup returns a new contextHandler wrapping the inner handler with the group name,
// preserving context extraction on derived loggers.
func (h *contextHandler) WithGroup(name string) slog.Handler {
	if len(name) == 0 {
		return h
	}
	return &contextHandler{
		inner:      h.inner.WithGroup(name),
		extractors: h.extractors,
	}
}
