// Copyright 2025 Google LLC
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
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/gax-go/v2/apierror"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: tool
			name: my-gda-query-tool
			type: cloud-gemini-data-analytics-query
			source: gda-api-source
			description: Test Description
			location: us-central1
			context:
				datasourceReferences:
					spannerReference:
						databaseReference:
							projectId:  "cloud-db-nl2sql"
							instanceId: "evalbench"
							databaseId: "financial"
							engine:     "GOOGLE_SQL"
						agentContextReference:
							contextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates"
			generationOptions:
				generateQueryResult: true
			`,
			want: map[string]tools.ToolConfig{
				"my-gda-query-tool": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "my-gda-query-tool",
						Description:  "Test Description",
						AuthRequired: []string{},
					},
					Type:     "cloud-gemini-data-analytics-query",
					Source:   "gda-api-source",
					Location: "us-central1",
					Context: &cloudgdatool.QueryDataContext{
						QueryDataContext: &geminidataanalyticspb.QueryDataContext{
							DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
								References: &geminidataanalyticspb.DatasourceReferences_SpannerReference{
									SpannerReference: &geminidataanalyticspb.SpannerReference{
										DatabaseReference: &geminidataanalyticspb.SpannerDatabaseReference{
											ProjectId:  "cloud-db-nl2sql",
											InstanceId: "evalbench",
											DatabaseId: "financial",
											Engine:     geminidataanalyticspb.SpannerDatabaseReference_GOOGLE_SQL,
										},
										AgentContextReference: &geminidataanalyticspb.AgentContextReference{
											ContextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates",
										},
									},
								},
							},
						},
					},
					GenerationOptions: &cloudgdatool.GenerationOptions{
						GenerationOptions: &geminidataanalyticspb.GenerationOptions{
							GenerateQueryResult: true,
						},
					},
				},
			},
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got, cmpopts.IgnoreUnexported(geminidataanalyticspb.QueryDataContext{}, geminidataanalyticspb.DatasourceReferences{}, geminidataanalyticspb.SpannerReference{}, geminidataanalyticspb.SpannerDatabaseReference{}, geminidataanalyticspb.AgentContextReference{}, geminidataanalyticspb.GenerationOptions{}, geminidataanalyticspb.DatasourceReferences_SpannerReference{})) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
			}
		})
	}
}

// fakeSource implements the compatibleSource interface for testing.
type fakeSource struct {
	projectID      string
	useClientOAuth bool
	expectedQuery  string
	expectedParent string
	response       *geminidataanalyticspb.QueryDataResponse
}

func (f *fakeSource) GetProjectID() string {
	return f.projectID
}

func (f *fakeSource) UseClientAuthorization() bool {
	return f.useClientOAuth
}

func (f *fakeSource) IsReadOnly() bool {
	return false
}

func (f *fakeSource) SourceType() string {
	return "cloud-gemini-data-analytics"
}

func (f *fakeSource) ToConfig() sources.SourceConfig {
	return nil
}

func (f *fakeSource) Initialize(ctx context.Context, tracer interface{}) (sources.Source, error) {
	return f, nil
}

func (f *fakeSource) RunQuery(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	if req.Prompt != f.expectedQuery {
		return nil, fmt.Errorf("unexpected query: got %q, want %q", req.Prompt, f.expectedQuery)
	}
	if req.Parent != f.expectedParent {
		return nil, fmt.Errorf("unexpected parent: got %q, want %q", req.Parent, f.expectedParent)
	}
	// Basic validation of context/options could be added here if needed,
	// but the test case mainly checks if they are passed correctly via successful invocation.

	return f.response, nil
}

type capturingSource struct {
	projectID      string
	useClientOAuth bool
	runQueryFn     func(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error)
}

func (c *capturingSource) GetProjectID() string           { return c.projectID }
func (c *capturingSource) UseClientAuthorization() bool   { return c.useClientOAuth }
func (c *capturingSource) IsReadOnly() bool               { return false }
func (c *capturingSource) SourceType() string             { return "cloud-gemini-data-analytics" }
func (c *capturingSource) ToConfig() sources.SourceConfig { return nil }
func (c *capturingSource) RunQuery(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	return c.runQueryFn(ctx, token, req)
}

func TestInitialize(t *testing.T) {
	t.Parallel()

	tcs := []struct {
		desc string
		cfg  cloudgdatool.Config
	}{
		{
			desc: "successful initialization",
			cfg: cloudgdatool.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "my-gda-query-tool",
					Description: "Test Description",
				},
				Type:     "cloud-gemini-data-analytics-query",
				Source:   "gda-api-source",
				Location: "us-central1",
			},
		},
	}

	// No incompatible source for testing needed with fakeSource
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			tool, err := tc.cfg.Initialize(context.Background())
			if err != nil {
				t.Fatalf("did not expect an error but got: %v", err)
			}
			// Basic sanity check on the returned tool
			_ = tool // Avoid unused variable error
		})
	}
}

func TestInvoke(t *testing.T) {
	t.Parallel()

	projectID := "test-project"
	location := "us-central1"
	query := "How many accounts who have region in Prague are eligible for loans?"
	expectedParent := fmt.Sprintf("projects/%s/locations/%s", projectID, location)

	// Prepare expected response
	expectedResp := &geminidataanalyticspb.QueryDataResponse{
		GeneratedQuery:        "SELECT count(*) FROM accounts WHERE region = 'Prague' AND eligible_for_loans = true;",
		NaturalLanguageAnswer: "There are 5 accounts in Prague eligible for loans.",
	}

	fake := &fakeSource{
		projectID:      projectID,
		expectedQuery:  query,
		expectedParent: expectedParent,
		response:       expectedResp,
	}

	// Initialize the tool config with context
	toolCfg := cloudgdatool.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "query-data-tool",
			Description: "Query Gemini Data Analytics",
		},
		Type:     "cloud-gemini-data-analytics-query",
		Source:   "mock-gda-source",
		Location: location,
		Context: &cloudgdatool.QueryDataContext{
			QueryDataContext: &geminidataanalyticspb.QueryDataContext{
				DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
					References: &geminidataanalyticspb.DatasourceReferences_SpannerReference{
						SpannerReference: &geminidataanalyticspb.SpannerReference{
							DatabaseReference: &geminidataanalyticspb.SpannerDatabaseReference{
								ProjectId:  "cloud-db-nl2sql",
								InstanceId: "evalbench",
								DatabaseId: "financial",
								Engine:     geminidataanalyticspb.SpannerDatabaseReference_GOOGLE_SQL,
							},
							AgentContextReference: &geminidataanalyticspb.AgentContextReference{
								ContextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates",
							},
						},
					},
				},
			},
		},
		GenerationOptions: &cloudgdatool.GenerationOptions{
			GenerationOptions: &geminidataanalyticspb.GenerationOptions{
				GenerateQueryResult: true,
			},
		},
	}

	tool, err := toolCfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	// Prepare parameters for invocation - ONLY query
	params := parameters.ParamValues{
		{Name: "query", Value: query},
	}

	ctx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")

	// Invoke the tool
	result, err := tool.Invoke(ctx, fake, params, "")
	if err != nil {
		t.Fatalf("tool invocation failed: %v", err)
	}

	gotResp, ok := result.(*geminidataanalyticspb.QueryDataResponse)
	if !ok {
		t.Fatalf("expected result type *geminidataanalyticspb.QueryDataResponse, got %T", result)
	}

	if diff := cmp.Diff(expectedResp, gotResp, cmpopts.IgnoreUnexported(geminidataanalyticspb.QueryDataResponse{})); diff != "" {
		t.Errorf("unexpected result mismatch (-want +got):\n%s", diff)
	}
}

func TestSanitizeQueryDataError(t *testing.T) {
	t.Parallel()

	tool, err := (cloudgdatool.Config{
		ConfigBase: tools.ConfigBase{Name: "err_tool", Description: "Error test"},
		Type:       "cloud-gemini-data-analytics-query",
		Source:     "gda",
		Location:   "us-central1",
	}).Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	const leakedStack = "com.example.backend.InternalStatusException"
	const leakedDetail = "internal_debug_detail=trace-123 project_number: 1234567890"
	const leakedPSCHost = "psc-internal-10-0-0-42.private.internal:443"

	wrapWithDebugInfo := func(code grpccodes.Code, msg string) error {
		mt, err := protoregistry.GlobalTypes.FindMessageByName("google.rpc.DebugInfo")
		if err != nil {
			t.Fatalf("FindMessageByName(google.rpc.DebugInfo): %v", err)
		}
		dbg := mt.New()
		desc := dbg.Descriptor()
		stackList := dbg.Mutable(desc.Fields().ByName("stack_entries")).List()
		stackList.Append(protoreflect.ValueOfString(leakedStack))
		stackList.Append(protoreflect.ValueOfString("at org.example.Service.call(Service.java:42)"))
		dbg.Set(desc.Fields().ByName("detail"), protoreflect.ValueOfString(leakedDetail))
		st, err := status.New(code, msg).WithDetails(protoadapt.MessageV1Of(dbg.Interface()))
		if err != nil {
			t.Fatalf("WithDetails: %v", err)
		}
		apiErr, ok := apierror.ParseError(st.Err(), true)
		if !ok {
			t.Fatalf("expected apierror.ParseError to parse gRPC status")
		}
		// Sanity-check that raw apierror.Error() WOULD have leaked DebugInfo.
		if !strings.Contains(apiErr.Error(), leakedStack) || !strings.Contains(apiErr.Error(), leakedDetail) {
			t.Fatalf("expected raw apiErr.Error() to contain DebugInfo, got: %s", apiErr.Error())
		}
		return apiErr
	}

	tcs := []struct {
		name         string
		err          error
		wantCategory util.ErrorCategory
		wantCode     int
		wantSubstr   []string
	}{
		{
			name:         "Unauthenticated maps to 401 ClientServerError without DebugInfo leak",
			err:          wrapWithDebugInfo(grpccodes.Unauthenticated, "invalid OAuth token"),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusUnauthorized,
			wantSubstr:   []string{"Unauthenticated", "invalid OAuth token"},
		},
		{
			name:         "PermissionDenied maps to 403 ClientServerError without DebugInfo leak",
			err:          wrapWithDebugInfo(grpccodes.PermissionDenied, "caller lacks geminidataanalytics.locations.queryData"),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusForbidden,
			wantSubstr:   []string{"PermissionDenied", "caller lacks geminidataanalytics.locations.queryData"},
		},
		{
			name:         "ResourceExhausted maps to recoverable AgentError without DebugInfo leak",
			err:          wrapWithDebugInfo(grpccodes.ResourceExhausted, "ExecuteSql requests per minute quota exceeded"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"ResourceExhausted", "ExecuteSql requests per minute quota exceeded"},
		},
		{
			name:         "InvalidArgument maps to clean AgentError preserving code",
			err:          wrapWithDebugInfo(grpccodes.InvalidArgument, "table foo does not exist"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"InvalidArgument", "table foo does not exist"},
		},
		{
			name:         "FailedPrecondition maps to clean AgentError preserving code",
			err:          wrapWithDebugInfo(grpccodes.FailedPrecondition, "IAM authentication not enabled"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"FailedPrecondition", "IAM authentication not enabled"},
		},
		{
			name:         "NotFound maps to clean AgentError preserving code",
			err:          wrapWithDebugInfo(grpccodes.NotFound, "context set not found"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"NotFound", "context set not found"},
		},
		{
			name:         "AlreadyExists maps to clean AgentError preserving code",
			err:          wrapWithDebugInfo(grpccodes.AlreadyExists, "duplicate alias"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"AlreadyExists", "duplicate alias"},
		},
		{
			name:         "OutOfRange maps to clean AgentError preserving code",
			err:          wrapWithDebugInfo(grpccodes.OutOfRange, "offset out of bounds"),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"OutOfRange", "offset out of bounds"},
		},
		{
			name:         "wrapped apierror strips DebugInfo via errors.As",
			err:          fmt.Errorf("outer wrap: %w", wrapWithDebugInfo(grpccodes.InvalidArgument, "bad filter expression")),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"InvalidArgument", "bad filter expression"},
		},
		{
			name:         "Internal maps to sanitized 500 ClientServerError without DebugInfo leak",
			err:          wrapWithDebugInfo(grpccodes.Internal, "internal backend stack "+leakedPSCHost),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusInternalServerError,
			wantSubstr:   []string{"Internal"},
		},
		{
			name:         "Unavailable maps to sanitized 503 ClientServerError",
			err:          wrapWithDebugInfo(grpccodes.Unavailable, "dial tcp "+leakedPSCHost+": connection refused"),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusServiceUnavailable,
			wantSubstr:   []string{"Unavailable"},
		},
		{
			name:         "DeadlineExceeded maps to sanitized 504 ClientServerError",
			err:          wrapWithDebugInfo(grpccodes.DeadlineExceeded, "context deadline exceeded at "+leakedPSCHost),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusGatewayTimeout,
			wantSubstr:   []string{"DeadlineExceeded"},
		},
		{
			name:         "Canceled maps to sanitized 503 ClientServerError",
			err:          status.Error(grpccodes.Canceled, "client canceled"),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusServiceUnavailable,
			wantSubstr:   []string{"Canceled"},
		},
		{
			name:         "Unknown maps to sanitized 500 ClientServerError",
			err:          status.Error(grpccodes.Unknown, "raw transport error "+leakedPSCHost),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusInternalServerError,
			wantSubstr:   []string{"Unknown"},
		},
		{
			name:         "plain gRPC status with empty message falls back to code name",
			err:          status.Error(grpccodes.NotFound, "   "),
			wantCategory: util.CategoryAgent,
			wantSubstr:   []string{"NotFound"},
		},
		{
			name:         "plain gRPC status without apierror wrapper",
			err:          status.Error(grpccodes.PermissionDenied, "plain denied"),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusForbidden,
			wantSubstr:   []string{"PermissionDenied", "plain denied"},
		},
		{
			name:         "non-gRPC dial error maps to sanitized 502 ClientServerError without leaking hostnames",
			err:          fmt.Errorf("failed to create OAuth DataChatClient: dial tcp %s: i/o timeout", leakedPSCHost),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusBadGateway,
			wantSubstr:   []string{"backend connection failed"},
		},
		{
			name:         "wrapped context.DeadlineExceeded maps to 504 ClientServerError",
			err:          fmt.Errorf("call to %s failed: %w", leakedPSCHost, context.DeadlineExceeded),
			wantCategory: util.CategoryServer,
			wantCode:     http.StatusGatewayTimeout,
			wantSubstr:   []string{"timed out"},
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := &capturingSource{
				projectID: "p",
				runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
					return nil, tc.err
				},
			}
			_, tbErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "test"}}, "")
			if tbErr == nil {
				t.Fatal("expected ToolboxError, got nil")
			}
			if tbErr.Category() != tc.wantCategory {
				t.Fatalf("Category() = %s, want %s (err=%v)", tbErr.Category(), tc.wantCategory, tbErr)
			}
			if tc.wantCategory == util.CategoryServer {
				var csErr *util.ClientServerError
				if !errors.As(tbErr, &csErr) || csErr.Code != tc.wantCode {
					t.Fatalf("expected ClientServerError(%d), got %T (%v)", tc.wantCode, tbErr, tbErr)
				}
			}
			errStr := tbErr.Error()
			for _, sub := range tc.wantSubstr {
				if !strings.Contains(errStr, sub) {
					t.Fatalf("error %q missing expected substring %q", errStr, sub)
				}
			}
			if strings.Contains(errStr, leakedStack) || strings.Contains(errStr, leakedDetail) || strings.Contains(errStr, leakedPSCHost) || strings.Contains(errStr, "DebugInfo") {
				t.Fatalf("error leaked internal DebugInfo/stack/host detail: %s", errStr)
			}
		})
	}

	t.Run("empty Bearer token returns 401 ClientServerError", func(t *testing.T) {
		t.Parallel()
		var called atomic.Int32
		src := &capturingSource{
			projectID:      "p",
			useClientOAuth: true,
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				called.Add(1)
				return &geminidataanalyticspb.QueryDataResponse{}, nil
			},
		}
		_, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, tools.AccessToken("Bearer   "))
		var csErr *util.ClientServerError
		if !errors.As(invokeErr, &csErr) || csErr.Code != http.StatusUnauthorized {
			t.Fatalf("expected ClientServerError(401), got %T (%v)", invokeErr, invokeErr)
		}
		if called.Load() != 0 {
			t.Fatalf("RunQuery was called %d times on empty bearer token", called.Load())
		}
	})
}

func TestStripEmptyAgentContextReference(t *testing.T) {
	t.Parallel()
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	const wantID = "projects/p/locations/us-east1/contextSets/cs1"

	tcs := []struct {
		name         string
		refFieldYAML string
		getCtxRef    func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference
	}{
		{
			name:         "alloydb",
			refFieldYAML: "alloydb",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetAlloydb().GetAgentContextReference()
			},
		},
		{
			name:         "cloudSql",
			refFieldYAML: "cloudSqlReference",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetCloudSqlReference().GetAgentContextReference()
			},
		},
		{
			name:         "spanner",
			refFieldYAML: "spannerReference",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetSpannerReference().GetAgentContextReference()
			},
		},
		{
			name:         "bigtable",
			refFieldYAML: "bigtableReference",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetBigtableReference().GetAgentContextReference()
			},
		},
		{
			name:         "firestore",
			refFieldYAML: "firestoreReference",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetFirestoreReference().GetAgentContextReference()
			},
		},
		{
			name:         "bigquery",
			refFieldYAML: "bq",
			getCtxRef: func(qdc *geminidataanalyticspb.QueryDataContext) *geminidataanalyticspb.AgentContextReference {
				return qdc.GetDatasourceReferences().GetBq().GetAgentContextReference()
			},
		},
	}

	variants := []struct {
		suffix       string
		contextSetID string
		wantStripped bool
	}{
		{suffix: "empty_stripped", contextSetID: "", wantStripped: true},
		{suffix: "whitespace_stripped", contextSetID: "   ", wantStripped: true},
		{suffix: "non_empty_preserved", contextSetID: wantID, wantStripped: false},
	}

	for _, tc := range tcs {
		tc := tc
		for _, v := range variants {
			v := v
			t.Run(tc.name+"_"+v.suffix, func(t *testing.T) {
				t.Parallel()
				yamlIn := fmt.Sprintf(`
				kind: tool
				name: test-gda-tool
				type: cloud-gemini-data-analytics-query
				source: gda-api-source
				description: Test Description
				location: us-central1
				context:
					datasourceReferences:
						%s:
							agentContextReference:
								contextSetId: %q
				`, tc.refFieldYAML, v.contextSetID)

				_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(yamlIn))
				if err != nil {
					t.Fatalf("unable to unmarshal: %v", err)
				}
				cfg, ok := got["test-gda-tool"].(cloudgdatool.Config)
				if !ok {
					t.Fatalf("unexpected tool config type %T", got["test-gda-tool"])
				}
				gotRef := tc.getCtxRef(cfg.Context.QueryDataContext)
				if v.wantStripped {
					if gotRef != nil {
						t.Fatalf("expected empty AgentContextReference to be stripped for %s, got %+v", tc.name, gotRef)
					}
				} else if gotRef.GetContextSetId() != wantID {
					t.Fatalf("got contextSetId %q, want %q", gotRef.GetContextSetId(), wantID)
				}
			})
		}
	}
}
