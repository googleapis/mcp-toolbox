// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudgda_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	geminidataanalytics "cloud.google.com/go/geminidataanalytics/apiv1beta"
	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	source "github.com/googleapis/mcp-toolbox/internal/sources/cloudgda"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type errorInjectingDataChatServer struct {
	geminidataanalyticspb.UnimplementedDataChatServiceServer
	errors map[string]error
}

func (s *errorInjectingDataChatServer) QueryData(_ context.Context, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	if err, ok := s.errors[req.GetPrompt()]; ok {
		return nil, err
	}
	return &geminidataanalyticspb.QueryDataResponse{
		GeneratedQuery:        "SELECT 1;",
		NaturalLanguageAnswer: "ok",
	}, nil
}

func grpcErrorWithDebugInfo(t *testing.T, code codes.Code, msg string) error {
	t.Helper()
	st, err := status.New(code, msg).WithDetails(
		protoadapt.MessageV1Of(wrapperspb.String("internal/backend/secret_stack_frame.go:42 secret-debug-detail")),
	)
	if err != nil {
		t.Fatalf("failed to attach status detail: %v", err)
	}
	return st.Err()
}

func startErrorMockServer(t *testing.T, srv *errorInjectingDataChatServer) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	geminidataanalyticspb.RegisterDataChatServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

	endpoint := lis.Addr().String()
	origFunc := source.NewDataChatClient
	t.Cleanup(func() { source.NewDataChatClient = origFunc })
	source.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
		opts = append(opts,
			option.WithEndpoint(endpoint),
			option.WithoutAuthentication(),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
		)
		client, err := origFunc(ctx, opts...)
		if err == nil {
			// Disable GAPIC automatic retry backoff on codes.Unavailable so the test returns immediately.
			client.CallOptions.QueryData = nil
		}
		return client, err
	}
}

func TestCloudGdaErrorSanitization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	mockSrv := &errorInjectingDataChatServer{
		errors: map[string]error{
			"invalid_argument":   grpcErrorWithDebugInfo(t, codes.InvalidArgument, "unknown table orders_v2"),
			"not_found_empty":    status.Error(codes.NotFound, ""),
			"resource_exhausted": grpcErrorWithDebugInfo(t, codes.ResourceExhausted, "quota limit hit"),
			"unauthenticated":    grpcErrorWithDebugInfo(t, codes.Unauthenticated, "token expired"),
			"permission_denied":  grpcErrorWithDebugInfo(t, codes.PermissionDenied, "caller lacks queryDataUser"),
			"deadline_exceeded":  grpcErrorWithDebugInfo(t, codes.DeadlineExceeded, "internal backend deadline detail"),
			"unavailable":        grpcErrorWithDebugInfo(t, codes.Unavailable, "internal backend replica down"),
			"canceled":           grpcErrorWithDebugInfo(t, codes.Canceled, "internal backend cancel detail"),
			"internal":           grpcErrorWithDebugInfo(t, codes.Internal, "internal host 10.0.0.42 panicked"),
		},
	}
	startErrorMockServer(t, mockSrv)

	tr := cloudGDATransport{isMCP: true}
	tr.startServer(t, ctx, getCloudGdaToolsConfig())

	tcs := []struct {
		prompt        string
		wantSubstr    string
		forbidSubstrs []string
	}{
		{
			prompt:        "invalid_argument",
			wantSubstr:    "Gemini Data Analytics query error (InvalidArgument): unknown table orders_v2",
			forbidSubstrs: []string{"secret_stack_frame", "secret-debug-detail"},
		},
		{
			prompt:     "not_found_empty",
			wantSubstr: "Gemini Data Analytics query error (NotFound): NotFound",
		},
		{
			prompt:        "resource_exhausted",
			wantSubstr:    "Gemini Data Analytics rate limit or quota exceeded (ResourceExhausted): quota limit hit",
			forbidSubstrs: []string{"secret_stack_frame", "secret-debug-detail"},
		},
		{
			prompt:        "unauthenticated",
			wantSubstr:    "failed to authenticate with Gemini Data Analytics API (Unauthenticated): token expired",
			forbidSubstrs: []string{"secret_stack_frame", "secret-debug-detail"},
		},
		{
			prompt:        "permission_denied",
			wantSubstr:    "permission denied calling Gemini Data Analytics API (PermissionDenied): caller lacks queryDataUser",
			forbidSubstrs: []string{"secret_stack_frame", "secret-debug-detail"},
		},
		{
			prompt:        "deadline_exceeded",
			wantSubstr:    "Gemini Data Analytics request timed out (DeadlineExceeded)",
			forbidSubstrs: []string{"internal backend deadline detail", "secret_stack_frame"},
		},
		{
			prompt:        "unavailable",
			wantSubstr:    "Gemini Data Analytics service unavailable (Unavailable)",
			forbidSubstrs: []string{"internal backend replica down", "secret_stack_frame"},
		},
		{
			prompt:        "canceled",
			wantSubstr:    "Gemini Data Analytics request canceled (Canceled)",
			forbidSubstrs: []string{"internal backend cancel detail", "secret_stack_frame"},
		},
		{
			prompt:        "internal",
			wantSubstr:    "Gemini Data Analytics backend error (Internal)",
			forbidSubstrs: []string{"10.0.0.42", "secret_stack_frame", "secret-debug-detail"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.prompt, func(t *testing.T) {
			res, err := tr.invoke(t, ctx, "cloud-gda-query", map[string]any{"query": tc.prompt}, nil)
			if err != nil {
				t.Fatalf("invoke failed: %v", err)
			}
			if !res.toolErr {
				t.Fatalf("expected error response for %q, got success: %+v", tc.prompt, res)
			}
			if !strings.Contains(res.result, tc.wantSubstr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantSubstr, res.result)
			}
			for _, bad := range tc.forbidSubstrs {
				if strings.Contains(res.result, bad) {
					t.Fatalf("error response leaked %q: %q", bad, res.result)
				}
			}
		})
	}
}
