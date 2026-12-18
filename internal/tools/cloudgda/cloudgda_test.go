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
	"sync"
	"sync/atomic"
	"testing"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	t.Parallel()
	tcs := []struct {
		desc  string
		in    string
		want  server.ToolConfigs
		check func(t *testing.T, cfg cloudgdatool.Config)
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
		{
			desc: "with maxResults",
			in: `
			kind: tool
			name: capped_qd
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Capped query
			maxResults: 25
			context:
				datasourceReferences:
					spannerReference:
						databaseReference:
							projectId: p
							instanceId: i
							databaseId: d
			`,
			want: map[string]tools.ToolConfig{
				"capped_qd": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "capped_qd",
						Description:  "Capped query",
						AuthRequired: []string{},
					},
					Type:       "cloud-gemini-data-analytics-query",
					Source:     "my-gda",
					Location:   "us-central1",
					MaxResults: 25,
					Context: &cloudgdatool.QueryDataContext{
						QueryDataContext: &geminidataanalyticspb.QueryDataContext{
							DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
								References: &geminidataanalyticspb.DatasourceReferences_SpannerReference{
									SpannerReference: &geminidataanalyticspb.SpannerReference{
										DatabaseReference: &geminidataanalyticspb.SpannerDatabaseReference{
											ProjectId:  "p",
											InstanceId: "i",
											DatabaseId: "d",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			desc: "static list PSV and dynamic authServices psvParameters",
			in: `
			kind: tool
			name: query_user_invoices
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query user invoices
			context:
				parameterizedSecureViewParameters:
					parameters:
						- key: app_env
						  value: prod
			psvParameters:
				- name: app_user_id
				  type: string
				  description: Verified user ID
				  authServices:
					- name: test_oidc_auth
					  field: sub
			`,
			want: map[string]tools.ToolConfig{
				"query_user_invoices": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_user_invoices",
						Description:  "Query user invoices",
						AuthRequired: []string{},
					},
					Type:     "cloud-gemini-data-analytics-query",
					Source:   "my-gda",
					Location: "us-central1",
					Context: &cloudgdatool.QueryDataContext{
						QueryDataContext: &geminidataanalyticspb.QueryDataContext{
							ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
								Parameters: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
									{Key: "app_env", Value: "prod"},
								},
							},
						},
					},
					PSVParameters: parameters.Parameters{
						&parameters.StringParameter{
							CommonParameter: parameters.CommonParameter{
								Name: "app_user_id",
								Type: parameters.TypeString,
								Desc: "Verified user ID",
								AuthServices: []parameters.ParamAuthService{
									{Name: "test_oidc_auth", Field: "sub"},
								},
							},
						},
					},
				},
			},
			check: func(t *testing.T, cfg cloudgdatool.Config) {
				tool, err := cfg.Initialize(context.Background())
				if err != nil {
					t.Fatalf("Initialize failed: %v", err)
				}
				if tool.HasSecureParams() {
					t.Fatalf("expected HasSecureParams() == false for authServices-only PSV")
				}
				m, err := tool.Manifest(&fakeSource{})
				if err != nil {
					t.Fatalf("Manifest failed: %v", err)
				}
				sm := tool.StaticManifest()
				if len(m.Parameters) != 2 || len(sm.Parameters) != 2 {
					t.Fatalf("expected 2 manifest parameters (query + app_user_id), got manifest=%d static=%d", len(m.Parameters), len(sm.Parameters))
				}
				if m.Parameters[0].Name != "query" || m.Parameters[1].Name != "app_user_id" || len(m.Parameters[1].AuthServices) != 1 {
					t.Fatalf("unexpected manifest parameters: %+v", m.Parameters)
				}
			},
		},
		{
			desc: "secure true psvParameter",
			in: `
			kind: tool
			name: query_csql_pg
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Cloud SQL PG
			context: {}
			psvParameters:
				- name: app_tenant_id
				  type: integer
				  description: Secure tenant ID
				  secure: true
			`,
			want: map[string]tools.ToolConfig{
				"query_csql_pg": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_csql_pg",
						Description:  "Query Cloud SQL PG",
						AuthRequired: []string{},
					},
					Type:     "cloud-gemini-data-analytics-query",
					Source:   "my-gda",
					Location: "us-central1",
					Context:  &cloudgdatool.QueryDataContext{QueryDataContext: &geminidataanalyticspb.QueryDataContext{}},
					PSVParameters: parameters.Parameters{
						&parameters.IntParameter{
							CommonParameter: parameters.CommonParameter{
								Name:   "app_tenant_id",
								Type:   parameters.TypeInt,
								Desc:   "Secure tenant ID",
								Secure: true,
							},
						},
					},
				},
			},
			check: func(t *testing.T, cfg cloudgdatool.Config) {
				tool, err := cfg.Initialize(context.Background())
				if err != nil {
					t.Fatalf("Initialize failed: %v", err)
				}
				if !tool.HasSecureParams() {
					t.Fatalf("expected HasSecureParams() == true")
				}
			},
		},
	}
	ignoreUnexported := cmpopts.IgnoreUnexported(
		geminidataanalyticspb.QueryDataContext{},
		geminidataanalyticspb.DatasourceReferences{},
		geminidataanalyticspb.SpannerReference{},
		geminidataanalyticspb.SpannerDatabaseReference{},
		geminidataanalyticspb.AgentContextReference{},
		geminidataanalyticspb.ParameterizedSecureViewParameters{},
		geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{},
		geminidataanalyticspb.GenerationOptions{},
		geminidataanalyticspb.DatasourceReferences_SpannerReference{},
	)
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got, ignoreUnexported); diff != "" {
				t.Fatalf("incorrect parse (-want +got):\n%s", diff)
			}
			if tc.check != nil {
				for _, toolCfg := range got {
					tc.check(t, toolCfg.(cloudgdatool.Config))
				}
			}
		})
	}

	t.Run("negative maxResults rejected during YAML decode", func(t *testing.T) {
		t.Parallel()
		in := `
		kind: tool
		name: bad_cap_qd
		type: cloud-gemini-data-analytics-query
		source: my-gda
		location: us-central1
		description: Invalid cap
		maxResults: -1
		context: {}
		`
		if _, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(in)); err == nil {
			t.Fatal("expected negative maxResults to fail YAML validation")
		}
	})
}

