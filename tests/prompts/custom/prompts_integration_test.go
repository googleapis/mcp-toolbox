// Copyright 2025 Google LLC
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

package custom

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"testing"
	"time"

	_ "github.com/googleapis/mcp-toolbox/internal/prompts/custom"
	"github.com/googleapis/mcp-toolbox/internal/server/mcp/jsonrpc"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func getPromptsConfig() map[string]any {
	return map[string]any{
		"prompts": map[string]any{
			"prompt1": map[string]any{
				"description": "description1.",
				"arguments": []any{
					map[string]any{
						"name":        "arg1",
						"description": "Description of arg1 for prompt1",
					},
				},
				"messages": []any{
					map[string]any{
						"content": "content arg1: {{.arg1}}",
					},
				},
			},
			"prompt2": map[string]any{
				"description": "description2",
				"arguments": []any{
					map[string]any{
						"name":        "arg1",
						"description": "Description for arg1 for prompt2",
					},
					map[string]any{
						"name":        "arg2",
						"description": "Description for arg2 for prompt2",
					},
				},
				"messages": []any{
					map[string]any{
						"role":    "user",
						"content": "message1 args: {{.arg1}}, {{.arg2}}",
					},
					map[string]any{
						"role":    "assistant",
						"content": "{{.arg1}}",
					},
				},
			},
			"prompt3": map[string]any{
				"description": "description3",
				"arguments": []any{
					map[string]any{
						"name":        "focus",
						"description": "Optional focus for prompt3",
						"required":    false,
					},
				},
				"messages": []any{
					map[string]any{
						"content": "focus: {{.focus}}",
					},
				},
			},
		},
	}
}

// TestMCPPromptsIntegration is the main entrypoint for the prompts integration tests.
func TestMCPPromptsIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	args := []string{"--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, getPromptsConfig(), args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	defer cleanup()

	waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %v", err)
	}

	runMCPListPromptsTest(t)
	runMCPGetPromptTest(t)
}

func runMCPListPromptsTest(t *testing.T) {
	t.Run("MCP_prompts/list", func(t *testing.T) {
		api := "http://127.0.0.1:5000/mcp"
		reqBody := jsonrpc.JSONRPCRequest{
			Jsonrpc: "2.0",
			Id:      "list-prompts-1",
			Request: jsonrpc.Request{Method: "prompts/list"},
		}
		jsonBody, _ := json.Marshal(reqBody)

		resp, err := http.Post(api, "application/json", bytes.NewBuffer(jsonBody))
		if err != nil {
			t.Fatalf("failed to send request: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected status OK; got %s", resp.Status)
		}

		var result struct {
			Result struct {
				Prompts []map[string]any `json:"prompts"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if len(result.Result.Prompts) != 3 {
			t.Errorf("expected 3 prompts, got %d", len(result.Result.Prompts))
		}
	})
}

func runMCPGetPromptTest(t *testing.T) {
	tcs := []struct {
		name      string
		id        string
		params    map[string]any
		wantTexts []string
	}{
		{
			name: "MCP_prompts/get",
			id:   "get-prompt-2",
			params: map[string]any{
				"name": "prompt2",
				"arguments": map[string]any{
					"arg1": "value1",
					"arg2": "value2",
				},
			},
			wantTexts: []string{"message1 args: value1, value2", "value1"},
		},
		{
			name:      "MCP_prompts/get_omitted_optional_argument",
			id:        "get-prompt-3",
			params:    map[string]any{"name": "prompt3"},
			wantTexts: []string{"focus: "},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			api := "http://127.0.0.1:5000/mcp"
			reqBody := jsonrpc.JSONRPCRequest{
				Jsonrpc: "2.0",
				Id:      tc.id,
				Request: jsonrpc.Request{Method: "prompts/get"},
				Params:  tc.params,
			}
			jsonBody, _ := json.Marshal(reqBody)

			resp, err := http.Post(api, "application/json", bytes.NewBuffer(jsonBody))
			if err != nil {
				t.Fatalf("failed to send request: %v", err)
			}
			defer resp.Body.Close()

			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status OK; got %s, body: %s", resp.Status, string(body))
			}

			var result struct {
				Result struct {
					Messages []struct {
						Content struct {
							Text string `json:"text"`
						} `json:"content"`
					} `json:"messages"`
				} `json:"result"`
			}
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("failed to decode response: %v", err)
			}

			messages := result.Result.Messages
			if len(messages) != len(tc.wantTexts) {
				t.Fatalf("expected %d messages, got %d", len(tc.wantTexts), len(messages))
			}
			for i, want := range tc.wantTexts {
				if got := messages[i].Content.Text; got != want {
					t.Errorf("unexpected content in message %d.\nGot: %q\nWant: %q", i+1, got, want)
				}
			}
		})
	}
}
