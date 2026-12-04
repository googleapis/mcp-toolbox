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

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/telemetry"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

type mockResourceProviderTool struct {
	tools.Tool
	name      string
	resources []resources.Resource
}

func (m *mockResourceProviderTool) GetName() string {
	return m.name
}

func (m *mockResourceProviderTool) GetResources() []resources.Resource {
	return m.resources
}

func TestRegisterDynamicResources(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create logger context: %v", err)
	}
	l, err := util.LoggerFromContext(ctx)
	if err != nil {
		t.Fatalf("failed to get logger from context: %v", err)
	}

	readFn := func(ctx context.Context) (string, error) {
		return "<html></html>", nil
	}

	existingRes := resources.NewDynamicUIResource("existing_res", "ui://test/existing.html", "existing", nil, nil, readFn)
	validRes := resources.NewDynamicUIResource("valid_res", "ui://test/valid.html", "valid", nil, nil, readFn)
	emptyNameRes := resources.NewDynamicUIResource("", "ui://test/empty_name.html", "empty name", nil, nil, readFn)
	emptyURIRes := resources.NewDynamicUIResource("empty_uri_res", "", "empty uri", nil, nil, readFn)
	invalidURIRes := resources.NewDynamicUIResource("invalid_uri_res", "://bad-uri", "invalid uri", nil, nil, readFn)
	wrongSchemeRes := resources.NewDynamicUIResource("wrong_scheme_res", "https://example.com/ui.html", "wrong scheme", nil, nil, readFn)
	duplicateRes := resources.NewDynamicUIResource("existing_res", "ui://test/dup.html", "duplicate", nil, nil, readFn)

	toolsMap := map[string]tools.Tool{
		"mock_tool": &mockResourceProviderTool{
			name: "mock_tool",
			resources: []resources.Resource{
				validRes,
				emptyNameRes,
				emptyURIRes,
				invalidURIRes,
				wrongSchemeRes,
				duplicateRes,
			},
		},
	}

	resourcesMap := map[string]resources.Resource{
		"existing_res": existingRes,
	}

	registerDynamicResources(ctx, toolsMap, resourcesMap, l)

	if len(resourcesMap) != 2 {
		t.Fatalf("expected 2 resources in resourcesMap, got %d: %v", len(resourcesMap), resourcesMap)
	}
	if resourcesMap["valid_res"] != validRes {
		t.Errorf("expected valid_res to be registered")
	}
	if resourcesMap["existing_res"] != existingRes {
		t.Errorf("expected existing_res not to be overwritten by duplicate")
	}
}

type dynamicResourceMockAuth struct {
	name string
}

func (a dynamicResourceMockAuth) AuthServiceType() string { return "mock" }
func (a dynamicResourceMockAuth) GetName() string         { return a.name }
func (a dynamicResourceMockAuth) GetClaimsFromHeader(_ context.Context, h http.Header) (map[string]any, error) {
	if h.Get(a.name+"_token") == "valid" {
		return map[string]any{"sub": "user"}, nil
	}
	return nil, nil
}
func (a dynamicResourceMockAuth) ToConfig() auth.AuthServiceConfig { return nil }

func TestDynamicUIResourceMCPAuth(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("failed to create logger context: %v", err)
	}
	l, err := util.LoggerFromContext(ctx)
	if err != nil {
		t.Fatalf("failed to get logger from context: %v", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("failed to create instrumentation: %v", err)
	}

	called := false
	dynRes := resources.NewDynamicUIResource("auth_dyn_ui", "ui://test/auth.html", "auth ui", nil, nil, func(context.Context) (string, error) {
		called = true
		return "<html><body>secret</body></html>", nil
	})
	dynRes.SetAuthRequired([]string{"my-auth"})

	resourcesMap := map[string]resources.Resource{dynRes.GetName(): dynRes}
	authServices := map[string]auth.AuthService{"my-auth": dynamicResourceMockAuth{name: "my-auth"}}
	defaultGroup, err := group.GroupConfig{Name: ""}.Initialize(nil, nil, resourcesMap, nil)
	if err != nil {
		t.Fatalf("failed to initialize default group: %v", err)
	}
	pm := primitives.NewPrimitiveManager(nil, authServices, nil, nil, nil, resourcesMap, nil, map[string]group.Group{"": defaultGroup})

	s := &Server{
		version:             "0.0.0",
		logger:              l,
		instrumentation:     instrumentation,
		PrimitiveMgr:        pm,
		httpMaxRequestBytes: 1 << 20,
	}
	r, err := mcpRouter(s)
	if err != nil {
		t.Fatalf("failed to build mcpRouter: %v", err)
	}
	ts := httptest.NewServer(r)
	defer ts.Close()

	reqPayload := map[string]any{
		"jsonrpc": "2.0",
		"id":      "read-1",
		"method":  "resources/read",
		"params": map[string]any{
			"uri": "ui://test/auth.html",
		},
	}
	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}

	// Unauthenticated request must return HTTP 401 and skip ReadFunc.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2024-11-05")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("failed to send unauthenticated request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected HTTP 401 Unauthorized, got %d", resp.StatusCode)
	}
	if called {
		t.Fatal("expected ReadFunc not to be called for unauthorized request")
	}

	// Authenticated request must return HTTP 200 and execute ReadFunc.
	authReq, err := http.NewRequest(http.MethodPost, ts.URL+"/", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatalf("failed to create authenticated request: %v", err)
	}
	authReq.Header.Set("Content-Type", "application/json")
	authReq.Header.Set("MCP-Protocol-Version", "2024-11-05")
	authReq.Header.Set("my-auth_token", "valid")
	authResp, err := ts.Client().Do(authReq)
	if err != nil {
		t.Fatalf("failed to send authenticated request: %v", err)
	}
	defer authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200 OK, got %d", authResp.StatusCode)
	}
	if !called {
		t.Fatal("expected ReadFunc to be called for authorized request")
	}
}
