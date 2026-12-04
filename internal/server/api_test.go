// Copyright 2024 Google LLC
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

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestToolsetEndpoint(t *testing.T) {
	mockTools := []testutils.MockTool{testutils.MockTool1, testutils.MockTool2}
	toolsMap, _, _, _, groups := testutils.SetUpPrimitives(t, mockTools, nil, nil, nil)
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	// wantResponse is a struct for checks against test cases
	type wantResponse struct {
		statusCode int
		isErr      bool
		version    string
		tools      []string
	}

	testCases := []struct {
		name        string
		toolsetName string
		want        wantResponse
	}{
		{
			name:        "'default' manifest",
			toolsetName: "",
			want: wantResponse{
				statusCode: http.StatusOK,
				version:    testutils.MockVersionString,
				tools:      []string{testutils.MockTool1.GetName(), testutils.MockTool2.GetName()},
			},
		},
		{
			name:        "invalid toolset name",
			toolsetName: "some_imaginary_toolset",
			want: wantResponse{
				statusCode: http.StatusNotFound,
				isErr:      true,
			},
		},
		{
			name:        "single toolset 1",
			toolsetName: "tool1_only",
			want: wantResponse{
				statusCode: http.StatusOK,
				version:    testutils.MockVersionString,
				tools:      []string{testutils.MockTool1.GetName()},
			},
		},
		{
			name:        "single toolset 2",
			toolsetName: "tool2_only",
			want: wantResponse{
				statusCode: http.StatusOK,
				version:    testutils.MockVersionString,
				tools:      []string{testutils.MockTool2.GetName()},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body, err := runRequest(ts, http.MethodGet, fmt.Sprintf("/toolset/%s", tc.toolsetName), nil, nil)
			if err != nil {
				t.Fatalf("unexpected error during request: %s", err)
			}

			if contentType := resp.Header.Get("Content-type"); contentType != "application/json" {
				t.Fatalf("unexpected content-type header: want %s, got %s", "application/json", contentType)
			}

			if resp.StatusCode != tc.want.statusCode {
				t.Logf("response body: %s", body)
				t.Fatalf("unexpected status code: want %d, got %d", tc.want.statusCode, resp.StatusCode)
			}
			if tc.want.isErr {
				// skip the rest of the checks if this is an error case
				return
			}
			var m tools.ToolsetManifest
			err = json.Unmarshal(body, &m)
			if err != nil {
				t.Fatalf("unable to parse ToolsetManifest: %s", err)
			}
			// Check the version is correct
			if m.ServerVersion != tc.want.version {
				t.Fatalf("unexpected ServerVersion: want %q, got %q", tc.want.version, m.ServerVersion)
			}
			// validate that the tools in the toolset are correct
			for _, name := range tc.want.tools {
				_, ok := m.ToolsManifest[name]
				if !ok {
					t.Errorf("%q tool not found in manifest", name)
				}
			}
		})
	}
}

func TestToolGetEndpoint(t *testing.T) {
	mockTools := []testutils.MockTool{testutils.MockTool1, testutils.MockTool2}
	toolsMap, _, _, _, groups := testutils.SetUpPrimitives(t, mockTools, nil, nil, nil)
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	// wantResponse is a struct for checks against test cases
	type wantResponse struct {
		statusCode int
		isErr      bool
		version    string
		tools      []string
	}

	testCases := []struct {
		name     string
		toolName string
		want     wantResponse
	}{
		{
			name:     "tool1",
			toolName: testutils.MockTool1.GetName(),
			want: wantResponse{
				statusCode: http.StatusOK,
				version:    testutils.MockVersionString,
				tools:      []string{testutils.MockTool1.GetName()},
			},
		},
		{
			name:     "tool2",
			toolName: testutils.MockTool2.GetName(),
			want: wantResponse{
				statusCode: http.StatusOK,
				version:    testutils.MockVersionString,
				tools:      []string{testutils.MockTool2.GetName()},
			},
		},
		{
			name:     "invalid tool",
			toolName: "some_imaginary_tool",
			want: wantResponse{
				statusCode: http.StatusNotFound,
				isErr:      true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body, err := runRequest(ts, http.MethodGet, fmt.Sprintf("/tool/%s", tc.toolName), nil, nil)
			if err != nil {
				t.Fatalf("unexpected error during request: %s", err)
			}

			if contentType := resp.Header.Get("Content-type"); contentType != "application/json" {
				t.Fatalf("unexpected content-type header: want %s, got %s", "application/json", contentType)
			}

			if resp.StatusCode != tc.want.statusCode {
				t.Logf("response body: %s", body)
				t.Fatalf("unexpected status code: want %d, got %d", tc.want.statusCode, resp.StatusCode)
			}
			if tc.want.isErr {
				// skip the rest of the checks if this is an error case
				return
			}
			var m tools.ToolsetManifest
			err = json.Unmarshal(body, &m)
			if err != nil {
				t.Fatalf("unable to parse ToolsetManifest: %s", err)
			}
			// Check the version is correct
			if m.ServerVersion != tc.want.version {
				t.Fatalf("unexpected ServerVersion: want %q, got %q", tc.want.version, m.ServerVersion)
			}
			// validate that the tools in the toolset are correct
			for _, name := range tc.want.tools {
				_, ok := m.ToolsManifest[name]
				if !ok {
					t.Errorf("%q tool not found in manifest", name)
				}
			}
		})
	}
}

