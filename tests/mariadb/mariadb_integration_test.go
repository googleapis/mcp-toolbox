// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package mariadb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	mariadbImage             = "mariadb:11.8"
	mariadbContainerDatabase = "test_database"
)

var (
	MariaDBSourceType = "mysql"
	MariaDBToolType   = "mysql-sql"
	MariaDBDatabase   = os.Getenv("MARIADB_DATABASE")
	MariaDBHost       = os.Getenv("MARIADB_HOST")
	MariaDBPort       = os.Getenv("MARIADB_PORT")
	MariaDBUser       = os.Getenv("MARIADB_USER")
	MariaDBPass       = os.Getenv("MARIADB_PASS")
)

func getMariaDBVars(t *testing.T) map[string]any {
	switch "" {
	case MariaDBDatabase:
		t.Fatal("'MARIADB_DATABASE' not set")
	case MariaDBHost:
		t.Fatal("'MARIADB_HOST' not set")
	case MariaDBPort:
		t.Fatal("'MARIADB_PORT' not set")
	case MariaDBUser:
		t.Fatal("'MARIADB_USER' not set")
	case MariaDBPass:
		t.Fatal("'MARIADB_PASS' not set")
	}

	return map[string]any{
		"type":     MariaDBSourceType,
		"host":     MariaDBHost,
		"port":     MariaDBPort,
		"database": MariaDBDatabase,
		"user":     MariaDBUser,
		"password": MariaDBPass,
	}
}

// Copied over from mysql.go
func initMariaDB(host, port, user, pass, dbname string) (*sql.DB, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true", user, pass, host, port, dbname)

	// Interact with the driver directly as you normally would
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	return pool, nil
}

func setupMariaDBContainer(ctx context.Context, t *testing.T) (host, port, user, pass, database string) {
	t.Helper()

	user = "root"
	pass = strings.ReplaceAll(uuid.New().String(), "-", "")
	database = mariadbContainerDatabase
	req := testcontainers.ContainerRequest{
		Image:        mariadbImage,
		ExposedPorts: []string{"3306/tcp"},
		Env: map[string]string{
			"MARIADB_ROOT_PASSWORD": pass,
			"MARIADB_DATABASE":      database,
		},
		WaitingFor: wait.ForAll(
			wait.ForListeningPort("3306/tcp"),
			wait.ForLog("ready for connections").WithOccurrence(2),
		).WithStartupTimeoutDefault(3 * time.Minute).WithDeadline(3 * time.Minute),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
		Logger:           log.TestLogger(t),
	})
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("failed to start MariaDB container: %s", err)
	}

	host, err = container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get MariaDB container host: %s", err)
	}
	mappedPort, err := container.MappedPort(ctx, "3306/tcp")
	if err != nil {
		t.Fatalf("failed to get MariaDB container mapped port: %s", err)
	}
	return host, mappedPort.Port(), user, pass, database
}

func useMariaDB(ctx context.Context, t *testing.T) {
	t.Helper()
	if MariaDBHost != "" {
		return
	}
	t.Logf("MARIADB_HOST not set; starting ephemeral %s container", mariadbImage)
	host, port, user, pass, database := setupMariaDBContainer(ctx, t)
	origHost, origPort, origUser, origPass, origDatabase := MariaDBHost, MariaDBPort, MariaDBUser, MariaDBPass, MariaDBDatabase
	t.Cleanup(func() {
		MariaDBHost, MariaDBPort, MariaDBUser, MariaDBPass, MariaDBDatabase = origHost, origPort, origUser, origPass, origDatabase
	})
	MariaDBHost, MariaDBPort, MariaDBUser, MariaDBPass, MariaDBDatabase = host, port, user, pass, database
}

func registerMariaDBTableDrop(t *testing.T, pool *sql.DB, tableName string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if _, err := pool.ExecContext(cleanupCtx, fmt.Sprintf("DROP TABLE IF EXISTS `%s`;", tableName)); err != nil {
			t.Errorf("failed to drop table %s: %v", tableName, err)
		}
	})
}

func TestMySQLToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	useMariaDB(ctx, t)
	sourceConfig := getMariaDBVars(t)

	args := []string{"--enable-api"}

	pool, err := initMariaDB(MariaDBHost, MariaDBPort, MariaDBUser, MariaDBPass, MariaDBDatabase)
	if err != nil {
		t.Fatalf("unable to create MariaDB connection pool: %s", err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("failed to close MariaDB connection pool: %v", err)
		}
	})

	// Generate a unique ID for per-run table isolation
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		tests.CleanupMySQLTables(t, cleanupCtx, pool, uniqueID)
	})

	// create table name with UUID
	tableNameParam := "param_table_" + uniqueID
	tableNameAuth := "auth_table_" + uniqueID
	tableNameTemplateParam := "template_param_table_" + uniqueID

	registerMariaDBTableDrop(t, pool, tableNameParam)
	registerMariaDBTableDrop(t, pool, tableNameAuth)
	registerMariaDBTableDrop(t, pool, tableNameTemplateParam)
	registerMariaDBTableDrop(t, pool, "t")

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := tests.GetMySQLParamToolInfo(tableNameParam)
	_ = tests.SetupMySQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := tests.GetMySQLAuthToolInfo(tableNameAuth)
	_ = tests.SetupMySQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, MariaDBToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddMySqlExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := tests.GetMySQLTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, MariaDBToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	toolsFile = tests.AddMySQLPrebuiltToolConfig(t, toolsFile)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Get configs for tests
	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := GetMariaDBWants()

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want, tests.DisableArrayTest())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want)
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam)

	// Run specific MySQL tool tests
	RunMariDBListTablesTest(t, MariaDBDatabase, tableNameParam, tableNameAuth)
	tests.RunMySQLListActiveQueriesTest(t, ctx, pool)
	tests.RunMySQLListTablesMissingUniqueIndexes(t, ctx, pool, MariaDBDatabase)
	tests.RunMySQLListTableFragmentationTest(t, MariaDBDatabase, tableNameParam, tableNameAuth)
	RunMariaDBSystemVersionedTablesTest(t, ctx, pool, MariaDBDatabase)
}

type mariaDBExecConfig struct {
	isMCP bool
}

type mariaDBExecOption func(*mariaDBExecConfig)

func withMCPExec() mariaDBExecOption {
	return func(c *mariaDBExecConfig) {
		c.isMCP = true
	}
}

