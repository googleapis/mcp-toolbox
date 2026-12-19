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
	"testing"

	"github.com/googleapis/gax-go/v2/apierror"
	"google.golang.org/api/googleapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestProcessGcpErrorNil(t *testing.T) {
	if got := ProcessGcpError(nil); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestProcessGcpErrorTreatsNonAuthErrorsAsAgentError(t *testing.T) {
	tcs := []struct {
		name      string
		err       error
		wantExact string
	}{
		{
			name: "http bad request",
			err: &googleapi.Error{
				Code:    http.StatusBadRequest,
				Message: "Bad Request",
				Errors: []googleapi.ErrorItem{{
					Reason:  "invalidQuery",
					Message: "No matching signature for operator >=",
				}},
			},
		},
		{
			name: "http not found",
			err: &googleapi.Error{
				Code:    http.StatusNotFound,
				Message: "Not Found",
			},
		},
		{
			name: "grpc invalid argument",
			err:  status.Error(codes.InvalidArgument, "invalid query syntax"),
		},
		{
			name: "grpc not found",
			err:  status.Error(codes.NotFound, "table not found"),
		},
		{
			name:      "wrapped grpc invalid argument preserves tool context",
			err:       fmt.Errorf("unable to prepare statement: %w", status.Error(codes.InvalidArgument, `Syntax error: Unexpected identifier "SELEC" [at 1:1]`)),
			wantExact: `error processing GCP request: unable to prepare statement: rpc error: code = InvalidArgument desc = Syntax error: Unexpected identifier "SELEC" [at 1:1]`,
		},
		{
			name: "apierror wrapping http bad request",
			err: func() error {
				apiErr, _ := apierror.FromError(&googleapi.Error{
					Code:    http.StatusBadRequest,
					Message: "Bad Request",
				})
				return apiErr
			}(),
		},
		{
			name: "plain error",
			err:  errors.New("unexpected transport error"),
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got := ProcessGcpError(tc.err)

			var agentErr *AgentError
			if !errors.As(got, &agentErr) {
				t.Fatalf("expected AgentError, got %T (%v)", got, got)
			}
			if got.Category() != CategoryAgent {
				t.Fatalf("expected category %q, got %q", CategoryAgent, got.Category())
			}
			if !errors.Is(got, tc.err) {
				t.Fatalf("expected AgentError to wrap original error")
			}
			if tc.wantExact != "" && got.Error() != tc.wantExact {
				t.Fatalf("got %q, want %q", got.Error(), tc.wantExact)
			}
		})
	}
}

