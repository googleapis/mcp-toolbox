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

package clickhouse

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestClickHouseMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	setupClickHouseInstance(ctx, t)
	sourceConfig := getClickHouseVars(t)

	pool, err := initClickHouseConnectionPool(ClickHouseHost, ClickHousePort, ClickHouseUser, ClickHousePass, ClickHouseDatabase, ClickHouseProtocol)
	if err != nil {
		t.Fatalf("unable to create ClickHouse connection pool: %s", err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("unable to close ClickHouse connection pool: %s", err)
		}
	})

	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getClickHouseSQLParamToolInfo(tableNameParam)
	teardownTable1 := setupClickHouseSQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
	t.Cleanup(func() { teardownTable1(t) })

	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getClickHouseSQLAuthToolInfo(tableNameAuth)
	teardownTable2 := setupClickHouseSQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	t.Cleanup(func() { teardownTable2(t) })

	toolsFile := tests.GetToolsConfig(sourceConfig, ClickHouseToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addClickHouseExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getClickHouseSQLTmplToolStatement()
	toolsFile = addClickHouseTemplateParamConfig(t, toolsFile, ClickHouseToolType, tmplSelectCombined, tmplSelectFilterCombined)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Expected Manifest
	expectedTools := tests.GetBaseMCPExpectedTools()

	execSQLTools := tests.GetExecuteSQLMCPExpectedTools()
	for i := range execSQLTools {
		props := execSQLTools[i].InputSchema["properties"].(map[string]any)
		props["sql"].(map[string]any)["description"] = "The SQL statement to execute."
		props["params"] = map[string]any{
			"type": "object",
			"description": "Optional query parameters for {name:Type} placeholders in the SQL statement, by name. ClickHouse binds them " +
				"on the server. Each value is a string in ClickHouse's text format for its type (e.g. \"42\", " +
				"\"2024-01-31\", \"['a','b']\").",
			"additionalProperties": map[string]any{"type": "string"},
		}
	}
	expectedTools = append(expectedTools, execSQLTools...)

	tmplTools := tests.GetTemplateParamMCPExpectedTools()
	for i := range tmplTools {
		switch tmplTools[i].Name {
		case "insert-table-templateParams-tool":
			tmplTools[i].Description = "Insert table tool with template parameters"
		case "select-templateParams-tool":
			tmplTools[i].Description = "Select table tool with template parameters"
		case "select-templateParams-combined-tool":
			tmplTools[i].Description = "Select table tool with combined template parameters"
		case "select-fields-templateParams-tool":
			tmplTools[i].Description = "Select specific fields tool with template parameters"
			props := tmplTools[i].InputSchema["properties"].(map[string]any)
			delete(props, "fields")
			tmplTools[i].InputSchema["required"] = []any{"tableName"}
		case "select-filter-templateParams-combined-tool":
			tmplTools[i].Description = "Select table tool with filter template parameters"
			props := tmplTools[i].InputSchema["properties"].(map[string]any)
			props["name"].(map[string]any)["description"] = "the name to filter by"
		}
	}
	expectedTools = append(expectedTools, tmplTools...)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestClickHouseMCPCallTool(t *testing.T) {
	t.Run("shared tools", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		t.Cleanup(cancel)
		setupClickHouseInstance(ctx, t)
		sourceConfig := getClickHouseVars(t)

		pool, err := initClickHouseConnectionPool(ClickHouseHost, ClickHousePort, ClickHouseUser, ClickHousePass, ClickHouseDatabase, ClickHouseProtocol)
		if err != nil {
			t.Fatalf("unable to create ClickHouse connection pool: %s", err)
		}
		t.Cleanup(func() {
			if err := pool.Close(); err != nil {
				t.Errorf("unable to close ClickHouse connection pool: %s", err)
			}
		})

		tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameExecSQL := "exec_sql_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		t.Cleanup(func() { execClickHouseCleanup(t, pool, fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameTemplateParam)) })
		t.Cleanup(func() { execClickHouseCleanup(t, pool, fmt.Sprintf("DROP TABLE IF EXISTS %s", tableNameExecSQL)) })

		createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getClickHouseSQLParamToolInfo(tableNameParam)
		teardownTable1 := setupClickHouseSQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
		t.Cleanup(func() { teardownTable1(t) })

		createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getClickHouseSQLAuthToolInfo(tableNameAuth)
		teardownTable2 := setupClickHouseSQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
		t.Cleanup(func() { teardownTable2(t) })

		toolsFile := tests.GetToolsConfig(sourceConfig, ClickHouseToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
		toolsFile = addClickHouseExecuteSqlConfig(t, toolsFile)
		tmplSelectCombined, tmplSelectFilterCombined := getClickHouseSQLTmplToolStatement()
		toolsFile = addClickHouseTemplateParamConfig(t, toolsFile, ClickHouseToolType, tmplSelectCombined, tmplSelectFilterCombined)

		cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
		if err != nil {
			t.Fatalf("command initialization returned an error: %s", err)
		}
		t.Cleanup(cleanup)

		waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
		defer waitCancel()
		out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
		if err != nil {
			t.Logf("toolbox command logs: \n%s", out)
			t.Fatalf("toolbox didn't start successfully: %s", err)
		}

		select1Want, mcpSelect1Want, mcpMyFailToolWant, createTableStatement, nilIdWant := getClickHouseWants(tableNameExecSQL)

		tests.RunToolInvokeTest(t, select1Want, tests.WithMCP(), tests.WithMyToolById4Want(nilIdWant))
		tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want, tests.WithExecuteTableName(tableNameExecSQL), tests.WithMCPSql())
		tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
		tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam, tests.WithMCPTemplate())
	})

	t.Run("clickhouse-sql tool", func(t *testing.T) {
		runClickHouseSQLToolTest(t, withMCPExec())
	})

	t.Run("clickhouse-execute-sql tool", func(t *testing.T) {
		runClickHouseExecuteSQLToolTest(t, withMCPExec())
	})

	t.Run("edge cases", func(t *testing.T) {
		runClickHouseEdgeCasesTest(t, withMCPExec())
	})

	t.Run("clickhouse-list-databases tool", func(t *testing.T) {
		runClickHouseListDatabasesToolTest(t, withMCPExec())
	})

	t.Run("clickhouse-list-tables tool", func(t *testing.T) {
		runClickHouseListTablesToolTest(t, withMCPExec())
	})
}
