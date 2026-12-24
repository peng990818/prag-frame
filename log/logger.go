// Package log provides a structured, context-aware logging kernel built on log/slog.
//
// It supports Secret redaction, dynamic atomic level changes, context attribute
// extraction (e.g. trace_id/span_id), accurate caller source reporting, declarative
// Config injection for Wire DI, and an optional zero-allocation AsyncWriter.
package log

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Logger wraps log/slog with context-aware attribute extraction, atomic dynamic
// level control, and optional graceful shutdown for async buffers and log files.
type Logger struct {
	slogger *slog.Logger
	level   *slog.LevelVar
	closer  func() error // Owned solely by the root Logger; derived loggers via With leave it nil.
}

var defaultLogger atomic.Pointer[Logger]

func init() {
	defaultLogger.Store(New())
}

// Default returns the package-level default Logger.
func Default() *Logger {
	return defaultLogger.Load()
}

// SetDefault atomically replaces the package-level default Logger and updates
// the standard library slog default logger. Passing nil is a no-op.
func SetDefault(l *Logger) {
	if l == nil {
		return
	}
	defaultLogger.Store(l)
	if l.slogger != nil {
		slog.SetDefault(l.slogger)
	}
}

// New creates a Logger using functional options (defaults to INFO, JSON, os.Stdout).
// If WithAsync(true) is enabled, callers should defer logger.Close() to flush pending logs.
func New(opts ...Option) *Logger {
	o := defaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.customHandler == nil && o.writer == nil {
		o.writer = os.Stdout
	}
	return buildLogger(o, nil)
}

// NewWithConfig validates cfg, constructs a Logger with optional overrides, and returns
// a Wire-compatible (logger, cleanup, error) tuple. Calling cleanup is idempotent and
// flushes any async buffer before closing any log file opened by this function.
func NewWithConfig(cfg Config, opts ...Option) (*Logger, func(), error) {
	format, err := validateFormat(cfg.Format)
	if err != nil {
		return nil, nil, err
	}
	level, err := ParseLevel(cfg.Level)
	if err != nil {
		return nil, nil, err
	}

	o := defaultOptions()
	o.format = format
	o.level = level
	o.addSource = cfg.AddSource
	o.async = cfg.Async
	if cfg.AsyncQueueSize > 0 {
		o.asyncQueueSize = cfg.AsyncQueueSize
	}
	if cfg.AsyncInterval > 0 {
		o.asyncInterval = time.Duration(cfg.AsyncInterval) * time.Millisecond
	}
	o.serviceName = cfg.ServiceName
	o.serviceVersion = cfg.ServiceVersion
	o.env = cfg.Env

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	var logFile *os.File
	if o.customHandler == nil && o.writer == nil {
		out := strings.TrimSpace(cfg.Output)
		switch {
		case out == "" || strings.EqualFold(out, "stdout"):
			o.writer = os.Stdout
		case strings.EqualFold(out, "stderr"):
			o.writer = os.Stderr
		default:
			if dir := filepath.Dir(out); dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return nil, nil, fmt.Errorf("log: create log dir %q: %w", dir, err)
				}
			}
			f, err := os.OpenFile(out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				return nil, nil, fmt.Errorf("log: open log file %q: %w", out, err)
			}
			logFile = f
			o.writer = f
		}
	}

	l := buildLogger(o, logFile)
	cleanup := func() { _ = l.Close() }
	return l, cleanup, nil
}

// buildLogger assembles the handler pipeline, shared atomic LevelVar, optional AsyncWriter,
// and idempotent reverse-order closer shared by New and NewWithConfig.
func buildLogger(o options, logFile *os.File) *Logger {
	var aw *AsyncWriter
	if o.customHandler == nil && o.async {
		aw = NewAsyncWriter(o.writer, o.asyncInterval, o.asyncQueueSize)
		o.writer = aw
	}

	lv := new(slog.LevelVar)
	lv.Set(o.level)

	handler := buildContextHandler(o, lv)

	var closer func() error
	if aw != nil || logFile != nil {
		closer = sync.OnceValue(func() error {
			var err error
			// Close AsyncWriter first so buffered records flush before closing logFile.
			if aw != nil {
				err = aw.Close()
			}
			if logFile != nil {
				if closeErr := logFile.Close(); closeErr != nil && err == nil {
					err = closeErr
				}
			}
			return err
		})
	}

	return &Logger{
		slogger: slog.New(handler),
		level:   lv,
		closer:  closer,
	}
}

// buildContextHandler constructs the three-layer handler stack:
// terminal handler -> preformatted static service attributes -> contextHandler decorator.
func buildContextHandler(o options, lv *slog.LevelVar) *contextHandler {
	var baseHandler slog.Handler
	if o.customHandler != nil {
		baseHandler = o.customHandler
	} else {
		hOpts := &slog.HandlerOptions{
			AddSource: o.addSource,
			Level:     lv,
		}
		if o.format == FormatText {
			baseHandler = slog.NewTextHandler(o.writer, hOpts)
		} else {
			baseHandler = slog.NewJSONHandler(o.writer, hOpts)
		}
	}

	var staticAttrs []slog.Attr
	if o.serviceName != "" {
		staticAttrs = append(staticAttrs, slog.String("service.name", o.serviceName))
	}
	if o.serviceVersion != "" {
		staticAttrs = append(staticAttrs, slog.String("service.version", o.serviceVersion))
	}
	if o.env != "" {
		staticAttrs = append(staticAttrs, slog.String("env", o.env))
	}
	if len(staticAttrs) > 0 {
		baseHandler = baseHandler.WithAttrs(staticAttrs)
	}

	return &contextHandler{
		inner:      baseHandler,
		extractors: slices.Clone(o.extractors),
	}
}

