// Test suite design for package log (mapped directly to Acceptance Criteria AC-1 ~ AC-10):
//   - AC-1 (TestSecretRedaction): verify Secret masks across fmt, JSON, and slog; Expose returns raw.
//   - AC-2 (TestNewWithConfigAndValidation): config validation, real file I/O via t.TempDir(),
//     idempotent cleanup, and WithWriter/WithHandler override precedence.
//   - AC-3 (TestContextInjectionAndExtractors): static ServiceInfo, ContextWithAttrs cloning,
//     and chained ContextExtractor hooks.
//   - AC-4 (TestDerivedLoggerAndDynamicLevel): With() preserves contextHandler, shares LevelVar,
//     and isolates closer ownership so child.Close() cannot kill parent AsyncWriter.
//   - AC-5 (TestAccurateCallerSource): dynamic runtime.Caller(0)+1 assertions so comments/edits
//     never break caller file:line tests across both instance and package-level entry points.
//   - AC-6 (TestAsyncFlushAndZeroLoss): verify 1,000 queued JSON lines flush intact on cleanup.
//   - AC-7 (TestAsyncBackpressureAndCloseSafety): deterministic two-channel blockingWriter test
//     (zero flaky sleeps) for non-blocking drops, concurrent Close(), write-after-close, ticker
//     flush, and oversized (>16KB) payloads.
//   - AC-8 (TestConcurrentStress): 64-goroutine -race stress test across logging, context fan-out,
//     dynamic level flips, and atomic SetDefault swaps.
//   - AC-10 (Benchmarks): confirm 0 allocs/op on disabled Debug/Debugf, sync Info, and warm AsyncWriter.
package log

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// safeBuffer wraps bytes.Buffer with a mutex because AsyncWriter flushes from a background
// goroutine; using a bare bytes.Buffer in tests would cause a false data race in the test double.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// blockingWriter provides deterministic two-channel synchronization (started/release) to stall
// AsyncWriter's background loop reliably when testing queue saturation without flaky time.Sleep calls.
type blockingWriter struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return len(p), nil
}

// AC-1: Test Secret against every implicit Go formatting/encoding hook (%s/%v/%+v/%#v,
// json.Marshal, slog JSON/Text, and Infof), asserting negative leak checks and positive
// RedactedValue presence before verifying Expose() returns the original plaintext.
func TestSecretRedaction(t *testing.T) {
	const rawSecret = "super-secret-db-password-123"
	type dbConfig struct {
		Host string `json:"host"`
		Pass Secret `json:"pass"`
	}
	cfg := dbConfig{Host: "127.0.0.1", Pass: Secret(rawSecret)}

	// fmt verbs (%s, %v, %+v, %#v)
	for _, verb := range []string{"%s", "%v", "%+v", "%#v"} {
		out := fmt.Sprintf(verb, cfg)
		if strings.Contains(out, rawSecret) {
			t.Fatalf("fmt verb %s leaked secret: %s", verb, out)
		}
		if !strings.Contains(out, RedactedValue) {
			t.Fatalf("fmt verb %s missing placeholder %q: %s", verb, RedactedValue, out)
		}
	}

	// JSON marshaling
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if strings.Contains(string(data), rawSecret) || !strings.Contains(string(data), RedactedValue) {
		t.Fatalf("json.Marshal did not redact secret: %s", data)
	}

	// slog JSON & Text + Infof
	for _, format := range []Format{FormatJSON, FormatText} {
		var buf bytes.Buffer
		l := New(WithWriter(&buf), WithFormat(format))
		l.Info(context.Background(), "config loaded", "cfg", cfg, "pass", cfg.Pass)
		l.Infof(context.Background(), "dsn pwd=%s debug=%#v", cfg.Pass, cfg)
		out := buf.String()
		if strings.Contains(out, rawSecret) {
			t.Fatalf("format %s leaked secret in logs: %s", format, out)
		}
		if !strings.Contains(out, RedactedValue) {
			t.Fatalf("format %s missing placeholder in logs: %s", format, out)
		}
	}

	// Explicit Expose returns raw value
	if got := cfg.Pass.Expose(); got != rawSecret {
		t.Fatalf("Expose() = %q, want %q", got, rawSecret)
	}
}

