// Copyright 2024 Google LLC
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

//go:build !omni_only

package spanner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	database "cloud.google.com/go/spanner/admin/database/apiv1"
	"cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

var (
	SpannerProject    = os.Getenv("SPANNER_PROJECT")
	SpannerDatabase   = os.Getenv("SPANNER_DATABASE")
	SpannerInstance   = os.Getenv("SPANNER_INSTANCE")
	SpannerPgDatabase = os.Getenv("SPANNER_PG_DATABASE")
)

func getSpannerVars(t *testing.T) map[string]any {
	switch "" {
	case SpannerProject:
		t.Fatal("'SPANNER_PROJECT' not set")
	case SpannerDatabase:
		t.Fatal("'SPANNER_DATABASE' not set")
	case SpannerInstance:
		t.Fatal("'SPANNER_INSTANCE' not set")
	}

	return map[string]any{
		"type":     SpannerSourceType,
		"project":  SpannerProject,
		"instance": SpannerInstance,
		"database": SpannerDatabase,
	}
}

func initSpannerClients(ctx context.Context, project, instance, dbname string) (*spanner.Client, *database.DatabaseAdminClient, error) {
	// Configure the connection to the database
	db := fmt.Sprintf("projects/%s/instances/%s/databases/%s", project, instance, dbname)

	// Create Spanner client (for queries)
	dataClient, err := spanner.NewClient(context.Background(), db)
	if err != nil {
		return nil, nil, fmt.Errorf("unable to create new Spanner client: %w", err)
	}

	// Create Spanner admin client (for creating databases)
	adminClient, err := database.NewDatabaseAdminClient(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("unable to create new Spanner admin client: %w", err)
	}

	return dataClient, adminClient, nil
}

const spannerTeardownTimeout = 5 * time.Minute

// applySpannerDdlBatch executes createStatements in a single UpdateDatabaseDdl
// LRO and registers a single reverse-dependency-ordered teardown LRO via
// t.Cleanup right after UpdateDatabaseDdl accepts the batch (before Wait) so
// even a timed-out setup LRO is cleaned up without leaking interleaved tables.
func applySpannerDdlBatch(t *testing.T, ctx context.Context, adminClient *database.DatabaseAdminClient, dbString string, createStatements, dropStatements []string) {
	t.Helper()
	op, err := adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
		Database:   dbString,
		Statements: createStatements,
	})
	if err != nil {
		t.Fatalf("unable to start Spanner setup DDL operation: %s", err)
	}
	t.Cleanup(func() {
		teardownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), spannerTeardownTimeout)
		defer cancel()
		dropOp, err := adminClient.UpdateDatabaseDdl(teardownCtx, &databasepb.UpdateDatabaseDdlRequest{
			Database:   dbString,
			Statements: dropStatements,
		})
		if err != nil {
			t.Errorf("unable to start Spanner teardown DDL operation: %s", err)
			return
		}
		if err := dropOp.Wait(teardownCtx); err != nil {
			t.Errorf("Teardown failed: %s", err)
		}
	})
	if err := op.Wait(ctx); err != nil {
		t.Fatalf("unable to create Spanner test schema: %s", err)
	}
}

