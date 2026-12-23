// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudsqlpg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	sqladmin "google.golang.org/api/sqladmin/v1"
)

type preCheckMCPHandler struct {
	*preCheckHandler
	failedOps map[string]int
}

func (h *preCheckMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.URL.Path, "/preCheckMajorVersionUpgrade") {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) >= 7 && parts[5] == "instance-op-failed" {
			ua := r.Header.Get("User-Agent")
			if !strings.Contains(ua, "genai-toolbox/") {
				h.t.Errorf("User-Agent header not found in %q", ua)
			}
			h.opCount++
			opName := "op-" + parts[3] + "-" + parts[5]
			h.failedOps[opName] = 0
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			if err := json.NewEncoder(w).Encode(map[string]any{"name": opName, "status": "PENDING"}); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
	}

	if strings.Contains(r.URL.Path, "/operations/") {
		parts := strings.Split(r.URL.Path, "/")
		opName := parts[len(parts)-1]
		if pollCount, ok := h.failedOps[opName]; ok {
			ua := r.Header.Get("User-Agent")
			if !strings.Contains(ua, "genai-toolbox/") {
				h.t.Errorf("User-Agent header not found in %q", ua)
			}
			pollCount++
			h.failedOps[opName] = pollCount
			status := "PENDING"
			if pollCount > 1 {
				status = "DONE"
			}
			opResponse := sqladmin.Operation{
				Name:   opName,
				Status: status,
				Kind:   "sql#operation",
			}
			if status == "DONE" {
				opResponse.Error = &sqladmin.OperationErrors{
					Errors: []*sqladmin.OperationError{
						{
							Code:    "INTERNAL_ERROR",
							Message: "operation failed",
						},
					},
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(opResponse); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
	}

	h.preCheckHandler.ServeHTTP(w, r)
}

func TestPreCheckMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	toolsFile := getPreCheckToolsConfig()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	expectedTools := []tests.MCPToolManifest{
		{
			Name: "precheck-tool",
			Description: "Analyzes a Cloud SQL PostgreSQL instance for major version upgrade readiness. Results are provided to guide customer actions:\n" +
				"ERROR: Action Required. These are critical issues blocking the upgrade. Customers must resolve these using the provided actions_required steps before attempting the upgrade.\n" +
				"WARNING: Review Recommended. These are potential issues. Customers should review the message and actions_required. While not blocking, addressing these is advised to prevent future problems or unexpected behavior post-upgrade.\n" +
				"INFO: No Action Needed. Informational messages only. This pre-check helps customers proactively fix problems, preventing upgrade failures and ensuring a smoother transition.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project": map[string]any{
						"description": "The project ID",
						"type":        "string",
					},
					"instance": map[string]any{
						"description": "The name of the instance to check",
						"type":        "string",
					},
					"targetDatabaseVersion": map[string]any{
						"default":     "POSTGRES_18",
						"description": "The target PostgreSQL version for the upgrade (e.g., POSTGRES_18). If not specified, defaults to the PostgreSQL 18.",
						"type":        "string",
					},
				},
				"required": []any{"project", "instance"},
			},
		},
	}

	tests.RunMCPToolsListMethod(t, expectedTools)
}

