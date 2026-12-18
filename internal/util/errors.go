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
)

// ToolboxError is the interface all custom errors must satisfy
type ToolboxError interface {
	error
	Category() ErrorCategory
	Error() string
	Unwrap() error
}

// Agent Errors return 200 to the sender
type AgentError struct {
	Msg   string
	Cause error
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

func NewAgentError(msg string, cause error) *AgentError {
	return &AgentError{Msg: msg, Cause: cause}
}

var _ ToolboxError = &AgentError{}

// ClientServerError returns 4XX/5XX error code
type ClientServerError struct {
	Msg   string
	Code  int
	Cause error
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

func NewClientServerError(msg string, code int, cause error) *ClientServerError {
	return &ClientServerError{Msg: msg, Code: code, Cause: cause}
}

// ProcessGcpError classifies and sanitizes GCP HTTP and gRPC errors.
// Auth failures map to scrubbed 401/403 ClientServerErrors, gRPC infrastructure
// and timeout/cancellation failures map to sanitized 5xx ClientServerErrors, and
// agent-recoverable gRPC errors strip internal details (DebugInfo, RequestInfo,
// Unknown) while preserving client-safe details and tool wrapping context.
func ProcessGcpError(err error) ToolboxError {
	if err == nil {
		return nil
	}

	var gErr *googleapi.Error
	if errors.As(err, &gErr) {
		switch gErr.Code {
		case http.StatusUnauthorized:
			return NewClientServerError(
				"failed to access GCP resource",
				http.StatusUnauthorized,
				nil,
			)
		case http.StatusForbidden:
			return NewClientServerError(
				"failed to access GCP resource",
				http.StatusForbidden,
				nil,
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
				return NewClientServerError(
					"failed to access GCP resource",
					http.StatusUnauthorized,
					nil,
				)
			case codes.PermissionDenied:
				return NewClientServerError(
					"failed to access GCP resource",
					http.StatusForbidden,
					nil,
				)
			case codes.ResourceExhausted:
				if msg := strings.TrimSpace(st.Message()); msg != "" {
					return NewAgentError(
						fmt.Sprintf("GCP rate limit or quota exceeded (ResourceExhausted): %s; wait briefly and retry or simplify the request", msg),
						nil,
					)
				}
				return NewAgentError("GCP rate limit or quota exceeded (ResourceExhausted); wait briefly and retry or simplify the request", nil)
			case codes.InvalidArgument, codes.NotFound, codes.FailedPrecondition, codes.AlreadyExists, codes.OutOfRange:
				return sanitizeAgentGRPCError(err, st)
			case codes.DeadlineExceeded:
				return NewClientServerError("GCP request timed out (DeadlineExceeded)", http.StatusGatewayTimeout, nil)
			case codes.Unavailable:
				return NewClientServerError("GCP service unavailable (Unavailable)", http.StatusServiceUnavailable, nil)
			case codes.Canceled:
				return NewClientServerError("GCP request canceled (Canceled)", http.StatusServiceUnavailable, nil)
			default:
				return NewClientServerError(
					fmt.Sprintf("GCP backend error (%s)", st.Code()),
					http.StatusInternalServerError,
					nil,
				)
			}
		}
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return NewClientServerError("GCP request timed out", http.StatusGatewayTimeout, nil)
	}
	if errors.Is(err, context.Canceled) {
		return NewClientServerError("GCP request canceled", http.StatusServiceUnavailable, nil)
	}

	return NewAgentError("error processing GCP request", err)
}

// sanitizeAgentGRPCError strips internal error details (DebugInfo, RequestInfo,
// Unknown) from any wrapped *apierror.APIError while preserving client-safe
// details (e.g. BadRequest, ErrorInfo) and tool-provided wrapping context.
func sanitizeAgentGRPCError(err error, st *status.Status) *AgentError {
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

		base := st.String()
		if aeSt := ae.GRPCStatus(); aeSt != nil {
			base = aeSt.String()
		}
		clean := base
		if safe := strings.TrimSpace(d.String()); safe != "" {
			clean += "\n" + safe
		}
		apiStr := ae.Error()
		if !strings.Contains(errStr, apiStr) {
			return NewAgentError("error processing GCP request: "+clean, nil)
		}
		errStr = strings.ReplaceAll(errStr, apiStr, clean)
	}
	if !scrubbed {
		return NewAgentError("error processing GCP request", err)
	}
	return NewAgentError("error processing GCP request: "+errStr, nil)
}

// ProcessGcpErrorWithContext logs the raw underlying error via the context
// logger (preserving server-side diagnostics such as dial/TLS/DNS failures and
// DebugInfo) before returning the sanitized ToolboxError from ProcessGcpError.
func ProcessGcpErrorWithContext(ctx context.Context, err error) ToolboxError {
	if err == nil {
		return nil
	}
	tbErr := ProcessGcpError(err)
	if ctx != nil {
		if logger, logErr := LoggerFromContext(ctx); logErr == nil {
			if csErr, ok := tbErr.(*ClientServerError); ok && csErr.Code >= http.StatusInternalServerError {
				logger.ErrorContext(ctx, fmt.Sprintf("GCP backend error: %v", err))
			} else {
				logger.DebugContext(ctx, fmt.Sprintf("GCP request error: %v", err))
			}
		}
	}
	return tbErr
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
