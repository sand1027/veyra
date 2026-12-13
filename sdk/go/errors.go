package veyra

import (
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Code classifies an Error, per docs/API_AND_SDK_SPEC.md §10.
type Code string

const (
	CodeAuthFailed          Code = "AUTH_FAILED"
	CodeUnauthorized        Code = "UNAUTHORIZED"
	CodeNotFound            Code = "NOT_FOUND"
	CodeAlreadyExists       Code = "ALREADY_EXISTS"
	CodeInvalidQuery        Code = "INVALID_QUERY"
	CodeTransactionConflict Code = "TRANSACTION_CONFLICT"
	CodeTransactionTooLarge Code = "TRANSACTION_TOO_LARGE"
	CodeResourceExhausted   Code = "RESOURCE_EXHAUSTED"
	CodeCheckpointTooOld    Code = "CHECKPOINT_TOO_OLD"
	CodeUnavailable         Code = "UNAVAILABLE"
	CodeInternal            Code = "INTERNAL"
)

// Error is the error type returned by every SDK operation that fails
// at the protocol or server level (as opposed to, say, a bad
// connection URL passed to ParseConnectionURL, which is a plain Go
// error since it never reaches the server).
type Error struct {
	Code    Code
	Message string
	cause   error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("veyra: %s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("veyra: %s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.cause }

// IsConflict reports whether err is a transaction conflict, the one
// error callers are expected to retry on (see WithTransaction, which
// already does this automatically).
func IsConflict(err error) bool {
	var ve *Error
	return errors.As(err, &ve) && ve.Code == CodeTransactionConflict
}

// translateGRPCError maps a gRPC status error returned by the
// generated client into a *veyra.Error. The mapping mirrors
// internal/server's translateError in the opposite direction.
func translateGRPCError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return &Error{Code: CodeUnavailable, Message: "rpc failed", cause: err}
	}

	code := CodeInternal
	switch st.Code() {
	case codes.Unauthenticated:
		code = CodeAuthFailed
	case codes.PermissionDenied:
		code = CodeUnauthorized
	case codes.NotFound:
		code = CodeNotFound
	case codes.AlreadyExists:
		code = CodeAlreadyExists
	case codes.InvalidArgument:
		code = CodeInvalidQuery
	case codes.Aborted:
		code = CodeTransactionConflict
	case codes.FailedPrecondition:
		code = CodeTransactionTooLarge
	case codes.ResourceExhausted:
		code = CodeResourceExhausted
	case codes.OutOfRange:
		code = CodeCheckpointTooOld
	case codes.Unavailable, codes.DeadlineExceeded:
		code = CodeUnavailable
	}
	return &Error{Code: code, Message: st.Message(), cause: err}
}
