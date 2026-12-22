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

package sqlite

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	v20251125 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20251125"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestSQLiteMCPListTools(t *testing.T) {
	t.Run("tools", func(t *testing.T) {
		db, sqliteDb, err := initSQLiteDb(t, SQLiteDatabase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })

		sourceConfig := getSQLiteVars(t)
		sourceConfig["database"] = sqliteDb
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		t.Cleanup(cancel)

		tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

		createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSQLiteParamToolInfo(tableNameParam)
		setupSQLiteTestDB(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

		createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSQLiteAuthToolInfo(tableNameAuth)
		setupSQLiteTestDB(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

		toolsFile := tests.GetToolsConfig(sourceConfig, SQLiteToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
		tmplSelectCombined, tmplSelectFilterCombined := getSQLiteTmplToolStatement()
		toolsFile = tests.AddTemplateParamConfig(t, toolsFile, SQLiteToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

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

		expected := tests.GetBaseMCPExpectedTools()
		expected = append(expected, tests.GetTemplateParamMCPExpectedTools()...)
		tests.RunMCPToolsListMethod(t, expected)
	})
	t.Run("execute_sql", func(t *testing.T) {
		db, sqliteDb, err := initSQLiteDb(t, SQLiteDatabase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })

		sourceConfig := getSQLiteVars(t)
		sourceConfig["database"] = sqliteDb
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		t.Cleanup(cancel)

		tableName := "exec_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		createStmt := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id INTEGER PRIMARY KEY, name TEXT);", tableName)
		insertStmt := fmt.Sprintf("INSERT INTO %s (name) VALUES (?);", tableName)
		params := []any{"Bob"}
		setupSQLiteTestDB(t, ctx, db, createStmt, insertStmt, tableName, params)

		toolConfig := map[string]any{
			"tools": map[string]any{
				"my-exec-sql-tool": map[string]any{
					"type":        "sqlite-execute-sql",
					"source":      "my-instance",
					"description": "Tool to execute SQL statements",
				},
			},
			"sources": map[string]any{
				"my-instance": sourceConfig,
			},
			"authServices": map[string]any{
				"my-google-auth": map[string]any{
					"type":     "google",
					"clientId": tests.ClientId,
				},
			},
		}

		cmd, cleanup, err := tests.StartCmd(ctx, toolConfig)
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

		// This fixture only configures the unauthenticated execute-SQL tool.
		for _, tool := range tests.GetExecuteSQLMCPExpectedTools() {
			if tool.Name == "my-exec-sql-tool" {
				tool.Description = "Tool to execute SQL statements"
				tests.RunMCPToolsListMethod(t, []tests.MCPToolManifest{tool})
				return
			}
		}
		t.Fatal("execute-SQL manifest is missing")
	})
}

func TestSQLiteMCPCallTool(t *testing.T) {
	t.Run("tools", func(t *testing.T) {
		db, sqliteDb, err := initSQLiteDb(t, SQLiteDatabase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })

		sourceConfig := getSQLiteVars(t)
		sourceConfig["database"] = sqliteDb
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		t.Cleanup(cancel)

		tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

		createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSQLiteParamToolInfo(tableNameParam)
		setupSQLiteTestDB(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

		createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSQLiteAuthToolInfo(tableNameAuth)
		setupSQLiteTestDB(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

		toolsFile := tests.GetToolsConfig(sourceConfig, SQLiteToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
		tmplSelectCombined, tmplSelectFilterCombined := getSQLiteTmplToolStatement()
		toolsFile = tests.AddTemplateParamConfig(t, toolsFile, SQLiteToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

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

		mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing request: unable to execute query: SQL logic error: near \"SELEC\": syntax error (1)"}],"isError":true}}`
		mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"1\":1}"}]}}`

		tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
		tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam, tests.WithMCPTemplate())
	})
	t.Run("execute_sql", func(t *testing.T) {
		db, sqliteDb, err := initSQLiteDb(t, SQLiteDatabase)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })

		sourceConfig := getSQLiteVars(t)
		sourceConfig["database"] = sqliteDb
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		t.Cleanup(cancel)

		tableName := "exec_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
		createStmt := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id INTEGER PRIMARY KEY, name TEXT);", tableName)
		insertStmt := fmt.Sprintf("INSERT INTO %s (name) VALUES (?);", tableName)
		params := []any{"Bob"}
		setupSQLiteTestDB(t, ctx, db, createStmt, insertStmt, tableName, params)

		toolConfig := map[string]any{
			"tools": map[string]any{
				"my-exec-sql-tool": map[string]any{
					"type":        "sqlite-execute-sql",
					"source":      "my-instance",
					"description": "Tool to execute SQL statements",
				},
			},
			"sources": map[string]any{
				"my-instance": sourceConfig,
			},
			"authServices": map[string]any{
				"my-google-auth": map[string]any{
					"type":     "google",
					"clientId": tests.ClientId,
				},
			},
		}

		cmd, cleanup, err := tests.StartCmd(ctx, toolConfig)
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

		runSQLiteExecuteSQLTests(t, tableName, withMCPExec())
	})
}
