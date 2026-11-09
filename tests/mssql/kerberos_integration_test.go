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

package mssql

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestMSSQLKerberosConfigAndLifecycle(t *testing.T) {
	t.Run("fail fast on mutually exclusive keytabFile and keytabBase64 in sources map syntax", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		toolsFile := map[string]any{
			"sources": map[string]any{
				"my-krb5-mssql": map[string]any{
					"type":     MSSQLSourceType,
					"host":     "127.0.0.1",
					"port":     1433,
					"database": "FinanceDB",
					"user":     "svc_mcp_reader",
					"kerberos": map[string]any{
						"realm":        "CORP.EXAMPLE.COM",
						"keytabFile":   "/secrets/svc.keytab",
						"keytabBase64": base64.StdEncoding.EncodeToString([]byte("dummy-keytab")),
					},
				},
			},
		}

		cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
		if err != nil {
			t.Fatalf("StartCmd returned unexpected setup error: %v", err)
		}
		defer cleanup()
		defer cmd.Close()

		waitErr := cmd.Wait(ctx)
		if waitErr == nil {
			t.Fatalf("expected server startup to fail on mutually exclusive keytab fields")
		}
		if !strings.Contains(waitErr.Error(), "mutually exclusive") {
			t.Fatalf("expected mutually exclusive validation error, got: %v", waitErr)
		}
	})

	t.Run("registers krb5 authenticator and redacts secrets on connection failure", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		_, closedPort, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			ln.Close()
			t.Fatalf("SplitHostPort: %v", err)
		}
		ln.Close()

		secretKeytabB64 := base64.StdEncoding.EncodeToString([]byte("serverless-secret-keytab-bytes"))
		t.Setenv("TEST_MSSQL_AD_KEYTAB_B64", secretKeytabB64)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		toolsFile := map[string]any{
			"sources": map[string]any{
				"my-krb5-mssql": map[string]any{
					"type":     MSSQLSourceType,
					"host":     "127.0.0.1",
					"port":     closedPort,
					"database": "FinanceDB",
					"user":     "svc_mcp_reader",
					"kerberos": map[string]any{
						"realm":        "CORP.EXAMPLE.COM",
						"kdc":          "127.0.0.1:88",
						"keytabBase64": "${TEST_MSSQL_AD_KEYTAB_B64}",
						"dnsLookupKdc": false,
						"spn":          "MSSQLSvc/sqlprod01.corp.example.com:1433",
					},
				},
			},
		}

		cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
		if err != nil {
			t.Fatalf("StartCmd returned unexpected setup error: %v", err)
		}
		defer cleanup()

		waitErr := cmd.Wait(ctx)
		if waitErr == nil {
			cmd.Close()
			t.Fatalf("expected connection failure against closed local port")
		}
		if strings.Contains(waitErr.Error(), "provider krb5 not found") {
			cmd.Close()
			t.Fatalf("krb5 authenticator plugin was not registered: %v", waitErr)
		}
		if strings.Contains(waitErr.Error(), secretKeytabB64) {
			cmd.Close()
			t.Fatalf("startup error leaked base64 keytab secret: %v", waitErr)
		}

		// Close command pipes and verify logs do not leak secret material.
		doneRead := make(chan string, 1)
		go func() {
			b, _ := io.ReadAll(cmd.Out)
			doneRead <- string(b)
		}()
		cmd.Close()
		select {
		case logs := <-doneRead:
			if strings.Contains(logs, secretKeytabB64) {
				t.Fatalf("command logs leaked base64 keytab secret")
			}
		case <-time.After(2 * time.Second):
		}
	})
}

