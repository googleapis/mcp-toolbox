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
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestDgraphMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()

	useDgraph(ctx, t)
	sourceConfig := getDgraphVars(t)

	toolsFile := map[string]any{
		"sources": map[string]any{
			"dgraph-db": sourceConfig,
		},
		"tools": map[string]any{
			"my-simple-dql-tool": map[string]any{
				"type":        "dgraph-dql",
				"source":      "dgraph-db",
				"description": "Simple tool to test end to end functionality.",
				"statement":   "{result(func: uid(0x0)) {constant: math(1)}}",
				"isQuery":     true,
				"timeout":     "20s",
				"parameters":  []any{},
			},
			"my-mutation-tool": map[string]any{
				"type":        "dgraph-dql",
				"source":      "dgraph-db",
				"description": "Tool to insert a node.",
				"statement":   "{ set { _:a <name> $name . } }",
				"isQuery":     false,
				"timeout":     "20s",
				"parameters": []any{
					map[string]any{"name": "name", "type": "string", "description": "Name of the node."},
				},
			},
		},
	}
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

	expectedTools := []tests.MCPToolManifest{{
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
	}}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestDgraphMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()

	useDgraph(ctx, t)
	sourceConfig := getDgraphVars(t)

	toolsFile := map[string]any{
		"sources": map[string]any{
			"dgraph-db": sourceConfig,
		},
		"tools": map[string]any{
			"my-simple-dql-tool": map[string]any{
				"type":        "dgraph-dql",
				"source":      "dgraph-db",
				"description": "Simple tool to test end to end functionality.",
				"statement":   "{result(func: uid(0x0)) {constant: math(1)}}",
				"isQuery":     true,
				"timeout":     "20s",
				"parameters":  []any{},
			},
			"my-mutation-tool": map[string]any{
				"type":        "dgraph-dql",
				"source":      "dgraph-db",
				"description": "Tool to insert a node.",
				"statement":   "{ set { _:a <name> $name . } }",
				"isQuery":     false,
				"timeout":     "20s",
				"parameters": []any{
					map[string]any{"name": "name", "type": "string", "description": "Name of the node."},
				},
			},
		},
	}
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

	tests.RunToolInvokeSimpleTest(t, "my-simple-dql-tool", `{"result":[{"constant":1}]}`, tests.WithMCPExec())
	tests.RunToolInvokeParametersTest(t, "my-mutation-tool", []byte(`{"name": "Alice"}`), `"code":"Success"`, tests.WithMCPExec())
}
