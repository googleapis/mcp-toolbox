// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package bigqueryanalyzecontribution_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	bigqueryapi "cloud.google.com/go/bigquery"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
	bigqueryds "github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigqueryanalyzecontribution"
	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerycommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	bigqueryrestapi "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"
)

func TestParseFromYamlBigQueryAnalyzeContribution(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
            kind: tool
            name: example_tool
            type: bigquery-analyze-contribution
            source: my-instance
            description: some description
            `,
			want: server.ToolConfigs{
				"example_tool": bigqueryanalyzecontribution.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "bigquery-analyze-contribution",
					Source: "my-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

type mockTransport struct {
	roundTrip func(*http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.roundTrip(req)
}

func TestInvoke(t *testing.T) {
	mockClient := &http.Client{
		Transport: &mockTransport{
			roundTrip: func(req *http.Request) (*http.Response, error) {
				// We expect requests to the jobs API (either POST to create, or GET to check status)
				respBody := `{
					"kind": "bigquery#job",
					"jobReference": {
						"projectId": "my-project",
						"jobId": "mock-job-id",
						"location": "US"
					},
					"status": {
						"state": "DONE"
					}
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(respBody)),
				}, nil
			},
		},
	}
	bqClient, err := bigqueryapi.NewClient(context.Background(), "my-project", option.WithHTTPClient(mockClient))
	if err != nil {
		t.Fatalf("failed to create bigquery client: %v", err)
	}

	cfg := bigqueryanalyzecontribution.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "analyze_contribution_tool",
			Description: "Analyze Contribution",
		},
		Type:   "bigquery-analyze-contribution",
		Source: "my-bq-source",
	}
	src := &bigquerycommon.MockSource{Client: bqClient, RunSQLResult: "mocked_analyze_contribution_result"}
	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	analyzeContributionTool, ok := tool.(bigqueryanalyzecontribution.Tool)
	if !ok {
		t.Fatalf("expected bigqueryanalyzecontribution.Tool, got %T", tool)
	}

	tcs := []struct {
		desc               string
		inputData          any
		contributionMetric any
		isTestCol          any
		dimensionIdCols    any
		wantErr            bool
		wantSubstr         string
		wantSQLSub         string
	}{
		{
			desc:               "happy path",
			inputData:          "my_dataset.my_table",
			contributionMetric: "SUM(metric)",
			isTestCol:          "is_test",
			dimensionIdCols:    []any{"dim1", "dim2"},
			wantSQLSub:         "SELECT * FROM ML.GET_INSIGHTS(MODEL contribution_analysis_model_",
		},
		{
			desc:               "SQL injection attempt in dimension_id_cols",
			inputData:          "my_dataset.my_table",
			contributionMetric: "SUM(metric)",
			isTestCol:          "is_test",
			dimensionIdCols:    []any{"dim1", "dim2; drop table x"},
			wantErr:            true,
			wantSubstr:         "invalid column name in 'dimension_id_cols'",
		},
		{
			desc:               "SQL injection attempt in is_test_col",
			inputData:          "my_dataset.my_table",
			contributionMetric: "SUM(metric)",
			isTestCol:          "is_test; drop table x",
			dimensionIdCols:    []any{"dim1"},
			wantErr:            true,
			wantSubstr:         "invalid column name for 'is_test_col'",
		},
		{
			desc:               "single quote in contribution_metric",
			inputData:          "my_dataset.my_table",
			contributionMetric: "SUM('metric')",
			isTestCol:          "is_test",
			dimensionIdCols:    []any{"dim1"},
			wantErr:            true,
			wantSubstr:         "cannot single-quote-escape value containing single quote",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			data := map[string]any{}
			if tc.inputData != nil {
				data["input_data"] = tc.inputData
			}
			if tc.contributionMetric != nil {
				data["contribution_metric"] = tc.contributionMetric
			}
			if tc.isTestCol != nil {
				data["is_test_col"] = tc.isTestCol
			}
			if tc.dimensionIdCols != nil {
				data["dimension_id_cols"] = tc.dimensionIdCols
			}

			params, err := analyzeContributionTool.GetParameters(src)
			if err != nil {
				t.Fatalf("failed to get parameters: %v", err)
			}
			paramVals, err := parameters.ParseParams(params, data, nil)
			if err != nil {
				if tc.wantErr {
					if !strings.Contains(err.Error(), tc.wantSubstr) {
						t.Errorf("expected parse error to contain %q, got %v", tc.wantSubstr, err)
					}
					return
				}
				t.Fatalf("unexpected error parsing parameters: %v", err)
			}

			var outBuf, errBuf bytes.Buffer
			logger, err := log.NewStdLogger(&outBuf, &errBuf, "debug")
			if err != nil {
				t.Fatalf("failed to create debug logger: %v", err)
			}
			ctx := util.WithLogger(context.Background(), logger)

			resp, err := tool.Invoke(ctx, src, paramVals, "")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Errorf("expected error to contain %q, got %v", tc.wantSubstr, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if resp != "mocked_analyze_contribution_result" {
				t.Errorf("unexpected response: got %v", resp)
			}

			if tc.wantSQLSub != "" && !strings.Contains(src.CalledSQL, tc.wantSQLSub) {
				t.Errorf("expected SQL to contain %q, but got:\n%s", tc.wantSQLSub, src.CalledSQL)
			}
			for _, wantLog := range []string{
				"executing `bigquery-analyze-contribution` tool query: CREATE TEMP MODEL",
				"executing `bigquery-analyze-contribution` tool query: SELECT * FROM ML.GET_INSIGHTS",
			} {
				if !strings.Contains(outBuf.String(), wantLog) {
					t.Errorf("expected debug log to contain %q, got %q", wantLog, outBuf.String())
				}
			}
		})
	}
}

