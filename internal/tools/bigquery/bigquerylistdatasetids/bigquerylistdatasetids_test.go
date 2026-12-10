// Copyright 2025 Google LLC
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

package bigquerylistdatasetids_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bigqueryapi "cloud.google.com/go/bigquery"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerycommon"
	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerylistdatasetids"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	bigqueryrestapi "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"
)

func TestParseFromYamlBigQueryListDatasetIds(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
            kind: tool
            name: example_tool
            type: bigquery-list-dataset-ids
            source: my-instance
            description: some description
            `,
			want: server.ToolConfigs{
				"example_tool": bigquerylistdatasetids.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "bigquery-list-dataset-ids",
					Source: "my-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

// newFakeDatasetsClient returns a *bigqueryapi.Client pointed at an httptest server
// that serves the supplied dataset IDs from the BigQuery /datasets endpoint.
func newFakeDatasetsClient(t *testing.T, datasetIDs []string) *bigqueryapi.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var list []*bigqueryrestapi.DatasetListDatasets
		for _, id := range datasetIDs {
			list = append(list, &bigqueryrestapi.DatasetListDatasets{
				DatasetReference: &bigqueryrestapi.DatasetReference{
					ProjectId: "test-project",
					DatasetId: id,
				},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&bigqueryrestapi.DatasetList{Datasets: list})
	}))
	t.Cleanup(srv.Close)

	client, err := bigqueryapi.NewClient(context.Background(), "test-project",
		option.WithEndpoint(srv.URL),
		option.WithoutAuthentication(),
	)
	if err != nil {
		t.Fatalf("failed to create fake BigQuery client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestInvokeBoundsResultWithLimitAndPrefix(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create context with logger: %v", err)
	}
	allIDs := []string{"analytics_a", "analytics_b", "reporting_a", "reporting_b", "staging"}

	cfg := bigquerylistdatasetids.Config{
		ConfigBase: tools.ConfigBase{Name: "list_ds", Description: "desc"},
		Type:       "bigquery-list-dataset-ids",
		Source:     "my-bq",
	}
	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	source := &bigquerycommon.MockSource{
		Project: "test-project",
		Client:  newFakeDatasetsClient(t, allIDs),
	}
	params, err := tool.GetParameters(source)
	if err != nil {
		t.Fatalf("GetParameters failed: %v", err)
	}

	tcs := []struct {
		name string
		raw  map[string]any
		want []any
	}{
		{
			name: "default returns every dataset",
			raw:  map[string]any{},
			want: []any{"analytics_a", "analytics_b", "reporting_a", "reporting_b", "staging"},
		},
		{
			name: "limit truncates result set",
			raw:  map[string]any{"limit": 2},
			want: []any{"analytics_a", "analytics_b"},
		},
		{
			name: "prefix filters dataset ids",
			raw:  map[string]any{"prefix": "reporting_"},
			want: []any{"reporting_a", "reporting_b"},
		},
		{
			name: "prefix and limit combine",
			raw:  map[string]any{"prefix": "reporting_", "limit": 1},
			want: []any{"reporting_a"},
		},
		{
			name: "prefix matching nothing returns empty slice",
			raw:  map[string]any{"prefix": "does-not-exist"},
			want: []any{},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parameters.ParseParams(params, tc.raw, nil)
			if err != nil {
				t.Fatalf("ParseParams failed: %v", err)
			}
			got, toolErr := tool.Invoke(ctx, source, parsed, "")
			if toolErr != nil {
				t.Fatalf("Invoke returned error: %v", toolErr)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("Invoke result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestInvokeAllowedDatasetsWithLimitAndPrefix(t *testing.T) {
	cfg := bigquerylistdatasetids.Config{
		ConfigBase: tools.ConfigBase{Name: "list_ds", Description: "desc"},
		Type:       "bigquery-list-dataset-ids",
		Source:     "my-bq",
	}
	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	source := &bigquerycommon.MockSource{
		Project: "test-project",
		AllowedDatasets: []string{
			"test-project.analytics_a",
			"test-project.analytics_b",
			"test-project.reporting_a",
		},
	}
	params, err := tool.GetParameters(source)
	if err != nil {
		t.Fatalf("GetParameters failed: %v", err)
	}

	tcs := []struct {
		name string
		raw  map[string]any
		want []string
	}{
		{
			name: "default returns full allowedDatasets slice",
			raw:  map[string]any{},
			want: []string{"test-project.analytics_a", "test-project.analytics_b", "test-project.reporting_a"},
		},
		{
			name: "limit bounds allowedDatasets",
			raw:  map[string]any{"limit": 2},
			want: []string{"test-project.analytics_a", "test-project.analytics_b"},
		},
		{
			name: "prefix matches dataset id part",
			raw:  map[string]any{"prefix": "reporting_"},
			want: []string{"test-project.reporting_a"},
		},
		{
			name: "prefix matches project.dataset",
			raw:  map[string]any{"prefix": "test-project.analytics_", "limit": 1},
			want: []string{"test-project.analytics_a"},
		},
		{
			name: "prefix matching nothing returns empty slice",
			raw:  map[string]any{"prefix": "nonexistent"},
			want: []string{},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parameters.ParseParams(params, tc.raw, nil)
			if err != nil {
				t.Fatalf("ParseParams failed: %v", err)
			}
			got, toolErr := tool.Invoke(context.Background(), source, parsed, "")
			if toolErr != nil {
				t.Fatalf("Invoke returned error: %v", toolErr)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("Invoke result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestInvokeRejectsNegativeLimit(t *testing.T) {
	cfg := bigquerylistdatasetids.Config{
		ConfigBase: tools.ConfigBase{Name: "list_ds", Description: "desc"},
		Type:       "bigquery-list-dataset-ids",
		Source:     "my-bq",
	}
	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	source := &bigquerycommon.MockSource{Project: "test-project"}
	params, err := tool.GetParameters(source)
	if err != nil {
		t.Fatalf("GetParameters failed: %v", err)
	}
	parsed, err := parameters.ParseParams(params, map[string]any{"limit": -1}, nil)
	if err != nil {
		t.Fatalf("ParseParams failed: %v", err)
	}
	_, toolErr := tool.Invoke(context.Background(), source, parsed, "")
	if toolErr == nil {
		t.Fatal("expected error for negative limit, got nil")
	}
	if !strings.Contains(toolErr.Error(), "must be >= 0") {
		t.Fatalf("expected error mentioning 'must be >= 0', got: %v", toolErr)
	}
}