func TestMSSQLKerberosE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	fx := setupKerberosFixture(ctx, t)
	seedKerberosTestTable(t, ctx, fx)

	t.Run("keytabBase64 full HTTP MCP tools and temp-dir permissions", func(t *testing.T) {
		isolatedTmp := t.TempDir()
		t.Setenv("TMPDIR", isolatedTmp)

		sourceCfg := baseKerberosSourceConfig(fx)
		sourceCfg["user"] = fx.User
		kerberosMap := sourceCfg["kerberos"].(map[string]any)
		kerberosMap["kdc"] = fx.KDCAddr
		kerberosMap["keytabBase64"] = fx.KeytabBase64

		toolsFile := map[string]any{
			"sources": map[string]any{
				"my-instance": sourceCfg,
			},
			"tools": map[string]any{
				"whoami": whoamiToolConfig(),
				"get_employee": map[string]any{
					"type":        MSSQLToolType,
					"source":      "my-instance",
					"description": "Query krb5_employees by department.",
					"statement":   "SELECT id, name, department FROM krb5_employees WHERE department = @department ORDER BY id;",
					"parameters": []map[string]any{
						{
							"name":        "department",
							"type":        "string",
							"description": "Department filter",
						},
					},
				},
				"execute_sql": map[string]any{
					"type":        "mssql-execute-sql",
					"source":      "my-instance",
					"description": "Execute SQL against Kerberos SQL Server.",
				},
				"list_tables": map[string]any{
					"type":        "mssql-list-tables",
					"source":      "my-instance",
					"description": "List tables from Kerberos SQL Server.",
				},
			},
		}

		cmd, cleanup := startToolboxAndWait(t, ctx, toolsFile)

		matches, err := filepath.Glob(filepath.Join(isolatedTmp, "mcp-toolbox-mssql-krb5-*"))
		if err != nil || len(matches) != 1 {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected 1 isolated krb5 temp dir while running, got %v (err=%v)", matches, err)
		}
		dirInfo, err := os.Stat(matches[0])
		if err != nil {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("stat krb5 temp dir %s: %v", matches[0], err)
		}
		if runtime.GOOS != "windows" {
			if perm := dirInfo.Mode().Perm(); perm != 0o700 {
				stopToolboxAndWait(t, cmd, cleanup)
				t.Fatalf("expected krb5 temp dir perm 0700, got %o", perm)
			}
		}
		entries, err := os.ReadDir(matches[0])
		if err != nil || len(entries) < 2 {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected generated krb5 files in %s, got %d (err=%v)", matches[0], len(entries), err)
		}
		for _, entry := range entries {
			fInfo, err := entry.Info()
			if err != nil {
				stopToolboxAndWait(t, cmd, cleanup)
				t.Fatalf("stat krb5 artifact %s: %v", entry.Name(), err)
			}
			if runtime.GOOS != "windows" {
				if perm := fInfo.Mode().Perm(); perm != 0o600 {
					stopToolboxAndWait(t, cmd, cleanup)
					t.Fatalf("expected krb5 artifact %s perm 0600, got %o", entry.Name(), perm)
				}
			}
		}

		assertWhoamiKerberosHTTP(t, fx.ExpectedLogin)

		empRes := invokeHTTPTool(t, "get_employee", map[string]any{"department": "Engineering"})
		if !strings.Contains(empRes, "Alice") {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected Alice in get_employee result, got %s", empRes)
		}

		_ = invokeHTTPTool(t, "execute_sql", map[string]any{
			"sql": "INSERT INTO krb5_employees (name, department) VALUES ('Carol', 'Security');",
		})
		secRes := invokeHTTPTool(t, "get_employee", map[string]any{"department": "Security"})
		if !strings.Contains(secRes, "Carol") {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected Carol after execute_sql insert, got %s", secRes)
		}

		listRes := invokeHTTPTool(t, "list_tables", map[string]any{
			"output_format": "simple",
			"table_names":   "krb5_employees",
		})
		if !strings.Contains(listRes, "krb5_employees") {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected krb5_employees in list_tables output, got %s", listRes)
		}

		sessionID := tests.RunInitialize(t, "2024-11-05")
		mcpWhoami := invokeMCPTool(t, sessionID, "whoami", map[string]any{})
		if !strings.Contains(mcpWhoami, "KERBEROS") || !strings.Contains(mcpWhoami, "svc_mcp_reader") {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected KERBEROS login in MCP whoami, got %s", mcpWhoami)
		}
		mcpEmp := invokeMCPTool(t, sessionID, "get_employee", map[string]any{"department": "Engineering"})
		if !strings.Contains(mcpEmp, "Alice") {
			stopToolboxAndWait(t, cmd, cleanup)
			t.Fatalf("expected Alice in MCP get_employee result, got %s", mcpEmp)
		}

		stopToolboxAndWait(t, cmd, cleanup)
		// Server.Shutdown only stops the HTTP server without calling Source.Close();
		// Source.Close() temp-dir cleanup is covered in unit tests, and failed init
		// temp-dir cleanup is covered by the negative E2E subtest below.
	})

	t.Run("keytabFile with custom krb5ConfigFile", func(t *testing.T) {
		sourceCfg := baseKerberosSourceConfig(fx)
		sourceCfg["user"] = fx.User
		kerberosMap := sourceCfg["kerberos"].(map[string]any)
		kerberosMap["krb5ConfigFile"] = fx.Krb5ConfigFilePath
		kerberosMap["keytabFile"] = fx.KeytabFilePath

		runSingleModeWhoamiTest(t, ctx, fx.ExpectedLogin, sourceCfg)
	})

	t.Run("AD user and password mode", func(t *testing.T) {
		sourceCfg := baseKerberosSourceConfig(fx)
		sourceCfg["user"] = fx.User
		sourceCfg["password"] = fx.Password
		kerberosMap := sourceCfg["kerberos"].(map[string]any)
		kerberosMap["kdc"] = fx.KDCAddr

		runSingleModeWhoamiTest(t, ctx, fx.ExpectedLogin, sourceCfg)
	})

	t.Run("credCacheFile mode without user", func(t *testing.T) {
		sourceCfg := baseKerberosSourceConfig(fx)
		kerberosMap := sourceCfg["kerberos"].(map[string]any)
		kerberosMap["krb5ConfigFile"] = fx.Krb5ConfigFilePath
		kerberosMap["credCacheFile"] = fx.CredCacheFilePath

		runSingleModeWhoamiTest(t, ctx, fx.ExpectedLogin, sourceCfg)
	})

	t.Run("invalid AD password fails without leaking secret or leaving temp dir", func(t *testing.T) {
		isolatedTmp := t.TempDir()
		t.Setenv("TMPDIR", isolatedTmp)

		wrongPass := "WrongSuperSecretPass!987"
		sourceCfg := baseKerberosSourceConfig(fx)
		sourceCfg["user"] = fx.User
		sourceCfg["password"] = wrongPass
		kerberosMap := sourceCfg["kerberos"].(map[string]any)
		kerberosMap["kdc"] = fx.KDCAddr

		toolsFile := map[string]any{
			"sources": map[string]any{"my-instance": sourceCfg},
			"tools":   map[string]any{"whoami": whoamiToolConfig()},
		}

		subCtx, subCancel := context.WithTimeout(ctx, 20*time.Second)
		defer subCancel()

		cmd, cleanup, err := tests.StartCmd(subCtx, toolsFile, "--enable-api")
		if err != nil {
			t.Fatalf("StartCmd returned unexpected setup error: %v", err)
		}
		defer cleanup()

		waitErr := cmd.Wait(subCtx)
		doneRead := make(chan string, 1)
		go func() {
			b, _ := io.ReadAll(cmd.Out)
			doneRead <- string(b)
		}()
		cmd.Close()

		if waitErr == nil {
			t.Fatalf("expected startup to fail with invalid AD password")
		}
		if strings.Contains(waitErr.Error(), wrongPass) {
			t.Fatalf("startup error leaked AD password")
		}
		select {
		case logs := <-doneRead:
			if strings.Contains(logs, wrongPass) {
				t.Fatalf("command logs leaked AD password")
			}
		case <-time.After(2 * time.Second):
		}

		remaining, err := filepath.Glob(filepath.Join(isolatedTmp, "mcp-toolbox-mssql-krb5-*"))
		if err != nil || len(remaining) != 0 {
			t.Fatalf("expected temp dir cleanup on failed init, got %v (err=%v)", remaining, err)
		}
	})
}

