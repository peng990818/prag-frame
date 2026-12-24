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

type Logger struct {
	slogger *slog.Logger
	level   *slog.LevelVar
	closer  func() error // 仅根 Logger 持有；With() 派生的子 Logger 留空 nil，防子模块误关父资源！
}

var defaultLogger atomic.Pointer[Logger]

func init() {
	defaultLogger.Store(New())
}

// Default returns the package-level default Logger.
func Default() *Logger {
	return defaultLogger.Load()
}

// SetDefault replaces the package-level default Logger atomically.
func SetDefault(l *Logger) {
	if l != nil {
		defaultLogger.Store(l)
	}
}

func NewLoggerWithConfig(cfg Config, opts ...Option) (*Logger, error) {
	l := &Logger{}
	do := defaultOptions()

	// basic fields
	format, err := validateFormat(cfg.Format)
	if err != nil {
		return nil, err
	}
	do.format = format

	level, err := ParseLevel(cfg.Level)
	if err != nil {
		return nil, err
	}
	do.level = level

	do.addSource = cfg.AddSource
	do.async = cfg.Async
	do.asyncQueueSize = cfg.AsyncQueueSize
	if do.asyncQueueSize <= 0 {
		do.asyncQueueSize = defaultAsyncQueueSize
	}
	do.asyncInterval = time.Duration(cfg.AsyncInterval) * time.Millisecond
	if do.asyncInterval < defaultRefreshInterval {
		do.asyncInterval = defaultRefreshInterval
	}
	do.serviceName = cfg.ServiceName
	do.serviceVersion = cfg.ServiceVersion
	do.env = cfg.Env

	for _, opt := range opts {
		opt(&do)
	}

	var logFile *os.File
	if do.customHandler == nil && do.writer == nil {
		out := strings.TrimSpace(cfg.Output)
		switch {
		case out == "" || strings.EqualFold(out, "stdout"):
			do.writer = os.Stdout
		case strings.EqualFold(out, "stderr"):
			do.writer = os.Stderr
		default:
			if dir := filepath.Dir(out); dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0755); err != nil {
					return nil, fmt.Errorf("log: create log dir %q: %w", dir, err)
				}
			}
			f, err := os.OpenFile(out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
			if err != nil {
				return nil, fmt.Errorf("log: open log file %q: %w", out, err)
			}
			logFile = f
			do.writer = f
		}
	}

	// 若开启异步且未替换底层 Handler，则在最终的 o.writer 外层套上 AsyncWriter
	var aw *AsyncWriter
	if do.customHandler == nil && do.async {
		aw = NewAsyncWriter(do.writer, do.asyncInterval, do.asyncQueueSize)
		do.writer = aw
	}

	handler := getContextHandler(&do)
	l.slogger = slog.New(handler)
	l.level.Set(do.level)

	// 构造幂等且严格逆序的 cleanup：先排空刷盘 aw，再关底层文件 logFile！
	var closer func() error
	if aw != nil || logFile != nil {
		closer = sync.OnceValue(func() error {
			var err error
			if aw != nil {
				err = aw.Close() // 第 1 步：先排空刷盘异步缓冲
			}
			if logFile != nil {
				if closeErr := logFile.Close(); closeErr != nil && err == nil {
					err = closeErr // 第 2 步：再关底层文件句柄
				}
			}
			return err
		})
	}

	l.closer = closer
	return l, nil
}

func getContextHandler(o *options) *contextHandler {
	if o == nil {
		return nil
	}
	var baseHandler slog.Handler
	if o.customHandler != nil {
		baseHandler = o.customHandler
	} else {
		hOpts := &slog.HandlerOptions{
			AddSource: o.addSource,
			Level:     o.level,
		}
		if o.format == FormatText {
			baseHandler = slog.NewTextHandler(o.writer, hOpts)
		} else {
			baseHandler = slog.NewJSONHandler(o.writer, hOpts)
		}
	}

	// precompile and bake in static service tags
	var staticAttrs []slog.Attr
	if len(o.serviceName) > 0 {
		staticAttrs = append(staticAttrs, slog.String("service.name", o.serviceName))
	}
	if len(o.serviceVersion) > 0 {
		staticAttrs = append(staticAttrs, slog.String("service.version", o.serviceVersion))
	}
	if len(o.env) > 0 {
		staticAttrs = append(staticAttrs, slog.String("environment", o.env))
	}
	if len(staticAttrs) > 0 {
		baseHandler.WithAttrs(staticAttrs)
	}

	finalHandler := &contextHandler{
		inner:      baseHandler,
		extractors: slices.Clone(o.extractors),
	}

	return finalHandler
}

