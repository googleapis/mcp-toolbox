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

package cockroachdb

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

	"github.com/google/uuid"
	cockroachdbsource "github.com/googleapis/mcp-toolbox/internal/sources/cockroachdb"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tccockroachdb "github.com/testcontainers/testcontainers-go/modules/cockroachdb"
)

func TestCockroachDBQueryLimits(t *testing.T) {
	source := &cockroachdbsource.Source{Config: cockroachdbsource.Config{MaxRowLimit: 100}}
	tests := []struct {
		name string
		sql  string
		want string
	}{
		{"existing limit", "SELECT *\nFROM users\nLIMIT 50", "SELECT *\nFROM users\nLIMIT 50"},
		{"limit in line comment", "SELECT * FROM users -- LIMIT is not here", "SELECT * FROM users -- LIMIT is not here\nLIMIT 100"},
		{"limit in nested block comment", "SELECT * FROM users /* outer /* LIMIT */ comment */", "SELECT * FROM users /* outer /* LIMIT */ comment */ LIMIT 100"},
		{"limit in quoted text", `SELECT 'LIMIT', "LIMIT", $$LIMIT$$ FROM users`, `SELECT 'LIMIT', "LIMIT", $$LIMIT$$ FROM users LIMIT 100`},
		{"multiline semicolon", "\n\tSELECT *\n\tFROM users\n\tORDER BY id;\n", "SELECT *\n\tFROM users\n\tORDER BY id LIMIT 100"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := source.ApplyQueryLimits(tt.sql)
			if err != nil {
				t.Fatalf("ApplyQueryLimits returned an error: %v", err)
			}
			if got != tt.want {
				t.Errorf("ApplyQueryLimits() = %q, want %q", got, tt.want)
			}
		})
	}
}

var (
	CockroachDBSourceType = "cockroachdb"
	CockroachDBToolType   = "cockroachdb-sql"
	CockroachDBDatabase   = "defaultdb"
)

func getCockroachDBVars(host, port string) map[string]any {
	return map[string]any{
		"type":           CockroachDBSourceType,
		"host":           host,
		"port":           port,
		"database":       CockroachDBDatabase,
		"user":           "root",
		"password":       "",
		"maxRetries":     5,
		"retryBaseDelay": "500ms",
		"queryParams": map[string]string{
			"sslmode": "disable",
		},
	}
}

func initCockroachDBConnectionPool(connString string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(context.Background(), connString)
	if err != nil {
		return nil, fmt.Errorf("unable to create connection pool: %w", err)
	}

	return pool, nil
}