func seedKerberosTestTable(t *testing.T, ctx context.Context, fx *kerberosFixture) {
	t.Helper()
	pool, err := initMSSQLConnection(fx.SQLHost, fx.SQLPort, "sa", fx.SAPassword, fx.Database)
	if err != nil {
		t.Fatalf("unable to create SQL Server SA pool: %v", err)
	}
	defer pool.Close()

	_, err = pool.ExecContext(ctx, `
IF OBJECT_ID(N'dbo.krb5_employees', N'U') IS NOT NULL
  DROP TABLE dbo.krb5_employees;
CREATE TABLE dbo.krb5_employees (
  id INT IDENTITY(1,1) PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  department VARCHAR(255) NOT NULL
);
INSERT INTO dbo.krb5_employees (name, department) VALUES ('Alice', 'Engineering'), ('Bob', 'Finance');
`)
	if err != nil {
		t.Fatalf("failed to seed krb5_employees table: %v", err)
	}
}

func baseKerberosSourceConfig(fx *kerberosFixture) map[string]any {
	return map[string]any{
		"type":     MSSQLSourceType,
		"host":     fx.SQLHost,
		"port":     fx.SQLPort,
		"database": fx.Database,
		"kerberos": map[string]any{
			"realm":        fx.Realm,
			"dnsLookupKdc": false,
			"spn":          fx.SPN,
		},
	}
}

