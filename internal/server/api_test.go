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
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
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

type customAuthHeaderTool struct {
	testutils.MockTool
	headerName    string
	headerNameErr error
	reqAuthErr    error
}

func (t customAuthHeaderTool) RequiresClientAuthorization(s sources.Source) (bool, error) {
	if t.reqAuthErr != nil {
		return false, t.reqAuthErr
	}
	return t.MockTool.RequiresClientAuthorization(s)
}

func (t customAuthHeaderTool) GetAuthTokenHeaderName(sources.Source) (string, error) {
	return t.headerName, t.headerNameErr
}

func (t customAuthHeaderTool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, token tools.AccessToken) (any, util.ToolboxError) {
	return []any{string(token)}, nil
}

func TestToolInvokeCustomAuthHeader(t *testing.T) {
	base := testutils.NewMockTool("custom_auth_tool", "custom auth header tool", "", nil, false, true)
	customTool := customAuthHeaderTool{
		MockTool:   base,
		headerName: "X-Custom-Auth",
	}
	emptyHeaderTool := customAuthHeaderTool{
		MockTool:   testutils.NewMockTool("empty_header_tool", "empty header tool", "", nil, false, true),
		headerName: "   ",
	}
	headerErrTool := customAuthHeaderTool{
		MockTool:      testutils.NewMockTool("header_err_tool", "header err tool", "", nil, false, true),
		headerNameErr: errors.New("boom header"),
	}
	reqAuthErrTool := customAuthHeaderTool{
		MockTool:   testutils.NewMockTool("req_auth_err_tool", "req auth err tool", "", nil, false, true),
		reqAuthErr: errors.New("boom req auth"),
	}

	toolsMap := map[string]tools.Tool{
		customTool.GetName():      customTool,
		emptyHeaderTool.GetName(): emptyHeaderTool,
		headerErrTool.GetName():   headerErrTool,
		reqAuthErrTool.GetName():  reqAuthErrTool,
	}
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, nil)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	testCases := []struct {
		name       string
		toolName   string
		headers    map[string]string
		wantStatus int
		wantResult string
	}{
		{
			name:       "custom header present without Authorization",
			toolName:   customTool.GetName(),
			headers:    map[string]string{"X-Custom-Auth": "Bearer custom-token"},
			wantStatus: http.StatusOK,
			wantResult: `["Bearer custom-token"]`,
		},
		{
			name:       "lowercase custom header matches case-insensitively",
			toolName:   customTool.GetName(),
			headers:    map[string]string{"x-custom-auth": "Bearer custom-token"},
			wantStatus: http.StatusOK,
			wantResult: `["Bearer custom-token"]`,
		},
		{
			name:     "both Authorization and custom header present forwards custom header token",
			toolName: customTool.GetName(),
			headers: map[string]string{
				"Authorization": "Bearer iam-token",
				"X-Custom-Auth": "Bearer custom-token",
			},
			wantStatus: http.StatusOK,
			wantResult: `["Bearer custom-token"]`,
		},
		{
			name:       "only Authorization present fails with 401",
			toolName:   customTool.GetName(),
			headers:    map[string]string{"Authorization": "Bearer iam-token"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "no auth headers fails with 401",
			toolName:   customTool.GetName(),
			headers:    nil,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "empty auth token header name fails with 500",
			toolName:   emptyHeaderTool.GetName(),
			headers:    map[string]string{"Authorization": "Bearer iam-token"},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "GetAuthTokenHeaderName error fails with 500",
			toolName:   headerErrTool.GetName(),
			headers:    map[string]string{"X-Custom-Auth": "Bearer custom-token"},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "RequiresClientAuthorization error fails with 500",
			toolName:   reqAuthErrTool.GetName(),
			headers:    map[string]string{"X-Custom-Auth": "Bearer custom-token"},
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body, err := runRequest(ts, http.MethodPost, fmt.Sprintf("/tool/%s/invoke", tc.toolName), bytes.NewBufferString(`{}`), tc.headers)
			if err != nil {
				t.Fatalf("unexpected error during request: %s", err)
			}
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("unexpected status code: got %d, want %d (body: %s)", resp.StatusCode, tc.wantStatus, string(body))
			}
			if tc.wantStatus == http.StatusOK {
				var got struct {
					Result string `json:"result"`
				}
				if err := json.Unmarshal(body, &got); err != nil {
					t.Fatalf("failed to unmarshal response: %v (body: %s)", err, string(body))
				}
				if got.Result != tc.wantResult {
					t.Fatalf("unexpected result: got %q, want %q", got.Result, tc.wantResult)
				}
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

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestApiRejectsSecureParams(t *testing.T) {
	secureTool := testutils.NewMockTool(
		"secure_tool",
		"Tool with secure parameter",
		"",
		parameters.Parameters{
			parameters.NewStringParameter("query", "user query"),
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:   "tenant_id",
					Type:   parameters.TypeString,
					Desc:   "secure tenant id",
					Secure: true,
				},
			},
		},
		false,
		false,
	)
	normalTool := testutils.NewMockTool(
		"normal_tool",
		"Normal tool",
		"",
		parameters.Parameters{parameters.NewStringParameter("query", "user query")},
		false,
		false,
	)

	toolsMap := map[string]tools.Tool{
		secureTool.GetName(): secureTool,
		normalTool.GetName(): normalTool,
	}
	groups := map[string]group.Group{
		"": group.NewGroup(group.GroupConfig{
			Name:      "",
			ToolNames: []string{secureTool.GetName(), normalTool.GetName()},
		}),
		"mixed": group.NewGroup(group.GroupConfig{
			Name:      "mixed",
			ToolNames: []string{secureTool.GetName(), normalTool.GetName()},
		}),
	}

	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups)
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	// GET /tool/secure_tool and POST /tool/secure_tool/invoke must return 404
	// (matching MCP versions prior to 2026-07-28 without leaking tool existence).
	resp, body, err := runRequest(ts, http.MethodGet, "/tool/secure_tool", nil, nil)
	if err != nil {
		t.Fatalf("GET /tool/secure_tool failed: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /tool/secure_tool status = %d, want 404; body=%s", resp.StatusCode, body)
	}

	resp, body, err = runRequest(ts, http.MethodPost, "/tool/secure_tool/invoke", bytes.NewBufferString(`{"query":"hi","tenant_id":"victim"}`), nil)
	if err != nil {
		t.Fatalf("POST /tool/secure_tool/invoke failed: %v", err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /tool/secure_tool/invoke status = %d, want 404; body=%s", resp.StatusCode, body)
	}

	// Both default and named toolset endpoints must omit secure_tool while exposing normal_tool.
	for _, path := range []string{"/toolset", "/toolset/mixed"} {
		resp, body, err = runRequest(ts, http.MethodGet, path, nil, nil)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200; body=%s", path, resp.StatusCode, body)
		}
		var m tools.ToolsetManifest
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatalf("unmarshal ToolsetManifest for %s: %v", path, err)
		}
		if _, found := m.ToolsManifest["secure_tool"]; found {
			t.Fatalf("%s unexpectedly exposed secure_tool: %+v", path, m.ToolsManifest)
		}
		if _, found := m.ToolsManifest["normal_tool"]; !found {
			t.Fatalf("%s missing normal_tool: %+v", path, m.ToolsManifest)
		}
	}

	// Non-secure AgentError continues returning HTTP 200 with error payload.
	resp, body, err = runRequest(ts, http.MethodPost, "/tool/normal_tool/invoke", bytes.NewBufferString(`{}`), nil)
	if err != nil {
		t.Fatalf("POST /tool/normal_tool/invoke failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /tool/normal_tool/invoke status = %d, want 200; body=%s", resp.StatusCode, body)
	}
	var res resultResponse
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("unmarshal resultResponse: %v", err)
	}
	if !strings.Contains(res.Result, `parameter \"query\" is required`) {
		t.Fatalf("expected missing parameter error in result, got %q", res.Result)
	}
}
