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

package lookercreateagent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookercreateagent"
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
            type: looker-create-agent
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
					Type:   "looker-create-agent",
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
            type: looker-create-agent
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
		Type:   "looker-create-agent",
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
			desc: "missing name",
			params: parameters.ParamValues{
				{Name: "description", Value: "description test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": "test", "explore": "test"},
				}},
			},
			wantErr: "name must be specified",
		},
		{
			desc: "missing description",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": "test", "explore": "test"},
				}},
			},
			wantErr: "description must be specified",
		},
		{
			desc: "invalid source format",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "description", Value: "description test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": 123, "explore": "test"},
				}},
			},
			wantErr: "invalid source format: expected model of type string",
		},
		{
			desc: "missing explore in source",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "description", Value: "description test"},
				{Name: "sources", Value: []any{
					map[string]any{"model": "test"},
				}},
			},
			wantErr: "invalid source format: expected explore of type string",
		},
		{
			desc: "non-object source item",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "description", Value: "description test"},
				{Name: "sources", Value: []any{"bad"}},
			},
			wantErr: "invalid source format: expected an object",
		},
		{
			desc: "missing sources",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "description", Value: "description test"},
			},
			wantErr: "invalid sources: expected a list of source objects",
		},
		{
			desc: "invalid sources type",
			params: parameters.ParamValues{
				{Name: "name", Value: "test"},
				{Name: "description", Value: "description test"},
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
		Type:   "looker-create-agent",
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
		"name":             true,
		"description":      true,
		"sources":          true,
		"instructions":     false,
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
	for _, tc := range []struct {
		name string
		data map[string]any
	}{
		{
			name: "missing name",
			data: map[string]any{"description": "desc", "sources": []any{map[string]any{"model": "m", "explore": "e"}}},
		},
		{
			name: "missing description",
			data: map[string]any{"name": "agent", "sources": []any{map[string]any{"model": "m", "explore": "e"}}},
		},
		{
			name: "missing sources",
			data: map[string]any{"name": "agent", "description": "desc"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parameters.ParseParams(toolParams, tc.data, nil); err == nil {
				t.Errorf("expected ParseParams to fail for %s", tc.name)
			}
		})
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
		Type:   "looker-create-agent",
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