// fakeSource implements the compatibleSource interface for testing.
type fakeSource struct {
	projectID      string
	useClientOAuth bool
	expectedQuery  string
	expectedParent string
	response       *geminidataanalyticspb.QueryDataResponse
	runQueryFn     func(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error)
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
	if f.runQueryFn != nil {
		return f.runQueryFn(ctx, token, req)
	}
	if f.expectedQuery != "" && req.Prompt != f.expectedQuery {
		return nil, fmt.Errorf("unexpected query: got %q, want %q", req.Prompt, f.expectedQuery)
	}
	if f.expectedParent != "" && req.Parent != f.expectedParent {
		return nil, fmt.Errorf("unexpected parent: got %q, want %q", req.Parent, f.expectedParent)
	}
	// Basic validation of context/options could be added here if needed,
	// but the test case mainly checks if they are passed correctly via successful invocation.

	return f.response, nil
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

func TestMaxResultsTruncation(t *testing.T) {
	t.Parallel()

	makeResp := func(n int, totalRowCount int64, partial bool) *geminidataanalyticspb.QueryDataResponse {
		rows := make([]*geminidataanalyticspb.ExecutedQueryResult_Row, n)
		for i := range rows {
			rows[i] = &geminidataanalyticspb.ExecutedQueryResult_Row{
				Values: []*geminidataanalyticspb.ExecutedQueryResult_Value{
					{Value: fmt.Sprintf("row-%d", i)},
				},
			}
		}
		return &geminidataanalyticspb.QueryDataResponse{
			QueryResult: &geminidataanalyticspb.ExecutedQueryResult{
				Rows:          rows,
				TotalRowCount: totalRowCount,
				PartialResult: partial,
			},
			TokenUsage: &geminidataanalyticspb.TokenUsage{InputTokenCount: 120, OutputTokenCount: 45},
		}
	}

	baseCfg := func(maxResults int) cloudgdatool.Config {
		return cloudgdatool.Config{
			ConfigBase: tools.ConfigBase{Name: "cap_tool", Description: "Analyze events"},
			Type:       "cloud-gemini-data-analytics-query",
			Source:     "gda",
			Location:   "us-central1",
			MaxResults: maxResults,
		}
	}

	t.Run("negative maxResults rejected at Initialize", func(t *testing.T) {
		t.Parallel()
		if _, err := baseCfg(-1).Initialize(context.Background()); err == nil {
			t.Fatal("expected negative maxResults to fail Initialize")
		}
	})

	tcs := []struct {
		name              string
		maxResults        int
		resp              *geminidataanalyticspb.QueryDataResponse
		wantNilResult     bool
		wantRows          int
		wantPartial       bool
		wantTotalRowCount int64
	}{
		{
			name:              "default maxResults 0 returns all rows without truncation",
			maxResults:        0,
			resp:              makeResp(10, 10, false),
			wantRows:          10,
			wantPartial:       false,
			wantTotalRowCount: 10,
		},
		{
			name:              "positive maxResults slices first N rows, sets PartialResult, preserves proto fields",
			maxResults:        3,
			resp:              makeResp(10, 500, true),
			wantRows:          3,
			wantPartial:       true,
			wantTotalRowCount: 500,
		},
		{
			name:              "len(Rows) == maxResults returns without truncation",
			maxResults:        5,
			resp:              makeResp(5, 5, false),
			wantRows:          5,
			wantPartial:       false,
			wantTotalRowCount: 5,
		},
		{
			name:          "QueryResult nil returns safely",
			maxResults:    3,
			resp:          &geminidataanalyticspb.QueryDataResponse{DisambiguationQuestion: []string{"which table?"}},
			wantNilResult: true,
		},
		{
			name:              "backfills TotalRowCount when backend omitted it before truncation",
			maxResults:        3,
			resp:              makeResp(8, 0, false),
			wantRows:          3,
			wantPartial:       true,
			wantTotalRowCount: 8,
		},
		{
			name:              "does not fabricate TotalRowCount when backend already returned PartialResult true",
			maxResults:        3,
			resp:              makeResp(8, 0, true),
			wantRows:          3,
			wantPartial:       true,
			wantTotalRowCount: 0,
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tool, err := baseCfg(tc.maxResults).Initialize(context.Background())
			if err != nil {
				t.Fatalf("Initialize: %v", err)
			}
			origRows := len(tc.resp.GetQueryResult().GetRows())
			origPartial := tc.resp.GetQueryResult().GetPartialResult()

			resAny, invokeErr := tool.Invoke(
				context.Background(),
				&fakeSource{projectID: "p", response: tc.resp},
				parameters.ParamValues{{Name: "query", Value: "events"}},
				"",
			)
			if invokeErr != nil {
				t.Fatalf("Invoke: %v", invokeErr)
			}
			got := resAny.(*geminidataanalyticspb.QueryDataResponse)
			if tc.wantNilResult {
				if got.GetQueryResult() != nil || len(got.GetDisambiguationQuestion()) != 1 {
					t.Fatalf("unexpected response: %+v", got)
				}
				return
			}
			qr := got.GetQueryResult()
			if len(qr.GetRows()) != tc.wantRows {
				t.Fatalf("got %d rows, want %d", len(qr.GetRows()), tc.wantRows)
			}
			for i, row := range qr.GetRows() {
				if wantVal := fmt.Sprintf("row-%d", i); row.GetValues()[0].GetValue() != wantVal {
					t.Fatalf("row[%d] = %q, want %q", i, row.GetValues()[0].GetValue(), wantVal)
				}
			}
			if qr.GetPartialResult() != tc.wantPartial {
				t.Fatalf("PartialResult = %v, want %v", qr.GetPartialResult(), tc.wantPartial)
			}
			if qr.GetTotalRowCount() != tc.wantTotalRowCount {
				t.Fatalf("TotalRowCount = %d, want %d", qr.GetTotalRowCount(), tc.wantTotalRowCount)
			}
			if got.GetTokenUsage().GetInputTokenCount() != 120 || got.GetTokenUsage().GetOutputTokenCount() != 45 {
				t.Fatalf("TokenUsage not preserved: %+v", got.GetTokenUsage())
			}
			if len(tc.resp.GetQueryResult().GetRows()) != origRows || tc.resp.GetQueryResult().GetPartialResult() != origPartial {
				t.Fatalf("original QueryDataResponse was mutated in place")
			}
		})
	}
}