func New(opts ...Option) *Logger {
	l := &Logger{}
	o := &options{
		writer:         os.Stdout,
		format:         FormatJSON,
		level:          slog.LevelInfo,
		addSource:      false,
		async:          false,
		asyncQueueSize: defaultAsyncQueueSize,
		asyncInterval:  defaultRefreshInterval,
	}

	for _, opt := range opts {
		opt(o)
	}

	if o.asyncQueueSize <= 0 {
		o.asyncQueueSize = defaultAsyncQueueSize
	}

	// 若开启异步且未替换底层 Handler，则在最终的 o.writer 外层套上 AsyncWriter
	var aw *AsyncWriter
	if o.customHandler == nil && o.async {
		aw = NewAsyncWriter(o.writer, o.asyncInterval, o.asyncQueueSize)
		o.writer = aw
	}

	handler := getContextHandler(o)
	l.slogger = slog.New(handler)
	l.level.Set(o.level)

	// 构造幂等且严格逆序的 cleanup：先排空刷盘 aw，再关底层文件 logFile！
	var closer func() error
	if aw != nil {
		closer = sync.OnceValue(func() error {
			var err error
			if aw != nil {
				err = aw.Close() // 第 1 步：先排空刷盘异步缓冲
			}
			return err
		})
	}
	l.closer = closer
	return l
}

func (l *Logger) SetLevel(level slog.Level) {
	if l == nil || l.level == nil {
		return
	}
	l.level.Set(level)
}

func (l *Logger) SetLevelString(level string) error {
	lv, err := ParseLevel(level)
	if err != nil {
		return err
	}
	l.SetLevel(lv)
	return nil
}

func (l *Logger) Level() slog.Level {
	if l == nil || l.level == nil {
		return slog.LevelInfo
	}
	return l.level.Level()
}

func (l *Logger) With(args ...any) *Logger {
	if l == nil || l.level == nil {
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

func (l *Logger) Slog() *slog.Logger {
	if l == nil {
		return Default().slogger
	}
	return l.slogger
}

func (l *Logger) log(ctx context.Context, skip int, level slog.Level, msg string, args ...any) {
	if l == nil {
		l = Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 1. 级别不达标时直接 0 分配短路
	if !l.slogger.Enabled(ctx, level) {
		return
	}

	// 2. 跳过 skip 层调用栈，精准抓取业务代码那一行的程序计数器 PC
	var pcs [1]uintptr
	runtime.Callers(skip, pcs[:])

	// 3. 手动组装 slog.Record 并交给最外层 Handler（触发 contextHandler + JSON/Text 输出）
	r := slog.NewRecord(time.Now(), level, msg, pcs[0])
	r.Add(args...)
	_ = l.slogger.Handler().Handle(ctx, r)
}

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

func (l *Logger) Debug(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelDebug, msg, args...)
}

func (l *Logger) Info(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelInfo, msg, args...)
}

func (l *Logger) Warn(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelWarn, msg, args...)
}

func (l *Logger) Error(ctx context.Context, msg string, args ...any) {
	l.log(ctx, 3, slog.LevelError, msg, args...)
}

func (l *Logger) Debugf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelDebug, format, args...)
}

func (l *Logger) Infof(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelInfo, format, args...)
}

func (l *Logger) Warnf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelWarn, format, args...)
}

func (l *Logger) Errorf(ctx context.Context, format string, args ...any) {
	l.logf(ctx, 3, slog.LevelError, format, args...)
}

func Debug(ctx context.Context, msg string, args ...any) {
	Default().Debug(ctx, msg, args...)
}

func Info(ctx context.Context, msg string, args ...any) {
	Default().Info(ctx, msg, args...)
}

func Warn(ctx context.Context, msg string, args ...any) {
	Default().Warn(ctx, msg, args...)
}

func Error(ctx context.Context, msg string, args ...any) {
	Default().Error(ctx, msg, args...)
}

func Debugf(ctx context.Context, format string, args ...any) {
	Default().Debugf(ctx, format, args...)
}

func Infof(ctx context.Context, format string, args ...any) {
	Default().Infof(ctx, format, args...)
}

func Warnf(ctx context.Context, format string, args ...any) {
	Default().Warnf(ctx, format, args...)
}

func Errorf(ctx context.Context, format string, args ...any) {
	Default().Errorf(ctx, format, args...)
}
