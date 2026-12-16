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

package cloudgda_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	geminidataanalytics "cloud.google.com/go/geminidataanalytics/apiv1beta"
	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/uuid"
	source "github.com/googleapis/mcp-toolbox/internal/sources/cloudgda"
	"github.com/googleapis/mcp-toolbox/tests"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type psvCapturingDataChatServer struct {
	geminidataanalyticspb.UnimplementedDataChatServiceServer
	mu       sync.Mutex
	lastPSVs map[string]string
	calls    int
}

func (s *psvCapturingDataChatServer) QueryData(_ context.Context, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.lastPSVs = make(map[string]string)
	for _, p := range req.GetContext().GetParameterizedSecureViewParameters().GetParameters() {
		s.lastPSVs[p.GetKey()] = p.GetValue()
	}
	return &geminidataanalyticspb.QueryDataResponse{
		GeneratedQuery:        "SELECT * FROM billing.v_user_invoices;",
		NaturalLanguageAnswer: "ok",
	}, nil
}

func startPSVMockServer(t *testing.T, srv *psvCapturingDataChatServer) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	geminidataanalyticspb.RegisterDataChatServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

	endpoint := lis.Addr().String()
	origFunc := source.NewDataChatClient
	t.Cleanup(func() { source.NewDataChatClient = origFunc })
	source.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
		opts = append(opts,
			option.WithEndpoint(endpoint),
			option.WithoutAuthentication(),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
		)
		return origFunc(ctx, opts...)
	}
}

func callMCPSecureTool(t *testing.T, toolName string, arguments, secureArguments map[string]any) (int, *tests.MCPCallToolResponse) {
	t.Helper()
	const mcpVersion = "2026-07-28"
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      uuid.New().String(),
		"method":  "tools/call",
		"params": map[string]any{
			"name":            toolName,
			"arguments":       arguments,
			"secureArguments": secureArguments,
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion": mcpVersion,
				"io.modelcontextprotocol/clientInfo": map[string]any{
					"name":    "TestClient",
					"version": "1.0",
				},
				"io.modelcontextprotocol/clientCapabilities": map[string]any{
					"extensions": map[string]any{
						"com.google.cloud/toolbox.v1": map[string]any{},
					},
				},
			},
		},
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal MCP request: %v", err)
	}
	headers := map[string]string{
		"Content-Type":         "application/json",
		"MCP-Protocol-Version": mcpVersion,
		"Mcp-Method":           "tools/call",
		"Mcp-Name":             toolName,
	}
	resp, respBody := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/mcp", bytes.NewBuffer(body), headers)
	var mcpResp tests.MCPCallToolResponse
	if err := json.Unmarshal(respBody, &mcpResp); err != nil {
		t.Fatalf("unmarshal MCP response (status %d, body %q): %v", resp.StatusCode, string(respBody), err)
	}
	return resp.StatusCode, &mcpResp
}