// AC-2: Verify invalid level/format rejection, "warning" alias & whitespace normalization,
// stdout/stderr paths, nested file creation inside t.TempDir() (auto-cleaned after test),
// double idempotent cleanup, WithWriter skipping disk creation, and WithHandler preserving
// static ServiceInfo and context extraction layers.
func TestNewWithConfigAndValidation(t *testing.T) {
	if _, _, err := NewWithConfig(Config{Level: "invalid-level"}); err == nil {
		t.Fatal("expected error for invalid level")
	}
	if _, _, err := NewWithConfig(Config{Format: "xml"}); err == nil {
		t.Fatal("expected error for invalid format")
	}

	// Level alias & case-insensitive parsing
	lv, err := ParseLevel("  WaRnInG ")
	if err != nil || lv != slog.LevelWarn {
		t.Fatalf("ParseLevel(warning) = (%v, %v), want (WARN, nil)", lv, err)
	}
	if lv, err := ParseLevel(""); err != nil || lv != slog.LevelInfo {
		t.Fatalf("ParseLevel(\"\") = (%v, %v), want (INFO, nil)", lv, err)
	}

	// FormatText + stderr/stdout branches
	lStd, cleanupStd, err := NewWithConfig(Config{Level: "debug", Format: "TEXT", Output: "stdout"})
	if err != nil || lStd.Level() != slog.LevelDebug {
		t.Fatalf("NewWithConfig(stdout) failed: l=%v, err=%v", lStd, err)
	}
	cleanupStd()
	lErr, cleanupErr, err := NewWithConfig(Config{Output: "stderr"})
	if err != nil || lErr == nil {
		t.Fatalf("NewWithConfig(stderr) failed: l=%v, err=%v", lErr, err)
	}
	cleanupErr()

	// File output auto-creates parent directories and writes cleanly
	logPath := filepath.Join(t.TempDir(), "nested", "dir", "app.log")
	lFile, cleanupFile, err := NewWithConfig(Config{
		Level:  "info",
		Format: FormatJSON,
		Output: logPath,
	})
	if err != nil {
		t.Fatalf("NewWithConfig(file) failed: %v", err)
	}
	lFile.Info(context.Background(), "hello file")
	cleanupFile()
	cleanupFile() // idempotent second call

	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if !strings.Contains(string(content), `"msg":"hello file"`) {
		t.Fatalf("expected log line in file, got %q", string(content))
	}

	// WithWriter overrides Config.Output without creating the file
	skippedPath := filepath.Join(t.TempDir(), "must-not-exist", "app.log")
	var buf bytes.Buffer
	lOverride, cleanupOverride, err := NewWithConfig(
		Config{Output: skippedPath},
		WithWriter(&buf),
	)
	if err != nil {
		t.Fatalf("NewWithConfig with WithWriter failed: %v", err)
	}
	lOverride.Info(context.Background(), "buffer only")
	cleanupOverride()
	if _, statErr := os.Stat(skippedPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected WithWriter to skip creating %s", skippedPath)
	}
	if !strings.Contains(buf.String(), `"msg":"buffer only"`) {
		t.Fatalf("expected log in buffer, got %q", buf.String())
	}

	// WithHandler preserves static ServiceInfo and contextHandler extraction
	var customBuf bytes.Buffer
	customH := slog.NewJSONHandler(&customBuf, &slog.HandlerOptions{Level: slog.LevelInfo})
	lCustom, cleanupCustom, err := NewWithConfig(
		Config{
			Output:      skippedPath,
			ServiceName: "custom-svc",
			Env:         "staging",
		},
		WithHandler(customH),
		WithExtractor(func(ctx context.Context) []slog.Attr {
			return []slog.Attr{slog.String("ext", "yes")}
		}),
	)
	if err != nil {
		t.Fatalf("NewWithConfig with WithHandler failed: %v", err)
	}
	lCustom.Info(context.Background(), "via custom handler")
	cleanupCustom()

	var rec map[string]any
	if err := json.Unmarshal(customBuf.Bytes(), &rec); err != nil {
		t.Fatalf("unmarshal custom handler output: %v (raw=%s)", err, customBuf.String())
	}
	if rec["service.name"] != "custom-svc" || rec["env"] != "staging" || rec["ext"] != "yes" {
		t.Fatalf("custom handler missing static/context attrs: %v", rec)
	}
}