// RunMariDBListTablesTest run tests against the mysql-list-tables tool
func RunMariDBListTablesTest(t *testing.T, databaseName, tableNameParam, tableNameAuth string, options ...mariaDBExecOption) {
	config := &mariaDBExecConfig{}
	for _, opt := range options {
		opt(config)
	}
	type tableInfo struct {
		ObjectName    string `json:"object_name"`
		SchemaName    string `json:"schema_name"`
		ObjectDetails string `json:"object_details"`
	}

	type column struct {
		DataType        string `json:"data_type"`
		ColumnName      string `json:"column_name"`
		ColumnComment   string `json:"column_comment"`
		ColumnDefault   any    `json:"column_default"`
		IsNotNullable   bool   `json:"is_not_nullable"`
		OrdinalPosition int    `json:"ordinal_position"`
	}

	type objectDetails struct {
		Owner       any      `json:"owner"`
		Columns     []column `json:"columns"`
		Comment     string   `json:"comment"`
		Indexes     []any    `json:"indexes"`
		Triggers    []any    `json:"triggers"`
		Constraints []any    `json:"constraints"`
		ObjectName  string   `json:"object_name"`
		ObjectType  string   `json:"object_type"`
		SchemaName  string   `json:"schema_name"`
	}

	paramTableWant := objectDetails{
		ObjectName: tableNameParam,
		SchemaName: databaseName,
		ObjectType: "TABLE",
		Columns: []column{
			{DataType: "int(11)", ColumnName: "id", IsNotNullable: true, OrdinalPosition: 1, ColumnDefault: nil},
			{DataType: "varchar(255)", ColumnName: "name", OrdinalPosition: 2, ColumnDefault: "NULL"},
		},
		Indexes:     []any{map[string]any{"index_columns": []any{"id"}, "index_name": "PRIMARY", "is_primary": true, "is_unique": true}},
		Triggers:    []any{},
		Constraints: []any{map[string]any{"constraint_columns": []any{"id"}, "constraint_name": "PRIMARY", "constraint_type": "PRIMARY KEY", "foreign_key_referenced_columns": any(nil), "foreign_key_referenced_table": any(nil), "constraint_definition": ""}},
	}

	authTableWant := objectDetails{
		ObjectName: tableNameAuth,
		SchemaName: databaseName,
		ObjectType: "TABLE",
		Columns: []column{
			{DataType: "int(11)", ColumnName: "id", IsNotNullable: true, OrdinalPosition: 1, ColumnDefault: nil},
			{DataType: "varchar(255)", ColumnName: "name", OrdinalPosition: 2, ColumnDefault: "NULL"},
			{DataType: "varchar(255)", ColumnName: "email", OrdinalPosition: 3, ColumnDefault: "NULL"},
		},
		Indexes:     []any{map[string]any{"index_columns": []any{"id"}, "index_name": "PRIMARY", "is_primary": true, "is_unique": true}},
		Triggers:    []any{},
		Constraints: []any{map[string]any{"constraint_columns": []any{"id"}, "constraint_name": "PRIMARY", "constraint_type": "PRIMARY KEY", "foreign_key_referenced_columns": any(nil), "foreign_key_referenced_table": any(nil), "constraint_definition": ""}},
	}

	invokeTcs := []struct {
		name           string
		arguments      map[string]any
		wantStatusCode int
		want           any
		isSimple       bool
		isAllTables    bool
	}{
		{
			name:           "invoke list_tables for all tables detailed output",
			arguments:      map[string]any{"table_names": ""},
			wantStatusCode: http.StatusOK,
			want:           []objectDetails{authTableWant, paramTableWant},
			isAllTables:    true,
		},
		{
			name:           "invoke list_tables detailed output",
			arguments:      map[string]any{"table_names": tableNameAuth},
			wantStatusCode: http.StatusOK,
			want:           []objectDetails{authTableWant},
		},
		{
			name:           "invoke list_tables simple output",
			arguments:      map[string]any{"table_names": tableNameAuth, "output_format": "simple"},
			wantStatusCode: http.StatusOK,
			want:           []map[string]any{{"name": tableNameAuth}},
			isSimple:       true,
		},
		{
			name:           "invoke list_tables with multiple table names",
			arguments:      map[string]any{"table_names": tableNameParam + "," + tableNameAuth},
			wantStatusCode: http.StatusOK,
			want:           []objectDetails{authTableWant, paramTableWant},
		},
		{
			name:           "invoke list_tables with one existing and one non-existent table",
			arguments:      map[string]any{"table_names": tableNameAuth + ",non_existent_table"},
			wantStatusCode: http.StatusOK,
			want:           []objectDetails{authTableWant},
		},
		{
			name:           "invoke list_tables with non-existent table",
			arguments:      map[string]any{"table_names": "non_existent_table"},
			wantStatusCode: http.StatusOK,
			want:           []objectDetails{},
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			var tables []tableInfo
			if config.isMCP {
				status, response, err := tests.InvokeMCPTool(t, "list_tables", tc.arguments, nil)
				if err != nil {
					t.Fatalf("list_tables request failed: %v", err)
				}
				if status != tc.wantStatusCode {
					t.Fatalf("wrong status code: got %d, want %d", status, tc.wantStatusCode)
				}
				if response.Error != nil || response.Result.IsError {
					t.Fatalf("list_tables returned an error: %+v", response)
				}
				if response.Result.Content == nil {
					t.Fatal("list_tables response is missing the content array")
				}
				tables = make([]tableInfo, 0, len(response.Result.Content))
				for _, content := range response.Result.Content {
					if content.Type != "text" {
						t.Fatalf("unexpected content type: %q", content.Type)
					}
					var table tableInfo
					if err := json.Unmarshal([]byte(content.Text), &table); err != nil {
						t.Fatalf("failed to decode table content: %v", err)
					}
					tables = append(tables, table)
				}
			} else {
				args, err := json.Marshal(tc.arguments)
				if err != nil {
					t.Fatal(err)
				}
				response, body := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/api/tool/list_tables/invoke", bytes.NewReader(args), nil)
				if response.StatusCode != tc.wantStatusCode {
					t.Fatalf("wrong status code: got %d, want %d; body: %s", response.StatusCode, tc.wantStatusCode, body)
				}
				var wrapper struct {
					Result json.RawMessage `json:"result"`
				}
				if err := json.Unmarshal(body, &wrapper); err != nil {
					t.Fatal(err)
				}
				var result string
				if err := json.Unmarshal(wrapper.Result, &result); err != nil {
					result = string(wrapper.Result)
				}
				if err := json.Unmarshal([]byte(result), &tables); err != nil {
					t.Fatalf("failed to decode tables: %v", err)
				}
			}

			var got any
			if tc.isSimple {
				details := []map[string]any{}
				for _, table := range tables {
					var d map[string]any
					if err := json.Unmarshal([]byte(table.ObjectDetails), &d); err != nil {
						t.Fatalf("failed to unmarshal nested ObjectDetails string: %v", err)
					}
					details = append(details, d)
				}
				got = details
			} else {
				details := []objectDetails{}
				for _, table := range tables {
					var d objectDetails
					if err := json.Unmarshal([]byte(table.ObjectDetails), &d); err != nil {
						t.Fatalf("failed to unmarshal nested ObjectDetails string: %v", err)
					}
					details = append(details, d)
				}
				got = details
			}

			opts := []cmp.Option{
				cmpopts.SortSlices(func(a, b objectDetails) bool { return a.ObjectName < b.ObjectName }),
				cmpopts.SortSlices(func(a, b column) bool { return a.ColumnName < b.ColumnName }),
				cmpopts.SortSlices(func(a, b map[string]any) bool { return a["name"].(string) < b["name"].(string) }),
			}

			// Checking only the tables created by this test run to avoid brittle tests.
			// The database is shared, so other test runs may have their own tables in it.
			if tc.isAllTables {
				filteredGot := []objectDetails{}
				if got != nil {
					for _, item := range got.([]objectDetails) {
						if item.SchemaName == databaseName && (item.ObjectName == tableNameParam || item.ObjectName == tableNameAuth) {
							filteredGot = append(filteredGot, item)
						}
					}
				}
				got = filteredGot
			}

			if diff := cmp.Diff(tc.want, got, opts...); diff != "" {
				t.Errorf("Unexpected result: got %#v, want: %#v", got, tc.want)
			}
		})
	}
}

