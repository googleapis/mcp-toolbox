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

package lookergetmodels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookergetmodels"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

func TestParseFromYamlLookerGetModels(t *testing.T) {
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
            type: looker-get-models
            source: my-instance
            description: some description
				`,
			want: server.ToolConfigs{
				"example_tool": lkr.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "looker-get-models",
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

func TestFailParseFromYamlLookerGetModels(t *testing.T) {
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
            name: example_tool
            type: looker-get-models
            source: my-instance
            method: GOT
            description: some description
			`,
			err: "error unmarshaling tool: unable to parse tool \"example_tool\" as type \"looker-get-models\": [3:1] unknown field \"method\"\n   1 | authRequired: []\n   2 | description: some description\n>  3 | method: GOT\n       ^\n   4 | name: example_tool\n   5 | source: my-instance\n   6 | type: looker-get-models",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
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

type fakeLookerSource struct {
	sources.Source
	settings         *rtl.ApiSettings
	sdk              *v4.LookerSDK
	showHiddenModels bool
}

func (f fakeLookerSource) UseClientAuthorization() bool {
	return false
}

func (f fakeLookerSource) GetAuthTokenHeaderName() string {
	return "Authorization"
}

func (f fakeLookerSource) LookerApiSettings() *rtl.ApiSettings {
	return f.settings
}

func (f fakeLookerSource) GetLookerSDK(ctx context.Context, accessToken string) (*v4.LookerSDK, error) {
	return f.sdk, nil
}

func (f fakeLookerSource) LookerShowHiddenModels() bool {
	return f.showHiddenModels
}

func TestManifest(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_models",
			Description: "test description",
		},
		Type:   "looker-get-models",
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
	if len(manifest.Parameters) != 1 {
		t.Fatalf("expected 1 parameter in manifest, got %d", len(manifest.Parameters))
	}
	p := manifest.Parameters[0]
	if p.Name != "show_selfservice_models" {
		t.Errorf("expected parameter name %q, got %q", "show_selfservice_models", p.Name)
	}
	if p.Type != "boolean" {
		t.Errorf("expected parameter type %q, got %q", "boolean", p.Type)
	}
	if p.Required {
		t.Errorf("expected parameter required=false, got true")
	}
	if def, ok := p.Default.(bool); !ok || def {
		t.Errorf("expected parameter default=false, got %v (%T)", p.Default, p.Default)
	}
}

func TestEmbedParamsPreservesShowSelfServiceModels(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_models",
			Description: "test description",
		},
		Type:   "looker-get-models",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	in := parameters.ParamValues{
		{Name: "show_selfservice_models", Value: true},
	}
	got, err := tool.EmbedParams(context.Background(), in, nil)
	if err != nil {
		t.Fatalf("EmbedParams() returned unexpected error: %v", err)
	}
	if diff := cmp.Diff(in, got); diff != "" {
		t.Fatalf("EmbedParams() mismatch (-want +got):\n%s", diff)
	}
}

func TestInvokeShowSelfServiceModels(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tcs := []struct {
		desc                   string
		rawParams              map[string]any
		wantIncludeSelfService string
	}{
		{
			desc:                   "defaults to false when omitted",
			rawParams:              map[string]any{},
			wantIncludeSelfService: "false",
		},
		{
			desc:                   "explicit true",
			rawParams:              map[string]any{"show_selfservice_models": true},
			wantIncludeSelfService: "true",
		},
		{
			desc:                   "explicit false",
			rawParams:              map[string]any{"show_selfservice_models": false},
			wantIncludeSelfService: "false",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			var capturedIncludeSelfService string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/api/4.0/login":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"access_token": "mock-token",
						"token_type":   "Bearer",
						"expires_in":   3600,
					})
				case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/lookml_models":
					capturedIncludeSelfService = r.URL.Query().Get("include_self_service")
					_ = json.NewEncoder(w).Encode([]map[string]any{
						{
							"name":                        "test_model",
							"label":                       "Test Model",
							"project_name":                "test_project",
							"allowed_db_connection_names": []string{"conn1"},
						},
					})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer ts.Close()

			settings := rtl.ApiSettings{
				BaseUrl:      ts.URL,
				ApiVersion:   "4.0",
				ClientId:     "id",
				ClientSecret: "secret",
			}
			sdk := v4.NewLookerSDK(rtl.NewAuthSession(settings))
			src := fakeLookerSource{settings: &settings, sdk: sdk}

			cfg := lkr.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "get_models",
					Description: "test description",
				},
				Type:   "looker-get-models",
				Source: "my-instance",
			}
			tool, err := cfg.Initialize(ctx)
			if err != nil {
				t.Fatalf("failed to initialize tool: %v", err)
			}

			toolParams, err := tool.GetParameters(nil)
			if err != nil {
				t.Fatalf("failed to get tool parameters: %v", err)
			}
			paramValues, err := parameters.ParseParams(toolParams, tc.rawParams, nil)
			if err != nil {
				t.Fatalf("failed to parse params: %v", err)
			}

			res, tbErr := tool.Invoke(ctx, src, paramValues, "")
			if tbErr != nil {
				t.Fatalf("Invoke() failed: %v", tbErr)
			}
			if capturedIncludeSelfService != tc.wantIncludeSelfService {
				t.Errorf("include_self_service query param = %q, want %q", capturedIncludeSelfService, tc.wantIncludeSelfService)
			}

			models, ok := res.([]any)
			if !ok || len(models) != 1 {
				t.Fatalf("expected 1 model in result, got %v (%T)", res, res)
			}
		})
	}
}

func TestInvokeInvalidShowSelfServiceModelsType(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_models",
			Description: "test description",
		},
		Type:   "looker-get-models",
		Source: "my-instance",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	src := fakeLookerSource{settings: &rtl.ApiSettings{}, sdk: &v4.LookerSDK{}}
	_, tbErr := tool.Invoke(ctx, src, parameters.ParamValues{
		{Name: "show_selfservice_models", Value: "true"},
	}, "")
	if tbErr == nil {
		t.Fatalf("expected error for non-boolean show_selfservice_models, got nil")
	}
	if !strings.Contains(tbErr.Error(), "'show_selfservice_models' must be a boolean") {
		t.Fatalf("unexpected error: %v", tbErr)
	}
}

func TestInvokeNilModelFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/4.0/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/lookml_models":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"name": "self_service___upload",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	settings := rtl.ApiSettings{
		BaseUrl:      ts.URL,
		ApiVersion:   "4.0",
		ClientId:     "id",
		ClientSecret: "secret",
	}
	sdk := v4.NewLookerSDK(rtl.NewAuthSession(settings))
	src := fakeLookerSource{settings: &settings, sdk: sdk}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_models",
			Description: "test description",
		},
		Type:   "looker-get-models",
		Source: "my-instance",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	toolParams, err := tool.GetParameters(nil)
	if err != nil {
		t.Fatalf("failed to get tool parameters: %v", err)
	}
	paramValues, err := parameters.ParseParams(toolParams, map[string]any{"show_selfservice_models": true}, nil)
	if err != nil {
		t.Fatalf("failed to parse params: %v", err)
	}

	res, tbErr := tool.Invoke(ctx, src, paramValues, "")
	if tbErr != nil {
		t.Fatalf("Invoke() failed: %v", tbErr)
	}

	want := []any{
		map[string]any{
			"name": "self_service___upload",
		},
	}
	if diff := cmp.Diff(want, res); diff != "" {
		t.Fatalf("Invoke() mismatch (-want +got):\n%s", diff)
	}
}