func TestProcessGcpErrorPreservesAuthFailuresAsScrubbedServerErrors(t *testing.T) {
	mustAPIError := func(err error) error {
		t.Helper()
		apiErr, ok := apierror.FromError(err)
		if !ok {
			t.Fatalf("failed to construct apierror.APIError from %v", err)
		}
		return apiErr
	}

	tcs := []struct {
		name     string
		err      error
		wantCode int
	}{
		{
			name: "http unauthorized",
			err: &googleapi.Error{
				Code:    http.StatusUnauthorized,
				Message: "Request had invalid authentication credentials for projects/123456789",
			},
			wantCode: http.StatusUnauthorized,
		},
		{
			name: "http forbidden",
			err: &googleapi.Error{
				Code:    http.StatusForbidden,
				Message: "Caller service-account@example.iam.gserviceaccount.com lacks permission on projects/123456789",
			},
			wantCode: http.StatusForbidden,
		},
		{
			name: "wrapped http unauthorized",
			err: fmt.Errorf("request failed: %w", &googleapi.Error{
				Code:    http.StatusUnauthorized,
				Message: "Invalid token for projects/123456789",
			}),
			wantCode: http.StatusUnauthorized,
		},
		{
			name: "wrapped http forbidden",
			err: fmt.Errorf("request failed: %w", &googleapi.Error{
				Code:    http.StatusForbidden,
				Message: "Permission denied on projects/123456789",
			}),
			wantCode: http.StatusForbidden,
		},
		{
			name:     "grpc unauthenticated",
			err:      status.Error(codes.Unauthenticated, "invalid credentials for projects/123456789"),
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "grpc permission denied",
			err:      status.Error(codes.PermissionDenied, "permission denied for service-account@example.iam.gserviceaccount.com on projects/123456789"),
			wantCode: http.StatusForbidden,
		},
		{
			name:     "wrapped grpc unauthenticated",
			err:      fmt.Errorf("rpc failed: %w", status.Error(codes.Unauthenticated, "expired token on projects/123456789")),
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "wrapped grpc permission denied",
			err:      fmt.Errorf("rpc failed: %w", status.Error(codes.PermissionDenied, "caller lacks iam permission on projects/123456789")),
			wantCode: http.StatusForbidden,
		},
		{
			name:     "apierror wrapping grpc unauthenticated",
			err:      mustAPIError(status.Error(codes.Unauthenticated, "unauthenticated access to projects/123456789")),
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "apierror wrapping grpc permission denied",
			err:      mustAPIError(status.Error(codes.PermissionDenied, "denied access to projects/123456789")),
			wantCode: http.StatusForbidden,
		},
		{
			name:     "joined grpc unauthenticated",
			err:      errors.Join(errors.New("batch failure"), status.Error(codes.Unauthenticated, "invalid token on projects/123456789")),
			wantCode: http.StatusUnauthorized,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got := ProcessGcpError(tc.err)

			var clientServerErr *ClientServerError
			if !errors.As(got, &clientServerErr) {
				t.Fatalf("expected ClientServerError, got %T (%v)", got, got)
			}
			if got.Category() != CategoryServer {
				t.Fatalf("expected category %q, got %q", CategoryServer, got.Category())
			}
			if clientServerErr.Code != tc.wantCode {
				t.Fatalf("expected code %d, got %d", tc.wantCode, clientServerErr.Code)
			}
			if got.Unwrap() != nil {
				t.Fatalf("expected nil unwrapped cause for scrubbed auth error, got %v", got.Unwrap())
			}
			if got.Error() != "failed to access GCP resource" {
				t.Fatalf("expected scrubbed message %q, got %q", "failed to access GCP resource", got.Error())
			}
			if strings.Contains(got.Error(), "projects/123456789") || strings.Contains(got.Error(), "service-account@") {
				t.Fatalf("upstream resource details leaked in error string: %q", got.Error())
			}
			if LogError(got) != tc.err {
				t.Fatalf("expected LogError(got) to preserve raw error %v, got %v", tc.err, LogError(got))
			}
		})
	}
}

type nonVerbatimWrapper struct{ err error }

func (w nonVerbatimWrapper) Error() string { return fmt.Sprintf("quoted wrapper: %q", w.err.Error()) }
func (w nonVerbatimWrapper) Unwrap() error { return w.err }

