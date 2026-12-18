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

//go:build !omni_only

package spanner

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"cloud.google.com/go/spanner/admin/database/apiv1/databasepb"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

const spannerMCPTeardownTimeout = 3 * time.Minute

// sqlParamSchema is the input schema shared by the spanner-execute-sql tools.
func sqlParamSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"sql": map[string]any{"type": "string", "description": "The sql to execute."}},
		"required":   []any{"sql"},
	}
}

// noParamSchema is the input schema of a spanner-sql tool that takes no parameters.
func noParamSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
		"required":   []any{},
	}
}

// searchCatalogSchema is the input schema shared by the spanner-search-catalog tools.
func searchCatalogSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prompt": map[string]any{"type": "string", "description": "Prompt representing search intention. Do not rewrite the prompt."},
			"databaseIds": map[string]any{
				"type": "array", "description": "Array of database IDs.", "default": []any{},
				"items": map[string]any{"type": "string", "description": "The IDs of the spanner database."},
			},
			"projectIds": map[string]any{
				"type": "array", "description": "Array of project IDs.", "default": []any{},
				"items": map[string]any{"type": "string", "description": "The IDs of the GCP project."},
			},
			"types": map[string]any{
				"type": "array", "description": "Array of data types to filter by.", "default": []any{},
				"items": map[string]any{"type": "string", "description": "The type of the data. Accepted values are: SERVICE, DATABASE, TABLE, VIEW."},
			},
			// Numbers in the served schema arrive as float64 once decoded.
			"pageSize": map[string]any{"type": "integer", "description": "Number of results in the search page.", "default": float64(5)},
		},
		"required": []any{"prompt"},
	}
}

// getSpannerMCPExpectedTools returns the manifest tools/list serves for the
// GoogleSQL test config: the shared base tools, the subset of the shared
// template parameter tools this source registers, and the Spanner-specific
// tools.
func getSpannerMCPExpectedTools() []tests.MCPToolManifest {
	expected := tests.GetBaseMCPExpectedTools()

	// Spanner registers a third, read-only execute-sql tool alongside the two
	// the shared helper describes.
	expected = append(expected, tests.GetExecuteSQLMCPExpectedTools()...)
	expected = append(expected, tests.MCPToolManifest{
		Name:        "my-exec-sql-tool-read-only",
		Description: "Tool to execute sql",
		InputSchema: sqlParamSchema(),
	})

	// addTemplateParamConfig in this package registers five of the seven shared
	// template parameter tools; it has no DDL tools, which is also why the
	// legacy test passes DisableDdlTest.
	for _, tool := range tests.GetTemplateParamMCPExpectedTools() {
		switch tool.Name {
		case "create-table-templateParams-tool", "drop-table-templateParams-tool":
			continue
		}
		expected = append(expected, tool)
	}

	expected = append(expected,
		tests.MCPToolManifest{Name: "access-schema", Description: "Tool to access information schema.", InputSchema: noParamSchema()},
		tests.MCPToolManifest{Name: "access-schema-read-only", Description: "Tool to access information schema in read-only mode.", InputSchema: noParamSchema()},
		tests.MCPToolManifest{
			Name:        "list-tables-tool",
			Description: "Lists tables with their schema information",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"table_names":   map[string]any{"type": "string", "default": "", "description": "Optional: A comma-separated list of table names. If empty, details for all tables in user-accessible schemas will be listed."},
					"output_format": map[string]any{"type": "string", "default": "detailed", "description": "Optional: Use 'simple' to return table names only or use 'detailed' to return the full information schema."},
				},
				"required": []any{},
			},
		},
		tests.MCPToolManifest{
			Name:        "list-graphs-tool",
			Description: "Lists graphs with their schema information",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"graph_names":   map[string]any{"type": "string", "default": "", "description": "Optional: A comma-separated list of graph names. If empty, details for all graphs in user-accessible schemas will be listed."},
					"output_format": map[string]any{"type": "string", "default": "detailed", "description": "Optional: Use 'simple' to return graph names only or use 'detailed' to return the full information schema."},
				},
				"required": []any{},
			},
		},
		tests.MCPToolManifest{Name: "my-search-catalog-tool", Description: "Searches for data assets in catalog", InputSchema: searchCatalogSchema()},
		tests.MCPToolManifest{Name: "my-auth-search-catalog-tool", Description: "Searches for data assets in catalog", InputSchema: searchCatalogSchema()},
		tests.MCPToolManifest{Name: "my-client-auth-search-catalog-tool", Description: "Searches for data assets in catalog", InputSchema: searchCatalogSchema()},
		tests.MCPToolManifest{
			Name:        "insert_docs",
			Description: "Stores content and its vector embedding into the documents table.",
			InputSchema: map[string]any{
				"type": "object",
				// text_to_embed is generated by the embedding model, so it is
				// not part of the served schema.
				"properties": map[string]any{"content": map[string]any{"type": "string", "description": "The text content associated with the vector."}},
				"required":   []any{"content"},
			},
		},
		tests.MCPToolManifest{
			Name:        "search_docs",
			Description: "Finds the most semantically similar document to the query vector.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"query": map[string]any{"type": "string", "description": "The text content to search for."}},
				"required":   []any{"query"},
			},
		},
	)

	return expected
}

