// Copyright © 2025, Oracle and/or its affiliates.

package oracle

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"
)

var (
	OracleSourceType = "oracle"
	OracleToolType   = "oracle-sql"
	OracleHost       = os.Getenv("ORACLE_HOST")
	OracleUser       = os.Getenv("ORACLE_USERNAME")
	OraclePass       = os.Getenv("ORACLE_PASSWORD")
	OracleServerName = os.Getenv("ORACLE_SERVER_NAME")
	OracleConnStr    = fmt.Sprintf(
		"%s:%s/%s", OracleHost, "1521", OracleServerName)
)

const (
	oracleImage             = "gvenzl/oracle-free:23.26.3-slim-faststart"
	oracleContainerUser     = "toolbox_user"
	oracleContainerDatabase = "FREEPDB1"
)

func setupOracleContainer(ctx context.Context, t *testing.T) (host, port, user, pass, serverName string) {
	t.Helper()

	user = oracleContainerUser
	pass = strings.ReplaceAll(uuid.New().String(), "-", "")
	serverName = oracleContainerDatabase
	req := testcontainers.ContainerRequest{
		Image:        oracleImage,
		ExposedPorts: []string{"1521/tcp"},
		Env: map[string]string{
			"ORACLE_PASSWORD":   strings.ReplaceAll(uuid.New().String(), "-", ""),
			"APP_USER":          user,
			"APP_USER_PASSWORD": pass,
		},
		WaitingFor: wait.ForAll(
			wait.ForListeningPort("1521/tcp").WithStartupTimeout(5*time.Minute),
			wait.ForLog("DATABASE IS READY TO USE!").WithStartupTimeout(5*time.Minute),
		).WithDeadline(5 * time.Minute),
	}

	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
		Logger:           log.TestLogger(t),
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("failed to start Oracle container: %s", err)
	}

	host, err = c.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get Oracle container host: %s", err)
	}
	mappedPort, err := c.MappedPort(ctx, "1521/tcp")
	if err != nil {
		t.Fatalf("failed to get Oracle container mapped port: %s", err)
	}
	return host, mappedPort.Port(), user, pass, serverName
}

func useOracle(ctx context.Context, t *testing.T) {
	t.Helper()
	if OracleHost != "" {
		return
	}
	t.Logf("ORACLE_HOST not set; starting ephemeral %s container", oracleImage)
	host, port, user, pass, serverName := setupOracleContainer(ctx, t)
	origHost, origUser, origPass, origServerName, origConnStr := OracleHost, OracleUser, OraclePass, OracleServerName, OracleConnStr
	t.Cleanup(func() {
		OracleHost, OracleUser, OraclePass, OracleServerName, OracleConnStr = origHost, origUser, origPass, origServerName, origConnStr
	})
	OracleHost, OracleUser, OraclePass, OracleServerName = host, user, pass, serverName
	OracleConnStr = fmt.Sprintf("%s:%s/%s", host, port, serverName)
}

func getOracleVars(t *testing.T) map[string]any {
	switch "" {
	case OracleHost:
		t.Fatal("'ORACLE_HOST not set")
	case OracleUser:
		t.Fatal("'ORACLE_USERNAME' not set")
	case OraclePass:
		t.Fatal("'ORACLE_PASSWORD' not set")
	case OracleServerName:
		t.Fatal("'ORACLE_SERVER_NAME' not set")
	}

	return map[string]any{
		"type":             OracleSourceType,
		"connectionString": OracleConnStr,
		"useOCI":           true,
		"user":             OracleUser,
		"password":         OraclePass,
	}
}

// Copied over from oracle.go
func initOracleConnection(ctx context.Context, user, pass, connStr string) (*sql.DB, error) {
	// Build the full Oracle connection string for godror driver
	fullConnStr := fmt.Sprintf(`user="%s" password="%s" connectString="%s"`,
		user, pass, connStr)

	db, err := sql.Open("godror", fullConnStr)
	if err != nil {
		return nil, fmt.Errorf("unable to open Oracle connection: %w", err)
	}

	err = db.PingContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to ping Oracle connection: %w", err)
	}

	return db, nil
}

func TestOracleSimpleToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	useOracle(ctx, t)
	sourceConfig := getOracleVars(t)

	args := []string{"--enable-api"}

	db, err := initOracleConnection(ctx, OracleUser, OraclePass, OracleConnStr)
	if err != nil {
		t.Fatalf("unable to create Oracle connection pool: %s", err)
	}
	defer db.Close()

	// create table name with UUID
	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getOracleParamToolInfo(tableNameParam)
	teardownTable1 := setupOracleTable(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
	defer teardownTable1(t)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := getOracleAuthToolInfo(tableNameAuth)
	teardownTable2 := setupOracleTable(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	defer teardownTable2(t)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, OracleToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddExecuteSqlConfig(t, toolsFile, "oracle-execute-sql")
	tmplSelectCombined, tmplSelectFilterCombined := tests.GetMySQLTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, OracleToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	// Configure a DML tool to verify the 'readonly: false' logic.
	updateStmt := fmt.Sprintf(`UPDATE %s SET "name" = :1 WHERE "id" = :2`, tableNameParam)

	toolsMap, ok := toolsFile["tools"].(map[string]any)
	if !ok {
		t.Fatal("Configuration error: 'tools' key is missing or is not a map")
	}

	// Execute-SQL and template-parameter DDL/DML test helpers execute CREATE, INSERT, and DROP.
	for _, writeToolName := range []string{
		"my-exec-sql-tool",
		"create-table-templateParams-tool",
		"insert-table-templateParams-tool",
		"drop-table-templateParams-tool",
	} {
		if toolCfg, ok := toolsMap[writeToolName].(map[string]any); ok {
			toolCfg["readOnly"] = false
		}
	}

	toolsMap["my-readonly-exec-sql-tool"] = map[string]any{
		"type":        "oracle-execute-sql",
		"source":      "my-instance",
		"description": "Execute read-only SQL.",
	}

	toolsMap["my-update-tool"] = map[string]any{
		"type":        "oracle-sql",
		"source":      "my-instance",
		"statement":   updateStmt,
		"readOnly":    false,
		"description": "Update user name by ID.",
		"parameters": []map[string]any{
			{
				"name":        "name",
				"type":        "string",
				"description": "The new name for the user.",
			},
			{
				"name":        "id",
				"type":        "integer",
				"description": "The user ID to update.",
			},
		},
	}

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
	select1Want := "[{\"1\":1}]"
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing request: read-only mode violation: only SELECT or WITH queries are allowed in read-only mode"}],"isError":true}}`
	createTableStatement := `"CREATE TABLE t (id NUMBER GENERATED AS IDENTITY PRIMARY KEY, name VARCHAR2(255))"`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"1\":1}"}]}}`

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want,
		tests.DisableOptionalNullParamTest(),
		tests.WithMyToolById4Want("[{\"id\":4,\"name\":\"\"}]"),
		tests.DisableArrayTest(),
	)
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	ddlSuccessWant := `{"rows_affected":0,"status":"success"}`
	insertSuccessWant := `{"rows_affected":1,"status":"success"}`
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want,
		tests.WithExecuteCreateWant(ddlSuccessWant),
		tests.WithExecuteDropWant(ddlSuccessWant),
	)
	// Columns must come back in SELECT order, not sorted by name.
	tests.RunToolInvokeParametersTest(t, "my-exec-sql-tool", []byte(`{"sql": "SELECT 2 AS \"b\", 1 AS \"a\" FROM DUAL"}`), `[{"b":2,"a":1}]`)
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.WithDdlWant(ddlSuccessWant),
		tests.WithInsert1Want(insertSuccessWant),
	)

	// Invoke the 'my-update-tool' and verify the result.
	testDmlQueries(t, "my-update-tool",
		`{"name": "UpdatedAlice", "id": 1}`,
		`\"rows_affected\":1`)

	// Verify read-only execute-sql allows complex SELECTs while blocking DML, DDL, PL/SQL, and FOR UPDATE.
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		`{"sql": "-- line comment\n/* block */ WITH cte AS (SELECT 'DROP TABLE x' AS \"s\", n'DELETE' AS ns, q'[UPDATE x]' AS qs, nq'{ALTER x}' AS nqs FROM DUAL) SELECT cte.\"s\", cte.ns, cte.qs, cte.nqs FROM cte"}`,
		`DROP TABLE x`)
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		fmt.Sprintf(`{"sql": "DELETE FROM %s"}`, tableNameParam),
		`read-only mode violation`)
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		fmt.Sprintf(`{"sql": "DROP TABLE %s"}`, tableNameParam),
		`read-only mode violation`)
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		fmt.Sprintf(`{"sql": "SELECT 1 FROM DUAL; DROP TABLE %s"}`, tableNameParam),
		`read-only mode violation`)
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		`{"sql": "WITH FUNCTION f RETURN NUMBER IS BEGIN RETURN 1; END; SELECT f() FROM DUAL"}`,
		`read-only mode violation`)
	testDmlQueries(t, "my-readonly-exec-sql-tool",
		fmt.Sprintf(`{"sql": "SELECT * FROM %s FOR UPDATE"}`, tableNameParam),
		`read-only mode violation`)

	var remainingRows int
	if err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", tableNameParam)).Scan(&remainingRows); err != nil {
		t.Fatalf("expected %s to remain intact after blocked read-only writes, query failed: %v", tableNameParam, err)
	}
	if remainingRows != 4 {
		t.Fatalf("expected 4 rows in %s after blocked read-only writes, got %d", tableNameParam, remainingRows)
	}
}

