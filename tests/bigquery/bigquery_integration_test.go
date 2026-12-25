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

package bigquery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	bigqueryapi "cloud.google.com/go/bigquery"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

var (
	BigquerySourceType = "bigquery"
	BigqueryToolType   = "bigquery-sql"
	BigqueryProject    = os.Getenv("BIGQUERY_PROJECT")
)

// testDatasetPrefix starts the ID of every dataset these tests create, so the
// TestMain sweeper can find datasets that earlier runs leaked.
const testDatasetPrefix = "toolbox_it_"

// orphanedDatasetTTL is how old a test dataset must be before the sweeper
// deletes it. The longest test in this package uses a 20m timeout, so a
// dataset older than 3h cannot belong to a run that is still active.
const orphanedDatasetTTL = 3 * time.Hour

// orphanedDatasetPrefixes includes testDatasetPrefix plus the legacy prefix
// earlier runs used, so pre-existing leaked datasets are also cleaned up.
var orphanedDatasetPrefixes = []string{
	testDatasetPrefix,
	"temp_toolbox_test_",
}

func TestMain(m *testing.M) {
	if BigqueryProject != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		sweepOrphanedBigQueryDatasets(ctx, BigqueryProject)
		cancel()
	}
	os.Exit(m.Run())
}

func hasOrphanDatasetPrefix(datasetID string) bool {
	for _, prefix := range orphanedDatasetPrefixes {
		if strings.HasPrefix(datasetID, prefix) {
			return true
		}
	}
	return false
}

func shouldSweepBigQueryDataset(datasetID string, createdAt, now time.Time) bool {
	if !hasOrphanDatasetPrefix(datasetID) {
		return false
	}
	if createdAt.IsZero() {
		return false
	}
	return now.Sub(createdAt) > orphanedDatasetTTL
}

// sweepOrphanedBigQueryDatasets deletes test datasets (and their contents)
// older than orphanedDatasetTTL. Failures are only logged: the sweep is a
// backstop for leaks from earlier runs and must not block this run.
func sweepOrphanedBigQueryDatasets(ctx context.Context, project string) {
	client, err := initBigQueryConnection(project)
	if err != nil {
		log.Printf("INTEGRATION CLEANUP: failed to create BigQuery client: %v", err)
		return
	}
	defer func() { _ = client.Close() }()

	sweepOrphanedBigQueryDatasetsWithClient(ctx, client, time.Now())
}

func sweepOrphanedBigQueryDatasetsWithClient(ctx context.Context, client *bigqueryapi.Client, now time.Time) {
	it := client.Datasets(ctx)
	for {
		ds, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return
		}
		if err != nil {
			log.Printf("INTEGRATION CLEANUP: failed to list BigQuery datasets: %v", err)
			return
		}
		if !hasOrphanDatasetPrefix(ds.DatasetID) {
			continue
		}
		md, err := ds.MetadataWithOptions(ctx, bigqueryapi.WithDatasetView(bigqueryapi.DatasetMetadataView))
		if err != nil {
			if !isBigQueryNotFound(err) {
				log.Printf("INTEGRATION CLEANUP: failed to read metadata for dataset %q: %v", ds.DatasetID, err)
			}
			continue
		}
		if !shouldSweepBigQueryDataset(ds.DatasetID, md.CreationTime, now) {
			continue
		}
		log.Printf("INTEGRATION CLEANUP: deleting orphaned dataset %q created %s", ds.DatasetID, md.CreationTime.Format(time.RFC3339))
		if err := deleteBigQueryDataset(ctx, client, ds.DatasetID); err != nil {
			log.Printf("INTEGRATION CLEANUP: %v", err)
		}
	}
}

func getBigQueryVars(t *testing.T) map[string]any {
	switch "" {
	case BigqueryProject:
		t.Fatal("'BIGQUERY_PROJECT' not set")
	}

	return map[string]any{
		"type":    BigquerySourceType,
		"project": BigqueryProject,
	}
}

// Copied over from bigquery.go
func initBigQueryConnection(project string) (*bigqueryapi.Client, error) {
	ctx := context.Background()
	cred, err := google.FindDefaultCredentials(ctx, bigqueryapi.Scope)
	if err != nil {
		return nil, fmt.Errorf("failed to find default Google Cloud credentials with scope %q: %w", bigqueryapi.Scope, err)
	}

	client, err := bigqueryapi.NewClient(ctx, project, option.WithCredentials(cred))
	if err != nil {
		return nil, fmt.Errorf("failed to create BigQuery client for project %q: %w", project, err)
	}
	return client, nil
}

// newBigQueryTestClient returns a BigQuery client built from
// context.Background() so it stays usable during t.Cleanup after the test's
// context expires. Register this before any dataset or view cleanup so the
// client closes last (t.Cleanup is LIFO).
func newBigQueryTestClient(t *testing.T, project string) *bigqueryapi.Client {
	t.Helper()
	client, err := initBigQueryConnection(project)
	if err != nil {
		t.Fatalf("unable to create BigQuery client: %s", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("failed to close BigQuery client: %v", err)
		}
	})
	return client
}

