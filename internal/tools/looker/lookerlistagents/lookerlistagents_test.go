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

package lookerlistagents_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/looker"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerlistagents"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

func TestParseFromYaml(t *testing.T) {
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
            name: test_tool
            type: looker-list-agents
            source: my-instance
            description: some description
                                `,
			want: server.ToolConfigs{
				"test_tool": lkr.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "test_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "looker-list-agents",
					Source: "my-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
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

func TestFailParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "Invalid method",
			in: `
            kind: tool
            name: test_tool
            type: looker-list-agents
            source: my-instance
            method: GOT
            description: some description
                        `,
			err: "unknown field \"method\"",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if !strings.Contains(errStr, tc.err) {
				t.Fatalf("unexpected error string: got %q, want substring %q", errStr, tc.err)
			}
		})
	}
}

type MockSource struct {
	sources.Source
}

func (m MockSource) UseClientAuthorization() bool {
	return false
}

func (m MockSource) GetAuthTokenHeaderName() string {
	return "Authorization"
}

func (m MockSource) LookerApiSettings() *rtl.ApiSettings {
	return &rtl.ApiSettings{}
}

func (m MockSource) GetLookerSDK(ctx context.Context, s string) (*v4.LookerSDK, error) {
	return &v4.LookerSDK{}, nil
}

func TestManifest(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
		},
		Type:   "looker-list-agents",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	manifest, err := tool.Manifest(nil)
	if err != nil {
		t.Fatalf("Manifest() returned unexpected error: %v", err)
	}
	if manifest.Description != cfg.Description {
		t.Errorf("manifest description mismatch: got %q, want %q", manifest.Description, cfg.Description)
	}

	expectedParams := map[string]bool{
		"name":        false,
		"description": false,
		"limit":       false,
		"offset":      false,
	}
	for p, wantRequired := range expectedParams {
		found := false
		for _, mp := range manifest.Parameters {
			if mp.Name == p {
				found = true
				if mp.Required != wantRequired {
					t.Errorf("parameter %q required mismatch: got %v, want %v", p, mp.Required, wantRequired)
				}
				break
			}
		}
		if !found {
			t.Errorf("expected parameter %q not found in manifest", p)
		}
	}
}

func TestAnnotations(t *testing.T) {
	readOnlyFalse := false
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
			Annotations: &tools.ToolAnnotations{
				ReadOnlyHint: &readOnlyFalse,
			},
		},
		Type:   "looker-list-agents",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	annotations := tool.GetAnnotations(nil)
	if annotations == nil {
		t.Fatal("mcp manifest annotations is nil")
	}
	if annotations.ReadOnlyHint == nil {
		t.Fatal("mcp manifest ReadOnlyHint is nil")
	}
	if *annotations.ReadOnlyHint != true {
		t.Errorf("ReadOnlyHint should be true, got %v", *annotations.ReadOnlyHint)
	}
	if annotations.DestructiveHint == nil {
		t.Fatal("mcp manifest DestructiveHint is nil")
	}
	if *annotations.DestructiveHint != false {
		t.Errorf("DestructiveHint should be false, got %v", *annotations.DestructiveHint)
	}
	if annotations.OpenWorldHint == nil {
		t.Fatal("mcp manifest OpenWorldHint is nil")
	}
	if *annotations.OpenWorldHint != false {
		t.Errorf("OpenWorldHint should be false, got %v", *annotations.OpenWorldHint)
	}
}

func TestInvokeListAgentsProjectionAndFilters(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	var mu sync.Mutex
	var lastQuery url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/4.0/agents/search") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		lastQuery = r.URL.Query()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[
			{
				"id": "agent-1",
				"name": "Sales Agent",
				"description": "Sales metrics helper",
				"sources": [{"model": "sales", "explore": "orders"}],
				"code_interpreter": false,
				"is_lookml": false,
				"created_by_name": "Test User",
				"created_at": "2026-12-01T00:00:00Z",
				"updated_at": "2026-12-01T00:00:00Z"
			}
		]`))
	}))
	defer ts.Close()

	srcCfg := looker.Config{
		Name:            "test-looker",
		Type:            "looker",
		BaseURL:         ts.URL,
		UseClientOAuth:  "true",
		Timeout:         "5s",
		SslVerification: false,
	}
	src, err := srcCfg.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "list_agents",
			Description: "test description",
		},
		Type:   "looker-list-agents",
		Source: "test-looker",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}
	toolParams, err := tool.GetParameters(src)
	if err != nil {
		t.Fatalf("failed to get parameters: %v", err)
	}

	t.Run("defaults use field projection, limit 100, offset 0, and created_at desc sort", func(t *testing.T) {
		parsed, err := parameters.ParseParams(toolParams, map[string]any{}, nil)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}
		got, tbErr := tool.Invoke(ctx, src, parsed, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}

		mu.Lock()
		q := lastQuery
		mu.Unlock()

		wantFields := "id,name,description,sources,code_interpreter,is_lookml,created_by_name,created_at,updated_at"
		if q.Get("fields") != wantFields {
			t.Errorf("fields mismatch: got %q, want %q", q.Get("fields"), wantFields)
		}
		if q.Get("limit") != "100" {
			t.Errorf("limit mismatch: got %q, want %q", q.Get("limit"), "100")
		}
		if q.Get("offset") != "0" {
			t.Errorf("offset mismatch: got %q, want %q", q.Get("offset"), "0")
		}
		if q.Get("sorts") != "created_at desc" {
			t.Errorf("sorts mismatch: got %q, want %q", q.Get("sorts"), "created_at desc")
		}
		if q.Has("name") || q.Has("description") {
			t.Errorf("expected empty name/description filters to be omitted, got query %v", q)
		}

		agents, ok := got.([]v4.Agent)
		if !ok || len(agents) != 1 {
			t.Fatalf("expected 1 agent, got %#v", got)
		}
		if agents[0].Id == nil || *agents[0].Id != "agent-1" {
			t.Errorf("unexpected agent id: %+v", agents[0])
		}
		if agents[0].CreatedAt == nil {
			t.Errorf("expected created_at to be populated: %+v", agents[0])
		}
	})

	t.Run("passes name, description, limit, and offset filters", func(t *testing.T) {
		parsed, err := parameters.ParseParams(toolParams, map[string]any{
			"name":        "%Sales%",
			"description": "%metrics%",
			"limit":       10,
			"offset":      5,
		}, nil)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}
		_, tbErr := tool.Invoke(ctx, src, parsed, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}

		mu.Lock()
		q := lastQuery
		mu.Unlock()

		if q.Get("name") != "%Sales%" {
			t.Errorf("name mismatch: got %q, want %q", q.Get("name"), "%Sales%")
		}
		if q.Get("description") != "%metrics%" {
			t.Errorf("description mismatch: got %q, want %q", q.Get("description"), "%metrics%")
		}
		if q.Get("limit") != "10" {
			t.Errorf("limit mismatch: got %q, want %q", q.Get("limit"), "10")
		}
		if q.Get("offset") != "5" {
			t.Errorf("offset mismatch: got %q, want %q", q.Get("offset"), "5")
		}
	})

	t.Run("rejects non-positive limit and negative offset with AgentError", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			params parameters.ParamValues
			want   string
		}{
			{
				name:   "zero limit",
				params: parameters.ParamValues{{Name: "limit", Value: 0}},
				want:   "limit must be greater than 0",
			},
			{
				name:   "negative limit",
				params: parameters.ParamValues{{Name: "limit", Value: -1}},
				want:   "limit must be greater than 0",
			},
			{
				name:   "negative offset",
				params: parameters.ParamValues{{Name: "offset", Value: -5}},
				want:   "offset must be non-negative",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, tbErr := tool.Invoke(ctx, src, tc.params, "mock-token")
				if tbErr == nil {
					t.Fatalf("expected error, got nil")
				}
				if tbErr.Category() != util.CategoryAgent {
					t.Errorf("expected AgentError, got %q", tbErr.Category())
				}
				if !strings.Contains(tbErr.Error(), tc.want) {
					t.Errorf("unexpected error: got %q, want substring %q", tbErr.Error(), tc.want)
				}
			})
		}
	})
}
