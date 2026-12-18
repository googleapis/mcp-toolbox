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
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got, cmpopts.IgnoreUnexported(
				geminidataanalyticspb.QueryDataContext{},
				geminidataanalyticspb.DatasourceReferences{},
				geminidataanalyticspb.SpannerReference{},
				geminidataanalyticspb.SpannerDatabaseReference{},
				geminidataanalyticspb.AgentContextReference{},
				geminidataanalyticspb.GenerationOptions{},
				geminidataanalyticspb.DatasourceReferences_SpannerReference{},
			)) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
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
	err            error
	called         int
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
	f.called++
	if f.err != nil {
		return nil, f.err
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

func TestInvokeErrorHandling(t *testing.T) {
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

	t.Run("RunQuery gRPC error delegates to ProcessGcpErrorWithContext and logs raw error", func(t *testing.T) {
		t.Parallel()
		const secretHost = "psc-internal-10-0-0-42.private.internal:443"
		var outBuf, errBuf bytes.Buffer
		logger, err := log.NewStdLogger(&outBuf, &errBuf, "debug")
		if err != nil {
			t.Fatalf("NewStdLogger: %v", err)
		}
		ctx := util.WithLogger(context.Background(), logger)
		src := &fakeSource{
			projectID: "p",
			err:       status.Error(grpccodes.Internal, "panic at "+secretHost),
		}

		_, tbErr := tool.Invoke(ctx, src, parameters.ParamValues{{Name: "query", Value: "test"}}, "")
		var csErr *util.ClientServerError
		if !errors.As(tbErr, &csErr) || csErr.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 ClientServerError, got %T (%v)", tbErr, tbErr)
		}
		if strings.Contains(tbErr.Error(), secretHost) {
			t.Fatalf("sanitized error leaked backend host: %s", tbErr.Error())
		}
		if !strings.Contains(outBuf.String()+errBuf.String(), secretHost) {
			t.Fatalf("expected raw error in server logs, got %q", outBuf.String()+errBuf.String())
		}
	})

	t.Run("blank Bearer tokens return 401 ClientServerError without calling RunQuery", func(t *testing.T) {
		t.Parallel()
		for _, tok := range []tools.AccessToken{"Bearer ", "Bearer \t", "Bearer   "} {
			src := &fakeSource{
				projectID:      "p",
				useClientOAuth: true,
			}
			_, invokeErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "events"}}, tok)
			var csErr *util.ClientServerError
			if !errors.As(invokeErr, &csErr) || csErr.Code != http.StatusUnauthorized {
				t.Fatalf("token %q: expected 401 ClientServerError, got %T (%v)", tok, invokeErr, invokeErr)
			}
			if src.called != 0 {
				t.Fatalf("token %q: RunQuery called %d times", tok, src.called)
			}
		}
	})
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
