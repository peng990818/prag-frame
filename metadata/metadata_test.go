// Test suite design for package metadata (5 core verification dimensions):
//  1. Case-insensitive merging & odd-argument bounds safety in New and Pairs.
//  2. Defensive slice cloning (destructive mutation tests against aliasing bugs).
//  3. Range early-exit semantics, callback slice isolation, and Go 1.23+ iter.Seq2 compatibility.
//  4. Strict inbound/outbound context isolation and typed-nil Reader prevention.
//  5. 64-goroutine fan-out stress testing Copy-on-Write safety under -race.
package metadata

import (
	"context"
	"slices"
	"sync"
	"testing"
)

// TestNewAndPairs verifies lowercase key normalization, multi-map merging without silently
// dropping colliding keys of different casing, and safe truncation of odd-length Pairs input.
// Note: merged slice order accepts both ["a","b"] and ["b","a"] because Go map iteration
// order is intentionally randomized.
func TestNewAndPairs(t *testing.T) {
	t.Run("New merges maps and normalizes case", func(t *testing.T) {
		m1 := map[string][]string{"X-Tag": {"a"}, "X-Uid": {"1001"}}
		m2 := map[string][]string{"x-tag": {"b"}, "X-Env": {"gray"}}
		md := New(m1, m2)

		if got := md.Values("X-TAG"); !slices.Equal(got, []string{"a", "b"}) && !slices.Equal(got, []string{"b", "a"}) {
			t.Fatalf("unexpected merged values: %v", got)
		}
		if got := md.Get("x-uid"); got != "1001" {
			t.Fatalf("Get(x-uid) = %q, want %q", got, "1001")
		}
		if got := md.Get("x-env"); got != "gray" {
			t.Fatalf("Get(x-env) = %q, want %q", got, "gray")
		}
	})

	t.Run("New with no args", func(t *testing.T) {
		md := New()
		if md == nil || len(md) != 0 {
			t.Fatalf("expected non-nil empty Metadata, got %v", md)
		}
		md.Set("X-Key", "val")
		if md.Get("x-key") != "val" {
			t.Fatalf("expected mutable empty Metadata from New()")
		}
	})

	t.Run("Pairs handles multi-value and odd args", func(t *testing.T) {
		md := Pairs("X-Tag", "vip", "x-tag", "gray", "X-Single", "v1", "OrphanKey")
		if got := md.Values("X-TAG"); !slices.Equal(got, []string{"vip", "gray"}) {
			t.Fatalf("Values(X-TAG) = %v, want [vip gray]", got)
		}
		if got := md.Get("x-single"); got != "v1" {
			t.Fatalf("Get(x-single) = %q, want %q", got, "v1")
		}
		if got := md.Get("orphankey"); got != "" {
			t.Fatalf("odd trailing key should be ignored, got %q", got)
		}
	})
}

