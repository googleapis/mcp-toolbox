// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package lookerrendervisualization_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/looker/lookercommon"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookerrendervisualization"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

type mockVisLookerSource struct {
	settings *rtl.ApiSettings
	sdk      *v4.LookerSDK
}

func (m mockVisLookerSource) SourceType() string                  { return "looker" }
func (m mockVisLookerSource) ToConfig() sources.SourceConfig      { return nil }
func (m mockVisLookerSource) IsReadOnly() bool                    { return false }
func (m mockVisLookerSource) UseClientAuthorization() bool        { return false }
func (m mockVisLookerSource) GetAuthTokenHeaderName() string      { return "Authorization" }
func (m mockVisLookerSource) LookerApiSettings() *rtl.ApiSettings { return m.settings }
func (m mockVisLookerSource) GetLookerSDK(context.Context, string) (*v4.LookerSDK, error) {
	return m.sdk, nil
}

func TestParse(t *testing.T) {
	ctx := context.Background()
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: tool
			name: render_visualization
			type: looker-render-visualization
			source: my-instance
			description: Render Looker visualization
			`,
			want: server.ToolConfigs{
				"render_visualization": lkr.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "render_visualization",
						Description:  "Render Looker visualization",
						AuthRequired: []string{},
					},
					Type:   "looker-render-visualization",
					Source: "my-instance",
				},
			},
		},
		{
			desc: "example with custom UI metadata",
			in: `
			kind: tool
			name: render_visualization
			type: looker-render-visualization
			source: my-instance
			description: Render Looker visualization
			ui:
			  resource: custom_vis
			  visibility:
			    - model
			    - app
			`,
			want: server.ToolConfigs{
				"render_visualization": lkr.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "render_visualization",
						Description:  "Render Looker visualization",
						AuthRequired: []string{},
						UI: &tools.ToolUIMetadata{
							Resource:   "custom_vis",
							Visibility: []tools.ToolVisibility{tools.VisibilityModel, tools.VisibilityApp},
						},
					},
					Type:   "looker-render-visualization",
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

func TestInitializeAndResourceProvider(t *testing.T) {
	ctx := context.Background()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>Looker Visualization</body></html>"))
	}))
	defer ts.Close()

	t.Setenv("LOOKER_UI_URL", ts.URL)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}

	if got := cfg.GetSourceName(); got != "my-instance" {
		t.Errorf("GetSourceName() = %q, want %q", got, "my-instance")
	}

	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	if toolInstance.GetToolUIMetadata() == nil {
		t.Fatalf("expected UI meta to be populated, got nil")
	}
	if toolInstance.GetToolUIMetadata().Resource != "looker_render_visualization_ui" {
		t.Errorf("expected default resource name looker_render_visualization_ui, got %s", toolInstance.GetToolUIMetadata().Resource)
	}

	rp, ok := toolInstance.(resources.ResourceProvider)
	if !ok {
		t.Fatalf("expected toolInstance to implement ResourceProvider")
	}

	resList := rp.GetResources()
	if len(resList) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resList))
	}
	if resList[0].GetURI() != "ui://looker/render_visualization.html" {
		t.Errorf("expected URI ui://looker/render_visualization.html, got %s", resList[0].GetURI())
	}
	if resList[0].GetMimeType() != "text/html;profile=mcp-app" {
		t.Errorf("expected MimeType text/html;profile=mcp-app, got %s", resList[0].GetMimeType())
	}

	content, err := resList[0].Read(ctx, nil)
	if err != nil {
		t.Fatalf("error reading resource: %v", err)
	}
	contentStr, ok := content.(string)
	if !ok || !strings.Contains(contentStr, "Looker Visualization") {
		t.Errorf("expected HTML content to contain Looker Visualization, got %v", content)
	}

	dynRes, ok := resList[0].(*resources.DynamicUIResource)
	if !ok {
		t.Fatalf("expected *resources.DynamicUIResource")
	}
	if dynRes.PrefersBorder == nil || !*dynRes.PrefersBorder {
		t.Errorf("expected PrefersBorder to be true, got %v", dynRes.PrefersBorder)
	}
	for _, want := range []string{
		"https://maps.googleapis.com",
		"https://mapsresources-pa.googleapis.com",
		"https://streetviewpixels-pa.googleapis.com",
		"https://khms0.googleapis.com",
		"https://khms1.googleapis.com",
		"https://maps.gstatic.com",
		"https://*.gstatic.com",
		"https://*.ggpht.com",
		"https://fonts.googleapis.com",
		"https://fonts.gstatic.com",
	} {
		if !slices.Contains(dynRes.CSP.ResourceDomains, want) {
			t.Errorf("expected ResourceDomains to contain %q, got %v", want, dynRes.CSP.ResourceDomains)
		}
	}
	for _, forbidden := range []string{
		"https://*.looker.com",
		"https://*.googleapis.com",
		"https://*.googleusercontent.com",
	} {
		if slices.Contains(dynRes.CSP.ResourceDomains, forbidden) {
			t.Errorf("expected ResourceDomains NOT to contain wildcard %q, got %v", forbidden, dynRes.CSP.ResourceDomains)
		}
		if slices.Contains(dynRes.CSP.ConnectDomains, forbidden) {
			t.Errorf("expected ConnectDomains NOT to contain wildcard %q, got %v", forbidden, dynRes.CSP.ConnectDomains)
		}
	}
	for _, want := range []string{
		"https://maps.googleapis.com",
		"https://mapsresources-pa.googleapis.com",
		"https://streetviewpixels-pa.googleapis.com",
		"https://khms0.googleapis.com",
		"https://khms1.googleapis.com",
		"https://maps.gstatic.com",
		"https://*.ggpht.com",
		"https://fonts.googleapis.com",
		"https://fonts.gstatic.com",
	} {
		if !slices.Contains(dynRes.CSP.ConnectDomains, want) {
			t.Errorf("expected ConnectDomains to contain %q, got %v", want, dynRes.CSP.ConnectDomains)
		}
	}

	manifest, err := toolInstance.Manifest(mockVisLookerSource{})
	if err != nil {
		t.Fatalf("Manifest failed: %v", err)
	}
	foundFieldsParam := false
	for _, p := range manifest.Parameters {
		switch p.Name {
		case "model":
			if !strings.Contains(p.Description, "from get_models") || !strings.Contains(p.Description, "Required if query_id is not provided") {
				t.Errorf("expected model parameter description to reference get_models and Required if query_id is not provided, got %q", p.Description)
			}
		case "explore":
			if !strings.Contains(p.Description, "from get_explores") || !strings.Contains(p.Description, "Required if query_id is not provided") {
				t.Errorf("expected explore parameter description to reference get_explores and Required if query_id is not provided, got %q", p.Description)
			}
		case "fields":
			foundFieldsParam = true
			if !strings.Contains(p.Description, "Not Enough Fields") {
				t.Errorf("expected fields parameter description to mention 'Not Enough Fields', got %q", p.Description)
			}
			if !strings.Contains(p.Description, "BOTH the grouping dimension(s) AND the measure(s)") {
				t.Errorf("expected fields parameter description to require BOTH dimension(s) and measure(s), got %q", p.Description)
			}
			if !strings.Contains(p.Description, "Required if query_id is not provided") {
				t.Errorf("expected fields parameter description to mention 'Required if query_id is not provided', got %q", p.Description)
			}
		case "pivots":
			if !strings.Contains(p.Description, "automatically appended") {
				t.Errorf("expected pivots parameter description to mention automatic appending, got %q", p.Description)
			}
		}
	}
	if !foundFieldsParam {
		t.Errorf("expected fields parameter in render_visualization manifest")
	}
}

func TestRemoteUIFetching(t *testing.T) {
	ctx := context.Background()

	// 1. Success with Remote Server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>Looker Visualization Scene</body></html>"))
	}))
	defer ts.Close()

	t.Setenv("LOOKER_UI_URL", ts.URL)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}

	if got := cfg.GetSourceName(); got != "my-instance" {
		t.Errorf("GetSourceName() = %q, want %q", got, "my-instance")
	}

	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	rp := toolInstance.(resources.ResourceProvider)
	content, err := rp.GetResources()[0].Read(ctx, nil)
	if err != nil {
		t.Fatalf("failed to read resource: %v", err)
	}
	contentStr, ok := content.(string)
	if !ok || !strings.Contains(contentStr, "Looker Visualization Scene") {
		t.Errorf("expected fetched content, got %v", content)
	}

	// 2. Admin disabled (403 Forbidden)
	tsForbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer tsForbidden.Close()

	t.Setenv("LOOKER_UI_URL", tsForbidden.URL)

	cfgForbidden := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}

	toolForbidden, err := cfgForbidden.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	rpForbidden := toolForbidden.(resources.ResourceProvider)
	_, err = rpForbidden.GetResources()[0].Read(ctx, nil)
	if err == nil || !strings.Contains(err.Error(), "disabled by administrator") {
		t.Errorf("expected disabled by administrator error, got %v", err)
	}

	// 3. Error on 404
	tsNotFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer tsNotFound.Close()

	t.Setenv("LOOKER_UI_URL", tsNotFound.URL)

	cfgNotFound := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}

	toolNotFound, err := cfgNotFound.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	rpNotFound := toolNotFound.(resources.ResourceProvider)
	_, err = rpNotFound.GetResources()[0].Read(ctx, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("expected HTTP 404 error, got %v", err)
	}

	// 4. Error when no URL configured
	t.Setenv("LOOKER_UI_URL", "")
	t.Setenv("LOOKER_BASE_URL", "")

	cfgNoURL := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolNoURL, err := cfgNoURL.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	rpNoURL := toolNoURL.(resources.ResourceProvider)
	_, err = rpNoURL.GetResources()[0].Read(ctx, nil)
	if err == nil || !strings.Contains(err.Error(), "no Looker instance URL configured") {
		t.Errorf("expected no Looker instance URL configured error, got %v", err)
	}
}

func TestInvokeQueryIdOverridesWithoutCreateQuery(t *testing.T) {
	lookercommon.ClearMcpAppStateCacheForTesting()
	defer lookercommon.ClearMcpAppStateCacheForTesting()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	createQueryCalled := false
	inlineQueryCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/42":
			_, _ = w.Write([]byte(`{"id":"42","client_id":"slug42","model":"thelook","view":"orders","fields":["orders.status","orders.count"],"vis_config":{"type":"looker_column"},"can":{"explore":true,"run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries":
			createQueryCalled = true
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"CreateQuery should not be called on query_id override path"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			inlineQueryCalled = true
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"},"orders.count":{"value":10}}],"fields":{"dimensions":[{"name":"orders.status"}],"measures":[{"name":"orders.count"}]}}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	params := parameters.ParamValues{
		{Name: "query_id", Value: "42"},
		{Name: "limit", Value: 25},
		{Name: "vis_config", Value: `{"type":"looker_bar"}`},
	}
	res, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, params, "")
	if tbErr != nil {
		t.Fatalf("Invoke failed: %v", tbErr)
	}
	if createQueryCalled {
		t.Errorf("expected CreateQuery NOT to be called when overriding saved query_id")
	}
	if !inlineQueryCalled {
		t.Errorf("expected RunInlineQuery (json_detail) to be called when overriding saved query_id")
	}
	structured, ok := res.(tools.StructuredToolResult)
	if !ok {
		t.Fatalf("expected StructuredToolResult, got %T", res)
	}
	contentMap, ok := structured.Content.(map[string]any)
	if !ok || contentMap["row_count"] != 1 {
		t.Errorf("expected row_count=1 in summary content, got %v", structured.Content)
	}
	if contentMap["model"] != "thelook" || contentMap["explore"] != "orders" {
		t.Errorf("expected model=thelook and explore=orders in summary content, got %v", contentMap)
	}
	if structured.StructuredContent["model"] != "thelook" || structured.StructuredContent["explore"] != "orders" {
		t.Errorf("expected top-level model=thelook and explore=orders in structuredContent, got %v", structured.StructuredContent)
	}
	if visData, ok := structured.StructuredContent["visualizationData"].(map[string]any); ok {
		if _, hasDuplicateAppState := visData["app_state"]; hasDuplicateAppState {
			t.Errorf("expected app_state not to be duplicated inside visualizationData")
		}
		if qMeta, ok := visData["query"].(map[string]any); ok {
			if canMap, ok := qMeta["can"].(map[string]bool); !ok || !canMap["explore"] {
				t.Errorf("expected visualizationData.query.can.explore=true to be preserved, got %v", qMeta["can"])
			}
			for _, staleKey := range []string{"slug", "client_id", "qid", "share_url", "expanded_share_url", "url"} {
				if v, _ := qMeta[staleKey].(string); v != "" {
					t.Errorf("expected stale %q to be cleared when overriding saved query, got %q", staleKey, v)
				}
			}
		} else {
			t.Errorf("expected visualizationData.query map, got %v", visData["query"])
		}
	}
	if topCan, ok := structured.StructuredContent["can"].(map[string]bool); !ok || !topCan["explore"] {
		t.Errorf("expected top-level structuredContent.can.explore=true to be preserved, got %v", structured.StructuredContent["can"])
	}
	if gotSlug, _ := structured.StructuredContent["slug"].(string); gotSlug != "" {
		t.Errorf("expected top-level slug to be cleared when overriding saved query, got %q", gotSlug)
	}
}

