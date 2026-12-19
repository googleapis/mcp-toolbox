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
	"sync"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func TestToolInvokeSecureParamsRedactionAndErrors(t *testing.T) {
	secureTool := testutils.NewMockTool(
		"secure_api_tool",
		"Tool with secure parameter",
		"",
		parameters.Parameters{
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "api_key",
					Type:           parameters.TypeString,
					Desc:           "Secure API key",
					Secure:         true,
					AllowedValues:  []any{"^allowed-.*"},
					ExcludedValues: []any{"allowed-banned"},
				},
			},
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "api_key_copy",
					Type:           parameters.TypeString,
					Desc:           "Copied secure key",
					ValueFromParam: "api_key",
				},
			},
			parameters.NewStringParameter("query", "Standard query"),
		},
		false,
		false,
	)

	var outBuf, errBuf syncBuffer
	debugLogger, err := log.NewStdLogger(&outBuf, &errBuf, "debug")
	if err != nil {
		t.Fatalf("unable to initialize debug logger: %s", err)
	}

	toolsMap := map[string]tools.Tool{"secure_api_tool": secureTool}
	g := group.NewGroup(group.GroupConfig{
		Name:      "",
		ToolNames: []string{"secure_api_tool"},
	})
	groups := map[string]group.Group{"": g}
	r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups, func(s *Server) {
		s.logger = debugLogger
	})
	defer shutdown()
	ts := runServer(r, false)
	defer ts.Close()

	t.Run("successful invocation redacts secure parameter in debug logs", func(t *testing.T) {
		const validSecret = "allowed-super-secret-123"
		reqBody := fmt.Sprintf(`{"api_key": %q, "query": "visible-query"}`, validSecret)
		resp, body, err := runRequest(ts, http.MethodPost, "/tool/secure_api_tool/invoke", strings.NewReader(reqBody), nil)
		if err != nil {
			t.Fatalf("unexpected error during request: %s", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status code = %d, want %d; body = %s", resp.StatusCode, http.StatusOK, string(body))
		}
		logs := outBuf.String() + errBuf.String()
		if !strings.Contains(logs, "invocation params:") {
			t.Fatalf("expected 'invocation params:' in debug logs, got: %q", logs)
		}
		if !strings.Contains(logs, "{api_key [REDACTED]}") || !strings.Contains(logs, "{api_key_copy [REDACTED]}") {
			t.Errorf("expected redacted secure params in debug logs, got: %q", logs)
		}
		if !strings.Contains(logs, "{query visible-query}") {
			t.Errorf("expected non-secure param in debug logs, got: %q", logs)
		}
		if strings.Contains(logs, validSecret) {
			t.Errorf("debug logs leaked secret %q: %q", validSecret, logs)
		}
	})

	t.Run("secure parameter validation failure returns HTTP 400 without leaking secret", func(t *testing.T) {
		tcs := []struct {
			name        string
			reqBody     string
			secret      string
			errContains string
		}{
			{
				name:        "allowedValues failure",
				reqBody:     `{"api_key": "secret-bad-api-key", "query": "visible-query"}`,
				secret:      "secret-bad-api-key",
				errContains: `invalid secure parameter "api_key": is not an allowed value`,
			},
			{
				name:        "excludedValues failure",
				reqBody:     `{"api_key": "allowed-banned", "query": "visible-query"}`,
				secret:      "allowed-banned",
				errContains: `invalid secure parameter "api_key": is an excluded value`,
			},
			{
				name:        "type mismatch",
				reqBody:     `{"api_key": 999888777, "query": "visible-query"}`,
				secret:      "999888777",
				errContains: `invalid secure parameter "api_key": invalid type, expected "string"`,
			},
			{
				name:        "missing required secure parameter",
				reqBody:     `{"query": "visible-query"}`,
				errContains: `invalid secure parameter "api_key": value is required`,
			},
		}

		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				resp, body, err := runRequest(ts, http.MethodPost, "/tool/secure_api_tool/invoke", strings.NewReader(tc.reqBody), nil)
				if err != nil {
					t.Fatalf("unexpected error during request: %s", err)
				}
				if resp.StatusCode != http.StatusBadRequest {
					t.Fatalf("status code = %d, want %d; body = %s", resp.StatusCode, http.StatusBadRequest, string(body))
				}
				var got map[string]any
				if err := json.Unmarshal(body, &got); err != nil {
					t.Fatalf("failed to unmarshal response: %s", err)
				}
				if got["status"] != http.StatusText(http.StatusBadRequest) {
					t.Errorf("status text = %v, want %q", got["status"], http.StatusText(http.StatusBadRequest))
				}
				errMsg, _ := got["error"].(string)
				if !strings.Contains(errMsg, tc.errContains) {
					t.Errorf("error = %q, want substring %q", errMsg, tc.errContains)
				}
				if tc.secret != "" {
					if strings.Contains(string(body), tc.secret) {
						t.Errorf("response body leaked secret %q: %s", tc.secret, string(body))
					}
					if strings.Contains(outBuf.String()+errBuf.String(), tc.secret) {
						t.Errorf("debug logs leaked secret %q: %s", tc.secret, outBuf.String()+errBuf.String())
					}
				}
			})
		}
	})

	t.Run("non-secure AgentError continues returning 200", func(t *testing.T) {
		reqBody := `{"api_key": "allowed-ok"}`
		resp, body, err := runRequest(ts, http.MethodPost, "/tool/secure_api_tool/invoke", strings.NewReader(reqBody), nil)
		if err != nil {
			t.Fatalf("unexpected error during request: %s", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status code = %d, want %d; body = %s", resp.StatusCode, http.StatusOK, string(body))
		}
		var rr resultResponse
		if err := json.Unmarshal(body, &rr); err != nil {
			t.Fatalf("failed to unmarshal resultResponse: %s", err)
		}
		var errPayload map[string]string
		if err := json.Unmarshal([]byte(rr.Result), &errPayload); err != nil {
			t.Fatalf("failed to unmarshal inner error JSON %q: %s", rr.Result, err)
		}
		if errPayload["error"] != `parameter "query" is required` {
			t.Errorf("errPayload[error] = %q, want %q", errPayload["error"], `parameter "query" is required`)
		}
	})
}

