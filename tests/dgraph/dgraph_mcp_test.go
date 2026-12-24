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

package dgraph

import (
	"context"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/tests"
)

func TestDgraphMCP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	t.Cleanup(cancel)

	setupDgraphTest(t, ctx)

	t.Run("ListTools", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, []tests.MCPToolManifest{{
			Name:        "my-simple-dql-tool",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}},
		}, {
			Name:        "my-mutation-tool",
			Description: "Tool to insert a node.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Name of the node.",
					},
				},
				"required": []any{"name"},
			},
		}})
	})

	t.Run("CallTools", func(t *testing.T) {
		tests.RunToolInvokeSimpleTest(t, "my-simple-dql-tool", `{"result":[{"constant":1}]}`, tests.WithMCPExec())
		tests.RunToolInvokeParametersTest(t, "my-mutation-tool", []byte(`{"name": "Alice"}`), `"code":"Success"`, tests.WithMCPExec())
	})
}
