// Test suite design for package transport (pure-contract package):
// Because transport defines only protocol-agnostic interfaces and context helpers (zero
// HTTP/gRPC implementation dependencies), we use minimal in-memory mocks (mockHeader,
// mockTransporter, mockServer) to verify interface satisfaction, Kind formatting,
// inbound/outbound context isolation, nil safety, and optional Endpointer discovery.
package transport

import (
	"context"
	"net/url"
	"slices"
	"testing"
)

// mockHeader is a minimal in-memory Header implementation used solely for contract tests.
type mockHeader map[string][]string

func (h mockHeader) Get(key string) string {
	if v := h[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (h mockHeader) Set(key, value string) {
	h[key] = []string{value}
}

func (h mockHeader) Add(key, value string) {
	h[key] = append(h[key], value)
}

func (h mockHeader) Keys() []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	return keys
}

func (h mockHeader) Values(key string) []string {
	return slices.Clone(h[key])
}

// mockTransporter simulates a concrete HTTP or gRPC request carrier without importing net/http or grpc.
type mockTransporter struct {
	kind      Kind
	endpoint  string
	operation string
	reqHeader Header
	rspHeader Header
}

func (t *mockTransporter) Kind() Kind             { return t.kind }
func (t *mockTransporter) Endpoint() string       { return t.endpoint }
func (t *mockTransporter) Operation() string      { return t.operation }
func (t *mockTransporter) RequestHeader() Header  { return t.reqHeader }
func (t *mockTransporter) ResponseHeader() Header { return t.rspHeader }

// mockServer implements both Server and the optional Endpointer interface to validate ISP separation.
type mockServer struct {
	endpoint string
}

func (s *mockServer) Start(context.Context) error { return nil }
func (s *mockServer) Stop(context.Context) error  { return nil }
func (s *mockServer) Endpoint() (*url.URL, error) { return url.Parse(s.endpoint) }

// TestKindString table-tests string representations of all defined protocol/workload kinds.
func TestKindString(t *testing.T) {
	tests := []struct {
		kind Kind
		want string
	}{
		{KindTCP, "tcp"},
		{KindUDP, "udp"},
		{KindHTTP, "http"},
		{KindGRPC, "grpc"},
		{KindOps, "ops"},
	}

	for _, tc := range tests {
		if got := tc.kind.String(); got != tc.want {
			t.Fatalf("Kind.String() = %q, want %q", got, tc.want)
		}
	}
}

// TestTransportContextIsolation verifies server/client Transporter keys never collide,
// headers are readable/writable through the interface, nil contexts or nil Transporters
// yield (nil, false), and optional Endpointer type assertion works cleanly.
func TestTransportContextIsolation(t *testing.T) {
	srvTr := &mockTransporter{
		kind:      KindHTTP,
		endpoint:  "http://127.0.0.1:8000",
		operation: "POST /api/v1/users",
		reqHeader: mockHeader{"X-Request-Id": {"req-1"}},
		rspHeader: mockHeader{},
	}
	cliTr := &mockTransporter{
		kind:      KindGRPC,
		endpoint:  "grpc://127.0.0.1:9000",
		operation: "/user.v1.UserService/GetUser",
		reqHeader: mockHeader{"x-trace-id": {"trace-1"}},
		rspHeader: mockHeader{},
	}

	ctx := NewServerContext(nil, srvTr)
	ctx = NewClientContext(ctx, cliTr)

	gotSrv, ok := FromServerContext(ctx)
	if !ok || gotSrv.Kind() != KindHTTP || gotSrv.Operation() != "POST /api/v1/users" {
		t.Fatalf("unexpected server transporter: ok=%v, tr=%v", ok, gotSrv)
	}
	gotSrv.ResponseHeader().Set("X-Trace-Id", "trace-1")
	if gotSrv.ResponseHeader().Get("X-Trace-Id") != "trace-1" {
		t.Fatal("failed writing response header via Transporter")
	}

	gotCli, ok := FromClientContext(ctx)
	if !ok || gotCli.Kind() != KindGRPC || gotCli.Endpoint() != "grpc://127.0.0.1:9000" {
		t.Fatalf("unexpected client transporter: ok=%v, tr=%v", ok, gotCli)
	}
	if gotCli.RequestHeader().Get("x-trace-id") != "trace-1" {
		t.Fatal("failed reading client request header")
	}

	// Nil context and nil Transporter safety
	if tr, ok := FromServerContext(nil); ok || tr != nil {
		t.Fatalf("FromServerContext(nil) = (%v, %v), want (nil, false)", tr, ok)
	}
	if tr, ok := FromClientContext(nil); ok || tr != nil {
		t.Fatalf("FromClientContext(nil) = (%v, %v), want (nil, false)", tr, ok)
	}
	if tr, ok := FromServerContext(NewServerContext(context.Background(), nil)); ok || tr != nil {
		t.Fatalf("nil Transporter should return (nil, false), got (%v, %v)", tr, ok)
	}

	// Interface satisfaction checks
	var s Server = &mockServer{endpoint: "http://127.0.0.1:8000"}
	if ep, ok := s.(Endpointer); !ok {
		t.Fatal("mockServer should satisfy Endpointer")
	} else if u, err := ep.Endpoint(); err != nil || u.Host != "127.0.0.1:8000" {
		t.Fatalf("unexpected endpoint: %v, err=%v", u, err)
	}
}

// BenchmarkTransportContextRoundTrip measures the per-request cost of injecting and
// retrieving a Transporter from context.
func BenchmarkTransportContextRoundTrip(b *testing.B) {
	tr := &mockTransporter{kind: KindHTTP, operation: "GET /ping"}
	base := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		ctx := NewServerContext(base, tr)
		got, _ := FromServerContext(ctx)
		_ = got.Operation()
	}
}