func setupOracleTable(t *testing.T, ctx context.Context, pool *sql.DB, createStatement, insertStatement, tableName string, params []any) func(*testing.T) {
	err := pool.PingContext(ctx)
	if err != nil {
		t.Fatalf("unable to connect to test database: %s", err)
	}

	// Create table
	_, err = pool.ExecContext(ctx, createStatement)
	if err != nil {
		t.Fatalf("unable to create test table %s: %s", tableName, err)
	}

	// Insert test data
	_, err = pool.ExecContext(ctx, insertStatement, params...)
	if err != nil {
		dropCtx, dropCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer dropCancel()
		if _, dropErr := pool.ExecContext(dropCtx, fmt.Sprintf("DROP TABLE %s", tableName)); dropErr != nil {
			t.Errorf("unable to drop test table %s: %s", tableName, dropErr)
		}
		t.Fatalf("unable to insert test data: %s", err)
	}

	return func(t *testing.T) {
		// tear down test
		dropCtx, dropCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer dropCancel()
		_, err = pool.ExecContext(dropCtx, fmt.Sprintf("DROP TABLE %s", tableName))
		if err != nil {
			t.Errorf("Teardown failed: %s", err)
		}
	}
}

func getOracleParamToolInfo(tableName string) (string, string, string, string, string, string, []any) {
	// Use GENERATED AS IDENTITY for auto-incrementing primary keys.
	// VARCHAR2 is the standard string type in Oracle.
	createStatement := fmt.Sprintf(`CREATE TABLE %s ("id" NUMBER GENERATED AS IDENTITY PRIMARY KEY, "name" VARCHAR2(255))`, tableName)

	// MODIFIED: Use a PL/SQL block for multiple inserts
	insertStatement := fmt.Sprintf(`
		BEGIN
			INSERT INTO %s ("name") VALUES (:1);
			INSERT INTO %s ("name") VALUES (:2);
			INSERT INTO %s ("name") VALUES (:3);
			INSERT INTO %s ("name") VALUES (:4);
		END;`, tableName, tableName, tableName, tableName)

	toolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE "id" = :1 OR "name" = :2`, tableName)
	idParamStatement := fmt.Sprintf(`SELECT * FROM %s WHERE "id" = :1`, tableName)
	nameParamStatement := fmt.Sprintf(`SELECT * FROM %s WHERE "name" = :1`, tableName)

	// Oracle's equivalent for array parameters is using the 'MEMBER OF' operator
	// with a collection type defined in the database schema.
	arrayToolStatement := fmt.Sprintf(`SELECT * FROM %s WHERE "id" MEMBER OF :1 AND "name" MEMBER OF :2`, tableName)

	params := []any{"Alice", "Jane", "Sid", nil}

	return createStatement, insertStatement, toolStatement, idParamStatement, nameParamStatement, arrayToolStatement, params
}

// getOracleAuthToolInfo returns statements and params for my-auth-tool for Oracle SQL
func getOracleAuthToolInfo(tableName string) (string, string, string, []any) {
	createStatement := fmt.Sprintf(`CREATE TABLE %s ("id" NUMBER GENERATED AS IDENTITY PRIMARY KEY, "name" VARCHAR2(255), "email" VARCHAR2(255))`, tableName)

	// MODIFIED: Use a PL/SQL block for multiple inserts
	insertStatement := fmt.Sprintf(`
		BEGIN
			INSERT INTO %s ("name", "email") VALUES (:1, :2);
			INSERT INTO %s ("name", "email") VALUES (:3, :4);
		END;`, tableName, tableName)

	toolStatement := fmt.Sprintf(`SELECT "name" FROM %s WHERE "email" = :1`, tableName)

	params := []any{"Alice", tests.ServiceAccountEmail, "Jane", "janedoe@gmail.com"}

	return createStatement, insertStatement, toolStatement, params
}

// testDmlQueries sends a JSON-RPC request to the running test server
// and asserts that the response body contains the expected substring.
func testDmlQueries(t *testing.T, toolName, paramsJSON, wantResponseSubStr string) {
	t.Helper()

	// The test server typically runs on port 8080
	url := "http://localhost:5000/mcp"

	// Construct the JSON-RPC request body
	reqBody := fmt.Sprintf(`{
		"jsonrpc": "2.0", 
		"method": "tools/call", 
		"params": {
			"name": "%s", 
			"arguments": %s
		}, 
		"id": 1
	}`, toolName, paramsJSON)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer([]byte(reqBody)))
	if err != nil {
		t.Fatalf("Failed to create HTTP request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Failed to send request to %s: %v", url, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Failed to read response body: %v", err)
	}

	// Verify that the response contains the expected success message (e.g., "rows_affected")
	if !strings.Contains(string(body), wantResponseSubStr) {
		t.Errorf("Tool invocation '%s' failed.\nGot response: %s\nExpected substring: %s",
			toolName, string(body), wantResponseSubStr)
	}
}