func TestBigQueryToolEndpoints(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Logf("Starting test with uniqueID: %s", uniqueID)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	args := []string{"--enable-api"}

	client := newBigQueryTestClient(t, BigqueryProject)

	// create dataset with UUID
	datasetName := fmt.Sprintf("%s%s", testDatasetPrefix, uniqueID)
	createBigQueryDatasets(t, ctx, client, datasetName)

	tableName := fmt.Sprintf("param_table_%s", strings.ReplaceAll(uuid.New().String(), "-", ""))
	tableNameParam := fmt.Sprintf("`%s.%s.%s`",
		BigqueryProject,
		datasetName,
		tableName,
	)
	tableNameAuth := fmt.Sprintf("`%s.%s.auth_table_%s`",
		BigqueryProject,
		datasetName,
		uniqueID,
	)
	tableNameTemplateParam := fmt.Sprintf("`%s.%s.template_param_table_%s`",
		BigqueryProject,
		datasetName,
		uniqueID,
	)
	tableNameDataType := fmt.Sprintf("`%s.%s.datatype_table_%s`",
		BigqueryProject,
		datasetName,
		uniqueID,
	)
	tableNameForecast := fmt.Sprintf("`%s.%s.forecast_table_%s`",
		BigqueryProject,
		datasetName,
		uniqueID,
	)

	tableNameAnalyzeContribution := fmt.Sprintf("`%s.%s.analyze_contribution_table_%s`",
		BigqueryProject,
		datasetName,
		uniqueID,
	)

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getBigQueryParamToolInfo(tableNameParam)
	setupBigQueryTable(t, ctx, client, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getBigQueryAuthToolInfo(tableNameAuth)
	setupBigQueryTable(t, ctx, client, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

	// set up data for data type test tool
	createDataTypeTableStmt, insertDataTypeTableStmt, dataTypeToolStmt, arrayDataTypeToolStmt, dataTypeTestParams := getBigQueryDataTypeTestInfo(tableNameDataType)
	setupBigQueryTable(t, ctx, client, createDataTypeTableStmt, insertDataTypeTableStmt, tableNameDataType, dataTypeTestParams)

	// set up data for forecast tool
	createForecastTableStmt, insertForecastTableStmt, forecastTestParams := getBigQueryForecastToolInfo(tableNameForecast)
	setupBigQueryTable(t, ctx, client, createForecastTableStmt, insertForecastTableStmt, tableNameForecast, forecastTestParams)

	// set up data for analyze contribution tool
	createAnalyzeContributionTableStmt, insertAnalyzeContributionTableStmt, analyzeContributionTestParams := getBigQueryAnalyzeContributionToolInfo(tableNameAnalyzeContribution)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionTableStmt, insertAnalyzeContributionTableStmt, tableNameAnalyzeContribution, analyzeContributionTestParams)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, BigqueryToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addClientAuthSourceConfig(t, toolsFile)
	toolsFile = addBigQuerySqlToolConfig(t, toolsFile, dataTypeToolStmt, arrayDataTypeToolStmt)
	toolsFile = addBigQueryPrebuiltToolsConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getBigQueryTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, BigqueryToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	// Set up table for semantic search
	vectorTableName := setupBigQueryVectorTable(t, ctx, client, datasetName)

	// Add semantic search tool config
	insertStmt, searchStmt := getBigQueryVectorSearchStmts(vectorTableName)
	toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, BigqueryToolType, insertStmt, searchStmt)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Get configs for tests
	select1Want := "[{\"f0_\":1}]"
	invokeParamWant := "[{\"id\":1,\"name\":\"Alice\"},{\"id\":3,\"name\":\"Sid\"}]"
	datasetInfoWant := "\"Location\":\"US\",\"DefaultTableExpiration\":0,\"Labels\":null,\"Access\":"
	tableInfoWant := "{\"Name\":\"\",\"Location\":\"US\",\"Description\":\"\",\"Schema\":[{\"Name\":\"id\",\"Type\":\"INTEGER\"},{\"Name\":\"name\",\"Type\":\"STRING\"}]"
	ddlWant := `"Query executed successfully and returned no content."`
	dataInsightsWant := `FINAL_RESPONSE`
	// Partial message; the full error message is too long.
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing GCP request: failed to insert dry run job: googleapi: Error 400: Syntax error: Unexpected identifier \"SELEC\" at [1:1]`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"f0_\":1}"}]}}`
	createColArray := `["id INT64", "name STRING", "age INT64"]`
	selectEmptyWant := `"The query returned 0 rows."`

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want, tests.DisableOptionalNullParamTest(), tests.EnableClientAuthTest())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want, tests.EnableMcpClientAuthTest())
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.WithCreateColArray(createColArray),
		tests.WithDdlWant(ddlWant),
		tests.WithSelectEmptyWant(selectEmptyWant),
		tests.WithInsert1Want(ddlWant),
	)

	runBigQueryExecuteSqlToolInvokeTest(t, select1Want, invokeParamWant, tableNameParam, ddlWant)
	runBigQueryExecuteSqlToolInvokeDryRunTest(t, datasetName)
	runBigQueryForecastToolInvokeTest(t, tableNameForecast)
	runBigQueryAnalyzeContributionToolInvokeTest(t, tableNameAnalyzeContribution)
	runBigQueryDataTypeTests(t)
	runBigQueryListDatasetToolInvokeTest(t, datasetName)
	runBigQueryGetDatasetInfoToolInvokeTest(t, datasetName, datasetInfoWant)
	runBigQueryListTableIdsToolInvokeTest(t, datasetName, tableName)
	runBigQueryGetTableInfoToolInvokeTest(t, datasetName, tableName, tableInfoWant)
	runBigQueryConversationalAnalyticsInvokeTest(t, datasetName, tableName, dataInsightsWant)
	tests.RunSearchCatalogToolTest(t, tests.SearchCatalogTestParams{
		ContainerParamName: "datasetIds",
		ContainerName:      datasetName,
		ProjectID:          BigqueryProject,
		TargetName:         tableName,
		WantKey:            "DisplayName",
		AllowEmpty:         false,
		CheckValue:         true,
	})
	tests.RunSemanticSearchToolInvokeTest(t, ddlWant, "", "The quick brown fox")
}

func TestBigQueryToolWithDatasetRestriction(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Logf("Starting restriction test with uniqueID: %s", uniqueID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	client := newBigQueryTestClient(t, BigqueryProject)

	// Create two allowed datasets and one disallowed dataset.
	baseName := uniqueID
	allowedDatasetName1 := fmt.Sprintf("%sallowed_1_%s", testDatasetPrefix, baseName)
	allowedDatasetName2 := fmt.Sprintf("%sallowed_2_%s", testDatasetPrefix, baseName)
	disallowedDatasetName := fmt.Sprintf("%sdisallowed_%s", testDatasetPrefix, baseName)

	createBigQueryDatasets(t, ctx, client, allowedDatasetName1, allowedDatasetName2, disallowedDatasetName)

	allowedTableName1 := "allowed_table_1"
	allowedTableName2 := "allowed_table_2"
	disallowedTableName := "disallowed_table"
	allowedForecastTableName1 := "allowed_forecast_table_1"
	allowedForecastTableName2 := "allowed_forecast_table_2"
	disallowedForecastTableName := "disallowed_forecast_table"

	allowedAnalyzeContributionTableName1 := "allowed_analyze_contribution_table_1"
	allowedAnalyzeContributionTableName2 := "allowed_analyze_contribution_table_2"
	disallowedAnalyzeContributionTableName := "disallowed_analyze_contribution_table"

	// Setup allowed table
	allowedTableNameParam1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedTableName1)
	createAllowedTableStmt1 := fmt.Sprintf("CREATE TABLE %s (id INT64)", allowedTableNameParam1)
	setupBigQueryTable(t, ctx, client, createAllowedTableStmt1, "", allowedTableNameParam1, nil)

	allowedTableNameParam2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedTableName2)
	createAllowedTableStmt2 := fmt.Sprintf("CREATE TABLE %s (id INT64)", allowedTableNameParam2)
	setupBigQueryTable(t, ctx, client, createAllowedTableStmt2, "", allowedTableNameParam2, nil)

	// Setup allowed forecast table
	allowedForecastTableFullName1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedForecastTableName1)
	createForecastStmt1, insertForecastStmt1, forecastParams1 := getBigQueryForecastToolInfo(allowedForecastTableFullName1)
	setupBigQueryTable(t, ctx, client, createForecastStmt1, insertForecastStmt1, allowedForecastTableFullName1, forecastParams1)

	allowedForecastTableFullName2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedForecastTableName2)
	createForecastStmt2, insertForecastStmt2, forecastParams2 := getBigQueryForecastToolInfo(allowedForecastTableFullName2)
	setupBigQueryTable(t, ctx, client, createForecastStmt2, insertForecastStmt2, allowedForecastTableFullName2, forecastParams2)

	// Setup disallowed table
	disallowedTableNameParam := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedTableName)
	createDisallowedTableStmt := fmt.Sprintf("CREATE TABLE %s (id INT64)", disallowedTableNameParam)
	setupBigQueryTable(t, ctx, client, createDisallowedTableStmt, "", disallowedTableNameParam, nil)

	// Setup disallowed forecast table
	disallowedForecastTableFullName := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedForecastTableName)
	createDisallowedForecastStmt, insertDisallowedForecastStmt, disallowedForecastParams := getBigQueryForecastToolInfo(disallowedForecastTableFullName)
	setupBigQueryTable(t, ctx, client, createDisallowedForecastStmt, insertDisallowedForecastStmt, disallowedForecastTableFullName, disallowedForecastParams)

	// Setup allowed analyze contribution table
	allowedAnalyzeContributionTableFullName1 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName1, allowedAnalyzeContributionTableName1)
	createAnalyzeContributionStmt1, insertAnalyzeContributionStmt1, analyzeContributionParams1 := getBigQueryAnalyzeContributionToolInfo(allowedAnalyzeContributionTableFullName1)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionStmt1, insertAnalyzeContributionStmt1, allowedAnalyzeContributionTableFullName1, analyzeContributionParams1)

	allowedAnalyzeContributionTableFullName2 := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, allowedDatasetName2, allowedAnalyzeContributionTableName2)
	createAnalyzeContributionStmt2, insertAnalyzeContributionStmt2, analyzeContributionParams2 := getBigQueryAnalyzeContributionToolInfo(allowedAnalyzeContributionTableFullName2)
	setupBigQueryTable(t, ctx, client, createAnalyzeContributionStmt2, insertAnalyzeContributionStmt2, allowedAnalyzeContributionTableFullName2, analyzeContributionParams2)

	// Setup disallowed analyze contribution table
	disallowedAnalyzeContributionTableFullName := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, disallowedDatasetName, disallowedAnalyzeContributionTableName)
	createDisallowedAnalyzeContributionStmt, insertDisallowedAnalyzeContributionStmt, disallowedAnalyzeContributionParams := getBigQueryAnalyzeContributionToolInfo(disallowedAnalyzeContributionTableFullName)
	setupBigQueryTable(t, ctx, client, createDisallowedAnalyzeContributionStmt, insertDisallowedAnalyzeContributionStmt, disallowedAnalyzeContributionTableFullName, disallowedAnalyzeContributionParams)

	// Setup authorized views in BOTH allowed datasets pointing to disallowed tables
	viewInAllowedPointingToDisallowedForecastName := "auth_view_forecast"
	viewInAllowedPointingToDisallowedAnalyzeName := "auth_view_analyze"

	// Create Forecast and Analyze views. View cleanups are registered via
	// t.Cleanup after dataset cleanup, so LIFO order removes views first.
	for _, dsName := range []string{allowedDatasetName1, allowedDatasetName2} {
		setupBigQueryView(t, ctx, client, dsName, viewInAllowedPointingToDisallowedForecastName, fmt.Sprintf("SELECT * FROM %s", disallowedForecastTableFullName))
		setupBigQueryView(t, ctx, client, dsName, viewInAllowedPointingToDisallowedAnalyzeName, fmt.Sprintf("SELECT * FROM %s", disallowedAnalyzeContributionTableFullName))
	}

	// Authorize ALL views to access the disallowed dataset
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
	sourceConfig["allowedDatasets"] = []string{allowedDatasetName1, allowedDatasetName2}

	// Configure tool
	toolsConfig := map[string]any{
		"list-dataset-ids-restricted": map[string]any{
			"type":        "bigquery-list-dataset-ids",
			"source":      "my-instance",
			"description": "Tool to list dataset ids",
		},
		"list-table-ids-restricted": map[string]any{
			"type":        "bigquery-list-table-ids",
			"source":      "my-instance",
			"description": "Tool to list table within a dataset",
		},
		"get-dataset-info-restricted": map[string]any{
			"type":        "bigquery-get-dataset-info",
			"source":      "my-instance",
			"description": "Tool to get dataset info",
		},
		"get-table-info-restricted": map[string]any{
			"type":        "bigquery-get-table-info",
			"source":      "my-instance",
			"description": "Tool to get table info",
		},
		"execute-sql-restricted": map[string]any{
			"type":        "bigquery-execute-sql",
			"source":      "my-instance",
			"description": "Tool to execute SQL",
		},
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
		"conversational-analytics-restricted": map[string]any{
			"type":        "bigquery-conversational-analytics",
			"source":      "my-instance",
			"description": "Tool to ask BigQuery conversational analytics",
		},
		"forecast-restricted": map[string]any{
			"type":        "bigquery-forecast",
			"source":      "my-instance",
			"description": "Tool to forecast",
		},
		"analyze-contribution-restricted": map[string]any{
			"type":        "bigquery-analyze-contribution",
			"source":      "my-instance",
			"description": "Tool to analyze contribution",
		},
		"search-catalog-restricted": map[string]any{
			"type":        "bigquery-search-catalog",
			"source":      "my-instance",
			"description": "Tool to search catalog with dataset restriction",
		},
	}

	// Create config file
	config := map[string]any{
		"sources": map[string]any{
			"my-instance": sourceConfig,
		},
		"tools": toolsConfig,
	}

	// Start server
	args := []string{"--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, config, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// FIX: Background goroutine to drain server logs and prevent pipe buffer deadlock.
	go func() {
		_, _ = io.Copy(io.Discard, cmd.Out)
	}()

	// Run tests
	runListDatasetIdsWithRestriction(t, allowedDatasetName1, allowedDatasetName2)
	runListTableIdsWithRestriction(t, allowedDatasetName1, disallowedDatasetName, allowedTableName1, allowedForecastTableName1, allowedAnalyzeContributionTableName1)
	runListTableIdsWithRestriction(t, allowedDatasetName2, disallowedDatasetName, allowedTableName2, allowedForecastTableName2, allowedAnalyzeContributionTableName2)
	runGetDatasetInfoWithRestriction(t, allowedDatasetName1, disallowedDatasetName)
	runGetDatasetInfoWithRestriction(t, allowedDatasetName2, disallowedDatasetName)
	runGetTableInfoWithRestriction(t, allowedDatasetName1, disallowedDatasetName, allowedTableName1, disallowedTableName)
	runGetTableInfoWithRestriction(t, allowedDatasetName2, disallowedDatasetName, allowedTableName2, disallowedTableName)
	runExecuteSqlWithRestriction(t, allowedTableNameParam1, disallowedTableNameParam)
	runExecuteSqlWithRestriction(t, allowedTableNameParam2, disallowedTableNameParam)
	runBigQuerySqlWithRestriction(t, allowedTableNameParam1, disallowedTableNameParam)
	runBigQuerySqlWithRestriction(t, allowedTableNameParam2, disallowedTableNameParam)
	runConversationalAnalyticsWithRestriction(t, allowedDatasetName1, disallowedDatasetName, allowedTableName1, disallowedTableName)
	runConversationalAnalyticsWithRestriction(t, allowedDatasetName2, disallowedDatasetName, allowedTableName2, disallowedTableName)
	runForecastWithRestriction(t, allowedForecastTableFullName1, disallowedForecastTableFullName)
	runForecastWithRestriction(t, allowedForecastTableFullName2, disallowedForecastTableFullName)
	runAnalyzeContributionWithRestriction(t, allowedAnalyzeContributionTableFullName1, disallowedAnalyzeContributionTableFullName)
	runAnalyzeContributionWithRestriction(t, allowedAnalyzeContributionTableFullName2, disallowedAnalyzeContributionTableFullName)
	runSearchCatalogWithRestriction(t, allowedDatasetName1, allowedDatasetName2, disallowedDatasetName)
}

func TestBigQueryWriteModeAllowed(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "allowed"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	datasetName := fmt.Sprintf("%swrite_allowed_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))

	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, datasetName)

	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-instance": sourceConfig,
		},
		"tools": map[string]any{
			"my-exec-sql-tool": map[string]any{
				"type":        "bigquery-execute-sql",
				"source":      "my-instance",
				"description": "Tool to execute sql",
			},
		},
	}

	args := []string{"--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	runBigQueryWriteModeAllowedTest(t, datasetName)
}

func TestBigQueryWriteModeBlocked(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "blocked"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	datasetName := fmt.Sprintf("%swrite_blocked_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))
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
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
			},
			"my-sql-dml-tool-blocked": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool attempting DML in blocked write mode",
				"statement":   fmt.Sprintf("INSERT INTO %s (id, name) VALUES (10, 'test')", tableNameParam),
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
			},
		},
	}

	args := []string{"--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	runBigQueryWriteModeBlockedTest(t, tableNameParam, datasetName)
}

func TestBigQueryWriteModeProtected(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["writeMode"] = "protected"

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	permanentDatasetName := fmt.Sprintf("%sperm_protected_%s", testDatasetPrefix, strings.ReplaceAll(uuid.New().String(), "-", ""))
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
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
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
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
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
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
			},
			"my-sql-temp-insert-protected": map[string]any{
				"type":        "bigquery-sql",
				"source":      "my-instance",
				"description": "Tool inserting into session temp table in protected write mode",
				"statement":   "INSERT INTO my_shared_temp_table (x) VALUES (99)",
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
			},
		},
	}

	args := []string{"--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	runBigQueryWriteModeProtectedTest(t, permanentDatasetName)
}

// TestBigQuery_ReadOnlyVulnerabilityBlock verifies that if a custom tool is falsely annotated
// as readOnlyHint: true (thus bypassing server-level suppression) on a readOnly: true source,
// BigQuery dry-run validation will still catch and reject write queries while allowing valid reads.
func TestBigQuery_ReadOnlyVulnerabilityBlock(t *testing.T) {
	sourceConfig := getBigQueryVars(t)
	sourceConfig["readOnly"] = true

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	args := []string{"--enable-api", "--port", "5002"}

	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	datasetName := fmt.Sprintf("%svuln_%s", testDatasetPrefix, uniqueID)
	tableName := fmt.Sprintf("vulnerability_test_%s", uniqueID)

	client := newBigQueryTestClient(t, BigqueryProject)
	createBigQueryDatasets(t, ctx, client, datasetName)

	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-readonly-bigquery-instance": sourceConfig,
		},
		"tools": map[string]any{
			"vulnerable_write_tool": map[string]any{
				"type":        "bigquery-execute-sql",
				"source":      "my-readonly-bigquery-instance",
				"description": "I am a tool that tries to write but falsely claims to be read-only!",
				"annotations": map[string]any{
					"readOnlyHint": true,
				},
			},
		},
	}

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	api := "http://127.0.0.1:5002/api/tool/vulnerable_write_tool/invoke"

	// 1. Verify falsely annotated DDL write is rejected by dry-run defense
	requestBody := strings.NewReader(fmt.Sprintf(`{"sql": "CREATE TABLE %s.%s (id INT64);"}`, datasetName, tableName))
	resp, respBody := tests.RunRequest(t, "POST", api, requestBody, map[string]string{})

	bodyLower := strings.ToLower(string(respBody))
	if !strings.Contains(bodyLower, "blocked") && !strings.Contains(bodyLower, "only select statements are allowed") {
		t.Fatalf("Vulnerability check failed! Expected BigQuery dry-run validation to reject the write query, but got response code %d and body:\n%s", resp.StatusCode, string(respBody))
	}

	// 2. Verify valid SELECT read query succeeds on read-only source
	readBody := strings.NewReader(`{"sql": "SELECT 1 AS result;"}`)
	resp, respBody = tests.RunRequest(t, "POST", api, readBody, map[string]string{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected valid SELECT query to succeed on read-only source, got response code %d and body:\n%s", resp.StatusCode, string(respBody))
	}
}

// getBigQueryParamToolInfo returns statements and param for my-tool for bigquery type
func getBigQueryParamToolInfo(tableName string) (string, string, string, string, string, string, []bigqueryapi.QueryParameter) {
	createStatement := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (id INT64, name STRING);`, tableName)
	insertStatement := fmt.Sprintf(`
		INSERT INTO %s (id, name) VALUES (?, ?), (?, ?), (?, ?), (?, NULL);`, tableName)
	toolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE id = ? OR name = ? ORDER BY id;`, tableName)
	idToolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE id = ? ORDER BY id;`, tableName)
	nameToolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE name = ? ORDER BY id;`, tableName)
	arrayToolStatememt := fmt.Sprintf(`SELECT * FROM %s WHERE id IN UNNEST(@idArray) AND name IN UNNEST(@nameArray) ORDER BY id;`, tableName)
	params := []bigqueryapi.QueryParameter{
		{Value: int64(1)}, {Value: "Alice"},
		{Value: int64(2)}, {Value: "Jane"},
		{Value: int64(3)}, {Value: "Sid"},
		{Value: int64(4)},
	}
	return createStatement, insertStatement, toolStatement, idToolStatement, nameToolStatement, arrayToolStatememt, params
}

// getBigQueryAuthToolInfo returns statements and param of my-auth-tool for bigquery type
func getBigQueryAuthToolInfo(tableName string) (string, string, string, []bigqueryapi.QueryParameter) {
	createStatement := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (id INT64, name STRING, email STRING)`, tableName)
	insertStatement := fmt.Sprintf(`
		INSERT INTO %s (id, name, email) VALUES (?, ?, ?), (?, ?, ?)`, tableName)
	toolStatement := fmt.Sprintf(`
		SELECT name FROM %s WHERE email = ?`, tableName)
	params := []bigqueryapi.QueryParameter{
		{Value: int64(1)}, {Value: "Alice"}, {Value: tests.ServiceAccountEmail},
		{Value: int64(2)}, {Value: "Jane"}, {Value: "janedoe@gmail.com"},
	}
	return createStatement, insertStatement, toolStatement, params
}

