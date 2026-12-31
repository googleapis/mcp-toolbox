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

package mssql

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	_ "github.com/microsoft/go-mssqldb"
)

// setupMSSQLMCPServer sets up the test tables and starts a Toolbox server
// serving the SQL Server tools over the MCP endpoint. Every teardown step is
// registered with t.Cleanup, so nothing leaks if setup fails partway through.
// Cleanups run LIFO, so the server stops before the tables it queries are
// dropped, and the pool is closed last.
func setupMSSQLMCPServer(t *testing.T, ctx context.Context) (string, string, string) {
	sourceConfig := getMsSQLVars(t)

	pool, err := initMSSQLConnection(MSSQLHost, MSSQLPort, MSSQLUser, MSSQLPass, MSSQLDatabase)
	if err != nil {
		t.Fatalf("unable to create SQL Server connection pool: %s", err)
	}
	t.Cleanup(func() { pool.Close() })

	// Generate a unique ID for per-run table isolation
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Cleanup(func() {
		tests.CleanupMSSQLTables(t, context.Background(), pool, uniqueID)
	})

	// create table name with UUID
	tableNameParam := "param_table_" + uniqueID
	tableNameAuth := "auth_table_" + uniqueID
	tableNameTemplateParam := "template_param_table_" + uniqueID

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := tests.GetMSSQLParamToolInfo(tableNameParam)
	teardownTable1 := tests.SetupMsSQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
	t.Cleanup(func() { teardownTable1(t) })

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := tests.GetMSSQLAuthToolInfo(tableNameAuth)
	teardownTable2 := tests.SetupMsSQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	t.Cleanup(func() { teardownTable2(t) })

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, MSSQLToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddMSSQLExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := tests.GetMSSQLTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, MSSQLToolType, tmplSelectCombined, tmplSelectFilterCombined, "")
	toolsFile = tests.AddMSSQLPrebuiltToolConfig(t, toolsFile)
	toolsFile = addNonCloudMSSQLPrebuiltToolConfig(t, toolsFile)

	startMSSQLMCPServer(t, ctx, toolsFile)
	return tableNameParam, tableNameAuth, tableNameTemplateParam
}

func startMSSQLMCPServer(t *testing.T, ctx context.Context, toolsFile map[string]any) {
	t.Helper()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}
}

func TestMSSQLMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	setupMSSQLMCPServer(t, ctx)

	expectedTools := tests.GetBaseMCPExpectedTools()
	expectedTools = append(expectedTools, tests.GetExecuteSQLMCPExpectedTools()...)
	expectedTools = append(expectedTools, tests.GetTemplateParamMCPExpectedTools()...)
	expectedTools = append(expectedTools, tests.MCPToolManifest{
		Name:        "list_tables",
		Description: "Lists tables in the database.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"output_format": map[string]any{"default": "detailed", "description": "Optional: Use 'simple' for names only or 'detailed' for full info.", "type": "string"},
				"table_names":   map[string]any{"default": "", "description": "Optional: A comma-separated list of table names. If empty, details for all tables will be listed.", "type": "string"},
			},
			"required": []any{},
		},
	})
	expectedTools = append(expectedTools, tests.MCPToolManifest{
		Name:        "get_database_object_source_code",
		Description: "Executes a query to retrieve source code for all coding objects.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"namesOnly":   map[string]any{"default": false, "description": "Optional: Set to true to return only object names instead of full object source code.", "type": "boolean"},
				"object_type": map[string]any{"default": "all", "description": "Optional: Specify database object type to retrieve. Allowed values: all, functions, tables, procedures, views, triggers, linked_servers, assemblies.", "type": "string"},
			},
			"required": []any{},
		},
	})

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestMSSQLMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	tableNameParam, tableNameAuth, tableNameTemplateParam := setupMSSQLMCPServer(t, ctx)

	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := tests.GetMSSQLWants()

	tests.RunToolInvokeTest(t, select1Want, tests.DisableArrayTest(), tests.WithMCP())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want, tests.WithMCPSql())
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam, tests.WithMCPTemplate())

	// Run the SQL Server specific tool test over MCP
	tests.RunMSSQLListTablesTest(t, tableNameParam, tableNameAuth, tests.WithMCPExec())
	tests.RunMSSQLGetDatabaseObjectSourceCodeTest(t, tableNameParam, tableNameAuth, tests.WithMCPExec())
}

func TestMSSQLMCPDataTypes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	startMSSQLMCPServer(t, ctx, map[string]any{
		"sources": map[string]any{
			"mssql": getMsSQLVars(t),
		},
		"tools": map[string]any{
			"execute-sql": map[string]any{
				"type":        "mssql-execute-sql",
				"source":      "mssql",
				"description": "Execute a SQL statement",
			},
		},
	})

	cases := []struct {
		name string
		sql  string
		want string
	}{
		{
			name: "Unicode",
			sql:  "SELECT CAST(N'你好 🌏' AS nvarchar(max)) AS [value]",
			want: "你好 🌏",
		},
		{
			name: "long text",
			// Casting the input to nvarchar(max) prevents REPLICATE from truncating at 8,000 bytes.
			sql:  "SELECT REPLICATE(CAST(N'x' AS nvarchar(max)), 5000) + N'끝' AS [value]",
			want: strings.Repeat("x", 5000) + "끝",
		},
		{
			name: "JSON text",
			sql:  "SELECT (SELECT N'你好' AS greeting, 42 AS [count] FOR JSON PATH, WITHOUT_ARRAY_WRAPPER) AS [value]",
			want: `{"greeting":"你好","count":42}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, resp, err := tests.InvokeMCPTool(t, "execute-sql", map[string]any{"sql": tc.sql}, nil)
			if err != nil {
				t.Fatalf("calling execute-sql: %v", err)
			}
			if status != http.StatusOK || resp.Error != nil || resp.Result.IsError {
				t.Fatalf("execute-sql failed (HTTP %d): %+v", status, resp)
			}
			if len(resp.Result.Content) != 1 || resp.Result.Content[0].Type != "text" {
				t.Fatalf("expected one text result, got %+v", resp.Result.Content)
			}
			var row struct {
				Value string `json:"value"`
			}
			if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &row); err != nil {
				t.Fatalf("decoding SQL result row: %v", err)
			}
			if diff := cmp.Diff(tc.want, row.Value); diff != "" {
				t.Errorf("unexpected SQL result (-want +got):\n%s", diff)
			}
		})
	}
}
