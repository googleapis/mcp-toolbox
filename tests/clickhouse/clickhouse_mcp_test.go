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

package clickhouse

import (
	"context"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/tests"
)

func TestClickHouseMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, toolsFile := setupClickHouseToolsTest(t, ctx)
	startClickHouseServer(t, ctx, toolsFile, withMCPExec())

	expectedTools := tests.GetBaseMCPExpectedTools()
	expectedTools = append(expectedTools, getClickHouseExecuteSQLMCPExpectedTools()...)
	expectedTools = append(expectedTools, getClickHouseTemplateParamMCPExpectedTools()...)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

// TestClickHouseMCPCallTool runs all ClickHouse tool invocation suites over
// MCP as subtests so each subtest cleanly stops its toolbox server before the
// next starts on port 5000.
func TestClickHouseMCPCallTool(t *testing.T) {
	t.Run("shared tools", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		tableNameTemplateParam, toolsFile := setupClickHouseToolsTest(t, ctx)
		startClickHouseServer(t, ctx, toolsFile, withMCPExec())

		select1Want, mcpSelect1Want, mcpMyFailToolWant, createTableStatement, nilIdWant := getClickHouseWants()

		tests.RunToolInvokeTest(t, select1Want, tests.WithMCP(), tests.WithMyToolById4Want(nilIdWant))
		tests.RunExecuteSqlToolInvokeTest(t, createTableStatement, select1Want, tests.WithMCPSql())
		tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
		tests.RunToolInvokeWithTemplateParameters(t, tableNameTemplateParam, tests.WithMCPTemplate())
	})

	t.Run("clickhouse-sql tool", func(t *testing.T) {
		runClickHouseSQLToolTest(t, withMCPExec())
	})

	t.Run("clickhouse-execute-sql tool", func(t *testing.T) {
		runClickHouseExecuteSQLToolTest(t, withMCPExec())
	})

	t.Run("edge cases", func(t *testing.T) {
		runClickHouseEdgeCasesTest(t, withMCPExec())
	})

	t.Run("clickhouse-list-databases tool", func(t *testing.T) {
		runClickHouseListDatabasesToolTest(t, withMCPExec())
	})

	t.Run("clickhouse-list-tables tool", func(t *testing.T) {
		runClickHouseListTablesToolTest(t, withMCPExec())
	})
}

// getClickHouseExecuteSQLMCPExpectedTools returns the MCP manifests for the
// tools loaded by addClickHouseExecuteSqlConfig, starting from
// tests.GetExecuteSQLMCPExpectedTools() and applying ClickHouse-specific
// schema differences.
func getClickHouseExecuteSQLMCPExpectedTools() []tests.MCPToolManifest {
	expected := tests.GetExecuteSQLMCPExpectedTools()
	for i := range expected {
		props := expected[i].InputSchema["properties"].(map[string]any)
		props["sql"].(map[string]any)["description"] = "The SQL statement to execute."
		props["params"] = map[string]any{
			"type": "object",
			"description": "Optional query parameters for {name:Type} placeholders in the SQL statement, by name. ClickHouse binds them " +
				"on the server. Each value is a string in ClickHouse's text format for its type (e.g. \"42\", " +
				"\"2024-01-31\", \"['a','b']\").",
			"additionalProperties": map[string]any{"type": "string"},
		}
	}
	return expected
}

// getClickHouseTemplateParamMCPExpectedTools returns the MCP manifests for the
// ClickHouse-specific template parameter tools loaded by
// addClickHouseTemplateParamConfig, starting from
// tests.GetTemplateParamMCPExpectedTools() and applying ClickHouse-specific
// overrides.
func getClickHouseTemplateParamMCPExpectedTools() []tests.MCPToolManifest {
	expected := tests.GetTemplateParamMCPExpectedTools()
	for i := range expected {
		switch expected[i].Name {
		case "insert-table-templateParams-tool":
			expected[i].Description = "Insert table tool with template parameters"
		case "select-templateParams-tool":
			expected[i].Description = "Select table tool with template parameters"
		case "select-templateParams-combined-tool":
			expected[i].Description = "Select table tool with combined template parameters"
		case "select-fields-templateParams-tool":
			expected[i].Description = "Select specific fields tool with template parameters"
			props := expected[i].InputSchema["properties"].(map[string]any)
			delete(props, "fields")
			expected[i].InputSchema["required"] = []any{"tableName"}
		case "select-filter-templateParams-combined-tool":
			expected[i].Description = "Select table tool with filter template parameters"
			props := expected[i].InputSchema["properties"].(map[string]any)
			props["name"].(map[string]any)["description"] = "the name to filter by"
		}
	}
	return expected
}
