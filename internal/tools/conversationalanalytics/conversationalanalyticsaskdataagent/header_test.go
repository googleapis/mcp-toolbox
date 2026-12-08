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

package conversationalanalyticsaskdataagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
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

func TestInvokeSendsToolAPIClientHeader(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := Config{
		ConfigBase: tools.ConfigBase{
			Name:        "ask_data_agent",
			Description: "Ask data agent tool",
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
		mu              sync.Mutex
		gotAPIClient    string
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
		gotClientIDEnum = payload.ClientIdEnum
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"systemMessage":{"text":{"parts":["ok"]}}}]`))
	}))
	defer srv.Close()

	tool.endpoint = srv.URL
	tool.httpClient = srv.Client()

	params := parameters.ParamValues{
		{Name: "data_agent_id", Value: "my-agent"},
		{Name: "user_query_with_context", Value: "What were sales last week?"},
	}
	if _, tbErr := tool.Invoke(ctx, &fakeSource{projectID: "test-proj"}, params, ""); tbErr != nil {
		t.Fatalf("unexpected error: %v", tbErr)
	}

	mu.Lock()
	defer mu.Unlock()
	wantHeader := "GENAI_TOOLBOX gda-tool/conversational-analytics-ask-data-agent"
	if gotAPIClient != wantHeader {
		t.Fatalf("got X-Goog-API-Client %q, want %q", gotAPIClient, wantHeader)
	}
	if gotClientIDEnum != util.GDAClientID {
		t.Fatalf("got clientIdEnum %q, want %q", gotClientIDEnum, util.GDAClientID)
	}
}
