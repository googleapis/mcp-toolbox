// Copyright 2026 Google LLC
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package util

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/googleapis/gax-go/v2/apierror"
	"google.golang.org/api/googleapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ErrorCategory string

const (
	CategoryAgent  ErrorCategory = "AGENT_ERROR"
	CategoryServer ErrorCategory = "SERVER_ERROR"

	// StatusClientClosedRequest is the non-standard HTTP status code (499) used
	// when a client cancels a request before the server finishes responding.
	StatusClientClosedRequest = 499
)

// ToolboxError is the interface all custom errors must satisfy
type ToolboxError interface {
	error
	Category() ErrorCategory
	Error() string
	Unwrap() error
	InternalError() error
}

// Agent Errors return 200 to the sender
type AgentError struct {
	Msg         string
	Cause       error
	internalErr error
}

var _ ToolboxError = &AgentError{}

func (e *AgentError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Cause)
	}
	return e.Msg
}

func (e *AgentError) Category() ErrorCategory { return CategoryAgent }

func (e *AgentError) Unwrap() error { return e.Cause }

func (e *AgentError) InternalError() error { return e.internalErr }

func NewAgentError(msg string, cause error) *AgentError {
	return &AgentError{Msg: msg, Cause: cause}
}

func newSanitizedAgentError(msg string, internalErr error) *AgentError {
	return &AgentError{Msg: msg, internalErr: internalErr}
}

// ClientServerError returns 4XX/5XX error code
type ClientServerError struct {
	Msg         string
	Code        int
	Cause       error
	internalErr error
}

var _ ToolboxError = &ClientServerError{}

func (e *ClientServerError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Cause)
	}
	return e.Msg
}

func (e *ClientServerError) Category() ErrorCategory { return CategoryServer }

func (e *ClientServerError) Unwrap() error { return e.Cause }

func (e *ClientServerError) InternalError() error { return e.internalErr }

func NewClientServerError(msg string, code int, cause error) *ClientServerError {
	return &ClientServerError{Msg: msg, Code: code, Cause: cause}
}

func newSanitizedClientServerError(msg string, code int, internalErr error) *ClientServerError {
	return &ClientServerError{Msg: msg, Code: code, internalErr: internalErr}
}

// LogError returns the log-only internal error stored on a sanitized
// ToolboxError (such as raw backend/dial/TLS errors or scrubbed gRPC
// DebugInfo), falling back to err itself when none was recorded.
// Never send the returned error to clients.
func LogError(err error) error {
	var tbErr ToolboxError
	if errors.As(err, &tbErr) {
		if internal := tbErr.InternalError(); internal != nil {
			return internal
		}
	}
	return err
}

// ProcessGcpError classifies and sanitizes GCP HTTP and gRPC errors.
// Auth failures map to scrubbed 401/403 ClientServerErrors, gRPC infrastructure
// and timeout/cancellation failures map to sanitized 5xx/499 ClientServerErrors,
// and agent-recoverable gRPC errors strip internal details (DebugInfo,
// RequestInfo, Unknown) while preserving client-safe details and tool wrapping
// context. Raw underlying errors are retained in a log-only field accessible via
// LogError for server-boundary diagnostics.
func ProcessGcpError(err error) ToolboxError {
	if err == nil {
		return nil
	}

	var gErr *googleapi.Error
	if errors.As(err, &gErr) {
		switch gErr.Code {
		case http.StatusUnauthorized:
			return newSanitizedClientServerError(
				"failed to access GCP resource",
				http.StatusUnauthorized,
				err,
			)
		case http.StatusForbidden:
			return newSanitizedClientServerError(
				"failed to access GCP resource",
				http.StatusForbidden,
				err,
			)
		default:
			// Return early because apierror.FromError(*googleapi.Error) also
			// implements GRPCStatus() and would otherwise fall into the gRPC branch.
			return NewAgentError("error processing GCP request", err)
		}
	}

	var statusErr interface{ GRPCStatus() *status.Status }
	if errors.As(err, &statusErr) {
		if st := statusErr.GRPCStatus(); st != nil && st.Code() != codes.OK {
			switch st.Code() {
			case codes.Unauthenticated:
				return newSanitizedClientServerError(
					"failed to access GCP resource",
					http.StatusUnauthorized,
					err,
				)
			case codes.PermissionDenied:
				return newSanitizedClientServerError(
					"failed to access GCP resource",
					http.StatusForbidden,
					err,
				)
			case codes.ResourceExhausted:
				if msg := strings.TrimSpace(st.Message()); msg != "" {
					return newSanitizedAgentError(
						fmt.Sprintf("GCP rate limit or quota exceeded (ResourceExhausted): %s; wait briefly and retry or simplify the request", msg),
						err,
					)
				}
				return newSanitizedAgentError("GCP rate limit or quota exceeded (ResourceExhausted); wait briefly and retry or simplify the request", err)
			case codes.InvalidArgument, codes.NotFound, codes.FailedPrecondition, codes.AlreadyExists, codes.Aborted, codes.OutOfRange:
				return sanitizeAgentGRPCError(err)
			case codes.DeadlineExceeded:
				return newSanitizedClientServerError("GCP request timed out (DeadlineExceeded)", http.StatusGatewayTimeout, err)
			case codes.Unavailable:
				return newSanitizedClientServerError("GCP service unavailable (Unavailable)", http.StatusServiceUnavailable, err)
			case codes.Canceled:
				return newSanitizedClientServerError("GCP request canceled (Canceled)", StatusClientClosedRequest, err)
			default:
				return newSanitizedClientServerError(
					fmt.Sprintf("GCP backend error (%s)", st.Code()),
					http.StatusInternalServerError,
					err,
				)
			}
		}
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return newSanitizedClientServerError("GCP request timed out", http.StatusGatewayTimeout, err)
	}
	if errors.Is(err, context.Canceled) {
		return newSanitizedClientServerError("GCP request canceled", StatusClientClosedRequest, err)
	}

	return NewAgentError("error processing GCP request", err)
}

