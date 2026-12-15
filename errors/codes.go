package errors

import (
    "net/http"

    "google.golang.org/grpc/codes"
)

// StatusClientClosed represents non-standard HTTP status 499 (Client Closed Request).
const StatusClientClosed int32 = 499

// ToGRPCCode maps HTTP status codes within the framework to standard gRPC status codes.
func ToGRPCCode(httpCode int32) codes.Code {
    switch httpCode {
    case http.StatusOK:
        return codes.OK
    case http.StatusBadRequest:
        return codes.InvalidArgument
    case http.StatusUnauthorized:
        return codes.Unauthenticated
    case http.StatusForbidden:
        return codes.PermissionDenied
    case http.StatusNotFound:
        return codes.NotFound
    case http.StatusConflict:
        return codes.AlreadyExists
    case http.StatusTooManyRequests:
        return codes.ResourceExhausted
    case StatusClientClosed:
        return codes.Canceled
    case http.StatusInternalServerError:
        return codes.Internal
    case http.StatusNotImplemented:
        return codes.Unimplemented
    case http.StatusServiceUnavailable:
        return codes.Unavailable
    case http.StatusGatewayTimeout:
        return codes.DeadlineExceeded
    default:
        return codes.Unknown
    }
}

// FromGRPCCode maps standard gRPC status codes back to HTTP status codes.
func FromGRPCCode(code codes.Code) int32 {
    switch code {
    case codes.OK:
        return http.StatusOK
    case codes.Canceled:
        return StatusClientClosed
    case codes.Unknown:
        return http.StatusInternalServerError
    case codes.InvalidArgument:
        return http.StatusBadRequest
    case codes.DeadlineExceeded:
        return http.StatusGatewayTimeout
    case codes.NotFound:
        return http.StatusNotFound
    case codes.AlreadyExists:
        return http.StatusConflict
    case codes.PermissionDenied:
        return http.StatusForbidden
    case codes.Unauthenticated:
        return http.StatusUnauthorized
    case codes.ResourceExhausted:
        return http.StatusTooManyRequests
    case codes.FailedPrecondition:
        return http.StatusBadRequest
    case codes.Aborted:
        return http.StatusConflict
    case codes.OutOfRange:
        return http.StatusBadRequest
    case codes.Unimplemented:
        return http.StatusNotImplemented
    case codes.Internal:
        return http.StatusInternalServerError
    case codes.Unavailable:
        return http.StatusServiceUnavailable
    case codes.DataLoss:
        return http.StatusInternalServerError
    default:
        return http.StatusInternalServerError
    }
}
