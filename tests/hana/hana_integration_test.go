// Copyright 2025 Google LLC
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

package hana

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	_ "github.com/SAP/go-hdb/driver"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

var (
	HanaSourceType = "hana"
	HanaToolType   = "hana-sql"
	HanaDatabase   = os.Getenv("HANA_DATABASE")
	HanaHost       = os.Getenv("HANA_HOST")
	HanaPort       = os.Getenv("HANA_PORT")
	HanaUser       = os.Getenv("HANA_USER")
	HanaPass       = os.Getenv("HANA_PASS")
)

func getHanaVars(t *testing.T) map[string]any {
	switch "" {
	case HanaDatabase:
		t.Fatal("'HANA_DATABASE' not set")
	case HanaHost:
		t.Fatal("'HANA_HOST' not set")
	case HanaPort:
		t.Fatal("'HANA_PORT' not set")
	case HanaUser:
		t.Fatal("'HANA_USER' not set")
	case HanaPass:
		t.Fatal("'HANA_PASS' not set")
	}

	return map[string]any{
		"type":     HanaSourceType,
		"host":     HanaHost,
		"port":     HanaPort,
		"database": HanaDatabase,
		"user":     HanaUser,
		"password": HanaPass,
	}
}

// initHanaConnection creates a connection using the go-hdb driver.
//
// The port is the system database's SQL port. Connecting with the tenant
// `databaseName` makes HANA redirect the client to the tenant's address as HANA
// itself sees it, so that address must be reachable from where the test runs
// (for a containerized HANA, run it with `--network host`).
func initHanaConnection(host, port, user, pass, dbname string) (*sql.DB, error) {
	dsnURL := &url.URL{
		Scheme: "hdb",
		User:   url.UserPassword(user, pass),
		Host:   net.JoinHostPort(host, port),
	}
	if dbname != "" {
		dsnURL.RawQuery = url.Values{"databaseName": {dbname}}.Encode()
	}

	db, err := sql.Open("hdb", dsnURL.String())
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	return db, nil
}

func TestHanaToolEndpoints(t *testing.T) {
	sourceConfig := getHanaVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	args := []string{"--enable-api"}

	db, err := initHanaConnection(HanaHost, HanaPort, HanaUser, HanaPass, HanaDatabase)
	if err != nil {
		t.Fatalf("unable to create HANA connection: %s", err)
	}
	defer db.Close()

	pingCtx, pingCancel := context.WithTimeout(ctx, 30*time.Second)
	defer pingCancel()
	if err := db.PingContext(pingCtx); err != nil {
		t.Fatalf("unable to ping HANA database: %s", err)
	}

	// HANA folds unquoted identifiers to upper case, so tables used by
	// the param and auth tools are created with quoted lower case names. This
	// keeps the column names in the results identical to the other sources.
	tableNameParam := "param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameAuth := "auth_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	tableNameTemplateParam := "template_param_table_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestRows := getHanaParamToolInfo(tableNameParam)
	teardownTable1 := setupHanaTable(t, ctx, db, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestRows)
	defer teardownTable1(t)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestRows := getHanaAuthToolInfo(tableNameAuth)
	teardownTable2 := setupHanaTable(t, ctx, db, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestRows)
	defer teardownTable2(t)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, HanaToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addHanaSelect1Config(t, toolsFile)
	toolsFile = tests.AddExecuteSqlConfig(t, toolsFile, "hana-execute-sql")
	tmplSelectCombined, tmplSelectFilterCombined := getHanaTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, HanaToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	// Start test server
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer func() {
		cmd.Close()
		cleanup()
	}()

	waitCtx, waitCancel := context.WithTimeout(ctx, 30*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Get configs for tests
	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := getHanaWants()

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want, tests.DisableArrayTest())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want,
		tests.WithSelect1Statement(`"SELECT 1 FROM DUMMY"`))
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.WithSelectAllWant(`[{"AGE":21,"ID":1,"NAME":"Alex"},{"AGE":100,"ID":2,"NAME":"Alice"}]`),
		tests.WithTmplSelectId1Want(`[{"AGE":21,"ID":1,"NAME":"Alex"}]`),
		tests.WithTmplSelectNameWant(`[{"AGE":21,"ID":1,"NAME":"Alex"}]`),
		tests.WithCreateColArray(`["id INTEGER","name NVARCHAR(20)","age INTEGER"]`),
		tests.DisableSelectFilterTest())
}

