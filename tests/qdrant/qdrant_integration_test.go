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

package qdrant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

var (
	QdrantURL    = os.Getenv("QDRANT_URL")
	QdrantAPIKey = os.Getenv("QDRANT_API_KEY")
)

func setupQdrantContainer(ctx context.Context, t *testing.T) {
	t.Helper()
	QdrantAPIKey = "test-api-key"
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "qdrant/qdrant:v1.20.2",
			ExposedPorts: []string{"6333/tcp"},
			Env:          map[string]string{"QDRANT__SERVICE__API_KEY": QdrantAPIKey},
			WaitingFor:   wait.ForHTTP("/readyz").WithPort("6333/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("failed to start Qdrant container: %s", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })
	endpoint, err := container.PortEndpoint(ctx, "6333/tcp", "http")
	if err != nil {
		t.Fatalf("failed to get Qdrant endpoint: %s", err)
	}
	QdrantURL = endpoint
}

func qdrantRequest(t *testing.T, method, path string, body any) {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("failed to marshal request: %v", err)
	}
	req, err := http.NewRequest(method, QdrantURL+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("api-key", QdrantAPIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, path, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("request %s %s returned status %d", method, path, resp.StatusCode)
	}
}

func createCollection(t *testing.T, name string, vectors map[string]any) {
	t.Helper()
	qdrantRequest(t, http.MethodPut, "/collections/"+name, map[string]any{"vectors": vectors})
	t.Cleanup(func() { qdrantRequest(t, http.MethodDelete, "/collections/"+name, nil) })
}

func TestQdrantToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	if QdrantURL == "" {
		setupQdrantContainer(ctx, t)
	}

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	cities := "toolbox_cities_" + suffix
	docs := "toolbox_docs_" + suffix
	createCollection(t, cities, map[string]any{"location": map[string]any{"size": 3, "distance": "Cosine"}})
	createCollection(t, docs, map[string]any{"size": 768, "distance": "Cosine"})

	vectorParam := map[string]any{
		"name":        "vector",
		"type":        "array",
		"description": "The vector of the city.",
		"items":       map[string]any{"name": "value", "type": "float", "description": "A vector element."},
	}
	countryParam := map[string]any{"name": "country", "type": "string", "description": "The country."}
	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-instance": map[string]any{"type": "qdrant", "url": QdrantURL, "apiKey": QdrantAPIKey},
		},
		"tools": map[string]any{
			"upsert_city": map[string]any{
				"type":            "qdrant-upsert",
				"source":          "my-instance",
				"description":     "Store a city.",
				"collection":      cities,
				"vectorParameter": "vector",
				"using":           "location",
				"parameters": []any{
					map[string]any{"name": "city", "type": "string", "description": "The city."},
					countryParam,
					vectorParam,
				},
			},
			"query_cities": map[string]any{
				"type":            "qdrant-query",
				"source":          "my-instance",
				"description":     "Find cities in a country.",
				"collection":      cities,
				"vectorParameter": "vector",
				"using":           "location",
				"filter":          `{"must": [{"key": "country", "match": {"value": {{json .country}}}}]}`,
				"parameters":      []any{vectorParam, countryParam},
			},
		},
	}

	semanticSearch := os.Getenv("API_KEY") != ""
	if semanticSearch {
		toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, "qdrant-upsert", "", "")
		toolsMap := toolsFile["tools"].(map[string]any)
		for name, vectorParameter := range map[string]string{"insert_docs": "text_to_embed", "search_docs": "query"} {
			tool := toolsMap[name].(map[string]any)
			delete(tool, "statement")
			tool["collection"] = docs
			tool["vectorParameter"] = vectorParameter
		}
		toolsMap["search_docs"].(map[string]any)["kind"] = "qdrant-query"
	}

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, "--enable-api")
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)
	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	if out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out); err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	for _, body := range []string{
		`{"city": "Berlin", "country": "Germany", "vector": [0.9, 0.1, 0.1]}`,
		`{"city": "Munich", "country": "Germany", "vector": [0.1, 0.9, 0.1]}`,
		`{"city": "Paris", "country": "France", "vector": [0.9, 0.1, 0.1]}`,
	} {
		if got := invoke(t, "upsert_city", body); !strings.Contains(got, `"id"`) {
			t.Fatalf("upsert returned %s, want a point ID", got)
		}
	}

	got := invoke(t, "query_cities", `{"vector": [1, 0, 0], "country": "Germany"}`)
	if !regexp.MustCompile(`Berlin.*Munich`).MatchString(got) || strings.Contains(got, "Paris") {
		t.Fatalf("query returned %s, want Berlin and then Munich", got)
	}

	status, resp, err := tests.InvokeMCPTool(t, "query_cities", map[string]any{"vector": []any{0, 1, 0}, "country": "Germany"}, nil)
	if err != nil || status != http.StatusOK || resp.Result.IsError || len(resp.Result.Content) == 0 {
		t.Fatalf("MCP call failed: status %d, err %v, resp %+v", status, err, resp)
	}
	if !strings.Contains(resp.Result.Content[0].Text, "Munich") {
		t.Fatalf("MCP call returned %s first, want Munich", resp.Result.Content[0].Text)
	}

	t.Run("semantic search", func(t *testing.T) {
		if !semanticSearch {
			t.Skip("'API_KEY' not set")
		}
		tests.RunSemanticSearchToolInvokeTest(t, `"id"`, `"id"`, "The quick brown fox jumps over the lazy dog")
	})
}

func invoke(t *testing.T, tool, body string) string {
	t.Helper()
	api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tool)
	resp, respBody := tests.RunRequest(t, http.MethodPost, api, bytes.NewBufferString(body), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s returned status %d: %s", tool, resp.StatusCode, respBody)
	}
	var result struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		t.Fatalf("unable to parse response %s: %v", respBody, err)
	}
	return result.Result
}