// RunMariaDBSystemVersionedTablesTest checks that mysql-list-tables and
// mysql-list-tables-missing-unique-indexes cover system-versioned tables, which
// MariaDB reports with TABLE_TYPE 'SYSTEM VERSIONED' instead of 'BASE TABLE'.
func RunMariaDBSystemVersionedTablesTest(t *testing.T, ctx context.Context, pool *sql.DB, databaseName string, options ...mariaDBExecOption) {
	config := &mariaDBExecConfig{}
	for _, opt := range options {
		opt(config)
	}

	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	keyTable := "versioned_key_table_" + uniqueID
	noKeyTable := "versioned_no_key_table_" + uniqueID
	// CleanupMySQLTables only drops tables of type 'BASE TABLE'. Register the
	// cleanup before creating the tables, so that a failed create does not
	// leave the other table behind.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, table := range []string{keyTable, noKeyTable} {
			if _, err := pool.ExecContext(cleanupCtx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Errorf("failed to drop table %s: %v", table, err)
			}
		}
	})
	for _, stmt := range []string{
		fmt.Sprintf("CREATE TABLE %s (id INT PRIMARY KEY, name VARCHAR(255)) WITH SYSTEM VERSIONING", keyTable),
		fmt.Sprintf("CREATE TABLE %s (id INT, name VARCHAR(255)) WITH SYSTEM VERSIONING", noKeyTable),
	} {
		if _, err := pool.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("failed executing %s: %v", stmt, err)
		}
	}

	// invoke returns the rows a tool call produced.
	invoke := func(t *testing.T, toolName string, arguments map[string]any) []map[string]any {
		t.Helper()
		rows := []map[string]any{}
		if config.isMCP {
			status, response, err := tests.InvokeMCPTool(t, toolName, arguments, nil)
			if err != nil {
				t.Fatalf("%s request failed: %v", toolName, err)
			}
			if status != http.StatusOK {
				t.Fatalf("wrong status code: got %d, want %d", status, http.StatusOK)
			}
			if response.Error != nil || response.Result.IsError {
				t.Fatalf("%s returned an error: %+v", toolName, response)
			}
			for _, content := range response.Result.Content {
				var row map[string]any
				if err := json.Unmarshal([]byte(content.Text), &row); err != nil {
					t.Fatalf("failed to decode %s content %q: %v", toolName, content.Text, err)
				}
				rows = append(rows, row)
			}
			return rows
		}
		args, err := json.Marshal(arguments)
		if err != nil {
			t.Fatal(err)
		}
		api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", toolName)
		response, body := tests.RunRequest(t, http.MethodPost, api, bytes.NewReader(args), nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("wrong status code: got %d, want %d; body: %s", response.StatusCode, http.StatusOK, body)
		}
		var wrapper struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(body, &wrapper); err != nil {
			t.Fatal(err)
		}
		var result string
		if err := json.Unmarshal(wrapper.Result, &result); err != nil {
			result = string(wrapper.Result)
		}
		if result == "null" {
			return rows
		}
		if err := json.Unmarshal([]byte(result), &rows); err != nil {
			t.Fatalf("failed to decode %s result %q: %v", toolName, result, err)
		}
		return rows
	}

	// names returns the values of a column, limited to the tables of this test.
	names := func(rows []map[string]any, column string) []string {
		got := []string{}
		for _, row := range rows {
			if name, _ := row[column].(string); name == keyTable || name == noKeyTable {
				got = append(got, name)
			}
		}
		return got
	}
	sortNames := cmpopts.SortSlices(func(a, b string) bool { return a < b })

	t.Run("list_tables lists system-versioned tables", func(t *testing.T) {
		rows := invoke(t, "list_tables", map[string]any{"output_format": "simple"})
		if diff := cmp.Diff([]string{keyTable, noKeyTable}, names(rows, "object_name"), sortNames); diff != "" {
			t.Errorf("unexpected tables (-want +got):\n%s", diff)
		}
	})

	t.Run("list_tables describes a system-versioned table by name", func(t *testing.T) {
		rows := invoke(t, "list_tables", map[string]any{"table_names": keyTable})
		if len(rows) != 1 {
			t.Fatalf("got %d tables, want 1: %v", len(rows), rows)
		}
		var details struct {
			ObjectName string `json:"object_name"`
			ObjectType string `json:"object_type"`
			Columns    []struct {
				ColumnName string `json:"column_name"`
			} `json:"columns"`
		}
		objectDetails, _ := rows[0]["object_details"].(string)
		if err := json.Unmarshal([]byte(objectDetails), &details); err != nil {
			t.Fatalf("failed to unmarshal object_details %q: %v", objectDetails, err)
		}
		columns := []string{}
		for _, c := range details.Columns {
			columns = append(columns, c.ColumnName)
		}
		if details.ObjectName != keyTable || details.ObjectType != "TABLE" {
			t.Errorf("got object %q of type %q, want %q of type TABLE", details.ObjectName, details.ObjectType, keyTable)
		}
		if diff := cmp.Diff([]string{"id", "name"}, columns, sortNames); diff != "" {
			t.Errorf("unexpected columns (-want +got):\n%s", diff)
		}
	})

	t.Run("list_tables_missing_unique_indexes reports a system-versioned table without a key", func(t *testing.T) {
		rows := invoke(t, "list_tables_missing_unique_indexes", map[string]any{"table_schema": databaseName, "limit": 10000})
		if diff := cmp.Diff([]string{noKeyTable}, names(rows, "table_name")); diff != "" {
			t.Errorf("unexpected tables (-want +got):\n%s", diff)
		}
	})
}

// GetMariaDBWants return the expected wants for mariaDB
func GetMariaDBWants() (string, string, string, string) {
	select1Want := `[{"1":1}]`
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing request: unable to execute query: Error 1064 (42000): You have an error in your SQL syntax; check the manual that corresponds to your MariaDB server version for the right syntax to use near 'SELEC 1' at line 1"}],"isError":true}}`
	createTableStatement := `"CREATE TABLE t (id INT AUTO_INCREMENT PRIMARY KEY, name TEXT)"`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"1\":1}"}]}}`
	return select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want
}