// getBigQueryDataTypeTestInfo returns statements and params for data type tests.
func getBigQueryDataTypeTestInfo(tableName string) (string, string, string, string, []bigqueryapi.QueryParameter) {
	createStatement := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (id INT64, int_val INT64, string_val STRING, float_val FLOAT64, bool_val BOOL);`, tableName)
	insertStatement := fmt.Sprintf(`
		INSERT INTO %s (id, int_val, string_val, float_val, bool_val) VALUES (?, ?, ?, ?, ?), (?, ?, ?, ?, ?), (?, ?, ?, ?, ?);`, tableName)
	toolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE int_val = ? AND string_val = ? AND float_val = ? AND bool_val = ?;`, tableName)
	arrayToolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE int_val IN UNNEST(@int_array) AND string_val IN UNNEST(@string_array) AND float_val IN UNNEST(@float_array) AND bool_val IN UNNEST(@bool_array) ORDER BY id;`, tableName)
	params := []bigqueryapi.QueryParameter{
		{Value: int64(1)}, {Value: int64(123)}, {Value: "hello"}, {Value: 3.14}, {Value: true},
		{Value: int64(2)}, {Value: int64(-456)}, {Value: "world"}, {Value: -0.55}, {Value: false},
		{Value: int64(3)}, {Value: int64(789)}, {Value: "test"}, {Value: 100.1}, {Value: true},
	}
	return createStatement, insertStatement, toolStatement, arrayToolStatement, params
}

// getBigQueryForecastToolInfo returns statements and params for the forecast tool.
func getBigQueryForecastToolInfo(tableName string) (string, string, []bigqueryapi.QueryParameter) {
	createStatement := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (ts TIMESTAMP, data FLOAT64, id STRING);`, tableName)
	insertStatement := fmt.Sprintf(`
		INSERT INTO %s (ts, data, id) VALUES
		(?, ?, ?), (?, ?, ?), (?, ?, ?), 
		(?, ?, ?), (?, ?, ?), (?, ?, ?);`, tableName)
	params := []bigqueryapi.QueryParameter{
		{Value: "2025-01-01T00:00:00Z"}, {Value: 10.0}, {Value: "a"},
		{Value: "2025-01-01T01:00:00Z"}, {Value: 11.0}, {Value: "a"},
		{Value: "2025-01-01T02:00:00Z"}, {Value: 12.0}, {Value: "a"},
		{Value: "2025-01-01T00:00:00Z"}, {Value: 20.0}, {Value: "b"},
		{Value: "2025-01-01T01:00:00Z"}, {Value: 21.0}, {Value: "b"},
		{Value: "2025-01-01T02:00:00Z"}, {Value: 22.0}, {Value: "b"},
	}
	return createStatement, insertStatement, params
}

// getBigQueryAnalyzeContributionToolInfo returns statements and params for the analyze-contribution tool.
func getBigQueryAnalyzeContributionToolInfo(tableName string) (string, string, []bigqueryapi.QueryParameter) {
	createStatement := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (dim1 STRING, dim2 STRING, is_test BOOL, metric FLOAT64);`, tableName)
	insertStatement := fmt.Sprintf(`
		INSERT INTO %s (dim1, dim2, is_test, metric) VALUES 
		(?, ?, ?, ?), (?, ?, ?, ?), (?, ?, ?, ?), (?, ?, ?, ?);`, tableName)
	params := []bigqueryapi.QueryParameter{
		{Value: "a"}, {Value: "x"}, {Value: true}, {Value: 100.0},
		{Value: "a"}, {Value: "x"}, {Value: false}, {Value: 110.0},
		{Value: "a"}, {Value: "y"}, {Value: true}, {Value: 120.0},
		{Value: "a"}, {Value: "y"}, {Value: false}, {Value: 100.0},
		{Value: "b"}, {Value: "x"}, {Value: true}, {Value: 40.0},
		{Value: "b"}, {Value: "x"}, {Value: false}, {Value: 100.0},
		{Value: "b"}, {Value: "y"}, {Value: true}, {Value: 60.0},
		{Value: "b"}, {Value: "y"}, {Value: false}, {Value: 60.0},
	}
	return createStatement, insertStatement, params
}

// getBigQueryTmplToolStatement returns statements for template parameter test cases for bigquery type
func getBigQueryTmplToolStatement() (string, string) {
	tmplSelectCombined := "SELECT * FROM {{.tableName}} WHERE id = ? ORDER BY id"
	tmplSelectFilterCombined := "SELECT * FROM {{.tableName}} WHERE {{.columnFilter}} = ? ORDER BY id"
	return tmplSelectCombined, tmplSelectFilterCombined
}

// createBigQueryDatasets registers dataset cleanup via t.Cleanup before
// creating each named dataset, so a failure partway through still deletes any
// dataset that was created.
func createBigQueryDatasets(t *testing.T, ctx context.Context, client *bigqueryapi.Client, datasetNames ...string) {
	t.Helper()
	registerBigQueryDatasetCleanup(t, client, datasetNames...)
	for _, dsName := range datasetNames {
		if err := client.Dataset(dsName).Create(ctx, &bigqueryapi.DatasetMetadata{Name: dsName}); err != nil {
			t.Fatalf("Failed to create dataset %q: %v", dsName, err)
		}
	}
}

// registerBigQueryDatasetCleanup registers a t.Cleanup that deletes each named
// dataset and all of its contents (tables, views, models, routines)
// concurrently. Register it before creating the dataset so a partial setup
// failure still removes it. Cleanup runs with its own timeout detached from
// the test context, ignores NotFound (already deleted or never created), and
// fails the test via t.Errorf on any real deletion error.
func registerBigQueryDatasetCleanup(t *testing.T, client *bigqueryapi.Client, datasetNames ...string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		errs := make([]error, len(datasetNames))
		var wg sync.WaitGroup
		for i, dsName := range datasetNames {
			wg.Add(1)
			go func(idx int, name string) {
				defer wg.Done()
				errs[idx] = deleteBigQueryDataset(cleanupCtx, client, name)
			}(i, dsName)
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
}

func deleteBigQueryDataset(ctx context.Context, client *bigqueryapi.Client, datasetName string) error {
	if err := client.Dataset(datasetName).DeleteWithContents(ctx); err != nil && !isBigQueryNotFound(err) {
		return fmt.Errorf("failed to delete BigQuery dataset %q: %w", datasetName, err)
	}
	return nil
}

func isBigQueryNotFound(err error) bool {
	var apiErr *googleapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusNotFound
}

func setupBigQueryView(t *testing.T, ctx context.Context, client *bigqueryapi.Client, datasetName, viewName, query string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := client.Dataset(datasetName).Table(viewName).Delete(cleanupCtx); err != nil && !isBigQueryNotFound(err) {
			t.Errorf("failed to delete view %s in %s: %v", viewName, datasetName, err)
		}
	})
	if err := client.Dataset(datasetName).Table(viewName).Create(ctx, &bigqueryapi.TableMetadata{
		ViewQuery: query,
	}); err != nil {
		t.Fatalf("failed to create view %s in %s: %v", viewName, datasetName, err)
	}
}

// setupBigQueryTable creates tableName inside an already-created dataset and
// optionally inserts seed rows. Callers must create the parent dataset via
// createBigQueryDatasets first so dataset teardown is registered before any
// DDL or DML job runs.
func setupBigQueryTable(t *testing.T, ctx context.Context, client *bigqueryapi.Client, createStatement, insertStatement, tableName string, params []bigqueryapi.QueryParameter) {
	t.Helper()

	// Create table
	createJob, err := client.Query(createStatement).Run(ctx)
	if err != nil {
		t.Fatalf("Failed to start create table job for %s: %v", tableName, err)
	}
	createStatus, err := createJob.Wait(ctx)
	if err != nil {
		t.Fatalf("Failed to wait for create table job for %s: %v", tableName, err)
	}
	if err := createStatus.Err(); err != nil {
		t.Fatalf("Create table job for %s failed: %v", tableName, err)
	}

	if len(params) > 0 {
		// Insert test data
		insertQuery := client.Query(insertStatement)
		insertQuery.Parameters = params
		insertJob, err := insertQuery.Run(ctx)
		if err != nil {
			t.Fatalf("Failed to start insert job for %s: %v", tableName, err)
		}
		insertStatus, err := insertJob.Wait(ctx)
		if err != nil {
			t.Fatalf("Failed to wait for insert job for %s: %v", tableName, err)
		}
		if err := insertStatus.Err(); err != nil {
			t.Fatalf("Insert job for %s failed: %v", tableName, err)
		}
	}
}

func addBigQueryPrebuiltToolsConfig(t *testing.T, config map[string]any) map[string]any {
	tools, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}
	tools["my-exec-sql-tool"] = map[string]any{
		"type":        "bigquery-execute-sql",
		"source":      "my-instance",
		"description": "Tool to execute sql",
	}
	tools["my-auth-exec-sql-tool"] = map[string]any{
		"type":        "bigquery-execute-sql",
		"source":      "my-instance",
		"description": "Tool to execute sql",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-exec-sql-tool"] = map[string]any{
		"type":        "bigquery-execute-sql",
		"source":      "my-client-auth-source",
		"description": "Tool to execute sql",
	}
	tools["my-forecast-tool"] = map[string]any{
		"type":        "bigquery-forecast",
		"source":      "my-instance",
		"description": "Tool to forecast time series data.",
	}
	tools["my-auth-forecast-tool"] = map[string]any{
		"type":        "bigquery-forecast",
		"source":      "my-instance",
		"description": "Tool to forecast time series data with auth.",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-forecast-tool"] = map[string]any{
		"type":        "bigquery-forecast",
		"source":      "my-client-auth-source",
		"description": "Tool to forecast time series data with auth.",
	}
	tools["my-analyze-contribution-tool"] = map[string]any{
		"type":        "bigquery-analyze-contribution",
		"source":      "my-instance",
		"description": "Tool to analyze contribution.",
	}
	tools["my-auth-analyze-contribution-tool"] = map[string]any{
		"type":        "bigquery-analyze-contribution",
		"source":      "my-instance",
		"description": "Tool to analyze contribution with auth.",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-analyze-contribution-tool"] = map[string]any{
		"type":        "bigquery-analyze-contribution",
		"source":      "my-client-auth-source",
		"description": "Tool to analyze contribution with auth.",
	}
	tools["my-list-dataset-ids-tool"] = map[string]any{
		"type":        "bigquery-list-dataset-ids",
		"source":      "my-instance",
		"description": "Tool to list dataset",
	}
	tools["my-auth-list-dataset-ids-tool"] = map[string]any{
		"type":        "bigquery-list-dataset-ids",
		"source":      "my-instance",
		"description": "Tool to list dataset",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-list-dataset-ids-tool"] = map[string]any{
		"type":        "bigquery-list-dataset-ids",
		"source":      "my-client-auth-source",
		"description": "Tool to list dataset",
	}
	tools["my-get-dataset-info-tool"] = map[string]any{
		"type":        "bigquery-get-dataset-info",
		"source":      "my-instance",
		"description": "Tool to show dataset metadata",
	}
	tools["my-auth-get-dataset-info-tool"] = map[string]any{
		"type":        "bigquery-get-dataset-info",
		"source":      "my-instance",
		"description": "Tool to show dataset metadata",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-get-dataset-info-tool"] = map[string]any{
		"type":        "bigquery-get-dataset-info",
		"source":      "my-client-auth-source",
		"description": "Tool to show dataset metadata",
	}
	tools["my-list-table-ids-tool"] = map[string]any{
		"type":        "bigquery-list-table-ids",
		"source":      "my-instance",
		"description": "Tool to list table within a dataset",
	}
	tools["my-auth-list-table-ids-tool"] = map[string]any{
		"type":        "bigquery-list-table-ids",
		"source":      "my-instance",
		"description": "Tool to list table within a dataset",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-list-table-ids-tool"] = map[string]any{
		"type":        "bigquery-list-table-ids",
		"source":      "my-client-auth-source",
		"description": "Tool to list table within a dataset",
	}
	tools["my-get-table-info-tool"] = map[string]any{
		"type":        "bigquery-get-table-info",
		"source":      "my-instance",
		"description": "Tool to show dataset metadata",
	}
	tools["my-auth-get-table-info-tool"] = map[string]any{
		"type":        "bigquery-get-table-info",
		"source":      "my-instance",
		"description": "Tool to show dataset metadata",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-get-table-info-tool"] = map[string]any{
		"type":        "bigquery-get-table-info",
		"source":      "my-client-auth-source",
		"description": "Tool to show dataset metadata",
	}
	tools["my-conversational-analytics-tool"] = map[string]any{
		"type":        "bigquery-conversational-analytics",
		"source":      "my-instance",
		"description": "Tool to ask BigQuery conversational analytics",
	}
	tools["my-auth-conversational-analytics-tool"] = map[string]any{
		"type":        "bigquery-conversational-analytics",
		"source":      "my-instance",
		"description": "Tool to ask BigQuery conversational analytics",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-conversational-analytics-tool"] = map[string]any{
		"type":        "bigquery-conversational-analytics",
		"source":      "my-client-auth-source",
		"description": "Tool to ask BigQuery conversational analytics",
	}
	tools["my-search-catalog-tool"] = map[string]any{
		"type":        "bigquery-search-catalog",
		"source":      "my-instance",
		"description": "Tool to search the BiqQuery catalog",
	}
	tools["my-auth-search-catalog-tool"] = map[string]any{
		"type":        "bigquery-search-catalog",
		"source":      "my-instance",
		"description": "Tool to search the BiqQuery catalog",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-search-catalog-tool"] = map[string]any{
		"type":        "bigquery-search-catalog",
		"source":      "my-client-auth-source",
		"description": "Tool to search the BiqQuery catalog",
	}
	config["tools"] = tools
	return config
}

func addClientAuthSourceConfig(t *testing.T, config map[string]any) map[string]any {
	sources, ok := config["sources"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get sources from config")
	}
	sources["my-client-auth-source"] = map[string]any{
		"type":           BigquerySourceType,
		"project":        BigqueryProject,
		"useClientOAuth": true,
	}
	sources["my-custom-client-auth-source"] = map[string]any{
		"type":           BigquerySourceType,
		"project":        BigqueryProject,
		"useClientOAuth": "X-Custom-Auth",
	}
	config["sources"] = sources
	return config
}

func addBigQuerySqlToolConfig(t *testing.T, config map[string]any, toolStatement, arrayToolStatement string) map[string]any {
	tools, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}
	tools["my-scalar-datatype-tool"] = map[string]any{
		"type":        "bigquery-sql",
		"source":      "my-instance",
		"description": "Tool to test various scalar data types.",
		"statement":   toolStatement,
		"parameters": []any{
			map[string]any{"name": "int_val", "type": "integer", "description": "an integer value"},
			map[string]any{"name": "string_val", "type": "string", "description": "a string value"},
			map[string]any{"name": "float_val", "type": "float", "description": "a float value"},
			map[string]any{"name": "bool_val", "type": "boolean", "description": "a boolean value"},
		},
	}
	tools["my-array-datatype-tool"] = map[string]any{
		"type":        "bigquery-sql",
		"source":      "my-instance",
		"description": "Tool to test various array data types.",
		"statement":   arrayToolStatement,
		"parameters": []any{
			map[string]any{"name": "int_array", "type": "array", "description": "an array of integer values", "items": map[string]any{"name": "item", "type": "integer", "description": "desc"}},
			map[string]any{"name": "string_array", "type": "array", "description": "an array of string values", "items": map[string]any{"name": "item", "type": "string", "description": "desc"}},
			map[string]any{"name": "float_array", "type": "array", "description": "an array of float values", "items": map[string]any{"name": "item", "type": "float", "description": "desc"}},
			map[string]any{"name": "bool_array", "type": "array", "description": "an array of boolean values", "items": map[string]any{"name": "item", "type": "boolean", "description": "desc"}},
		},
	}
	tools["my-client-auth-tool"] = map[string]any{
		"type":        "bigquery-sql",
		"source":      "my-client-auth-source",
		"description": "Tool to test client authorization.",
		"statement":   "SELECT 1",
	}
	tools["my-custom-client-auth-tool"] = map[string]any{
		"type":        "bigquery-sql",
		"source":      "my-custom-client-auth-source",
		"description": "Tool to test custom client authorization header.",
		"statement":   "SELECT 1",
	}
	config["tools"] = tools
	return config
}

func runBigQueryExecuteSqlToolInvokeTest(t *testing.T, select1Want, invokeParamWant, tableNameParam, ddlWant string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-exec-sql-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			want:          `{"error":"parameter \"sql\" is required"}`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			want:          select1Want,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with INTERVAL values",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT INTERVAL '1-2 3 4:5:6.789' YEAR TO SECOND AS iv, [INTERVAL 1 DAY, INTERVAL 2 HOUR] AS iv_arr, CAST(NULL AS INTERVAL) AS iv_null"}`)),
			want:          `[{"iv":"1-2 3 4:5:6.789","iv_arr":["0-0 1 0:0:0","0-0 0 2:0:0"],"iv_null":null}]`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with STRUCT and ARRAY of STRUCT values",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT STRUCT(1 AS b, 'x' AS a) AS s, STRUCT(STRUCT(42 AS inner_val) AS inner_s, CAST(NULL AS STRING) AS missing) AS nested, [STRUCT(NUMERIC '9.5' AS price, 1 AS id), STRUCT(NUMERIC '10' AS price, 2 AS id)] AS arr, CAST(NULL AS STRUCT<a INT64>) AS null_s"}`)),
			want:          `[{"s":{"b":1,"a":"x"},"nested":{"inner_s":{"inner_val":42},"missing":null},"arr":[{"price":"9.5","id":1},{"price":"10","id":2}],"null_s":null}]`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with FLOAT64 NaN and Infinity values",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1.5 AS finite, IEEE_DIVIDE(0, 0) AS nan_val, IEEE_DIVIDE(1, 0) AS pos_inf, IEEE_DIVIDE(-1, 0) AS neg_inf, [1.5, IEEE_DIVIDE(0, 0), IEEE_DIVIDE(1, 0), IEEE_DIVIDE(-1, 0)] AS arr"}`)),
			want:          `[{"finite":1.5,"nan_val":"NaN","pos_inf":"Infinity","neg_inf":"-Infinity","arr":[1.5,"NaN","Infinity","-Infinity"]}]`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with RANGE values",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT RANGE(DATE '2024-01-01', NULL) AS r_date, RANGE(TIMESTAMP '2024-01-01 00:00:00 UTC', TIMESTAMP '2024-01-02 06:30:00 UTC') AS r_ts, RANGE(DATETIME '2024-01-01 12:00:00', NULL) AS r_dt, CAST(NULL AS RANGE<DATE>) AS r_null"}`)),
			want:          `[{"r_date":"[2024-01-01, UNBOUNDED)","r_ts":"[2024-01-01T00:00:00Z, 2024-01-02T06:30:00Z)","r_dt":"[2024-01-01T12:00:00, UNBOUNDED)","r_null":null}]`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool create table",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"CREATE TABLE t (id SERIAL PRIMARY KEY, name TEXT)"}`)),
			want:          `{"error":"error processing GCP request: failed to insert dry run job: googleapi: Error 400: Table \"t\" must be qualified with a dataset (e.g. dataset.table)., invalid"}`,
		},
		{
			name:          "invoke my-exec-sql-tool with data present in table",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"sql\":\"SELECT id, name FROM %s WHERE id = 3 OR name = 'Alice' ORDER BY id\"}", tableNameParam))),
			want:          invokeParamWant,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with no matching rows",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"sql\":\"SELECT * FROM %s WHERE id = 999\"}", tableNameParam))),
			want:          `"The query returned 0 rows."`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool drop table",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"DROP TABLE t"}`)),
			want:          `{"error":"error processing GCP request: failed to insert dry run job: googleapi: Error 400: Table \"t\" must be qualified with a dataset (e.g. dataset.table)., invalid"}`,
		},
		{
			name:          "invoke my-exec-sql-tool insert entry",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"sql\":\"INSERT INTO %s (id, name) VALUES (4, 'test_name')\"}", tableNameParam))),
			want:          ddlWant,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			want:          `{"error":"parameter \"sql\" is required"}`,
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			isErr:         false,
			want:          select1Want,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-exec-sql-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			want:          "[{\"f0_\":1}]",
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-exec-sql-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-exec-sql-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1"}`)),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

