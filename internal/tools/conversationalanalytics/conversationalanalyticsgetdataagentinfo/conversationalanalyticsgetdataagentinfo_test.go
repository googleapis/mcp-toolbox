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

package conversationalanalyticsgetdataagentinfo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"golang.org/x/oauth2"
)

type fakeSource struct {
	sources.Source
	projectID string
}

func (f *fakeSource) GoogleCloudTokenSourceWithScope(ctx context.Context, scope string) (oauth2.TokenSource, error) {
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "fake-token"}), nil
}
func (f *fakeSource) GetProjectID() string         { return f.projectID }
func (f *fakeSource) UseClientAuthorization() bool { return false }

func TestParseFromYamlConversationalAnalyticsGetDataAgent(t *testing.T) {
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
            type: conversational-analytics-get-data-agent-info
            source: my-instance
            description: some description
            `,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "conversational-analytics-get-data-agent-info",
					Source: "my-instance",
				},
			},
		},
		{
			desc: "with auth required",
			in: `
            kind: tool
            name: example_tool
            type: conversational-analytics-get-data-agent-info
            source: my-instance
            description: some description
            authRequired:
                - my-google-auth
            `,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:        "example_tool",
						Description: "some description",
						AuthRequired: []string{
							"my-google-auth",
						},
					},
					Type:   "conversational-analytics-get-data-agent-info",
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

func TestInvokeSendsToolAPIClientHeader(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_data_agent_info",
			Description: "Get data agent info tool",
		},
		Type:   resourceType,
		Source: "my-gda-source",
	}
	tl, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}
	tool := tl.(Tool)

	var (
		mu           sync.Mutex
		gotAPIClient string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAPIClient = r.Header.Get("X-Goog-API-Client")
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"projects/test-proj/locations/global/dataAgents/my-agent"}`))
	}))
	defer srv.Close()

	tool.endpoint = srv.URL
	tool.httpClient = srv.Client()

	params := parameters.ParamValues{
		{Name: "data_agent_id", Value: "my-agent"},
	}
	if _, tbErr := tool.Invoke(ctx, &fakeSource{projectID: "test-proj"}, params, ""); tbErr != nil {
		t.Fatalf("unexpected error: %v", tbErr)
	}

	mu.Lock()
	defer mu.Unlock()
	wantHeader := "GENAI_TOOLBOX gda-tool/conversational-analytics-get-data-agent-info"
	if gotAPIClient != wantHeader {
		t.Fatalf("got X-Goog-API-Client %q, want %q", gotAPIClient, wantHeader)
	}
}