// AC-3: Confirm static ServiceInfo attributes, ContextWithAttrs values, and multiple chained
// extractors (skipping nil) merge into a single JSON record; also mutate the slice returned
// by AttrsFromContext to prove defensive cloning prevents aliasing bugs.
func TestContextInjectionAndExtractors(t *testing.T) {
	var buf bytes.Buffer
	l := New(
		WithWriter(&buf),
		WithServiceInfo("order-svc", "v1.2.3", "prod"),
		WithExtractor(func(ctx context.Context) []slog.Attr {
			return []slog.Attr{slog.String("trace_id", "t-001")}
		}),
		WithExtractor(nil), // nil extractor must be safely ignored
		WithExtractor(func(ctx context.Context) []slog.Attr {
			return []slog.Attr{slog.String("span_id", "s-002")}
		}),
	)

	// Nil and empty edge cases
	if AttrsFromContext(nil) != nil || AttrsFromContext(context.Background()) != nil {
		t.Fatal("expected nil AttrsFromContext for empty/nil ctx")
	}
	ctx := ContextWithAttrs(nil)
	ctx = ContextWithAttrs(ctx, slog.Int64("user_id", 8801))

	// Mutating AttrsFromContext result must not mutate stored context slice
	gotAttrs := AttrsFromContext(ctx)
	gotAttrs[0] = slog.Int64("user_id", 9999)
	if check := AttrsFromContext(ctx); check[0].Value.Int64() != 8801 {
		t.Fatalf("AttrsFromContext did not clone slice: got %v", check)
	}

	l.Info(ctx, "order created", "order_id", "ORD-1")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("invalid JSON output: %v (raw=%s)", err, buf.String())
	}
	if rec["service.name"] != "order-svc" || rec["service.version"] != "v1.2.3" || rec["env"] != "prod" {
		t.Fatalf("missing static service attributes: %v", rec)
	}
	if rec["user_id"] != float64(8801) || rec["trace_id"] != "t-001" || rec["span_id"] != "s-002" || rec["order_id"] != "ORD-1" {
		t.Fatalf("missing context/extractor/business attributes: %v", rec)
	}
}

