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

package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// TestMCPToolCallSkipsOmittedEmbeddedParameter checks that a tool call can
// leave out an optional parameter that sets embeddedBy. No embedding request
// is sent for it, so the model below needs no real API key.
func TestMCPToolCallSkipsOmittedEmbeddedParameter(t *testing.T) {
	// Keep the model on the API key backend, which needs no credentials to start.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	config := map[string]any{
		"sources": map[string]any{
			"embedding-db": map[string]any{"type": "sqlite", "database": ":memory:"},
		},
		"embeddingModels": map[string]any{
			"unused-model": map[string]any{
				"type":   "gemini",
				"model":  "gemini-embedding-001",
				"apiKey": "unused",
			},
		},
		"tools": map[string]any{
			"store-document": map[string]any{
				"type":        "sqlite-sql",
				"source":      "embedding-db",
				"description": "Return the values bound to the statement.",
				"statement":   "SELECT ? AS content, ? AS embedding",
				"parameters": []any{
					map[string]any{"name": "content", "type": "string", "description": "The text to store.", "required": false},
					map[string]any{"name": "content_vector", "type": "string", "description": "A copy of content to embed.", "required": false, "valueFromParam": "content", "embeddedBy": "unused-model"},
				},
			},
		},
	}
	cmd, cleanup, err := tests.StartCmd(ctx, config, "--address", "127.0.0.1", "--port", "23531", "--disable-reload")
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	defer cleanup()
	defer func() {
		cmd.Stop()
		cmd.Close()
		stopCtx, cancelStop := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelStop()
		if err := cmd.Wait(stopCtx); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("toolbox shutdown failed: %v", err)
		}
	}()
	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox did not start: %v", err)
	}

	body := `{"jsonrpc":"2.0","id":"omitted-embedded-parameter","method":"tools/call","params":{"name":"store-document","arguments":{}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:23531/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("unable to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unable to send request: %v", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("unable to read response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status OK, got %s: %s", resp.Status, responseBody)
	}
	var result tests.MCPCallToolResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		t.Fatalf("unable to decode response: %v", err)
	}
	if result.Error != nil || result.Result.IsError {
		t.Fatalf("tools/call failed: %s", responseBody)
	}
	if len(result.Result.Content) != 1 {
		t.Fatalf("expected one result row, got %s", responseBody)
	}
	want := `{"content":null,"embedding":null}`
	if got := result.Result.Content[0].Text; got != want {
		t.Errorf("unexpected result: got %s, want %s", got, want)
	}
}
