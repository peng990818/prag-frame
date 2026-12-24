package log

import (
	"bufio"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxPooledBufCap caps recycled buffer capacity to prevent occasional oversized
	// log payloads from permanently pinning large byte slices in bufPool.
	maxPooledBufCap        = 16 * 1024
	defaultCap             = 512
	defaultRefreshInterval = 100 * time.Millisecond
	defaultAsyncQueueSize  = 4096
	defaultAsyncBufSize    = 32 * 1024
)

var bufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 0, defaultCap)
		return &buf
	},
}

// recycleBuf returns bufPtr to bufPool when its capacity stays within maxPooledBufCap.
func recycleBuf(bufPtr *[]byte) {
	if cap(*bufPtr) <= maxPooledBufCap {
		*bufPtr = (*bufPtr)[:0]
		bufPool.Put(bufPtr)
	}
}

// AsyncWriter wraps an io.Writer with a bounded non-blocking queue and a single
// background goroutine that batches writes via a 32KB bufio.Writer.
//
// Buffers are recycled through a sync.Pool to achieve zero steady-state allocations.
// Call Close during graceful shutdown to drain queued entries and flush buffered data.
type AsyncWriter struct {
	// Core output pipeline (bw is owned exclusively by the background loop goroutine).
	bw       *bufio.Writer
	ch       chan *[]byte
	interval time.Duration

	// Shutdown synchronization: RLock guards Write sends while Lock guards closing ch,
	// preventing "send on closed channel" panics. closeError is written before closing done
	// and read only after <-done, ensuring a race-free happens-before edge.
	lock       sync.RWMutex
	closed     bool
	done       chan struct{}
	closeError error

	// Backpressure metric counting entries dropped when ch is full.
	dropped atomic.Uint64
}

// NewAsyncWriter creates an AsyncWriter wrapping w and starts its background flush loop.
// If w is nil, it defaults to os.Stdout. Non-positive interval or queueSize values fall
// back to 100ms and 4096 respectively.
func NewAsyncWriter(w io.Writer, interval time.Duration, queueSize int) *AsyncWriter {
	if w == nil {
		w = os.Stdout
	}
	if queueSize <= 0 {
		queueSize = defaultAsyncQueueSize
	}
	if interval <= 0 {
		interval = defaultRefreshInterval
	}
	a := &AsyncWriter{
		bw:       bufio.NewWriterSize(w, defaultAsyncBufSize),
		ch:       make(chan *[]byte, queueSize),
		done:     make(chan struct{}),
		interval: interval,
	}
	go a.loop()
	return a
}

// loop drains queued log buffers into bw and flushes periodically or on shutdown.
func (a *AsyncWriter) loop() {
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()
	for {
		select {
		case bufPtr, ok := <-a.ch:
			if !ok {
				a.closeError = a.bw.Flush()
				close(a.done)
				return
			}
			_, _ = a.bw.Write(*bufPtr)
			recycleBuf(bufPtr)
		case <-ticker.C:
			if a.bw.Buffered() > 0 {
				_ = a.bw.Flush()
			}
		}
	}
}

// Write copies p into a pooled buffer and enqueues it without blocking callers.
// When the queue is full, the entry is dropped and counted via Dropped.
// It returns io.ErrClosedPipe if called after Close.
func (a *AsyncWriter) Write(p []byte) (n int, err error) {
	if len(p) == 0 {
		return 0, nil
	}
	a.lock.RLock()
	defer a.lock.RUnlock()
	if a.closed {
		return 0, io.ErrClosedPipe
	}

	bufPtr := bufPool.Get().(*[]byte)
	*bufPtr = append((*bufPtr)[:0], p...)
	select {
	case a.ch <- bufPtr:
	default:
		a.dropped.Add(1)
		recycleBuf(bufPtr)
	}
	return len(p), nil
}

// Close closes the queue, waits for the background loop to drain all pending entries
// and flush bw, and returns any flush error. It is safe to call multiple times or concurrently.
func (a *AsyncWriter) Close() error {
	a.lock.Lock()
	if !a.closed {
		a.closed = true
		close(a.ch)
	}
	a.lock.Unlock()
	<-a.done
	return a.closeError
}

// Dropped returns the cumulative number of log writes dropped due to a full queue.
func (a *AsyncWriter) Dropped() uint64 {
	return a.dropped.Load()
}
