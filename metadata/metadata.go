// Package metadata provides protocol-agnostic, case-insensitive request metadata
// with isolated inbound (server) and outbound (client) context propagation.
package metadata

import (
	"context"
	"slices"
	"strings"
)

// Reader provides a read-only view of metadata stored in a context,
// preventing concurrent mutation across goroutines at compile time.
type Reader interface {
	// Get returns the first value associated with key, or "" if absent.
	Get(key string) string
	// Values returns a cloned slice of all values associated with key.
	Values(key string) []string
	// Range iterates over all key-value pairs until f returns false.
	Range(f func(key string, values []string) bool)
	// Clone returns a deep copy of the underlying Metadata.
	Clone() Metadata
}

// Metadata stores case-insensitive key-value pairs where each key may have
// multiple values, matching HTTP and gRPC header semantics.
type Metadata map[string][]string

// Add appends value(s) to the entry for key (normalized to lowercase).
// It is a no-op if m is nil or value is empty.
func (m Metadata) Add(key string, value ...string) {
	if m == nil || len(value) == 0 {
		return
	}
	k := strings.ToLower(key)
	m[k] = append(m[k], value...)
}

// Set replaces the entry for key (normalized to lowercase) with a cloned copy of value.
// It is a no-op if m is nil or value is empty.
func (m Metadata) Set(key string, value ...string) {
	if m == nil || len(value) == 0 {
		return
	}
	m[strings.ToLower(key)] = slices.Clone(value)
}

// Delete removes the entry for key (normalized to lowercase).
func (m Metadata) Delete(key string) {
	if m == nil {
		return
	}
	delete(m, strings.ToLower(key))
}

// Get returns the first value associated with key (case-insensitive), or "" if not found.
func (m Metadata) Get(key string) string {
	if len(m) == 0 {
		return ""
	}
	if v := m[strings.ToLower(key)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Values returns a cloned slice of all values associated with key (case-insensitive),
// or nil if the key does not exist.
func (m Metadata) Values(key string) []string {
	if len(m) == 0 {
		return nil
	}
	if v := m[strings.ToLower(key)]; len(v) > 0 {
		return slices.Clone(v)
	}
	return nil
}

// Range calls f sequentially for each key and cloned value slice in m.
// If f returns false, Range stops the iteration.
func (m Metadata) Range(f func(key string, values []string) bool) {
	if len(m) == 0 || f == nil {
		return
	}
	for k, v := range m {
		if !f(k, slices.Clone(v)) {
			return
		}
	}
}

// Clone returns a deep copy of m, including independent value slices.
func (m Metadata) Clone() Metadata {
	if m == nil {
		return nil
	}
	nm := make(Metadata, len(m))
	for k, v := range m {
		nm[k] = slices.Clone(v)
	}
	return nm
}

// New creates a Metadata by merging one or more maps with lowercase-normalized keys.
func New(mds ...map[string][]string) Metadata {
	total := 0
	for _, md := range mds {
		total += len(md)
	}
	m := make(Metadata, total)
	for _, md := range mds {
		for k, v := range md {
			m.Add(k, v...)
		}
	}
	return m
}

// Pairs creates a Metadata from alternating key-value string pairs.
// If an odd number of arguments is provided, the trailing key without a value is ignored.
func Pairs(kv ...string) Metadata {
	md := make(Metadata, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		md.Add(kv[i], kv[i+1])
	}
	return md
}

type (
	serverMetadataKey struct{}
	clientMetadataKey struct{}
)

// NewServerContext returns a copy of ctx carrying the inbound server metadata.
// The caller must not modify md after passing it to NewServerContext.
func NewServerContext(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, serverMetadataKey{}, md)
}

// FromServerContext returns a read-only Reader for the inbound server metadata in ctx, if present.
func FromServerContext(ctx context.Context) (Reader, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(serverMetadataKey{}).(Metadata)
	if !ok || md == nil {
		return nil, false
	}
	return md, true
}

// NewClientContext returns a copy of ctx carrying the outbound client metadata.
// The caller must not modify md after passing it to NewClientContext.
func NewClientContext(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientMetadataKey{}, md)
}

// FromClientContext returns a read-only Reader for the outbound client metadata in ctx, if present.
func FromClientContext(ctx context.Context) (Reader, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(clientMetadataKey{}).(Metadata)
	if !ok || md == nil {
		return nil, false
	}
	return md, true
}

// AppendToClientContext clones any existing outbound metadata in ctx, appends the
// given key-value pairs, and returns a new context without mutating the parent context.
func AppendToClientContext(ctx context.Context, kv ...string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	var md Metadata
	if oldMd, ok := ctx.Value(clientMetadataKey{}).(Metadata); ok && oldMd != nil {
		md = oldMd.Clone()
	} else {
		md = make(Metadata, len(kv)/2)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		md.Add(kv[i], kv[i+1])
	}
	return context.WithValue(ctx, clientMetadataKey{}, md)
}
