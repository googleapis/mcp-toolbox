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

//go:build integration

package cloudsqlmssql

import (
	"context"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestCloudSQLMSSQLConnectGCEMCPListTools(t *testing.T) {
	_ = getMssqlConnectGCEParams(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cmd, cleanup, err := tests.StartCmd(ctx, getMssqlConnectGCEToolsConfig())
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	inputSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"instance_connection_name": map[string]any{
				"type":        "string",
				"description": "Cloud SQL instance connection name in the format: project:region:instance",
			},
			"vm_name": map[string]any{
				"type":        "string",
				"description": "Name of the GCE VM instance to connect from",
			},
			"vm_zone": map[string]any{
				"type":        "string",
				"description": "Zone of the VM (optional - will auto-discover if not provided)",
				"default":     "",
			},
			"database_name": map[string]any{
				"type":        "string",
				"description": "Database name to connect to (optional - defaults to the engine's conventional default: 'postgres', 'mysql', or 'master')",
				"default":     "",
			},
			"language": map[string]any{
				"type":        "string",
				"description": "Programming language for code snippet generation: python, nodejs, java, go (optional)",
				"default":     "",
			},
		},
		"required": []any{"instance_connection_name", "vm_name"},
	}

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        "connect_to_gce",
			Description: "Integration test: Connect SQL Server to GCE VM",
			InputSchema: inputSchema,
		},
		{
			Name:        "connect_to_gce_with_language",
			Description: "Integration test: SQL Server → GCE with python snippet",
			InputSchema: inputSchema,
		},
	}

	tests.RunMCPToolsListMethod(t, expectedTools)
}

func TestCloudSQLMSSQLConnectGCEMCPCallTools(t *testing.T) {
	baseParams := getMssqlConnectGCEParams(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cmd, cleanup, err := tests.StartCmd(ctx, getMssqlConnectGCEToolsConfig())
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	cases := []struct {
		name     string
		toolName string
		params   map[string]any
	}{
		{
			name:     "invoke without language",
			toolName: "connect_to_gce",
			params:   baseParams,
		},
		{
			name:     "invoke with python snippet",
			toolName: "connect_to_gce_with_language",
			params:   mergeMssqlConnectGCEParams(baseParams, map[string]any{"language": "python"}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.params, nil)
			if err != nil {
				t.Fatalf("native error executing %s: %v", tc.toolName, err)
			}
			if statusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d", statusCode)
			}
			if mcpResp.Error != nil {
				t.Fatalf("unexpected MCP error: %+v", mcpResp.Error)
			}
			if mcpResp.Result.IsError {
				t.Fatalf("expected success, got error result: %+v", mcpResp.Result)
			}
			if len(mcpResp.Result.Content) == 0 || mcpResp.Result.Content[0].Text == "" {
				t.Fatalf("empty result content: %+v", mcpResp.Result)
			}
		})
	}
}