// Close flushes any buffered async logs and closes any log file opened by this Logger.
// It is idempotent and safe to call concurrently. Loggers derived via With do not close
// resources owned by their parent Logger.
func (l *Logger) Close() error {
	if l == nil || l.closer == nil {
		return nil
	}
	return l.closer()
}

// SetLevel atomically updates the minimum log level for l and all loggers derived via With.
func (l *Logger) SetLevel(level slog.Level) {
	if l == nil || l.level == nil {
		return
	}
	l.level.Set(level)
}

// SetLevelString parses a level string and atomically updates the minimum log level.
func (l *Logger) SetLevelString(level string) error {
	lv, err := ParseLevel(level)
	if err != nil {
		return err
	}
	l.SetLevel(lv)
	return nil
}

// Level returns the current minimum log level.
func (l *Logger) Level() slog.Level {
	if l == nil || l.level == nil {
		return slog.LevelInfo
	}
	return l.level.Level()
}

// With returns a derived Logger that attaches args to every subsequent record.
// It shares the parent's atomic LevelVar and context extraction, while leaving closer nil
// so derived loggers cannot close shared parent resources.
func (l *Logger) With(args ...any) *Logger {
	if l == nil || l.slogger == nil {
		return Default().With(args...)
	}
	if len(args) == 0 {
		return l
	}
	return &Logger{
		slogger: l.slogger.With(args...),
		level:   l.level,
	}
}

// Slog returns the underlying *slog.Logger for interoperability with third-party libraries.
func (l *Logger) Slog() *slog.Logger {
	if l == nil {
		return Default().slogger
	}
	return l.slogger
}

// log emits a structured record with caller PC captured at the given stack skip depth.
func (l *Logger) log(ctx context.Context, skip int, level slog.Level, msg string, args ...any) {
	if l == nil {
		l = Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Short-circuit before capturing caller PC or building a Record when disabled.
	if !l.slogger.Enabled(ctx, level) {
		return
	}

	var pcs [1]uintptr
	runtime.Callers(skip, pcs[:])
	r := slog.NewRecord(time.Now(), level, msg, pcs[0])
	r.Add(args...)
	_ = l.slogger.Handler().Handle(ctx, r)
}

// logf emits a printf-formatted record, checking Enabled before calling fmt.Sprintf.
func (l *Logger) logf(ctx context.Context, skip int, level slog.Level, format string, args ...any) {
	if l == nil {
		l = Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !l.slogger.Enabled(ctx, level) {
		return
	}

	var pcs [1]uintptr
	runtime.Callers(skip, pcs[:])
	r := slog.NewRecord(time.Now(), level, fmt.Sprintf(format, args...), pcs[0])
	_ = l.slogger.Handler().Handle(ctx, r)
}

// Debug logs a structured message at Debug level using attributes from ctx.
func (l *Logger) Debug(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelDebug, msg, args...)
}

// Info logs a structured message at Info level using attributes from ctx.
func (l *Logger) Info(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelInfo, msg, args...)
}

// Warn logs a structured message at Warn level using attributes from ctx.
func (l *Logger) Warn(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelWarn, msg, args...)
}

// Error logs a structured message at Error level using attributes from ctx.
func (l *Logger) Error(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelError, msg, args...)
}

// Debugf logs a printf-formatted message at Debug level using attributes from ctx.
func (l *Logger) Debugf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelDebug, format, args...)
}

// Infof logs a printf-formatted message at Info level using attributes from ctx.
func (l *Logger) Infof(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelInfo, format, args...)
}

// Warnf logs a printf-formatted message at Warn level using attributes from ctx.
func (l *Logger) Warnf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelWarn, format, args...)
}

// Errorf logs a printf-formatted message at Error level using attributes from ctx.
func (l *Logger) Errorf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelError, format, args...)
}

// Debug logs a structured message at Debug level via the default Logger.
func Debug(ctx context.Context, msg string, args ...any) {
	Default().log(ctx, 3, slog.LevelDebug, msg, args...)
}

// Info logs a structured message at Info level via the default Logger.
func Info(ctx context.Context, msg string, args ...any) {
	Default().log(ctx, 3, slog.LevelInfo, msg, args...)
}

// Warn logs a structured message at Warn level via the default Logger.
func Warn(ctx context.Context, msg string, args ...any) {
	Default().log(ctx, 3, slog.LevelWarn, msg, args...)
}

// Error logs a structured message at Error level via the default Logger.
func Error(ctx context.Context, msg string, args ...any) {
	Default().log(ctx, 3, slog.LevelError, msg, args...)
}

// Debugf logs a printf-formatted message at Debug level via the default Logger.
func Debugf(ctx context.Context, format string, args ...any) {
	Default().logf(ctx, 3, slog.LevelDebug, format, args...)
}

// Infof logs a printf-formatted message at Info level via the default Logger.
func Infof(ctx context.Context, format string, args ...any) {
	Default().logf(ctx, 3, slog.LevelInfo, format, args...)
}

// Warnf logs a printf-formatted message at Warn level via the default Logger.
func Warnf(ctx context.Context, format string, args ...any) {
	Default().logf(ctx, 3, slog.LevelWarn, format, args...)
}

// Errorf logs a printf-formatted message at Error level via the default Logger.
func Errorf(ctx context.Context, format string, args ...any) {
	Default().logf(ctx, 3, slog.LevelError, format, args...)
}