func TestInvokeMissingRequiredInlineParams(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	tcs := []struct {
		name    string
		params  parameters.ParamValues
		wantErr string
	}{
		{
			name: "missing model",
			params: parameters.ParamValues{
				{Name: "explore", Value: "order_items"},
				{Name: "fields", Value: []any{"products.department", "order_items.count"}},
			},
			wantErr: "model is required when query_id is not provided; use get_models",
		},
		{
			name: "missing explore",
			params: parameters.ParamValues{
				{Name: "model", Value: "cypress_thelook"},
				{Name: "fields", Value: []any{"products.department", "order_items.count"}},
			},
			wantErr: "explore is required when query_id is not provided; use get_explores",
		},
		{
			name: "missing fields",
			params: parameters.ParamValues{
				{Name: "model", Value: "cypress_thelook"},
				{Name: "explore", Value: "order_items"},
			},
			wantErr: "fields is required when query_id is not provided; use get_dimensions and get_measures",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{}, tc.params, "")
			if tbErr == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(tbErr.Error(), tc.wantErr) {
				t.Errorf("expected error to contain %q, got %q", tc.wantErr, tbErr.Error())
			}
		})
	}
}

func TestInvokeStripsTableCalculationsAndRestoresHiddenFields(t *testing.T) {
	lookercommon.ClearMcpAppStateCacheForTesting()
	defer lookercommon.ClearMcpAppStateCacheForTesting()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var capturedFields []string
	dynamicFieldsJSON := `[{"table_calculation":"pct_of_total","label":"Pct of Total","expression":"${orders.total_sale_price:total} / sum(${orders.total_sale_price})"},{"measure":"custom_avg","label":"Custom Avg","based_on":"orders.sale_price","type":"average"},"ignored_non_map_entry"]`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/77":
			_, _ = w.Write([]byte(`{"id":"77","client_id":"slug77","model":"thelook","view":"orders","fields":["orders.status","orders.count","orders.total_sale_price","custom_avg"],"dynamic_fields":` + `"` + strings.ReplaceAll(dynamicFieldsJSON, `"`, `\"`) + `"` + `,"vis_config":{"type":"looker_column","hidden_fields":["orders.count","pct_of_total","unknown_dotless"]},"can":{"explore":true,"run":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			bodyBytes, _ := io.ReadAll(r.Body)
			var payload struct {
				Fields []string `json:"fields"`
			}
			_ = json.Unmarshal(bodyBytes, &payload)
			capturedFields = payload.Fields
			for _, f := range payload.Fields {
				if f == "pct_of_total" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"message":"table calculation pct_of_total cannot be passed in fields"}`))
					return
				}
			}
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"},"orders.count":{"value":10},"orders.total_sale_price":{"value":250},"custom_avg":{"value":25},"pct_of_total":{"value":1}}],"fields":{"dimensions":[{"name":"orders.status"}],"measures":[{"name":"orders.count"},{"name":"orders.total_sale_price"},{"name":"custom_avg"}],"table_calculations":[{"name":"pct_of_total"}]}}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	params := parameters.ParamValues{
		{Name: "query_id", Value: "77"},
		{Name: "fields", Value: []any{"orders.status", "pct_of_total", "custom_avg"}},
		{Name: "vis_config", Value: `{"type":"looker_bar","hidden_fields":["orders.count","pct_of_total","unknown_dotless"]}`},
	}
	res, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, params, "")
	if tbErr != nil {
		t.Fatalf("Invoke failed when switching chart type with hidden_fields + dynamic_fields: %v", tbErr)
	}
	if slices.Contains(capturedFields, "pct_of_total") {
		t.Errorf("expected table calculation pct_of_total to be stripped from fields, got %v", capturedFields)
	}
	if slices.Contains(capturedFields, "unknown_dotless") {
		t.Errorf("expected unknown dotless hidden_field NOT to be injected into WriteQuery.Fields, got %v", capturedFields)
	}
	for _, want := range []string{"orders.status", "custom_avg", "orders.total_sale_price", "orders.count"} {
		if !slices.Contains(capturedFields, want) {
			t.Errorf("expected field %q to be preserved/restored in WriteQuery.Fields, got %v", want, capturedFields)
		}
	}
	structured, ok := res.(tools.StructuredToolResult)
	if !ok {
		t.Fatalf("expected StructuredToolResult, got %T", res)
	}
	visData, _ := structured.StructuredContent["visualizationData"].(map[string]any)
	queryMeta, _ := visData["query"].(map[string]any)
	if dynSlice, ok := queryMeta["dynamic_fields"].([]any); !ok || len(dynSlice) != 3 {
		t.Errorf("expected queryMeta.dynamic_fields to preserve 3 parsed dynamic field entries, got %#v", queryMeta["dynamic_fields"])
	}
}

