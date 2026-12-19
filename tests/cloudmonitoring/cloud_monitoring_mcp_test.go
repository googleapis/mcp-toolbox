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

package cloudmonitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

var (
	CloudMonitoringSourceType = "cloud-monitoring"
	CloudMonitoringToolType   = "cloud-monitoring-query-prometheus"
	CloudMonitoringProject    = os.Getenv("CLOUD_MONITORING_PROJECT")
)

const (
	queryPrometheusToolName = "query-prometheus"
	queryPrometheusToolDesc = "Query Prometheus metrics in Cloud Monitoring."
)

func getCloudMonitoringVars(t *testing.T) map[string]any {
	t.Helper()
	if CloudMonitoringProject == "" {
		t.Fatal("'CLOUD_MONITORING_PROJECT' not set")
	}
	// The source authenticates with Application Default Credentials.
	return map[string]any{
		"type": CloudMonitoringSourceType,
	}
}

// setupCloudMonitoringMCPServer starts a Toolbox server serving the Cloud
// Monitoring tool over the MCP endpoint. The server is stopped via t.Cleanup.
func setupCloudMonitoringMCPServer(t *testing.T, ctx context.Context) {
	t.Helper()

	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-monitoring-instance": getCloudMonitoringVars(t),
		},
		"tools": map[string]any{
			queryPrometheusToolName: map[string]any{
				"type":        CloudMonitoringToolType,
				"source":      "my-monitoring-instance",
				"description": queryPrometheusToolDesc,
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

func TestCloudMonitoringMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	setupCloudMonitoringMCPServer(t, ctx)

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        queryPrometheusToolName,
			Description: queryPrometheusToolDesc,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": map[string]any{
						"type":        "string",
						"description": "The Id of the Google Cloud project.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "The promql query to execute.",
					},
				},
				"required": []any{"projectId", "query"},
			},
		},
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestCloudMonitoringMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	setupCloudMonitoringMCPServer(t, ctx)

	t.Run("query returns a successful prometheus response", func(t *testing.T) {
		statusCode, resp, err := tests.InvokeMCPTool(t, queryPrometheusToolName, map[string]any{
			"projectId": CloudMonitoringProject,
			"query":     "up",
		}, nil)
		if err != nil {
			t.Fatalf("native error executing %s: %s", queryPrometheusToolName, err)
		}
		if statusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", statusCode)
		}
		if resp.Error != nil {
			t.Fatalf("unexpected JSON-RPC error: %+v", resp.Error)
		}
		if resp.Result.IsError {
			t.Fatalf("%s returned error result: %+v", queryPrometheusToolName, resp.Result)
		}
		if len(resp.Result.Content) != 1 || resp.Result.Content[0].Type != "text" {
			t.Fatalf("unexpected content: %+v", resp.Result.Content)
		}

		// The time series returned depend on the project, so only the
		// Prometheus envelope is asserted.
		var got struct {
			Status string `json:"status"`
			Data   struct {
				ResultType string `json:"resultType"`
				Result     []any  `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &got); err != nil {
			t.Fatalf("error parsing query result %q: %s", resp.Result.Content[0].Text, err)
		}
		if got.Status != "success" {
			t.Errorf("status = %q, want %q", got.Status, "success")
		}
		if got.Data.ResultType != "vector" {
			t.Errorf("data.resultType = %q, want %q", got.Data.ResultType, "vector")
		}
	})

	errorCases := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{
			name:    "invalid promql query",
			args:    map[string]any{"projectId": CloudMonitoringProject, "query": "up{"},
			wantErr: "request failed",
		},
		{
			name:    "invalid project id",
			args:    map[string]any{"projectId": "../invalid", "query": "up"},
			wantErr: "invalid projectId",
		},
		{
			name:    "missing required query parameter",
			args:    map[string]any{"projectId": CloudMonitoringProject},
			wantErr: `parameter "query" is required`,
		},
		{
			name:    "missing required projectId parameter",
			args:    map[string]any{"query": "up"},
			wantErr: `parameter "projectId" is required`,
		},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, resp, err := tests.InvokeMCPTool(t, queryPrometheusToolName, tc.args, nil)
			if err != nil {
				t.Fatalf("native error executing %s: %s", queryPrometheusToolName, err)
			}
			if statusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d", statusCode)
			}
			tests.AssertMCPError(t, resp, tc.wantErr)
		})
	}
}
