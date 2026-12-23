// context field injection and custom `slog.Handler` decorators
package log

import (
    "log/slog"
    "context"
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

type contextHandler struct {
    inner      slog.Handler
    extractors []ContextExtractor
}
