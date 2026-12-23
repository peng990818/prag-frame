// context field injection and custom `slog.Handler` decorators
package log

import (
	"context"
	"log/slog"
	"slices"
)

type ContextExtractor func(ctx context.Context) []slog.Attr

type contextAttrsKey struct{}

// ContextWithAttrs returns a new context with attrs appended to any existing
// log attributes in ctx without mutating the parent slice.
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

// AttrsFromContext returns a cloned slice of slog attributes stored in ctx, or nil if none exist.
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

// implements slog.Handler
type contextHandler struct {
	inner      slog.Handler
	extractors []ContextExtractor
}

func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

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

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	newH := &contextHandler{
		inner:      h.inner.WithAttrs(attrs),
		extractors: h.extractors,
	}
	return newH
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	if len(name) == 0 {
		return h
	}
	newH := &contextHandler{
		inner:      h.inner.WithGroup(name),
		extractors: h.extractors,
	}
	return newH
}
