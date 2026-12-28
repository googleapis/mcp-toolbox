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
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

const (
	cloudMonitoringSourceType = "cloud-monitoring"
	cloudMonitoringToolType   = "cloud-monitoring-query-prometheus"
	cloudMonitoringProject    = "test-project"
	queryPrometheusToolName   = "query-prometheus"
	queryPrometheusToolDesc   = "Query Prometheus metrics in Cloud Monitoring."
)

type cloudMonitoringTransport struct {
	transport http.RoundTripper
	url       *url.URL
}

func (t *cloudMonitoringTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "monitoring.googleapis.com" {
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = t.url.Scheme
		cloned.URL.Host = t.url.Host
		return t.transport.RoundTrip(cloned)
	}
	return t.transport.RoundTrip(req)
}

func getCloudMonitoringToolsConfig() map[string]any {
	return map[string]any{
		"sources": map[string]any{
			"my-monitoring-instance": map[string]any{
				"type":           cloudMonitoringSourceType,
				"useClientOAuth": true,
			},
		},
		"tools": map[string]any{
			queryPrometheusToolName: map[string]any{
				"type":        cloudMonitoringToolType,
				"source":      "my-monitoring-instance",
				"description": queryPrometheusToolDesc,
			},
		},
	}
}

func TestCloudMonitoringMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	toolsFile := getCloudMonitoringToolsConfig()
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

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != fmt.Sprintf("/v1/projects/%s/location/global/prometheus/api/v1/query", cloudMonitoringProject) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("query") != "up" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}))
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse server URL: %v", err)
	}

	originalTransport := http.DefaultTransport
	http.DefaultTransport = &cloudMonitoringTransport{
		transport: originalTransport,
		url:       serverURL,
	}
	t.Cleanup(func() {
		http.DefaultTransport = originalTransport
	})

	toolsFile := getCloudMonitoringToolsConfig()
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

	t.Run("query returns a successful prometheus response", func(t *testing.T) {
		statusCode, resp, err := tests.InvokeMCPTool(t, queryPrometheusToolName, map[string]any{
			"projectId": cloudMonitoringProject,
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
			args:    map[string]any{"projectId": cloudMonitoringProject, "query": "up{"},
			wantErr: "request failed",
		},
		{
			name:    "invalid project id",
			args:    map[string]any{"projectId": "../invalid", "query": "up"},
			wantErr: "invalid projectId",
		},
		{
			name:    "missing required query parameter",
			args:    map[string]any{"projectId": cloudMonitoringProject},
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
