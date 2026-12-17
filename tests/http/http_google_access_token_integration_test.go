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

package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestHttpToolSendsGoogleAccessToken(t *testing.T) {
	const accessToken = "test-adc-access-token"
	var tokenRequests atomic.Int32
	var upstreamRequests atomic.Int32
	var rejectToken atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenRequests.Add(1)
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if got, want := r.Form.Get("grant_type"), "refresh_token"; got != want {
				http.Error(w, "unexpected grant type", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if rejectToken.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "provider diagnostic"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": accessToken,
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
		case "/protected":
			upstreamRequests.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(strings.Join(r.Header.Values("Authorization"), ",")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	credentials := map[string]string{
		"type":          "authorized_user",
		"client_id":     "test-client-id",
		"client_secret": "test-client-secret",
		"refresh_token": "test-refresh-token",
		"token_uri":     upstream.URL + "/token",
	}
	credentialsJSON, err := json.Marshal(credentials)
	if err != nil {
		t.Fatalf("unable to marshal credentials: %s", err)
	}
	credentialsPath := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(credentialsPath, credentialsJSON, 0o600); err != nil {
		t.Fatalf("unable to write credentials: %s", err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", credentialsPath)

	const parameterHeader = "Bearer parameter-token"
	cases := []struct {
		name        string
		enableADC   bool
		toolHeader  bool
		headerParam bool
		rejectToken bool
		invocations int32
		wantStatus  int
		wantHeader  string
	}{
		{name: "source-header", enableADC: true, invocations: 1, wantStatus: http.StatusOK, wantHeader: "Bearer " + accessToken},
		{name: "tool-header", enableADC: true, toolHeader: true, invocations: 1, wantStatus: http.StatusOK, wantHeader: "Bearer " + accessToken},
		{name: "header-param-and-cache", enableADC: true, toolHeader: true, headerParam: true, invocations: 2, wantStatus: http.StatusOK, wantHeader: "Bearer " + accessToken},
		{name: "disabled", toolHeader: true, headerParam: true, rejectToken: true, invocations: 1, wantStatus: http.StatusOK, wantHeader: parameterHeader},
		{name: "token-rejected", enableADC: true, rejectToken: true, invocations: 1, wantStatus: http.StatusInternalServerError},
	}
	toolConfigs := make(map[string]any, len(cases))
	for _, tc := range cases {
		config := map[string]any{
			"type":                  HttpToolType,
			"source":                "my-http-source",
			"method":                "GET",
			"path":                  "/protected",
			"description":           "Call a test endpoint and echo its Authorization header.",
			"sendGoogleAccessToken": tc.enableADC,
		}
		if tc.toolHeader {
			config["headers"] = map[string]string{"AUTHORIZATION": "Bearer tool-token"}
		}
		if tc.headerParam {
			config["headerParams"] = []map[string]string{{"name": "authorization", "type": "string", "description": "Test Authorization header."}}
		}
		toolConfigs[tc.name] = config
	}
	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-http-source": map[string]any{
				"type":                 HttpSourceType,
				"baseUrl":              upstream.URL,
				"allowPrivateNetworks": true,
				"headers":              map[string]string{"Authorization": "Bearer source-token"},
			},
		},
		"tools": toolConfigs,
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, "--enable-api")
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()
	defer cmd.Close()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rejectToken.Store(tc.rejectToken)
			initialTokens, initialRequests := tokenRequests.Load(), upstreamRequests.Load()
			params := `{}`
			if tc.headerParam {
				params = `{"authorization":` + strconv.Quote(parameterHeader) + `}`
			}
			url := "http://127.0.0.1:5000/api/tool/" + tc.name + "/invoke"
			for invocation := range tc.invocations {
				status, result, invocationError := invokeADCTestTool(t, ctx, url, params)
				if status != tc.wantStatus {
					t.Errorf("invocation %d: got status %d, want %d, error: %s", invocation+1, status, tc.wantStatus, invocationError)
				}
				if tc.wantStatus == http.StatusOK {
					if got, want := result, strconv.Quote(tc.wantHeader); got != want {
						t.Errorf("invocation %d: got echoed Authorization %q, want %q", invocation+1, got, want)
					}
				} else if !strings.Contains(invocationError, "error authenticating HTTP request with Google ADC") {
					t.Errorf("expected Google ADC invocation error, got %q", invocationError)
				} else if strings.Contains(invocationError, "provider diagnostic") {
					t.Error("invocation returned the provider description")
				}
			}
			tokens, requests := tokenRequests.Load()-initialTokens, upstreamRequests.Load()-initialRequests
			switch {
			case tc.wantStatus != http.StatusOK:
				if tokens == 0 || requests != 0 {
					t.Errorf("expected a token attempt and no upstream requests, got %d token attempts and %d upstream requests", tokens, requests)
				}
			case tc.enableADC:
				if tokens != 1 || requests != tc.invocations {
					t.Errorf("got %d token attempts and %d upstream requests, want 1 and %d", tokens, requests, tc.invocations)
				}
			default:
				if tokens != 0 || requests != tc.invocations {
					t.Errorf("got %d token attempts and %d upstream requests, want 0 and %d", tokens, requests, tc.invocations)
				}
			}
		})
	}
}

func invokeADCTestTool(t *testing.T, ctx context.Context, url string, params string) (status int, result, invocationError string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(params))
	if err != nil {
		t.Fatalf("unable to create invocation request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unable to invoke tool: %v", err)
	}
	defer resp.Body.Close()
	var body struct {
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("unable to decode invocation response: %v", err)
	}
	return resp.StatusCode, body.Result, body.Error
}
