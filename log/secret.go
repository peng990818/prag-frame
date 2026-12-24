package log

import "log/slog"

// RedactedValue is the masked placeholder emitted whenever a Secret is formatted,
// logged, or marshaled into text-based encodings such as JSON or YAML.
const RedactedValue = "***REDACTED***"

// Secret wraps sensitive string data (such as database passwords, API keys, or tokens)
// to prevent accidental plaintext leakage across logs, fmt output, and serialization.
// Call Expose explicitly when the raw value is genuinely required.
type Secret string

// LogValue implements slog.LogValuer so structured logs always emit RedactedValue.
func (s Secret) LogValue() slog.Value {
	return slog.StringValue(RedactedValue)
}

// String implements fmt.Stringer so %s, %v, and %+v always emit RedactedValue.
func (s Secret) String() string {
	return RedactedValue
}

// GoString implements fmt.GoStringer so %#v always emits RedactedValue.
func (s Secret) GoString() string {
	return RedactedValue
}

// MarshalText implements encoding.TextMarshaler so JSON, YAML, and XML encoders
// always emit RedactedValue.
func (s Secret) MarshalText() ([]byte, error) {
	return []byte(RedactedValue), nil
}

// Expose returns the underlying raw secret value.
// Use sparingly at trust boundaries (for example, when constructing a DSN).
func (s Secret) Expose() string {
	return string(s)
}
