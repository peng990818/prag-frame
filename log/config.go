package log

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
)

// Format specifies the log output encoding format.
type Format string

const (
	// FormatJSON encodes log records as JSON lines (recommended for production).
	FormatJSON Format = "json"
	// FormatText encodes log records as human-readable key=value lines (friendly for local dev).
	FormatText Format = "text"
)

// Config defines serializable logger settings loaded from YAML, JSON, or environment variables.
type Config struct {
	// Level is the minimum log level ("debug", "info", "warn", "warning", "error"). Defaults to "info".
	Level string `json:"level" yaml:"level"`
	// Format selects JSON or text encoding. Defaults to FormatJSON.
	Format Format `json:"format" yaml:"format"`
	// Output selects the destination: ""/"stdout", "stderr", or a local file path.
	Output string `json:"output" yaml:"output"`
	// AddSource includes caller file:line source locations in each log record when true.
	AddSource bool `json:"add_source" yaml:"add_source"`
	// Async enables non-blocking buffered log writing via AsyncWriter. Defaults to false.
	Async bool `json:"async" yaml:"async"`
	// AsyncQueueSize sets the bounded channel capacity when Async is true; <=0 defaults to 4096.
	AsyncQueueSize int `json:"async_queue_size" yaml:"async_queue_size"`
	// AsyncInterval sets the periodic flush interval in milliseconds when Async is true; <=0 defaults to 100ms.
	AsyncInterval int `json:"async_interval" yaml:"async_interval"`
	// ServiceName is attached as the static "service.name" attribute when non-empty.
	ServiceName string `json:"service_name" yaml:"service_name"`
	// ServiceVersion is attached as the static "service.version" attribute when non-empty.
	ServiceVersion string `json:"service_version" yaml:"service_version"`
	// Env is attached as the static "env" attribute when non-empty.
	Env string `json:"env" yaml:"env"`
}

type options struct {
	writer         io.Writer
	format         Format
	level          slog.Level
	addSource      bool
	async          bool
	asyncQueueSize int
	asyncInterval  time.Duration
	serviceName    string
	serviceVersion string
	env            string
	extractors     []ContextExtractor
	customHandler  slog.Handler
}

func defaultOptions() options {
	return options{
		format:         FormatJSON,
		level:          slog.LevelInfo,
		asyncQueueSize: defaultAsyncQueueSize,
		asyncInterval:  defaultRefreshInterval,
	}
}

// Option customizes a Logger during construction.
type Option func(o *options)

// WithWriter sets the destination io.Writer (defaults to os.Stdout).
// When passed to NewWithConfig, it overrides Config.Output without creating or opening any file.
func WithWriter(w io.Writer) Option {
	return func(o *options) {
		if w != nil {
			o.writer = w
		}
	}
}

// WithFormat sets the log encoding format (FormatJSON or FormatText).
func WithFormat(format Format) Option {
	return func(o *options) {
		if format != "" {
			o.format = format
		}
	}
}

// WithLevel sets the initial minimum log level.
func WithLevel(level slog.Level) Option {
	return func(o *options) {
		o.level = level
	}
}

// WithAddSource controls whether caller file:line source locations are included in logs.
func WithAddSource(addSource bool) Option {
	return func(o *options) {
		o.addSource = addSource
	}
}

// WithAsync enables or disables asynchronous buffered log writing.
func WithAsync(async bool) Option {
	return func(o *options) {
		o.async = async
	}
}

// WithAsyncQueueSize sets the bounded channel capacity when async mode is enabled.
func WithAsyncQueueSize(size int) Option {
	return func(o *options) {
		if size > 0 {
			o.asyncQueueSize = size
		}
	}
}

// WithAsyncInterval sets the periodic flush interval when async mode is enabled.
func WithAsyncInterval(interval time.Duration) Option {
	return func(o *options) {
		if interval > 0 {
			o.asyncInterval = interval
		}
	}
}

// WithServiceInfo attaches static service metadata attributes to every log record.
func WithServiceInfo(name, version, env string) Option {
	return func(o *options) {
		o.serviceName = name
		o.serviceVersion = version
		o.env = env
	}
}

// WithExtractor registers a context attribute extractor.
// It may be called multiple times to chain multiple extractors.
func WithExtractor(fn ContextExtractor) Option {
	return func(o *options) {
		if fn != nil {
			o.extractors = append(o.extractors, fn)
		}
	}
}

// WithHandler replaces the default JSON/Text terminal slog.Handler with a custom backend
// (such as zapslog) while retaining static service attributes and context extraction.
func WithHandler(h slog.Handler) Option {
	return func(o *options) {
		if h != nil {
			o.customHandler = h
		}
	}
}

// ParseLevel parses a level string (case-insensitive, e.g. "debug", "info", "warn", "warning", "error")
// into a slog.Level. An empty string defaults to slog.LevelInfo.
func ParseLevel(s string) (slog.Level, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return slog.LevelInfo, nil
	}
	if strings.EqualFold(trimmed, "warning") {
		return slog.LevelWarn, nil
	}

	var lv slog.Level
	if err := lv.UnmarshalText([]byte(trimmed)); err != nil {
		return slog.LevelInfo, fmt.Errorf("log: invalid level %q: %w", s, err)
	}
	return lv, nil
}

// validateFormat normalizes f to lowercase and validates that it is empty, FormatJSON, or FormatText.
func validateFormat(f Format) (Format, error) {
	normalized := Format(strings.ToLower(strings.TrimSpace(string(f))))
	switch normalized {
	case "", FormatJSON:
		return FormatJSON, nil
	case FormatText:
		return FormatText, nil
	default:
		return "", fmt.Errorf("log: invalid format %q (expected %q or %q)", f, FormatJSON, FormatText)
	}
}