func TestToolInvokeEndpoint(t *testing.T) {
	mockTools := []testutils.MockTool{testutils.MockTool1, testutils.MockTool2, testutils.MockTool4, testutils.MockTool5}
	toolsMap, _, _, _, groups := testutils.SetUpPrimitives(t, mockTools, nil, nil, nil)
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	testCases := []struct {
		name        string
		toolName    string
		requestBody io.Reader
		want        string
		isErr       bool
	}{
		{
			name:        "tool without param",
			toolName:    testutils.MockTool1.GetName(),
			requestBody: bytes.NewBuffer([]byte(`{}`)),
			want:        "{result:[no_params]}\n",
			isErr:       false,
		},
		{
			name:        "tool with params",
			toolName:    testutils.MockTool2.GetName(),
			requestBody: bytes.NewBuffer([]byte(`{"param1": 1, "param2": 2}`)),
			want:        "{result:[some_params]}\n",
			isErr:       false,
		},
		{
			name:        "invalid tool",
			toolName:    "some_imaginary_tool",
			requestBody: bytes.NewBuffer([]byte(`{}`)),
			want:        "",
			isErr:       true,
		},
		{
			name:        "unauthorized tools",
			toolName:    testutils.MockTool4.GetName(),
			requestBody: bytes.NewBuffer([]byte(`{}`)),
			want:        "",
			isErr:       true,
		},
		{
			name:        "tool requiring client auth",
			toolName:    testutils.MockTool5.GetName(),
			requestBody: bytes.NewBuffer([]byte(`{}`)),
			want:        "",
			isErr:       true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body, err := runRequest(ts, http.MethodPost, fmt.Sprintf("/tool/%s/invoke", tc.toolName), tc.requestBody, nil)
			if err != nil {
				t.Fatalf("unexpected error during request: %s", err)
			}

			if contentType := resp.Header.Get("Content-type"); contentType != "application/json" {
				t.Fatalf("unexpected content-type header: want %s, got %s", "application/json", contentType)
			}

			if resp.StatusCode != http.StatusOK {
				if tc.isErr == true {
					return
				}
				t.Fatalf("response status code is not 200, got %d, %s", resp.StatusCode, string(body))
			}

			got := string(body)

			// Remove `\` and `"` for string comparison
			got = strings.ReplaceAll(got, "\\", "")
			want := strings.ReplaceAll(tc.want, "\\", "")
			got = strings.ReplaceAll(got, "\"", "")
			want = strings.ReplaceAll(want, "\"", "")

			if got != want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApiRequestBodyLimit(t *testing.T) {
	mockTools := []testutils.MockTool{testutils.MockTool1, testutils.MockTool2}
	toolsMap, _, _, _, groups := testutils.SetUpPrimitives(t, mockTools, nil, nil, nil)
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	limit := int(DefaultHTTPMaxRequestBytes)
	tooLarge := []byte(fmt.Sprintf(`{"param":"%s"}`, strings.Repeat("x", limit)))
	resp, body, err := runRequest(ts, http.MethodPost, fmt.Sprintf("/tool/%s/invoke", testutils.MockTool1.GetName()), bytes.NewReader(tooLarge), nil)
	if err != nil {
		t.Fatalf("unexpected error during request: %s", err)
	}

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("unexpected status: got %d, want %d", resp.StatusCode, http.StatusRequestEntityTooLarge)
	}

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unexpected error unmarshalling body: %s", err)
	}
	if got["status"] != http.StatusText(http.StatusRequestEntityTooLarge) {
		t.Fatalf("unexpected status text: got %v, want %s", got["status"], http.StatusText(http.StatusRequestEntityTooLarge))
	}
	wantError := fmt.Sprintf("request body exceeds %d bytes", DefaultHTTPMaxRequestBytes)
	if got["error"] != wantError {
		t.Fatalf("unexpected error message: got %v, want %s", got["error"], wantError)
	}
}

func TestApiRequestBodyLimitOverride(t *testing.T) {
	mockTools := []testutils.MockTool{testutils.MockTool1, testutils.MockTool2}
	toolsMap, _, _, _, groups := testutils.SetUpPrimitives(t, mockTools, nil, nil, nil)
	customLimit := int64(1 << 20)
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups, withHTTPMaxRequestBytes(customLimit))
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	tooLarge := []byte(fmt.Sprintf(`{"param":"%s"}`, strings.Repeat("x", int(customLimit))))
	resp, body, err := runRequest(ts, http.MethodPost, fmt.Sprintf("/tool/%s/invoke", testutils.MockTool1.GetName()), bytes.NewReader(tooLarge), nil)
	if err != nil {
		t.Fatalf("unexpected error during request: %s", err)
	}

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("unexpected status: got %d, want %d", resp.StatusCode, http.StatusRequestEntityTooLarge)
	}

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unexpected error unmarshalling body: %s", err)
	}
	if got["status"] != http.StatusText(http.StatusRequestEntityTooLarge) {
		t.Fatalf("unexpected status text: got %v, want %s", got["status"], http.StatusText(http.StatusRequestEntityTooLarge))
	}
	wantError := fmt.Sprintf("request body exceeds %d bytes", customLimit)
	if got["error"] != wantError {
		t.Fatalf("unexpected error message: got %v, want %s", got["error"], wantError)
	}
}

