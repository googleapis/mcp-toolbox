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

func TestMCPToolCallProtocolVersionMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	config := map[string]any{
		"sources": map[string]any{
			"version-db": map[string]any{"type": "sqlite", "database": ":memory:"},
		},
		"tools": map[string]any{
			"select-one": map[string]any{
				"type":        "sqlite-sql",
				"source":      "version-db",
				"description": "Return 1.",
				"statement":   "SELECT 1 AS value",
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

	for _, tc := range []struct {
		name       string
		header     string
		wantStatus int
		want       string
	}{
		{name: "same version", header: "2026-07-28", wantStatus: http.StatusOK, want: `{\"value\":1}`},
		{name: "earlier version in header", header: "2025-11-25", wantStatus: http.StatusBadRequest, want: `"code":-32020`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":"version","method":"tools/call","params":{"name":"select-one","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:23531/mcp", strings.NewReader(body))
			if err != nil {
				t.Fatalf("unable to create request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("MCP-Protocol-Version", tc.header)
			req.Header.Set("Mcp-Method", "tools/call")
			req.Header.Set("Mcp-Name", "select-one")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %v", err)
			}
			defer resp.Body.Close()
			responseBody, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("unable to read response: %v", err)
			}
			if resp.StatusCode != tc.wantStatus || !strings.Contains(string(responseBody), tc.want) {
				t.Fatalf("got %s: %s, want %d with %s", resp.Status, responseBody, tc.wantStatus, tc.want)
			}
		})
	}
}