// sanitizeAgentGRPCError strips internal error details (DebugInfo, RequestInfo,
// Unknown) from any wrapped *apierror.APIError while preserving client-safe
// details (e.g. BadRequest, ErrorInfo) and tool-provided wrapping context.
func sanitizeAgentGRPCError(err error) *AgentError {
	var apiErrs []*apierror.APIError
	var collect func(error)
	collect = func(e error) {
		if e == nil {
			return
		}
		if ae, ok := e.(*apierror.APIError); ok {
			apiErrs = append(apiErrs, ae)
		}
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			collect(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, child := range u.Unwrap() {
				collect(child)
			}
		}
	}
	collect(err)

	errStr := err.Error()
	scrubbed := false
	for _, ae := range apiErrs {
		d := ae.Details()
		if d.DebugInfo == nil && d.RequestInfo == nil && len(d.Unknown) == 0 {
			continue
		}
		scrubbed = true
		d.DebugInfo = nil
		d.RequestInfo = nil
		d.Unknown = nil

		base := ae.Message()
		if aeSt := ae.GRPCStatus(); aeSt != nil {
			base = aeSt.String()
		}
		clean := base
		if safe := strings.TrimSpace(d.String()); safe != "" {
			clean += "\n" + safe
		}
		apiStr := ae.Error()
		if !strings.Contains(errStr, apiStr) {
			return newSanitizedAgentError("error processing GCP request: "+clean, err)
		}
		errStr = strings.ReplaceAll(errStr, apiStr, clean)
	}
	if !scrubbed {
		return NewAgentError("error processing GCP request", err)
	}
	return newSanitizedAgentError("error processing GCP request: "+errStr, err)
}

// ProcessGeneralError handles generic errors by inspecting the error string
// for common status code patterns.
func ProcessGeneralError(err error) ToolboxError {
	if err == nil {
		return nil
	}

	errStr := err.Error()

	// Check for Unauthorized
	if strings.Contains(errStr, "Error 401") || strings.Contains(errStr, "status 401") || strings.Contains(errStr, "status=401") {
		return NewClientServerError(
			"failed to access resource",
			http.StatusUnauthorized,
			err,
		)
	}

	// Check for Forbidden
	if strings.Contains(errStr, "Error 403") || strings.Contains(errStr, "status 403") || strings.Contains(errStr, "status=403") {
		return NewClientServerError(
			"failed to access resource",
			http.StatusForbidden,
			err,
		)
	}

	// Check for StatusTooManyRequests
	if strings.Contains(errStr, "Error 429") || strings.Contains(errStr, "status 429") || strings.Contains(errStr, "status=429") {
		return NewClientServerError(
			"rate limited - too many requests",
			http.StatusTooManyRequests,
			err,
		)
	}

	// Default to AgentError for logical failures (task execution failed)
	return NewAgentError("error processing request", err)
}