func TestCockroachDB(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	tccockroachdbContainer, err := tccockroachdb.Run(ctx, "cockroachdb/cockroach:latest-v23.1",
		testcontainers.WithCmd("start-single-node", "--insecure"),
	)
	if err != nil {
		t.Fatalf("failed to start container: %s", err)
	}
	t.Cleanup(func() {
		if err := tccockroachdbContainer.Terminate(context.Background()); err != nil {
			t.Logf("failed to terminate testcontainer: %s", err)
		}
	})

	host, err := tccockroachdbContainer.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get host: %s", err)
	}

	port, err := tccockroachdbContainer.MappedPort(ctx, "26257/tcp")
	if err != nil {
		t.Fatalf("failed to get port: %s", err)
	}

	connString := fmt.Sprintf("postgres://root@%s:%s/defaultdb?sslmode=disable", host, port.Port())

	sourceConfig := getCockroachDBVars(host, port.Port())
	args := []string{"--enable-api"}

	pool, err := initCockroachDBConnectionPool(connString)
	if err != nil {
		t.Fatalf("unable to create cockroachdb connection pool: %s", err)
	}
	// Note: Don't defer pool.Close() here - the pool is only used for test setup/teardown.
	// Closing it explicitly can cause hangs if the server's pool is still active.
	// The pool will be cleaned up when the test exits.

	// Verify CockroachDB version
	var version string
	err = pool.QueryRow(ctx, "SELECT version()").Scan(&version)
	if err != nil {
		t.Fatalf("failed to query version: %s", err)
	}
	if !strings.Contains(version, "CockroachDB") {
		t.Fatalf("not connected to CockroachDB, got: %s", version)
	}
	t.Logf("✅ Connected to: %s", version)

	// Generate a unique ID
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")

	//Create table names using the UUID
	tableNameParam := "param_table_" + uniqueID
	tableNameAuth := "auth_table_" + uniqueID
	tableNameTemplateParam := "template_param_table_" + uniqueID

	// set up data for param tool (using CockroachDB explicit INT primary keys)
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := tests.GetCockroachDBParamToolInfo(tableNameParam)
	teardownTable1 := tests.SetupPostgresSQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
	defer teardownTable1(t)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := tests.GetCockroachDBAuthToolInfo(tableNameAuth)
	teardownTable2 := tests.SetupPostgresSQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	defer teardownTable2(t)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, CockroachDBToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)

	// Add execute-sql tool with write-enabled source (CockroachDB MCP security requires explicit opt-in)
	toolsFile = addCockroachDBExecuteSqlConfig(t, toolsFile, sourceConfig)

	// Add execute-sql tool on the default read-only source
	toolsFile["tools"].(map[string]any)["my-readonly-exec-sql-tool"] = map[string]any{
		"type":        "cockroachdb-execute-sql",
		"source":      "my-instance",
		"description": "Tool to execute sql on a read-only source",
	}

	// Add a cockroachdb-sql tool that returns UUID and BIT values
	toolsFile["tools"].(map[string]any)["my-value-format-tool"] = map[string]any{
		"type":        CockroachDBToolType,
		"source":      "my-instance",
		"description": "Tool that returns UUID and BIT values",
		"statement":   valueFormatStmt,
	}

	tmplSelectCombined, tmplSelectFilterCombined := tests.GetPostgresSQLTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, CockroachDBToolType, tmplSelectCombined, tmplSelectFilterCombined, "")
	toolsFile = configureReadOnlyCockroachDBTools(t, toolsFile)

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

	// Get configs for tests (use CockroachDB-specific expectations)
	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := tests.GetCockroachDBWants()

	// Run required integration test suites (per CONTRIBUTING.md)
	t.Run("ToolGetTest", func(t *testing.T) {
		tests.RunToolGetTest(t)
	})

	t.Run("ToolInvokeTest", func(t *testing.T) {
		tests.RunToolInvokeTest(t, select1Want)
	})

	t.Run("MCPToolCallMethod", func(t *testing.T) {
		tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	})

	t.Run("ExecuteSqlToolInvokeTest", func(t *testing.T) {
		tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want)
	})

	t.Run("ToolInvokeWithTemplateParameters", func(t *testing.T) {
		tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam)
	})

	t.Run("ReadOnlyModeRejectsWrites", func(t *testing.T) {
		runReadOnlyModeRejectsWritesTest(t, ctx, pool, tableNameParam)
	})

	t.Run("ReturnsUUIDAndBitValuesAsText", func(t *testing.T) {
		runValueFormatTest(t)
	})

	t.Logf("✅✅✅ All CockroachDB integration tests passed!")
}

// addCockroachDBExecuteSqlConfig adds execute-sql tool with write-enabled source
// CockroachDB has MCP security enabled by default, so execute-sql needs a separate source with enableWriteMode
func addCockroachDBExecuteSqlConfig(t *testing.T, config map[string]any, baseSourceConfig map[string]any) map[string]any {
	// Add write-enabled source for execute-sql tool
	sources, ok := config["sources"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get sources from config")
	}

	// Create a copy of the base source config with write mode enabled
	writeEnabledSource := make(map[string]any)
	for k, v := range baseSourceConfig {
		writeEnabledSource[k] = v
	}
	writeEnabledSource["enableWriteMode"] = true
	writeEnabledSource["readOnlyMode"] = false

	sources["my-write-instance"] = writeEnabledSource

	// Add tools using the write-enabled source
	tools, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}

	tools["my-exec-sql-tool"] = map[string]any{
		"type":        "cockroachdb-execute-sql",
		"source":      "my-write-instance",
		"description": "Tool to execute sql",
	}
	tools["my-auth-exec-sql-tool"] = map[string]any{
		"type":        "cockroachdb-execute-sql",
		"source":      "my-write-instance",
		"description": "Tool to execute sql",
		"authRequired": []string{
			"my-google-auth",
		},
	}

	return config
}

