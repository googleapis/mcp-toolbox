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

package lookerhealthpulse_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lhp "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerhealthpulse"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

func TestParseFromYamlLookerHealthPulse(t *testing.T) {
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
			type: looker-health-pulse
			source: my-instance
			description: some description
			`,
			want: server.ToolConfigs{
				"example_tool": lhp.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "looker-health-pulse",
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

func TestFailParseFromYamlLookerHealthPulse(t *testing.T) {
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
			desc: "Invalid field",
			in: `
			kind: tool
			name: example_tool
			type: looker-health-pulse
			source: my-instance
			invalid_field: true
			`,
			err: "unable to parse tool \"example_tool\" as type \"looker-health-pulse\": [2:1] unknown field \"invalid_field\"",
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

func TestInvokeReportsLookerErrors(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	responses := map[string]string{
		"/api/4.0/login":                    `{"access_token": "mock-token", "token_type": "Bearer", "expires_in": 3600}`,
		"/api/4.0/connections":              `[{"name": "healthy"}, {"name": "failing"}, {"name": "forbidden"}]`,
		"/api/4.0/connections/healthy/test": `[{"name": "connect", "status": "success", "message": "Can connect"}]`,
		"/api/4.0/connections/failing/test": `[{"name": "connect", "status": "error", "message": "Cannot connect"}, {"name": "query", "status": "error"}, {"name": "kill"}]`,
		"/api/4.0/queries/run_inline":       `[{"history.query_run_count": 5}]`,
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, ok := responses[r.URL.Path]
		if !ok {
			// Looker answers endpoints the user may not call with a 404.
			w.WriteHeader(http.StatusNotFound)
			body = `{"message":"Not found"}`
		}
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()

	settings := rtl.ApiSettings{BaseUrl: ts.URL, ApiVersion: "4.0", ClientId: "id", ClientSecret: "secret"}
	source := fakeLookerSource{settings: &settings, sdk: v4.NewLookerSDK(rtl.NewAuthSession(settings))}

	cfg := lhp.Config{
		ConfigBase: tools.ConfigBase{Name: "health_pulse", Description: "some description"},
		Type:       "looker-health-pulse",
		Source:     "my-instance",
	}
	tl, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %s", err)
	}

	notFound := `response error. status=404 Not Found. error={"message":"Not found"}`
	tcs := []struct {
		action string
		want   any
	}{
		{
			action: "check_db_connections",
			want: []map[string]any{
				{"Connection": "healthy", "Status": "OK", "Errors": []string(nil), "Query Count": float64(5)},
				{"Connection": "failing", "Status": "ERROR", "Errors": []string{"Cannot connect", "connection test failed"}, "Query Count": float64(5)},
				{"Connection": "forbidden", "Status": "ERROR", "Errors": []string{notFound}, "Query Count": float64(5)},
			},
		},
		{
			action: "check_legacy_features",
			want:   []map[string]string{{"Feature": "Unable to pull legacy features due to SDK error: " + notFound}},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.action, func(t *testing.T) {
			got, err := tl.Invoke(ctx, source, parameters.ParamValues{{Name: "action", Value: tc.action}}, "")
			if err != nil {
				t.Fatalf("Invoke() returned unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("unexpected result (-want +got):\n%s", diff)
			}
		})
	}
}