func TestInvokeRejectsInvalidVisConfigJSON(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	for _, badVisConfig := range []string{`{invalid-json`, `["not","an","object"]`, `"looker_bar"`} {
		_, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{}, parameters.ParamValues{
			{Name: "query_id", Value: "42"},
			{Name: "vis_config", Value: badVisConfig},
		}, "")
		if tbErr == nil || !strings.Contains(tbErr.Error(), "invalid vis_config") {
			t.Errorf("expected invalid vis_config error for %q, got %v", badVisConfig, tbErr)
		}
	}
}

func TestInvokeSavedQueryRunsSavedDirectlyAndPreservesOptionsOnOverride(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var savedQueryRunCalls int
	var inlineQueryCalls int
	var capturedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/88":
			_, _ = w.Write([]byte(`{"id":"88","slug":"slug88","client_id":"cid88","share_url":"https://looker.example.com/x/slug88","model":"thelook","view":"orders","fields":["orders.status","orders.count"],"limit":"25","column_limit":"10","total":true,"row_total":"right","subtotals":["orders.status"],"fill_fields":["orders.status"],"vis_config":{"type":"looker_grid"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/88/run/json_detail":
			savedQueryRunCalls++
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"},"orders.count":{"value":10}}],"totals_data":{"orders.count":{"value":10}},"fields":{"dimensions":[{"name":"orders.status"}],"measures":[{"name":"orders.count"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			inlineQueryCalls++
			bodyBytes, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(bodyBytes, &capturedBody)
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"},"orders.count":{"value":10}}],"totals_data":{"orders.count":{"value":10}},"fields":{"dimensions":[{"name":"orders.status"}],"measures":[{"name":"orders.count"}]}}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/public/mcp/ui/map_api_key":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	toolParams, err := toolInstance.GetParameters(mockVisLookerSource{})
	if err != nil {
		t.Fatalf("GetParameters failed: %v", err)
	}

	// 1. Unmodified saved query executes RunSavedQuery directly and keeps slug/share_url.
	parsedUnmodified, err := parameters.ParseParams(toolParams, map[string]any{
		"query_id": "88",
	}, nil)
	if err != nil {
		t.Fatalf("ParseParams failed: %v", err)
	}
	unmodifiedRes, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parsedUnmodified, "")
	if tbErr != nil {
		t.Fatalf("Invoke (unmodified) failed: %v", tbErr)
	}
	if savedQueryRunCalls != 1 || inlineQueryCalls != 0 {
		t.Errorf("expected unmodified saved query to call RunSavedQuery once and RunInlineQuery 0 times, got saved=%d inline=%d", savedQueryRunCalls, inlineQueryCalls)
	}
	unmodifiedStructured := unmodifiedRes.(tools.StructuredToolResult)
	if unmodifiedStructured.StructuredContent["slug"] != "slug88" || unmodifiedStructured.StructuredContent["share_url"] != "https://looker.example.com/x/slug88" {
		t.Errorf("expected unmodified saved query to preserve slug and share_url, got slug=%v share_url=%v", unmodifiedStructured.StructuredContent["slug"], unmodifiedStructured.StructuredContent["share_url"])
	}

	// 2. Overridden saved query executes RunInlineQuery while preserving saved limit/totals/column_limit.
	parsedOverridden, err := parameters.ParseParams(toolParams, map[string]any{
		"query_id":   "88",
		"vis_config": `{"type":"looker_column"}`,
	}, nil)
	if err != nil {
		t.Fatalf("ParseParams (overridden) failed: %v", err)
	}
	if _, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parsedOverridden, ""); tbErr != nil {
		t.Fatalf("Invoke (overridden) failed: %v", tbErr)
	}
	if inlineQueryCalls != 1 {
		t.Errorf("expected overridden saved query to call RunInlineQuery once, got %d", inlineQueryCalls)
	}
	if capturedBody["limit"] != "25" {
		t.Errorf("expected saved query limit=25 to be preserved when limit param is omitted, got %v", capturedBody["limit"])
	}
	if capturedBody["column_limit"] != "10" {
		t.Errorf("expected saved query column_limit=10 to be preserved, got %v", capturedBody["column_limit"])
	}
	if capturedBody["total"] != true {
		t.Errorf("expected saved query total=true to be preserved, got %v", capturedBody["total"])
	}
	if capturedBody["row_total"] != "right" {
		t.Errorf("expected saved query row_total=right to be preserved, got %v", capturedBody["row_total"])
	}
}

func TestInvokeSavedQuerySlugLookupAndPreservesExistingPivotsOnFieldOverride(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	numericIDLookupCalled := false
	var capturedFields []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/slug99":
			numericIDLookupCalled = true
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/slug/slug99":
			_, _ = w.Write([]byte(`{"id":"99","slug":"slug99","client_id":"cid99","model":"thelook","view":"orders","fields":["orders.status","orders.created_year","orders.count"],"pivots":["orders.created_year"],"vis_config":{"type":"looker_column"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			bodyBytes, _ := io.ReadAll(r.Body)
			var payload struct {
				Fields []string `json:"fields"`
			}
			_ = json.Unmarshal(bodyBytes, &payload)
			capturedFields = payload.Fields
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"}}],"fields":{"pivots":[{"name":"orders.created_year"}]},"row_totals":{"orders.count":{"value":10}},"subtotals_data":[{"orders.count":{"value":10}}]}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	res, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "query_id", Value: "slug99"},
		{Name: "fields", Value: []any{"orders.status", "orders.count"}},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke failed: %v", tbErr)
	}
	if numericIDLookupCalled {
		t.Errorf("expected non-numeric slug99 to call QueryForSlug first without hitting /api/4.0/queries/slug99")
	}
	if !slices.Contains(capturedFields, "orders.created_year") {
		t.Errorf("expected existing pivot orders.created_year to be retained in WriteQuery.Fields when fields is overridden, got %v", capturedFields)
	}
	structured := res.(tools.StructuredToolResult)
	visData := structured.StructuredContent["visualizationData"].(map[string]any)
	qr := visData["queryResult"].(map[string]any)
	if qr["row_totals"] == nil || qr["subtotals_data"] == nil {
		t.Errorf("expected row_totals and subtotals_data to be preserved in queryResult, got %v", qr)
	}
}

func TestInvokeNonPivotedFatalDetailErrorAndLargePayloadSummary(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	returnLargePayload := false
	createQueryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries":
			createQueryCalls++
			_, _ = w.Write([]byte(`{"id":"101","slug":"slug101","client_id":"cid101"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			if !returnLargePayload {
				_, _ = w.Write([]byte(`{"data":[],"errors":[{"message":"Field 'orders.nonexistent' does not exist","fatal":true}]}`))
				return
			}
			bigText := strings.Repeat("x", 950*1024)
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"` + bigText + `"}}]}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	params := parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.nonexistent"}},
	}
	_, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, params, "")
	if tbErr == nil || !strings.Contains(tbErr.Error(), "Field 'orders.nonexistent' does not exist") {
		t.Fatalf("expected fatal json_detail error on non-pivoted query to return AgentError, got %v", tbErr)
	}
	if createQueryCalls != 0 {
		t.Errorf("expected CreateQuery NOT to be called when inline query returns fatal error, got %d calls", createQueryCalls)
	}

	returnLargePayload = true
	res, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, params, "")
	if tbErr != nil {
		t.Fatalf("unexpected error on large payload: %v", tbErr)
	}
	structured := res.(tools.StructuredToolResult)
	contentMap, ok := structured.Content.(map[string]any)
	if !ok {
		t.Fatalf("expected map summary in Content, got %T", structured.Content)
	}
	if contentMap["status"] != "response_too_large" || contentMap["response_too_large"] != true || contentMap["row_count"] != 1 {
		t.Errorf("expected compact response_too_large summary with row_count=1 in Content, got %v", contentMap)
	}
	if _, hasVisDataInSummary := contentMap["visualizationData"]; hasVisDataInSummary {
		t.Errorf("expected Content summary NOT to include full visualizationData")
	}
	if visData, ok := structured.StructuredContent["visualizationData"].(map[string]any); !ok {
		t.Errorf("expected visualizationData in StructuredContent")
	} else if qr, ok := visData["queryResult"].(map[string]any); !ok {
		t.Errorf("expected queryResult in visualizationData")
	} else if dataSlice, ok := qr["data"].([]any); !ok || len(dataSlice) != 0 {
		t.Errorf("expected oversized queryResult.data to be pruned to empty slice in StructuredContent, got %#v", qr["data"])
	}
	if _, stillTooLarge := lookercommon.ExceedsMCPPayloadLimit(structured.StructuredContent, lookercommon.MaxMCPPayloadBytes); stillTooLarge {
		t.Errorf("expected pruned StructuredContent to fit within MaxMCPPayloadBytes")
	}
	if structured.StructuredContent["slug"] != "slug101" || structured.StructuredContent["client_id"] != "cid101" {
		t.Errorf("expected separate slug=slug101 and client_id=cid101 to be preserved, got slug=%v client_id=%v", structured.StructuredContent["slug"], structured.StructuredContent["client_id"])
	}
	if createQueryCalls != 1 {
		t.Errorf("expected CreateQuery to be called once after successful inline query, got %d", createQueryCalls)
	}
}

func TestInvokeCustomDimensionDoesNotCorruptGroupByAndExploreOverrideDropsStaleHiddenFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var capturedFields []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/55":
			_, _ = w.Write([]byte(`{"id":"55","model":"thelook","view":"orders","fields":["orders.status","orders.count"],"vis_config":{"type":"looker_column","hidden_fields":["orders.internal_id"]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			bodyBytes, _ := io.ReadAll(r.Body)
			var payload struct {
				Fields []string `json:"fields"`
			}
			_ = json.Unmarshal(bodyBytes, &payload)
			capturedFields = payload.Fields
			_, _ = w.Write([]byte(`{"data":[{"order_tier":{"value":"high"},"orders.count":{"value":5}}],"fields":{"dimensions":[{"name":"order_tier"}],"measures":[{"name":"orders.count"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries":
			_, _ = w.Write([]byte(`{"id":"56","slug":"slug56","client_id":"cid56"}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// 1. Custom dimension referencing ${orders.sale_price} must NOT inject orders.sale_price into wq.Fields.
	_, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"order_tier", "orders.count"}},
		{Name: "dynamic_fields", Value: []any{
			map[string]any{
				"dimension":  "order_tier",
				"label":      "Order Tier",
				"expression": "if(${orders.sale_price} > 100, \"high\", \"low\")",
			},
		}},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke with custom dimension failed: %v", tbErr)
	}
	if slices.Contains(capturedFields, "orders.sale_price") {
		t.Errorf("expected custom dimension expression reference orders.sale_price NOT to be added to WriteQuery.Fields, got %v", capturedFields)
	}

	// 2. Overriding explore/fields on a saved query must NOT re-inject stale hidden_fields from the saved query.
	capturedFields = nil
	_, tbErr = toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "query_id", Value: "55"},
		{Name: "explore", Value: "users"},
		{Name: "fields", Value: []any{"users.state", "users.count"}},
		{Name: "vis_config", Value: `{"type":"looker_bar"}`},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke with explore override failed: %v", tbErr)
	}
	if slices.Contains(capturedFields, "orders.internal_id") {
		t.Errorf("expected stale hidden_fields orders.internal_id NOT to be injected after explore/fields override, got %v", capturedFields)
	}
}

func TestInvokeSavedQueryFailFastAndRejectsZeroLimit(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var runSavedCalled bool
	returnStatus := http.StatusUnauthorized
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/4.0/queries/") && strings.HasSuffix(r.URL.Path, "/run/json_detail"):
			runSavedCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/42":
			_, _ = w.Write([]byte(`{"id":"42","model":"thelook","view":"orders","fields":["orders.count"]}`))
		default:
			w.WriteHeader(returnStatus)
			_, _ = w.Write([]byte(`{"message":"denied or missing"}`))
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_visualization",
			Description: "Render visualization tool",
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// 1. 401 on numeric query_id lookup fails fast without calling RunSavedQuery.
	_, tbErr := toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "query_id", Value: "999"},
	}, "")
	if tbErr == nil {
		t.Fatalf("expected error on 401 query lookup")
	}
	if runSavedCalled {
		t.Errorf("expected 401 lookup failure not to fall through to RunSavedQuery")
	}

	// 2. 404 on non-numeric slug fails fast without calling RunSavedQuery.
	returnStatus = http.StatusNotFound
	_, tbErr = toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "query_id", Value: "missingSlug"},
	}, "")
	if tbErr == nil {
		t.Fatalf("expected error on non-numeric slug 404")
	}
	if runSavedCalled {
		t.Errorf("expected non-numeric slug 404 not to fall through to RunSavedQuery")
	}

	// 3. Explicit limit=0 is rejected on saved query override.
	_, tbErr = toolInstance.Invoke(ctx, mockVisLookerSource{settings: settings, sdk: sdk}, parameters.ParamValues{
		{Name: "query_id", Value: "42"},
		{Name: "limit", Value: 0},
	}, "")
	if tbErr == nil || !strings.Contains(tbErr.Error(), "invalid limit") {
		t.Errorf("expected invalid limit error for limit=0 on query_id override, got %v", tbErr)
	}
}