// addHanaSelect1Config makes the shared `SELECT 1` tools valid for HANA, which
// requires a FROM clause.
func addHanaSelect1Config(t *testing.T, config map[string]any) map[string]any {
	toolsMap, ok := config["tools"].(map[string]any)
	if !ok {
		t.Fatalf("unable to get tools from config")
	}
	for _, name := range []string{"my-simple-tool", "my-auth-required-tool"} {
		tool, ok := toolsMap[name].(map[string]any)
		if !ok {
			t.Fatalf("unable to get tool %q from config", name)
		}
		tool["statement"] = "SELECT 1 FROM DUMMY"
	}
	return config
}

// getHanaWants returns the expected results for SAP HANA.
func getHanaWants() (string, string, string, string) {
	select1Want := `[{"1":1}]`
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing request: unable to execute query: SQL Error 257 - sql syntax error: incorrect syntax near \"SELEC\": line 1 col 1 (at pos 1) (statement no: 0)"}],"isError":true}}`
	createTableStatement := `"CREATE TABLE t (id INTEGER NOT NULL PRIMARY KEY, name NVARCHAR(255))"`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"1\":1}"}]}}`
	return select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want
}

// getHanaTmplToolStatement returns the template tool statements. HANA doesn't
// need the Postgres specific syntax used by the shared defaults.
func getHanaTmplToolStatement() (string, string) {
	tmplSelectCombined := "SELECT * FROM {{.tableName}} WHERE id = ?"
	tmplSelectFilterCombined := "SELECT * FROM {{.tableName}} WHERE {{.columnFilter}} = ?"
	return tmplSelectCombined, tmplSelectFilterCombined
}

// getHanaParamToolInfo returns statements and rows for the hana-sql param tools.
func getHanaParamToolInfo(tableName string) (string, string, string, string, string, string, [][]any) {
	createStatement := fmt.Sprintf(`CREATE TABLE "%s" ("id" INTEGER NOT NULL PRIMARY KEY, "name" NVARCHAR(255))`, tableName)
	insertStatement := fmt.Sprintf(`INSERT INTO "%s" ("id", "name") VALUES (?, ?)`, tableName)
	toolStatement := fmt.Sprintf(`SELECT * FROM "%s" WHERE "id" = ? OR "name" = ?`, tableName)
	idParamStatement := fmt.Sprintf(`SELECT * FROM "%s" WHERE "id" = ?`, tableName)
	nameParamStatement := fmt.Sprintf(`SELECT * FROM "%s" WHERE "name" = ?`, tableName)
	arrayToolStatement := fmt.Sprintf(`SELECT * FROM "%s" WHERE "id" IN (?, ?) AND "name" IN (?, ?)`, tableName)
	rows := [][]any{{1, "Alice"}, {2, "Jane"}, {3, "Sid"}, {4, nil}}
	return createStatement, insertStatement, toolStatement, idParamStatement, nameParamStatement, arrayToolStatement, rows
}

// getHanaAuthToolInfo returns statements and rows for the hana-sql auth tool.
func getHanaAuthToolInfo(tableName string) (string, string, string, [][]any) {
	createStatement := fmt.Sprintf(`CREATE TABLE "%s" ("id" INTEGER NOT NULL PRIMARY KEY, "name" NVARCHAR(255), "email" NVARCHAR(255))`, tableName)
	insertStatement := fmt.Sprintf(`INSERT INTO "%s" ("id", "name", "email") VALUES (?, ?, ?)`, tableName)
	toolStatement := fmt.Sprintf(`SELECT "name" FROM "%s" WHERE "email" = ?`, tableName)
	rows := [][]any{{1, "Alice", tests.ServiceAccountEmail}, {2, "Jane", "janedoe@gmail.com"}}
	return createStatement, insertStatement, toolStatement, rows
}

// setupHanaTable creates a table and inserts one statement execution per row,
// because HANA doesn't support multi-row VALUES lists.
func setupHanaTable(t *testing.T, ctx context.Context, db *sql.DB, createStatement, insertStatement, tableName string, rows [][]any) func(*testing.T) {
	if _, err := db.ExecContext(ctx, createStatement); err != nil {
		t.Fatalf("unable to create test table %s: %s", tableName, err)
	}

	dropTable := func(t *testing.T) {
		dropCtx, dropCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer dropCancel()
		if _, err := db.ExecContext(dropCtx, fmt.Sprintf(`DROP TABLE "%s"`, tableName)); err != nil {
			t.Errorf("unable to drop test table %s: %s", tableName, err)
		}
	}

	for _, row := range rows {
		if _, err := db.ExecContext(ctx, insertStatement, row...); err != nil {
			dropTable(t)
			t.Fatalf("unable to insert test data into %s: %s", tableName, err)
		}
	}

	return dropTable
}