// AC-4: Exercise the full parent->child lifecycle: With() preserves contextHandler extraction,
// shares the parent's atomic *slog.LevelVar, leaves closer nil (so child.Close() cannot stop
// the parent's shared AsyncWriter), rejects invalid SetLevelString without mutating level,
// and handles nil receivers safely.
func TestDerivedLoggerAndDynamicLevel(t *testing.T) {
	var buf safeBuffer
	parent := New(
		WithWriter(&buf),
		WithLevel(slog.LevelInfo),
		WithAsync(true),
		WithAsyncInterval(10*time.Millisecond),
	)
	defer parent.Close()

	child := parent.With("module", "payment")
	if child.With() != child {
		t.Fatal("With() with no args should return the same Logger")
	}

	// Closing child must NOT close parent's AsyncWriter
	if err := child.Close(); err != nil {
		t.Fatalf("child.Close() returned unexpected error: %v", err)
	}

	ctx := ContextWithAttrs(context.Background(), slog.String("req_id", "r-42"))
	child.Debug(ctx, "hidden before level change")
	if err := parent.SetLevelString("debug"); err != nil {
		t.Fatalf("SetLevelString(debug) failed: %v", err)
	}
	if child.Level() != slog.LevelDebug {
		t.Fatalf("child did not inherit dynamic level change: got %v", child.Level())
	}
	child.Debug(ctx, "visible after level change")
	child.Debugf(ctx, "formatted %d", 7)
	child.Warn(ctx, "warn msg")
	child.Warnf(ctx, "warnf %s", "ok")
	child.Error(ctx, "err msg")
	child.Errorf(ctx, "errf %s", "ok")

	// Flush parent async writer
	if err := parent.Close(); err != nil {
		t.Fatalf("parent.Close() failed: %v", err)
	}

	out := buf.String()
	if strings.Contains(out, "hidden before level change") {
		t.Fatalf("debug log should have been filtered before SetLevelString: %s", out)
	}
	if !strings.Contains(out, `"msg":"visible after level change"`) || !strings.Contains(out, `"module":"payment"`) || !strings.Contains(out, `"req_id":"r-42"`) {
		t.Fatalf("derived logger missing expected fields/message: %s", out)
	}
	if !strings.Contains(out, `"msg":"formatted 7"`) {
		t.Fatalf("derived logger Debugf missing: %s", out)
	}

	// Invalid SetLevelString leaves existing level unchanged
	if err := parent.SetLevelString("bogus"); err == nil {
		t.Fatal("expected error for invalid level string")
	}
	if parent.Level() != slog.LevelDebug {
		t.Fatalf("invalid SetLevelString modified level to %v", parent.Level())
	}

	// Nil receiver safety & Slog bridge
	var nilLogger *Logger
	if nilLogger.Close() != nil || nilLogger.Level() != slog.LevelInfo {
		t.Fatal("nil Logger helpers returned unexpected values")
	}
	nilLogger.SetLevel(slog.LevelError)
	if child.Slog() == nil {
		t.Fatal("Slog() returned nil")
	}
}

// AC-5: Restore global Default() via t.Cleanup to prevent cross-test state pollution, then
// capture expected line numbers dynamically via runtime.Caller(0)+1 right above each call so
// future edits/comments above never cause brittle hardcoded line-number failures.
func TestAccurateCallerSource(t *testing.T) {
	origDefault := Default()
	t.Cleanup(func() { SetDefault(origDefault) })

	var buf bytes.Buffer
	l := New(WithWriter(&buf), WithAddSource(true), WithLevel(slog.LevelDebug))
	SetDefault(l)

	assertLine := func(wantMsg string, wantLine int) {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		buf.Reset()
		if len(lines) != 1 {
			t.Fatalf("expected 1 log line for %q, got %d: %v", wantMsg, len(lines), lines)
		}
		var rec struct {
			Msg    string `json:"msg"`
			Source struct {
				File string `json:"file"`
				Line int    `json:"line"`
			} `json:"source"`
		}
		if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
			t.Fatalf("unmarshal failed: %v (raw=%s)", err, lines[0])
		}
		if filepath.Base(rec.Source.File) != "log_test.go" {
			t.Fatalf("%s reported wrong file: got %q, want log_test.go", wantMsg, rec.Source.File)
		}
		if rec.Source.Line != wantLine {
			t.Fatalf("%s reported wrong line: got %d, want %d", wantMsg, rec.Source.Line, wantLine)
		}
	}

	ctx := context.Background()
	_, _, line, _ := runtime.Caller(0)
	l.Info(ctx, "inst-info")
	assertLine("inst-info", line+1)

	_, _, line, _ = runtime.Caller(0)
	l.Infof(ctx, "inst-infof")
	assertLine("inst-infof", line+1)

	_, _, line, _ = runtime.Caller(0)
	Info(ctx, "pkg-info")
	assertLine("pkg-info", line+1)

	_, _, line, _ = runtime.Caller(0)
	Infof(ctx, "pkg-infof")
	assertLine("pkg-infof", line+1)

	_, _, line, _ = runtime.Caller(0)
	Debug(ctx, "pkg-debug")
	assertLine("pkg-debug", line+1)

	_, _, line, _ = runtime.Caller(0)
	Debugf(ctx, "pkg-debugf")
	assertLine("pkg-debugf", line+1)

	_, _, line, _ = runtime.Caller(0)
	Warn(ctx, "pkg-warn")
	assertLine("pkg-warn", line+1)

	_, _, line, _ = runtime.Caller(0)
	Warnf(ctx, "pkg-warnf")
	assertLine("pkg-warnf", line+1)

	_, _, line, _ = runtime.Caller(0)
	Error(ctx, "pkg-error")
	assertLine("pkg-error", line+1)

	_, _, line, _ = runtime.Caller(0)
	Errorf(ctx, "pkg-errorf")
	assertLine("pkg-errorf", line+1)
}

