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

package invoke

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/cmd/internal"
	_ "github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	_ "github.com/googleapis/mcp-toolbox/internal/sources/sqlite"
	_ "github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerysql"
	_ "github.com/googleapis/mcp-toolbox/internal/tools/sqlite/sqlitesql"
	"github.com/spf13/cobra"
)

func invokeCommand(args []string) (string, error) {
	parentCmd := &cobra.Command{Use: "toolbox"}

	buf := new(bytes.Buffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	internal.PersistentFlags(parentCmd, opts)

	cmd := NewCommand(opts)
	parentCmd.AddCommand(cmd)
	parentCmd.SetArgs(args)

	err := parentCmd.Execute()
	return buf.String(), err
}

func TestInvokeTool(t *testing.T) {
	// Create a temporary config
	tmpDir := t.TempDir()

	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
  echo-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "echo tool"
    statement: "SELECT ? as msg"
    parameters:
      - name: message
        type: string
        description: message to echo
  int-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "int tool"
    statement: "SELECT ? as val"
    parameters:
      - name: value
        type: integer
        description: int value
`

	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	tcs := []struct {
		desc    string
		args    []string
		want    string
		wantErr bool
		errStr  string
	}{
		{
			desc: "success - basic tool call",
			args: []string{"invoke", "hello-sqlite", "--config", toolsFilePath},
			want: `"greeting": "hello"`,
		},
		{
			desc: "success - tool call with parameters",
			args: []string{"invoke", "echo-tool", `{"message": "world"}`, "--config", toolsFilePath},
			want: `"msg": "world"`,
		},
		{
			desc: "success - tool call with integer parameters",
			args: []string{"invoke", "int-tool", `{"value": 42}`, "--tools-file", toolsFilePath},
			want: `"val": 42`,
		},
		{
			desc:    "error - tool not found",
			args:    []string{"invoke", "non-existent", "--config", toolsFilePath},
			wantErr: true,
			errStr:  `tool "non-existent" not found`,
		},
		{
			desc:    "error - invalid JSON params",
			args:    []string{"invoke", "echo-tool", `invalid-json`, "--config", toolsFilePath},
			wantErr: true,
			errStr:  `params must be a valid JSON string`,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := invokeCommand(tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && !strings.Contains(err.Error(), tc.errStr) {
				t.Fatalf("got error %v, want error containing %q", err, tc.errStr)
			}
			if !tc.wantErr && !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

func TestInvokeTool_AuthUnsupported(t *testing.T) {
	tmpDir := t.TempDir()
	toolsFileContent := `
sources:
  my-bq:
    kind: bigquery
    project: my-project
    useClientOAuth: true
tools:
  bq-tool:
    kind: bigquery-sql
    source: my-bq
    description: "bq tool"
    statement: "SELECT 1"
`
	toolsFilePath := filepath.Join(tmpDir, "auth_tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{"invoke", "bq-tool", "--config", toolsFilePath}
	_, err := invokeCommand(args)
	if err == nil {
		t.Fatal("expected error for tool requiring client auth, but got nil")
	}
	if !strings.Contains(err.Error(), "client authorization is not supported") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestInvokeTool_SecureParamsUnsupported(t *testing.T) {
	tmpDir := t.TempDir()
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  secure-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool with secure parameter"
    statement: "SELECT ? as secret"
    parameters:
      - name: secret
        type: string
        description: secret value
        secure: true
`
	toolsFilePath := filepath.Join(tmpDir, "secure_tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{"invoke", "secure-tool", `{"secret": "top-secret"}`, "--config", toolsFilePath}
	got, err := invokeCommand(args)
	if err == nil {
		t.Fatal("expected error for tool with secure parameters, but got nil")
	}
	if !strings.Contains(err.Error(), "secure parameters") {
		t.Fatalf("unexpected error message: %v", err)
	}
	if strings.Contains(got, "top-secret") {
		t.Fatalf("expected no query result in output, got: %q", got)
	}
}

func TestInvokeTool_AuthRequiredUnsupported(t *testing.T) {
	tmpDir := t.TempDir()
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
authServices:
  my-google-auth:
    kind: google
    clientId: test-client-id
tools:
  auth-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool requiring auth"
    statement: "SELECT 'protected' as val"
    authRequired:
      - my-google-auth
`
	toolsFilePath := filepath.Join(tmpDir, "auth_required_tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{"invoke", "auth-tool", "--config", toolsFilePath}
	got, err := invokeCommand(args)
	if err == nil {
		t.Fatal("expected error for tool with authRequired, but got nil")
	}
	if !strings.Contains(err.Error(), "authRequired") {
		t.Fatalf("unexpected error message: %v", err)
	}
	if strings.Contains(got, "protected") {
		t.Fatalf("expected no query result in output, got: %q", got)
	}
}

func TestInvokeTool_ScopesRequiredUnsupported(t *testing.T) {
	tcs := []struct {
		name             string
		toolsFileContent string
	}{
		{
			name: "with mcpEnabled authService",
			toolsFileContent: `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
authServices:
  my-google-auth:
    kind: google
    clientId: test-client-id
    mcpEnabled: true
tools:
  scoped-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool requiring scopes"
    statement: "SELECT 'protected' as val"
    scopesRequired:
      - https://www.googleapis.com/auth/cloud-platform
`,
		},
		{
			name: "without mcpEnabled authService",
			toolsFileContent: `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  scoped-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool requiring scopes"
    statement: "SELECT 'protected' as val"
    scopesRequired:
      - mcp:tools
`,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			toolsFilePath := filepath.Join(tmpDir, "scopes_required_tools.yaml")
			if err := os.WriteFile(toolsFilePath, []byte(tc.toolsFileContent), 0644); err != nil {
				t.Fatalf("failed to write config: %v", err)
			}

			args := []string{"invoke", "scoped-tool", "--config", toolsFilePath}
			got, err := invokeCommand(args)
			if err == nil {
				t.Fatal("expected error for tool with scopesRequired, but got nil")
			}
			if !strings.Contains(err.Error(), "scopesRequired") {
				t.Fatalf("unexpected error message: %v", err)
			}
			if strings.Contains(got, "protected") {
				t.Fatalf("expected no query result in output, got: %q", got)
			}
		})
	}
}
