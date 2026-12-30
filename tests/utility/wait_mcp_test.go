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

package utility

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

const (
	waitToolName = "my-wait-for-tool"
	waitToolDesc = "Wait for a specified duration."
)

func setupWaitMCPServer(t *testing.T, ctx context.Context) {
	t.Helper()

	toolsFile := map[string]any{
		"tools": map[string]any{
			waitToolName: map[string]any{
				"type":        "wait",
				"description": waitToolDesc,
				"timeout":     "30s",
			},
		},
	}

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
}

func TestWaitMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	setupWaitMCPServer(t, ctx)

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        waitToolName,
			Description: waitToolDesc,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"duration": map[string]any{
						"type":        "string",
						"description": "The duration to wait for, specified as a string with a unit (e.g., '500ms', '10s'). Must be positive and at most 30s.",
					},
				},
				"required": []any{"duration"},
			},
		},
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestWaitMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	setupWaitMCPServer(t, ctx)

	invokeTcs := []struct {
		name      string
		arguments map[string]any
		want      string
		isErr     bool
	}{
		{
			name:      "invoke my-wait-for-tool",
			arguments: map[string]any{"duration": "1s"},
			want:      "Wait for 1s completed successfully.",
		},
		{
			name:      "invoke my-wait-for-tool with invalid duration",
			arguments: map[string]any{"duration": "invalid"},
			want:      "invalid duration format",
			isErr:     true,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, resp, err := tests.InvokeMCPTool(t, waitToolName, tc.arguments, nil)
			if err != nil {
				t.Fatalf("unable to invoke tool: %s", err)
			}
			if statusCode != http.StatusOK {
				t.Fatalf("response status code is not 200, got %d", statusCode)
			}
			if resp.Error != nil {
				t.Fatalf("unexpected MCP protocol error: %v", resp.Error)
			}
			if resp.Result.IsError != tc.isErr {
				t.Fatalf("unexpected isError: got %t, want %t (result: %+v)", resp.Result.IsError, tc.isErr, resp.Result.Content)
			}
			if len(resp.Result.Content) == 0 {
				t.Fatalf("result has no content")
			}
			if got := resp.Result.Content[0].Text; !strings.Contains(got, tc.want) {
				t.Fatalf("unexpected result: got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