func TestPSVStartupSecurityValidation(t *testing.T) {
	t.Parallel()
	reqFalse := false
	reqTrue := true
	authSvc := []parameters.ParamAuthService{{Name: "oidc", Field: "sub"}}

	tcs := []struct {
		name         string
		staticParams []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter
		psvParams    parameters.Parameters
		wantErrPart  string
	}{
		{
			name:         "reject empty static PSV key",
			staticParams: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{{Key: "   ", Value: "v"}},
			wantErrPart:  "static parameterizedSecureViewParameters key must not be empty",
		},
		{
			name:         "reject empty static PSV value",
			staticParams: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{{Key: "region", Value: "   "}},
			wantErrPart:  `static parameterizedSecureViewParameters value for key "region" must not be empty`,
		},
		{
			name: "reject duplicate static PSV keys",
			staticParams: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
				{Key: "static_env", Value: "staging"},
			},
			wantErrPart: "duplicate static parameterizedSecureViewParameters key",
		},
		{
			name:        "reject nil psvParameter",
			psvParams:   parameters.Parameters{nil},
			wantErrPart: "nil parameter",
		},
		{
			name:        "reject collision with static PSV key",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("static_env", "collides", parameters.WithStringAuth(authSvc))},
			wantErrPart: "collides with static parameterizedSecureViewParameters",
		},
		{
			name: "reject embeddedBy on psvParameter",
			psvParams: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:         "app_user_id",
						Type:         parameters.TypeString,
						Desc:         "embedded secret",
						Required:     &reqTrue,
						AuthServices: authSvc,
						EmbeddedBy:   "gemini-embed",
					},
				},
			},
			wantErrPart: "cannot use embeddedBy",
		},
		{
			name: "reject valueFromParam on psvParameter",
			psvParams: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:           "app_user_id",
						Type:           parameters.TypeString,
						Desc:           "indirected",
						Required:       &reqTrue,
						Secure:         true,
						ValueFromParam: "query",
					},
				},
			},
			wantErrPart: "cannot use valueFromParam",
		},
		{
			name:        "reject plain LLM psvParameter without authServices or secure",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("app_user_id", "user id")},
			wantErrPart: "LLM-supplied PSV parameters are prohibited",
		},
		{
			name:        "reject authServices entry with empty name",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("app_user_id", "bad auth", parameters.WithStringAuth([]parameters.ParamAuthService{{Name: "  ", Field: "sub"}}))},
			wantErrPart: "authServices entry with empty name or field",
		},
		{
			name:        "reject authServices entry with empty field",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("app_user_id", "bad auth", parameters.WithStringAuth([]parameters.ParamAuthService{{Name: "oidc", Field: ""}}))},
			wantErrPart: "authServices entry with empty name or field",
		},
		{
			name:        "reject psvParameter with default value",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc), parameters.WithStringDefault("1"))},
			wantErrPart: "must be required with no default value",
		},
		{
			name:        "reject psvParameter with required false",
			psvParams:   parameters.Parameters{parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc), parameters.WithStringRequired(reqFalse))},
			wantErrPart: "must be required with no default value",
		},
		{
			name:        "reject array type psvParameter",
			psvParams:   parameters.Parameters{parameters.NewArrayParameter("app_roles", "roles", parameters.NewStringParameter("item", "role"), parameters.WithArrayAuth(authSvc))},
			wantErrPart: "only scalar types",
		},
		{
			name:        "reject map type psvParameter",
			psvParams:   parameters.Parameters{parameters.NewMapParameter("app_meta", "meta", "string", parameters.WithMapAuth(authSvc))},
			wantErrPart: "only scalar types",
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			staticParams := []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
				{Key: "static_env", Value: "prod"},
			}
			staticParams = append(staticParams, tc.staticParams...)
			cfg := cloudgdatool.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "secure_tool",
					Description: "Query user invoices",
				},
				Type:     "cloud-gemini-data-analytics-query",
				Source:   "gda",
				Location: "us-central1",
				Context: &cloudgdatool.QueryDataContext{
					QueryDataContext: &geminidataanalyticspb.QueryDataContext{
						ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
							Parameters: staticParams,
						},
					},
				},
				PSVParameters: tc.psvParams,
			}
			_, err := cfg.Initialize(context.Background())
			if err == nil {
				t.Fatalf("expected Initialize error containing %q, got nil", tc.wantErrPart)
			}
			if !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrPart)
			}
		})
	}
}

