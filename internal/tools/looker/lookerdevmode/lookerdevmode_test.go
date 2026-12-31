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

package lookerdevmode_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerdevmode"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

func TestParseFromYamlLookerDevMode(t *testing.T) {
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
            type: looker-dev-mode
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
					Type:   "looker-dev-mode",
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

func TestFailParseFromYamlLookerDevMode(t *testing.T) {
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
            type: looker-dev-mode
            source: my-instance
            method: GOT
            description: some description
			`,
			err: "error unmarshaling tool: unable to parse tool \"example_tool\" as type \"looker-dev-mode\": [3:1] unknown field \"method\"\n   1 | authRequired: []\n   2 | description: some description\n>  3 | method: GOT\n       ^\n   4 | name: example_tool\n   5 | source: my-instance\n   6 | type: looker-dev-mode",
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

func TestAnnotations(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	boolFalse := false
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{Name: "example_tool", Description: "some description"},
		Type:       "looker-dev-mode",
		Source:     "my-instance",
	}
	tl, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %s", err)
	}

	want := &tools.ToolAnnotations{
		ReadOnlyHint:    &boolFalse,
		DestructiveHint: &boolFalse,
		OpenWorldHint:   &boolFalse,
	}
	if diff := cmp.Diff(want, tl.GetAnnotations(nil)); diff != "" {
		t.Fatalf("unexpected annotations (-want +got):\n%s", diff)
	}
}

type fakeLookerSource struct {
	sources.Source
	settings *rtl.ApiSettings
	sdk      *v4.LookerSDK
}

func (f fakeLookerSource) UseClientAuthorization() bool        { return false }
func (f fakeLookerSource) GetAuthTokenHeaderName() string      { return "Authorization" }
func (f fakeLookerSource) LookerApiSettings() *rtl.ApiSettings { return f.settings }
func (f fakeLookerSource) GetLookerSDK(context.Context, string) (*v4.LookerSDK, error) {
	return f.sdk, nil
}

// newSessionSource returns a source backed by a fake Looker API and a thread-safe
// snapshot helper returning the workspace_id values received via PATCH /api/4.0/session.
func newSessionSource(t *testing.T) (fakeLookerSource, func() []string) {
	t.Helper()
	var (
		mu         sync.Mutex
		workspaces []string
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/4.0/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/4.0/session":
			var body struct {
				WorkspaceID string `json:"workspace_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("failed to decode session update: %v", err)
			}
			mu.Lock()
			workspaces = append(workspaces, body.WorkspaceID)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"workspace_id": body.WorkspaceID})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)

	settings := rtl.ApiSettings{
		BaseUrl:      ts.URL,
		ApiVersion:   "4.0",
		ClientId:     "id",
		ClientSecret: "secret",
	}
	getWorkspaces := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(workspaces)
	}
	return fakeLookerSource{settings: &settings, sdk: v4.NewLookerSDK(rtl.NewAuthSession(settings))}, getWorkspaces
}

func newTool(t *testing.T) tools.Tool {
	t.Helper()
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{Name: "dev_mode", Description: "some description"},
		Type:       "looker-dev-mode",
		Source:     "my-instance",
	}
	tl, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %s", err)
	}
	return tl
}

func TestManifest(t *testing.T) {
	manifest, err := newTool(t).Manifest(nil)
	if err != nil {
		t.Fatalf("Manifest() returned unexpected error: %v", err)
	}
	want := []parameters.ParameterManifest{{
		Name:         "devMode",
		Type:         "boolean",
		Required:     false,
		Description:  "Whether to set Dev Mode.",
		AuthServices: []string{},
		Default:      true,
	}}
	if diff := cmp.Diff(want, manifest.Parameters); diff != "" {
		t.Fatalf("unexpected parameters (-want +got):\n%s", diff)
	}
}

func TestInvoke(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc          string
		args          map[string]any
		wantWorkspace string
	}{
		{desc: "devMode true selects dev", args: map[string]any{"devMode": true}, wantWorkspace: "dev"},
		{desc: "devMode false selects production", args: map[string]any{"devMode": false}, wantWorkspace: "production"},
		{desc: "devMode omitted defaults to dev", args: map[string]any{}, wantWorkspace: "dev"},
		{desc: "devMode null defaults to dev", args: map[string]any{"devMode": nil}, wantWorkspace: "dev"},
		// Arguments other than devMode are ignored, so wrong or differently cased
		// names fall back to the default (the #4850 failure path).
		{desc: "unknown argument enable is ignored", args: map[string]any{"enable": false}, wantWorkspace: "dev"},
		{desc: "case-mismatched argument DevMode is ignored", args: map[string]any{"DevMode": false}, wantWorkspace: "dev"},
		{desc: "devMode is used alongside unknown argument", args: map[string]any{"devMode": false, "enable": true}, wantWorkspace: "production"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			src, getWorkspaces := newSessionSource(t)
			tl := newTool(t)
			toolParams, err := tl.GetParameters(nil)
			if err != nil {
				t.Fatalf("failed to get tool parameters: %v", err)
			}
			paramValues, err := parameters.ParseParams(toolParams, tc.args, nil)
			if err != nil {
				t.Fatalf("failed to parse params: %v", err)
			}
			if _, tbErr := tl.Invoke(ctx, src, paramValues, ""); tbErr != nil {
				t.Fatalf("Invoke() failed: %v", tbErr)
			}
			if diff := cmp.Diff([]string{tc.wantWorkspace}, getWorkspaces()); diff != "" {
				t.Errorf("unexpected session updates (-want +got):\n%s", diff)
			}
		})
	}
}

func TestInvokeNonBooleanDevMode(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	src, getWorkspaces := newSessionSource(t)
	tl := newTool(t)

	toolParams, err := tl.GetParameters(nil)
	if err != nil {
		t.Fatalf("failed to get tool parameters: %v", err)
	}
	for _, bad := range []any{"false", 0} {
		if _, err := parameters.ParseParams(toolParams, map[string]any{"devMode": bad}, nil); err == nil {
			t.Errorf("ParseParams() accepted %T (%v) for devMode, want error", bad, bad)
		}
	}
	if _, tbErr := tl.Invoke(ctx, src, parameters.ParamValues{{Name: "devMode", Value: "false"}}, ""); tbErr == nil {
		t.Errorf("Invoke() accepted a string devMode, want error")
	}
	if got := getWorkspaces(); len(got) != 0 {
		t.Errorf("expected no session update, got %v", got)
	}
}
