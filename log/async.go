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
	maxPooledBufCap        = 16 * 1024
	defaultCap             = 512
	defaultRefreshInterval = 100 * time.Millisecond
	defaultAsyncQueueSize  = 4096
	defaultAsyncBufSize    = 32 * 1024 // 32KB 批量刷盘缓冲区
)

var bufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 0, defaultCap)
		return &buf
	},
}

type AsyncWriter struct {
	// 1、core output pipeline
	bw       *bufio.Writer // exclusive loop goroutine
	ch       chan *[]byte  // bounded queue
	interval time.Duration // loop interval

	// 2、safety protection
	lock       sync.RWMutex
	closed     bool
	done       chan struct{}
	closeError error

	// 3、monitor metric
	dropped atomic.Uint64
}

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
			// oversize auto flush
			_, _ = a.bw.Write(*bufPtr)
			if cap(*bufPtr) <= maxPooledBufCap {
				// return memory
				*bufPtr = (*bufPtr)[:0]
				bufPool.Put(bufPtr)
			}
		case <-ticker.C:
			if a.bw.Buffered() > 0 {
				_ = a.bw.Flush()
			}
		}
	}
}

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
		if cap(*bufPtr) <= maxPooledBufCap {
			// return memory
			*bufPtr = (*bufPtr)[:0]
			bufPool.Put(bufPtr)
		}
	}
	return len(p), nil
}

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

func (a *AsyncWriter) Dropped() uint64 {
	return a.dropped.Load()
}