func TestInvokeAllowedDatasetsValidation(t *testing.T) {
	// 1. Start httptest Server to mock BigQuery jobs.insert API
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/jobs") {
			var body struct {
				Configuration struct {
					DryRun bool `json:"dryRun"`
					Query  struct {
						Query string `json:"query"`
					} `json:"query"`
				} `json:"configuration"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}

			if body.Configuration.DryRun {
				resp := map[string]any{
					"kind": "bigquery#job",
					"jobReference": map[string]string{
						"projectId": "test-project",
						"jobId":     "mock-job-id",
					},
					"status": map[string]any{
						"state": "DONE",
					},
					"configuration": map[string]any{
						"query": map[string]any{
							"query": body.Configuration.Query.Query,
						},
					},
					"statistics": map[string]any{
						"creationTime": "123456789",
						"startTime":    "123456789",
						"endTime":      "123456789",
						"query": map[string]any{
							"referencedTables": []map[string]any{
								{
									"projectId": "test-project",
									"datasetId": "unauthorized_dataset", // This dataset is NOT in the allowed list!
									"tableId":   "some_table",
								},
							},
						},
					},
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
		}

		http.Error(w, "not implemented", http.StatusNotFound)
	}))
	defer mockServer.Close()

	// 2. Initialize BigQuery client pointing to the mock server
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create context with logger: %v", err)
	}

	bqClient, err := bigqueryapi.NewClient(ctx, "test-project", option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery client: %v", err)
	}

	restService, err := bigqueryrestapi.NewService(ctx, option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery REST service: %v", err)
	}

	// 3. Define mock source that returns this client and allowed datasets configuration
	testSrc := &bigquerycommon.MockSource{
		Client:          bqClient,
		Service:         restService,
		AllowedDatasets: []string{"allowed_dataset"},
	}

	cfg := bigqueryanalyzecontribution.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "analyze_contribution_tool",
			Description: "Analyze Contribution",
		},
		Type:   "bigquery-analyze-contribution",
		Source: "my-bq-source",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	analyzeContributionTool, ok := tool.(bigqueryanalyzecontribution.Tool)
	if !ok {
		t.Fatalf("expected bigqueryanalyzecontribution.Tool, got %T", tool)
	}

	// 4. Set up test cases covering both explicit query and table ID formats
	testCases := []struct {
		name       string
		input      string
		wantErrSub string
	}{
		{
			name:       "query referencing forbidden dataset",
			input:      "SELECT * FROM unauthorized_dataset.some_table",
			wantErrSub: "access to dataset 'test-project.unauthorized_dataset'",
		},
		{
			name:       "table id in forbidden dataset, final SQL validated",
			input:      "unauthorized_dataset.some_table",
			wantErrSub: "access to dataset 'test-project.unauthorized_dataset'",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			data := map[string]any{
				"input_data":          tc.input,
				"contribution_metric": "SUM(metric)",
				"is_test_col":         "is_test",
				"dimension_id_cols":   []any{"dim1"},
			}

			params, err := analyzeContributionTool.GetParameters(testSrc)
			if err != nil {
				t.Fatalf("failed to get parameters: %v", err)
			}
			paramVals, err := parameters.ParseParams(params, data, nil)
			if err != nil {
				t.Fatalf("unexpected error parsing parameters: %v", err)
			}

			_, err = tool.Invoke(ctx, testSrc, paramVals, "")
			if err == nil {
				t.Fatal("expected Invoke to return an error due to out-of-allowlist dataset reference, but got nil")
			}

			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Errorf("expected error to contain %q, got: %v", tc.wantErrSub, err)
			}
		})
	}
}

func TestInvokeProtectedWriteModeCreateSession(t *testing.T) {
	var dryRunReceivedCreateSession bool
	var dryRunReceivedSessionID bool

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tables/") {
			tblType := "TABLE"
			if strings.Contains(r.URL.Path, "authorized_view") {
				tblType = "VIEW"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"type": tblType})
			return
		}
		if strings.Contains(r.URL.Path, "/jobs") {
			if r.Method == http.MethodGet {
				resp := map[string]any{
					"kind": "bigquery#job",
					"jobReference": map[string]string{
						"projectId": "test-project",
						"jobId":     "mock-job-id",
					},
					"status": map[string]any{
						"state": "DONE",
					},
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
			if r.Method == http.MethodPost {
				var body struct {
					Configuration struct {
						DryRun bool `json:"dryRun"`
						Query  struct {
							Query                string `json:"query"`
							CreateSession        bool   `json:"createSession"`
							ConnectionProperties []struct {
								Key   string `json:"key"`
								Value string `json:"value"`
							} `json:"connectionProperties"`
						} `json:"query"`
					} `json:"configuration"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}

				if body.Configuration.DryRun {
					dryRunReceivedCreateSession = body.Configuration.Query.CreateSession
					for _, cp := range body.Configuration.Query.ConnectionProperties {
						if cp.Key == "session_id" {
							dryRunReceivedSessionID = true
						}
					}

					q := body.Configuration.Query.Query
					refDataset := "allowed_dataset"
					if strings.Contains(q, "authorized_view") {
						refDataset = "restricted_base_dataset"
					}
					queryStats := map[string]any{
						"statementType": "SELECT",
						"referencedTables": []map[string]any{
							{
								"projectId": "test-project",
								"datasetId": refDataset,
								"tableId":   "my_table",
							},
						},
					}
					if strings.HasPrefix(q, "CREATE TEMP MODEL ") {
						fields := strings.Fields(q)
						modelName := fields[3]
						queryStats["statementType"] = "CREATE_MODEL"
						queryStats["ddlTargetTable"] = map[string]any{
							"projectId": "test-project",
							"datasetId": "_anon_session_dataset",
							"tableId":   "_01234567_89ab_cdef_0123_456789abcdef_" + modelName,
						}
					}

					resp := map[string]any{
						"kind": "bigquery#job",
						"jobReference": map[string]string{
							"projectId": "test-project",
							"jobId":     "mock-job-id",
						},
						"status": map[string]any{
							"state": "DONE",
						},
						"configuration": map[string]any{
							"query": map[string]any{
								"query": q,
							},
						},
						"statistics": map[string]any{
							"query": queryStats,
						},
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(resp)
					return
				}

				// Actual query execution
				resp := map[string]any{
					"kind": "bigquery#job",
					"jobReference": map[string]string{
						"projectId": "test-project",
						"jobId":     "mock-job-id",
					},
					"status": map[string]any{
						"state": "DONE",
					},
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
		}
		http.Error(w, "not implemented", http.StatusNotFound)
	}))
	defer mockServer.Close()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create context with logger: %v", err)
	}

	bqClient, err := bigqueryapi.NewClient(ctx, "test-project", option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery client: %v", err)
	}

	restService, err := bigqueryrestapi.NewService(ctx, option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery REST service: %v", err)
	}

	testSrc := &bigquerycommon.MockSource{
		Client:          bqClient,
		Service:         restService,
		AllowedDatasets: []string{"allowed_dataset"},
		WriteMode:       "protected",
		RunSQLResult:    "mocked_result",
	}

	cfg := bigqueryanalyzecontribution.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "analyze_contribution_tool",
			Description: "Analyze Contribution",
		},
		Type:   "bigquery-analyze-contribution",
		Source: "my-bq-source",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	analyzeContributionTool, ok := tool.(bigqueryanalyzecontribution.Tool)
	if !ok {
		t.Fatalf("expected bigqueryanalyzecontribution.Tool, got %T", tool)
	}

	inputs := []struct {
		name      string
		inputData string
	}{
		{
			name:      "allowed table ID",
			inputData: "allowed_dataset.my_table",
		},
		{
			name:      "authorized view table ID",
			inputData: "allowed_dataset.authorized_view",
		},
		{
			name:      "query on allowed table",
			inputData: "SELECT * FROM allowed_dataset.my_table",
		},
		{
			name:      "query on authorized view",
			inputData: "SELECT * FROM allowed_dataset.authorized_view",
		},
	}

	for _, tc := range inputs {
		t.Run(tc.name, func(t *testing.T) {
			dryRunReceivedCreateSession = false
			dryRunReceivedSessionID = false

			data := map[string]any{
				"input_data":          tc.inputData,
				"contribution_metric": "SUM(metric)",
				"is_test_col":         "is_test",
				"dimension_id_cols":   []any{"dim1"},
			}

			params, err := analyzeContributionTool.GetParameters(testSrc)
			if err != nil {
				t.Fatalf("failed to get parameters: %v", err)
			}
			paramVals, err := parameters.ParseParams(params, data, nil)
			if err != nil {
				t.Fatalf("unexpected error parsing parameters: %v", err)
			}

			_, err = tool.Invoke(ctx, testSrc, paramVals, "")
			if err != nil {
				t.Fatalf("unexpected error invoking tool: %v", err)
			}

			if dryRunReceivedCreateSession {
				t.Errorf("expected dry-run query createSession to be false in protected mode, got true")
			}
			if !dryRunReceivedSessionID {
				t.Errorf("expected dry-run query to include session_id connection property in protected mode")
			}
		})
	}
}

