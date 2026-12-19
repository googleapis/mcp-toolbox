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

package mysql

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
	"sync"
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
	MySQLSourceType = "mysql"
	MySQLToolType   = "mysql-sql"
	MySQLDatabase   = os.Getenv("MYSQL_DATABASE")
	MySQLHost       = os.Getenv("MYSQL_HOST")
	MySQLPort       = os.Getenv("MYSQL_PORT")
	MySQLUser       = os.Getenv("MYSQL_USER")
	MySQLPass       = os.Getenv("MYSQL_PASS")
)

const (
	mysqlImage             = "mysql:8.4.9"
	mysqlContainerDatabase = "test_database"
)

func setupMySQLContainer(ctx context.Context, t *testing.T) (host, port, user, pass, database string) {
	t.Helper()

	user = "root"
	pass = strings.ReplaceAll(uuid.New().String(), "-", "")
	database = mysqlContainerDatabase
	req := testcontainers.ContainerRequest{
		Image:        mysqlImage,
		ExposedPorts: []string{"3306/tcp"},
		Env: map[string]string{
			"MYSQL_ROOT_PASSWORD": pass,
			"MYSQL_DATABASE":      database,
		},
		Cmd: []string{"--innodb-use-native-aio=0", "--innodb-read-io-threads=4", "--innodb-write-io-threads=4"},
		WaitingFor: wait.ForAll(
			wait.ForListeningPort("3306/tcp"),
			wait.ForLog("port: 3306  MySQL Community Server"),
		).WithStartupTimeoutDefault(3 * time.Minute).WithDeadline(3 * time.Minute),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
		Logger:           log.TestLogger(t),
	})
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("failed to start MySQL container: %s", err)
	}

	host, err = container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get MySQL container host: %s", err)
	}
	mappedPort, err := container.MappedPort(ctx, "3306/tcp")
	if err != nil {
		t.Fatalf("failed to get MySQL container mapped port: %s", err)
	}
	return host, mappedPort.Port(), user, pass, database
}

func useMySQL(ctx context.Context, t *testing.T) {
	t.Helper()
	if MySQLHost != "" {
		return
	}
	t.Logf("MYSQL_HOST not set; starting ephemeral %s container", mysqlImage)
	host, port, user, pass, database := setupMySQLContainer(ctx, t)
	origHost, origPort, origUser, origPass, origDatabase := MySQLHost, MySQLPort, MySQLUser, MySQLPass, MySQLDatabase
	t.Cleanup(func() {
		MySQLHost, MySQLPort, MySQLUser, MySQLPass, MySQLDatabase = origHost, origPort, origUser, origPass, origDatabase
	})
	MySQLHost, MySQLPort, MySQLUser, MySQLPass, MySQLDatabase = host, port, user, pass, database
}

func getMySQLVars(t *testing.T) map[string]any {
	switch "" {
	case MySQLDatabase:
		t.Fatal("'MYSQL_DATABASE' not set")
	case MySQLHost:
		t.Fatal("'MYSQL_HOST' not set")
	case MySQLPort:
		t.Fatal("'MYSQL_PORT' not set")
	case MySQLUser:
		t.Fatal("'MYSQL_USER' not set")
	case MySQLPass:
		t.Fatal("'MYSQL_PASS' not set")
	}

	return map[string]any{
		"type":     MySQLSourceType,
		"host":     MySQLHost,
		"port":     MySQLPort,
		"database": MySQLDatabase,
		"user":     MySQLUser,
		"password": MySQLPass,
	}
}

// Copied over from mysql.go
func initMySQLConnectionPool(host, port, user, pass, dbname string) (*sql.DB, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true", user, pass, host, port, dbname)

	// Interact with the driver directly as you normally would
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	return pool, nil
}

func TestMySQLToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	useMySQL(ctx, t)
	sourceConfig := getMySQLVars(t)

	args := []string{"--enable-api"}

	pool, err := initMySQLConnectionPool(MySQLHost, MySQLPort, MySQLUser, MySQLPass, MySQLDatabase)
	if err != nil {
		t.Fatalf("unable to create MySQL connection pool: %s", err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("unable to close MySQL connection pool: %s", err)
		}
	})

	// Generate a unique ID for per-run table isolation
	uniqueID := strings.ReplaceAll(uuid.New().String(), "-", "")
	t.Cleanup(func() {
		tests.CleanupMySQLTables(t, context.Background(), pool, uniqueID)
	})

	// create table name with UUID
	tableNameParam := "param_table_" + uniqueID
	tableNameAuth := "auth_table_" + uniqueID
	tableNameTemplateParam := "template_param_table_" + uniqueID

	// set up data for param tool
	createParamTableStmt, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := tests.GetMySQLParamToolInfo(tableNameParam)
	teardownTable1 := tests.SetupMySQLTable(t, ctx, pool, createParamTableStmt, insertParamTableStmt, tableNameParam, paramTestParams)
	defer teardownTable1(t)

	// set up data for auth tool
	createAuthTableStmt, insertAuthTableStmt, authToolStmt, authTestParams := tests.GetMySQLAuthToolInfo(tableNameAuth)
	teardownTable2 := tests.SetupMySQLTable(t, ctx, pool, createAuthTableStmt, insertAuthTableStmt, tableNameAuth, authTestParams)
	defer teardownTable2(t)

	// Write config into a file and pass it to command
	toolsFile := tests.GetToolsConfig(sourceConfig, MySQLToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddMySqlExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := tests.GetMySQLTmplToolStatement()
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, MySQLToolType, tmplSelectCombined, tmplSelectFilterCombined, "")

	toolsFile = tests.AddMySQLPrebuiltToolConfig(t, toolsFile)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer func() {
		cmd.Close()
		cleanup()
	}()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Get configs for tests
	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := tests.GetMySQLWants()

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want, tests.DisableArrayTest())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want)
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam)

	// Run specific MySQL tool tests
	const expectedOwner = ""
	tests.RunMySQLListTablesTest(t, MySQLDatabase, tableNameParam, tableNameAuth, expectedOwner)
	tests.RunMySQLListActiveQueriesTest(t, ctx, pool)
	runMySQLListActiveQueriesOrderTest(t, ctx, pool)
	tests.RunMySQLListTablesMissingUniqueIndexes(t, ctx, pool, MySQLDatabase)
	tests.RunMySQLListTableFragmentationTest(t, MySQLDatabase, tableNameParam, tableNameAuth)
	tests.RunMySQLGetQueryPlanTest(t, ctx, pool, MySQLDatabase, tableNameParam)
	tests.RunMySQLListAllLocks(t, ctx, pool, MySQLDatabase)
	tests.RunMySQLShowQueryStats(t, ctx, pool, MySQLDatabase)
	tests.RunMySQLListTableStatsTest(t, ctx, pool, MySQLDatabase, tableNameParam, tableNameAuth)
}

// runMySQLListActiveQueriesOrderTest checks that list_active_queries returns
// queries that run inside a transaction before queries that do not. Rows
// without a transaction have a NULL trx_started, and with the limit applied
// they must not push the oldest open transactions out of the result.
func runMySQLListActiveQueriesOrderTest(t *testing.T, ctx context.Context, pool *sql.DB) {
	suffix := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	trxTag := "test_mysql_order_trx_" + suffix
	noTrxTag := "test_mysql_order_notrx_" + suffix
	const sleepSecs = 6

	trxConn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatalf("unable to get connection: %s", err)
	}
	defer trxConn.Close()
	noTrxConn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatalf("unable to get connection: %s", err)
	}
	defer noTrxConn.Close()

	// START TRANSACTION WITH CONSISTENT SNAPSHOT starts the InnoDB transaction
	// right away, so it is listed in information_schema.innodb_trx.
	if _, err := trxConn.ExecContext(ctx, "START TRANSACTION WITH CONSISTENT SNAPSHOT"); err != nil {
		t.Fatalf("unable to start transaction: %s", err)
	}
	defer func() {
		if _, err := trxConn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); err != nil {
			t.Errorf("unable to roll back transaction: %s", err)
		}
	}()

	var wg sync.WaitGroup
	defer wg.Wait()
	runSleep := func(conn *sql.Conn, tag string) {
		defer wg.Done()
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("SELECT sleep(%d), '%s'", sleepSecs, tag)); err != nil {
			t.Errorf("executing 'SELECT sleep' failed: %s", err)
		}
	}
	wg.Add(2)
	go runSleep(trxConn, trxTag)
	go runSleep(noTrxConn, noTrxTag)
	time.Sleep(2 * time.Second)

	const api = "http://127.0.0.1:5000/api/tool/list_active_queries/invoke"
	resp, respBody := tests.RunRequest(t, http.MethodPost, api, bytes.NewBufferString(`{}`), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wrong status code: got %d, want %d, body: %s", resp.StatusCode, http.StatusOK, string(respBody))
	}
	var bodyWrapper struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(respBody, &bodyWrapper); err != nil {
		t.Fatalf("error decoding response wrapper: %v", err)
	}
	var resultString string
	if err := json.Unmarshal(bodyWrapper.Result, &resultString); err != nil {
		resultString = string(bodyWrapper.Result)
	}
	var rows []struct {
		Query      string `json:"query"`
		TrxStarted any    `json:"trx_started"`
	}
	if err := json.Unmarshal([]byte(resultString), &rows); err != nil {
		t.Fatalf("failed to unmarshal result: %v, result: %s", err, resultString)
	}

	trxIdx, noTrxIdx := -1, -1
	for i, row := range rows {
		switch {
		case strings.Contains(row.Query, trxTag):
			trxIdx = i
			if row.TrxStarted == nil {
				t.Errorf("trx_started is null for the query in a transaction: %s", resultString)
			}
		case strings.Contains(row.Query, noTrxTag):
			noTrxIdx = i
		}
	}
	if trxIdx == -1 || noTrxIdx == -1 {
		t.Fatalf("both test queries should be listed, got indexes %d and %d: %s", trxIdx, noTrxIdx, resultString)
	}
	if trxIdx > noTrxIdx {
		t.Errorf("the query in a transaction (row %d) should be listed before the query without one (row %d): %s", trxIdx, noTrxIdx, resultString)
	}
}
