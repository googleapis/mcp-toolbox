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
	"fmt"
	"testing"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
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

func TestMaxResultsTruncation(t *testing.T) {
	t.Parallel()

	makeResp := func(n int) *geminidataanalyticspb.QueryDataResponse {
		rows := make([]*geminidataanalyticspb.ExecutedQueryResult_Row, n)
		for i := range rows {
			rows[i] = &geminidataanalyticspb.ExecutedQueryResult_Row{
				Values: []*geminidataanalyticspb.ExecutedQueryResult_Value{
					{Value: fmt.Sprintf("row-%d", i)},
				},
			}
		}
		return &geminidataanalyticspb.QueryDataResponse{
			GeneratedQuery: "SELECT id FROM events",
			QueryResult: &geminidataanalyticspb.ExecutedQueryResult{
				Columns:       []*geminidataanalyticspb.ExecutedQueryResult_Column{{Name: "id", Type: "STRING"}},
				Rows:          rows,
				TotalRowCount: 500,
			},
			TokenUsage: &geminidataanalyticspb.TokenUsage{
				InputTokenCount:  120,
				OutputTokenCount: 45,
			},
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
		cfg := baseCfg(-1)
		if _, err := cfg.Initialize(context.Background()); err == nil {
			t.Fatal("expected negative maxResults to fail Initialize")
		}
	})

	t.Run("default maxResults 0 returns all rows without truncation", func(t *testing.T) {
		t.Parallel()
		orig := makeResp(10)
		tool, err := baseCfg(0).Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				return orig, nil
			},
		}
		resAny, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, "")
		if invokeErr != nil {
			t.Fatalf("Invoke: %v", invokeErr)
		}
		got := resAny.(*geminidataanalyticspb.QueryDataResponse)
		if len(got.GetQueryResult().GetRows()) != 10 || got.GetQueryResult().GetPartialResult() {
			t.Fatalf("unexpected result with maxResults=0: len=%d partial=%v", len(got.GetQueryResult().GetRows()), got.GetQueryResult().GetPartialResult())
		}
	})

	t.Run("positive maxResults clones response, slices rows, sets PartialResult, preserves proto fields", func(t *testing.T) {
		t.Parallel()
		orig := makeResp(10)
		tool, err := baseCfg(3).Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				return orig, nil
			},
		}
		resAny, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, "")
		if invokeErr != nil {
			t.Fatalf("Invoke: %v", invokeErr)
		}
		got := resAny.(*geminidataanalyticspb.QueryDataResponse)
		if len(got.GetQueryResult().GetRows()) != 3 {
			t.Fatalf("got %d rows, want 3", len(got.GetQueryResult().GetRows()))
		}
		if !got.GetQueryResult().GetPartialResult() {
			t.Fatal("expected PartialResult=true after maxResults truncation")
		}
		if got.GetQueryResult().GetTotalRowCount() != 500 {
			t.Fatalf("TotalRowCount = %d, want 500", got.GetQueryResult().GetTotalRowCount())
		}
		if got.GetTokenUsage().GetInputTokenCount() != 120 || got.GetTokenUsage().GetOutputTokenCount() != 45 {
			t.Fatalf("TokenUsage not preserved: %+v", got.GetTokenUsage())
		}
		// Ensure original response proto was not mutated in place.
		if len(orig.GetQueryResult().GetRows()) != 10 || orig.GetQueryResult().GetPartialResult() {
			t.Fatalf("original QueryDataResponse was mutated in place")
		}
	})

	t.Run("len(Rows) == maxResults returns without truncation", func(t *testing.T) {
		t.Parallel()
		orig := makeResp(5)
		tool, err := baseCfg(5).Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				return orig, nil
			},
		}
		resAny, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, "")
		if invokeErr != nil {
			t.Fatalf("Invoke: %v", invokeErr)
		}
		got := resAny.(*geminidataanalyticspb.QueryDataResponse)
		if len(got.GetQueryResult().GetRows()) != 5 || got.GetQueryResult().GetPartialResult() {
			t.Fatalf("expected untrimmed 5 rows with PartialResult=false, got len=%d partial=%v", len(got.GetQueryResult().GetRows()), got.GetQueryResult().GetPartialResult())
		}
	})

	t.Run("QueryResult nil returns safely", func(t *testing.T) {
		t.Parallel()
		tool, err := baseCfg(3).Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				return &geminidataanalyticspb.QueryDataResponse{DisambiguationQuestion: []string{"which table?"}}, nil
			},
		}
		resAny, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, "")
		if invokeErr != nil {
			t.Fatalf("Invoke: %v", invokeErr)
		}
		got := resAny.(*geminidataanalyticspb.QueryDataResponse)
		if got.GetQueryResult() != nil || len(got.GetDisambiguationQuestion()) != 1 {
			t.Fatalf("unexpected response: %+v", got)
		}
	})

	t.Run("backfills TotalRowCount when backend omitted it before truncation", func(t *testing.T) {
		t.Parallel()
		orig := makeResp(8)
		orig.QueryResult.TotalRowCount = 0
		orig.QueryResult.PartialResult = false
		tool, err := baseCfg(3).Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				return orig, nil
			},
		}
		resAny, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, "")
		if invokeErr != nil {
			t.Fatalf("Invoke: %v", invokeErr)
		}
		got := resAny.(*geminidataanalyticspb.QueryDataResponse)
		if len(got.GetQueryResult().GetRows()) != 3 || !got.GetQueryResult().GetPartialResult() {
			t.Fatalf("expected 3 rows with PartialResult=true, got len=%d partial=%v", len(got.GetQueryResult().GetRows()), got.GetQueryResult().GetPartialResult())
		}
		if got.GetQueryResult().GetTotalRowCount() != 8 {
			t.Fatalf("TotalRowCount = %d, want 8", got.GetQueryResult().GetTotalRowCount())
		}
	})

	t.Run("parses maxResults from YAML", func(t *testing.T) {
		t.Parallel()
		ctx, err := testutils.ContextWithNewLogger()
		if err != nil {
			t.Fatalf("ContextWithNewLogger: %v", err)
		}
		in := `
		kind: tool
		name: capped_qd
		type: cloud-gemini-data-analytics-query
		source: my-gda
		location: us-central1
		description: Capped query
		maxResults: 25
		context:
			datasourceReferences:
				bigtableReference:
					databaseReference:
						projectId: p
						instanceId: i
		`
		_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(in))
		if err != nil {
			t.Fatalf("UnmarshalPrimitiveConfig: %v", err)
		}
		cfg := got["capped_qd"].(cloudgdatool.Config)
		if cfg.MaxResults != 25 {
			t.Fatalf("MaxResults = %d, want 25", cfg.MaxResults)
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
