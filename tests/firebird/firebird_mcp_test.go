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

package firebird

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

func TestFirebirdMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	useFirebird(ctx, t)
	sourceConfig := getFirebirdVars(t)

	shortUUID := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	tableNameParam := fmt.Sprintf("param_table_%s", shortUUID)
	tableNameAuth := fmt.Sprintf("auth_table_%s", shortUUID)

	// get tool statements; tools/list does not execute them, so no tables are created
	_, _, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, _ := getFirebirdParamToolInfo(tableNameParam)
	_, _, authToolStmt, _ := getFirebirdAuthToolInfo(tableNameAuth)

	toolsFile := getFirebirdToolsConfig(sourceConfig, FirebirdToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addFirebirdExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getFirebirdTmplToolStatement()
	toolsFile = addFirebirdTemplateParamConfig(t, toolsFile, FirebirdToolType, tmplSelectCombined, tmplSelectFilterCombined)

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

	tests.RunMCPToolsListMethod(t, getFirebirdMCPExpectedTools())
}

func TestFirebirdMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	useFirebird(ctx, t)
	sourceConfig := getFirebirdVars(t)

	db, err := initFirebirdConnection(FirebirdHost, FirebirdPort, FirebirdUser, FirebirdPass, FirebirdDatabase)
	if err != nil {
		t.Fatalf("unable to create firebird connection pool: %s", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	shortUUID := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	tableNameParam := fmt.Sprintf("param_table_%s", shortUUID)
	tableNameAuth := fmt.Sprintf("auth_table_%s", shortUUID)
	tableNameTemplateParam := fmt.Sprintf("template_param_table_%s", shortUUID)

	createParamTableStmts, insertParamTableStmt, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getFirebirdParamToolInfo(tableNameParam)
	setupFirebirdTable(t, ctx, db, createParamTableStmts, insertParamTableStmt, tableNameParam, paramTestParams)

	createAuthTableStmts, insertAuthTableStmt, authToolStmt, authTestParams := getFirebirdAuthToolInfo(tableNameAuth)
	setupFirebirdTable(t, ctx, db, createAuthTableStmts, insertAuthTableStmt, tableNameAuth, authTestParams)

	registerFirebirdTableCleanup(t, db, "t")
	registerFirebirdTableCleanup(t, db, tableNameTemplateParam)

	toolsFile := getFirebirdToolsConfig(sourceConfig, FirebirdToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = addFirebirdExecuteSqlConfig(t, toolsFile)
	tmplSelectCombined, tmplSelectFilterCombined := getFirebirdTmplToolStatement()
	toolsFile = addFirebirdTemplateParamConfig(t, toolsFile, FirebirdToolType, tmplSelectCombined, tmplSelectFilterCombined)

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

	// Get configs for tests
	select1Want, mcpMyFailToolWant, createTableStatement, mcpSelect1Want := getFirebirdWants()
	nullWant := `[{"id":4,"name":null}]`
	select1Statement := `SELECT 1 AS "constant" FROM RDB$DATABASE;`
	templateParamCreateColArray := `["id INTEGER","name VARCHAR(255)","age INTEGER"]`

	// Run tests
	tests.RunToolInvokeTest(t, select1Want,
		tests.WithNullWant(nullWant),
		tests.DisableArrayTest(),
		tests.WithMCP())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want,
		tests.WithSelect1Statement(select1Statement),
		tests.WithMCPSql())
	tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam,
		tests.WithCreateColArray(templateParamCreateColArray),
		tests.WithMCPTemplate())
}

// Firebird customizes the array parameter and template manifests in its fixtures.
func getFirebirdMCPExpectedTools() []tests.MCPToolManifest {
	expected := tests.GetBaseMCPExpectedTools()
	for i := range expected {
		if expected[i].Name == "my-array-tool" {
			expected[i].InputSchema = map[string]any{
				"type": "object",
				"properties": map[string]any{
					"idArray": map[string]any{
						"type": "array", "description": "ID array (Firebird will use first element only)",
						"items": map[string]any{"type": "integer", "description": "ID"},
					},
				},
				"required": []any{"idArray"},
			}
		}
	}
	expected = append(expected, tests.GetExecuteSQLMCPExpectedTools()...)
	templates := tests.GetTemplateParamMCPExpectedTools()
	for i := range templates {
		switch templates[i].Name {
		case "insert-table-templateParams-tool":
			templates[i].Description = "Insert table tool with template parameters"
		case "select-templateParams-tool":
			templates[i].Description = "Select table tool with template parameters"
		case "select-templateParams-combined-tool":
			templates[i].Description = "Select table tool with combined template parameters"
		case "select-fields-templateParams-tool":
			templates[i].Description = "Select specific fields tool with template parameters"
			templates[i].InputSchema = map[string]any{
				"type":       "object",
				"properties": map[string]any{"tableName": map[string]any{"type": "string", "description": "some description"}},
				"required":   []any{"tableName"},
			}
		case "select-filter-templateParams-combined-tool":
			templates[i].Description = "Select table tool with filter template parameters"
			properties := templates[i].InputSchema["properties"].(map[string]any)
			properties["name"] = map[string]any{"type": "string", "description": "the name to filter by"}
		}
	}
	return append(expected, templates...)
}
