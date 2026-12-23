package log

import (
    "io"
    "log/slog"
)

type Format string

type serviceInfo struct {
    name    string
    version string
    env     string
}

type options struct {
    format      Format
    w           io.Writer
    level       slog.Level
    isAddSource bool
    si          serviceInfo
    fn          ContextExtractor
}

type logger struct {
    slogger *slog.Logger
    level   *slog.LevelVar
    o       *options
}

const (
    FormatJSON Format = "json"
    FormatText Format = "text"
)
