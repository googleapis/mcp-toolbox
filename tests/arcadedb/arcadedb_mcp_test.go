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

package arcadedb

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestArcadeDBMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	setupArcadeDBInstance(ctx, t)

	cmd, cleanup, err := tests.StartCmd(ctx, getArcadeDBToolsConfig(t))
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        "my-execute-cypher",
			Description: "Execute Cypher against ArcadeDB.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"cypher":  map[string]any{"description": "The cypher to execute.", "type": "string"},
					"dry_run": map[string]any{"default": false, "description": "If set to true, the query will be validated and information about the execution will be returned without running the query. Defaults to false.", "type": "boolean"},
					"params":  map[string]any{"additionalProperties": true, "default": map[string]any{}, "description": "Optional query parameters to use with the cypher statement.", "type": "object"},
				},
				"required": []any{"cypher"},
			},
		},
		{
			Name:        "my-execute-sql",
			Description: "Execute SQL against ArcadeDB.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run": map[string]any{"default": false, "description": "If set to true, the SQL will be validated and execution plan metadata will be returned without running it. Defaults to false.", "type": "boolean"},
					"params":  map[string]any{"additionalProperties": true, "default": map[string]any{}, "description": "Optional query parameters to use with the SQL statement.", "type": "object"},
					"sql":     map[string]any{"description": "The SQL statement to execute.", "type": "string"},
				},
				"required": []any{"sql"},
			},
		},
		{
			Name:        "my-readonly-cypher",
			Description: "Read-only Cypher against ArcadeDB.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"cypher":  map[string]any{"description": "The cypher to execute.", "type": "string"},
					"dry_run": map[string]any{"default": false, "description": "If set to true, the query will be validated and information about the execution will be returned without running the query. Defaults to false.", "type": "boolean"},
					"params":  map[string]any{"additionalProperties": true, "default": map[string]any{}, "description": "Optional query parameters to use with the cypher statement.", "type": "object"},
				},
				"required": []any{"cypher"},
			},
		},
		{
			Name:        "my-readonly-sql",
			Description: "Read-only SQL against ArcadeDB.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dry_run": map[string]any{"default": false, "description": "If set to true, the SQL will be validated and execution plan metadata will be returned without running it. Defaults to false.", "type": "boolean"},
					"params":  map[string]any{"additionalProperties": true, "default": map[string]any{}, "description": "Optional query parameters to use with the SQL statement.", "type": "object"},
					"sql":     map[string]any{"description": "The SQL statement to execute.", "type": "string"},
				},
				"required": []any{"sql"},
			},
		},
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestArcadeDBMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	setupArcadeDBInstance(ctx, t)

	cmd, cleanup, err := tests.StartCmd(ctx, getArcadeDBToolsConfig(t))
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	t.Cleanup(func() { teardownFixtures(t) })
	seedFixtures(t)

	runArcadeDBInvokeTests(t, ctx, withMCPExec())
}