// TestMetadataCRUDAndImmutability deliberately mutates caller-owned slices before and after
// Set, Values, and Clone to prove internal backing arrays are never aliased. It also verifies
// empty Add/Set calls are no-ops and all methods are safe on a nil Metadata receiver.
func TestMetadataCRUDAndImmutability(t *testing.T) {
	md := New()
	md.Add("X-Trace-Id", "t1")
	md.Add("x-trace-id", "t2", "t3")
	md.Add("X-Empty") // no-op

	if md.Get("X-TRACE-ID") != "t1" {
		t.Fatalf("Get(X-TRACE-ID) = %q, want t1", md.Get("X-TRACE-ID"))
	}
	if _, ok := md["x-empty"]; ok {
		t.Fatal("Add with no values must not insert empty key")
	}

	// Mutating slice returned by Values must not affect md
	vals := md.Values("x-trace-id")
	vals[0] = "tampered"
	if md.Get("x-trace-id") != "t1" {
		t.Fatal("mutating Values() slice affected underlying Metadata")
	}

	// Set replaces existing values and clones input slice
	input := []string{"new1", "new2"}
	md.Set("X-Trace-Id", input...)
	input[0] = "mutated-input"
	if got := md.Values("x-trace-id"); !slices.Equal(got, []string{"new1", "new2"}) {
		t.Fatalf("Set did not clone input slice, got %v", got)
	}
	md.Set("X-Trace-Id") // empty no-op should preserve existing
	if got := md.Get("x-trace-id"); got != "new1" {
		t.Fatalf("empty Set should be no-op, got %q", got)
	}

	// Clone deep-copies slices
	cloned := md.Clone()
	cloned.Set("x-trace-id", "cloned-only")
	if md.Get("x-trace-id") != "new1" {
		t.Fatal("modifying Clone() mutated original Metadata")
	}

	// Delete
	md.Delete("X-TRACE-ID")
	if md.Get("x-trace-id") != "" || md.Values("x-trace-id") != nil {
		t.Fatal("Delete failed to remove key")
	}

	// Nil Metadata safety
	var nilMD Metadata
	nilMD.Add("k", "v")
	nilMD.Set("k", "v")
	nilMD.Delete("k")
	if nilMD.Get("k") != "" || nilMD.Values("k") != nil || nilMD.Clone() != nil {
		t.Fatal("nil Metadata methods returned unexpected values")
	}
}

// TestRange verifies closure-based early exit (returning false behaves like break),
// mutation isolation of value slices passed to the callback, native Go 1.23+ range-over-func
// compatibility (for range md.Range), and nil receiver/callback safety.
func TestRange(t *testing.T) {
	md := Pairs("k1", "v1", "k2", "v2", "k3", "v3")

	visited := 0
	var found string
	md.Range(func(k string, v []string) bool {
		visited++
		v[0] = "tampered"
		if k == "k2" {
			found = k
			return false
		}
		return true
	})

	if visited == 0 || visited > 3 {
		t.Fatalf("unexpected visit count: %d", visited)
	}
	if found != "k2" {
		t.Fatalf("expected to capture k2, got %q", found)
	}
	if md.Get("k1") != "v1" || md.Get("k2") != "v2" {
		t.Fatal("mutating slice inside Range mutated underlying Metadata")
	}

	// Go 1.23+ range-over-func compatibility
	count := 0
	for range md.Range {
		count++
		if count == 2 {
			break
		}
	}
	if count != 2 {
		t.Fatalf("range-over-func early break failed, count=%d", count)
	}

	// Nil safety
	var nilMD Metadata
	nilMD.Range(func(string, []string) bool {
		t.Fatal("callback should not be called on nil Metadata")
		return true
	})
	md.Range(nil)
}

// TestContextIsolationAndNilSafety ensures inbound server headers (e.g. Authorization)
// never leak into outbound client contexts, and checks both ok == false and r == nil so
// a typed-nil Metadata can never escape as a non-nil Reader interface.
func TestContextIsolationAndNilSafety(t *testing.T) {
	// Server and Client contexts must be strictly isolated
	sMD := Pairs("authorization", "Bearer secret", "x-tenant", "acme")
	cMD := Pairs("x-tenant", "acme-out")

	ctx := NewServerContext(nil, sMD)
	ctx = NewClientContext(ctx, cMD)

	gotServer, ok := FromServerContext(ctx)
	if !ok || gotServer.Get("authorization") != "Bearer secret" {
		t.Fatalf("FromServerContext failed: ok=%v, got=%v", ok, gotServer)
	}

	gotClient, ok := FromClientContext(ctx)
	if !ok || gotClient.Get("authorization") != "" || gotClient.Get("x-tenant") != "acme-out" {
		t.Fatalf("FromClientContext leaked server auth or missed client key: ok=%v, got=%v", ok, gotClient)
	}

	// Nil context and nil Metadata must return (nil, false), never a typed-nil Reader
	if r, ok := FromServerContext(nil); ok || r != nil {
		t.Fatalf("FromServerContext(nil) = (%v, %v), want (nil, false)", r, ok)
	}
	if r, ok := FromClientContext(nil); ok || r != nil {
		t.Fatalf("FromClientContext(nil) = (%v, %v), want (nil, false)", r, ok)
	}

	nilCtx := NewServerContext(context.Background(), nil)
	if r, ok := FromServerContext(nilCtx); ok || r != nil {
		t.Fatalf("FromServerContext with nil Metadata returned (%v, %v), want (nil, false)", r, ok)
	}
	nilClientCtx := NewClientContext(context.Background(), nil)
	if r, ok := FromClientContext(nilClientCtx); ok || r != nil {
		t.Fatalf("FromClientContext with nil Metadata returned (%v, %v), want (nil, false)", r, ok)
	}

	// AppendToClientContext on nil / empty context
	appCtx := AppendToClientContext(nil, "X-Trace", "123")
	if r, ok := FromClientContext(appCtx); !ok || r.Get("x-trace") != "123" {
		t.Fatalf("AppendToClientContext(nil) failed: ok=%v, r=%v", ok, r)
	}
}