func cleanupOldSpannerResources(t *testing.T, ctx context.Context, adminClient *database.DatabaseAdminClient, dataClient *spanner.Client, dbString, schema string) {
	t.Helper()
	cutoff := time.Now().Add(-2 * time.Hour).Unix()
	isOld := func(name string) bool {
		parts := strings.Split(name, "_")
		if len(parts) < 3 {
			return false
		}
		ts, err := strconv.ParseInt(parts[len(parts)-2], 10, 64)
		return err == nil && ts < cutoff
	}

	var drops []string
	if schema == "" {
		if err := dataClient.Single().Query(ctx, spanner.NewStatement(
			"SELECT PROPERTY_GRAPH_NAME FROM INFORMATION_SCHEMA.PROPERTY_GRAPHS",
		)).Do(func(r *spanner.Row) error {
			var name string
			if err := r.Columns(&name); err != nil {
				return err
			}
			if isOld(name) {
				drops = append(drops, "DROP PROPERTY GRAPH IF EXISTS "+name)
			}
			return nil
		}); err != nil {
			t.Fatalf("unable to query Spanner property graphs for cleanup: %s", err)
		}
	}
	if err := dataClient.Single().Query(ctx, spanner.NewStatement(
		fmt.Sprintf("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = '%s' ORDER BY TABLE_NAME", schema),
	)).Do(func(r *spanner.Row) error {
		var name string
		if err := r.Columns(&name); err != nil {
			return err
		}
		if isOld(name) {
			drops = append(drops, "DROP TABLE IF EXISTS "+name)
		}
		return nil
	}); err != nil {
		t.Fatalf("unable to query Spanner tables for cleanup: %s", err)
	}
	if len(drops) > 0 {
		op, err := adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
			Database:   dbString,
			Statements: drops,
		})
		if err != nil {
			t.Fatalf("unable to start Spanner cleanup DDL operation: %s", err)
		}
		if err := op.Wait(ctx); err != nil {
			t.Fatalf("Spanner cleanup DDL failed: %s", err)
		}
	}
}

