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

package lookerdeleteagent_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/looker"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerdeleteagent"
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
            type: looker-delete-agent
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
					Type:   "looker-delete-agent",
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
            type: looker-delete-agent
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

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
		},
		Type:   "looker-delete-agent",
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
			desc:    "empty agent_id",
			params:  parameters.ParamValues{{Name: "agent_id", Value: ""}},
			wantErr: "agent_id must be specified",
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
		Type:   "looker-delete-agent",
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
		"agent_id": true,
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
	destructiveFalse := false
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
			Annotations: &tools.ToolAnnotations{
				ReadOnlyHint:    &readOnlyTrue,
				DestructiveHint: &destructiveFalse,
			},
		},
		Type:   "looker-delete-agent",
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

func TestInvokeDeleteAgentConfirmation(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	var mu sync.Mutex
	var receivedMethod string
	var receivedPath string
	var statusToReturn int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		receivedMethod = r.Method
		receivedPath = r.URL.Path
		status := statusToReturn
		mu.Unlock()

		w.WriteHeader(status)
		switch status {
		case http.StatusNotFound:
			_, _ = w.Write([]byte(`{"message":"Not found"}`))
		case http.StatusUnauthorized:
			_, _ = w.Write([]byte(`{"message":"Requires authentication."}`))
		}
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
			Name:        "delete_agent",
			Description: "test description",
		},
		Type:   "looker-delete-agent",
		Source: "test-looker",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	t.Run("returns structured confirmation on success", func(t *testing.T) {
		mu.Lock()
		statusToReturn = http.StatusNoContent
		mu.Unlock()
		got, tbErr := tool.Invoke(ctx, src, parameters.ParamValues{
			{Name: "agent_id", Value: "agent-123"},
		}, "mock-token")
		if tbErr != nil {
			t.Fatalf("unexpected invoke error: %v", tbErr)
		}
		mu.Lock()
		method := receivedMethod
		path := receivedPath
		mu.Unlock()
		if method != http.MethodDelete {
			t.Errorf("expected DELETE, got %s", method)
		}
		if !strings.HasSuffix(path, "/api/4.0/agents") {
			t.Errorf("unexpected request path: %s", path)
		}

		want := map[string]any{
			"status":   "deleted",
			"agent_id": "agent-123",
			"message":  "Deleted agent agent-123",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("unexpected response (-want +got):\n%s", diff)
		}
	})

	t.Run("propagates 404 as AgentError", func(t *testing.T) {
		mu.Lock()
		statusToReturn = http.StatusNotFound
		mu.Unlock()
		_, tbErr := tool.Invoke(ctx, src, parameters.ParamValues{
			{Name: "agent_id", Value: "missing-agent"},
		}, "mock-token")
		if tbErr == nil {
			t.Fatalf("expected error, got nil")
		}
		if tbErr.Category() != util.CategoryAgent {
			t.Errorf("expected AgentError, got %q", tbErr.Category())
		}
	})

	t.Run("propagates 401 as ClientServerError", func(t *testing.T) {
		mu.Lock()
		statusToReturn = http.StatusUnauthorized
		mu.Unlock()
		_, tbErr := tool.Invoke(ctx, src, parameters.ParamValues{
			{Name: "agent_id", Value: "agent-123"},
		}, "mock-token")
		if tbErr == nil {
			t.Fatalf("expected error, got nil")
		}
		if tbErr.Category() != util.CategoryServer {
			t.Errorf("expected ClientServerError, got %q", tbErr.Category())
		}
	})
}