// setupSpannerMCPServer optionally creates the test fixtures and starts a
// Toolbox server serving the Spanner GoogleSQL tools over the MCP endpoint.
// Every teardown step is registered with t.Cleanup so nothing leaks if setup
// fails partway through; cleanups run LIFO so the server stops before the
// objects it queries are dropped and the clients close last.
func setupSpannerMCPServer(t *testing.T, ctx context.Context, createFixtures bool) (tableNameParam, tableNameAuth, tableNameTemplateParam, graphName string) {
	t.Helper()

	sourceConfig := getSpannerVars(t)

	// create table names with UUID
	tableNameParam = "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth = "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam = "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	vectorTableName := "vector_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSpannerParamToolInfo(tableNameParam)
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSpannerAuthToolInfo(tableNameAuth)

	if createFixtures {
		// Construct shared test clients from context.Background() so they
		// remain usable during t.Cleanup even if the test context expires.
		dataClient, adminClient, err := initSpannerClients(context.Background(), SpannerProject, SpannerInstance, SpannerDatabase)
		if err != nil {
			t.Fatalf("unable to create Spanner client: %s", err)
		}
		t.Cleanup(dataClient.Close)
		t.Cleanup(func() { _ = adminClient.Close() })

		dbString := fmt.Sprintf("projects/%s/instances/%s/databases/%s", SpannerProject, SpannerInstance, SpannerDatabase)

		createStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64, name STRING(MAX), age INT64) PRIMARY KEY (id)", tableNameTemplateParam)
		nodeTableName := "node_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		createNodeStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64 NOT NULL) PRIMARY KEY (id)", nodeTableName)

		edgeTableName := "edge_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		createEdgeStatementTmpl := fmt.Sprintf(`
	CREATE TABLE %[1]s (
		id INT64 NOT NULL,
		target_id INT64 NOT NULL,
		FOREIGN KEY (target_id) REFERENCES %[2]s (id)
	) PRIMARY KEY (id, target_id),
	 INTERLEAVE IN PARENT %[2]s ON DELETE CASCADE
	`, edgeTableName, nodeTableName)

		graphName = "graph_" + strings.ReplaceAll(uuid.New().String(), "-", "")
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

		// Register one batched DROP LRO before issuing CREATE so partial LROs
		// or failed seed inserts never leak objects. Ordered graphs -> child
		// interleaved edge table -> parent/standalone tables.
		dropStmts := []string{
			fmt.Sprintf("DROP PROPERTY GRAPH IF EXISTS %s", graphName),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", edgeTableName),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", nodeTableName),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameParam),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameAuth),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameTemplateParam),
			fmt.Sprintf("DROP TABLE IF EXISTS %s", vectorTableName),
		}
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), spannerMCPTeardownTimeout)
			defer cleanupCancel()
			op, dropErr := adminClient.UpdateDatabaseDdl(cleanupCtx, &databasepb.UpdateDatabaseDdlRequest{
				Database:   dbString,
				Statements: dropStmts,
			})
			if dropErr != nil {
				t.Errorf("unable to start batched drop DDL operation: %s", dropErr)
				return
			}
			if waitErr := op.Wait(cleanupCtx); waitErr != nil {
				t.Errorf("batched drop DDL teardown failed: %s", waitErr)
			}
		})

		// Batch all CREATE DDL statements into a single LRO instead of 7
		// sequential 10-20s operations.
		op, err := adminClient.UpdateDatabaseDdl(ctx, &databasepb.UpdateDatabaseDdlRequest{
			Database: dbString,
			Statements: []string{
				createParamTableStmt,
				createAuthTableStmt,
				createStatementTmpl,
				createNodeStatementTmpl,
				createEdgeStatementTmpl,
				createGraphStmt,
				createVectorTableStmt,
			},
		})
		if err != nil {
			t.Fatalf("unable to start batched create DDL operation: %s", err)
		}
		if err := op.Wait(ctx); err != nil {
			t.Fatalf("batched create DDL failed: %s", err)
		}

		// Seed param and auth tables in a single ReadWriteTransaction.
		_, err = dataClient.ReadWriteTransaction(ctx, func(ctx context.Context, txn *spanner.ReadWriteTransaction) error {
			_, err := txn.BatchUpdate(ctx, []spanner.Statement{
				{SQL: insertParamTableStmt, Params: paramTestParams},
				{SQL: insertAuthTableStmt, Params: authTestParams},
			})
			return err
		})
		if err != nil {
			t.Fatalf("unable to insert test data: %s", err)
		}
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

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	// Registered last so it runs first, stopping the server before the objects
	// it queries are dropped.
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	return tableNameParam, tableNameAuth, tableNameTemplateParam, graphName
}

func TestSpannerMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	setupSpannerMCPServer(t, ctx, false)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, getSpannerMCPExpectedTools())
	})
}

func TestSpannerMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	tableNameParam, tableNameAuth, tableNameTemplateParam, graphName := setupSpannerMCPServer(t, ctx, true)

	// Spanner returns INT64 values as JSON strings, so the row expectations
	// from the legacy test are carried over unchanged.
	select1Want := "[{\"\":\"1\"}]"
	invokeParamWant := "[{\"id\":\"1\",\"name\":\"Alice\"},{\"id\":\"3\",\"name\":\"Sid\"}]"
	accessSchemaWant := "[{\"schema_name\":\"INFORMATION_SCHEMA\"}]"
	toolInvokeMyToolById4Want := `[{"id":"4","name":null}]`
	mcpMyFailToolWant := `"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing GCP request: unable to execute client: unable to parse row: spanner: code = \"InvalidArgument\", desc = \"Syntax error: Unexpected identifier \\\\\\\"SELEC\\\\\\\" [at 1:1]\\\\nSELEC 1;\\\\n^\"`
	mcpMyToolId3NameAliceWant := `{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"id\":\"1\",\"name\":\"Alice\"}"},{"type":"text","text":"{\"id\":\"3\",\"name\":\"Sid\"}"}]}}`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"\":\"1\"}"}]}}`
	tmplSelectAllWwant := "[{\"age\":\"21\",\"id\":\"1\",\"name\":\"Alex\"},{\"age\":\"100\",\"id\":\"2\",\"name\":\"Alice\"}]"
	tmplSelectId1Want := "[{\"age\":\"21\",\"id\":\"1\",\"name\":\"Alex\"}]"

	tests.RunToolInvokeTest(t, select1Want,
		tests.WithMyToolId3NameAliceWant(invokeParamWant),
		tests.WithMyArrayToolWant(invokeParamWant),
		tests.WithMyToolById4Want(toolInvokeMyToolById4Want),
		tests.WithMCP(),
	)
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want,
		tests.WithMcpMyToolId3NameAliceWant(mcpMyToolId3NameAliceWant),
		tests.WithMcpMySecureToolWant(invokeParamWant),
	)
	tests.RunToolInvokeWithTemplateParameters(
		t, tableNameTemplateParam,
		tests.WithSelectAllWant(tmplSelectAllWwant),
		tests.WithTmplSelectId1Want(tmplSelectId1Want),
		tests.DisableDdlTest(),
		tests.WithMCPTemplate(),
	)
	runSpannerSchemaToolInvokeTest(t, accessSchemaWant, withMCPExec())
	runSpannerExecuteSqlToolInvokeTest(t, select1Want, invokeParamWant, tableNameParam, withMCPExec())
	runSpannerListTablesTest(t, tableNameParam, tableNameAuth, tableNameTemplateParam, withMCPExec())
	runSpannerListGraphsTest(t, graphName, withMCPExec())
	tests.RunSearchCatalogToolTest(t, tests.SearchCatalogTestParams{
		ContainerParamName: "databaseIds",
		ContainerName:      SpannerDatabase,
		ProjectID:          SpannerProject,
		TargetName:         tableNameParam,
		WantKey:            "DisplayName",
		AllowEmpty:         true,
		CheckValue:         false,
	}, tests.WithMCPExec())
	tests.RunSemanticSearchToolInvokeTest(t, "[]", "", "The quick brown fox", tests.WithMCPExec())
}