func TestSpannerToolEndpoints(t *testing.T) {
	sourceConfig := getSpannerVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	args := []string{"--enable-api"}

	// Create Spanner client
	dataClient, adminClient, err := initSpannerClients(ctx, SpannerProject, SpannerInstance, SpannerDatabase)
	if err != nil {
		t.Fatalf("unable to create Spanner client: %s", err)
	}
	t.Cleanup(func() {
		_ = adminClient.Close()
		dataClient.Close()
	})

	// create timestamped table and graph names so orphaned resources >2h old can be swept
	tableNameParam := newSpannerTestResourceName("param_table")
	tableNameAuth := newSpannerTestResourceName("auth_table")
	tableNameTemplateParam := newSpannerTestResourceName("template_param_table")
	nodeTableName := newSpannerTestResourceName("node_table")
	edgeTableName := newSpannerTestResourceName("edge_table")
	graphName := newSpannerTestResourceName("graph")
	vectorTableName := newSpannerTestResourceName("vector_table")

	// Build DDL statements for all test tables and property graph
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSpannerParamToolInfo(tableNameParam)
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSpannerAuthToolInfo(tableNameAuth)
	createStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64, name STRING(MAX), age INT64) PRIMARY KEY (id)", tableNameTemplateParam)
	createNodeStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64 NOT NULL) PRIMARY KEY (id)", nodeTableName)
	createEdgeStatementTmpl := fmt.Sprintf(`
	CREATE TABLE %[1]s (
		id INT64 NOT NULL,
		target_id INT64 NOT NULL,
		FOREIGN KEY (target_id) REFERENCES %[2]s (id)
	) PRIMARY KEY (id, target_id),
	 INTERLEAVE IN PARENT %[2]s ON DELETE CASCADE
	`, edgeTableName, nodeTableName)
	createGraphStmt := fmt.Sprintf(`
	CREATE PROPERTY GRAPH %[3]s
		NODE TABLES (
			%[1]s
		)
		EDGE TABLES (
			%[2]s
				SOURCE KEY (id) REFERENCES %[1]s
				DESTINATION KEY (target_id) REFERENCES %[1]s
				LABEL EDGE
		)
	`, nodeTableName, edgeTableName, graphName)
	createVectorTableStmt := fmt.Sprintf(`CREATE TABLE %s (
		id INT64,
		content STRING(MAX),
		embedding ARRAY<FLOAT32>
	) PRIMARY KEY (id)`, vectorTableName)

	dbString := fmt.Sprintf(
		"projects/%s/instances/%s/databases/%s",
		SpannerProject,
		SpannerInstance,
		SpannerDatabase,
	)
	cleanupOldSpannerResources(t, ctx, adminClient, dataClient, dbString, "")

	createStmts := []string{
		createParamTableStmt,
		createAuthTableStmt,
		createStatementTmpl,
		createNodeStatementTmpl,
		createEdgeStatementTmpl,
		createGraphStmt,
		createVectorTableStmt,
	}
	// Drop in reverse dependency order: property graph, interleaved child edge table, then parent/standalone tables.
	dropStmts := []string{
		fmt.Sprintf("DROP PROPERTY GRAPH IF EXISTS %s", graphName),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", edgeTableName),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", nodeTableName),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameParam),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameAuth),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameTemplateParam),
		fmt.Sprintf("DROP TABLE IF EXISTS %s", vectorTableName),
	}
	applySpannerDdlBatch(t, ctx, adminClient, dbString, createStmts, dropStmts)

	// Seed test rows in a single read-write transaction
	_, err = dataClient.ReadWriteTransaction(ctx, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
		if _, err := txn.Update(ctx, spanner.Statement{SQL: insertParamTableStmt, Params: paramTestParams}); err != nil {
			return err
		}
		_, err := txn.Update(ctx, spanner.Statement{SQL: insertAuthTableStmt, Params: authTestParams})
		return err
	})
	if err != nil {
		t.Fatalf("unable to insert test data: %s", err)
	}

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, SpannerToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addSpannerExecuteSqlConfig(t, toolsFile)
	toolsFile = addSpannerReadOnlyConfig(t, toolsFile)
	toolsFile = addTemplateParamConfig(t, toolsFile)
	toolsFile = addSpannerListTablesConfig(t, toolsFile)
	toolsFile = addSpannerListGraphsConfig(t, toolsFile)
	toolsFile = addSpannerSearchCatalogConfig(t, toolsFile)

	// Add semantic search tool config
	insertStmt, searchStmt := getSpannerVectorSearchStmts(vectorTableName)
	toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, SpannerToolType, insertStmt, searchStmt)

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
	select1Want := "[{\"\":\"1\"}]"
	invokeParamWant := "[{\"id\":\"1\",\"name\":\"Alice\"},{\"id\":\"3\",\"name\":\"Sid\"}]"
	accessSchemaWant := "[{\"schema_name\":\"INFORMATION_SCHEMA\"}]"
	toolInvokeMyToolById4Want := `[{"id":"4","name":null}]`
	mcpMyFailToolWant := `"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing GCP request: unable to execute client: unable to parse row: spanner: code = \"InvalidArgument\", desc = \"Syntax error: Unexpected identifier \\\\\\\"SELEC\\\\\\\" [at 1:1]\\\\nSELEC 1;\\\\n^\"`
	mcpMyToolId3NameAliceWant := `{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"id\":\"1\",\"name\":\"Alice\"}"},{"type":"text","text":"{\"id\":\"3\",\"name\":\"Sid\"}"}]}}`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"\":\"1\"}"}]}}`
	tmplSelectAllWwant := "[{\"age\":\"21\",\"id\":\"1\",\"name\":\"Alex\"},{\"age\":\"100\",\"id\":\"2\",\"name\":\"Alice\"}]"
	tmplSelectId1Want := "[{\"age\":\"21\",\"id\":\"1\",\"name\":\"Alex\"}]"

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want,
		tests.WithMyToolId3NameAliceWant(invokeParamWant),
		tests.WithMyArrayToolWant(invokeParamWant),
		tests.WithMyToolById4Want(toolInvokeMyToolById4Want),
	)
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want,
		tests.WithMcpMyToolId3NameAliceWant(mcpMyToolId3NameAliceWant),
		// Spanner returns INT64 values as JSON strings.
		tests.WithMcpMySecureToolWant(invokeParamWant),
	)
	tests.RunToolInvokeWithTemplateParameters(
		t, tableNameTemplateParam,
		tests.WithSelectAllWant(tmplSelectAllWwant),
		tests.WithTmplSelectId1Want(tmplSelectId1Want),
		tests.DisableDdlTest(),
	)
	runSpannerSchemaToolInvokeTest(t, accessSchemaWant)
	runSpannerExecuteSqlToolInvokeTest(t, select1Want, invokeParamWant, tableNameParam)
	runSpannerListTablesTest(t, tableNameParam, tableNameAuth, tableNameTemplateParam)
	runSpannerListTableDetailsTest(t, edgeTableName,
		`"constraint_columns":["id","target_id"]`,
		`"foreign_key_referenced_columns":["id"]`,
		`"foreign_key_referenced_columns":[]`,
	)
	runSpannerListGraphsTest(t, graphName)
	tests.RunSearchCatalogToolTest(t, tests.SearchCatalogTestParams{
		ContainerParamName: "databaseIds",
		ContainerName:      SpannerDatabase,
		ProjectID:          SpannerProject,
		TargetName:         tableNameParam,
		WantKey:            "DisplayName",
		AllowEmpty:         true,
		CheckValue:         false,
	})
	tests.RunSemanticSearchToolInvokeTest(t, "[]", "", "The quick brown fox")
}

// addSpannerSearchCatalogConfig adds the spanner-search-catalog tool configuration
func addSpannerSearchCatalogConfig(t *testing.T, config map[string]any) map[string]any {
	tools, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}
	sources, ok := config["sources"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get sources from config")
	}
	myInstanceConfig, ok := sources["my-instance"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get my-instance from sources")
	}

	// Create a copy of the source config with client OAuth enabled
	oauthSourceConfig := make(map[string]any)
	for k, v := range myInstanceConfig {
		oauthSourceConfig[k] = v
	}
	oauthSourceConfig["useClientOAuth"] = true
	sources["my-oauth-instance"] = oauthSourceConfig

	// Add tools
	tools["my-search-catalog-tool"] = map[string]any{
		"type":        "spanner-search-catalog",
		"source":      "my-instance",
		"description": "Searches for data assets in catalog",
	}
	tools["my-auth-search-catalog-tool"] = map[string]any{
		"type":        "spanner-search-catalog",
		"source":      "my-instance",
		"description": "Searches for data assets in catalog",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	tools["my-client-auth-search-catalog-tool"] = map[string]any{
		"type":        "spanner-search-catalog",
		"source":      "my-oauth-instance",
		"description": "Searches for data assets in catalog",
	}

	config["tools"] = tools
	config["sources"] = sources
	return config
}

// setupSpannerPgVectorTable creates a vector table in Spanner (PostgreSQL dialect) for semantic search testing
func setupSpannerPgVectorTable(t *testing.T, ctx context.Context, adminClient *database.DatabaseAdminClient, dbString string) (string, func(*testing.T)) {
	tableName := newSpannerTestResourceName("vector_table")
	createStatement := fmt.Sprintf(`CREATE TABLE %s (
		id bigint PRIMARY KEY,
		content text,
		embedding float4[]
	)`, tableName)

	op, err := adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
		Database:   dbString,
		Statements: []string{createStatement},
	})
	if err != nil {
		t.Fatalf("unable to start create vector table operation %s: %s", tableName, err)
	}
	err = op.Wait(ctx)
	if err != nil {
		t.Fatalf("unable to create test vector table %s: %s", tableName, err)
	}

	return tableName, func(t *testing.T) {
		teardownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		op, err = adminClient.UpdateDatabaseDdl(teardownCtx, &databasepb.UpdateDatabaseDdlRequest{
			Database:   dbString,
			Statements: []string{fmt.Sprintf("DROP TABLE IF EXISTS %s", tableName)},
		})
		if err != nil {
			t.Errorf("unable to start drop %s operation: %s", tableName, err)
			return
		}
		opErr := op.Wait(teardownCtx)
		if opErr != nil {
			t.Errorf("Teardown failed: %s", opErr)
		}
	}
}

// setupSpannerPgIndexedTable creates a table (PostgreSQL dialect) with a
// secondary index that stores a non-key column via INCLUDE.
func setupSpannerPgIndexedTable(t *testing.T, ctx context.Context, adminClient *database.DatabaseAdminClient, dbString string) (string, string, func(*testing.T)) {
	suffix := strings.ReplaceAll(uuid.New().String(), "-", "")
	tableName := "indexed_table_" + suffix
	indexName := "idx_indexed_table_" + suffix
	statements := []string{
		fmt.Sprintf(`CREATE TABLE %s (
		id bigint PRIMARY KEY,
		val text,
		payload text
	)`, tableName),
		fmt.Sprintf("CREATE INDEX %s ON %s (val) INCLUDE (payload)", indexName, tableName),
	}

	op, err := adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
		Database:   dbString,
		Statements: statements,
	})
	if err != nil {
		t.Fatalf("unable to start create indexed table operation %s: %s", tableName, err)
	}
	err = op.Wait(ctx)
	if err != nil {
		t.Fatalf("unable to create test indexed table %s: %s", tableName, err)
	}

	return tableName, indexName, func(t *testing.T) {
		op, err = adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
			Database: dbString,
			Statements: []string{
				fmt.Sprintf("DROP INDEX IF EXISTS %s", indexName),
				fmt.Sprintf("DROP TABLE IF EXISTS %s", tableName),
			},
		})
		if err != nil {
			t.Errorf("unable to start drop %s operation: %s", tableName, err)
			return
		}
		opErr := op.Wait(ctx)
		if opErr != nil {
			t.Errorf("Teardown failed: %s", opErr)
		}
	}
}

// runSpannerPgListTablesStoringColumnsTest checks that spanner-list-tables
// reports the INCLUDE columns of a secondary index as storing_columns.
func runSpannerPgListTablesStoringColumnsTest(t *testing.T, tableName, indexName, storingColumn string) {
	t.Run("list tables reports index storing columns", func(t *testing.T) {
		url := "http://127.0.0.1:5000/api/tool/list-tables-tool/invoke"
		requestBody := bytes.NewBuffer([]byte(fmt.Sprintf(`{"table_names": "%s"}`, tableName)))
		resp, respBody := tests.RunRequest(t, http.MethodPost, url, requestBody, map[string]string{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(respBody))
		}

		var body map[string]any
		if err := json.Unmarshal(respBody, &body); err != nil {
			t.Fatalf("error parsing response body: %s", err)
		}
		result, ok := body["result"].(string)
		if !ok {
			t.Fatalf("unable to find result in response body")
		}

		var tables []struct {
			ObjectName    string `json:"object_name"`
			ObjectDetails struct {
				Indexes []struct {
					IndexName      string   `json:"index_name"`
					StoringColumns []string `json:"storing_columns"`
				} `json:"indexes"`
			} `json:"object_details"`
		}
		if err := json.Unmarshal([]byte(result), &tables); err != nil {
			t.Fatalf("unable to parse result as JSON array: %s", err)
		}
		if len(tables) != 1 || tables[0].ObjectName != tableName {
			t.Fatalf("expected only table %s, got: %s", tableName, result)
		}

		for _, idx := range tables[0].ObjectDetails.Indexes {
			if idx.IndexName != indexName {
				continue
			}
			if !slices.Equal(idx.StoringColumns, []string{storingColumn}) {
				t.Errorf("index %s: got storing_columns %v, want [%s]", indexName, idx.StoringColumns, storingColumn)
			}
			return
		}
		t.Errorf("index %s not found in result: %s", indexName, result)
	})
}

// getSpannerPgVectorSearchStmts returns statements for spanner semantic search (PostgreSQL dialect)
func getSpannerPgVectorSearchStmts(vectorTableName string) (string, string) {
	insertStmt := fmt.Sprintf("INSERT INTO %s (id, content, embedding) VALUES (1, $1, $2)", vectorTableName)
	searchStmt := fmt.Sprintf("SELECT id, content, spanner.cosine_distance(embedding, $1::float4[]) AS distance FROM %s ORDER BY distance LIMIT 1", vectorTableName)
	return insertStmt, searchStmt
}

func TestSpannerPostgresqlToolEndpoints(t *testing.T) {
	// Skip if environment variables are not set
	if SpannerProject == "" || SpannerInstance == "" {
		t.Skip("SPANNER_PROJECT or SPANNER_INSTANCE not set, skipping PostgreSQL tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	// Create admin client
	adminClient, err := database.NewDatabaseAdminClient(ctx)
	if err != nil {
		t.Fatalf("unable to create admin client: %s", err)
	}
	// Closed after applySpannerDdlBatch drops its table.
	t.Cleanup(func() { _ = adminClient.Close() })

	dbName := SpannerPgDatabase
	if dbName == "" {
		dbName = "pg_test_database"
	}
	t.Logf("Using PostgreSQL database: %s", dbName)

	dbString := fmt.Sprintf("projects/%s/instances/%s/databases/%s", SpannerProject, SpannerInstance, dbName)
	dataClient, err := spanner.NewClient(ctx, dbString)
	if err != nil {
		t.Fatalf("unable to create data client: %s", err)
	}
	defer dataClient.Close()

	cleanupOldSpannerResources(t, ctx, adminClient, dataClient, dbString, "public")

	// Set up table for semantic search
	vectorTableName, tearDownVectorTable := setupSpannerPgVectorTable(t, ctx, adminClient, dbString)
	defer tearDownVectorTable(t)

	// Set up table for the list tables tool
	keysTableName := newSpannerTestResourceName("keys_table")
	applySpannerDdlBatch(t, ctx, adminClient, dbString, []string{fmt.Sprintf(`CREATE TABLE %[1]s (
		id bigint,
		target_id bigint,
		status text DEFAULT '"active"' CHECK (status = '"active"'),
		PRIMARY KEY (id, target_id),
		FOREIGN KEY (target_id, id) REFERENCES %[1]s (id, target_id)
	)`, keysTableName)}, []string{"DROP TABLE IF EXISTS " + keysTableName})

	// Add semantic search tool config
	insertStmt, searchStmt := getSpannerPgVectorSearchStmts(vectorTableName)

	config := map[string]any{
		"sources": map[string]any{
			"my-instance": map[string]any{
				"type":     "spanner",
				"project":  SpannerProject,
				"instance": SpannerInstance,
				"database": dbName,
				"dialect":  "postgresql",
			},
		},
		"tools": map[string]any{},
	}

	// Set up table with a secondary index that stores a column, for list tables
	indexedTableName, indexName, tearDownIndexedTable := setupSpannerPgIndexedTable(t, ctx, adminClient, dbString)
	defer tearDownIndexedTable(t)

	toolsConfig := tests.AddSemanticSearchConfig(t, config, SpannerToolType, insertStmt, searchStmt)
	toolsConfig = addSpannerListTablesConfig(t, toolsConfig)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsConfig, "--enable-api")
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

	runSpannerListTableDetailsTest(t, keysTableName,
		`"constraint_columns":["id","target_id"]`,
		`"foreign_key_referenced_columns":["id","target_id"]`,
		`"foreign_key_referenced_columns":[]`,
		`"column_default":"'\"active\"'::text"`,
		`"constraint_definition":"(status = '\"active\"'::text)"`,
	)

	// Run semantic search test
	tests.RunSemanticSearchToolInvokeTest(t, "[]", "", "The quick brown fox")

	// Run list tables test for an index with INCLUDE columns
	runSpannerPgListTablesStoringColumnsTest(t, indexedTableName, indexName, "payload")
}
