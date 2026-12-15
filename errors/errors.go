package errors

import (
    "context"
    stderrors "errors"
    "fmt"
    "maps"
    "net/http"

    "google.golang.org/genproto/googleapis/rpc/errdetails"
    "google.golang.org/grpc/status"
)

const (
    // UnknownCode is the fallback HTTP status code for unmapped errors.
    UnknownCode int32 = http.StatusInternalServerError
    // UnknownReason is the fallback reason for unmapped errors.
    UnknownReason = "UNKNOWN"
)

// Error is the unified protocol-agnostic error type across HTTP and gRPC.
type Error struct {
    // exported fields, visible to business and external responses
    Code       int32             `json:"code"`
    Reason     string            `json:"reason"`
    Message    string            `json:"message"`
    Extensions map[string]string `json:"extensions,omitempty"`

    // non-exported fields, used only for internal troubleshooting
    cause error
}

// NewError creates a new *Error with the given HTTP code, machine-readable reason, and message.
func NewError(code int32, reason, message string) *Error {
    return &Error{
        Code:    code,
        Reason:  reason,
        Message: message,
    }
}

// NewErrorf creates a new *Error with a formatted message.
func NewErrorf(code int32, reason, format string, args ...any) *Error {
    return NewError(code, reason, fmt.Sprintf(format, args...))
}

func (e *Error) clone() *Error {
    if e == nil {
        return nil
    }
    return &Error{
        Code:       e.Code,
        Reason:     e.Reason,
        Message:    e.Message,
        Extensions: maps.Clone(e.Extensions),
        cause:      e.cause,
    }
}

// Error implements the error interface, including internal cause for server-side logging.
func (e *Error) Error() string {
    if e == nil {
        return ""
    }
    if e.cause != nil {
        return fmt.Sprintf("error: code = %d reason = %s message = %s extensions = %v cause = %v", e.Code, e.Reason, e.Message, e.Extensions, e.cause)
    }
    return fmt.Sprintf("error: code = %d reason = %s message = %s extensions = %v", e.Code, e.Reason, e.Message, e.Extensions)
}

// Unwrap returns the underlying cause error for errors.Is / errors.As traversal.
func (e *Error) Unwrap() error {
    if e == nil {
        return nil
    }
    return e.cause
}

// Is reports whether target is an *Error with the same Code and Reason.
func (e *Error) Is(target error) bool {
    if e == nil || target == nil {
        return false
    }
    if t, ok := target.(*Error); ok && t != nil {
        return e.Code == t.Code && e.Reason == t.Reason
    }
    return false
}

// WithCause returns a cloned *Error with the given internal cause attached.
func (e *Error) WithCause(cause error) *Error {
    if e == nil {
        return nil
    }
    newE := e.clone()
    newE.cause = cause
    return newE
}

// WithExtension returns a cloned *Error with a single extension key-value pair added.
func (e *Error) WithExtension(key, value string) *Error {
    if e == nil {
        return nil
    }
    newE := e.clone()
    if newE.Extensions == nil {
        newE.Extensions = map[string]string{key: value}
    } else {
        newE.Extensions[key] = value
    }
    return newE
}

// WithExtensions returns a cloned *Error with all entries from md merged into Extensions.
func (e *Error) WithExtensions(md map[string]string) *Error {
    if e == nil {
        return nil
    }
    newE := e.clone()
    if len(md) == 0 {
        return newE
    }
    if newE.Extensions == nil {
        newE.Extensions = maps.Clone(md)
    } else {
        maps.Copy(newE.Extensions, md)
    }
    return newE
}

// GRPCStatus implements the implicit gRPC status interface for lossless wire encoding.
func (e *Error) GRPCStatus() *status.Status {
    if e == nil {
        return status.New(ToGRPCCode(http.StatusOK), "")
    }
    st := status.New(ToGRPCCode(e.Code), e.Message)
    if e.Reason == "" && len(e.Extensions) == 0 {
        return st
    }
    detail := &errdetails.ErrorInfo{
        Reason:   e.Reason,
        Metadata: maps.Clone(e.Extensions),
    }
    stWithDetails, err := st.WithDetails(detail)
    if err != nil {
        return st
    }
    return stWithDetails
}

// FromError converts any error into a structured *Error, preserving existing *Error,
// context cancellation/timeout, and gRPC status/ErrorInfo details.
func FromError(err error) *Error {
    if err == nil {
        return nil
    }
    var target *Error
    if stderrors.As(err, &target) {
        return target
    }
    if stderrors.Is(err, context.Canceled) {
        return ClientClosed("CLIENT_CLOSED", err.Error()).WithCause(err)
    }
    if stderrors.Is(err, context.DeadlineExceeded) {
        return GatewayTimeout("GATEWAY_TIMEOUT", err.Error()).WithCause(err)
    }
    if gs, ok := status.FromError(err); ok {
        ret := NewError(FromGRPCCode(gs.Code()), UnknownReason, gs.Message()).WithCause(err)
        for _, detail := range gs.Details() {
            if info, ok := detail.(*errdetails.ErrorInfo); ok {
                ret.Reason = info.Reason
                ret.Extensions = maps.Clone(info.Metadata)
                break
            }
        }
        return ret
    }
    return NewError(UnknownCode, UnknownReason, err.Error()).WithCause(err)
}
