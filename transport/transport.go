// Package transport defines the core protocol-agnostic server, endpoint,
// header, and transporter abstractions shared across HTTP, gRPC, and Ops engines.
package transport

import (
	"context"
	"net/url"
)

// Kind identifies a transport protocol or workload type.
type Kind string

const (
	// KindTCP represents a raw TCP transport.
	KindTCP Kind = "tcp"
	// KindUDP represents a raw UDP transport.
	KindUDP Kind = "udp"
	// KindHTTP represents a business HTTP/REST transport.
	KindHTTP Kind = "http"
	// KindGRPC represents a business gRPC transport.
	KindGRPC Kind = "grpc"
	// KindOps represents an internal operations HTTP server (health, metrics, pprof).
	KindOps Kind = "ops"
)

// String returns the string representation of k.
func (k Kind) String() string {
	return string(k)
}

// Server defines the lifecycle contract for any managed transport or background workload.
type Server interface {
	// Start begins serving and blocks until ctx is canceled or a fatal error occurs.
	Start(ctx context.Context) error
	// Stop gracefully shuts down the server within the deadline of ctx.
	Stop(ctx context.Context) error
}

// Endpointer is an optional interface implemented by servers that expose a
// routable network endpoint for service registry registration.
type Endpointer interface {
	// Endpoint returns the advertised service URL.
	Endpoint() (*url.URL, error)
}

// Header provides protocol-agnostic access to request or response headers.
type Header interface {
	// Get returns the first value associated with key, or "" if absent.
	Get(key string) string
	// Set replaces any existing values for key with value.
	Set(key, value string)
	// Add appends value to any existing values for key.
	Add(key, value string)
	// Keys returns all header keys present.
	Keys() []string
	// Values returns all values associated with key.
	Values(key string) []string
}

// Transporter carries per-request transport metadata across protocol boundaries
// so middleware can inspect operations and headers uniformly.
type Transporter interface {
	// Kind returns the transport protocol kind.
	Kind() Kind
	// Endpoint returns the local or target endpoint address.
	Endpoint() string
	// Operation returns the normalized route template or RPC full method name.
	Operation() string
	// RequestHeader returns the inbound or outbound request headers.
	RequestHeader() Header
	// ResponseHeader returns the response headers to be sent back to the caller.
	ResponseHeader() Header
}

type (
	serverTransportKey struct{}
	clientTransportKey struct{}
)

// NewServerContext returns a copy of ctx carrying the inbound server Transporter.
func NewServerContext(ctx context.Context, tr Transporter) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, serverTransportKey{}, tr)
}

// FromServerContext extracts the inbound server Transporter from ctx, if present.
func FromServerContext(ctx context.Context) (Transporter, bool) {
	if ctx == nil {
		return nil, false
	}
	tr, ok := ctx.Value(serverTransportKey{}).(Transporter)
	return tr, ok
}

// NewClientContext returns a copy of ctx carrying the outbound client Transporter.
func NewClientContext(ctx context.Context, tr Transporter) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientTransportKey{}, tr)
}

// FromClientContext extracts the outbound client Transporter from ctx, if present.
func FromClientContext(ctx context.Context) (Transporter, bool) {
	if ctx == nil {
		return nil, false
	}
	tr, ok := ctx.Value(clientTransportKey{}).(Transporter)
	return tr, ok
}
