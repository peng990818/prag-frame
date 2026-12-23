// Package log preventing information leaks
package log

import (
    "log/slog"
)

type Secret string

const RedactedValue = "***REDACTED***"

// LogValue implements slog.LogValuer so slog never writes the raw secret to logs.
func (s Secret) LogValue() slog.Value {
    return slog.StringValue(RedactedValue)
}

// implements Stringer so slog never writes the raw secret to logs.
func (s Secret) String() string {
    return RedactedValue
}

// implements GoStringer so slog never writes the raw secret to logs.
func (s Secret) GoString() string {
    return RedactedValue
}

// implements TextMarshaler so slog never writes the raw secret to logs.
func (s Secret) MarshalText() (text []byte, err error) {
    return []byte(RedactedValue), nil
}

// expose secret
func (s Secret) Expose() string {
    return string(s)
}
