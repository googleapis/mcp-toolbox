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

package lookerupdateagent_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/looker"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerupdateagent"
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
	ctx = util.WithUserAgent(ctx, "test-agent")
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
            type: looker-update-agent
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
					Type:   "looker-update-agent",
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
	ctx = util.WithUserAgent(ctx, "test-agent")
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
            type: looker-update-agent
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

func TestInvokeValidation(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
		},
		Type:   "looker-update-agent",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}
	src := MockSource{}

	tcs := []struct {
		desc    string
		params  parameters.ParamValues
		wantErr string
	}{
		{
			desc:    "missing agent_id",
			params:  parameters.ParamValues{},
			wantErr: "agent_id must be specified",
		},
		{
			desc: "invalid source format",
			params: parameters.ParamValues{
				{Name: "agent_id", Value: "test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": 123, "explore": "test"},
				}},
			},
			wantErr: "invalid source format: expected model of type string",
		},
		{
			desc: "missing explore in source",
			params: parameters.ParamValues{
				{Name: "agent_id", Value: "test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": "test"},
				}},
			},
			wantErr: "invalid source format: expected explore of type string",
		},
		{
			desc: "non-object source item",
			params: parameters.ParamValues{
				{Name: "agent_id", Value: "test"},
				{Name: "sources", Value: []any{"bad"}},
			},
			wantErr: "invalid source format: expected an object",
		},
		{
			desc: "invalid sources type",
			params: parameters.ParamValues{
				{Name: "agent_id", Value: "test"},
				{Name: "sources", Value: "not-a-list"},
			},
			wantErr: "invalid sources: expected a list of source objects",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, err := tool.Invoke(ctx, src, tc.params, "")
			if err == nil {
				t.Fatalf("expect error, got nil")
			}
			if err.Category() != util.CategoryAgent {
				t.Fatalf("expected error category %q, got %q", util.CategoryAgent, err.Category())
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("unexpected error: got %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}

}

func TestManifest(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
		},
		Type:   "looker-update-agent",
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
		"agent_id":         true,
		"name":             false,
		"description":      false,
		"instructions":     false,
		"sources":          false,
		"code_interpreter": false,
	}
	for name, wantRequired := range expectedParams {
		found := false
		for _, mp := range manifest.Parameters {
			if mp.Name == name {
				found = true
				if mp.Required != wantRequired {
					t.Errorf("parameter %q required mismatch: got %v, want %v", name, mp.Required, wantRequired)
				}
				break
			}
		}
		if !found {
			t.Errorf("expected parameter %q not found in manifest", name)
		}
	}

	toolParams, err := tool.GetParameters(nil)
	if err != nil {
		t.Fatalf("GetParameters() returned unexpected error: %v", err)
	}
	if _, err := parameters.ParseParams(toolParams, map[string]any{}, nil); err == nil {
		t.Errorf("expected ParseParams to fail when required agent_id is omitted")
	}
}

func TestAnnotations(t *testing.T) {
	readOnlyTrue := true
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
			Annotations: &tools.ToolAnnotations{
				ReadOnlyHint: &readOnlyTrue,
			},
		},
		Type:   "looker-update-agent",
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
	if *annotations.ReadOnlyHint != false {
		t.Errorf("ReadOnlyHint should be false, got %v", *annotations.ReadOnlyHint)
	}
	if annotations.DestructiveHint == nil {
		t.Fatal("mcp manifest DestructiveHint is nil")
	}
	if *annotations.DestructiveHint != true {
		t.Errorf("DestructiveHint should be true, got %v", *annotations.DestructiveHint)
	}
	if annotations.OpenWorldHint == nil {
		t.Fatal("mcp manifest OpenWorldHint is nil")
	}
	if *annotations.OpenWorldHint != false {
		t.Errorf("OpenWorldHint should be false, got %v", *annotations.OpenWorldHint)
	}
}

func TestInvokePartialUpdateOmittingSourcesAndCodeInterpreter(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	var receivedBody map[string]any
	var receivedPath string
	var receivedMethod string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedPath = r.URL.Path
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		receivedBody = nil
		if err := json.Unmarshal(bodyBytes, &receivedBody); err != nil {
			t.Errorf("failed to unmarshal request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"agent-123","name":"Original","description":"Updated desc","code_interpreter":true}`))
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
			Name:        "update_agent",
			Description: "test description",
		},
		Type:   "looker-update-agent",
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

	t.Run("omitting sources and code_interpreter via ParseParams", func(t *testing.T) {
		parsedParams, err := parameters.ParseParams(toolParams, map[string]any{
			"agent_id":    "agent-123",
			"description": "Updated desc",
		}, nil)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}

		_, tbErr := tool.Invoke(ctx, src, parsedParams, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}

		if receivedMethod != http.MethodPatch {
			t.Errorf("expected PATCH, got %s", receivedMethod)
		}
		if receivedPath != "/api/4.0/agents/agent-123" {
			t.Errorf("expected /api/4.0/agents/agent-123, got %s", receivedPath)
		}
		if receivedBody["description"] != "Updated desc" {
			t.Errorf("expected description 'Updated desc', got %v", receivedBody["description"])
		}
		if _, exists := receivedBody["sources"]; exists {
			t.Errorf("expected sources to be omitted from PATCH body, got %v", receivedBody["sources"])
		}
		if _, exists := receivedBody["code_interpreter"]; exists {
			t.Errorf("expected code_interpreter to be omitted from PATCH body, got %v", receivedBody["code_interpreter"])
		}
	})

	t.Run("explicitly setting code_interpreter false without sources", func(t *testing.T) {
		parsedParams, err := parameters.ParseParams(toolParams, map[string]any{
			"agent_id":         "agent-123",
			"code_interpreter": false,
		}, nil)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}

		_, tbErr := tool.Invoke(ctx, src, parsedParams, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}

		ci, exists := receivedBody["code_interpreter"]
		if !exists || ci != false {
			t.Errorf("expected code_interpreter=false in PATCH body, got exists=%v val=%v", exists, ci)
		}
		if _, exists := receivedBody["sources"]; exists {
			t.Errorf("expected sources to be omitted from PATCH body, got %v", receivedBody["sources"])
		}
	})

	t.Run("explicitly setting code_interpreter true with sources", func(t *testing.T) {
		parsedParams, err := parameters.ParseParams(toolParams, map[string]any{
			"agent_id":         "agent-123",
			"code_interpreter": true,
			"sources": []any{
				map[string]any{"model": "m1", "explore": "e1"},
			},
		}, nil)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}

		_, tbErr := tool.Invoke(ctx, src, parsedParams, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}

		ci, exists := receivedBody["code_interpreter"]
		if !exists || ci != true {
			t.Errorf("expected code_interpreter=true in PATCH body, got exists=%v val=%v", exists, ci)
		}
		srcs, exists := receivedBody["sources"].([]any)
		if !exists || len(srcs) != 1 {
			t.Errorf("expected 1 source in PATCH body, got %v", receivedBody["sources"])
		}
	})
}
