package config

import (
    "bytes"
    "encoding/json"
    "os"
    "slices"
    "strings"
)

func ExpandEnv(raw []byte) []byte {
    return expandEnv(raw, os.LookupEnv)
}

func expandEnv(raw []byte, lookup func(string) (string, bool)) []byte {
    if len(raw) == 0 || lookup == nil {
        return nil
    }
    if bytes.IndexByte(raw, '$') == -1 {
        return raw
    }
    out := make([]byte, 0, len(raw))
    for i := 0; i < len(raw); {
        if raw[i] != '$' {
            out = append(out, raw[i])
            i++
            continue
        }
        // 1. 转义 "$$" -> 单个字面量 '$'
        if i+1 < len(raw) && raw[i+1] == '$' {
            out = append(out, '$')
            i += 2
            continue
        }
        // 2. 匹配 "${...}"
        if i+1 < len(raw) && raw[i+1] == '{' {
            if end := findClosingBrace(raw[i+2:]); end != -1 {
                expr := string(raw[i+2 : i+2+end])
                out = append(out, resolvePlaceholders(expr, lookup)...)
                i += 2 + end + 1
                continue
            }
        }
        out = append(out, raw[i])
        i++
    }
    return out
}

func findClosingBrace(b []byte) int {
    for i, c := range b {
        if c == '}' {
            return i
        }
        if c == '\n' || c == '\r' {
            return -1
        }
    }
    return -1
}

func resolvePlaceholders(expr string, lookup func(string) (string, bool)) string {
    key, def, hasDef := strings.Cut(expr, ":")
    if key == "" {
        // 如 "${}"，不是合法变量名，原样保留
        return "${" + expr + "}"
    }

    val, ok := lookup(key)
    if !hasDef {
        if ok {
            return val
        }
        return ""
    }

    //
    if strings.HasPrefix(def, "-") {
        if ok && val != "" {
            return val
        }
        return def[1:]
    }

    if ok {
        return val
    }

    return def
}

type EnvSource struct {
    prefix    string
    delimiter string
}

func NewEnvSource(prefix string) *EnvSource {
    return &EnvSource{
        prefix:    prefix,
        delimiter: "__",
    }
}

func (s *EnvSource) Load() ([]*KeyValue, error) {
    env := os.Environ()
    slices.Sort(env)

    root := make(map[string]any)
    for _, entry := range env {
        k, v, ok := strings.Cut(entry, "=")
        if !ok {
            continue
        }
        if s.prefix != "" {
            if !strings.HasPrefix(k, s.prefix) {
                continue
            }
            k = strings.TrimPrefix(k, s.prefix)
        }
        if len(k) == 0 {
            continue
        }
        parts := strings.Split(strings.ToLower(k), s.delimiter)
        setNested(root, parts, v)
    }
    if len(root) == 0 {
        return nil, nil
    }
    data, err := json.Marshal(root)
    if err != nil {
        return nil, err
    }
    return []*KeyValue{
        {
            Key:    "env:" + s.prefix,
            Value:  data,
            Format: "json",
        },
    }, nil
}

// Watch returns (nil, nil) because process environment variables are static after startup.
func (s *EnvSource) Watch() (Watcher, error) {
    return nil, nil
}

func setNested(root map[string]any, parts []string, value string) {
    cur := root
    for i, part := range parts {
        if len(part) == 0 {
            continue
        }
        if i == len(parts)-1 {
            cur[part] = value
            continue
        }
        next, ok := cur[part].(map[string]any)
        if !ok {
            next = make(map[string]any)
            cur[part] = next
        }
        cur = next
    }
}