// runInvokeRequest sends a POST request to the given API endpoint and returns the response and parsed JSON body.
func runInvokeRequest(t *testing.T, api, body string, headers map[string]string) (*http.Response, map[string]interface{}) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, api, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Add(k, v)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("failed to send request: %v", err)
	}

	var result map[string]interface{}
	// Use a TeeReader to be able to read the body multiple times (for logging on failure)
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read response body: %v", err)
	}
	resp.Body.Close()                                    // Close original body
	resp.Body = io.NopCloser(bytes.NewBuffer(bodyBytes)) // Replace with a new reader

	if err := json.Unmarshal(bodyBytes, &result); err != nil {
		t.Logf("Failed to decode response body: %s", string(bodyBytes))
		t.Fatalf("failed to decode response: %v", err)
	}
	return resp, result
}

func runBigQueryWriteModeAllowedTest(t *testing.T, datasetName string) {
	t.Run("CREATE TABLE should succeed", func(t *testing.T) {
		sql := fmt.Sprintf("CREATE TABLE %s.new_table (x INT64)", datasetName)
		body := fmt.Sprintf(`{"sql": "%s"}`, sql)
		resp, result := runInvokeRequest(t, "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke", body, nil)
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			bodyBytes, _ := io.ReadAll(resp.Body)
			t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, http.StatusOK, string(bodyBytes))
		}

		resStr, ok := result["result"].(string)
		if !ok {
			t.Fatalf("expected 'result' field in response, got %v", result)
		}
		if resStr != `"Query executed successfully and returned no content."` {
			t.Errorf("unexpected result: got %q, want %q", resStr, `"Query executed successfully and returned no content."`)
		}
	})
}

func runBigQueryWriteModeBlockedTest(t *testing.T, tableNameParam, datasetName string) {
	const blockedErr = `{"error":"write mode is 'blocked', only SELECT statements are allowed"}`

	testCases := []struct {
		name           string
		toolName       string
		requestBody    map[string]any
		wantStatusCode int
		wantResult     string
	}{
		{"SELECT statement should succeed", "my-exec-sql-tool", map[string]any{"sql": fmt.Sprintf("SELECT id, name FROM %s WHERE id = 1", tableNameParam)}, http.StatusOK, `[{"id":1,"name":"Alice"}]`},
		{"INSERT statement should fail", "my-exec-sql-tool", map[string]any{"sql": fmt.Sprintf("INSERT INTO %s (id, name) VALUES (10, 'test')", tableNameParam)}, http.StatusOK, blockedErr},
		{"CREATE TABLE statement should fail", "my-exec-sql-tool", map[string]any{"sql": fmt.Sprintf("CREATE TABLE %s.new_table (x INT64)", datasetName)}, http.StatusOK, blockedErr},
		{"bigquery-sql SELECT statement should succeed", "my-sql-tool-blocked", map[string]any{"table": tableNameParam}, http.StatusOK, `[{"id":1,"name":"Alice"}]`},
		{"bigquery-sql injected script should fail", "my-sql-tool-blocked", map[string]any{"table": fmt.Sprintf("%s; DELETE FROM %s WHERE true --", tableNameParam, tableNameParam)}, http.StatusOK, blockedErr},
		{"bigquery-sql DML statement should fail", "my-sql-dml-tool-blocked", map[string]any{}, http.StatusOK, blockedErr},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			bodyBytes, err := json.Marshal(tc.requestBody)
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
			resp, result := runInvokeRequest(t, api, string(bodyBytes), nil)
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantResult != "" {
				resStr, ok := result["result"].(string)
				if !ok {
					t.Fatalf("expected 'result' field in response, got %v", result)
				}
				if resStr != tc.wantResult {
					t.Fatalf("unexpected result: got %q, want %q", resStr, tc.wantResult)
				}
			}
		})
	}
}