// configureReadOnlyCockroachDBTools aligns CockroachDB test tools with
// read-only default sources: write template tools target my-write-instance, and
// read-only cockroachdb-sql tools on my-instance declare readOnlyHint: true so
// tools.ShouldSuppress keeps them registered.
func configureReadOnlyCockroachDBTools(t *testing.T, config map[string]any) map[string]any {
	t.Helper()
	toolsMap, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}

	writeTemplateTools := map[string]bool{
		"create-table-templateParams-tool": true,
		"insert-table-templateParams-tool": true,
		"drop-table-templateParams-tool":   true,
	}

	for name, rawTool := range toolsMap {
		toolCfg, ok := rawTool.(map[string]any)
		if !ok {
			continue
		}
		if toolCfg["type"] != CockroachDBToolType {
			continue
		}
		if writeTemplateTools[name] {
			toolCfg["source"] = "my-write-instance"
			continue
		}
		if toolCfg["source"] == "my-instance" {
			ann, ok := toolCfg["annotations"].(map[string]any)
			if !ok {
				ann = make(map[string]any)
				toolCfg["annotations"] = ann
			}
			ann["readOnlyHint"] = true
		}
	}
	return config
}

// runReadOnlyModeRejectsWritesTest sends writes that the keyword check does not
// classify through an execute-sql tool on a read-only source, and checks that
// CockroachDB rejected them while reads, including follower reads, still work.
func runReadOnlyModeRejectsWritesTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tableName string) {
	invoke := func(sql string) (int, string) {
		reqBytes, err := json.Marshal(map[string]any{"sql": sql})
		if err != nil {
			t.Fatalf("unable to marshal request: %s", err)
		}
		resp, body := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/my-readonly-exec-sql-tool/invoke", bytes.NewBuffer(reqBytes), nil)
		return resp.StatusCode, string(body)
	}
	countRows := func() int {
		var n int
		if err := pool.QueryRow(ctx, fmt.Sprintf("SELECT count(*) FROM %s", tableName)).Scan(&n); err != nil {
			t.Fatalf("unable to count rows in %s: %s", tableName, err)
		}
		return n
	}

	want := countRows()
	for _, sql := range []string{
		// Turning the session setting off must not carry over to later queries.
		"SET default_transaction_read_only = off",
		fmt.Sprintf("WITH deleted AS (DELETE FROM %s WHERE true RETURNING *) SELECT * FROM deleted", tableName),
		fmt.Sprintf("UPSERT INTO %s (id, name) VALUES (999, 'upserted')", tableName),
		fmt.Sprintf("/*\n*/ DELETE FROM %s WHERE true", tableName),
		fmt.Sprintf("SELECT 1; DROP TABLE %s", tableName),
	} {
		status, body := invoke(sql)
		t.Logf("%q: %d %s", sql, status, body)
		if got := countRows(); got != want {
			t.Fatalf("after %q, %s has %d rows, want %d", sql, tableName, got, want)
		}
	}

	followerRead := fmt.Sprintf("SELECT count(*) AS n FROM %s AS OF SYSTEM TIME '-1us'", tableName)
	if status, body := invoke(followerRead); status != http.StatusOK || strings.Contains(body, "error") {
		t.Fatalf("%q failed: %d %s", followerRead, status, body)
	}
}

const valueFormatStmt = "SELECT 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'::UUID AS id, ARRAY['a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'::UUID, NULL] AS ids, B'1010'::BIT(4) AS b, '101'::VARBIT AS vb"

const valueFormatWant = `[{"id":"a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11","ids":["a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",null],"b":"1010","vb":"101"}]`

// runValueFormatTest checks that cockroachdb-sql and cockroachdb-execute-sql
// return UUID and BIT values as text, not as a byte array or a pgtype.Bits
// struct.
func runValueFormatTest(t *testing.T) {
	execBody, err := json.Marshal(map[string]any{"sql": valueFormatStmt})
	if err != nil {
		t.Fatalf("unable to marshal request: %s", err)
	}
	for _, tc := range []struct {
		name string
		api  string
		body []byte
	}{
		{name: "cockroachdb-sql", api: "http://127.0.0.1:5000/api/tool/my-value-format-tool/invoke", body: []byte(`{}`)},
		{name: "cockroachdb-execute-sql", api: "http://127.0.0.1:5000/api/tool/my-readonly-exec-sql-tool/invoke", body: execBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, respBody := tests.RunRequest(t, http.MethodPost, tc.api, bytes.NewBuffer(tc.body), nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(respBody))
			}
			var body map[string]any
			if err := json.Unmarshal(respBody, &body); err != nil {
				t.Fatalf("error parsing response body: %s", err)
			}
			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body: %s", string(respBody))
			}
			if !strings.Contains(got, valueFormatWant) {
				t.Fatalf("unexpected result: got %s, want %s", got, valueFormatWant)
			}
		})
	}
}
