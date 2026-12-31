package config

import (
    "context"
    "crypto/sha256"
    "encoding/binary"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "time"
)

const (
    defaultPollInterval = time.Second
    minPollInterval     = 10 * time.Millisecond
)

type FileOption func(source *FileSource)

func WithPollInterval(d time.Duration) FileOption {
    return func(source *FileSource) {
        if d <= 0 {
            return
        }
        if d < minPollInterval {
            d = minPollInterval
        }
        source.interval = d
    }
}

type FileSource struct {
    path     string
    interval time.Duration

    lock     sync.Mutex
    lastHash [32]byte // 记录最近一次 Load() 的指纹，无缝衔接 Watch() 防漏更新
    hasHash  bool
}

func NewFileSource(path string, opts ...FileOption) *FileSource {
    fs := &FileSource{
        path:     path,
        interval: defaultPollInterval,
    }
    for _, opt := range opts {
        if opt != nil {
            opt(fs)
        }
    }
    return fs
}

func (s *FileSource) Load() ([]*KeyValue, error) {
    if s == nil {
        return nil, fmt.Errorf("file source is nil")
    }
    kvs, hash, err := s.loadWithHash()
    if err != nil {
        return nil, err
    }
    s.lock.Lock()
    s.lastHash = hash
    s.hasHash = true
    s.lock.Unlock()
    return kvs, nil
}

func (s *FileSource) Watch() (Watcher, error) {
    s.lock.Lock()
    hash, ok := s.lastHash, s.hasHash
    s.lock.Unlock()

    if !ok {
        var err error
        _, hash, err = s.loadWithHash()
        if err != nil {
            return nil, err
        }
    }

    interval := s.interval
    if interval <= 0 {
        interval = defaultPollInterval
    }

    return &fileWatcher{
        source:   s,
        interval: interval,
        lastHash: hash,
        stop:     make(chan struct{}),
    }, nil

}

func (s *FileSource) loadWithHash() ([]*KeyValue, [32]byte, error) {
    if strings.TrimSpace(s.path) == "" {
        return nil, [32]byte{}, errors.New("config: empty file path")
    }
    // Stat 判断目标存在且区分单文件 / 目录（os.Stat 会自动跟随符号链接）
    info, err := os.Stat(s.path)
    if err != nil {
        return nil, [32]byte{}, fmt.Errorf("config: stat %q: %w", s.path, err)
    }

    var kvs []*KeyValue
    if info.IsDir() {
        kvs, err = s.loadDir(s.path)
    } else {
        format := formatFromExt(s.path)
        if len(format) == 0 {
            return nil, [32]byte{}, fmt.Errorf("config: unsupported file extension %q", filepath.Ext(s.path))
        }
        var kv *KeyValue
        kv, err = s.loadFile(s.path, format)
        if err == nil {
            kvs = []*KeyValue{kv}
        }
    }
    if err != nil {
        return nil, [32]byte{}, err
    }

    return kvs, computeHash(kvs), nil
}

func (s *FileSource) loadFile(path, format string) (*KeyValue, error) {
    data, err := os.ReadFile(path)
    if err != nil {
        return nil, fmt.Errorf("config: read file %q: %w", path, err)
    }
    return &KeyValue{
        Key:    filepath.Clean(path),
        Value:  data,
        Format: format,
    }, nil
}

func (s *FileSource) loadDir(dir string) ([]*KeyValue, error) {
    entries, err := os.ReadDir(dir)
    if err != nil {
        return nil, fmt.Errorf("config: read dir %q: %w", dir, err)
    }

    kvs := make([]*KeyValue, 0, len(entries))
    for _, entry := range entries {
        name := entry.Name()
        // 1. 跳过隐藏文件与 K8s ConfigMap 内部目录（如 .DS_Store、..data、..2026_xxx）
        if strings.HasPrefix(name, ".") {
            continue
        }

        format := formatFromExt(name)
        if len(format) == 0 {
            continue
        }
        fullPath := filepath.Join(dir, name)
        // 3. 用 os.Stat 跟随符号链接（兼容 K8s ConfigMap 挂载的 symlink），跳过子目录
        info, err := os.Stat(fullPath)
        if err != nil {
            return nil, fmt.Errorf("config: stat %q: %w", fullPath, err)
        }
        if info.IsDir() {
            continue
        }
        // 复用
        kv, err := s.loadFile(fullPath, format)
        if err != nil {
            return nil, err
        }
        kvs = append(kvs, kv)
    }
    return kvs, nil
}

func formatFromExt(path string) string {
    switch strings.ToLower(filepath.Ext(path)) {
    case ".yml", ".yaml":
        return "yaml"
    case ".json":
        return "json"
    default:
        return ""
    }
}

func computeHash(kvs []*KeyValue) [32]byte {
    h := sha256.New()
    var lenBuf [8]byte
    for _, kv := range kvs {
        binary.BigEndian.PutUint64(lenBuf[:], uint64(len(kv.Key)))
        h.Write(lenBuf[:])
        h.Write([]byte(kv.Key))

        binary.BigEndian.PutUint64(lenBuf[:], uint64(len(kv.Value)))
        h.Write(lenBuf[:])
        h.Write(kv.Value)
    }

    var sum [32]byte
    h.Sum(sum[:0])
    return sum
}

type fileWatcher struct {
    source   *FileSource
    interval time.Duration
    lastHash [32]byte
    stop     chan struct{}
    once     sync.Once
}

func (w *fileWatcher) Next() ([]*KeyValue, error) {
    select {
    case <-w.stop:
        return nil, context.Canceled
    default:
    }
    ticker := time.NewTicker(w.interval)
    defer ticker.Stop()
    for {
        select {
        case <-w.stop:
            return nil, context.Canceled
        case <-ticker.C:
            kvs, hash, err := w.source.loadWithHash()
            if err != nil {
                continue
            }
            if hash != w.lastHash {
                w.lastHash = hash
                return kvs, nil
            }
        }
    }
}

func (w *fileWatcher) Stop() error {
    w.once.Do(func() {
        close(w.stop)
    })
    return nil
}
