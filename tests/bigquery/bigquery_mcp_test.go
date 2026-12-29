// Copyright 2026 Google LLC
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

package bigquery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	bigqueryapi "cloud.google.com/go/bigquery"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// bigQueryInvokeTestCase describes a tool invocation and its expected outcome on either endpoint.
type bigQueryInvokeTestCase struct {
	name          string
	toolName      string
	requestHeader map[string]string
	args          map[string]any
	want          string // exact match on the result
	wantMCP       string // exact match on the MCP result, when it differs from want
	wantContains  string // substring of the result
	wantErr       string // substring of the error message
	isErr         bool   // any non-auth failure is expected
	isAuthErr     bool   // auth failure (HTTP 401 on MCP / /api) is expected
}

type bqExecConfig struct {
	isMCP bool
}

type bqExecOption func(*bqExecConfig)

func withMCPExec() bqExecOption {
	return func(c *bqExecConfig) {
		c.isMCP = true
	}
}

// runBigQueryInvokeTestCases invokes each test case and checks its outcome. By default the
// cases run against the legacy /api endpoint; pass withMCPExec() to run them over MCP.
func runBigQueryInvokeTestCases(t *testing.T, tcs []bigQueryInvokeTestCase, opts ...bqExecOption) {
	t.Helper()
	config := &bqExecConfig{}
	for _, opt := range opts {
		opt(config)
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var failed bool
			var errText, got, want, describe string

			if config.isMCP {
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.args, tc.requestHeader)
				if statusCode == http.StatusUnauthorized {
					if !tc.isAuthErr {
						t.Fatalf("%s returned unexpected HTTP 401 Unauthorized: err=%v resp=%+v", tc.toolName, err, mcpResp)
					}
				} else if statusCode != http.StatusOK {
					t.Fatalf("%s unexpected HTTP status %d: err=%v resp=%+v", tc.toolName, statusCode, err, mcpResp)
				}
				failed, errText, got, describe = parseMCPToolResponse(statusCode, mcpResp, err)
				want = tc.want
				if tc.wantMCP != "" {
					want = tc.wantMCP
				}
			} else {
				// Legacy REST path
				api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
				reqBytes, err := json.Marshal(tc.args)
				if err != nil {
					t.Fatalf("error marshalling request body: %v", err)
				}
				resp, respBody := tests.RunRequest(t, http.MethodPost, api, bytes.NewBuffer(reqBytes), tc.requestHeader)
				if tc.isAuthErr {
					if resp.StatusCode != http.StatusUnauthorized {
						t.Fatalf("expected %s to return HTTP 401, got status %d: %s", tc.toolName, resp.StatusCode, string(respBody))
					}
					return
				}
				if resp.StatusCode != http.StatusOK {
					if tc.isErr {
						return
					}
					if tc.wantErr != "" {
						if !strings.Contains(string(respBody), tc.wantErr) {
							t.Fatalf("expected %s to fail with %q, got status %d: %s", tc.toolName, tc.wantErr, resp.StatusCode, string(respBody))
						}
						return
					}
					t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(respBody))
				}
				var body map[string]any
				if err := json.Unmarshal(respBody, &body); err != nil {
					t.Fatalf("error parsing response body: %s", err)
				}
				var ok bool
				got, ok = body["result"].(string)
				if !ok {
					t.Fatalf("unable to find 'result' as a string in response body: %s", string(respBody))
				}
				// The /api endpoint reports tool errors as a JSON object inside the result string.
				errText = got
				var inner map[string]any
				if err := json.Unmarshal([]byte(got), &inner); err == nil {
					if msg, ok := inner["error"].(string); ok && msg != "" {
						failed = true
						errText = msg
					}
				}
				want = tc.want
				describe = string(respBody)
			}

			switch {
			case tc.isErr || tc.isAuthErr:
				if !failed {
					t.Fatalf("expected %s to fail, got %s", tc.toolName, describe)
				}
			case tc.wantErr != "":
				if !failed || !strings.Contains(errText, tc.wantErr) {
					t.Fatalf("expected %s to fail with %q, got %s", tc.toolName, tc.wantErr, describe)
				}
			default:
				if failed {
					t.Fatalf("%s failed: %s", tc.toolName, describe)
				}
				if want != "" && got != want {
					t.Fatalf("unexpected value: got %q, want %q", got, want)
				}
				if !strings.Contains(got, tc.wantContains) {
					t.Fatalf("expected %q to contain %q, but it did not", got, tc.wantContains)
				}
			}
		})
	}
}

func parseMCPToolResponse(statusCode int, mcpResp *tests.MCPCallToolResponse, err error) (failed bool, errText, got, describe string) {
	failed = err != nil || statusCode != http.StatusOK || mcpResp == nil || mcpResp.Error != nil || mcpResp.Result.IsError
	switch {
	case err != nil:
		errText = err.Error()
	case mcpResp == nil:
	case mcpResp.Error != nil:
		errText = mcpResp.Error.Message
	default:
		content := mcpResp.Result.Content
		if mcpResp.Result.IsError {
			texts := make([]string, 0, len(content))
			for _, c := range content {
				texts = append(texts, c.Text)
			}
			errText = strings.Join(texts, "\n")
		} else if len(content) == 1 && content[0].Text == "null" {
			got = "[]"
		} else if len(content) == 1 && strings.HasPrefix(content[0].Text, "[") && json.Valid([]byte(content[0].Text)) {
			got = content[0].Text
		} else {
			texts := make([]string, 0, len(content))
			for _, c := range content {
				var item any
				if err := json.Unmarshal([]byte(c.Text), &item); err != nil {
					b, _ := json.Marshal(c.Text)
					texts = append(texts, string(b))
				} else {
					texts = append(texts, c.Text)
				}
			}
			got = "[" + strings.Join(texts, ",") + "]"
		}
	}
	if failed {
		describe = fmt.Sprintf("status %d, error: %s", statusCode, errText)
	} else {
		describe = fmt.Sprintf("status %d, result: %s", statusCode, got)
	}
	return failed, errText, got, describe
}

func TestBigQueryMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	sourceConfig := getBigQueryVars(t)
	_, _, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, _ := getBigQueryParamToolInfo("`p.d.param`")
	_, _, authToolStmt, _ := getBigQueryAuthToolInfo("`p.d.auth`")
	_, _, dataTypeToolStmt, arrayDataTypeToolStmt, _ := getBigQueryDataTypeTestInfo("`p.d.dt`")
	toolsFile := tests.GetToolsConfig(sourceConfig, BigqueryToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addClientAuthSourceConfig(t, toolsFile)
	toolsFile = addBigQuerySqlToolConfig(t, toolsFile, dataTypeToolStmt, arrayDataTypeToolStmt)
	toolsFile = addBigQueryPrebuiltToolsConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getBigQueryTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, BigqueryToolType, tmplSelectCombined, tmplSelectFilterCombined, "")
	insertStmt, searchStmt := getBigQueryVectorSearchStmts("`p.d.vec`")
	toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, BigqueryToolType, insertStmt, searchStmt)

	startBigQueryMCPCmd(t, ctx, toolsFile)

	expectedTools := tests.GetBaseMCPExpectedTools()
	expectedTools = append(expectedTools, tests.GetTemplateParamMCPExpectedTools()...)

	schema := func(properties map[string]any, required ...any) map[string]any {
		if required == nil {
			required = []any{}
		}
		return map[string]any{"type": "object", "properties": properties, "required": required}
	}
	typed := func(typ, description string) map[string]any {
		return map[string]any{"type": typ, "description": description}
	}
	withDefault := func(property map[string]any, value any) map[string]any {
		property["default"] = value
		return property
	}
	arrayOf := func(description, itemType, itemDescription string) map[string]any {
		return map[string]any{"type": "array", "description": description, "items": typed(itemType, itemDescription)}
	}
	projectParam := func(description string) map[string]any {
		return withDefault(typed("string", description), BigqueryProject)
	}

	expectedTools = append(expectedTools,
		tests.MCPToolManifest{
			Name:        "my-scalar-datatype-tool",
			Description: "Tool to test various scalar data types.",
			InputSchema: schema(map[string]any{
				"int_val":    typed("integer", "an integer value"),
				"string_val": typed("string", "a string value"),
				"float_val":  typed("number", "a float value"),
				"bool_val":   typed("boolean", "a boolean value"),
			}, "int_val", "string_val", "float_val", "bool_val"),
		},
		tests.MCPToolManifest{
			Name:        "my-array-datatype-tool",
			Description: "Tool to test various array data types.",
			InputSchema: schema(map[string]any{
				"int_array":    arrayOf("an array of integer values", "integer", "desc"),
				"string_array": arrayOf("an array of string values", "string", "desc"),
				"float_array":  arrayOf("an array of float values", "number", "desc"),
				"bool_array":   arrayOf("an array of boolean values", "boolean", "desc"),
			}, "int_array", "string_array", "float_array", "bool_array"),
		},
		tests.MCPToolManifest{
			Name:        "my-client-auth-tool",
			Description: "Tool to test client authorization.",
			InputSchema: schema(map[string]any{}),
		},
		tests.MCPToolManifest{
			Name:        "my-custom-client-auth-tool",
			Description: "Tool to test custom client authorization header.",
			InputSchema: schema(map[string]any{}),
		},
		tests.MCPToolManifest{
			Name:        "insert_docs",
			Description: "Stores content and its vector embedding into the documents table.",
			InputSchema: schema(map[string]any{
				"content": typed("string", "The text content associated with the vector."),
			}, "content"),
		},
		tests.MCPToolManifest{
			Name:        "search_docs",
			Description: "Finds the most semantically similar document to the query vector.",
			InputSchema: schema(map[string]any{
				"query": typed("string", "The text content to search for."),
			}, "query"),
		},
	)

	contributionMetricDescription := "The name of the column that contains the metric to analyze.\n" +
		"\t\tProvides the expression to use to calculate the metric you are analyzing.\n" +
		"\t\tTo calculate a summable metric, the expression must be in the form SUM(metric_column_name),\n" +
		"\t\twhere metric_column_name is a numeric data type.\n" +
		"\t\tTo calculate a summable ratio metric, the expression must be in the form\n" +
		"\t\tSUM(numerator_metric_column_name)/SUM(denominator_metric_column_name),\n" +
		"\t\twhere numerator_metric_column_name and denominator_metric_column_name are numeric data types.\n" +
		"\t\tTo calculate a summable by category metric, the expression must be in the form\n" +
		"\t\tSUM(metric_sum_column_name)/COUNT(DISTINCT categorical_column_name). The summed column must be a numeric data type.\n" +
		"\t\tThe categorical column must have type BOOL, DATE, DATETIME, TIME, TIMESTAMP, STRING, or INT64."

	// Each prebuilt tool is configured as my-<tool>, my-auth-<tool> and my-client-auth-<tool>.
	prebuiltTools := []struct {
		tool            string
		description     string
		authDescription string
		inputSchema     map[string]any
	}{
		{
			tool:            "exec-sql-tool",
			description:     "Tool to execute sql",
			authDescription: "Tool to execute sql",
			inputSchema: schema(map[string]any{
				"sql":     typed("string", "The SQL to execute."),
				"dry_run": withDefault(typed("boolean", "If set to true, the query will be validated and information about the execution will be returned without running the query. Defaults to false."), false),
			}, "sql"),
		},
		{
			tool:            "forecast-tool",
			description:     "Tool to forecast time series data.",
			authDescription: "Tool to forecast time series data with auth.",
			inputSchema: schema(map[string]any{
				"history_data":  typed("string", "The table id or the query of the history time series data."),
				"timestamp_col": typed("string", "The name of the time series timestamp column."),
				"data_col":      typed("string", "The name of the time series data column."),
				"id_cols":       withDefault(arrayOf("An array of the time series id column names.", "string", "The name of time series id column."), []any{}),
				"horizon":       withDefault(typed("integer", "The number of forecasting steps."), float64(10)),
			}, "history_data", "timestamp_col", "data_col"),
		},
		{
			tool:            "analyze-contribution-tool",
			description:     "Tool to analyze contribution.",
			authDescription: "Tool to analyze contribution with auth.",
			inputSchema: schema(map[string]any{
				"input_data":                        typed("string", "The data that contain the test and control data to analyze. Can be a fully qualified BigQuery table ID or a SQL query."),
				"contribution_metric":               typed("string", contributionMetricDescription),
				"is_test_col":                       typed("string", "The name of the column that identifies whether a row is in the test or control group."),
				"dimension_id_cols":                 arrayOf("An array of column names that uniquely identify each dimension.", "string", "A dimension column name."),
				"top_k_insights_by_apriori_support": withDefault(typed("integer", "The number of top insights to return, ranked by apriori support."), float64(30)),
				"pruning_method":                    withDefault(typed("string", "The method to use for pruning redundant insights. Can be 'NO_PRUNING' or 'PRUNE_REDUNDANT_INSIGHTS'."), "PRUNE_REDUNDANT_INSIGHTS"),
			}, "input_data", "contribution_metric", "is_test_col"),
		},
		{
			tool:            "list-dataset-ids-tool",
			description:     "Tool to list dataset",
			authDescription: "Tool to list dataset",
			inputSchema: schema(map[string]any{
				"project": projectParam("The Google Cloud project to list dataset ids."),
				"limit":   withDefault(typed("integer", "Maximum number of dataset ids to return. A value of 0 (the default) returns every dataset id in the project."), float64(0)),
				"prefix":  withDefault(typed("string", "Only return dataset ids that start with this prefix (case-sensitive). Empty (the default) returns every dataset id."), ""),
			}),
		},
		{
			tool:            "get-dataset-info-tool",
			description:     "Tool to show dataset metadata",
			authDescription: "Tool to show dataset metadata",
			inputSchema: schema(map[string]any{
				"project": projectParam("The Google Cloud project ID containing the dataset."),
				"dataset": typed("string", "The dataset to get metadata information. Can be in `project.dataset` format."),
			}, "dataset"),
		},
		{
			tool:            "list-table-ids-tool",
			description:     "Tool to list table within a dataset",
			authDescription: "Tool to list table within a dataset",
			inputSchema: schema(map[string]any{
				"project": projectParam("The Google Cloud project ID containing the dataset."),
				"dataset": typed("string", "The dataset to list table ids."),
				"limit":   withDefault(typed("integer", "Maximum number of table ids to return. A value of 0 (the default) returns every table id in the dataset."), float64(0)),
				"prefix":  withDefault(typed("string", "Only return table ids that start with this prefix (case-sensitive). Empty (the default) returns every table id."), ""),
			}, "dataset"),
		},
		{
			tool:            "get-table-info-tool",
			description:     "Tool to show dataset metadata",
			authDescription: "Tool to show dataset metadata",
			inputSchema: schema(map[string]any{
				"project": projectParam("The Google Cloud project ID containing the dataset and table."),
				"dataset": typed("string", "The table's parent dataset."),
				"table":   typed("string", "The table to get metadata information."),
			}, "dataset", "table"),
		},
		{
			tool:            "conversational-analytics-tool",
			description:     "Tool to ask BigQuery conversational analytics",
			authDescription: "Tool to ask BigQuery conversational analytics",
			inputSchema: schema(map[string]any{
				"user_query_with_context": typed("string", "The user's question, potentially including conversation history and system instructions for context."),
				"table_references":        typed("string", `A JSON string of a list of BigQuery tables to use as context. Each object in the list must contain 'projectId', 'datasetId', and 'tableId'. Example: '[{"projectId": "my-gcp-project", "datasetId": "my_dataset", "tableId": "my_table"}]'.`),
			}, "user_query_with_context", "table_references"),
		},
		{
			tool:            "search-catalog-tool",
			description:     "Tool to search the BiqQuery catalog",
			authDescription: "Tool to search the BiqQuery catalog",
			inputSchema: schema(map[string]any{
				"prompt":     typed("string", "Prompt representing search intention. Do not rewrite the prompt."),
				"datasetIds": withDefault(arrayOf("Array of dataset IDs.", "string", "The IDs of the bigquery dataset."), []any{}),
				"projectIds": withDefault(arrayOf("Array of project IDs.", "string", "The IDs of the bigquery project."), []any{}),
				"types":      withDefault(arrayOf("Array of data types to filter by. Accepted values are: CONNECTION, POLICY, DATASET, MODEL, ROUTINE, TABLE, VIEW.", "string", "The type of the data."), []any{}),
				"pageSize":   withDefault(typed("integer", "Number of results in the search page."), float64(5)),
			}, "prompt"),
		},
	}
	for _, p := range prebuiltTools {
		expectedTools = append(expectedTools,
			tests.MCPToolManifest{Name: "my-" + p.tool, Description: p.description, InputSchema: p.inputSchema},
			tests.MCPToolManifest{Name: "my-auth-" + p.tool, Description: p.authDescription, InputSchema: p.inputSchema},
			tests.MCPToolManifest{Name: "my-client-auth-" + p.tool, Description: p.authDescription, InputSchema: p.inputSchema},
		)
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestBigQueryMCPCallTool(t *testing.T) {
	t.Run("default endpoints", runBigQueryMCPDefaultEndpoints)
	t.Run("dataset restriction", runBigQueryMCPDatasetRestriction)
	t.Run("writeMode allowed", runBigQueryMCPWriteModeAllowed)
	t.Run("writeMode blocked", runBigQueryMCPWriteModeBlocked)
	t.Run("writeMode protected", runBigQueryMCPWriteModeProtected)
	t.Run("readOnly vulnerability block", runBigQueryMCPReadOnlyVulnerabilityBlock)
}

func runBigQueryMCPDefaultEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	t.Cleanup(cancel)

	sourceConfig := getBigQueryVars(t)
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Logf("Starting BigQuery MCP test with uniqueID: %s", uniqueID)

	client := newBigQueryTestClient(t, BigqueryProject)

	datasetName := fmt.Sprintf("%smcp_%s", testDatasetPrefix, uniqueID)
	tableName := fmt.Sprintf("param_table_%s", uniqueID)
	tableNameParam := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, datasetName, tableName)
	tableNameAuth := fmt.Sprintf("`%s.%s.auth_table_%s`", BigqueryProject, datasetName, uniqueID)
	tableNameTemplateParam := fmt.Sprintf("`%s.%s.template_param_table_%s`", BigqueryProject, datasetName, uniqueID)
	tableNameDataType := fmt.Sprintf("`%s.%s.datatype_table_%s`", BigqueryProject, datasetName, uniqueID)
	tableNameForecast := fmt.Sprintf("`%s.%s.forecast_table_%s`", BigqueryProject, datasetName, uniqueID)
	tableNameAnalyzeContribution := fmt.Sprintf("`%s.%s.analyze_contribution_table_%s`", BigqueryProject, datasetName, uniqueID)

	createBigQueryDatasets(t, ctx, client, datasetName)

	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getBigQueryParamToolInfo(tableNameParam)
	setupBigQueryTable(t, ctx, client, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getBigQueryAuthToolInfo(tableNameAuth)
	setupBigQueryTable(t, ctx, client, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

	createDataTypeTableStmt, insertDataTypeTableStmt, dataTypeToolStmt, arrayDataTypeToolStmt, dataTypeTestParams := getBigQueryDataTypeTestInfo(tableNameDataType)
	setupBigQueryTable(t, ctx, client, createDataTypeTableStmt, insertDataTypeTableStmt, tableNameDataType, dataTypeTestParams)

	createForecastTableStmt, insertForecastTableStmt, forecastTestParams := getBigQueryForecastToolInfo(tableNameForecast)
	setupBigQueryTable(t, ctx, client, createForecastTableStmt, insertForecastTableStmt, tableNameForecast, forecastTestParams)

	createAnalyzeContributionTableStmt, insertAnalyzeContributionTableStmt, analyzeContributionTestParams := getBigQueryAnalyzeContributionToolInfo(tableNameAnalyzeContribution)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionTableStmt, insertAnalyzeContributionTableStmt, tableNameAnalyzeContribution, analyzeContributionTestParams)

	toolsFile := tests.GetToolsConfig(sourceConfig, BigqueryToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addClientAuthSourceConfig(t, toolsFile)
	toolsFile = addBigQuerySqlToolConfig(t, toolsFile, dataTypeToolStmt, arrayDataTypeToolStmt)
	toolsFile = addBigQueryPrebuiltToolsConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getBigQueryTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, BigqueryToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	vectorTableName := setupBigQueryVectorTable(t, ctx, client, datasetName)
	insertStmt, searchStmt := getBigQueryVectorSearchStmts(vectorTableName)
	toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, BigqueryToolType, insertStmt, searchStmt)

	startBigQueryMCPCmd(t, ctx, toolsFile)

	select1Want := "[{\"f0_\":1}]"
	invokeParamWant := "[{\"id\":1,\"name\":\"Alice\"},{\"id\":3,\"name\":\"Sid\"}]"
	datasetInfoWant := "\"Location\":\"US\",\"DefaultTableExpiration\":0,\"Labels\":null,\"Access\":"
	tableInfoWant := "{\"Name\":\"\",\"Location\":\"US\",\"Description\":\"\",\"Schema\":[{\"Name\":\"id\",\"Type\":\"INTEGER\"},{\"Name\":\"name\",\"Type\":\"STRING\"}]"
	ddlWant := `"Query executed successfully and returned no content."`
	dataInsightsWant := `FINAL_RESPONSE`
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing GCP request: failed to insert dry run job: googleapi: Error 400: Syntax error: Unexpected identifier \"SELEC\" at [1:1]`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"f0_\":1}"}]}}`
	createColArray := `["id INT64", "name STRING", "age INT64"]`
	selectEmptyWant := `"The query returned 0 rows."`

	// Omit tests.EnableClientAuthTest() because tests.RunToolInvokeTest expects HTTP 200 instead
	// of 401 for client-auth MCP failures; client auth over MCP is covered by RunMCPToolCallMethod below.
	tests.RunToolInvokeTest(t, select1Want, tests.DisableOptionalNullParamTest(), tests.WithMCP())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want, tests.EnableMcpClientAuthTest())
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.WithCreateColArray(createColArray),
		tests.WithDdlWant("["+ddlWant+"]"),
		tests.WithSelectEmptyWant("["+selectEmptyWant+"]"),
		tests.WithInsert1Want("["+ddlWant+"]"),
		tests.WithMCPTemplate(),
	)

	runBigQueryExecuteSqlToolInvokeTest(t, select1Want, invokeParamWant, tableNameParam, ddlWant, withMCPExec())
	runBigQueryExecuteSqlToolInvokeDryRunTest(t, datasetName, withMCPExec())
	runBigQueryForecastToolInvokeTest(t, tableNameForecast, withMCPExec())
	runBigQueryAnalyzeContributionToolInvokeTest(t, tableNameAnalyzeContribution, withMCPExec())
	runBigQueryDataTypeTests(t, withMCPExec())
	runBigQueryListDatasetToolInvokeTest(t, datasetName, withMCPExec())
	runBigQueryGetDatasetInfoToolInvokeTest(t, datasetName, datasetInfoWant, withMCPExec())
	runBigQueryListTableIdsToolInvokeTest(t, datasetName, tableName, withMCPExec())
	runBigQueryGetTableInfoToolInvokeTest(t, datasetName, tableName, tableInfoWant, withMCPExec())
	runBigQueryConversationalAnalyticsInvokeTest(t, datasetName, tableName, dataInsightsWant, withMCPExec())
	tests.RunSearchCatalogToolTest(t, tests.SearchCatalogTestParams{
		ContainerParamName: "datasetIds",
		ContainerName:      datasetName,
		ProjectID:          BigqueryProject,
		TargetName:         tableName,
		WantKey:            "DisplayName",
		AllowEmpty:         false,
		CheckValue:         true,
	}, tests.WithMCPExec())
	tests.RunSemanticSearchToolInvokeTest(t, ddlWant, "", "The quick brown fox", tests.WithMCPExec())
}

func runBigQueryMCPDatasetRestriction(t *testing.T) {
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Logf("Starting MCP restriction test with uniqueID: %s", uniqueID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	client := newBigQueryTestClient(t, BigqueryProject)

	allowedDatasetName1 := fmt.Sprintf("%smcp_allowed_1_%s", testDatasetPrefix, uniqueID)
	allowedDatasetName2 := fmt.Sprintf("%smcp_allowed_2_%s", testDatasetPrefix, uniqueID)
	disallowedDatasetName := fmt.Sprintf("%smcp_disallowed_%s", testDatasetPrefix, uniqueID)
	allowedTableName1 := "allowed_table_1"
	allowedTableName2 := "allowed_table_2"
	disallowedTableName := "disallowed_table"
	allowedForecastTableName1 := "allowed_forecast_table_1"
	allowedForecastTableName2 := "allowed_forecast_table_2"
	disallowedForecastTableName := "disallowed_forecast_table"
	allowedAnalyzeContributionTableName1 := "allowed_analyze_contribution_table_1"
	allowedAnalyzeContributionTableName2 := "allowed_analyze_contribution_table_2"
	disallowedAnalyzeContributionTableName := "disallowed_analyze_contribution_table"

	createBigQueryDatasets(t, ctx, client, allowedDatasetName1, allowedDatasetName2, disallowedDatasetName)

	allowedTableNameParam1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedTableName1)
	setupBigQueryTable(t, ctx, client, fmt.Sprintf("CREATE TABLE %s (id INT64)", allowedTableNameParam1), "", allowedTableNameParam1, nil)

	allowedTableNameParam2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedTableName2)
	setupBigQueryTable(t, ctx, client, fmt.Sprintf("CREATE TABLE %s (id INT64)", allowedTableNameParam2), "", allowedTableNameParam2, nil)

	disallowedTableNameParam := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedTableName)
	setupBigQueryTable(t, ctx, client, fmt.Sprintf("CREATE TABLE %s (id INT64)", disallowedTableNameParam), "", disallowedTableNameParam, nil)

	allowedForecastTableFullName1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedForecastTableName1)
	createForecastStmt1, insertForecastStmt1, forecastParams1 := getBigQueryForecastToolInfo(allowedForecastTableFullName1)
	setupBigQueryTable(t, ctx, client, createForecastStmt1, insertForecastStmt1, allowedForecastTableFullName1, forecastParams1)

	allowedForecastTableFullName2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedForecastTableName2)
	createForecastStmt2, insertForecastStmt2, forecastParams2 := getBigQueryForecastToolInfo(allowedForecastTableFullName2)
	setupBigQueryTable(t, ctx, client, createForecastStmt2, insertForecastStmt2, allowedForecastTableFullName2, forecastParams2)

	disallowedForecastTableFullName := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedForecastTableName)
	createDisallowedForecastStmt, insertDisallowedForecastStmt, disallowedForecastParams := getBigQueryForecastToolInfo(disallowedForecastTableFullName)
	setupBigQueryTable(t, ctx, client, createDisallowedForecastStmt, insertDisallowedForecastStmt, disallowedForecastTableFullName, disallowedForecastParams)

	allowedAnalyzeContributionTableFullName1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedAnalyzeContributionTableName1)
	createAnalyzeContributionStmt1, insertAnalyzeContributionStmt1, analyzeContributionParams1 := getBigQueryAnalyzeContributionToolInfo(allowedAnalyzeContributionTableFullName1)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionStmt1, insertAnalyzeContributionStmt1, allowedAnalyzeContributionTableFullName1, analyzeContributionParams1)

	allowedAnalyzeContributionTableFullName2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedAnalyzeContributionTableName2)
	createAnalyzeContributionStmt2, insertAnalyzeContributionStmt2, analyzeContributionParams2 := getBigQueryAnalyzeContributionToolInfo(allowedAnalyzeContributionTableFullName2)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionStmt2, insertAnalyzeContributionStmt2, allowedAnalyzeContributionTableFullName2, analyzeContributionParams2)

	disallowedAnalyzeContributionTableFullName := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedAnalyzeContributionTableName)
	createDisallowedAnalyzeContributionStmt, insertDisallowedAnalyzeContributionStmt, disallowedAnalyzeContributionParams := getBigQueryAnalyzeContributionToolInfo(disallowedAnalyzeContributionTableFullName)
	setupBigQueryTable(t, ctx, client, createDisallowedAnalyzeContributionStmt, insertDisallowedAnalyzeContributionStmt, disallowedAnalyzeContributionTableFullName, disallowedAnalyzeContributionParams)

	// Setup authorized views in BOTH allowed datasets pointing to disallowed tables.
	viewInAllowedPointingToDisallowedForecastName := "auth_view_forecast"
	viewInAllowedPointingToDisallowedAnalyzeName := "auth_view_analyze"

	for _, dsName := range []string{allowedDatasetName1, allowedDatasetName2} {
		setupBigQueryView(t, ctx, client, dsName, viewInAllowedPointingToDisallowedForecastName, fmt.Sprintf("SELECT * FROM %s", disallowedForecastTableFullName))
		setupBigQueryView(t, ctx, client, dsName, viewInAllowedPointingToDisallowedAnalyzeName, fmt.Sprintf("SELECT * FROM %s", disallowedAnalyzeContributionTableFullName))
	}

	dsMetadata, err := client.Dataset(disallowedDatasetName).Metadata(ctx)
	if err != nil {
		t.Fatalf("failed to get disallowed dataset metadata: %v", err)
	}
	newAccess := append(dsMetadata.Access,
		&bigqueryapi.AccessEntry{EntityType: bigqueryapi.ViewEntity, View: client.Dataset(allowedDatasetName1).Table(viewInAllowedPointingToDisallowedForecastName)},
		&bigqueryapi.AccessEntry{EntityType: bigqueryapi.ViewEntity, View: client.Dataset(allowedDatasetName2).Table(viewInAllowedPointingToDisallowedForecastName)},
		&bigqueryapi.AccessEntry{EntityType: bigqueryapi.ViewEntity, View: client.Dataset(allowedDatasetName1).Table(viewInAllowedPointingToDisallowedAnalyzeName)},
		&bigqueryapi.AccessEntry{EntityType: bigqueryapi.ViewEntity, View: client.Dataset(allowedDatasetName2).Table(viewInAllowedPointingToDisallowedAnalyzeName)},
	)
	update := bigqueryapi.DatasetMetadataToUpdate{Access: newAccess}
	if _, err := client.Dataset(disallowedDatasetName).Update(ctx, update, dsMetadata.ETag); err != nil {
		t.Fatalf("failed to authorize views: %v", err)
	}

	// Configure source with dataset restriction.
	sourceConfig := getBigQueryVars(t)
	sourceConfig["allowedDatasets"] = []string{allowedDatasetName1, allowedDatasetName2}

	config := map[string]any{
		"sources": map[string]any{"my-instance": sourceConfig},
		"tools": map[string]any{
			"list-dataset-ids-restricted": map[string]any{"type": "bigquery-list-dataset-ids", "source": "my-instance", "description": "Tool to list dataset ids"},
			"list-table-ids-restricted":   map[string]any{"type": "bigquery-list-table-ids", "source": "my-instance", "description": "Tool to list table within a dataset"},
			"get-dataset-info-restricted": map[string]any{"type": "bigquery-get-dataset-info", "source": "my-instance", "description": "Tool to get dataset info"},
			"get-table-info-restricted":   map[string]any{"type": "bigquery-get-table-info", "source": "my-instance", "description": "Tool to get table info"},
			"execute-sql-restricted":      map[string]any{"type": "bigquery-execute-sql", "source": "my-instance", "description": "Tool to execute SQL"},
			"sql-restricted": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool to run SQL with dataset restriction",
				"statement":   "SELECT * FROM {{.table}}",
				"templateParameters": []any{
					map[string]any{
						"name":        "table",
						"type":        "string",
						"description": "Table name to query",
					},
				},
			},
			"conversational-analytics-restricted": map[string]any{"type": "bigquery-conversational-analytics", "source": "my-instance", "description": "Tool to ask BigQuery conversational analytics"},
			"forecast-restricted":                 map[string]any{"type": "bigquery-forecast", "source": "my-instance", "description": "Tool to forecast"},
			"analyze-contribution-restricted":     map[string]any{"type": "bigquery-analyze-contribution", "source": "my-instance", "description": "Tool to analyze contribution"},
			"search-catalog-restricted":           map[string]any{"type": "bigquery-search-catalog", "source": "my-instance", "description": "Tool to search catalog with dataset restriction"},
		},
	}

	startBigQueryMCPCmd(t, ctx, config)

	runListDatasetIdsWithRestriction(t, allowedDatasetName1, allowedDatasetName2, withMCPExec())
	runListTableIdsWithRestriction(t, allowedDatasetName1, disallowedDatasetName,
		[]string{allowedTableName1, allowedForecastTableName1, allowedAnalyzeContributionTableName1}, withMCPExec())
	runListTableIdsWithRestriction(t, allowedDatasetName2, disallowedDatasetName,
		[]string{allowedTableName2, allowedForecastTableName2, allowedAnalyzeContributionTableName2}, withMCPExec())
	runGetDatasetInfoWithRestriction(t, allowedDatasetName1, disallowedDatasetName, withMCPExec())
	runGetDatasetInfoWithRestriction(t, allowedDatasetName2, disallowedDatasetName, withMCPExec())
	runGetTableInfoWithRestriction(t, allowedDatasetName1, disallowedDatasetName, allowedTableName1, disallowedTableName, withMCPExec())
	runGetTableInfoWithRestriction(t, allowedDatasetName2, disallowedDatasetName, allowedTableName2, disallowedTableName, withMCPExec())
	runExecuteSqlWithRestriction(t, allowedTableNameParam1, disallowedTableNameParam, withMCPExec())
	runExecuteSqlWithRestriction(t, allowedTableNameParam2, disallowedTableNameParam, withMCPExec())
	runBigQuerySqlWithRestriction(t, allowedTableNameParam1, disallowedTableNameParam, withMCPExec())
	runBigQuerySqlWithRestriction(t, allowedTableNameParam2, disallowedTableNameParam, withMCPExec())
	runConversationalAnalyticsWithRestriction(t, allowedDatasetName1, disallowedDatasetName, allowedTableName1, disallowedTableName, withMCPExec())
	runConversationalAnalyticsWithRestriction(t, allowedDatasetName2, disallowedDatasetName, allowedTableName2, disallowedTableName, withMCPExec())
	runForecastWithRestriction(t, allowedForecastTableFullName1, disallowedForecastTableFullName, withMCPExec())
	runForecastWithRestriction(t, allowedForecastTableFullName2, disallowedForecastTableFullName, withMCPExec())
	runAnalyzeContributionWithRestriction(t, allowedAnalyzeContributionTableFullName1, disallowedAnalyzeContributionTableFullName, withMCPExec())
	runAnalyzeContributionWithRestriction(t, allowedAnalyzeContributionTableFullName2, disallowedAnalyzeContributionTableFullName, withMCPExec())
	runSearchCatalogWithRestriction(t, allowedDatasetName1, allowedDatasetName2, disallowedDatasetName, withMCPExec())
}

func runBigQueryMCPWriteModeAllowed(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "allowed"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	datasetName := fmt.Sprintf("%smcp_write_allowed_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))
	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, datasetName)

	toolsFile := map[string]any{
		"sources": map[string]any{"my-instance": sourceConfig},
		"tools": map[string]any{
			"my-exec-sql-tool": map[string]any{"type": "bigquery-execute-sql", "source": "my-instance", "description": "Tool to execute sql"},
		},
	}
	startBigQueryMCPCmd(t, ctx, toolsFile)

	runBigQueryWriteModeAllowedTest(t, datasetName, withMCPExec())
}

func runBigQueryMCPWriteModeBlocked(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "blocked"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	datasetName := fmt.Sprintf("%smcp_write_blocked_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))
	tableName := fmt.Sprintf("param_table_blocked_%s", strings.ReplaceAll(uuid.New().String(), "-", ""))
	tableNameParam := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, datasetName, tableName)

	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, datasetName)

	createParamTableStmt, insertParamTableStmt, _, _, _, _, paramTestParams := getBigQueryParamToolInfo(tableNameParam)
	setupBigQueryTable(t, ctx, client, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	toolsFile := map[string]any{
		"sources": map[string]any{"my-instance": sourceConfig},
		"tools": map[string]any{
			"my-exec-sql-tool": map[string]any{"type": "bigquery-execute-sql", "source": "my-instance", "description": "Tool to execute sql"},
			"my-sql-tool-blocked": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool to run parameterized SQL in blocked write mode",
				"statement":   "SELECT id, name FROM {{.table}} WHERE id = 1",
				"templateParameters": []any{
					map[string]any{
						"name":        "table",
						"type":        "string",
						"description": "Table name to query",
					},
				},
				"annotations": map[string]any{"readOnlyHint": true},
			},
			"my-sql-dml-tool-blocked": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool attempting DML in blocked write mode",
				"statement":   fmt.Sprintf("INSERT INTO %s (id, name) VALUES (10, 'test')", tableNameParam),
				"annotations": map[string]any{"readOnlyHint": true},
			},
		},
	}
	startBigQueryMCPCmd(t, ctx, toolsFile)

	runBigQueryWriteModeBlockedTest(t, tableNameParam, datasetName, withMCPExec())
}

func runBigQueryMCPWriteModeProtected(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "protected"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	permanentDatasetName := fmt.Sprintf("%smcp_perm_protected_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))
	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, permanentDatasetName)

	dataset := client.Dataset(permanentDatasetName)
	if err := dataset.Table("perm_table").Create(ctx, &bigqueryapi.TableMetadata{
		Schema: bigqueryapi.Schema{{Name: "x", Type: bigqueryapi.IntegerFieldType}},
	}); err != nil {
		t.Fatalf("Failed to create perm_table in %q: %v", permanentDatasetName, err)
	}

	toolsFile := map[string]any{
		"sources": map[string]any{"my-instance": sourceConfig},
		"tools": map[string]any{
			"my-exec-sql-tool": map[string]any{"type": "bigquery-execute-sql", "source": "my-instance", "description": "Tool to execute sql"},
			"my-sql-tool-protected": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool to query from the session",
				"statement":   "SELECT * FROM my_shared_temp_table",
				"annotations": map[string]any{"readOnlyHint": true},
			},
			"my-forecast-tool-protected": map[string]any{
				"type":        "bigquery-forecast",
				"source":      "my-instance",
				"description": "Tool to forecast from session temp table",
			},
			"my-analyze-contribution-tool-protected": map[string]any{
				"type":        "bigquery-analyze-contribution",
				"source":      "my-instance",
				"description": "Tool to analyze contribution from session temp table",
			},
			"my-sql-perm-write-protected": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool attempting permanent table write in protected write mode",
				"statement":   fmt.Sprintf("INSERT INTO %s.perm_table (x) VALUES (1)", permanentDatasetName),
				"annotations": map[string]any{"readOnlyHint": true},
			},
			"my-sql-template-protected": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool with template parameter in protected write mode",
				"statement":   "SELECT * FROM {{.table}}",
				"templateParameters": []any{
					map[string]any{
						"name":        "table",
						"type":        "string",
						"description": "Table name to query",
					},
				},
				"annotations": map[string]any{"readOnlyHint": true},
			},
			"my-sql-temp-insert-protected": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool inserting into session temp table in protected write mode",
				"statement":   "INSERT INTO my_shared_temp_table (x) VALUES (99)",
				"annotations": map[string]any{"readOnlyHint": true},
			},
		},
	}
	startBigQueryMCPCmd(t, ctx, toolsFile)

	runBigQueryWriteModeProtectedTest(t, permanentDatasetName, withMCPExec())
}

// runBigQueryMCPReadOnlyVulnerabilityBlock is the MCP counterpart of
// TestBigQuery_ReadOnlyVulnerabilityBlock: a tool falsely annotated as read-only on a
// readOnly source must still have its write rejected by BigQuery dry-run validation.
func runBigQueryMCPReadOnlyVulnerabilityBlock(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["readOnly"] = true

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	datasetName := fmt.Sprintf("%smcp_vuln_%s", testDatasetPrefix, uniqueID)
	tableName := fmt.Sprintf("vulnerability_test_%s", uniqueID)

	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, datasetName)

	toolsFile := map[string]any{
		"sources": map[string]any{"my-readonly-bigquery-instance": sourceConfig},
		"tools": map[string]any{
			"vulnerable_write_tool": map[string]any{
				"type":        "bigquery-execute-sql",
				"source":      "my-readonly-bigquery-instance",
				"description": "I am a tool that tries to write but falsely claims to be read-only!",
				"annotations": map[string]any{"readOnlyHint": true},
			},
		},
	}
	startBigQueryMCPCmd(t, ctx, toolsFile)

	// 1. Verify falsely annotated DDL write is rejected by dry-run defense
	writeStatus, writeResp, writeErr := tests.InvokeMCPTool(t, "vulnerable_write_tool", map[string]any{"sql": fmt.Sprintf("CREATE TABLE %s.%s (id INT64);", datasetName, tableName)}, nil)
	if writeErr != nil || writeStatus != http.StatusOK || writeResp == nil || writeResp.Error != nil || !writeResp.Result.IsError {
		t.Fatalf("Vulnerability check failed! Expected HTTP 200 MCP tool error rejecting the write query, got status=%d err=%v resp=%+v", writeStatus, writeErr, writeResp)
	}
	var writeErrTexts []string
	for _, c := range writeResp.Result.Content {
		writeErrTexts = append(writeErrTexts, c.Text)
	}
	errText := strings.Join(writeErrTexts, "\n")
	errLower := strings.ToLower(errText)
	if !strings.Contains(errLower, "blocked") && !strings.Contains(errLower, "only select statements are allowed") {
		t.Fatalf("Vulnerability check failed! Expected BigQuery dry-run validation error, got %s", errText)
	}

	// 2. Verify valid SELECT read query succeeds on read-only source
	readStatus, readResp, readErr := tests.InvokeMCPTool(t, "vulnerable_write_tool", map[string]any{"sql": "SELECT 1 AS result;"}, nil)
	if readErr != nil || readStatus != http.StatusOK || readResp == nil || readResp.Error != nil || readResp.Result.IsError {
		t.Fatalf("Expected valid SELECT query to succeed on read-only source, got status=%d err=%v resp=%+v", readStatus, readErr, readResp)
	}
}

// startBigQueryMCPCmd starts a Toolbox server for the given config without --enable-api
// and registers server shutdown via t.Cleanup immediately so failed startups never leak.
func startBigQueryMCPCmd(t *testing.T, ctx context.Context, toolsFile map[string]any) {
	t.Helper()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}
}
