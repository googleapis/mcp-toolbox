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

package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/prompts"
	"github.com/googleapis/mcp-toolbox/internal/server/mcp/jsonrpc"
	v20241105 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20241105"
	v20250326 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20250326"
	v20250618 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20250618"
	v20251125 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20251125"
	v20260728 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20260728"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

type stubRedactionAuthService struct {
	name   string
	claims map[string]any
}

func (a stubRedactionAuthService) AuthServiceType() string { return "generic" }
func (a stubRedactionAuthService) GetName() string         { return a.name }
func (a stubRedactionAuthService) GetClaimsFromHeader(_ context.Context, h http.Header) (map[string]any, error) {
	if h.Get(a.name+"_token") == "" {
		return nil, nil
	}
	return a.claims, nil
}
func (a stubRedactionAuthService) ToConfig() auth.AuthServiceConfig { return nil }

func TestMCPDebugLogAndErrorRedaction(t *testing.T) {
	origExts := v20260728.ServerExtensions
	t.Cleanup(func() {
		v20260728.ServerExtensions = origExts
	})
	v20260728.Initialize(nil)

	const (
		secretClaim  = "super-secret-tenant-99"
		secretSecure = "super-secret-secure-88"
		secretPrompt = "super-secret-prompt-arg-77"
	)

	reqTrue := true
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

	badClaimTool := testutils.NewMockTool(
		"bad_claim_tool",
		"Tool whose integer authServices parameter fails parsing",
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

	combinedTool := testutils.NewMockTool(
		"combined_tool",
		"Tool with both authServices and secure parameters",
		"",
		parameters.Parameters{
			parameters.NewStringParameter("query", "user query"),
			parameters.NewStringParameter("app_user_id", "verified user id", parameters.WithStringAuth([]parameters.ParamAuthService{
				{Name: "my_auth", Field: "sub"},
			})),
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:     "secure_account",
					Type:     parameters.TypeString,
					Desc:     "secure out-of-band account",
					Required: &reqTrue,
					Secure:   true,
				},
			},
		},
		false,
		false,
	)
	combinedTool.ReturnParamsInInvoke = true

	securePrompt := testutils.MockPrompt{
		Name:        "secret_prompt",
		Description: "Prompt with a secure argument",
		Args: prompts.Arguments{
			{Parameter: parameters.NewStringParameter("topic", "public topic")},
			{Parameter: &parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:     "secret_ctx",
					Type:     parameters.TypeString,
					Desc:     "sensitive prompt argument",
					Required: &reqTrue,
					Secure:   true,
				},
			}},
		},
	}

	toolsMap := map[string]tools.Tool{
		"auth_tool":      authTool,
		"bad_claim_tool": badClaimTool,
		"combined_tool":  combinedTool,
	}
	promptsMap := map[string]prompts.Prompt{
		"secret_prompt": securePrompt,
	}
	g := group.NewGroup(group.GroupConfig{
		Name:        "",
		ToolNames:   []string{"auth_tool", "bad_claim_tool", "combined_tool"},
		PromptNames: []string{"secret_prompt"},
	})
	groups := map[string]group.Group{"": g}
	authServices := map[string]auth.AuthService{
		"my_auth": stubRedactionAuthService{
			name:   "my_auth",
			claims: map[string]any{"sub": secretClaim},
		},
	}
	mgr := primitives.NewPrimitiveManager(nil, authServices, nil, toolsMap, promptsMap, nil, nil, groups)

	versions := []struct {
		name           string
		protocolVer    string
		supportsSecure bool
		process        func(context.Context, jsonrpc.RequestId, string, group.Group, *primitives.PrimitiveManager, []byte, http.Header) (any, error)
	}{
		{"2024-11-05", v20241105.PROTOCOL_VERSION, false, v20241105.ProcessMethod},
		{"2025-03-26", v20250326.PROTOCOL_VERSION, false, v20250326.ProcessMethod},
		{"2025-06-18", v20250618.PROTOCOL_VERSION, false, v20250618.ProcessMethod},
		{"2025-11-25", v20251125.PROTOCOL_VERSION, false, v20251125.ProcessMethod},
		{"2026-07-28", v20260728.PROTOCOL_VERSION, true, v20260728.ProcessMethod},
	}

	for _, ver := range versions {
		ver := ver
		t.Run(ver.name, func(t *testing.T) {
			t.Run("tools_call_auth_redaction", func(t *testing.T) {
				var logBuf bytes.Buffer
				debugLogger, err := log.NewStdLogger(&logBuf, io.Discard, "debug")
				if err != nil {
					t.Fatalf("failed to create debug logger: %v", err)
				}
				ctx := util.WithToolboxVersionKey(util.WithLogger(context.Background(), debugLogger), "v0.0.0")

				body := []byte(`{
					"jsonrpc": "2.0",
					"id": 1,
					"method": "tools/call",
					"params": {
						"name": "auth_tool",
						"arguments": {
							"query": "show my revenue",
							"app_user_id": "spoofed-user-3"
						},
						"_meta": {
							"io.modelcontextprotocol/protocolVersion": "` + ver.protocolVer + `",
							"io.modelcontextprotocol/clientInfo": {"name": "TestClient", "version": "1.0"},
							"io.modelcontextprotocol/clientCapabilities": {}
						}
					}
				}`)
				header := http.Header{}
				header.Set("my_auth_token", "valid-jwt")
				header.Set("Mcp-Method", "tools/call")
				header.Set("Mcp-Name", "auth_tool")

				res, err := ver.process(ctx, jsonrpc.RequestId(1), "tools/call", g, mgr, body, header)
				if err != nil {
					t.Fatalf("tools/call failed: %v", err)
				}
				encoded, err := json.Marshal(res)
				if err != nil {
					t.Fatalf("marshal response: %v", err)
				}
				if !strings.Contains(string(encoded), secretClaim) || strings.Contains(string(encoded), "spoofed-user-3") {
					t.Fatalf("expected verified authServices claim in tool invoke, got: %s", encoded)
				}
				logs := logBuf.String()
				if strings.Contains(logs, secretClaim) {
					t.Fatalf("DEBUG logs leaked authServices claim %q:\n%s", secretClaim, logs)
				}
				if !strings.Contains(logs, "{app_user_id:<REDACTED>}") {
					t.Fatalf("DEBUG logs missing {app_user_id:<REDACTED>}:\n%s", logs)
				}
				if !strings.Contains(logs, "{query:show my revenue}") {
					t.Fatalf("DEBUG logs missing non-sensitive query param:\n%s", logs)
				}
			})

			t.Run("tools_call_sensitive_parse_error_redaction", func(t *testing.T) {
				var logBuf bytes.Buffer
				debugLogger, err := log.NewStdLogger(&logBuf, io.Discard, "debug")
				if err != nil {
					t.Fatalf("failed to create debug logger: %v", err)
				}
				ctx := util.WithToolboxVersionKey(util.WithLogger(context.Background(), debugLogger), "v0.0.0")

				body := []byte(`{
					"jsonrpc": "2.0",
					"id": 2,
					"method": "tools/call",
					"params": {
						"name": "bad_claim_tool",
						"arguments": {"query": "show my revenue"},
						"_meta": {
							"io.modelcontextprotocol/protocolVersion": "` + ver.protocolVer + `",
							"io.modelcontextprotocol/clientInfo": {"name": "TestClient", "version": "1.0"},
							"io.modelcontextprotocol/clientCapabilities": {}
						}
					}
				}`)
				header := http.Header{}
				header.Set("my_auth_token", "valid-jwt")
				header.Set("Mcp-Method", "tools/call")
				header.Set("Mcp-Name", "bad_claim_tool")

				res, err := ver.process(ctx, jsonrpc.RequestId(2), "tools/call", g, mgr, body, header)
				if err != nil {
					t.Fatalf("tools/call failed: %v", err)
				}
				encoded, err := json.Marshal(res)
				if err != nil {
					t.Fatalf("marshal response: %v", err)
				}
				if strings.Contains(string(encoded), secretClaim) {
					t.Fatalf("error response leaked authServices claim %q: %s", secretClaim, encoded)
				}
				if strings.Contains(logBuf.String(), secretClaim) {
					t.Fatalf("DEBUG logs leaked authServices claim %q:\n%s", secretClaim, logBuf.String())
				}
			})

			if ver.supportsSecure {
				t.Run("tools_call_secure_arguments_redaction", func(t *testing.T) {
					var logBuf bytes.Buffer
					debugLogger, err := log.NewStdLogger(&logBuf, io.Discard, "debug")
					if err != nil {
						t.Fatalf("failed to create debug logger: %v", err)
					}
					ctx := util.WithToolboxVersionKey(util.WithLogger(context.Background(), debugLogger), "v0.0.0")

					body := []byte(`{
						"jsonrpc": "2.0",
						"id": 3,
						"method": "tools/call",
						"params": {
							"name": "combined_tool",
							"arguments": {
								"query": "show my revenue",
								"app_user_id": "spoofed-user-3"
							},
							"secureArguments": {
								"secure_account": "` + secretSecure + `"
							},
							"_meta": {
								"io.modelcontextprotocol/protocolVersion": "` + ver.protocolVer + `",
								"io.modelcontextprotocol/clientInfo": {"name": "TestClient", "version": "1.0"},
								"io.modelcontextprotocol/clientCapabilities": {
									"extensions": {
										"` + v20260728.ToolboxExtensionURI + `": {}
									}
								}
							}
						}
					}`)
					header := http.Header{}
					header.Set("my_auth_token", "valid-jwt")
					header.Set("Mcp-Method", "tools/call")
					header.Set("Mcp-Name", "combined_tool")

					res, err := ver.process(ctx, jsonrpc.RequestId(3), "tools/call", g, mgr, body, header)
					if err != nil {
						t.Fatalf("tools/call failed: %v", err)
					}
					encoded, err := json.Marshal(res)
					if err != nil {
						t.Fatalf("marshal response: %v", err)
					}
					if !strings.Contains(string(encoded), secretClaim) || !strings.Contains(string(encoded), secretSecure) {
						t.Fatalf("expected verified secrets in tool invoke, got: %s", encoded)
					}
					logs := logBuf.String()
					if strings.Contains(logs, secretClaim) || strings.Contains(logs, secretSecure) {
						t.Fatalf("DEBUG logs leaked secret:\n%s", logs)
					}
					if !strings.Contains(logs, "{app_user_id:<REDACTED>}") || !strings.Contains(logs, "{secure_account:<REDACTED>}") {
						t.Fatalf("DEBUG logs missing redacted markers:\n%s", logs)
					}
				})
			}

			t.Run("prompts_get_redaction", func(t *testing.T) {
				var logBuf bytes.Buffer
				debugLogger, err := log.NewStdLogger(&logBuf, io.Discard, "debug")
				if err != nil {
					t.Fatalf("failed to create debug logger: %v", err)
				}
				ctx := util.WithToolboxVersionKey(util.WithLogger(context.Background(), debugLogger), "v0.0.0")

				body := []byte(`{
					"jsonrpc": "2.0",
					"id": 4,
					"method": "prompts/get",
					"params": {
						"name": "secret_prompt",
						"arguments": {
							"topic": "quarterly report",
							"secret_ctx": "` + secretPrompt + `"
						},
						"_meta": {
							"io.modelcontextprotocol/protocolVersion": "` + ver.protocolVer + `",
							"io.modelcontextprotocol/clientInfo": {"name": "TestClient", "version": "1.0"},
							"io.modelcontextprotocol/clientCapabilities": {}
						}
					}
				}`)

				header := http.Header{}
				header.Set("Mcp-Method", "prompts/get")
				header.Set("Mcp-Name", "secret_prompt")

				if _, err := ver.process(ctx, jsonrpc.RequestId(4), "prompts/get", g, mgr, body, header); err != nil {
					t.Fatalf("prompts/get failed: %v", err)
				}
				logs := logBuf.String()
				if strings.Contains(logs, secretPrompt) {
					t.Fatalf("prompts/get DEBUG logs leaked secure argument %q:\n%s", secretPrompt, logs)
				}
				if !strings.Contains(logs, "{secret_ctx:<REDACTED>}") {
					t.Fatalf("prompts/get DEBUG logs missing {secret_ctx:<REDACTED>}:\n%s", logs)
				}
				if !strings.Contains(logs, "{topic:quarterly report}") {
					t.Fatalf("prompts/get DEBUG logs missing non-sensitive topic arg:\n%s", logs)
				}
			})
		})
	}
}
