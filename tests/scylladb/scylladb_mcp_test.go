// Copyright 2026 Google LLC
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

package scylladb

import (
	"context"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestScyllaDBMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	host, containerCleanup := setupScyllaDBContainer(ctx, t)
	t.Cleanup(containerCleanup)

	session, err := initScyllaDBTestSession(host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	sourceConfig := getScyllaDBVars(host)

	paramTableName := "param_table_" + uuid.New().String()[:8]
	tableNameAuth := "auth_table_" + uuid.New().String()[:8]

	paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt := createParamToolInfo(paramTableName)
	_, _, authToolStmt := getScyllaDBAuthToolInfo(tableNameAuth)
	toolsFile := tests.GetToolsConfig(sourceConfig, ScyllaDBToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)

	tmplSelectCombined, tmplSelectFilterCombined := getScyllaDBTmplToolInfo()
	tmpSelectAll := "SELECT * FROM {{.tableName}} where id = 1"

	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, ScyllaDBToolType, tmplSelectCombined, tmplSelectFilterCombined, tmpSelectAll)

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

	expected := tests.GetBaseMCPExpectedTools()
	expected = append(expected, tests.GetTemplateParamMCPExpectedTools()...)
	tests.RunMCPToolsListMethod(t, expected)
}

func TestScyllaDBMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	host, containerCleanup := setupScyllaDBContainer(ctx, t)
	t.Cleanup(containerCleanup)

	session, err := initScyllaDBTestSession(host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)

	sourceConfig := getScyllaDBVars(host)

	paramTableName := "param_table_" + uuid.New().String()[:8]
	tableNameAuth := "auth_table_" + uuid.New().String()[:8]
	tableNameTemplateParam := "tmpl_param_table_" + uuid.New().String()[:8]

	err = initTable(paramTableName, session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropTable(session, paramTableName) })

	err = initTable(tableNameAuth, session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropTable(session, tableNameAuth) })

	err = initTable(tableNameTemplateParam, session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropTable(session, tableNameTemplateParam) })

	paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt := createParamToolInfo(paramTableName)
	_, _, authToolStmt := getScyllaDBAuthToolInfo(tableNameAuth)
	toolsFile := tests.GetToolsConfig(sourceConfig, ScyllaDBToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)

	tmplSelectCombined, tmplSelectFilterCombined := getScyllaDBTmplToolInfo()
	tmpSelectAll := "SELECT * FROM {{.tableName}} where id = 1"

	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, ScyllaDBToolType, tmplSelectCombined, tmplSelectFilterCombined, tmpSelectAll)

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

	selectIdNameWant, selectIdNullWant, selectArrayParamWant, mcpMyFailToolWant, mcpSelect1Want, mcpMyToolIdWant := getScyllaDBWants()
	selectAllWant, selectIdWant, selectNameWant := getScyllaDBTmplWants()

	tests.RunToolInvokeTest(t, "", tests.DisableSelect1Test(),
		tests.DisableOptionalNullParamTest(),
		tests.WithMyToolId3NameAliceWant(selectIdNameWant),
		tests.WithMyToolById4Want(selectIdNullWant),
		tests.WithMyArrayToolWant(selectArrayParamWant),
		tests.DisableSelect1AuthTest(),
		tests.WithMCP())
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.DisableSelectFilterTest(),
		tests.WithSelectAllWant(selectAllWant),
		tests.WithSelectEmptyWant(`[null]`),
		tests.DisableDdlTest(), tests.DisableInsertTest(),
		tests.WithTmplSelectId1Want(selectIdWant),
		tests.WithTmplSelectNameWant(selectNameWant),
		tests.WithMCPTemplate())

	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want,
		tests.WithMcpMyToolId3NameAliceWant(mcpMyToolIdWant),
		tests.WithMcpMySecureToolWant(selectIdNameWant),
		tests.DisableMcpSelect1AuthTest())

	// Regression: a query that matches no rows must serialize as an empty JSON array, not null.
	t.Run("invoke my-tool-by-id with no matching row returns an empty slice", func(t *testing.T) {
		statusCode, mcpResp, err := tests.InvokeMCPTool(t, "my-tool-by-id", map[string]any{"id": 9999}, nil)
		if err != nil {
			t.Fatalf("native error executing my-tool-by-id: %s", err)
		}
		if statusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", statusCode)
		}
		if mcpResp.Error != nil {
			t.Fatalf("my-tool-by-id returned JSON-RPC error: %v", mcpResp.Error)
		}
		if mcpResp.Result.IsError {
			t.Fatalf("my-tool-by-id returned error result: %v", mcpResp.Result)
		}
		if len(mcpResp.Result.Content) != 1 || mcpResp.Result.Content[0].Text != "[]" {
			t.Fatalf("a no-match query should serialize as an empty slice, got %+v", mcpResp.Result.Content)
		}
	})
}
