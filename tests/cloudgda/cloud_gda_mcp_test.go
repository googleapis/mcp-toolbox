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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/tests"
)

func getCloudGdaMCPToolsConfig() map[string]any {
	cfg := getCloudGdaToolsConfig()
	toolsMap := cfg["tools"].(map[string]any)
	toolsMap["cloud-gda-query-psv"] = map[string]any{
		"type":        cloudGdaToolType,
		"source":      "my-gda-source",
		"description": "Test GDA Tool with PSV parameters",
		"location":    "us-central1",
		"context": map[string]any{
			"datasourceReferences": map[string]any{
				"spannerReference": map[string]any{
					"databaseReference": map[string]any{
						"projectId":  "test-project",
						"instanceId": "test-instance",
						"databaseId": "test-db",
						"engine":     "GOOGLE_SQL",
					},
				},
			},
			"parameterizedSecureViewParameters": map[string]any{
				"parameters": []any{
					map[string]any{"key": "app_env", "value": "prod"},
				},
			},
		},
		"psvParameters": []any{
			map[string]any{
				"name":        "app_user_id",
				"type":        "string",
				"description": "Verified user ID",
				"secure":      true,
			},
		},
	}
	return cfg
}

func postMCPSecure(t *testing.T, method, toolName string, params map[string]any) (int, []byte) {
	t.Helper()
	const mcpVersion = "2026-07-28"
	p := make(map[string]any, len(params)+1)
	for k, v := range params {
		p[k] = v
	}
	p["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion": mcpVersion,
		"io.modelcontextprotocol/clientInfo":      map[string]any{"name": "TestClient", "version": "1.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{
			"extensions": map[string]any{"com.google.cloud/toolbox.v1": map[string]any{}},
		},
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      uuid.New().String(),
		"method":  method,
		"params":  p,
	})
	if err != nil {
		t.Fatalf("marshal %s request: %v", method, err)
	}
	headers := map[string]string{
		"Content-Type":         "application/json",
		"MCP-Protocol-Version": mcpVersion,
		"Mcp-Method":           method,
	}
	if toolName != "" {
		headers["Mcp-Name"] = toolName
	}
	resp, respBody := tests.RunRequest(t, http.MethodPost, "http://127.0.0.1:5000/mcp", bytes.NewBuffer(body), headers)
	return resp.StatusCode, respBody
}