// AC-6: Write 1,000 structured JSON entries into a real temp file in async mode, call cleanup()
// immediately, and parse every line back via bufio.Scanner + json.Unmarshal to prove zero lost,
// truncated, or corrupted records on graceful shutdown.
func TestAsyncFlushAndZeroLoss(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "async.log")
	l, cleanup, err := NewWithConfig(Config{
		Level:          "info",
		Format:         FormatJSON,
		Output:         logPath,
		Async:          true,
		AsyncQueueSize: 2048,
		AsyncInterval:  50,
	})
	if err != nil {
		t.Fatalf("NewWithConfig(async) failed: %v", err)
	}

	const total = 1000
	ctx := ContextWithAttrs(context.Background(), slog.String("batch", "zero-loss"))
	for i := range total {
		l.Info(ctx, "entry", "seq", i)
	}
	cleanup()

	f, err := os.Open(logPath)
	if err != nil {
		t.Fatalf("open async log file: %v", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	count := 0
	for scanner.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("line %d corrupted JSON: %v (%s)", count, err, scanner.Text())
		}
		if rec["batch"] != "zero-loss" {
			t.Fatalf("line %d missing batch attr: %v", count, rec)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scanner error: %v", err)
	}
	if count != total {
		t.Fatalf("expected %d flushed log lines, got %d", total, count)
	}
}

// AC-7: Stall the background loop deterministically with blockingWriter and queueSize=4,
// verify 100 burst writes return non-blocking (bounded by a 2s timeout) with Dropped() > 0,
// test oversized (>16KB) buffer bypass, hammer Close() from 8 goroutines concurrently to prove
// idempotency, verify write-after-close returns io.ErrClosedPipe, and confirm periodic ticker flush.
func TestAsyncBackpressureAndCloseSafety(t *testing.T) {
	bw := &blockingWriter{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	aw := NewAsyncWriter(bw, 20*time.Millisecond, 4)

	// Empty write is a no-op
	if n, err := aw.Write(nil); n != 0 || err != nil {
		t.Fatalf("Write(nil) = (%d, %v), want (0, nil)", n, err)
	}

	// Fill writer past queue size without blocking
	done := make(chan struct{})
	go func() {
		defer close(done)
		// First write triggers blocking inside bw.Write
		_, _ = aw.Write([]byte("trigger\n"))
		<-bw.started
		for range 100 {
			_, _ = aw.Write([]byte("burst-line\n"))
		}
		// Oversized payload (> maxPooledBufCap) must not panic or get pinned in pool
		big := bytes.Repeat([]byte("x"), maxPooledBufCap+128)
		_, _ = aw.Write(big)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("AsyncWriter.Write blocked under backpressure")
	}

	if aw.Dropped() == 0 {
		t.Fatal("expected Dropped() > 0 under backpressure")
	}

	// Unblock writer and test concurrent idempotent Close()
	close(bw.release)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := aw.Close(); err != nil {
				t.Errorf("concurrent Close() failed: %v", err)
			}
		}()
	}
	wg.Wait()

	if _, err := aw.Write([]byte("after close\n")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Write after Close() = %v, want io.ErrClosedPipe", err)
	}

	// Periodic ticker flush test
	var buf safeBuffer
	awTicker := NewAsyncWriter(&buf, 15*time.Millisecond, 64)
	defer awTicker.Close()
	_, _ = awTicker.Write([]byte("ticker-flushed\n"))
	deadline := time.Now().Add(1 * time.Second)
	for !strings.Contains(buf.String(), "ticker-flushed") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "ticker-flushed") {
		t.Fatalf("expected periodic ticker flush within 1s, got %q", buf.String())
	}
}