func TestInvokeMaximumBytesBilled(t *testing.T) {
	type capturedQueryJob struct {
		query              string
		maximumBytesBilled string
		hasMaxBytesField   bool
	}

	var (
		mu           sync.Mutex
		capturedJobs []capturedQueryJob
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/jobs") {
			var payload struct {
				JobReference struct {
					JobID string `json:"jobId"`
				} `json:"jobReference"`
				Configuration struct {
					DryRun bool           `json:"dryRun"`
					Query  map[string]any `json:"query"`
				} `json:"configuration"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}

			q, _ := payload.Configuration.Query["query"].(string)
			rawMax, hasMax := payload.Configuration.Query["maximumBytesBilled"]
			maxStr, _ := rawMax.(string)

			if !payload.Configuration.DryRun {
				mu.Lock()
				capturedJobs = append(capturedJobs, capturedQueryJob{
					query:              q,
					maximumBytesBilled: maxStr,
					hasMaxBytesField:   hasMax,
				})
				mu.Unlock()
			}

			jobID := payload.JobReference.JobID
			if jobID == "" {
				jobID = "mock-job-id"
			}
			resp := map[string]any{
				"kind": "bigquery#job",
				"jobReference": map[string]any{
					"projectId": "test-project",
					"jobId":     jobID,
				},
				"configuration": map[string]any{
					"query": payload.Configuration.Query,
				},
				"status": map[string]any{
					"state": "DONE",
				},
				"statistics": map[string]any{
					"sessionInfo": map[string]any{
						"sessionId": "test-session-id",
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/jobs/") {
			resp := map[string]any{
				"kind": "bigquery#job",
				"jobReference": map[string]any{
					"projectId": "test-project",
					"jobId":     "mock-job-id",
				},
				"configuration": map[string]any{
					"query": map[string]any{
						"query": "SELECT 1",
					},
				},
				"status": map[string]any{
					"state": "DONE",
				},
				"statistics": map[string]any{
					"sessionInfo": map[string]any{
						"sessionId": "test-session-id",
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/queries/") {
			resp := map[string]any{
				"kind":        "bigquery#getQueryResultsResponse",
				"jobComplete": true,
				"jobReference": map[string]any{
					"projectId": "test-project",
					"jobId":     "mock-job-id",
				},
				"totalRows": "1",
				"schema": map[string]any{
					"fields": []map[string]any{
						{"name": "contributors", "type": "STRING", "mode": "NULLABLE"},
					},
				},
				"rows": []map[string]any{
					{
						"f": []map[string]any{
							{"v": "dim1=a"},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		http.Error(w, "not implemented", http.StatusNotFound)
	}))
	defer srv.Close()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create context with logger: %v", err)
	}

	bqClient, err := bigqueryapi.NewClient(ctx, "test-project", option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create BigQuery client: %v", err)
	}
	defer bqClient.Close()

	restService, err := bigqueryrestapi.NewService(ctx, option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create BigQuery REST service: %v", err)
	}

	cfg := bigqueryanalyzecontribution.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "analyze_contribution_tool",
			Description: "Analyze Contribution",
		},
		Type:   "bigquery-analyze-contribution",
		Source: "my-bq-source",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}
	analyzeContributionTool, ok := tool.(bigqueryanalyzecontribution.Tool)
	if !ok {
		t.Fatalf("expected bigqueryanalyzecontribution.Tool, got %T", tool)
	}

	testCases := []struct {
		name               string
		maximumBytesBilled int64
		wantMaxBytesField  bool
		wantMaxBytesValue  string
	}{
		{
			name:               "propagates configured maximumBytesBilled to CREATE TEMP MODEL and ML.GET_INSIGHTS jobs",
			maximumBytesBilled: 104857600,
			wantMaxBytesField:  true,
			wantMaxBytesValue:  "104857600",
		},
		{
			name:               "omits maximumBytesBilled when not configured",
			maximumBytesBilled: 0,
			wantMaxBytesField:  false,
			wantMaxBytesValue:  "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			capturedJobs = nil
			mu.Unlock()

			src := &bigqueryds.Source{
				Config: bigqueryds.Config{
					Name:               "my-bq-source",
					Type:               bigqueryds.SourceType,
					Project:            "test-project",
					WriteMode:          bigqueryds.WriteModeAllowed,
					MaxQueryResultRows: 50,
					MaximumBytesBilled: tc.maximumBytesBilled,
				},
				Client:          bqClient,
				RestService:     restService,
				SessionProvider: func(context.Context) (*bigqueryds.Session, error) { return nil, nil },
			}

			params, err := analyzeContributionTool.GetParameters(src)
			if err != nil {
				t.Fatalf("failed to get parameters: %v", err)
			}
			paramVals, err := parameters.ParseParams(params, map[string]any{
				"input_data":          "my_dataset.my_table",
				"contribution_metric": "SUM(metric)",
				"is_test_col":         "is_test",
				"dimension_id_cols":   []any{"dim1"},
			}, nil)
			if err != nil {
				t.Fatalf("unexpected error parsing parameters: %v", err)
			}

			if _, err := tool.Invoke(ctx, src, paramVals, ""); err != nil {
				t.Fatalf("unexpected error invoking tool: %v", err)
			}

			mu.Lock()
			gotJobs := append([]capturedQueryJob(nil), capturedJobs...)
			mu.Unlock()

			if len(gotJobs) != 2 {
				t.Fatalf("expected 2 query jobs (CREATE TEMP MODEL and ML.GET_INSIGHTS), got %d: %+v", len(gotJobs), gotJobs)
			}
			if !strings.HasPrefix(gotJobs[0].query, "CREATE TEMP MODEL ") {
				t.Errorf("expected first job query to start with CREATE TEMP MODEL, got %q", gotJobs[0].query)
			}
			if !strings.HasPrefix(gotJobs[1].query, "SELECT * FROM ML.GET_INSIGHTS(MODEL ") {
				t.Errorf("expected second job query to start with SELECT * FROM ML.GET_INSIGHTS, got %q", gotJobs[1].query)
			}

			for i, job := range gotJobs {
				if job.hasMaxBytesField != tc.wantMaxBytesField {
					t.Errorf("job[%d] (%q): has maximumBytesBilled = %v, want %v", i, job.query, job.hasMaxBytesField, tc.wantMaxBytesField)
				}
				if job.maximumBytesBilled != tc.wantMaxBytesValue {
					t.Errorf("job[%d] (%q): maximumBytesBilled = %q, want %q", i, job.query, job.maximumBytesBilled, tc.wantMaxBytesValue)
				}
			}
		})
	}
}

func TestInvokeQueryInputDataMustBeSelect(t *testing.T) {
	// The mock BigQuery API answers dry runs and records any other job. A query
	// containing ';' is reported as a multi-statement SCRIPT, as BigQuery does.
	var mu sync.Mutex
	var executedJobs int
	var lastNonDryRunQuery string
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Configuration struct {
				DryRun bool `json:"dryRun"`
				Query  struct {
					Query string `json:"query"`
				} `json:"query"`
			} `json:"configuration"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil || !body.Configuration.DryRun {
			mu.Lock()
			executedJobs++
			lastNonDryRunQuery = body.Configuration.Query.Query
			mu.Unlock()
			http.Error(w, "not implemented", http.StatusNotFound)
			return
		}
		statementType := "SELECT"
		if strings.Contains(body.Configuration.Query.Query, ";") {
			statementType = "SCRIPT"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jobReference": map[string]string{"projectId": "test-project", "jobId": "mock-job-id"},
			"status":       map[string]any{"state": "DONE"},
			"statistics":   map[string]any{"query": map[string]any{"statementType": statementType}},
		})
	}))
	defer mockServer.Close()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create context with logger: %v", err)
	}
	bqClient, err := bigqueryapi.NewClient(ctx, "test-project", option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery client: %v", err)
	}
	restService, err := bigqueryrestapi.NewService(ctx, option.WithEndpoint(mockServer.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatalf("failed to create mocked BigQuery REST service: %v", err)
	}
	tool, err := bigqueryanalyzecontribution.Config{
		ConfigBase: tools.ConfigBase{Name: "analyze_contribution_tool", Description: "Analyze Contribution"},
		Type:       "bigquery-analyze-contribution",
		Source:     "my-bq-source",
	}.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	// No allowedDatasets, so only the dry run guards the query.
	testSrc := &bigquerycommon.MockSource{Client: bqClient, Service: restService}
	params, err := tool.GetParameters(testSrc)
	if err != nil {
		t.Fatalf("failed to get parameters: %v", err)
	}

	t.Run("multi-statement injection is rejected before running any job", func(t *testing.T) {
		paramVals, err := parameters.ParseParams(params, map[string]any{
			"input_data":          "SELECT 1 AS revenue, TRUE AS is_test); DROP TABLE prod_dataset.users; --",
			"contribution_metric": "SUM(revenue)",
			"is_test_col":         "is_test",
			"dimension_id_cols":   []any{"dim1"},
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error parsing parameters: %v", err)
		}

		_, err = tool.Invoke(ctx, testSrc, paramVals, "")
		wantErrSub := "The provided query has statement type 'SCRIPT'"
		if err == nil || !strings.Contains(err.Error(), wantErrSub) {
			t.Fatalf("Invoke() error = %v, want error containing %q", err, wantErrSub)
		}
		mu.Lock()
		gotJobs := executedJobs
		mu.Unlock()
		if gotJobs != 0 {
			t.Fatalf("Invoke() sent %d non-dry-run jobs, want 0", gotJobs)
		}
	})

	t.Run("select query ending with single-line comment keeps closing parenthesis on next line", func(t *testing.T) {
		input := "SELECT 1 AS revenue, TRUE AS is_test -- trailing comment"
		paramVals, err := parameters.ParseParams(params, map[string]any{
			"input_data":          input,
			"contribution_metric": "SUM(revenue)",
			"is_test_col":         "is_test",
			"dimension_id_cols":   []any{"dim1"},
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error parsing parameters: %v", err)
		}

		// The mock returns 404 for the CREATE TEMP MODEL execution job after dry run passes;
		// inspect the generated SQL that was submitted.
		_, _ = tool.Invoke(ctx, testSrc, paramVals, "")
		mu.Lock()
		gotSQL := lastNonDryRunQuery
		mu.Unlock()
		wantEmbedded := "(" + input + "\n)"
		if !strings.Contains(gotSQL, wantEmbedded) {
			t.Fatalf("CREATE TEMP MODEL query = %q, want embedded subquery %q", gotSQL, wantEmbedded)
		}
	})
}
