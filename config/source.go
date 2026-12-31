package config

import (
    "sync"
    "context"
    "slices"
)

type KeyValue struct {
    Key    string
    Value  []byte
    Format string // yaml, yml, json and so on
}

type Source interface {
    Load() ([]*KeyValue, error)
    Watch() (Watcher, error)
}

type Watcher interface {
    Next() ([]*KeyValue, error)
    Stop() error
}

type memoryWatcher struct {
    src  *MemorySource
    ch   chan []*KeyValue
    stop chan struct{}
    once sync.Once
}

func (w *memoryWatcher) Next() ([]*KeyValue, error) {
    select {
    case <-w.stop:
        return nil, context.Canceled
    default:
    }
    select {
    case <-w.stop:
        return nil, context.Canceled
    case kvs := <-w.ch:
        return kvs, nil
    }
}

func (w *memoryWatcher) Stop() error {
    w.once.Do(func() {
        close(w.stop)
        w.src.removeWatcher(w)
    })
    return nil
}

type MemorySource struct {
    lock     sync.RWMutex
    kv       KeyValue
    watchers map[*memoryWatcher]struct{}
}

func NewMemorySource(key string, value []byte, format string) *MemorySource {
    return &MemorySource{
        kv:       KeyValue{Key: key, Value: slices.Clone(value), Format: format},
        watchers: make(map[*memoryWatcher]struct{}),
    }
}

func (s *MemorySource) snapshotLocked() []*KeyValue {
    return []*KeyValue{
        {Key: s.kv.Key, Value: slices.Clone(s.kv.Value), Format: s.kv.Format},
    }
}

func (s *MemorySource) Load() ([]*KeyValue, error) {
    s.lock.RLock()
    defer s.lock.RUnlock()
    return s.snapshotLocked(), nil
}

func (s *MemorySource) Watch() (Watcher, error) {
    w := &memoryWatcher{
        src:  s,
        ch:   make(chan []*KeyValue, 1),
        stop: make(chan struct{}),
    }

    s.lock.Lock()
    if s.watchers == nil {
        s.watchers = make(map[*memoryWatcher]struct{})
    }
    s.watchers[w] = struct{}{}
    s.lock.Unlock()
    return w, nil
}

func (s *MemorySource) Update(data []byte) {
    s.lock.Lock()
    defer s.lock.Unlock()

    s.kv = KeyValue{Key: s.kv.Key, Value: slices.Clone(data), Format: s.kv.Format}
    for w, _ := range s.watchers {
        snap := s.snapshotLocked()

        // 排空数据，防止阻塞
        select {
        case <-w.ch:
        default:
        }
        // 写入数据，通知watcher
        select {
        case w.ch <- snap:
        default:
        }
    }
}

func (s *MemorySource) removeWatcher(w *memoryWatcher) {
    s.lock.Lock()
    delete(s.watchers, w)
    s.lock.Unlock()
}