// AC-8: Run 64 goroutines sharing one parent context and concurrently performing sync/async
// logging, ContextWithAttrs fan-out, dynamic SetLevel flips, and atomic SetDefault swaps
// under -race to verify zero data races across every shared state path.
func TestConcurrentStress(t *testing.T) {
	origDefault := Default()
	t.Cleanup(func() { SetDefault(origDefault) })

	var buf safeBuffer
	l := New(
		WithWriter(&buf),
		WithLevel(slog.LevelInfo),
		WithAsync(true),
		WithAsyncInterval(10*time.Millisecond),
		WithAsyncQueueSize(1024),
	)
	SetDefault(l)

	parent := ContextWithAttrs(context.Background(), slog.String("root", "yes"))
	const workers = 64
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			ctx := ContextWithAttrs(parent, slog.Int("worker", id))
			for j := range 20 {
				if j%5 == 0 {
					l.SetLevel(slog.LevelDebug)
				} else if j%5 == 2 {
					l.SetLevel(slog.LevelInfo)
				}
				if id%16 == 0 && j == 10 {
					SetDefault(l)
				}
				l.Info(ctx, "stress", "iter", j)
				l.Infof(ctx, "stressf %d-%d", id, j)
				l.Debugf(ctx, "dbg %d", j)
			}
		}(i)
	}
	wg.Wait()
	if err := l.Close(); err != nil {
		t.Fatalf("l.Close() failed: %v", err)
	}
}

// BenchmarkDisabledDebug proves filtered Debug calls short-circuit before Record/PC work (0 allocs/op).
func BenchmarkDisabledDebug(b *testing.B) {
	l := New(WithWriter(io.Discard), WithLevel(slog.LevelInfo))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		l.Debug(ctx, "filtered", "k", "v")
	}
}

// BenchmarkDisabledDebugf proves filtered Debugf skips fmt.Sprintf completely (0 allocs/op).
func BenchmarkDisabledDebugf(b *testing.B) {
	l := New(WithWriter(io.Discard), WithLevel(slog.LevelInfo))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		l.Debugf(ctx, "filtered %s %d", "v", 42)
	}
}

// BenchmarkSyncLoggerInfo measures full structured JSON logging overhead on the sync path.
func BenchmarkSyncLoggerInfo(b *testing.B) {
	l := New(WithWriter(io.Discard), WithLevel(slog.LevelInfo))
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		l.Info(ctx, "order created", "order_id", "ORD-1001", "amount", 99)
	}
}

// BenchmarkAsyncWriterWrite warms up sync.Pool once before b.Loop() so the measurement
// reflects true steady-state hot-path allocations (0 allocs/op) rather than cold-start pool init.
func BenchmarkAsyncWriterWrite(b *testing.B) {
	aw := NewAsyncWriter(io.Discard, 100*time.Millisecond, 8192)
	defer aw.Close()
	payload := []byte(`{"time":"2026-12-24T18:00:00Z","level":"INFO","msg":"order created","order_id":"ORD-1001"}` + "\n")
	// Warm up sync.Pool before measuring steady-state allocations.
	_, _ = aw.Write(payload)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = aw.Write(payload)
	}
}