func runCloudGdaPSVListTools(t *testing.T) {
	t.Helper()
	t.Run("psv tool listed with secure extension", func(t *testing.T) {
		status, respBody := postMCPSecure(t, "tools/list", "", nil)
		if status != http.StatusOK {
			t.Fatalf("expected 200 for tools/list, got %d: %s", status, string(respBody))
		}
		var parsed struct {
			Result struct {
				Tools []map[string]any `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(respBody, &parsed); err != nil {
			t.Fatalf("unmarshal tools/list response: %v", err)
		}
		var psvTool map[string]any
		for _, tool := range parsed.Result.Tools {
			if tool["name"] == "cloud-gda-query-psv" {
				psvTool = tool
				break
			}
		}
		if psvTool == nil {
			t.Fatalf("expected cloud-gda-query-psv in tools/list with secure extension, got %+v", parsed.Result.Tools)
		}
		inputProps := psvTool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if _, leaked := inputProps["app_user_id"]; leaked {
			t.Fatalf("secure psvParameter leaked into LLM inputSchema: %+v", inputProps)
		}
		secureSchema, ok := psvTool["secureInputSchema"].(map[string]any)
		if !ok {
			t.Fatalf("expected secureInputSchema on cloud-gda-query-psv, got %+v", psvTool)
		}
		secureProps := secureSchema["properties"].(map[string]any)
		if _, found := secureProps["app_user_id"]; !found {
			t.Fatalf("expected app_user_id in secureInputSchema, got %+v", secureProps)
		}
	})
}

func runCloudGdaPSVParameters(t *testing.T, mockSrv *mockDataChatServer) {
	t.Helper()
	invokeSecure := func(t *testing.T, args, secureArgs map[string]any) (int, *tests.MCPCallToolResponse) {
		t.Helper()
		status, body := postMCPSecure(t, "tools/call", "cloud-gda-query-psv", map[string]any{
			"name":            "cloud-gda-query-psv",
			"arguments":       args,
			"secureArguments": secureArgs,
		})
		var mcpResp tests.MCPCallToolResponse
		if err := json.Unmarshal(body, &mcpResp); err != nil {
			t.Fatalf("unmarshal MCP response (status %d, body %q): %v", status, string(body), err)
		}
		return status, &mcpResp
	}

	t.Run("static and dynamic secure PSV parameters merge over MCP", func(t *testing.T) {
		status, mcpResp := invokeSecure(t, map[string]any{"query": "my invoices"}, map[string]any{"app_user_id": "user-42"})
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
		_, badResp := invokeSecure(t, map[string]any{"query": "my invoices"}, map[string]any{"app_user_id": "   "})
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
}

func getCloudGdaMCPManifests() []tests.MCPToolManifest {
	return []tests.MCPToolManifest{
		{
			Name:        "cloud-gda-query",
			Description: "Test GDA Tool\n\n" + cloudgda.Guidance,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "A natural language formulation of a database query.",
					},
				},
				"required": []any{"query"},
			},
		},
	}
}

func TestCloudGdaMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	startCloudGdaMockServer(t)
	cloudGDATransport{isMCP: true}.startServer(t, ctx, getCloudGdaMCPToolsConfig())

	tests.RunMCPToolsListMethod(t, getCloudGdaMCPManifests())
	runCloudGdaPSVListTools(t)
}

func TestCloudGdaMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	mockSrv := startCloudGdaMockServer(t)
	tr := cloudGDATransport{isMCP: true}
	tr.startServer(t, ctx, getCloudGdaMCPToolsConfig())

	toolName := "cloud-gda-query"
	res := tr.mustInvoke(t, ctx, toolName, map[string]any{"query": "test question"}, nil)
	if res.status != http.StatusOK || res.toolErr {
		t.Fatalf("unexpected result (status %d, toolErr %t): %s", res.status, res.toolErr, res.result)
	}
	want := `"generated_query":"SELECT * FROM table;"`
	if !strings.Contains(res.result, want) {
		t.Errorf("result %q does not contain %q", res.result, want)
	}

	runCloudGdaPSVParameters(t, mockSrv)
}

func getConversationalAnalyticsMCPManifests() []tests.MCPToolManifest {
	listSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"page_size": map[string]any{
				"type":        "integer",
				"description": "Optional. The maximum number of data agents to return in this call. Must be a positive integer. Only set this to page through the results manually: when both `page_size` and `page_token` are omitted, every page is fetched automatically and all accessible data agents are returned.",
			},
			"page_token": map[string]any{
				"type":        "string",
				"description": "Optional. A page token returned as `nextPageToken` by a previous call, used to fetch the next page. Only set this to page through the results manually; omit it to fetch all accessible data agents at once.",
			},
		},
		"required": []any{},
	}
	getInfoSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data_agent_id": map[string]any{
				"type":        "string",
				"description": "The ID of the data agent to retrieve info for.",
			},
		},
		"required": []any{"data_agent_id"},
	}
	askSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data_agent_id": map[string]any{
				"type":        "string",
				"description": "The ID of the data agent to ask.",
			},
			"user_query_with_context": map[string]any{
				"type":        "string",
				"description": "The question to ask the agent, potentially including conversation history for context.",
			},
		},
		"required": []any{"data_agent_id", "user_query_with_context"},
	}
	createSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data_agent_id": map[string]any{
				"type":        "string",
				"description": `The ID to use for the new data agent. Must start with a lowercase letter, contain only lowercase letters, digits, and hyphens, end with a lowercase letter or digit, and be at most 63 characters long (e.g. "sales-agent").`,
			},
			"agent_config": map[string]any{
				"type": "object",
				"description": `The JSON representation of the DataAgent resource to create. Example:
{
  "displayName": "My Support Agent",
  "description": "An agent that analyzes support tickets.",
  "dataAnalyticsAgent": {
    "publishedContext": {
      "datasourceReferences": {
        "bq": {
          "tableReferences": [
            {
              "projectId": "my-project",
              "datasetId": "support_data",
              "tableId": "tickets"
            }
          ]
        }
      },
      "systemInstruction": "You are a helpful assistant."
    }
  }
}`,
				"additionalProperties": true,
			},
		},
		"required": []any{"data_agent_id", "agent_config"},
	}
	updateSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data_agent_id": map[string]any{
				"type":        "string",
				"description": "The ID of the data agent to update.",
			},
			"agent_config": map[string]any{
				"type": "object",
				"description": `The JSON representation of the DataAgent resource fields to update. Example:
{
  "displayName": "Updated Support Agent",
  "description": "Updated description",
  "dataAnalyticsAgent": {
    "publishedContext": {
      "systemInstruction": "You are a helpful support data analyst."
    }
  }
}`,
				"additionalProperties": true,
			},
			"update_mask": map[string]any{
				"type":        "string",
				"description": `Comma-separated list of fields to update, using the API's camelCase JSON field names (e.g. "displayName,description" or "dataAnalyticsAgent.publishedContext.systemInstruction"). Every field listed here must also be present in agent_config.`,
			},
		},
		"required": []any{"data_agent_id", "agent_config", "update_mask"},
	}
	deleteSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data_agent_id": map[string]any{
				"type":        "string",
				"description": "The ID of the data agent to delete.",
			},
		},
		"required": []any{"data_agent_id"},
	}
	schemas := map[string]map[string]any{
		"list-accessible-data-agents": listSchema,
		"get-data-agent-info":         getInfoSchema,
		"ask-data-agent":              askSchema,
		"create-data-agent":           createSchema,
		"update-data-agent":           updateSchema,
		"delete-data-agent":           deleteSchema,
	}
	var manifests []tests.MCPToolManifest
	for _, tool := range conversationalAnalyticsTestTools() {
		manifests = append(manifests, tests.MCPToolManifest{Name: tool.name, Description: tool.description, InputSchema: schemas[tool.action]})
	}
	return manifests
}

func TestCloudGDAConversationalAnalyticsMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cloudGDATransport{isMCP: true}.startServer(t, ctx, getConversationalAnalyticsToolsConfig(getCloudGDAProject(t)))

	tests.RunMCPToolsListMethod(t, getConversationalAnalyticsMCPManifests())
}

func TestCloudGDAConversationalAnalyticsMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	toolsFile, projectID, datasetName, tableName, secondDataAgentDisplayName := setupConversationalAnalyticsTest(t, ctx)

	tr := cloudGDATransport{isMCP: true}
	tr.startServer(t, ctx, toolsFile)

	runConversationalAnalyticsTests(t, ctx, tr, projectID, datasetName, tableName, secondDataAgentDisplayName)
}