// TestPreCheckMCPCallTools must not call t.Parallel() because tests.StartCmd runs Toolbox
// in-process and swapping http.DefaultClient.Transport mutates process-global state.
func TestPreCheckMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	handler := &preCheckMCPHandler{
		preCheckHandler: &preCheckHandler{
			t:            t,
			opResults:    make(map[string][]*sqladmin.PreCheckResponse),
			opPollCounts: make(map[string]int),
		},
		failedOps: make(map[string]int),
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse server URL: %v", err)
	}

	originalTransport := http.DefaultClient.Transport
	t.Cleanup(func() {
		http.DefaultClient.Transport = originalTransport
	})
	baseTransport := originalTransport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	http.DefaultClient.Transport = &preCheckTransport{
		transport: baseTransport,
		url:       serverURL,
	}

	toolsFile := getPreCheckToolsConfig()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	tcs := []struct {
		name           string
		toolName       string
		body           string
		want           string
		wantStatusCode int
		expectError    bool
	}{
		{
			name:     "successful precheck - nil response in context",
			toolName: "precheck-tool",
			body:     `{"project": "p1", "instance": "instance-ok", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:     `{"preCheckResponse":[]}`,
		},
		{
			name:     "successful precheck - empty issues",
			toolName: "precheck-tool",
			body:     `{"project": "p1", "instance": "instance-empty", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:     `{"preCheckResponse":[]}`,
		},
		{
			name:     "successful precheck - with warnings",
			toolName: "precheck-tool",
			body:     `{"project": "p1", "instance": "instance-warnings", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:     `{"preCheckResponse":[{"actionsRequired":["Check documentation."],"message":"This is a warning.","messageType":"WARNING"}]}`,
		},
		{
			name:     "successful precheck - with errors",
			toolName: "precheck-tool",
			body:     `{"project": "p1", "instance": "instance-errors", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:     `{"preCheckResponse":[{"actionsRequired":["Fix this now."],"message":"This is a critical error.","messageType":"ERROR"}]}`,
		},
		{
			name:     "missing parameter - targetDatabaseVersion",
			toolName: "precheck-tool",
			body:     `{"project": "p1", "instance": "instance-empty"}`,
			want:     `{"preCheckResponse":[]}`,
		},
		{
			name:           "failed precheck operation",
			toolName:       "precheck-tool",
			body:           `{"project": "p1", "instance": "instance-op-failed", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:           `pre-check operation LRO failed: operation failed (Code: INTERNAL_ERROR)`,
			wantStatusCode: http.StatusInternalServerError,
			expectError:    true,
		},
		{
			name:           "instance not found",
			toolName:       "precheck-tool",
			body:           `{"project": "p1", "instance": "instance-notfound", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:           `failed to access GCP resource`,
			wantStatusCode: http.StatusInternalServerError,
			expectError:    true,
		},
		{
			name:        "missing required parameter - project",
			toolName:    "precheck-tool",
			body:        `{"instance": "instance-ok", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:        `parameter "project" is required`,
			expectError: true,
		},
		{
			name:        "missing required parameter - instance",
			toolName:    "precheck-tool",
			body:        `{"project": "p1", "targetDatabaseVersion": "POSTGRES_18"}`,
			want:        `parameter "instance" is required`,
			expectError: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			if err := json.Unmarshal([]byte(tc.body), &args); err != nil {
				t.Fatalf("failed to unmarshal body: %v", err)
			}

			statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, args, nil)
			if err != nil {
				t.Fatalf("native error executing %s: %v", tc.toolName, err)
			}

			wantStatus := tc.wantStatusCode
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			if statusCode != wantStatus {
				t.Fatalf("expected status %d, got %d", wantStatus, statusCode)
			}

			if tc.expectError {
				if wantStatus != http.StatusOK {
					if mcpResp == nil || mcpResp.Error == nil {
						t.Fatalf("expected JSON-RPC error for HTTP %d, got: %+v", wantStatus, mcpResp)
					}
					if !strings.Contains(mcpResp.Error.Message, tc.want) {
						t.Fatalf("expected error containing %q, got %q", tc.want, mcpResp.Error.Message)
					}
					return
				}
				if mcpResp.Error != nil {
					t.Fatalf("expected tool error result, got JSON-RPC protocol error: %+v", mcpResp.Error)
				}
				if !mcpResp.Result.IsError {
					t.Fatalf("expected IsError=true, got false: %+v", mcpResp.Result)
				}
				if len(mcpResp.Result.Content) == 0 {
					t.Fatalf("expected non-empty error content")
				}
				tests.AssertMCPError(t, mcpResp, tc.want)
				return
			}

			if mcpResp.Error != nil {
				t.Fatalf("expected success, got JSON-RPC protocol error: %+v", mcpResp.Error)
			}
			if mcpResp.Result.IsError {
				t.Fatalf("expected success, got error result: %v", mcpResp.Result)
			}
			if len(mcpResp.Result.Content) == 0 {
				t.Fatalf("expected non-empty content")
			}

			var got PreCheckAPIResponse
			if err := json.Unmarshal([]byte(mcpResp.Result.Content[0].Text), &got); err != nil {
				t.Fatalf("failed to unmarshal result: %v", err)
			}

			var want PreCheckAPIResponse
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatalf("failed to unmarshal want: %v", err)
			}

			if diff := cmp.Diff(want.Items, got.Items, cmp.Comparer(func(a, b PreCheckResultItem) bool {
				return a.Message == b.Message && a.MessageType == b.MessageType && cmp.Equal(a.ActionsRequired, b.ActionsRequired)
			})); diff != "" {
				t.Errorf("unexpected result: diff (-want +got):\n%s", diff)
			}
		})
	}
}
