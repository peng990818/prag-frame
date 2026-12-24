// Test suite design for package errors (6 core verification dimensions):
//  1. Immutability under concurrency: shared package-level sentinels must never race.
//  2. Stdlib error-chain interoperability: errors.Is / errors.As / Unwrap / nil safety.
//  3. True wire-boundary gRPC round-trip: cut object identity via status.FromError(orig).Err()
//     so FromError cannot short-circuit on the *Error fast path.
//  4. External security vs internal diagnostics: private cause must never leak into JSON,
//     yet must remain visible in server-side Error() strings.
//  5. Circuit breaker fault classification: 4xx and 499 (context.Canceled) must not trip breakers.
//  6. Allocation microbenchmarks: confirm NewError is zero-alloc and quantify gRPC round-trip cost.
package errors

import (
	"context"
	"database/sql"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestErrorImmutabilityAndConcurrency spawns 64 goroutines concurrently deriving errors
// from one shared sentinel (simulating package-level ErrUserNotFound constants).
// Run with -race to prove Clone-on-Write protects both cause and Extensions maps,
// then verify the original sentinel remained completely untouched.
func TestErrorImmutabilityAndConcurrency(t *testing.T) {
	sentinel := NotFound("USER_NOT_FOUND", "user not found")

	const workers = 64
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := range workers {
		go func(id int) {
			defer wg.Done()
			cause := fmt.Errorf("db miss %d", id)
			derived := sentinel.
				WithCause(cause).
				WithExtension("req_id", fmt.Sprintf("r-%d", id)).
				WithExtensions(map[string]string{"shard": fmt.Sprintf("s-%d", id%4)})

			if derived == sentinel {
				t.Errorf("derived error must not alias sentinel")
			}
			if !stderrors.Is(derived, sentinel) {
				t.Errorf("derived error should match sentinel via errors.Is")
			}
			if !stderrors.Is(derived, cause) {
				t.Errorf("derived error should unwrap to cause")
			}
			if _, err := json.Marshal(derived); err != nil {
				t.Errorf("json.Marshal failed: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if sentinel.Unwrap() != nil {
		t.Fatalf("sentinel cause mutated: %v", sentinel.Unwrap())
	}
	if len(sentinel.Extensions) != 0 {
		t.Fatalf("sentinel extensions mutated: %v", sentinel.Extensions)
	}
}

// TestErrorChainAndIs validates identity matching by (Code, Reason) rather than Message,
// transparent Unwrap traversal to underlying causes (e.g. sql.ErrNoRows), wrapping via
// fmt.Errorf("%w"), and nil-receiver / typed-nil safety on every method.
func TestErrorChainAndIs(t *testing.T) {
	sentinel := NotFound("USER_NOT_FOUND", "user not found")
	derived := sentinel.
		WithCause(sql.ErrNoRows).
		WithExtension("user_id", "42")

	// Different message, same Code + Reason -> Is must match
	sameReasonDifferentMsg := NotFound("USER_NOT_FOUND", "another message")
	if !stderrors.Is(sameReasonDifferentMsg, sentinel) {
		t.Fatal("expected errors.Is to match on same Code and Reason")
	}

	// Unwrap to underlying sql.ErrNoRows
	if !stderrors.Is(derived, sql.ErrNoRows) {
		t.Fatal("expected errors.Is to unwrap to sql.ErrNoRows")
	}

	// Wrapped with fmt.Errorf("%w")
	wrapped := fmt.Errorf("repo.GetUser: %w", derived)
	if Code(wrapped) != http.StatusNotFound {
		t.Fatalf("expected Code=404, got %d", Code(wrapped))
	}
	if Reason(wrapped) != "USER_NOT_FOUND" {
		t.Fatalf("expected Reason=USER_NOT_FOUND, got %q", Reason(wrapped))
	}
	if !stderrors.Is(wrapped, sentinel) {
		t.Fatal("expected wrapped error to match sentinel")
	}
	if !stderrors.Is(wrapped, sql.ErrNoRows) {
		t.Fatal("expected wrapped error to unwrap to sql.ErrNoRows")
	}

	// Nil safety
	var nilErr *Error
	if nilErr.Error() != "" || nilErr.Unwrap() != nil || nilErr.WithCause(sql.ErrNoRows) != nil || nilErr.WithExtension("k", "v") != nil {
		t.Fatal("expected nil *Error methods to be nil-safe")
	}
	if nilErr.Is(nil) || nilErr.Is(sentinel) || sentinel.Is(nil) || sentinel.Is(nilErr) {
		t.Fatal("unexpected nil Is() result")
	}
}

// TestGRPCRoundTrip table-tests all 11 HTTP <-> gRPC status code mappings with Reason,
// Message, and Extensions populated. Passing st.Err() (instead of orig directly) simulates
// a real remote RPC error across the wire and prevents FromError's errors.As fast path
// from masking bugs in GRPCStatus() or ErrorInfo decoding.
func TestGRPCRoundTrip(t *testing.T) {
	cases := []struct {
		name     string
		err      *Error
		wantGRPC codes.Code
	}{
		{"BadRequest", BadRequest("INVALID_ARG", "bad input"), codes.InvalidArgument},
		{"Unauthorized", Unauthorized("UNAUTH", "token expired"), codes.Unauthenticated},
		{"Forbidden", Forbidden("FORBIDDEN", "no permission"), codes.PermissionDenied},
		{"NotFound", NotFound("NOT_FOUND", "missing item"), codes.NotFound},
		{"Conflict", Conflict("CONFLICT", "already exists"), codes.AlreadyExists},
		{"TooManyRequests", TooManyRequests("RATE_LIMITED", "slow down"), codes.ResourceExhausted},
		{"ClientClosed", ClientClosed("CLIENT_CLOSED", "canceled by caller"), codes.Canceled},
		{"InternalServer", InternalServer("INTERNAL", "internal boom"), codes.Internal},
		{"NotImplemented", NotImplemented("UNIMPL", "not ready"), codes.Unimplemented},
		{"ServiceUnavailable", ServiceUnavailable("UNAVAIL", "circuit open"), codes.Unavailable},
		{"GatewayTimeout", GatewayTimeout("TIMEOUT", "upstream timeout"), codes.DeadlineExceeded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := tc.err.WithExtensions(map[string]string{
				"trace_id": "abc123",
				"field":    "email",
			})

			st, ok := status.FromError(orig)
			if !ok {
				t.Fatal("status.FromError(orig) returned ok=false")
			}
			if st.Code() != tc.wantGRPC {
				t.Fatalf("gRPC code mismatch: got %v, want %v", st.Code(), tc.wantGRPC)
			}

			// st.Err() creates a wire status error that does NOT wrap orig directly,
			// exercising real gRPC ErrorInfo decoding in FromError.
			restored := FromError(st.Err())
			if restored.Code != orig.Code {
				t.Fatalf("Code mismatch: got %d, want %d", restored.Code, orig.Code)
			}
			if restored.Reason != orig.Reason {
				t.Fatalf("Reason mismatch: got %q, want %q", restored.Reason, orig.Reason)
			}
			if restored.Message != orig.Message {
				t.Fatalf("Message mismatch: got %q, want %q", restored.Message, orig.Message)
			}
			if !maps.Equal(restored.Extensions, orig.Extensions) {
				t.Fatalf("Extensions mismatch: got %v, want %v", restored.Extensions, orig.Extensions)
			}
		})
	}
}

// TestJSONSerializationSafety pairs a negative assertion (private cause IP/details and
// empty Extensions must never appear in external JSON) with a positive assertion
// (internal Error() log output must retain the cause for server-side troubleshooting).
func TestJSONSerializationSafety(t *testing.T) {
	dbErr := stderrors.New("dial tcp 10.0.8.25:3306: connection refused")
	err := InternalServer("DB_CONN_ERR", "system busy, please retry later").WithCause(dbErr)

	data, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		t.Fatalf("json.Marshal failed: %v", marshalErr)
	}
	payload := string(data)

	if strings.Contains(payload, "10.0.8.25") || strings.Contains(payload, "cause") {
		t.Fatalf("internal cause leaked into JSON: %s", payload)
	}
	if strings.Contains(payload, "extensions") {
		t.Fatalf("empty extensions should be omitted in JSON: %s", payload)
	}
	if !strings.Contains(payload, `"code":500`) || !strings.Contains(payload, `"reason":"DB_CONN_ERR"`) {
		t.Fatalf("missing expected JSON fields: %s", payload)
	}

	// Server-side log string must retain cause for troubleshooting
	if !strings.Contains(err.Error(), "10.0.8.25:3306") {
		t.Fatalf("expected internal Error() string to include cause, got %q", err.Error())
	}
}

// TestFromErrorAndServerFault verifies nil handling (avoiding status.FromError(nil) == OK),
// %w-wrapped context.Canceled (499, non-server-fault) vs context.DeadlineExceeded (504, fault),
// plain unknown error wrapping (500 UNKNOWN while preserving cause for errors.Is), and
// confirming 4xx business errors never trigger circuit breakers.
func TestFromErrorAndServerFault(t *testing.T) {
	if FromError(nil) != nil {
		t.Fatal("FromError(nil) must return nil")
	}
	if Code(nil) != http.StatusOK || Reason(nil) != "" || IsServerFault(nil) {
		t.Fatal("nil error helpers returned unexpected values")
	}

	canceledErr := fmt.Errorf("client aborted: %w", context.Canceled)
	gotCanceled := FromError(canceledErr)
	if !IsClientClosed(gotCanceled) || IsServerFault(gotCanceled) {
		t.Fatalf("context.Canceled should map to 499 non-server-fault, got %+v", gotCanceled)
	}

	timeoutErr := fmt.Errorf("rpc timed out: %w", context.DeadlineExceeded)
	gotTimeout := FromError(timeoutErr)
	if !IsGatewayTimeout(gotTimeout) || !IsServerFault(gotTimeout) {
		t.Fatalf("context.DeadlineExceeded should map to 504 server-fault, got %+v", gotTimeout)
	}

	plainErr := stderrors.New("unexpected panic-like error")
	gotPlain := FromError(plainErr)
	if !IsInternalServer(gotPlain) || gotPlain.Reason != UnknownReason || !IsServerFault(gotPlain) {
		t.Fatalf("plain error should map to 500 UNKNOWN server-fault, got %+v", gotPlain)
	}
	if !stderrors.Is(gotPlain, plainErr) {
		t.Fatal("FromError(plainErr) must preserve original error as cause")
	}

	// Non-fault 4xx checks
	if IsServerFault(BadRequest("BAD", "bad")) || IsServerFault(NotFound("NF", "nf")) || IsServerFault(TooManyRequests("RL", "rl")) {
		t.Fatal("4xx errors must not be classified as server faults")
	}
}

// TestSemanticHelpers uses a table-driven matrix to verify every Xxx, Xxxf, and IsXxx helper
// across all 11 HTTP status groups, including nil predicates returning false.
func TestSemanticHelpers(t *testing.T) {
	tests := []struct {
		name  string
		err   *Error
		errf  *Error
		check func(error) bool
		code  int32
	}{
		{"BadRequest", BadRequest("R", "m"), BadRequestf("R", "%s", "m"), IsBadRequest, http.StatusBadRequest},
		{"Unauthorized", Unauthorized("R", "m"), Unauthorizedf("R", "%s", "m"), IsUnauthorized, http.StatusUnauthorized},
		{"Forbidden", Forbidden("R", "m"), Forbiddenf("R", "%s", "m"), IsForbidden, http.StatusForbidden},
		{"NotFound", NotFound("R", "m"), NotFoundf("R", "%s", "m"), IsNotFound, http.StatusNotFound},
		{"Conflict", Conflict("R", "m"), Conflictf("R", "%s", "m"), IsConflict, http.StatusConflict},
		{"TooManyRequests", TooManyRequests("R", "m"), TooManyRequestsf("R", "%s", "m"), IsTooManyRequests, http.StatusTooManyRequests},
		{"ClientClosed", ClientClosed("R", "m"), ClientClosedf("R", "%s", "m"), IsClientClosed, StatusClientClosed},
		{"InternalServer", InternalServer("R", "m"), InternalServerf("R", "%s", "m"), IsInternalServer, http.StatusInternalServerError},
		{"NotImplemented", NotImplemented("R", "m"), NotImplementedf("R", "%s", "m"), IsNotImplemented, http.StatusNotImplemented},
		{"ServiceUnavailable", ServiceUnavailable("R", "m"), ServiceUnavailablef("R", "%s", "m"), IsServiceUnavailable, http.StatusServiceUnavailable},
		{"GatewayTimeout", GatewayTimeout("R", "m"), GatewayTimeoutf("R", "%s", "m"), IsGatewayTimeout, http.StatusGatewayTimeout},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err.Code != tc.code || tc.errf.Code != tc.code {
				t.Fatalf("unexpected code: %d / %d, want %d", tc.err.Code, tc.errf.Code, tc.code)
			}
			if !tc.check(tc.err) || !tc.check(tc.errf) {
				t.Fatalf("predicate returned false for %s", tc.name)
			}
			if tc.check(nil) {
				t.Fatalf("predicate returned true for nil")
			}
		})
	}
}

// BenchmarkNewError measures hot-path error construction; keeping Extensions nil until
// first write guarantees 0 heap allocations per call.
func BenchmarkNewError(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = NewError(http.StatusNotFound, "USER_NOT_FOUND", "user not found")
	}
}

// BenchmarkGRPCRoundTrip quantifies the full wire encode/decode cost (status + ErrorInfo),
// explaining why FromError checks errors.As before falling back to status.FromError.
func BenchmarkGRPCRoundTrip(b *testing.B) {
	orig := NotFound("USER_NOT_FOUND", "user not found").WithExtension("uid", "1001")
	b.ReportAllocs()
	for b.Loop() {
		st, _ := status.FromError(orig)
		_ = FromError(st.Err())
	}
}
