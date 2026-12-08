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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/jmoiron/sqlx"
	_ "github.com/snowflakedb/gosnowflake/v2"
)

var (
	SnowflakeSourceType = "snowflake"
	SnowflakeToolType   = "snowflake-sql"
	SnowflakeAccount    = os.Getenv("SNOWFLAKE_ACCOUNT")
	SnowflakeUser       = os.Getenv("SNOWFLAKE_USER")
	SnowflakePassword   = os.Getenv("SNOWFLAKE_PASSWORD")
	SnowflakeDatabase   = os.Getenv("SNOWFLAKE_DATABASE")
	SnowflakeSchema     = os.Getenv("SNOWFLAKE_SCHEMA")
	SnowflakeWarehouse  = os.Getenv("SNOWFLAKE_WAREHOUSE")
	SnowflakeRole       = os.Getenv("SNOWFLAKE_ROLE")
)

func getSnowflakeVars(t *testing.T) map[string]any {
	switch "" {
	case SnowflakeAccount:
		t.Fatal("'SNOWFLAKE_ACCOUNT' not set")
	case SnowflakeUser:
		t.Fatal("'SNOWFLAKE_USER' not set")
	case SnowflakePassword:
		t.Fatal("'SNOWFLAKE_PASSWORD' not set")
	case SnowflakeDatabase:
		t.Fatal("'SNOWFLAKE_DATABASE' not set")
	case SnowflakeSchema:
		t.Fatal("'SNOWFLAKE_SCHEMA' not set")
	}

	// Set defaults for optional parameters
	if SnowflakeWarehouse == "" {
		SnowflakeWarehouse = "COMPUTE_WH"
	}

	return map[string]any{
		"type":      SnowflakeSourceType,
		"account":   SnowflakeAccount,
		"user":      SnowflakeUser,
		"password":  SnowflakePassword,
		"database":  SnowflakeDatabase,
		"schema":    SnowflakeSchema,
		"warehouse": SnowflakeWarehouse,
		"role":      SnowflakeRole,
	}
}

// Copied over from snowflake.go
func initSnowflakeConnectionPool(ctx context.Context, account, user, password, database, schema, warehouse, role string) (*sqlx.DB, error) {
	// Set defaults for optional parameters
	if warehouse == "" {
		warehouse = "COMPUTE_WH"
	}

	dsnParams := fmt.Sprintf("warehouse=%s", warehouse)
	if role != "" {
		dsnParams += fmt.Sprintf("&role=%s", role)
	}

	// Snowflake DSN format: user:password@account/database/schema?warehouse=warehouse[&role=role]
	dsn := fmt.Sprintf("%s:%s@%s/%s/%s?%s", user, password, account, database, schema, dsnParams)
	db, err := sqlx.ConnectContext(ctx, "snowflake", dsn)
	if err != nil {
		return nil, fmt.Errorf("unable to create connection: %w", err)
	}

	return db, nil
}

