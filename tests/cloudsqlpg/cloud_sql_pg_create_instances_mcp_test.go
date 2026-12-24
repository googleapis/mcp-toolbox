// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudsqlpg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestCreateInstanceMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	toolsFile := getCreateInstanceToolsConfig()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %v", err)
	}

	description := "Creates a Postgres instance using `Production` and `Development` presets. For the `Development` template, it chooses a 2 vCPU, 16 GiB RAM, 100 GiB SSD configuration with Non-HA/zonal availability. For the `Production` template, it chooses an 8 vCPU, 64 GiB RAM, 250 GiB SSD configuration with HA/regional availability. The Enterprise Plus edition is used in both cases. The default database version is `POSTGRES_17`. The agent should ask the user if they want to use a different version."
	inputSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"databaseVersion": map[string]any{
				"type":        "string",
				"description": "The database version for Postgres. If not specified, defaults to the latest available version (e.g., POSTGRES_17).",
				"default":     "POSTGRES_17",
			},
			"editionPreset": map[string]any{
				"type":        "string",
				"description": "The edition of the instance. Can be `Production` or `Development`. This determines the default machine type and availability. Defaults to `Development`.",
				"default":     "Development",
			},
			"name": map[string]any{
				"type":        "string",
				"description": "The name of the instance",
			},
			"project": map[string]any{
				"type":        "string",
				"description": "The project ID",
			},
			"rootPassword": map[string]any{
				"type":        "string",
				"description": "The root password for the instance",
			},
		},
		"required": []any{"project", "name", "rootPassword"},
	}

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        "create-instance-prod",
			Description: description,
			InputSchema: inputSchema,
		},
		{
			Name:        "create-instance-dev",
			Description: description,
			InputSchema: inputSchema,
		},
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestCreateInstanceMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	server := httptest.NewServer(&masterHandler{t: t})
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse server URL: %v", err)
	}

	originalTransport := http.DefaultClient.Transport
	if originalTransport == nil {
		originalTransport = http.DefaultTransport
	}
	http.DefaultClient.Transport = &createInstanceTransport{
		transport: originalTransport,
		url:       serverURL,
	}
	t.Cleanup(func() {
		http.DefaultClient.Transport = originalTransport
	})

	toolsFile := getCreateInstanceToolsConfig()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %v", err)
	}

	tcs := []struct {
		name        string
		toolName    string
		args        map[string]any
		want        map[string]any
		wantErr     string
		expectError bool
	}{
		{
			name:     "successful creation - production",
			toolName: "create-instance-prod",
			args: map[string]any{
				"project":         "p1",
				"name":            "instance1",
				"databaseVersion": "POSTGRES_15",
				"rootPassword":    "password123",
				"editionPreset":   "Production",
			},
			want: map[string]any{"name": "op1", "status": "PENDING"},
		},
		{
			name:     "successful creation - development",
			toolName: "create-instance-dev",
			args: map[string]any{
				"project":       "p2",
				"name":          "instance2",
				"rootPassword":  "password456",
				"editionPreset": "Development",
			},
			want: map[string]any{"name": "op2", "status": "RUNNING"},
		},
		{
			name:        "missing required parameter",
			toolName:    "create-instance-prod",
			args:        map[string]any{"name": "instance1"},
			wantErr:     `parameter "project" is required`,
			expectError: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.args, nil)
			if err != nil {
				t.Fatalf("native error executing %s: %v", tc.toolName, err)
			}
			if statusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d", statusCode)
			}

			if tc.expectError {
				tests.AssertMCPError(t, mcpResp, tc.wantErr)
				return
			}

			if mcpResp.Result.IsError {
				t.Fatalf("expected success, got error result: %v", mcpResp.Result)
			}
			if len(mcpResp.Result.Content) == 0 {
				t.Fatalf("expected non-empty MCP content for %s", tc.toolName)
			}

			var got map[string]any
			if err := json.Unmarshal([]byte(mcpResp.Result.Content[0].Text), &got); err != nil {
				t.Fatalf("failed to unmarshal result: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("unexpected result (-want +got):\n%s", diff)
			}
		})
	}
}