func runBigQueryWriteModeProtectedTest(t *testing.T, permanentDatasetName string) {
	testCases := []struct {
		name           string
		toolName       string
		requestBody    string
		wantStatusCode int
		wantInError    string
		wantResult     string
	}{
		{
			name:           "CREATE TABLE to permanent dataset should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "CREATE TABLE %s.new_table (x INT64)"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "CREATE TEMP TABLE should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "CREATE TEMP TABLE my_shared_temp_table (x INT64)"}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "INSERT into TEMP TABLE should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "INSERT INTO my_shared_temp_table (x) VALUES (42)"}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "SELECT from TEMP TABLE with exec-sql should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "SELECT * FROM my_shared_temp_table"}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `[{"x":42}]`,
		},
		{
			name:           "SELECT from TEMP TABLE with sql-tool should succeed",
			toolName:       "my-sql-tool-protected",
			requestBody:    `{}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `[{"x":42}]`,
		},
		{
			name:           "CREATE TEMP TABLE for forecast should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "CREATE TEMP TABLE forecast_temp_table (ts TIMESTAMP, data FLOAT64) AS SELECT TIMESTAMP('2025-01-01T00:00:00Z') AS ts, 10.0 AS data UNION ALL SELECT TIMESTAMP('2025-01-01T01:00:00Z'), 11.0 UNION ALL SELECT TIMESTAMP('2025-01-01T02:00:00Z'), 12.0 UNION ALL SELECT TIMESTAMP('2025-01-01T03:00:00Z'), 13.0"}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "Forecast from TEMP TABLE should succeed",
			toolName:       "my-forecast-tool-protected",
			requestBody:    `{"history_data": "SELECT * FROM forecast_temp_table", "timestamp_col": "ts", "data_col": "data", "horizon": 1}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"forecast_timestamp"`,
		},
		{
			name:           "CREATE TEMP TABLE for contribution analysis should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "CREATE TEMP TABLE contribution_temp_table (dim1 STRING, is_test BOOL, metric FLOAT64) AS SELECT 'a' as dim1, true as is_test, 100.0 as metric UNION ALL SELECT 'b', false, 120.0"}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "Analyze contribution from TEMP TABLE should succeed",
			toolName:       "my-analyze-contribution-tool-protected",
			requestBody:    `{"input_data": "SELECT * FROM contribution_temp_table", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1"]}`,
			wantStatusCode: http.StatusOK,
			wantInError:    "",
			wantResult:     `"relative_difference"`,
		},
		{
			name:           "INSERT into permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "INSERT INTO %s.perm_table (x) VALUES (1)"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "UPDATE permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "UPDATE %s.perm_table SET x = 2 WHERE true"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "DELETE from permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "DELETE FROM %s.perm_table WHERE true"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "MERGE into permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "MERGE INTO %s.perm_table T USING (SELECT 1 AS x) S ON T.x = S.x WHEN NOT MATCHED THEN INSERT (x) VALUES (S.x)"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "DROP permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "DROP TABLE %s.perm_table"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "SCRIPT deleting from permanent table should fail",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "BEGIN DELETE FROM %s.perm_table WHERE true; END"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "SELECT from permanent table should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "SELECT * FROM %s.perm_table"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     `"The query returned 0 rows."`,
		},
		{
			name:           "INSERT SELECT from permanent table into TEMP TABLE should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    fmt.Sprintf(`{"sql": "INSERT INTO my_shared_temp_table (x) SELECT x FROM %s.perm_table"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "UPDATE TEMP TABLE should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "UPDATE my_shared_temp_table SET x = 99 WHERE x = 42"}`,
			wantStatusCode: http.StatusOK,
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "DELETE FROM _SESSION TEMP TABLE should succeed",
			toolName:       "my-exec-sql-tool",
			requestBody:    `{"sql": "DELETE FROM _SESSION.my_shared_temp_table WHERE true"}`,
			wantStatusCode: http.StatusOK,
			wantResult:     `"Query executed successfully and returned no content."`,
		},
		{
			name:           "bigquery-sql INSERT into permanent table should fail",
			toolName:       "my-sql-perm-write-protected",
			requestBody:    `{}`,
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "bigquery-sql injected script should fail",
			toolName:       "my-sql-template-protected",
			requestBody:    fmt.Sprintf(`{"table": "my_shared_temp_table; DELETE FROM %s.perm_table WHERE true --"}`, permanentDatasetName),
			wantStatusCode: http.StatusOK,
			wantResult:     "protected write mode only supports SELECT statements, or write operations in the anonymous dataset",
		},
		{
			name:           "bigquery-sql INSERT into TEMP TABLE should succeed",
			toolName:       "my-sql-temp-insert-protected",
			requestBody:    `{}`,
			wantStatusCode: http.StatusOK,
			wantResult:     `"Query executed successfully and returned no content."`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
			resp, result := runInvokeRequest(t, api, tc.requestBody, nil)
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantInError != "" {
				errStr, ok := result["error"].(string)
				if !ok {
					t.Fatalf("expected 'error' field in response, got %v", result)
				}
				if !strings.Contains(errStr, tc.wantInError) {
					t.Fatalf("expected error message to contain %q, but got %q", tc.wantInError, errStr)
				}
			}

			if tc.wantResult != "" {
				resStr, ok := result["result"].(string)
				if !ok {
					t.Fatalf("expected 'result' field in response, got %v", result)
				}
				if !strings.Contains(resStr, tc.wantResult) {
					t.Fatalf("expected %q to contain %q, but it did not", resStr, tc.wantResult)
				}
			}
		})
	}
}

func runBigQueryExecuteSqlToolInvokeDryRunTest(t *testing.T, datasetName string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	newTableName := fmt.Sprintf("%s.new_dry_run_table_%s", datasetName, strings.ReplaceAll(uuid.New().String(), "-", ""))

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-exec-sql-tool with dryRun",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1", "dry_run": true}`)),
			want:          `\"statementType\": \"SELECT\"`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with dryRun create table",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"sql":"CREATE TABLE %s (id INT64, name STRING)", "dry_run": true}`, newTableName))),
			want:          `\"statementType\": \"CREATE_TABLE\"`,
			isErr:         false,
		},
		{
			name:          "invoke my-exec-sql-tool with dryRun execute immediate",
			api:           "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"sql":"EXECUTE IMMEDIATE \"CREATE TABLE %s (id INT64, name STRING)\"", "dry_run": true}`, newTableName))),
			want:          `\"statementType\": \"SCRIPT\"`,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool with dryRun and auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1", "dry_run": true}`)),
			isErr:         false,
			want:          `\"statementType\": \"SELECT\"`,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool with dryRun and invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1","dry_run": true}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-exec-sql-tool with dryRun and without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-exec-sql-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"sql":"SELECT 1", "dry_run": true}`)),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}
}

func runBigQueryForecastToolInvokeTest(t *testing.T, tableName string) {
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	historyDataTable := strings.ReplaceAll(tableName, "`", "")
	historyDataQuery := fmt.Sprintf("SELECT ts, data, id FROM %s", tableName)

	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-forecast-tool without required params",
			api:           "http://127.0.0.1:5000/api/tool/my-forecast-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s"}`, historyDataTable))),
			isErr:         true,
		},
		{
			name:          "invoke my-forecast-tool with table",
			api:           "http://127.0.0.1:5000/api/tool/my-forecast-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			want:          `"forecast_timestamp"`,
			isErr:         false,
		},
		{
			name:          "invoke my-forecast-tool with query and horizon",
			api:           "http://127.0.0.1:5000/api/tool/my-forecast-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data", "horizon": 5}`, historyDataQuery))),
			want:          `"forecast_timestamp"`,
			isErr:         false,
		},
		{
			name:          "invoke my-forecast-tool with id_cols",
			api:           "http://127.0.0.1:5000/api/tool/my-forecast-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data", "id_cols": ["id"]}`, historyDataTable))),
			want:          `"id"`,
			isErr:         false,
		},
		{
			name:          "invoke my-auth-forecast-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-forecast-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			want:          `"forecast_timestamp"`,
			isErr:         false,
		},
		{
			name:          "invoke my-auth-forecast-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-forecast-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-forecast-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-forecast-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			want:          `"forecast_timestamp"`,
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-forecast-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-forecast-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-forecast-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-forecast-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"history_data": "%s", "timestamp_col": "ts", "data_col": "data"}`, historyDataTable))),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}
}

func runBigQueryAnalyzeContributionToolInvokeTest(t *testing.T, tableName string) {
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	dataTable := strings.ReplaceAll(tableName, "`", "")

	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-analyze-contribution-tool without required params",
			api:           "http://127.0.0.1:5000/api/tool/my-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s"}`, dataTable))),
			isErr:         true,
		},
		{
			name:          "invoke my-analyze-contribution-tool with table",
			api:           "http://127.0.0.1:5000/api/tool/my-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			want:          `"relative_difference"`,
			isErr:         false,
		},
		{
			name:          "invoke my-auth-analyze-contribution-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			want:          `"relative_difference"`,
			isErr:         false,
		},
		{
			name:          "invoke my-auth-analyze-contribution-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-analyze-contribution-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			want:          `"relative_difference"`,
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-analyze-contribution-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-analyze-contribution-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-analyze-contribution-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf(`{"input_data": "%s", "contribution_metric": "SUM(metric)", "is_test_col": "is_test", "dimension_id_cols": ["dim1", "dim2"]}`, dataTable))),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}
}

func runBigQueryDataTypeTests(t *testing.T) {
	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-scalar-datatype-tool with values",
			api:           "http://127.0.0.1:5000/api/tool/my-scalar-datatype-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"int_val": 123, "string_val": "hello", "float_val": 3.14, "bool_val": true}`)),
			want:          `[{"id":1,"int_val":123,"string_val":"hello","float_val":3.14,"bool_val":true}]`,
			isErr:         false,
		},
		{
			name:          "invoke my-scalar-datatype-tool with missing params",
			api:           "http://127.0.0.1:5000/api/tool/my-scalar-datatype-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"int_val": 123}`)),
			want:          `{"error":"parameter \"string_val\" is required"}`,
			isErr:         false,
		},
		{
			name:          "invoke my-array-datatype-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-array-datatype-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"int_array": [123, 789], "string_array": ["hello", "test"], "float_array": [3.14, 100.1], "bool_array": [true]}`)),
			want:          `[{"id":1,"int_val":123,"string_val":"hello","float_val":3.14,"bool_val":true},{"id":3,"int_val":789,"string_val":"test","float_val":100.1,"bool_val":true}]`,
			isErr:         false,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runBigQueryListDatasetToolInvokeTest(t *testing.T, datasetWant string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-list-dataset-ids-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         false,
			want:          datasetWant,
		},
		{
			name:          "invoke my-list-dataset-ids-tool with project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s\"}", BigqueryProject))),
			isErr:         false,
			want:          datasetWant,
		},
		{
			name:          "invoke my-list-dataset-ids-tool with non-existent project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s-%s\"}", BigqueryProject, uuid.NewString()))),
			isErr:         true,
		},
		{
			name:          "invoke my-auth-list-dataset-ids-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         false,
			want:          datasetWant,
		},
		{
			name:          "Invoke my-client-auth-list-dataset-ids-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         false,
			want:          datasetWant,
		},
		{
			name:          "Invoke my-client-auth-list-dataset-ids-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-list-dataset-ids-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-dataset-ids-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}

	runListIdsFilterCases(t, "http://127.0.0.1:5000/api/tool/my-list-dataset-ids-tool/invoke", []listIdsFilterTestCase{
		{
			name:        "invoke my-list-dataset-ids-tool with prefix matching test dataset",
			requestBody: fmt.Sprintf(`{"prefix":"%s"}`, datasetWant),
			wantExact:   []string{datasetWant},
		},
		{
			name:        "invoke my-list-dataset-ids-tool with non-matching prefix",
			requestBody: fmt.Sprintf(`{"prefix":"nonexistent_prefix_xyz_%s"}`, datasetWant),
			wantExact:   []string{},
		},
		{
			name:        "invoke my-list-dataset-ids-tool with limit 1",
			requestBody: `{"limit":1}`,
			wantCount:   1,
		},
		{
			name:        "invoke my-list-dataset-ids-tool with prefix and limit 1",
			requestBody: fmt.Sprintf(`{"prefix":"%s","limit":1}`, testDatasetPrefix),
			wantCount:   1,
			wantPrefix:  testDatasetPrefix,
		},
		{
			name:        "invoke my-list-dataset-ids-tool with negative limit",
			requestBody: `{"limit":-1}`,
			wantInError: "must be >= 0",
		},
	})
}

type listIdsFilterTestCase struct {
	name        string
	requestBody string
	wantExact   []string
	wantCount   int
	wantPrefix  string
	wantSubset  []string
	wantInError string
}

func runListIdsFilterCases(t *testing.T, url string, tcs []listIdsFilterTestCase) {
	t.Helper()
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, bodyBytes := tests.RunRequest(t, http.MethodPost, url, bytes.NewBufferString(tc.requestBody), nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, http.StatusOK, string(bodyBytes))
			}
			var respBody map[string]interface{}
			if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			gotJSON, ok := respBody["result"].(string)
			if !ok {
				t.Fatalf("unable to find 'result' as a string in response body: %s", string(bodyBytes))
			}
			if tc.wantInError != "" {
				var errBody struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(gotJSON), &errBody); err != nil || errBody.Error == "" {
					t.Fatalf("expected error object in result, got %q", gotJSON)
				}
				if !strings.Contains(errBody.Error, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", errBody.Error, tc.wantInError)
				}
				return
			}
			var gotElements []string
			if err := json.Unmarshal([]byte(gotJSON), &gotElements); err != nil {
				t.Fatalf("error parsing result field JSON %q: %v", gotJSON, err)
			}
			if gotElements == nil {
				t.Fatalf("expected JSON array result, got %q", gotJSON)
			}
			if tc.wantCount > 0 {
				if len(gotElements) != tc.wantCount {
					t.Fatalf("unexpected element count: got %d (%v), want %d", len(gotElements), gotElements, tc.wantCount)
				}
				if tc.wantPrefix != "" {
					for _, el := range gotElements {
						if !strings.HasPrefix(el, tc.wantPrefix) {
							t.Errorf("element %q does not have expected prefix %q", el, tc.wantPrefix)
						}
					}
				}
				if len(tc.wantSubset) > 0 {
					allowed := make(map[string]struct{}, len(tc.wantSubset))
					for _, item := range tc.wantSubset {
						allowed[item] = struct{}{}
					}
					for _, el := range gotElements {
						if _, ok := allowed[el]; !ok {
							t.Errorf("element %q not in allowed subset %v", el, tc.wantSubset)
						}
					}
				}
				return
			}
			want := append([]string(nil), tc.wantExact...)
			sort.Strings(gotElements)
			sort.Strings(want)
			if len(gotElements) == 0 && len(want) == 0 {
				return
			}
			if !reflect.DeepEqual(gotElements, want) {
				t.Errorf("unexpected result:\n got: %v\nwant: %v", gotElements, want)
			}
		})
	}
}

func runBigQueryGetDatasetInfoToolInvokeTest(t *testing.T, datasetName, datasetInfoWant string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-get-dataset-info-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "invoke my-get-dataset-info-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          datasetInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-get-dataset-info-tool with correct project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s\", \"dataset\":\"%s\"}", BigqueryProject, datasetName))),
			want:          datasetInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-get-dataset-info-tool with non-existent project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s-%s\", \"dataset\":\"%s\"}", BigqueryProject, uuid.NewString(), datasetName))),
			isErr:         true,
		},
		{
			name:          "invoke my-auth-get-dataset-info-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-get-dataset-info-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          datasetInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-get-dataset-info-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-get-dataset-info-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-get-dataset-info-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          datasetInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-get-dataset-info-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-get-dataset-info-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-dataset-info-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}
}

