package config

import (
    "time"
    "sync"
    "fmt"
    "os"
)

const defaultPollInterval = time.Second

type FileOption func(source *FileSource)

func WithPollInterval(d time.Duration) FileOption {
    return func(source *FileSource) {
        if d < defaultPollInterval {
            d = defaultPollInterval
        }
        source.interval = d
    }
}

type FileSource struct {
    path     string
    interval time.Duration

    lock     sync.RWMutex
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
    s.lock.RLock()
    defer s.lock.RUnlock()
    // 1、先判断是否是文件夹
    // 不是，则读取文件
    // 格式话文件格式
    // 判断是否支持
    // 判断是否hash
}

func (s *FileSource) Watch() (Watcher, error) {

}
