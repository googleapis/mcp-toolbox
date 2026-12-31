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

//go:build omni_only

package spanner

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestSpannerOmniMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	endpoint, cleanupContainer := setupSpannerOmniContainer(ctx, t)
	defer cleanupContainer()

	dbName := "omni_test_db"
	_, _, _, closeClients := initSpannerOmniClients(ctx, t, endpoint, dbName)
	defer closeClients()
	sourceConfig := getSpannerOmniVars(endpoint, dbName)

	_, _, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, _ := getSpannerParamToolInfo("param_table")
	_, _, authToolStmt, _ := getSpannerAuthToolInfo("auth_table")
	toolsFile := tests.GetToolsConfig(sourceConfig, SpannerToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addSpannerExecuteSqlConfig(t, toolsFile)
	toolsFile = addSpannerReadOnlyConfig(t, toolsFile)
	toolsFile = addTemplateParamConfig(t, toolsFile)
	toolsFile = addSpannerListTablesConfig(t, toolsFile)
	toolsFile = addSpannerListGraphsConfig(t, toolsFile)
	// addSpannerSearchCatalogConfig adds a useClientOAuth source, which Omni
	// rejects, so only the plain search catalog tool is added here.
	toolsFile["tools"].(map[string]any)["my-search-catalog-tool"] = map[string]any{
		"type":        "spanner-search-catalog",
		"source":      "my-instance",
		"description": "Searches for data assets in catalog",
	}

	// Semantic search needs a Gemini API key for the embedding model.
	runSemanticSearch := os.Getenv("API_KEY") != ""
	if runSemanticSearch {
		insertStmt, searchStmt := getSpannerVectorSearchStmts("vector_table")
		toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, SpannerToolType, insertStmt, searchStmt)
	}

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	sqlParamSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"sql": map[string]any{"type": "string", "description": "The sql to execute."}},
		"required":   []any{"sql"},
	}
	noParamSchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{},
		"required":   []any{},
	}
	searchCatalogSchema := map[string]any{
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
			"pageSize": map[string]any{"type": "integer", "description": "Number of results in the search page.", "default": float64(5)},
		},
		"required": []any{"prompt"},
	}

	expectedTools := tests.GetBaseMCPExpectedTools()
	expectedTools = append(expectedTools, tests.GetExecuteSQLMCPExpectedTools()...)
	expectedTools = append(expectedTools, tests.MCPToolManifest{
		Name:        "my-exec-sql-tool-read-only",
		Description: "Tool to execute sql",
		InputSchema: sqlParamSchema,
	})
	for _, tool := range tests.GetTemplateParamMCPExpectedTools() {
		switch tool.Name {
		case "create-table-templateParams-tool", "drop-table-templateParams-tool":
			continue
		}
		expectedTools = append(expectedTools, tool)
	}
	expectedTools = append(expectedTools,
		tests.MCPToolManifest{Name: "access-schema", Description: "Tool to access information schema.", InputSchema: noParamSchema},
		tests.MCPToolManifest{Name: "access-schema-read-only", Description: "Tool to access information schema in read-only mode.", InputSchema: noParamSchema},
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
		tests.MCPToolManifest{Name: "my-search-catalog-tool", Description: "Searches for data assets in catalog", InputSchema: searchCatalogSchema},
	)
	if runSemanticSearch {
		expectedTools = append(expectedTools,
			tests.MCPToolManifest{
				Name:        "insert_docs",
				Description: "Stores content and its vector embedding into the documents table.",
				InputSchema: map[string]any{
					"type":       "object",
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
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestSpannerOmniMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	endpoint, cleanupContainer := setupSpannerOmniContainer(ctx, t)
	defer cleanupContainer()

	// The container is discarded at the end, so the database, tables, and
	// graph below aren't torn down individually.
	dbName := "omni_test_db"
	dataClient, adminClient, dbString, closeClients := initSpannerOmniClients(ctx, t, endpoint, dbName)
	defer closeClients()
	sourceConfig := getSpannerOmniVars(endpoint, dbName)

	// create table name with UUID
	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSpannerParamToolInfo(tableNameParam)
	setupSpannerTable(t, ctx, adminClient, dataClient, createParamTableStmt, insertParamTableStmt, tableNameParam, dbString, paramTestParams)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSpannerAuthToolInfo(tableNameAuth)
	setupSpannerTable(t, ctx, adminClient, dataClient, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, dbString, authTestParams)

	// set up data for template param tool
	createStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64, name STRING(MAX), age INT64) PRIMARY KEY (id)", tableNameTemplateParam)
	setupSpannerTable(t, ctx, adminClient, dataClient, createStatementTmpl, "", tableNameTemplateParam, dbString, nil)

	// set up for graph tool
	nodeTableName := "node_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	createNodeStatementTmpl := fmt.Sprintf("CREATE TABLE %s (id INT64 NOT NULL) PRIMARY KEY (id)", nodeTableName)
	setupSpannerTable(t, ctx, adminClient, dataClient, createNodeStatementTmpl, "", nodeTableName, dbString, nil)

	edgeTableName := "edge_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	createEdgeStatementTmpl := fmt.Sprintf(`
	CREATE TABLE %[1]s (
		id INT64 NOT NULL,
		target_id INT64 NOT NULL,
		status STRING(16) DEFAULT ("active"),
		CHECK (status IN ("active", "inactive")),
		FOREIGN KEY (target_id) REFERENCES %[2]s (id)
	) PRIMARY KEY (id, target_id),
	 INTERLEAVE IN PARENT %[2]s ON DELETE CASCADE
	`, edgeTableName, nodeTableName)
	setupSpannerTable(t, ctx, adminClient, dataClient, createEdgeStatementTmpl, "", edgeTableName, dbString, nil)

	graphName := "graph_" + strings.ReplaceAll(uuid.New().String(), "-", "")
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
	setupSpannerGraph(t, ctx, adminClient, createGraphStmt, graphName, dbString)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, SpannerToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addSpannerExecuteSqlConfig(t, toolsFile)
	toolsFile = addSpannerReadOnlyConfig(t, toolsFile)
	toolsFile = addTemplateParamConfig(t, toolsFile)
	toolsFile = addSpannerListTablesConfig(t, toolsFile)
	toolsFile = addSpannerListGraphsConfig(t, toolsFile)
	// addSpannerSearchCatalogConfig adds a useClientOAuth source, which Omni
	// rejects, so only the plain search catalog tool is added here.
	toolsFile["tools"].(map[string]any)["my-search-catalog-tool"] = map[string]any{
		"type":        "spanner-search-catalog",
		"source":      "my-instance",
		"description": "Searches for data assets in catalog",
	}

	// Semantic search needs a Gemini API key for the embedding model.
	runSemanticSearch := os.Getenv("API_KEY") != ""
	if runSemanticSearch {
		vectorTableName, _ := setupSpannerVectorTable(t, ctx, adminClient, dbString)
		insertStmt, searchStmt := getSpannerVectorSearchStmts(vectorTableName)
		toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, SpannerToolType, insertStmt, searchStmt)
	}

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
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

	// These helpers also cover the Toolbox auth services, which need Google
	// credentials (available in Cloud Build) regardless of the database.
	if hasGoogleCredentials(t) {
		tests.RunToolInvokeTest(t, select1Want,
			tests.WithMyToolId3NameAliceWant(invokeParamWant),
			tests.WithMyArrayToolWant(invokeParamWant),
			tests.WithMyToolById4Want(toolInvokeMyToolById4Want),
			tests.WithMCP(),
		)
		tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want,
			tests.WithMcpMyToolId3NameAliceWant(mcpMyToolId3NameAliceWant),
			// Spanner returns INT64 values as JSON strings.
			tests.WithMcpMySecureToolWant(invokeParamWant),
		)
		runSpannerExecuteSqlToolInvokeTest(t, select1Want, invokeParamWant, tableNameParam, withMCPExec())
	} else {
		t.Log("Google credentials not found; skipping tool invoke, MCP, and execute SQL tests that include auth")
	}
	tests.RunToolInvokeWithTemplateParameters(
		t, tableNameTemplateParam,
		tests.WithSelectAllWant(tmplSelectAllWwant),
		tests.WithTmplSelectId1Want(tmplSelectId1Want),
		tests.DisableDdlTest(),
		tests.WithMCPTemplate(),
	)
	runSpannerSchemaToolInvokeTest(t, accessSchemaWant, withMCPExec())
	runSpannerListTablesTest(t, tableNameParam, tableNameAuth, tableNameTemplateParam, withMCPExec())
	runSpannerListTableDetailsTest(t, edgeTableName, []string{
		`"constraint_columns":["id","target_id"]`,
		`"foreign_key_referenced_columns":["id"]`,
		`"foreign_key_referenced_columns":[]`,
		`"column_default":"\"active\""`,
		`"constraint_definition":"status IN (\"active\", \"inactive\")"`,
	}, withMCPExec())
	runSpannerListGraphsTest(t, graphName, withMCPExec())
	runSpannerOmniSearchCatalogTest(t, withMCPExec())
	if runSemanticSearch {
		tests.RunSemanticSearchToolInvokeTest(t, "[]", "", "The quick brown fox", tests.WithMCPExec())
	}
}