func TestCloudGdaPSVParameters(t *testing.T) {
	t.Run("static and dynamic secure PSV parameters merge over MCP", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		mockSrv := &psvCapturingDataChatServer{}
		startPSVMockServer(t, mockSrv)

		cfg := getCloudGdaToolsConfig()
		toolCfg := cfg["tools"].(map[string]any)["cloud-gda-query"].(map[string]any)
		toolCfg["context"].(map[string]any)["parameterizedSecureViewParameters"] = map[string]any{
			"parameters": []any{
				map[string]any{"key": "app_env", "value": "prod"},
			},
		}
		toolCfg["psvParameters"] = []any{
			map[string]any{
				"name":        "app_user_id",
				"type":        "string",
				"description": "Verified user ID",
				"secure":      true,
			},
		}

		cloudGDATransport{isMCP: true}.startServer(t, ctx, cfg)

		status, mcpResp := callMCPSecureTool(t, "cloud-gda-query", map[string]any{"query": "my invoices"}, map[string]any{"app_user_id": "user-42"})
		if status != http.StatusOK || mcpResp.Error != nil || mcpResp.Result.IsError {
			t.Fatalf("unexpected MCP response: status=%d err=%+v result=%+v", status, mcpResp.Error, mcpResp.Result)
		}
		mockSrv.mu.Lock()
		gotEnv := mockSrv.lastPSVs["app_env"]
		gotUser := mockSrv.lastPSVs["app_user_id"]
		callsAfterSuccess := mockSrv.calls
		mockSrv.mu.Unlock()
		if gotEnv != "prod" || gotUser != "user-42" {
			t.Fatalf("unexpected PSV params: app_env=%q app_user_id=%q", gotEnv, gotUser)
		}

		// Whitespace-only PSV value fails closed without calling QueryData.
		_, badResp := callMCPSecureTool(t, "cloud-gda-query", map[string]any{"query": "my invoices"}, map[string]any{"app_user_id": "   "})
		if badResp.Error == nil && !badResp.Result.IsError {
			t.Fatalf("expected fail-closed error for whitespace PSV parameter, got %+v", badResp)
		}
		mockSrv.mu.Lock()
		callsAfterBad := mockSrv.calls
		mockSrv.mu.Unlock()
		if callsAfterBad != callsAfterSuccess {
			t.Fatalf("QueryData should not be called on empty PSV value (calls %d -> %d)", callsAfterSuccess, callsAfterBad)
		}
	})

	t.Run("invalid PSV configs fail server startup", func(t *testing.T) {
		tcs := []struct {
			name      string
			staticPSV []any
			psvParams []any
		}{
			{
				name: "plain LLM psvParameter",
				psvParams: []any{
					map[string]any{"name": "app_user_id", "type": "string", "description": "user"},
				},
			},
			{
				name:      "collision with static PSV key",
				staticPSV: []any{map[string]any{"key": "app_env", "value": "prod"}},
				psvParams: []any{
					map[string]any{"name": "app_env", "type": "string", "description": "env", "secure": true},
				},
			},
			{
				name: "non-scalar array psvParameter",
				psvParams: []any{
					map[string]any{
						"name":        "app_roles",
						"type":        "array",
						"description": "roles",
						"items":       map[string]any{"name": "r", "type": "string", "description": "role"},
						"secure":      true,
					},
				},
			},
			{
				name:      "empty static PSV key",
				staticPSV: []any{map[string]any{"key": "  ", "value": "prod"}},
			},
			{
				name:      "empty static PSV value",
				staticPSV: []any{map[string]any{"key": "app_env", "value": "  "}},
			},
			{
				name: "duplicate static PSV key",
				staticPSV: []any{
					map[string]any{"key": "app_env", "value": "prod"},
					map[string]any{"key": "app_env", "value": "staging"},
				},
			},
			{
				name: "authServices psvParameter with default",
				psvParams: []any{
					map[string]any{
						"name":         "app_user_id",
						"type":         "string",
						"description":  "user",
						"default":      "1",
						"authServices": []any{map[string]any{"name": "oidc", "field": "sub"}},
					},
				},
			},
			{
				name: "psvParameter with valueFromParam",
				psvParams: []any{
					map[string]any{
						"name":           "app_user_id",
						"type":           "string",
						"description":    "user",
						"secure":         true,
						"valueFromParam": "query",
					},
				},
			},
		}

		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()

				cfg := getCloudGdaToolsConfig()
				toolCfg := cfg["tools"].(map[string]any)["cloud-gda-query"].(map[string]any)
				if tc.staticPSV != nil {
					toolCfg["context"].(map[string]any)["parameterizedSecureViewParameters"] = map[string]any{
						"parameters": tc.staticPSV,
					}
				}
				if tc.psvParams != nil {
					toolCfg["psvParameters"] = tc.psvParams
				}

				cmd, cleanup, err := tests.StartCmd(ctx, cfg)
				if err != nil {
					t.Fatalf("StartCmd setup error: %v", err)
				}
				defer cleanup()

				out, _ := io.ReadAll(cmd.Out)
				if waitErr := cmd.Wait(ctx); waitErr == nil {
					t.Fatalf("expected startup failure for %s, got nil (logs: %s)", tc.name, strings.TrimSpace(string(out)))
				}
			})
		}
	})
}
