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

package mindsdb

import (
	"context"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/tests"
)

func TestMindsDBMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	toolsFile := setupMindsDBTest(t, ctx)
	startMindsDBServer(t, ctx, toolsFile, withMCPExec())

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, getMindsDBMCPExpectedTools())
	})
}

func TestMindsDBMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	toolsFile := setupMindsDBTest(t, ctx)
	startMindsDBServer(t, ctx, toolsFile, withMCPExec())

	tests.RunToolInvokeTest(t, mindsDBSelect1Want,
		tests.DisableArrayTest(), // MindsDB doesn't support array parameters
		tests.WithMCP(),
	)

	runMindsDBTests(t, withMCPExec())
}

// getMindsDBMCPExpectedTools returns the MCP manifests for the tools loaded by
// getMindsDBToolsConfig, built from tests.GetBaseMCPExpectedTools() and
// tests.GetExecuteSQLMCPExpectedTools() with MindsDB-specific overrides.
// my-secure-tool is not listed because tools with secure parameters are
// excluded from tools/list in this protocol version.
func getMindsDBMCPExpectedTools() []tests.MCPToolManifest {
	expected := tests.GetBaseMCPExpectedTools()
	expected = append(expected, tests.GetExecuteSQLMCPExpectedTools()...)
	for i := range expected {
		switch expected[i].Name {
		case "my-array-tool":
			expected[i].InputSchema = map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}}
		case "my-auth-exec-sql-tool":
			expected[i].Description = "Tool to execute sql with auth"
		}
	}
	return expected
}