func whoamiToolConfig() map[string]any {
	return map[string]any{
		"type":        MSSQLToolType,
		"source":      "my-instance",
		"description": "Inspect SQL Server login identity and authentication scheme.",
		"statement":   "SELECT SUSER_SNAME() AS login_name, auth_scheme FROM sys.dm_exec_connections WHERE session_id = @@SPID;",
	}
}

func startToolboxAndWait(t *testing.T, ctx context.Context, toolsFile map[string]any) (*tests.CmdExec, func()) {
	t.Helper()
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, "--enable-api")
	if err != nil {
		t.Fatalf("StartCmd returned error: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		cmd.Close()
		cleanup()
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox did not become ready: %v", err)
	}
	return cmd, cleanup
}

func stopToolboxAndWait(t *testing.T, cmd *tests.CmdExec, cleanup func()) {
	t.Helper()
	cmd.Close()
	waitCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = cmd.Wait(waitCtx)
	cleanup()
}

func runSingleModeWhoamiTest(t *testing.T, ctx context.Context, expectedLogin string, sourceCfg map[string]any) {
	t.Helper()
	toolsFile := map[string]any{
		"sources": map[string]any{"my-instance": sourceCfg},
		"tools":   map[string]any{"whoami": whoamiToolConfig()},
	}
	cmd, cleanup := startToolboxAndWait(t, ctx, toolsFile)
	defer stopToolboxAndWait(t, cmd, cleanup)
	assertWhoamiKerberosHTTP(t, expectedLogin)
}

func assertWhoamiKerberosHTTP(t *testing.T, expectedLogin string) {
	t.Helper()
	raw := invokeHTTPTool(t, "whoami", map[string]any{})
	var rows []struct {
		LoginName  string `json:"login_name"`
		AuthScheme string `json:"auth_scheme"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("unmarshal whoami result %q: %v", raw, err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 whoami row, got %d (%s)", len(rows), raw)
	}
	if rows[0].AuthScheme != "KERBEROS" {
		t.Fatalf("expected auth_scheme KERBEROS, got %q (full=%s)", rows[0].AuthScheme, raw)
	}
	if rows[0].LoginName != expectedLogin {
		t.Fatalf("expected login_name %q, got %q (full=%s)", expectedLogin, rows[0].LoginName, raw)
	}
}

func invokeHTTPTool(t *testing.T, toolName string, payload map[string]any) string {
	t.Helper()
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", toolName), "application/json", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatalf("HTTP invoke %s failed: %v", toolName, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response for %s: %v", toolName, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP invoke %s returned status %d: %s", toolName, resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		t.Fatalf("unmarshal invoke envelope %q: %v", string(respBytes), err)
	}
	return parsed.Result
}

func invokeMCPTool(t *testing.T, sessionID, toolName string, arguments map[string]any) string {
	t.Helper()
	rpcReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      toolName,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": arguments,
		},
	}
	bodyBytes, err := json.Marshal(rpcReq)
	if err != nil {
		t.Fatalf("marshal MCP request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:5000/mcp", bytes.NewReader(bodyBytes))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("MCP invoke %s failed: %v", toolName, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read MCP response for %s: %v", toolName, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("MCP invoke %s returned status %d: %s", toolName, resp.StatusCode, string(respBytes))
	}
	return string(respBytes)
}
