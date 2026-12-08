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

package bigqueryconversationalanalytics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	bigqueryapi "cloud.google.com/go/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"golang.org/x/oauth2"
)

type fakeBQSource struct {
	sources.Source
	projectID    string
	location     string
	quotaProject string
}

func (f *fakeBQSource) BigQueryClient() *bigqueryapi.Client { return nil }
func (f *fakeBQSource) BigQueryTokenSourceWithScope(ctx context.Context, scopes []string) (oauth2.TokenSource, error) {
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "fake-token"}), nil
}
func (f *fakeBQSource) BigQueryProject() string                           { return f.projectID }
func (f *fakeBQSource) BigQueryLocation() string                          { return f.location }
func (f *fakeBQSource) BigQueryQuotaProject() string                      { return f.quotaProject }
func (f *fakeBQSource) GetMaxQueryResultRows() int                        { return 50 }
func (f *fakeBQSource) UseClientAuthorization() bool                      { return false }
func (f *fakeBQSource) GetAuthTokenHeaderName() string                    { return "" }
func (f *fakeBQSource) IsDatasetAllowed(projectID, datasetID string) bool { return true }
func (f *fakeBQSource) BigQueryAllowedDatasets() []string                 { return nil }

func TestInvokeSendsToolAPIClientHeader(t *testing.T) {
	t.Parallel()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create logger context: %v", err)
	}

	cfg := Config{
		ConfigBase: tools.ConfigBase{
			Name:        "bq_ca",
			Description: "BigQuery conversational analytics tool",
		},
		Type:   resourceType,
		Source: "my-bq-source",
	}
	tl, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}
	baseTool := tl.(Tool)

	tests := []struct {
		name         string
		quotaProject string
	}{
		{name: "without quota project", quotaProject: ""},
		{name: "with quota project", quotaProject: "my-quota-proj"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var (
				mu              sync.Mutex
				gotAPIClient    string
				gotUserProject  string
				hasUserProject  bool
				gotClientIDEnum string
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var payload struct {
					ClientIdEnum string `json:"clientIdEnum"`
				}
				_ = json.Unmarshal(raw, &payload)

				mu.Lock()
				gotAPIClient = r.Header.Get("X-Goog-API-Client")
				gotUserProject = r.Header.Get("X-Goog-User-Project")
				hasUserProject = len(r.Header.Values("X-Goog-User-Project")) > 0
				gotClientIDEnum = payload.ClientIdEnum
				mu.Unlock()

				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[{"systemMessage":{"text":{"parts":["ok"]}}}]`))
			}))
			defer srv.Close()

			tool := baseTool
			tool.endpoint = srv.URL
			tool.httpClient = srv.Client()

			src := &fakeBQSource{
				projectID:    "test-proj",
				location:     "us",
				quotaProject: tc.quotaProject,
			}
			params := parameters.ParamValues{
				{Name: "user_query_with_context", Value: "How many rows?"},
				{Name: "table_references", Value: `[{"projectId":"test-proj","datasetId":"ds","tableId":"tbl"}]`},
			}
			if _, tbErr := tool.Invoke(ctx, src, params, ""); tbErr != nil {
				t.Fatalf("unexpected error: %v", tbErr)
			}

			mu.Lock()
			defer mu.Unlock()
			wantHeader := "GENAI_TOOLBOX gda-tool/bigquery-conversational-analytics"
			if gotAPIClient != wantHeader {
				t.Fatalf("got X-Goog-API-Client %q, want %q", gotAPIClient, wantHeader)
			}
			if gotClientIDEnum != util.GDAClientID {
				t.Fatalf("got clientIdEnum %q, want %q", gotClientIDEnum, util.GDAClientID)
			}
			if tc.quotaProject == "" {
				if hasUserProject {
					t.Fatalf("expected X-Goog-User-Project to be omitted, got %q", gotUserProject)
				}
			} else if gotUserProject != tc.quotaProject {
				t.Fatalf("got X-Goog-User-Project %q, want %q", gotUserProject, tc.quotaProject)
			}
		})
	}
}
