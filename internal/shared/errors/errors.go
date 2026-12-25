// Package errors defines the application error model shared by all layers.
// Application errors are mapped to consistent REST and MCP error representations
// by the transport adapters; domain and application code must use these types.
package errors

import (
	"errors"
	"fmt"
)

// Code is a stable, machine-readable error class.
type Code string

const (
	CodeNotFound             Code = "not_found"
	CodeUnauthorized         Code = "unauthorized"
	CodeForbidden            Code = "forbidden"
	CodeValidation           Code = "validation_failed"
	CodeConflict             Code = "conflict"
	CodeInvalidTransition    Code = "invalid_transition"
	CodeConfigurationInvalid Code = "configuration_invalid"
	CodeTenantMismatch       Code = "tenant_mismatch"
	CodeConcurrencyConflict  Code = "concurrency_conflict"
	CodeRateLimited          Code = "rate_limited"
	CodeQuotaExceeded        Code = "quota_exceeded"
	CodeUnavailable          Code = "unavailable"
	CodeInternal             Code = "internal_error"
)

// AppError is the canonical application error type.
type AppError struct {
	Code    Code           `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`

	cause    error  // set by Internal
	internal string // text for the log, when it must not reach the caller
}

// Error returns the full text, for logs. Use PublicMessage for callers.
func (e *AppError) Error() string {
	if e.internal != "" {
		return fmt.Sprintf("%s (%s)", e.internal, e.Code)
	}
	if len(e.Details) > 0 {
		return fmt.Sprintf("%s (%s): %v", e.Message, e.Code, e.Details)
	}
	return fmt.Sprintf("%s (%s)", e.Message, e.Code)
}

// Unwrap returns the error that an internal error was made from.
func (e *AppError) Unwrap() error { return e.cause }

// WithDetail attaches a diagnostic detail to the error and returns it.
func (e *AppError) WithDetail(key string, value any) *AppError {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[key] = value
	return e
}

// WithDetails merges a set of diagnostic details into the error and returns it.
func (e *AppError) WithDetails(details map[string]any) *AppError {
	if len(details) == 0 {
		return e
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	for key, value := range details {
		e.Details[key] = value
	}
	return e
}

// OnField names the request field the error is about, as details.field, so that
// a form can point at it: a JSON path such as "name" or "columns[2].key".
func (e *AppError) OnField(path string) *AppError {
	return e.WithDetail("field", path)
}

func New(code Code, format string, args ...any) *AppError {
	return &AppError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Constructors for the most common error classes.

func NotFound(format string, args ...any) *AppError {
	return New(CodeNotFound, format, args...)
}

func Unauthorized(format string, args ...any) *AppError {
	return New(CodeUnauthorized, format, args...)
}

func Forbidden(format string, args ...any) *AppError {
	return New(CodeForbidden, format, args...)
}

func Validation(format string, args ...any) *AppError {
	return New(CodeValidation, format, args...)
}

func Conflict(format string, args ...any) *AppError {
	return New(CodeConflict, format, args...)
}

func InvalidTransition(format string, args ...any) *AppError {
	return New(CodeInvalidTransition, format, args...)
}

func ConfigurationInvalid(format string, args ...any) *AppError {
	return New(CodeConfigurationInvalid, format, args...)
}

func TenantMismatch(format string, args ...any) *AppError {
	return New(CodeTenantMismatch, format, args...)
}

func ConcurrencyConflict(format string, args ...any) *AppError {
	return New(CodeConcurrencyConflict, format, args...)
}

func RateLimited(format string, args ...any) *AppError {
	return New(CodeRateLimited, format, args...)
}

func QuotaExceeded(format string, args ...any) *AppError {
	return New(CodeQuotaExceeded, format, args...)
}

// Unavailable reports a temporary shortage; the same request can succeed later.
func Unavailable(format string, args ...any) *AppError {
	return New(CodeUnavailable, format, args...)
}

// internalMessage is all a caller learns about a failure on our side.
const internalMessage = "internal server error"

// Internal reports a failure on our side. When args holds the error behind it,
// such as one from the database, its text is kept for the log and Message stays
// plain. An error already meant for the caller, such as a validation error,
// stays readable.
func Internal(format string, args ...any) *AppError {
	e := New(CodeInternal, format, args...)
	for _, arg := range args {
		cause, ok := arg.(error)
		if !ok {
			continue
		}
		e.cause = cause
		if CodeOf(cause) == CodeInternal {
			e.internal, e.Message = e.Message, internalMessage
		}
		break
	}
	return e
}

// PublicMessage is the text of err that a caller may see. It leaves out the
// causes of internal errors and everything about unclassified ones.
func PublicMessage(err error) string {
	var appErr *AppError
	if !errors.As(err, &appErr) {
		return internalMessage
	}
	if appErr.Code == CodeInternal {
		return appErr.Message
	}
	return err.Error()
}

// Is reports whether err is an *AppError carrying the given code.
func Is(err error, code Code) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code == code
	}
	return false
}

// CodeOf returns the Code of err, or CodeInternal when err is not an AppError.
func CodeOf(err error) Code {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code
	}
	return CodeInternal
}

// ValidationIssue is a single actionable validation problem with a precise
// property path, as required by the configuration validation rules.
type ValidationIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (v ValidationIssue) String() string {
	return fmt.Sprintf("%s: %s (%s)", v.Path, v.Message, v.Code)
}
