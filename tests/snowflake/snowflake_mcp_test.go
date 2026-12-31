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

package snowflake

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	_ "github.com/snowflakedb/gosnowflake/v2"
)

// setupSnowflakeMCPServer sets up the test tables and starts a Toolbox server
// serving the Snowflake tools over the MCP endpoint. Every teardown step is
// registered with t.Cleanup, so nothing leaks if setup fails partway through.
// Cleanups run LIFO, so the server stops before the tables it queries are
// dropped, and the connection is closed last.
func setupSnowflakeMCPServer(t *testing.T, ctx context.Context) (string, string) {
	sourceConfig := getSnowflakeVars(t)

	db, err := initSnowflakeConnectionPool(ctx, SnowflakeAccount, SnowflakeUser, SnowflakePassword, SnowflakeDatabase, SnowflakeSchema, SnowflakeWarehouse, SnowflakeRole)
	if err != nil {
		t.Fatalf("unable to create snowflake connection pool: %s", err)
	}
	t.Cleanup(func() { db.Close() })

	// create table name with UUID
	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameExecSQL := "exec_sql_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		for _, tableName := range []string{tableNameExecSQL, tableNameTemplateParam} {
			if _, err := db.ExecContext(cleanupCtx, fmt.Sprintf("DROP TABLE IF EXISTS %s;", tableName)); err != nil {
				t.Errorf("Teardown failed for table %s: %s", tableName, err)
			}
		}
	})

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSnowflakeParamToolInfo(tableNameParam)
	setupSnowflakeTable(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSnowflakeAuthToolInfo(tableNameAuth)
	setupSnowflakeTable(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, SnowflakeToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addSnowflakeExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getSnowflakeTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, SnowflakeToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	// Stop the server before dropping the tables it queries.
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	return tableNameExecSQL, tableNameTemplateParam
}

func TestSnowflakeMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	_, _ = setupSnowflakeMCPServer(t, ctx)

	expectedTools := tests.GetBaseMCPExpectedTools()
	expectedTools = append(expectedTools, tests.GetExecuteSQLMCPExpectedTools()...)
	expectedTools = append(expectedTools, tests.GetTemplateParamMCPExpectedTools()...)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestSnowflakeMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	tableNameExecSQL, tableNameTemplateParam := setupSnowflakeMCPServer(t, ctx)

	select1Want, failInvocationWant, createTableStatement, mcpSelect1Want := getSnowflakeWants(tableNameExecSQL)

	// Snowflake returns upper-case column names and numeric columns as strings,
	// so the row expectations from the legacy test are carried over unchanged.
	tests.RunToolInvokeTest(t, select1Want,
		tests.DisableArrayTest(),
		tests.DisableSelect1AuthTest(),
		tests.WithMyToolId3NameAliceWant(`[{"ID":"1","NAME":"Alice"},{"ID":"3","NAME":"Sid"}]`),
		tests.WithMyToolById4Want(`[{"ID":"4","NAME":null}]`),
		tests.WithMCP(),
	)
	t.Run("Invoke my-auth-tool with auth token", func(t *testing.T) {
		idToken, err := tests.GetGoogleIdToken(t)
		if err != nil {
			t.Fatalf("error getting Google ID token: %s", err)
		}
		statusCode, mcpResp, err := tests.InvokeMCPTool(t, "my-auth-tool", map[string]any{}, map[string]string{"my-google-auth_token": idToken})
		if err != nil || statusCode != http.StatusOK || mcpResp.Error != nil || mcpResp.Result.IsError {
			t.Fatalf("my-auth-tool failed: status=%d err=%v resp=%+v", statusCode, err, mcpResp)
		}
		if len(mcpResp.Result.Content) != 1 || mcpResp.Result.Content[0].Text != `{"NAME":"Alice"}` {
			gotBytes, _ := json.Marshal(mcpResp.Result.Content)
			t.Fatalf("unexpected my-auth-tool result: %s", string(gotBytes))
		}
	})
	t.Run("Invoke my-auth-tool with invalid auth token", func(t *testing.T) {
		statusCode, mcpResp, err := tests.InvokeMCPTool(t, "my-auth-tool", map[string]any{}, map[string]string{"my-google-auth_token": "INVALID_TOKEN"})
		if err != nil {
			t.Fatalf("native error executing my-auth-tool: %s", err)
		}
		if statusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", statusCode)
		}
		tests.AssertMCPError(t, mcpResp, "missing or invalid authentication header")
	})
	tests.RunMCPToolCallMethod(t, failInvocationWant, mcpSelect1Want,
		tests.WithMcpMyToolId3NameAliceWant(`{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"ID\":\"1\",\"NAME\":\"Alice\"}"},{"type":"text","text":"{\"ID\":\"3\",\"NAME\":\"Sid\"}"}]}}`),
		tests.WithMcpMySecureToolWant(`[{"ID":"1","NAME":"Alice"},{"ID":"3","NAME":"Sid"}]`),
	)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want,
		tests.WithExecuteTableName(tableNameExecSQL),
		tests.WithExecuteCreateWant(fmt.Sprintf(`[{"status":"Table %s successfully created."}]`, strings.ToUpper(tableNameExecSQL))),
		tests.WithExecuteDropWant(fmt.Sprintf(`[{"status":"%s successfully dropped."}]`, strings.ToUpper(tableNameExecSQL))),
		tests.WithMCPSql(),
	)

	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam, tests.WithMCPTemplate())
}