func TestSnowflake(t *testing.T) {
	sourceConfig := getSnowflakeVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	args := []string{"--enable-api"}

	db, err := initSnowflakeConnectionPool(ctx, SnowflakeAccount, SnowflakeUser, SnowflakePassword, SnowflakeDatabase, SnowflakeSchema, SnowflakeWarehouse, SnowflakeRole)
	if err != nil {
		t.Fatalf("unable to create snowflake connection pool: %s", err)
	}
	t.Cleanup(func() { db.Close() })

	// create table name with UUID
	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getSnowflakeParamToolInfo(tableNameParam)
	setupSnowflakeTable(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getSnowflakeAuthToolInfo(tableNameAuth)
	setupSnowflakeTable(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	t.Logf("Test table setup complete.")

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, SnowflakeToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addSnowflakeExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getSnowflakeTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, SnowflakeToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(func() {
		cmd.Close()
		cleanup()
	})

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	tests.RunToolGetTest(t)

	select1Want, failInvocationWant, mcpSelect1Want := getSnowflakeWants()

	// Run tests
	tests.RunToolInvokeTest(t, select1Want,
		tests.DisableArrayTest(),
		tests.WithMyToolId3NameAliceWant(`[{"ID":"1","NAME":"Alice"},{"ID":"3","NAME":"Sid"}]`),
		tests.WithMyToolById4Want(`[{"ID":"4","NAME":null}]`),
	)
	tests.RunMCPToolCallMethod(t, failInvocationWant, mcpSelect1Want,
		tests.WithMcpMyToolId3NameAliceWant(`{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"ID\":\"1\",\"NAME\":\"Alice\"}"},{"type":"text","text":"{\"ID\":\"3\",\"NAME\":\"Sid\"}"}]}}`),
		tests.WithMcpMySecureToolWant(`[{"ID":"1","NAME":"Alice"},{"ID":"3","NAME":"Sid"}]`),
	)

	tableNameExecute := "execute_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameExecuteUpper := strings.ToUpper(tableNameExecute)

	// Run execute sql test locally with a UUID table to prevent CI concurrency conflicts
	runSnowflakeExecuteSqlToolInvokeTest(t, tableNameExecute, tableNameExecuteUpper, select1Want, false)

	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam)
}

func runSnowflakeExecuteSqlToolInvokeTest(t *testing.T, tableNameExecute, tableNameExecuteUpper, select1Want string, isMCP bool) {
	t.Cleanup(func() {
		dropSQL := "DROP TABLE IF EXISTS " + tableNameExecute
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if isMCP {
			mcpReq := map[string]any{
				"jsonrpc": "2.0",
				"id":      "cleanup-drop-table",
				"method":  "tools/call",
				"params": map[string]any{
					"name":      "my-exec-sql-tool",
					"arguments": map[string]any{
						"sql": dropSQL,
					},
				},
			}
			mcpReqBytes, _ := json.Marshal(mcpReq)
			req, err := http.NewRequestWithContext(cleanupCtx, http.MethodPost, "http://127.0.0.1:5000/mcp", bytes.NewBuffer(mcpReqBytes))
			if err != nil {
				t.Errorf("failed to create cleanup request: %v", err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("MCP-Protocol-Version", "2025-11-25")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Errorf("failed to execute cleanup request: %v", err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("cleanup request returned non-200 status: %d", resp.StatusCode)
			}
		} else {
			reqBytes, _ := json.Marshal(map[string]any{"sql": dropSQL})
			req, err := http.NewRequestWithContext(cleanupCtx, http.MethodPost, "http://127.0.0.1:5000/api/tool/my-exec-sql-tool/invoke", bytes.NewBuffer(reqBytes))
			if err != nil {
				t.Errorf("failed to create cleanup request: %v", err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Errorf("failed to execute cleanup request: %v", err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("cleanup request returned non-200 status: %d", resp.StatusCode)
			}
		}
	})

	createTableStatementExecute := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (id INTEGER AUTOINCREMENT PRIMARY KEY, name STRING)`, tableNameExecute)

	invokeTcs := []struct {
		name     string
		toolName string
		args     map[string]any
		want     string
	}{
		{
			name:     "invoke my-exec-sql-tool select 1",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "SELECT 1"},
			want:     select1Want,
		},
		{
			name:     "invoke my-exec-sql-tool create table",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": createTableStatementExecute},
			want:     fmt.Sprintf(`[{"status":"Table %s successfully created."}]`, tableNameExecuteUpper),
		},
		{
			name:     "invoke my-exec-sql-tool select table",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "SELECT * FROM " + tableNameExecute},
			want:     "[]",
		},
		{
			name:     "invoke my-exec-sql-tool drop table",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "DROP TABLE " + tableNameExecute},
			want:     fmt.Sprintf(`[{"status":"%s successfully dropped."}]`, tableNameExecuteUpper),
		},
	}

	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			if isMCP {
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.args, nil)
				if err != nil || statusCode != http.StatusOK {
					t.Fatalf("response status code is not 200, got %d: %v", statusCode, err)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
				}

				gotObj := tests.GetMCPResultText(t, mcpResp)
				if len(gotObj) == 0 {
					gotObj = []any{}
				}
				gotBytes, _ := json.Marshal(gotObj)
				got := string(gotBytes)
				if got != tc.want {
					var gotJSON, wantJSON any
					errGot := json.Unmarshal([]byte(got), &gotJSON)
					errWant := json.Unmarshal([]byte(tc.want), &wantJSON)

					if errGot == nil && errWant == nil {
						if diff := cmp.Diff(wantJSON, gotJSON); diff != "" {
							t.Fatalf("unexpected JSON value mismatch (-want +got):\n%s\nRaw got: %s\nRaw want: %s", diff, got, tc.want)
						}
					} else {
						t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
					}
				}
			} else {
				api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
				reqBytes, _ := json.Marshal(tc.args)
				resp, respBody := tests.RunRequest(t, http.MethodPost, api, bytes.NewBuffer(reqBytes), nil)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(respBody))
				}
				var body map[string]interface{}
				if err := json.Unmarshal(respBody, &body); err != nil {
					t.Fatalf("error parsing response body: %v, body: %s", err, string(respBody))
				}
				got, ok := body["result"].(string)
				if !ok {
					t.Fatalf("unable to find result in response body: %s", string(respBody))
				}

				if got != tc.want {
					var gotJSON, wantJSON any
					errGot := json.Unmarshal([]byte(got), &gotJSON)
					errWant := json.Unmarshal([]byte(tc.want), &wantJSON)

					if errGot == nil && errWant == nil {
						if diff := cmp.Diff(wantJSON, gotJSON); diff != "" {
							t.Fatalf("unexpected JSON value mismatch (-want +got):\n%s\nRaw got: %s\nRaw want: %s", diff, got, tc.want)
						}
					} else {
						t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
					}
				}
			}
		})
	}
}

// addSnowflakeExecuteSqlConfig gets the tools config for `snowflake-execute-sql`
func addSnowflakeExecuteSqlConfig(t *testing.T, config map[string]any) map[string]any {

	tools, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}

	tools["my-exec-sql-tool"] = map[string]any{
		"type":        "snowflake-execute-sql",
		"source":      "my-instance",
		"description": "Tool to execute sql",
	}

	tools["my-auth-exec-sql-tool"] = map[string]any{
		"type":        "snowflake-execute-sql",
		"source":      "my-instance",
		"description": "Tool to execute sql",
		"authRequired": []string{
			"my-google-auth",
		},
	}
	config["tools"] = tools
	return config
}

// getSnowflakeParamToolInfo returns statements and param for my-param-tool snowflake-sql type
func getSnowflakeParamToolInfo(tableName string) (string, string, string, string, string, string, []any) {
	createStatement := fmt.Sprintf("CREATE TABLE %s (id INTEGER AUTOINCREMENT PRIMARY KEY, name STRING);", tableName)
	insertStatement := fmt.Sprintf("INSERT INTO %s (name) VALUES (?), (?), (?), (?);", tableName)
	toolStatement := fmt.Sprintf("SELECT * FROM %s WHERE id = ? OR name = ?;", tableName)
	idParamStatement := fmt.Sprintf("SELECT * FROM %s WHERE id = ?;", tableName)
	nameParamStatement := fmt.Sprintf("SELECT * FROM %s WHERE name = ?;", tableName)
	arrayToolStatement := fmt.Sprintf("SELECT * FROM %s WHERE id = ANY(?) AND name = ANY(?);", tableName)
	params := []any{"Alice", "Jane", "Sid", nil}
	return createStatement, insertStatement, toolStatement, idParamStatement, nameParamStatement, arrayToolStatement, params
}

// getSnowflakeAuthToolInfo returns statements and param of my-auth-tool for snowflake-sql type
func getSnowflakeAuthToolInfo(tableName string) (string, string, string, []any) {
	createStatement := fmt.Sprintf("CREATE TABLE %s (id INTEGER AUTOINCREMENT PRIMARY KEY, name STRING, email STRING);", tableName)
	insertStatement := fmt.Sprintf("INSERT INTO %s (name, email) VALUES (?, ?), (?, ?)", tableName)
	toolStatement := fmt.Sprintf("SELECT name FROM %s WHERE email = ?;", tableName)
	params := []any{"Alice", tests.ServiceAccountEmail, "Jane", "janedoe@gmail.com"}
	return createStatement, insertStatement, toolStatement, params
}

// getSnowflakeTmplToolStatement returns statements and param for template parameter test cases for snowflake-sql type
func getSnowflakeTmplToolStatement() (string, string) {
	tmplSelectCombined := "SELECT * FROM {{.tableName}} WHERE id = ?"
	tmplSelectFilterCombined := "SELECT * FROM {{.tableName}} WHERE {{.columnFilter}} = ?"
	return tmplSelectCombined, tmplSelectFilterCombined
}

// getSnowflakeWants return the expected wants for snowflake
func getSnowflakeWants() (string, string, string) {
	select1Want := `[{"1":"1"}]`
	failInvocationWant := `unexpected 'SELEC'`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"1\":\"1\"}"}]}}`
	return select1Want, failInvocationWant, mcpSelect1Want
}

// setupSnowflakeTable creates and inserts data into a table of tool
// compatible with snowflake-sql tool
func setupSnowflakeTable(t *testing.T, ctx context.Context, db *sqlx.DB, createStatement, insertStatement, tableName string, params []any) {
	err := db.PingContext(ctx)
	if err != nil {
		t.Fatalf("unable to connect to test database: %s", err)
	}

	// Create table
	_, err = db.ExecContext(ctx, createStatement)
	if err != nil {
		t.Fatalf("unable to create test table %s: %s", tableName, err)
	}

	t.Cleanup(func() {
		// tear down test
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := db.ExecContext(cleanupCtx, fmt.Sprintf("DROP TABLE IF EXISTS %s;", tableName)); err != nil {
			t.Errorf("Teardown failed: %s", err)
		}
	})

	// Insert test data
	_, err = db.ExecContext(ctx, insertStatement, params...)
	if err != nil {
		t.Fatalf("unable to insert test data: %s", err)
	}
}