// TestConcurrentFanOut simulates an errgroup fan-out where 64 goroutines share one parent
// context, concurrently reading inbound ServerContext while deriving outbound ClientContext
// via AppendToClientContext. Run with -race to verify Copy-on-Write isolation and confirm
// the parent context stays unmodified.
func TestConcurrentFanOut(t *testing.T) {
	parent := NewServerContext(context.Background(), Pairs("x-uid", "u1", "x-role", "user"))
	parent = NewClientContext(parent, Pairs("x-trace-id", "trace-001"))

	const workers = 64
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := range workers {
		go func(id int) {
			defer wg.Done()

			// Concurrent reads on inbound server metadata
			if srv, ok := FromServerContext(parent); !ok || srv.Get("x-uid") != "u1" {
				t.Errorf("worker %d failed reading server context", id)
			} else {
				_ = srv.Values("x-role")
				srv.Range(func(k string, v []string) bool { return true })
			}

			// Concurrent fan-out AppendToClientContext on shared parent
			childCtx := AppendToClientContext(parent, "x-shard", string(rune('a'+id%26)))
			cli, ok := FromClientContext(childCtx)
			if !ok || cli.Get("x-trace-id") != "trace-001" || cli.Get("x-shard") == "" {
				t.Errorf("worker %d failed reading child client context", id)
			}
		}(i)
	}
	wg.Wait()

	// Parent client metadata must remain untouched
	parentCli, ok := FromClientContext(parent)
	if !ok || parentCli.Get("x-shard") != "" {
		t.Fatal("concurrent AppendToClientContext mutated parent context")
	}
}

// BenchmarkMetadataGet confirms case-insensitive lookup incurs zero heap allocations.
func BenchmarkMetadataGet(b *testing.B) {
	md := Pairs("x-trace-id", "abc123", "x-tenant-id", "t1", "x-env", "prod")
	b.ReportAllocs()
	for b.Loop() {
		_ = md.Get("x-trace-id")
	}
}

// BenchmarkServerContextRoundTrip measures the zero-copy ownership-transfer entry path.
func BenchmarkServerContextRoundTrip(b *testing.B) {
	md := Pairs("x-trace-id", "abc123", "x-tenant-id", "t1")
	base := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		ctx := NewServerContext(base, md)
		r, _ := FromServerContext(ctx)
		_ = r.Get("x-trace-id")
	}
}

// BenchmarkAppendToClientContext measures Copy-on-Write cloning overhead during fan-out.
func BenchmarkAppendToClientContext(b *testing.B) {
	base := NewClientContext(context.Background(), Pairs("x-trace-id", "abc123"))
	b.ReportAllocs()
	for b.Loop() {
		_ = AppendToClientContext(base, "x-caller", "order-svc")
	}
}