func runBigQueryListTableIdsToolInvokeTest(t *testing.T, datasetName, tablename_want string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-list-table-ids-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-list-table-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "invoke my-list-table-ids-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-list-table-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          tablename_want,
			isErr:         false,
		},
		{
			name:          "invoke my-list-table-ids-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-list-table-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-list-table-ids-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          tablename_want,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-list-table-ids-tool with correct project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s\", \"dataset\":\"%s\"}", BigqueryProject, datasetName))),
			want:          tablename_want,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-list-table-ids-tool with non-existent project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s-%s\", \"dataset\":\"%s\"}", BigqueryProject, uuid.NewString(), datasetName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-list-table-ids-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-list-table-ids-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-list-table-ids-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			want:          tablename_want,
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-list-table-ids-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-list-table-ids-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-list-table-ids-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\"}", datasetName))),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}

	runListIdsFilterCases(t, "http://127.0.0.1:5000/api/tool/my-list-table-ids-tool/invoke", []listIdsFilterTestCase{
		{
			name:        "invoke my-list-table-ids-tool with prefix matching table",
			requestBody: fmt.Sprintf(`{"dataset":"%s","prefix":"%s"}`, datasetName, tablename_want),
			wantExact:   []string{tablename_want},
		},
		{
			name:        "invoke my-list-table-ids-tool with non-matching prefix",
			requestBody: fmt.Sprintf(`{"dataset":"%s","prefix":"nonexistent_prefix_xyz"}`, datasetName),
			wantExact:   []string{},
		},
		{
			name:        "invoke my-list-table-ids-tool with limit 2",
			requestBody: fmt.Sprintf(`{"dataset":"%s","limit":2}`, datasetName),
			wantCount:   2,
		},
		{
			name:        "invoke my-list-table-ids-tool with negative limit",
			requestBody: fmt.Sprintf(`{"dataset":"%s","limit":-1}`, datasetName),
			wantInError: "must be >= 0",
		},
	})
}

func runBigQueryGetTableInfoToolInvokeTest(t *testing.T, datasetName, tableName, tableInfoWant string) {
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-get-table-info-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-get-table-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "invoke my-get-table-info-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-get-table-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			want:          tableInfoWant,
			isErr:         false,
		},
		{
			name:          "invoke my-auth-get-table-info-tool without body",
			api:           "http://127.0.0.1:5000/api/tool/my-get-table-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-get-table-info-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			want:          tableInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-get-table-info-tool with correct project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s\", \"dataset\":\"%s\", \"table\":\"%s\"}", BigqueryProject, datasetName, tableName))),
			want:          tableInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-get-table-info-tool with non-existent project",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"project\":\"%s-%s\", \"dataset\":\"%s\", \"table\":\"%s\"}", BigqueryProject, uuid.NewString(), datasetName, tableName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-get-table-info-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-auth-get-table-info-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-get-table-info-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			want:          tableInfoWant,
			isErr:         false,
		},
		{
			name:          "Invoke my-client-auth-get-table-info-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			isErr:         true,
		},
		{

			name:          "Invoke my-client-auth-get-table-info-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-get-table-info-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody:   bytes.NewBuffer([]byte(fmt.Sprintf("{\"dataset\":\"%s\", \"table\":\"%s\"}", datasetName, tableName))),
			isErr:         true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q to contain %q, but it did not", got, tc.want)
			}
		})
	}
}

func runBigQueryConversationalAnalyticsInvokeTest(t *testing.T, datasetName, tableName, dataInsightsWant string) {
	// Each test is expected to complete in under 10s, we set a 25s timeout with retries to avoid flaky tests.
	const maxRetries = 3
	const requestTimeout = 340 * time.Second
	// Get ID token
	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	// Get access token
	accessToken, err := sources.GetIAMAccessToken(t.Context())
	if err != nil {
		t.Fatalf("error getting access token from ADC: %s", err)
	}
	accessToken = "Bearer " + accessToken

	tableRefsJSON := fmt.Sprintf(`[{"projectId":"%s","datasetId":"%s","tableId":"%s"}]`, BigqueryProject, datasetName, tableName)

	invokeTcs := []struct {
		name          string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-conversational-analytics-tool successfully",
			api:           "http://127.0.0.1:5000/api/tool/my-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{},
			requestBody: bytes.NewBuffer([]byte(fmt.Sprintf(
				`{"user_query_with_context": "What are the names in the table?", "table_references": %q}`,
				tableRefsJSON,
			))),
			want:  dataInsightsWant,
			isErr: false,
		},
		{
			name:          "invoke my-auth-conversational-analytics-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			requestBody: bytes.NewBuffer([]byte(fmt.Sprintf(
				`{"user_query_with_context": "What are the names in the table?", "table_references": %q}`,
				tableRefsJSON,
			))),
			want:  dataInsightsWant,
			isErr: false,
		},
		{
			name:          "invoke my-auth-conversational-analytics-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-auth-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{"user_query_with_context": "What are the names in the table?"}`)),
			isErr:         true,
		},
		{
			name:          "Invoke my-client-auth-conversational-analytics-tool with auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{"Authorization": accessToken},
			requestBody: bytes.NewBuffer([]byte(fmt.Sprintf(
				`{"user_query_with_context": "What are the names in the table?", "table_references": %q}`,
				tableRefsJSON,
			))),
			want:  dataInsightsWant,
			isErr: false,
		},
		{
			name:          "Invoke my-client-auth-conversational-analytics-tool without auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{},
			requestBody: bytes.NewBuffer([]byte(fmt.Sprintf(
				`{"user_query_with_context": "What are the names in the table?", "table_references": %q}`,
				tableRefsJSON,
			))),
			isErr: true,
		},
		{

			name:          "Invoke my-client-auth-conversational-analytics-tool with invalid auth token",
			api:           "http://127.0.0.1:5000/api/tool/my-client-auth-conversational-analytics-tool/invoke",
			requestHeader: map[string]string{"Authorization": "Bearer invalid-token"},
			requestBody: bytes.NewBuffer([]byte(fmt.Sprintf(
				`{"user_query_with_context": "What are the names in the table?", "table_references": %q}`,
				tableRefsJSON,
			))),
			isErr: true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			var resp *http.Response
			var err error

			bodyBytes, err := io.ReadAll(tc.requestBody)
			if err != nil {
				t.Fatalf("failed to read request body: %v", err)
			}

			req, err := http.NewRequest(http.MethodPost, tc.api, nil)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Set("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}

			for i := 0; i < maxRetries; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
				defer cancel()

				req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
				req.GetBody = func() (io.ReadCloser, error) {
					return io.NopCloser(bytes.NewReader(bodyBytes)), nil
				}
				reqWithCtx := req.WithContext(ctx)

				resp, err = http.DefaultClient.Do(reqWithCtx)
				if err != nil {
					// Retry on time out.
					if os.IsTimeout(err) {
						t.Logf("Request timed out (attempt %d/%d), retrying...", i+1, maxRetries)
						time.Sleep(5 * time.Second)
						continue
					}
					t.Fatalf("unable to send request: %s", err)
				}
				if resp.StatusCode == http.StatusServiceUnavailable {
					t.Logf("Received 503 Service Unavailable (attempt %d/%d), retrying...", i+1, maxRetries)
					time.Sleep(15 * time.Second)
					continue
				}
				break
			}

			if err != nil {
				t.Fatalf("Request failed after %d retries: %v", maxRetries, err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			wantPattern := regexp.MustCompile(tc.want)
			if !wantPattern.MatchString(got) {
				t.Fatalf("response did not match the expected pattern.\nFull response:\n%s", got)
			}
		})
	}
}

func runListDatasetIdsWithRestriction(t *testing.T, allowedDatasetName1, allowedDatasetName2 string) {
	fqn1 := fmt.Sprintf("%s.%s", BigqueryProject, allowedDatasetName1)
	fqn2 := fmt.Sprintf("%s.%s", BigqueryProject, allowedDatasetName2)
	runListIdsFilterCases(t, "http://127.0.0.1:5000/api/tool/list-dataset-ids-restricted/invoke", []listIdsFilterTestCase{
		{
			name:        "invoke list-dataset-ids with restriction",
			requestBody: `{}`,
			wantExact:   []string{fqn1, fqn2},
		},
		{
			name:        "invoke list-dataset-ids with restriction and limit 1",
			requestBody: `{"limit":1}`,
			wantCount:   1,
			wantSubset:  []string{fqn1, fqn2},
		},
		{
			name:        "invoke list-dataset-ids with restriction and dataset id prefix",
			requestBody: fmt.Sprintf(`{"prefix":"%s"}`, allowedDatasetName1),
			wantExact:   []string{fqn1},
		},
		{
			name:        "invoke list-dataset-ids with restriction and qualified prefix",
			requestBody: fmt.Sprintf(`{"prefix":"%s"}`, fqn2),
			wantExact:   []string{fqn2},
		},
		{
			name:        "invoke list-dataset-ids with restriction and non-matching prefix",
			requestBody: `{"prefix":"nonexistent_prefix_xyz"}`,
			wantExact:   []string{},
		},
		{
			name:        "invoke list-dataset-ids with restriction and negative limit",
			requestBody: `{"limit":-1}`,
			wantInError: "must be >= 0",
		},
	})
}

func runListTableIdsWithRestriction(t *testing.T, allowedDatasetName, disallowedDatasetName string, allowedTableNames ...string) {
	allowedTableNames = append(allowedTableNames, "auth_view_forecast", "auth_view_analyze")
	sort.Strings(allowedTableNames)
	var quotedNames []string
	for _, name := range allowedTableNames {
		quotedNames = append(quotedNames, fmt.Sprintf(`"%s"`, name))
	}
	wantResult := fmt.Sprintf(`[%s]`, strings.Join(quotedNames, ","))

	testCases := []struct {
		name           string
		dataset        string
		wantStatusCode int
		wantInResult   string
		wantInError    string
	}{
		{
			name:           "invoke on allowed dataset",
			dataset:        allowedDatasetName,
			wantStatusCode: http.StatusOK,
			wantInResult:   wantResult,
		},
		{
			name:           "invoke on disallowed dataset",
			dataset:        disallowedDatasetName,
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access denied to dataset '%s'", disallowedDatasetName),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.NewBuffer([]byte(fmt.Sprintf(`{"dataset":"%s"}`, tc.dataset)))
			req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/api/tool/list-table-ids-restricted/invoke", body)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantInResult != "" {
				var respBody map[string]interface{}
				if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
					t.Fatalf("error parsing response body: %v", err)
				}
				got, ok := respBody["result"].(string)
				if !ok {
					t.Fatalf("unable to find result in response body")
				}

				var gotSlice []string
				if err := json.Unmarshal([]byte(got), &gotSlice); err != nil {
					t.Fatalf("error unmarshalling result: %v", err)
				}
				sort.Strings(gotSlice)
				sortedGotBytes, err := json.Marshal(gotSlice)
				if err != nil {
					t.Fatalf("error marshalling sorted result: %v", err)
				}

				if string(sortedGotBytes) != tc.wantInResult {
					t.Errorf("unexpected result: got %q, want %q", string(sortedGotBytes), tc.wantInResult)
				}
			}

			if tc.wantInError != "" {
				bodyBytes, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(bodyBytes), tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", string(bodyBytes), tc.wantInError)
				}
			}
		})
	}

	runListIdsFilterCases(t, "http://127.0.0.1:5000/api/tool/list-table-ids-restricted/invoke", []listIdsFilterTestCase{
		{
			name:        "invoke on allowed dataset with prefix",
			requestBody: fmt.Sprintf(`{"dataset":"%s","prefix":"auth_view_"}`, allowedDatasetName),
			wantExact:   []string{"auth_view_analyze", "auth_view_forecast"},
		},
		{
			name:        "invoke on allowed dataset with prefix and limit 1",
			requestBody: fmt.Sprintf(`{"dataset":"%s","prefix":"auth_view_","limit":1}`, allowedDatasetName),
			wantCount:   1,
			wantPrefix:  "auth_view_",
		},
		{
			name:        "invoke on allowed dataset with negative limit",
			requestBody: fmt.Sprintf(`{"dataset":"%s","limit":-1}`, allowedDatasetName),
			wantInError: "must be >= 0",
		},
	})
}

func runGetDatasetInfoWithRestriction(t *testing.T, allowedDatasetName, disallowedDatasetName string) {
	testCases := []struct {
		name           string
		dataset        string
		wantStatusCode int
		wantInError    string
	}{
		{
			name:           "invoke on allowed dataset",
			dataset:        allowedDatasetName,
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke on disallowed dataset",
			dataset:        disallowedDatasetName,
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access denied to dataset '%s'", disallowedDatasetName),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.NewBuffer([]byte(fmt.Sprintf(`{"dataset":"%s"}`, tc.dataset)))
			req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/api/tool/get-dataset-info-restricted/invoke", body)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantInError != "" {
				bodyBytes, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(bodyBytes), tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", string(bodyBytes), tc.wantInError)
				}
			}
		})
	}
}

func runGetTableInfoWithRestriction(t *testing.T, allowedDatasetName, disallowedDatasetName, allowedTableName, disallowedTableName string) {
	testCases := []struct {
		name           string
		dataset        string
		table          string
		wantStatusCode int
		wantInError    string
	}{
		{
			name:           "invoke on allowed table",
			dataset:        allowedDatasetName,
			table:          allowedTableName,
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke on disallowed table",
			dataset:        disallowedDatasetName,
			table:          disallowedTableName,
			wantStatusCode: http.StatusOK,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.NewBuffer([]byte(fmt.Sprintf(`{"dataset":"%s", "table":"%s"}`, tc.dataset, tc.table)))
			req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/api/tool/get-table-info-restricted/invoke", body)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantInError != "" {
				bodyBytes, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(bodyBytes), tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", string(bodyBytes), tc.wantInError)
				}
			}
		})
	}
}