func TestProcessGcpErrorGRPCSanitization(t *testing.T) {
	const (
		leakedStack       = "com.example.backend.InternalStatusException"
		leakedDetail      = "internal_debug_detail=trace-123 project_number: 1234567890"
		leakedPSCHost     = "psc-internal-10-0-0-42.private.internal:443"
		leakedRequestID   = "req-internal-987654321"
		leakedServingData = "serving-cell=us-east1-prod-shard-7"
		leakedUnknown     = "opaque-backend-extension-payload"
	)

	newDetail := func(msgName string, fields map[string]any) protoadapt.MessageV1 {
		t.Helper()
		mt, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(msgName))
		if err != nil {
			t.Fatalf("FindMessageByName(%s): %v", msgName, err)
		}
		m := mt.New()
		desc := m.Descriptor()
		for k, v := range fields {
			fd := desc.Fields().ByName(protoreflect.Name(k))
			switch val := v.(type) {
			case string:
				m.Set(fd, protoreflect.ValueOfString(val))
			case []string:
				list := m.Mutable(fd).List()
				for _, s := range val {
					list.Append(protoreflect.ValueOfString(s))
				}
			}
		}
		return protoadapt.MessageV1Of(m.Interface())
	}

	debugDetail := newDetail("google.rpc.DebugInfo", map[string]any{
		"stack_entries": []string{leakedStack, "at org.example.Service.call(Service.java:42)"},
		"detail":        leakedDetail,
	})
	requestInfoDetail := newDetail("google.rpc.RequestInfo", map[string]any{
		"request_id":   leakedRequestID,
		"serving_data": leakedServingData,
	})
	unknownDetail := protoadapt.MessageV1Of(wrapperspb.String(leakedUnknown))
	errorInfoDetail := newDetail("google.rpc.ErrorInfo", map[string]any{
		"reason": "INVALID_TABLE_REF",
		"domain": "geminidataanalytics.googleapis.com",
	})

	wrapWithDetails := func(code codes.Code, msg string, details ...protoadapt.MessageV1) error {
		t.Helper()
		st, err := status.New(code, msg).WithDetails(details...)
		if err != nil {
			t.Fatalf("WithDetails: %v", err)
		}
		apiErr, ok := apierror.ParseError(st.Err(), true)
		if !ok {
			t.Fatalf("expected apierror.ParseError to parse gRPC status")
		}
		return apiErr
	}
	wrapWithDebugInfo := func(code codes.Code, msg string) error {
		return wrapWithDetails(code, msg, debugDetail)
	}

	tcs := []struct {
		name         string
		err          error
		wantCategory ErrorCategory
		wantCode     int
		wantSubstr   []string
	}{
		{
			name:         "ResourceExhausted maps to retryable AgentError without DebugInfo leak",
			err:          wrapWithDebugInfo(codes.ResourceExhausted, "quota exceeded for project"),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"ResourceExhausted", "quota exceeded for project", "retry"},
		},
		{
			name:         "ResourceExhausted with empty message does not stutter code name",
			err:          wrapWithDebugInfo(codes.ResourceExhausted, ""),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"GCP rate limit or quota exceeded (ResourceExhausted); wait briefly"},
		},
		{
			name:         "InvalidArgument strips DebugInfo, RequestInfo, and Unknown while preserving client-safe ErrorInfo",
			err:          wrapWithDetails(codes.InvalidArgument, "invalid table reference", errorInfoDetail, debugDetail, requestInfoDetail, unknownDetail),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"rpc error: code = InvalidArgument desc = invalid table reference", "INVALID_TABLE_REF"},
		},
		{
			name:         "Aborted maps to retryable AgentError and strips internal details",
			err:          wrapWithDetails(codes.Aborted, "transaction aborted due to concurrent update", debugDetail, requestInfoDetail),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"rpc error: code = Aborted desc = transaction aborted due to concurrent update"},
		},
		{
			name:         "wrapped NotFound with DebugInfo preserves tool context without leaking DebugInfo",
			err:          fmt.Errorf("failed to get batch: %w", wrapWithDebugInfo(codes.NotFound, "Not found: Batch projects/p/locations/l/batches/INVALID")),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"error processing GCP request: failed to get batch: rpc error: code = NotFound desc = Not found: Batch projects/p/locations/l/batches/INVALID"},
		},
		{
			name:         "errors.Join with two DebugInfo apierrors scrubs both",
			err:          errors.Join(wrapWithDebugInfo(codes.InvalidArgument, "first bad arg"), wrapWithDebugInfo(codes.NotFound, "second missing")),
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"first bad arg", "second missing"},
		},
		{
			name:         "non-verbatim wrapper around DebugInfo fails closed",
			err:          nonVerbatimWrapper{err: wrapWithDebugInfo(codes.InvalidArgument, "bad arg")},
			wantCategory: CategoryAgent,
			wantSubstr:   []string{"rpc error: code = InvalidArgument desc = bad arg"},
		},
		{
			name:         "DeadlineExceeded maps to 504 without leaking backend details",
			err:          wrapWithDebugInfo(codes.DeadlineExceeded, "deadline exceeded contacting "+leakedPSCHost),
			wantCategory: CategoryServer,
			wantCode:     http.StatusGatewayTimeout,
			wantSubstr:   []string{"timed out", "DeadlineExceeded"},
		},
		{
			name:         "Unavailable maps to 503 without leaking internal host",
			err:          wrapWithDebugInfo(codes.Unavailable, "dial tcp "+leakedPSCHost+": connection refused"),
			wantCategory: CategoryServer,
			wantCode:     http.StatusServiceUnavailable,
			wantSubstr:   []string{"unavailable", "Unavailable"},
		},
		{
			name:         "Canceled maps to 499 without leaking backend details",
			err:          wrapWithDebugInfo(codes.Canceled, "canceled at "+leakedPSCHost),
			wantCategory: CategoryServer,
			wantCode:     StatusClientClosedRequest,
			wantSubstr:   []string{"canceled", "Canceled"},
		},
		{
			name:         "Internal maps to 500 without leaking backend message or DebugInfo",
			err:          wrapWithDebugInfo(codes.Internal, "panic at "+leakedPSCHost),
			wantCategory: CategoryServer,
			wantCode:     http.StatusInternalServerError,
			wantSubstr:   []string{"backend error", "Internal"},
		},
		{
			name:         "context.DeadlineExceeded maps to 504",
			err:          fmt.Errorf("call aborted: %w", context.DeadlineExceeded),
			wantCategory: CategoryServer,
			wantCode:     http.StatusGatewayTimeout,
			wantSubstr:   []string{"timed out"},
		},
		{
			name:         "context.Canceled maps to 499",
			err:          fmt.Errorf("call canceled: %w", context.Canceled),
			wantCategory: CategoryServer,
			wantCode:     StatusClientClosedRequest,
			wantSubstr:   []string{"canceled"},
		},
	}

	leakedTokens := []string{leakedStack, leakedDetail, leakedPSCHost, leakedRequestID, leakedServingData, leakedUnknown, "DebugInfo", "RequestInfo"}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got := ProcessGcpError(tc.err)
			if got == nil {
				t.Fatal("expected non-nil ToolboxError")
			}
			if got.Category() != tc.wantCategory {
				t.Fatalf("Category() = %q, want %q (err=%v)", got.Category(), tc.wantCategory, got)
			}
			if tc.wantCategory == CategoryServer {
				var csErr *ClientServerError
				if !errors.As(got, &csErr) {
					t.Fatalf("expected *ClientServerError, got %T", got)
				}
				if csErr.Code != tc.wantCode {
					t.Fatalf("Code = %d, want %d (err=%v)", csErr.Code, tc.wantCode, got)
				}
			}
			if got.Unwrap() != nil {
				t.Fatalf("expected nil unwrapped cause, got %v", got.Unwrap())
			}
			errStr := got.Error()
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(errStr, sub) {
					t.Fatalf("expected error %q to contain %q", errStr, sub)
				}
			}
			for _, leaked := range leakedTokens {
				if strings.Contains(errStr, leaked) {
					t.Fatalf("sanitized error leaked %q: %s", leaked, errStr)
				}
			}
			if LogError(got) != tc.err {
				t.Fatalf("LogError(got) = %v, want raw error %v", LogError(got), tc.err)
			}
			if LogError(fmt.Errorf("wrapped: %w", got)) != tc.err {
				t.Fatalf("LogError(wrapped) did not preserve raw error")
			}
		})
	}

	t.Run("client-safe ErrorInfo only preserves details and errors.Is", func(t *testing.T) {
		raw := wrapWithDetails(codes.InvalidArgument, "bad table", errorInfoDetail)
		got := ProcessGcpError(raw)
		if !errors.Is(got, raw) {
			t.Fatalf("expected errors.Is(got, raw) to be true when no internal details present")
		}
		if !strings.Contains(got.Error(), "INVALID_TABLE_REF") {
			t.Fatalf("expected client-safe ErrorInfo preserved, got %q", got.Error())
		}
		if LogError(got) != got {
			t.Fatalf("expected LogError to fall back to unsanitized error itself")
		}
	})
}