type stubAPIAuthService struct {
	name   string
	claims map[string]any
}

func (a stubAPIAuthService) AuthServiceType() string { return "generic" }
func (a stubAPIAuthService) GetName() string         { return a.name }
func (a stubAPIAuthService) GetClaimsFromHeader(_ context.Context, h http.Header) (map[string]any, error) {
	if h.Get(a.name+"_token") == "" {
		return nil, nil
	}
	return a.claims, nil
}
func (a stubAPIAuthService) ToConfig() auth.AuthServiceConfig { return nil }

func TestApiDebugLogRedaction(t *testing.T) {
	const secretClaim = "super-secret-user-99"
	authTool := testutils.NewMockTool(
		"auth_tool",
		"Tool with authServices parameter",
		"",
		parameters.Parameters{
			parameters.NewStringParameter("query", "user query"),
			parameters.NewStringParameter("app_user_id", "verified user id", parameters.WithStringAuth([]parameters.ParamAuthService{
				{Name: "my_auth", Field: "sub"},
			})),
		},
		false,
		false,
	)
	authTool.ReturnParamsInInvoke = true

	intAuthTool := testutils.NewMockTool(
		"int_auth_tool",
		"Tool with integer authServices parameter",
		"",
		parameters.Parameters{
			parameters.NewStringParameter("query", "user query"),
			parameters.NewIntParameter("app_org_id", "verified org id", parameters.WithIntAuth([]parameters.ParamAuthService{
				{Name: "my_auth", Field: "sub"},
			})),
		},
		false,
		false,
	)

	toolsMap := map[string]tools.Tool{
		authTool.GetName():    authTool,
		intAuthTool.GetName(): intAuthTool,
	}
	groups := map[string]group.Group{
		"": group.NewGroup(group.GroupConfig{
			Name:      "",
			ToolNames: []string{authTool.GetName(), intAuthTool.GetName()},
		}),
	}
	authServices := map[string]auth.AuthService{
		"my_auth": stubAPIAuthService{
			name:   "my_auth",
			claims: map[string]any{"sub": secretClaim},
		},
	}

	var logBuf bytes.Buffer
	debugLogger, err := log.NewStdLogger(&logBuf, io.Discard, "debug")
	if err != nil {
		t.Fatalf("failed to create debug logger: %v", err)
	}

	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups, func(s *Server) {
		s.logger = debugLogger
		s.PrimitiveMgr = primitives.NewPrimitiveManager(nil, authServices, nil, toolsMap, nil, nil, nil, groups)
	})
	defer shutdown()
	ts := runServer(r, false)

	resp, body, err := runRequest(
		ts,
		http.MethodPost,
		fmt.Sprintf("/tool/%s/invoke", authTool.GetName()),
		bytes.NewBufferString(`{"query":"show my revenue","app_user_id":"spoofed-user"}`),
		map[string]string{"my_auth_token": "valid-jwt"},
	)
	if err != nil {
		ts.Close()
		t.Fatalf("invoke failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		ts.Close()
		t.Fatalf("status = %d, want 200; body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), secretClaim) || strings.Contains(string(body), "spoofed-user") {
		ts.Close()
		t.Fatalf("expected verified authServices claim in tool invoke result, got: %s", body)
	}

	// Trigger a ParseParams failure on the sensitive integer authServices parameter.
	badResp, badBody, err := runRequest(
		ts,
		http.MethodPost,
		fmt.Sprintf("/tool/%s/invoke", intAuthTool.GetName()),
		bytes.NewBufferString(`{"query":"show my revenue"}`),
		map[string]string{"my_auth_token": "valid-jwt"},
	)
	ts.Close()
	if err != nil {
		t.Fatalf("invalid-claim invoke failed: %v", err)
	}
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body=%s", badResp.StatusCode, badBody)
	}
	if strings.Contains(string(badBody), secretClaim) {
		t.Fatalf("401 error body leaked authServices claim %q: %s", secretClaim, badBody)
	}

	logs := logBuf.String()
	if strings.Contains(logs, secretClaim) {
		t.Fatalf("DEBUG logs leaked authServices claim %q:\n%s", secretClaim, logs)
	}
	if !strings.Contains(logs, "{app_user_id:<REDACTED>}") {
		t.Fatalf("DEBUG logs missing redacted marker {app_user_id:<REDACTED>}:\n%s", logs)
	}
	if !strings.Contains(logs, "{query:show my revenue}") {
		t.Fatalf("DEBUG logs missing non-sensitive query param:\n%s", logs)
	}
}