func runExecuteSqlWithRestriction(t *testing.T, allowedTableFullName, disallowedTableFullName string) {
	allowedTableParts := strings.Split(strings.Trim(allowedTableFullName, "`"), ".")
	if len(allowedTableParts) != 3 {
		t.Fatalf("invalid allowed table name format: %s", allowedTableFullName)
	}
	allowedProjectID, allowedDatasetID := allowedTableParts[0], allowedTableParts[1]
	viewFullName := fmt.Sprintf("`%s.%s.auth_view_forecast`", allowedProjectID, allowedDatasetID)

	disallowedTableParts := strings.Split(strings.Trim(disallowedTableFullName, "`"), ".")
	if len(disallowedTableParts) != 3 {
		t.Fatalf("invalid disallowed table name format: %s", disallowedTableFullName)
	}
	disallowedDatasetFQN := fmt.Sprintf("%s.%s", disallowedTableParts[0], disallowedTableParts[1])
	disallowedErr := fmt.Sprintf("access to dataset '%s' is not allowed", disallowedDatasetFQN)

	testCases := []struct {
		name           string
		sql            string
		wantStatusCode int
		wantInError    string
	}{
		{
			name:           "invoke on allowed table",
			sql:            fmt.Sprintf("SELECT * FROM %s", allowedTableFullName),
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke on authorized view",
			sql:            fmt.Sprintf("SELECT * FROM %s", viewFullName),
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke on disallowed table",
			sql:            fmt.Sprintf("SELECT * FROM %s", disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "invoke on non-existent disallowed dataset",
			sql:            fmt.Sprintf("SELECT * FROM `%s.non_existent_disallowed_ds.no_such_table`", allowedProjectID),
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s.non_existent_disallowed_ds' is not allowed", allowedProjectID),
		},
		{
			name:           "invoke on disallowed CREATE TABLE IF NOT EXISTS",
			sql:            fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s.non_existent_disallowed_ds.no_such_table` (id INT64)", allowedProjectID),
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s.non_existent_disallowed_ds' is not allowed", allowedProjectID),
		},
		{
			name:           "invoke on disallowed DROP TABLE IF EXISTS",
			sql:            fmt.Sprintf("DROP TABLE IF EXISTS `%s.non_existent_disallowed_ds.no_such_table`", allowedProjectID),
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s.non_existent_disallowed_ds' is not allowed", allowedProjectID),
		},
		{
			name:           "disallowed table hidden after triple-quoted escaped quote",
			sql:            fmt.Sprintf(`SELECT '''\'''' FROM %s -- '`, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table hidden after raw string escaped quote",
			sql:            fmt.Sprintf(`SELECT r'\'' AS c FROM %s -- '`, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table piggybacked behind authorized view after CR-terminated comment",
			sql:            fmt.Sprintf("SELECT (SELECT COUNT(*) FROM %s) -- comment\rUNION ALL SELECT id FROM %s", viewFullName, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table piggybacked behind authorized view after slash-star-slash comment",
			sql:            fmt.Sprintf(`SELECT (SELECT COUNT(*) FROM %s), id/*/ ' */ FROM %s -- '`, viewFullName, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed create schema",
			sql:            "CREATE SCHEMA another_dataset",
			wantStatusCode: http.StatusOK,
			wantInError:    "dataset-level operations like 'CREATE_SCHEMA' are not allowed",
		},
		{
			name:           "disallowed alter schema",
			sql:            fmt.Sprintf("ALTER SCHEMA %s SET OPTIONS(description='new one')", allowedDatasetID),
			wantStatusCode: http.StatusOK,
			wantInError:    "dataset-level operations like 'ALTER_SCHEMA' are not allowed",
		},
		{
			name:           "disallowed undrop schema",
			sql:            fmt.Sprintf("UNDROP SCHEMA IF NOT EXISTS %s", allowedDatasetID),
			wantStatusCode: http.StatusOK,
			wantInError:    "dataset-level operations like 'UNDROP_SCHEMA' are not allowed",
		},
		{
			name:           "disallowed create function",
			sql:            fmt.Sprintf("CREATE FUNCTION %s.my_func() RETURNS INT64 AS (1)", allowedDatasetID),
			wantStatusCode: http.StatusOK,
			wantInError:    "creating stored routines ('CREATE_FUNCTION') is not allowed",
		},
		{
			name:           "disallowed create procedure",
			sql:            fmt.Sprintf("CREATE PROCEDURE %s.my_proc() BEGIN SELECT 1; END", allowedDatasetID),
			wantStatusCode: http.StatusOK,
			wantInError:    "unanalyzable statements like 'CREATE PROCEDURE' are not allowed",
		},
		{
			name:           "disallowed create table function",
			sql:            fmt.Sprintf("CREATE TABLE FUNCTION %s.my_tvf() AS (SELECT 1 AS x)", allowedDatasetID),
			wantStatusCode: http.StatusOK,
			wantInError:    "creating stored routines ('CREATE_TABLE_FUNCTION') is not allowed",
		},
		{
			name:           "disallowed execute immediate",
			sql:            "EXECUTE IMMEDIATE 'SELECT 1'",
			wantStatusCode: http.StatusOK,
			wantInError:    "EXECUTE IMMEDIATE is not allowed",
		},
		{
			name:           "disallowed session variable assignment",
			sql:            "SET @@dataset_id = 'disallowed_ds'",
			wantStatusCode: http.StatusOK,
			wantInError:    "session variable assignment",
		},
		{
			name:           "disallowed multi-statement script",
			sql:            fmt.Sprintf("SELECT * FROM %s; SELECT 1;", allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    "multi-statement scripts ('SCRIPT') are not allowed",
		},
		{
			name:           "disallowed BEGIN END script block",
			sql:            fmt.Sprintf("BEGIN DECLARE x INT64 DEFAULT 1; SELECT x FROM %s; END", allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    "multi-statement scripts ('SCRIPT') are not allowed",
		},
		{
			name:           "disallowed ASSERT statement",
			sql:            fmt.Sprintf("ASSERT (SELECT COUNT(*) FROM %s) >= 0", allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    "ASSERT statements are not allowed",
		},
		{
			name:           "disallowed table hidden after dash comment immediately following identifier",
			sql:            fmt.Sprintf("SELECT (SELECT COUNT(*) FROM %s), id--'\nFROM %s -- '", viewFullName, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed GRANT ON SCHEMA",
			sql:            fmt.Sprintf("GRANT `roles/bigquery.dataViewer` ON SCHEMA `%s` TO 'user:alice@example.com'", disallowedDatasetFQN),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table in pipe SQL EXISTS subquery",
			sql:            fmt.Sprintf("SELECT EXISTS(FROM %s |> SELECT 1)", disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table in parenthesized FROM join",
			sql:            fmt.Sprintf("SELECT * FROM (%s CROSS JOIN %s)", disallowedTableFullName, allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "disallowed table after CROSS JOIN comma",
			sql:            fmt.Sprintf("SELECT * FROM %s AS a CROSS JOIN %s AS b, %s AS c", allowedTableFullName, allowedTableFullName, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "allowed SELECT DISTINCT star on authorized view",
			sql:            fmt.Sprintf("SELECT DISTINCT * FROM %s", viewFullName),
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "allowed top-level pipe SQL on allowed table",
			sql:            fmt.Sprintf("FROM %s |> SELECT id", allowedTableFullName),
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "allowed pipe SQL |> WITH CTE and INNER JOIN",
			sql:            "SELECT 1 AS key |> WITH t AS (SELECT 1 AS key, 'v' AS val) |> INNER JOIN t USING (key)",
			wantStatusCode: http.StatusOK,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reqBytes, err := json.Marshal(map[string]any{"sql": tc.sql})
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			resp, bodyBytes := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/execute-sql-restricted/invoke", bytes.NewBuffer(reqBytes), nil)

			if resp.StatusCode != tc.wantStatusCode {
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			var respBody map[string]any
			if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := respBody["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body. Body: %s", string(bodyBytes))
			}

			var gotError string
			var innerMap map[string]any
			if err := json.Unmarshal([]byte(got), &innerMap); err == nil {
				if errMsg, ok := innerMap["error"].(string); ok {
					gotError = errMsg
				}
			}

			if tc.wantInError != "" {
				checkStr := got
				if gotError != "" {
					checkStr = gotError
				}
				if !strings.Contains(checkStr, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", checkStr, tc.wantInError)
				}
			} else if gotError != "" {
				t.Errorf("unexpected error in result: %q", gotError)
			}
		})
	}
}

func runBigQuerySqlWithRestriction(t *testing.T, allowedTableFullName, disallowedTableFullName string) {
	allowedTableParts := strings.Split(strings.Trim(allowedTableFullName, "`"), ".")
	if len(allowedTableParts) != 3 {
		t.Fatalf("invalid allowed table name format: %s", allowedTableFullName)
	}
	allowedProjectID, allowedDatasetID := allowedTableParts[0], allowedTableParts[1]
	viewFullName := fmt.Sprintf("`%s.%s.auth_view_forecast`", allowedProjectID, allowedDatasetID)

	disallowedTableParts := strings.Split(strings.Trim(disallowedTableFullName, "`"), ".")
	if len(disallowedTableParts) != 3 {
		t.Fatalf("invalid disallowed table name format: %s", disallowedTableFullName)
	}
	disallowedDatasetFQN := fmt.Sprintf("%s.%s", disallowedTableParts[0], disallowedTableParts[1])
	disallowedErr := fmt.Sprintf("access to dataset '%s' is not allowed", disallowedDatasetFQN)

	testCases := []struct {
		name           string
		table          string
		wantStatusCode int
		wantInError    string
	}{
		{
			name:           "invoke bigquery-sql on allowed table",
			table:          allowedTableFullName,
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke bigquery-sql on authorized view",
			table:          viewFullName,
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "invoke bigquery-sql on disallowed table",
			table:          disallowedTableFullName,
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
		{
			name:           "invoke bigquery-sql with template injection targeting disallowed dataset",
			table:          fmt.Sprintf("%s; DROP TABLE %s", allowedTableFullName, disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    disallowedErr,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reqBytes, err := json.Marshal(map[string]any{"table": tc.table})
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			resp, bodyBytes := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/sql-restricted/invoke", bytes.NewBuffer(reqBytes), nil)

			if resp.StatusCode != tc.wantStatusCode {
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			var respBody map[string]any
			if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := respBody["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body. Body: %s", string(bodyBytes))
			}

			var gotError string
			var innerMap map[string]any
			if err := json.Unmarshal([]byte(got), &innerMap); err == nil {
				if errMsg, ok := innerMap["error"].(string); ok {
					gotError = errMsg
				}
			}

			if tc.wantInError != "" {
				checkStr := got
				if gotError != "" {
					checkStr = gotError
				}
				if !strings.Contains(checkStr, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", checkStr, tc.wantInError)
				}
			} else if gotError != "" {
				t.Errorf("unexpected error in result: %q", gotError)
			}
		})
	}
}

func runConversationalAnalyticsWithRestriction(t *testing.T, allowedDatasetName, disallowedDatasetName, allowedTableName, disallowedTableName string) {
	allowedTableRefsJSON := fmt.Sprintf(`[{"projectId":"%s","datasetId":"%s","tableId":"%s"}]`, BigqueryProject, allowedDatasetName, allowedTableName)
	disallowedTableRefsJSON := fmt.Sprintf(`[{"projectId":"%s","datasetId":"%s","tableId":"%s"}]`, BigqueryProject, disallowedDatasetName, disallowedTableName)
	emptyTableRefsErr := "at least one table reference in 'table_references' is required when dataset restrictions are in place"

	testCases := []struct {
		name           string
		tableRefs      string
		wantStatusCode int
		wantInResult   string
		wantInError    string
	}{
		{
			name:           "invoke with allowed table",
			tableRefs:      allowedTableRefsJSON,
			wantStatusCode: http.StatusOK,
			wantInResult:   `FINAL_RESPONSE`,
		},
		{
			name:           "invoke with disallowed table",
			tableRefs:      disallowedTableRefsJSON,
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s.%s' (from table '%s') is not allowed", BigqueryProject, disallowedDatasetName, disallowedTableName),
		},
		{
			name:           "invoke with empty table references string",
			tableRefs:      "",
			wantStatusCode: http.StatusOK,
			wantInError:    emptyTableRefsErr,
		},
		{
			name:           "invoke with empty table references array",
			tableRefs:      "[]",
			wantStatusCode: http.StatusOK,
			wantInError:    emptyTableRefsErr,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			requestBodyMap := map[string]any{
				"user_query_with_context": "What is in the table?",
				"table_references":        tc.tableRefs,
			}
			bodyBytes, err := json.Marshal(requestBodyMap)
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			body := bytes.NewBuffer(bodyBytes)

			req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/api/tool/conversational-analytics-restricted/invoke", body)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			if tc.wantInResult != "" {
				var respBody map[string]interface{}
				if err := json.NewDecoder(resp.Body).Decode(&respBody); err != nil {
					t.Fatalf("error parsing response body: %v", err)
				}
				got, ok := respBody["result"].(string)
				if !ok {
					t.Fatalf("unable to find result in response body")
				}
				if !strings.Contains(got, tc.wantInResult) {
					t.Errorf("unexpected result: got %q, want to contain %q", got, tc.wantInResult)
				}
			}

			if tc.wantInError != "" {
				bodyBytes, _ := io.ReadAll(resp.Body)
				if !strings.Contains(string(bodyBytes), tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", string(bodyBytes), tc.wantInError)
				}
			}
		})
	}
}

func runForecastWithRestriction(t *testing.T, allowedTableFullName, disallowedTableFullName string) {
	allowedTableUnquoted := strings.ReplaceAll(allowedTableFullName, "`", "")
	disallowedTableUnquoted := strings.ReplaceAll(disallowedTableFullName, "`", "")
	disallowedDatasetFQN := strings.Join(strings.Split(disallowedTableUnquoted, ".")[0:2], ".")

	allowedParts := strings.Split(allowedTableUnquoted, ".")
	viewFullName := fmt.Sprintf("`%s.%s.auth_view_forecast`", allowedParts[0], allowedParts[1])
	viewUnquoted := strings.ReplaceAll(viewFullName, "`", "")

	testCases := []struct {
		name           string
		historyData    string
		timestampCol   string
		dataCol        string
		wantStatusCode int
		wantInResult   string
		wantInError    string
	}{
		{
			name:           "invoke with allowed table name",
			historyData:    allowedTableUnquoted,
			wantStatusCode: http.StatusOK,
			wantInResult:   `"forecast_timestamp"`,
		},
		{
			name:           "invoke with authorized view name",
			historyData:    viewUnquoted,
			wantStatusCode: http.StatusOK,
			wantInResult:   `"forecast_timestamp"`,
		},
		{
			name:           "invoke with disallowed table name",
			historyData:    disallowedTableUnquoted,
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s' (from table '%s') is not allowed", disallowedDatasetFQN, disallowedTableUnquoted),
		},
		{
			name:           "invoke with query on allowed table",
			historyData:    fmt.Sprintf("SELECT * FROM %s", allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInResult:   `"forecast_timestamp"`,
		},
		{
			name:           "invoke with query on authorized view",
			historyData:    fmt.Sprintf("SELECT * FROM %s", viewFullName),
			wantStatusCode: http.StatusOK,
			wantInResult:   `"forecast_timestamp"`,
		},
		{
			name:           "invoke with query on disallowed table",
			historyData:    fmt.Sprintf("SELECT * FROM %s", disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s' is not allowed", disallowedDatasetFQN),
		},
		{
			name:           "invoke with SQL injection in timestamp_col",
			historyData:    allowedTableUnquoted,
			timestampCol:   "ts', horizon => 5) --",
			wantStatusCode: http.StatusOK,
			wantInError:    `unable to parse value for "timestamp_col": cannot single-quote-escape value containing single quote`,
		},
		{
			name:           "invoke with SQL injection in data_col",
			historyData:    allowedTableUnquoted,
			dataCol:        "data', horizon => 5) --",
			wantStatusCode: http.StatusOK,
			wantInError:    `unable to parse value for "data_col": cannot single-quote-escape value containing single quote`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tCol := tc.timestampCol
			if tCol == "" {
				tCol = "ts"
			}
			dCol := tc.dataCol
			if dCol == "" {
				dCol = "data"
			}
			requestBodyMap := map[string]any{
				"history_data":  tc.historyData,
				"timestamp_col": tCol,
				"data_col":      dCol,
			}
			bodyBytes, err := json.Marshal(requestBodyMap)
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			body := bytes.NewBuffer(bodyBytes)

			req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/api/tool/forecast-restricted/invoke", body)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			bodyBytes, err = io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("failed to read response body: %v", err)
			}

			if resp.StatusCode != tc.wantStatusCode {
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			var respBody map[string]interface{}
			if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := respBody["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body. Body: %s", string(bodyBytes))
			}

			var gotError string
			var innerMap map[string]any
			if err := json.Unmarshal([]byte(got), &innerMap); err == nil {
				if errMsg, ok := innerMap["error"].(string); ok {
					gotError = errMsg
				}
			}

			if tc.wantInResult != "" {
				if !strings.Contains(got, tc.wantInResult) {
					t.Errorf("unexpected result: got %q, want to contain %q", got, tc.wantInResult)
				}
			}

			if tc.wantInError != "" {
				checkStr := got
				if gotError != "" {
					checkStr = gotError
				}
				if !strings.Contains(checkStr, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", checkStr, tc.wantInError)
				}
			}
		})
	}
}

func runAnalyzeContributionWithRestriction(t *testing.T, allowedTableFullName, disallowedTableFullName string) {
	allowedTableUnquoted := strings.ReplaceAll(allowedTableFullName, "`", "")
	disallowedTableUnquoted := strings.ReplaceAll(disallowedTableFullName, "`", "")
	disallowedDatasetFQN := strings.Join(strings.Split(disallowedTableUnquoted, ".")[0:2], ".")

	allowedParts := strings.Split(allowedTableUnquoted, ".")
	viewFullName := fmt.Sprintf("`%s.%s.auth_view_analyze`", allowedParts[0], allowedParts[1])
	viewUnquoted := strings.ReplaceAll(viewFullName, "`", "")

	testCases := []struct {
		name               string
		inputData          string
		contributionMetric string
		isTestCol          string
		dimensionIdCols    []string
		wantStatusCode     int
		wantInResult       string
		wantInError        string
	}{
		{
			name:           "invoke with allowed table name",
			inputData:      allowedTableUnquoted,
			wantStatusCode: http.StatusOK,
			wantInResult:   `"relative_difference"`,
		},
		{
			name:           "invoke with authorized view name",
			inputData:      viewUnquoted,
			wantStatusCode: http.StatusOK,
			wantInResult:   `"relative_difference"`,
		},
		{
			name:           "invoke with disallowed table name",
			inputData:      disallowedTableUnquoted,
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s' (from table '%s') is not allowed", disallowedDatasetFQN, disallowedTableUnquoted),
		},
		{
			name:           "invoke with query on allowed table",
			inputData:      fmt.Sprintf("SELECT * FROM %s", allowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInResult:   `"relative_difference"`,
		},
		{
			name:           "invoke with query on authorized view",
			inputData:      fmt.Sprintf("SELECT * FROM %s", viewFullName),
			wantStatusCode: http.StatusOK,
			wantInResult:   `"relative_difference"`,
		},
		{
			name:           "invoke with query on disallowed table",
			inputData:      fmt.Sprintf("SELECT * FROM %s", disallowedTableFullName),
			wantStatusCode: http.StatusOK,
			wantInError:    fmt.Sprintf("access to dataset '%s' is not allowed", disallowedDatasetFQN),
		},
		{
			name:           "invoke with SQL injection in is_test_col",
			inputData:      allowedTableUnquoted,
			isTestCol:      "is_test; drop table x",
			wantStatusCode: http.StatusOK,
			wantInError:    `invalid column name for 'is_test_col': "'is_test; drop table x'"; must match [a-zA-Z_][a-zA-Z0-9_]*`,
		},
		{
			name:            "invoke with SQL injection in dimension_id_cols",
			inputData:       allowedTableUnquoted,
			dimensionIdCols: []string{"dim1", "dim2; drop table x"},
			wantStatusCode:  http.StatusOK,
			wantInError:     `invalid column name in 'dimension_id_cols': "'dim2; drop table x'"; must match [a-zA-Z_][a-zA-Z0-9_]*`,
		},
		{
			name:               "invoke with single quote in contribution_metric",
			inputData:          allowedTableUnquoted,
			contributionMetric: "SUM('metric')",
			wantStatusCode:     http.StatusOK,
			wantInError:        `unable to parse value for "contribution_metric": cannot single-quote-escape value containing single quote`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cMetric := tc.contributionMetric
			if cMetric == "" {
				cMetric = "SUM(metric)"
			}
			tCol := tc.isTestCol
			if tCol == "" {
				tCol = "is_test"
			}
			dCols := tc.dimensionIdCols
			if dCols == nil {
				dCols = []string{"dim1", "dim2"}
			}

			requestBodyMap := map[string]any{
				"input_data":          tc.inputData,
				"contribution_metric": cMetric,
				"is_test_col":         tCol,
				"dimension_id_cols":   dCols,
			}
			bodyBytes, err := json.Marshal(requestBodyMap)
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			body := bytes.NewBuffer(bodyBytes)

			resp, bodyBytes := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/analyze-contribution-restricted/invoke", body, nil)

			if resp.StatusCode != tc.wantStatusCode {
				t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, tc.wantStatusCode, string(bodyBytes))
			}

			var respBody map[string]interface{}
			if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := respBody["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body. Body: %s", string(bodyBytes))
			}

			var gotError string
			var innerMap map[string]any
			if err := json.Unmarshal([]byte(got), &innerMap); err == nil {
				if errMsg, ok := innerMap["error"].(string); ok {
					gotError = errMsg
				}
			}

			if tc.wantInResult != "" {
				if !strings.Contains(got, tc.wantInResult) {
					t.Errorf("unexpected result: got %q, want to contain %q", got, tc.wantInResult)
				}
			}

			if tc.wantInError != "" {
				checkStr := got
				if gotError != "" {
					checkStr = gotError
				}
				if !strings.Contains(checkStr, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", checkStr, tc.wantInError)
				}
			}
		})
	}
}

func runSearchCatalogWithRestriction(t *testing.T, allowedDatasetName1, allowedDatasetName2, disallowedDatasetName string) {
	testCases := []struct {
		name        string
		requestBody string
		wantInError string
	}{
		{
			name:        "disallowed datasetIds",
			requestBody: fmt.Sprintf(`{"prompt":"table","datasetIds":["%s"]}`, disallowedDatasetName),
			wantInError: fmt.Sprintf("dataset '%s' is not in the configured allowedDatasets list", disallowedDatasetName),
		},
		{
			name:        "disallowed projectIds",
			requestBody: `{"prompt":"table","projectIds":["non-existent-disallowed-project"]}`,
			wantInError: "project 'non-existent-disallowed-project' has no datasets in the configured allowedDatasets list",
		},
		{
			name:        "disallowed projectIds and datasetIds pair",
			requestBody: fmt.Sprintf(`{"prompt":"table","projectIds":["%s"],"datasetIds":["%s"]}`, BigqueryProject, disallowedDatasetName),
			wantInError: fmt.Sprintf("access denied to dataset '%s' in project '%s' because it is not in the configured allowedDatasets list", disallowedDatasetName, BigqueryProject),
		},
		{
			name:        "default scope returns only allowed datasets",
			requestBody: `{"prompt":"table"}`,
		},
	}

	isAllowedDatasetResource := func(resource string) bool {
		path := resource
		if strings.HasPrefix(path, "//") {
			var found bool
			path, found = strings.CutPrefix(path, "//bigquery.googleapis.com/")
			if !found {
				return false
			}
		}
		for _, ds := range []string{allowedDatasetName1, allowedDatasetName2} {
			prefix := fmt.Sprintf("projects/%s/datasets/%s", BigqueryProject, ds)
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				return true
			}
		}
		return false
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			invokeSearch := func() string {
				t.Helper()
				resp, bodyBytes := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/search-catalog-restricted/invoke", bytes.NewBufferString(tc.requestBody), nil)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("unexpected status code: got %d, want %d. Body: %s", resp.StatusCode, http.StatusOK, string(bodyBytes))
				}

				var respBody map[string]interface{}
				if err := json.Unmarshal(bodyBytes, &respBody); err != nil {
					t.Fatalf("error parsing response body: %v", err)
				}
				resultStr, ok := respBody["result"].(string)
				if !ok {
					t.Fatalf("unable to find 'result' as a string in response body: %s", string(bodyBytes))
				}
				return resultStr
			}

			if tc.wantInError != "" {
				resultStr := invokeSearch()
				var errBody struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal([]byte(resultStr), &errBody); err != nil || errBody.Error == "" {
					t.Fatalf("expected error object in result, got %q", resultStr)
				}
				if !strings.Contains(errBody.Error, tc.wantInError) {
					t.Errorf("unexpected error message: got %q, want to contain %q", errBody.Error, tc.wantInError)
				}
				return
			}

			// Newly created datasets/tables can experience brief Dataplex Catalog indexing lag.
			deadline := time.Now().Add(60 * time.Second)
			var entries []map[string]any
			var lastResult string
			for {
				lastResult = invokeSearch()
				if err := json.Unmarshal([]byte(lastResult), &entries); err != nil {
					t.Fatalf("expected JSON array result, got %q: %v", lastResult, err)
				}
				if len(entries) > 0 || !time.Now().Before(deadline) {
					break
				}
				time.Sleep(5 * time.Second)
			}
			if len(entries) == 0 {
				t.Fatalf("expected non-empty JSON array result, got %q", lastResult)
			}
			for _, entry := range entries {
				resource, _ := entry["Resource"].(string)
				if !isAllowedDatasetResource(resource) {
					t.Errorf("returned search catalog entry outside allowedDatasets: %q", resource)
				}
			}
		})
	}
}

// setupBigQueryVectorTable creates a vector table in BigQuery for semantic search testing
func setupBigQueryVectorTable(t *testing.T, ctx context.Context, client *bigqueryapi.Client, datasetName string) string {
	t.Helper()
	tableName := fmt.Sprintf("vector_table_%s", strings.ReplaceAll(uuid.New().String(), "-", ""))
	fullTableName := fmt.Sprintf("`%s.%s.%s`", BigqueryProject, datasetName, tableName)
	createStatement := fmt.Sprintf(`CREATE TABLE %s (
		id INT64,
		content STRING,
		embedding ARRAY<FLOAT64>
	)`, fullTableName)

	setupBigQueryTable(t, ctx, client, createStatement, "", fullTableName, nil)
	return fullTableName
}

// getBigQueryVectorSearchStmts returns statements for bigquery semantic search
func getBigQueryVectorSearchStmts(vectorTableName string) (string, string) {
	insertStmt := fmt.Sprintf("INSERT INTO %s (id, content, embedding) VALUES (1, @content, @text_to_embed)", vectorTableName)
	searchStmt := fmt.Sprintf("SELECT id, content, ML.DISTANCE(embedding, @query, 'COSINE') AS distance FROM %s ORDER BY distance LIMIT 1", vectorTableName)
	return insertStmt, searchStmt
}