func TestInvokeConsensusEdgeCases(t *testing.T) {
	lookercommon.ClearMcpAppStateCacheForTesting()
	defer lookercommon.ClearMcpAppStateCacheForTesting()

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Custom ui.resource derives a distinct ui://looker/<resource>.html URI.
	customCfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "render_vis_custom",
			Description: "Custom vis",
			UI:          &tools.ToolUIMetadata{Resource: "custom_vis_ui"},
		},
		Type:   "looker-render-visualization",
		Source: "my-instance",
	}
	customTool, err := customCfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("custom Initialize failed: %v", err)
	}
	if gotURI := customTool.(resources.ResourceProvider).GetResources()[0].GetURI(); gotURI != "ui://looker/custom_vis_ui.html" {
		t.Errorf("expected custom resource URI ui://looker/custom_vis_ui.html, got %q", gotURI)
	}

	var savedRunCalls int
	var capturedInline map[string]any
	oversizedFields := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/60":
			// Saved query with explore-scoped clauses + hidden_fields only vis_config.
			_, _ = w.Write([]byte(`{"id":"60","slug":"slug60","share_url":"https://looker.example.com/x/slug60","model":"thelook","view":"orders","fields":["orders.status","orders.count"],"pivots":["orders.created_year"],"sorts":["orders.count desc"],"filters":{"orders.status":"complete"},"filter_expression":"1=1","dynamic_fields":"[{\"dimension\":\"tier\",\"expression\":\"1\"}]","fill_fields":["orders.created_year"],"subtotals":["orders.status"],"vis_config":{"hidden_fields":["orders.internal_id"]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/61":
			// Saved query missing model/view.
			_, _ = w.Write([]byte(`{"id":"61","fields":["orders.count"]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/4.0/queries/60/run/json_detail":
			savedRunCalls++
			_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"complete"}}],"fields":{"dimensions":[{"name":"orders.status"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries/run/json_detail":
			bodyBytes, _ := io.ReadAll(r.Body)
			capturedInline = nil
			_ = json.Unmarshal(bodyBytes, &capturedInline)
			if oversizedFields {
				bigDesc := strings.Repeat("f", 950*1024)
				_, _ = w.Write([]byte(`{"data":[{"orders.status":{"value":"ok"}}],"fields":{"dimensions":[{"name":"orders.status","description":"` + bigDesc + `"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"users.state":{"value":"CA"},"users.count":{"value":3}}],"fields":{"dimensions":[{"name":"users.state"}],"measures":[{"name":"users.count"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/4.0/queries":
			_, _ = w.Write([]byte(`{"id":"62","slug":"slug62","client_id":"cid62"}`))
		case r.URL.Path == "/api/4.0/user":
			_, _ = w.Write([]byte(`{"id":"1","locale":"en"}`))
		case r.URL.Path == "/api/4.0/color_collections/active":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	settings := &rtl.ApiSettings{BaseUrl: server.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *server.Client()
	sdk := v4.NewLookerSDK(session)
	src := mockVisLookerSource{settings: settings, sdk: sdk}

	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{Name: "render_visualization", Description: "Render"},
		Type:       "looker-render-visualization",
		Source:     "my-instance",
	}
	toolInstance, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// 1. vis_config: "{}" on query_id must NOT trigger override (runs RunSavedQuery & preserves slug).
	resEmptyVis, tbErr := toolInstance.Invoke(ctx, src, parameters.ParamValues{
		{Name: "query_id", Value: "60"},
		{Name: "vis_config", Value: "{}"},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke with empty vis_config {} failed: %v", tbErr)
	}
	if savedRunCalls != 1 {
		t.Errorf("expected vis_config={} to run RunSavedQuery directly, got savedRunCalls=%d", savedRunCalls)
	}
	if sc := resEmptyVis.(tools.StructuredToolResult).StructuredContent; sc["slug"] != "slug60" {
		t.Errorf("expected slug60 preserved on vis_config={}, got %v", sc["slug"])
	}

	// 2. Overriding explore + fields WITHOUT vis_config clears stale explore-scoped clauses
	// AND strips hidden_fields from visualizationData.visConfig (falling back to table when emptied).
	resExplore, tbErr := toolInstance.Invoke(ctx, src, parameters.ParamValues{
		{Name: "query_id", Value: "60"},
		{Name: "explore", Value: "users"},
		{Name: "fields", Value: []any{"users.state", "users.count"}},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke with explore override failed: %v", tbErr)
	}
	for _, cleared := range []string{"pivots", "sorts", "filters", "filter_expression", "dynamic_fields", "fill_fields", "subtotals"} {
		if capturedInline[cleared] != nil {
			t.Errorf("expected stale %q to be cleared when explore changes, got %v", cleared, capturedInline[cleared])
		}
	}
	visData := resExplore.(tools.StructuredToolResult).StructuredContent["visualizationData"].(map[string]any)
	effVis := visData["visConfig"].(map[string]any)
	if _, hasHidden := effVis["hidden_fields"]; hasHidden {
		t.Errorf("expected stale hidden_fields to be stripped from visualizationData.visConfig, got %v", effVis)
	}
	if effVis["type"] != "table" {
		t.Errorf("expected fallback visConfig type=table when hidden_fields was only key, got %v", effVis)
	}

	// 3. Saved query missing Model/View with requested override returns AgentError.
	if _, tbErr := toolInstance.Invoke(ctx, src, parameters.ParamValues{
		{Name: "query_id", Value: "61"},
		{Name: "limit", Value: 10},
	}, ""); tbErr == nil || !strings.Contains(tbErr.Error(), "missing model or explore") {
		t.Errorf("expected missing model/explore error when overriding incomplete saved query, got %v", tbErr)
	}

	// 4. Secondary payload pruning drops oversized queryResult.fields so StructuredContent stays within budget.
	oversizedFields = true
	resBigFields, tbErr := toolInstance.Invoke(ctx, src, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.status"}},
	}, "")
	if tbErr != nil {
		t.Fatalf("Invoke with oversized fields failed: %v", tbErr)
	}
	bigStructured := resBigFields.(tools.StructuredToolResult)
	if _, stillTooLarge := lookercommon.ExceedsMCPPayloadLimit(bigStructured.StructuredContent, lookercommon.MaxMCPPayloadBytes); stillTooLarge {
		t.Errorf("expected secondary fields pruning to bring StructuredContent within MaxMCPPayloadBytes")
	}
}