func TestPSVRuntimeInjectionFailClosedAndRaceIsolation(t *testing.T) {
	t.Parallel()
	authSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "sub"}}
	intAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "org_id"}}
	floatAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "rate"}}
	boolAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "is_admin"}}

	cfg := cloudgdatool.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "query_user_invoices",
			Description: "Query user invoices",
		},
		Type:     "cloud-gemini-data-analytics-query",
		Source:   "gda",
		Location: "us-central1",
		Context: &cloudgdatool.QueryDataContext{
			QueryDataContext: &geminidataanalyticspb.QueryDataContext{
				ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
					Parameters: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
						{Key: "app_env", Value: "prod"},
					},
				},
			},
		},
		PSVParameters: parameters.Parameters{
			parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc)),
			parameters.NewIntParameter("app_org_id", "org id", parameters.WithIntAuth(intAuthSvc)),
			parameters.NewFloatParameter("app_rate", "rate", parameters.WithFloatAuth(floatAuthSvc)),
			parameters.NewBooleanParameter("app_admin", "is admin", parameters.WithBooleanAuth(boolAuthSvc)),
		},
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	t.Run("static plus dynamic merge, ignores LLM spoof via ParseParams", func(t *testing.T) {
		var gotReq *geminidataanalyticspb.QueryDataRequest
		src := &fakeSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				gotReq = req
				return &geminidataanalyticspb.QueryDataResponse{GeneratedQuery: "SELECT 1"}, nil
			},
		}

		toolParams, err := tool.GetParameters(src)
		if err != nil {
			t.Fatalf("GetParameters: %v", err)
		}
		parsed, err := parameters.ParseParams(
			toolParams,
			map[string]any{"query": "my invoices", "app_user_id": "3", "app_org_id": 999, "app_rate": 0.99, "app_admin": true},
			map[string]map[string]any{"test_oidc_auth": {"sub": "1", "org_id": 42, "rate": 1.25, "is_admin": false}},
		)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}

		if _, invokeErr := tool.Invoke(context.Background(), src, parsed, ""); invokeErr != nil {
			t.Fatalf("Invoke failed: %v", invokeErr)
		}
		if gotReq == nil {
			t.Fatal("RunQuery was not called")
		}
		psvs := gotReq.GetContext().GetParameterizedSecureViewParameters().GetParameters()
		want := map[string]string{
			"app_env":     "prod",
			"app_user_id": "1",
			"app_org_id":  "42",
			"app_rate":    "1.25",
			"app_admin":   "false",
		}
		if len(psvs) != len(want) {
			t.Fatalf("got %d PSV params (%v), want %d", len(psvs), psvs, len(want))
		}
		for _, kv := range psvs {
			if want[kv.GetKey()] != kv.GetValue() {
				t.Fatalf("PSV %q = %q, want %q", kv.GetKey(), kv.GetValue(), want[kv.GetKey()])
			}
		}
		if len(cfg.Context.GetParameterizedSecureViewParameters().GetParameters()) != 1 {
			t.Fatalf("shared Config.Context PSV slice was mutated")
		}
	})

	t.Run("missing or empty PSV value fails closed with 400 and never calls RunQuery", func(t *testing.T) {
		var called atomic.Int32
		src := &fakeSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				called.Add(1)
				return &geminidataanalyticspb.QueryDataResponse{}, nil
			},
		}

		badInputs := []struct {
			name   string
			params parameters.ParamValues
		}{
			{name: "missing", params: parameters.ParamValues{{Name: "query", Value: "hi"}}},
			{name: "nil", params: parameters.ParamValues{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: nil}}},
			{name: "empty string", params: parameters.ParamValues{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: ""}}},
			{name: "whitespace string", params: parameters.ParamValues{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: "   "}}},
		}
		for _, tc := range badInputs {
			_, invokeErr := tool.Invoke(context.Background(), src, tc.params, "")
			if invokeErr == nil {
				t.Fatalf("%s: expected fail-closed error, got nil", tc.name)
			}
			var csErr *util.ClientServerError
			if !errors.As(invokeErr, &csErr) || csErr.Code != http.StatusBadRequest {
				t.Fatalf("%s: expected ClientServerError(400), got %T (%v)", tc.name, invokeErr, invokeErr)
			}
		}
		if called.Load() != 0 {
			t.Fatalf("RunQuery was called %d times on fail-closed inputs, want 0", called.Load())
		}
	})

	t.Run("50 concurrent goroutines have zero race or cross-tenant bleed", func(t *testing.T) {
		const workers = 50
		var wg sync.WaitGroup
		errCh := make(chan error, workers)

		for i := 0; i < workers; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				wantUser := fmt.Sprintf("user-%d", i)
				wantOrg := fmt.Sprintf("%d", 1000+i)
				src := &fakeSource{
					projectID: "p",
					runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
						psvMap := make(map[string]string)
						for _, kv := range req.GetContext().GetParameterizedSecureViewParameters().GetParameters() {
							psvMap[kv.GetKey()] = kv.GetValue()
						}
						if psvMap["app_env"] != "prod" || psvMap["app_user_id"] != wantUser || psvMap["app_org_id"] != wantOrg || len(psvMap) != 5 {
							return nil, fmt.Errorf("tenant bleed: got %v, want user=%s org=%s", psvMap, wantUser, wantOrg)
						}
						return &geminidataanalyticspb.QueryDataResponse{GeneratedQuery: "SELECT 1"}, nil
					},
				}
				pv := parameters.ParamValues{
					{Name: "query", Value: fmt.Sprintf("invoices for %s", wantUser)},
					{Name: "app_user_id", Value: wantUser},
					{Name: "app_org_id", Value: 1000 + i},
					{Name: "app_rate", Value: 1.5},
					{Name: "app_admin", Value: false},
				}
				if _, invokeErr := tool.Invoke(context.Background(), src, pv, ""); invokeErr != nil {
					errCh <- invokeErr
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent invocation error: %v", err)
		}
		if got := len(cfg.Context.GetParameterizedSecureViewParameters().GetParameters()); got != 1 {
			t.Fatalf("shared Config.Context mutated after concurrency test: len=%d, want 1", got)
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
