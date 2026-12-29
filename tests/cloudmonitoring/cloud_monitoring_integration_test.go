// Copyright 2025 Google LLC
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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudmonitoring"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

type mockCloudMonitoringSource struct {
	baseURL string
	client  *http.Client
}

func (m *mockCloudMonitoringSource) SourceType() string { return "cloud-monitoring" }
func (m *mockCloudMonitoringSource) ToConfig() sources.SourceConfig {
	return nil
}
func (m *mockCloudMonitoringSource) IsReadOnly() bool     { return false }
func (m *mockCloudMonitoringSource) Client() *http.Client { return m.client }
func (m *mockCloudMonitoringSource) RunQuery(projectID, query string) (any, error) {
	reqURL := fmt.Sprintf("%s/v1/projects/%s/location/global/prometheus/api/v1/query?query=%s", m.baseURL, projectID, url.QueryEscape(query))
	resp, err := m.client.Get(reqURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d: %s", resp.StatusCode, string(body))
	}
	var res any
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	return res, nil
}

func newTestTool(t *testing.T, ctx context.Context, toolType string) cloudmonitoring.Tool {
	t.Helper()
	cfg := cloudmonitoring.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test-cloudmonitoring",
			Description: "Test Cloudmonitoring Tool",
		},
		Type:   toolType,
		Source: "test-source",
	}
	toolIface, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	return toolIface.(cloudmonitoring.Tool)
}

func TestTool_Invoke(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Mock the monitoring server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/test-project/location/global/prometheus/api/v1/query" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		query := r.URL.Query().Get("query")
		if query != "up" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}))
	defer server.Close()

	// Create a new observability tool and mock source
	tool := newTestTool(t, ctx, "cloud-monitoring-query-prometheus")
	src := &mockCloudMonitoringSource{baseURL: server.URL, client: server.Client()}

	// Define the test parameters
	params := parameters.ParamValues{
		{Name: "projectId", Value: "test-project"},
		{Name: "query", Value: "up"},
	}

	// Invoke the tool
	result, err := tool.Invoke(ctx, src, params, "")
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}

	// Check the result
	expected := map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "vector",
			"result":     []any{},
		},
	}
	if diff := cmp.Diff(expected, result); diff != "" {
		t.Errorf("Invoke() result mismatch (-want +got):\n%s", diff)
	}
}

func TestTool_Invoke_Error(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Mock the monitoring server to return an error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
	defer server.Close()

	// Create a new observability tool and mock source
	tool := newTestTool(t, ctx, "cloud-monitoring-query-prometheus")
	src := &mockCloudMonitoringSource{baseURL: server.URL, client: server.Client()}

	// Define the test parameters
	params := parameters.ParamValues{
		{Name: "projectId", Value: "test-project"},
		{Name: "query", Value: "up"},
	}

	// Invoke the tool
	_, err := tool.Invoke(ctx, src, params, "")
	if err == nil {
		t.Fatal("Invoke() error = nil, want error")
	}
}
