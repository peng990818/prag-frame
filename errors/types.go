// Package errors BadRequest / NotFound / ClientClosed 等语义化快捷构造函数
package errors

import "net/http"

// Code extracts the HTTP status code from err (returns 200 if err is nil).
func Code(err error) int32 {
	if err == nil {
		return http.StatusOK
	}
	return FromError(err).Code
}

// Reason extracts the machine-readable business reason from err.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	return FromError(err).Reason
}

// IsServerFault reports whether err represents a server-side fault (5xx).
// Nil, 4xx, and 499 (client closed) return false so circuit breakers do not trip on client errors.
func IsServerFault(err error) bool {
	if err == nil {
		return false
	}
	return Code(err) >= http.StatusInternalServerError
}

// 400 BadRequest

func BadRequest(reason, message string) *Error {
	return NewError(http.StatusBadRequest, reason, message)
}

func BadRequestf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusBadRequest, reason, format, a...)
}

func IsBadRequest(err error) bool {
	return Code(err) == http.StatusBadRequest
}

// 401 Unauthorized

func Unauthorized(reason, message string) *Error {
	return NewError(http.StatusUnauthorized, reason, message)
}

func Unauthorizedf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusUnauthorized, reason, format, a...)
}

func IsUnauthorized(err error) bool {
	return Code(err) == http.StatusUnauthorized
}

// 403 Forbidden

func Forbidden(reason, message string) *Error {
	return NewError(http.StatusForbidden, reason, message)
}

func Forbiddenf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusForbidden, reason, format, a...)
}

func IsForbidden(err error) bool {
	return Code(err) == http.StatusForbidden
}

// 404 NotFound

func NotFound(reason, message string) *Error {
	return NewError(http.StatusNotFound, reason, message)
}

func NotFoundf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusNotFound, reason, format, a...)
}

func IsNotFound(err error) bool {
	return Code(err) == http.StatusNotFound
}

// 409 Conflict

func Conflict(reason, message string) *Error {
	return NewError(http.StatusConflict, reason, message)
}

func Conflictf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusConflict, reason, format, a...)
}

func IsConflict(err error) bool {
	return Code(err) == http.StatusConflict
}

// 429 TooManyRequests

func TooManyRequests(reason, message string) *Error {
	return NewError(http.StatusTooManyRequests, reason, message)
}

func TooManyRequestsf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusTooManyRequests, reason, format, a...)
}

func IsTooManyRequests(err error) bool {
	return Code(err) == http.StatusTooManyRequests
}

// 499 ClientClosed

func ClientClosed(reason, message string) *Error {
	return NewError(StatusClientClosed, reason, message)
}

func ClientClosedf(reason, format string, a ...any) *Error {
	return NewErrorf(StatusClientClosed, reason, format, a...)
}

func IsClientClosed(err error) bool {
	return Code(err) == StatusClientClosed
}

// 500 InternalServer

func InternalServer(reason, message string) *Error {
	return NewError(http.StatusInternalServerError, reason, message)
}

func InternalServerf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusInternalServerError, reason, format, a...)
}

func IsInternalServer(err error) bool {
	return Code(err) == http.StatusInternalServerError
}

// 501 NotImplemented

func NotImplemented(reason, message string) *Error {
	return NewError(http.StatusNotImplemented, reason, message)
}

func NotImplementedf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusNotImplemented, reason, format, a...)
}

func IsNotImplemented(err error) bool {
	return Code(err) == http.StatusNotImplemented
}

// 503 ServiceUnavailable

func ServiceUnavailable(reason, message string) *Error {
	return NewError(http.StatusServiceUnavailable, reason, message)
}

func ServiceUnavailablef(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusServiceUnavailable, reason, format, a...)
}

func IsServiceUnavailable(err error) bool {
	return Code(err) == http.StatusServiceUnavailable
}

// 504 GatewayTimeout

func GatewayTimeout(reason, message string) *Error {
	return NewError(http.StatusGatewayTimeout, reason, message)
}

func GatewayTimeoutf(reason, format string, a ...any) *Error {
	return NewErrorf(http.StatusGatewayTimeout, reason, format, a...)
}

func IsGatewayTimeout(err error) bool {
	return Code(err) == http.StatusGatewayTimeout
}