type failingInvokeTool struct {
	testutils.MockTool
	invokeErr util.ToolboxError
}

func (f failingInvokeTool) Invoke(_ context.Context, _ sources.Source, _ parameters.ParamValues, _ tools.AccessToken) (any, util.ToolboxError) {
	return nil, f.invokeErr
}

func TestApiLogsRawInternalErrorOnceAndSanitizesResponse(t *testing.T) {
	const secretHost = "psc-internal-10-0-0-42.private.internal:443"

	tcs := []struct {
		name         string
		rawErr       error
		wantStatus   int
		wantErrLog   bool
		wantDebugLog bool
	}{
		{
			name:       "5xx backend error logs raw once at ERROR",
			rawErr:     status.Error(grpccodes.Internal, "panic at "+secretHost),
			wantStatus: http.StatusInternalServerError,
			wantErrLog: true,
		},
		{
			name:       "ADC 403 error maps to 500 and logs raw once at ERROR",
			rawErr:     status.Error(grpccodes.PermissionDenied, "adc denied on "+secretHost),
			wantStatus: http.StatusInternalServerError,
			wantErrLog: true,
		},
		{
			name:         "Canceled maps to 499 and logs raw once at DEBUG",
			rawErr:       status.Error(grpccodes.Canceled, "canceled at "+secretHost),
			wantStatus:   util.StatusClientClosedRequest,
			wantDebugLog: true,
		},
		{
			name:         "ResourceExhausted AgentError returns 200 and logs raw once at DEBUG",
			rawErr:       status.Error(grpccodes.ResourceExhausted, "quota exceeded"),
			wantStatus:   http.StatusOK,
			wantDebugLog: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf, errBuf syncBuffer
			logger, err := log.NewStdLogger(&outBuf, &errBuf, "debug")
			if err != nil {
				t.Fatalf("NewStdLogger: %v", err)
			}

			tool := failingInvokeTool{
				MockTool:  testutils.NewMockTool("err_tool", "Failing tool", "", nil, false, false),
				invokeErr: util.ProcessGcpError(tc.rawErr),
			}
			toolsMap := map[string]tools.Tool{"err_tool": tool}
			groups := map[string]group.Group{"": group.NewGroup(group.GroupConfig{Name: "", ToolNames: []string{"err_tool"}})}
			r, shutdown := setUpServer(t, "api", toolsMap, nil, nil, nil, groups, func(s *Server) {
				s.logger = logger
			})
			defer shutdown()
			ts := runServer(r, false)
			defer ts.Close()

			resp, body, err := runRequest(ts, http.MethodPost, "/tool/err_tool/invoke", strings.NewReader(`{}`), nil)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", resp.StatusCode, tc.wantStatus, string(body))
			}
			if strings.Contains(string(body), secretHost) {
				t.Fatalf("response body leaked secret host: %s", string(body))
			}

			wantMarker := tc.rawErr.Error()
			errLogs := errBuf.String()
			outLogs := outBuf.String()
			if tc.wantErrLog {
				if got := strings.Count(errLogs, wantMarker); got != 1 {
					t.Fatalf("expected raw error logged once at ERROR, got %d; err=%q out=%q", got, errLogs, outLogs)
				}
			} else if strings.Contains(errLogs, wantMarker) {
				t.Fatalf("unexpected ERROR log: %q", errLogs)
			}
			if tc.wantDebugLog {
				if got := strings.Count(outLogs, wantMarker); got != 1 {
					t.Fatalf("expected raw error logged once at DEBUG, got %d; out=%q err=%q", got, outLogs, errLogs)
				}
			}
		})
	}
}
