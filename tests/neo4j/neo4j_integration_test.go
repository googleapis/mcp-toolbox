// Copyright 2024 Google LLC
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

package neo4j

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

const (
	// neo4jImage is the image used for the ephemeral test container.
	neo4jImage = "neo4j:5.26"
)

var (
	Neo4jSourceType = "neo4j"
	Neo4jDatabase   = os.Getenv("NEO4J_DATABASE")
	Neo4jUri        = os.Getenv("NEO4J_URI")
	Neo4jUser       = os.Getenv("NEO4J_USER")
	Neo4jPass       = os.Getenv("NEO4J_PASS")
)

// getNeo4jVars retrieves necessary Neo4j connection details from environment variables.
// It fails the test if any required variable is not set.
func getNeo4jVars(t *testing.T) map[string]any {
	switch "" {
	case Neo4jDatabase:
		t.Fatal("'NEO4J_DATABASE' not set")
	case Neo4jUri:
		t.Fatal("'NEO4J_URI' not set")
	case Neo4jUser:
		t.Fatal("'NEO4J_USER' not set")
	case Neo4jPass:
		t.Fatal("'NEO4J_PASS' not set")
	}

	return map[string]any{
		"type":     Neo4jSourceType,
		"uri":      Neo4jUri,
		"database": Neo4jDatabase,
		"user":     Neo4jUser,
		"password": Neo4jPass,
	}
}

// setupNeo4jContainer starts an ephemeral Neo4j container with the APOC plugin
// (required by the schema tool) and returns its connection parameters.
func setupNeo4jContainer(ctx context.Context, t *testing.T) (uri, user, pass, database string) {
	t.Helper()

	user = "neo4j"
	pass = strings.ReplaceAll(uuid.New().String(), "-", "")
	database = "neo4j"

	req := testcontainers.ContainerRequest{
		Image:        neo4jImage,
		ExposedPorts: []string{"7687/tcp"},
		Env: map[string]string{
			"NEO4J_AUTH":    user + "/" + pass,
			"NEO4J_PLUGINS": `["apoc"]`,
		},
		WaitingFor: wait.ForAll(
			wait.ForLog("Started."),
			wait.ForListeningPort("7687/tcp"),
		).WithDeadline(300 * time.Second),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
		Logger:           log.TestLogger(t),
	})
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("failed to start Neo4j container: %s", err)
	}

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get Neo4j container host: %s", err)
	}

	port, err := container.MappedPort(ctx, "7687/tcp")
	if err != nil {
		t.Fatalf("failed to get Neo4j container mapped port 7687: %s", err)
	}

	return fmt.Sprintf("bolt://%s:%s", host, port.Port()), user, pass, database
}

// setupNeo4jInstance points the suite at a Neo4j instance. It defaults to an
// ephemeral container; the NEO4J_* environment variables take precedence when
// pointing the suite at an external instance. The package-level connection
// variables are restored on cleanup so each test gets its own container.
func setupNeo4jInstance(ctx context.Context, t *testing.T) {
	t.Helper()
	if Neo4jUri != "" {
		return
	}
	t.Logf("NEO4J_URI not set; starting ephemeral %s container", neo4jImage)
	uri, user, pass, database := setupNeo4jContainer(ctx, t)
	origURI, origUser, origPass, origDatabase := Neo4jUri, Neo4jUser, Neo4jPass, Neo4jDatabase
	t.Cleanup(func() {
		Neo4jUri, Neo4jUser, Neo4jPass, Neo4jDatabase = origURI, origUser, origPass, origDatabase
	})
	Neo4jUri, Neo4jUser, Neo4jPass, Neo4jDatabase = uri, user, pass, database
}

// getNeo4jToolsConfig returns the tools file shared by the Neo4j integration
// tests.
func getNeo4jToolsConfig(t *testing.T) map[string]any {
	t.Helper()
	sourceConfig := getNeo4jVars(t)

	// Write config into a file and pass it to the command.
	// This configuration defines the data source and the tools to be tested.
	return map[string]any{
		"sources": map[string]any{
			"my-instance": sourceConfig,
		},
		"tools": map[string]any{
			"my-simple-cypher-tool": map[string]any{
				"type":        "neo4j-cypher",
				"source":      "my-instance",
				"description": "Simple tool to test end to end functionality.",
				"statement":   "RETURN 1 as a;",
			},
			"my-simple-execute-cypher-tool": map[string]any{
				"type":        "neo4j-execute-cypher",
				"source":      "my-instance",
				"description": "Simple tool to test end to end functionality.",
			},
			"my-readonly-execute-cypher-tool": map[string]any{
				"type":        "neo4j-execute-cypher",
				"source":      "my-instance",
				"description": "A readonly cypher execution tool.",
				"readOnly":    true,
			},
			"my-schema-tool": map[string]any{
				"type":        "neo4j-schema",
				"source":      "my-instance",
				"description": "A tool to get the Neo4j schema.",
			},
			"my-schema-tool-with-cache": map[string]any{
				"type":               "neo4j-schema",
				"source":             "my-instance",
				"description":        "A schema tool with a custom cache expiration.",
				"cacheExpireMinutes": 10,
			},
			"my-populated-schema-tool": map[string]any{
				"type":        "neo4j-schema",
				"source":      "my-instance",
				"description": "A tool to get the Neo4j schema from a populated DB.",
			},
			"my-empty-cypher-tool": map[string]any{
				"type":        "neo4j-cypher",
				"source":      "my-instance",
				"description": "Tool that matches no rows, for empty-result coverage.",
				"statement":   "MATCH (n:NoSuchLabel) RETURN n",
			},
		},
	}
}

// TestNeo4jToolEndpoints sets up an integration test server and tests the API endpoints
// for various Neo4j tools, including cypher execution and schema retrieval.
func TestNeo4jToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	setupNeo4jInstance(ctx, t)

	args := []string{"--enable-api"}
	toolsFile := getNeo4jToolsConfig(t)

	insertStmt := `CREATE (n:SenseAIDocument {content: $content, embedding: $text_to_embed}) RETURN 1 as result`
	searchStmt := `
        MATCH (n:SenseAIDocument)
        WITH n, vector.similarity.cosine(n.embedding, $query) AS score
        WHERE score IS NOT NULL
        ORDER BY score DESC
        LIMIT 1
        RETURN n.content as content
    `
	toolsFile = tests.AddSemanticSearchConfig(t, toolsFile, "neo4j-cypher", insertStmt, searchStmt)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Test tool `GET` endpoints to verify their manifests are correct.
	tcs := []struct {
		name string
		api  string
		want map[string]any
	}{
		{
			name: "get my-simple-cypher-tool",
			api:  "http://127.0.0.1:5000/api/tool/my-simple-cypher-tool/",
			want: map[string]any{
				"my-simple-cypher-tool": map[string]any{
					"description":  "Simple tool to test end to end functionality.",
					"parameters":   []any{},
					"authRequired": []any{},
				},
			},
		},
		{
			name: "get my-simple-execute-cypher-tool",
			api:  "http://127.0.0.1:5000/api/tool/my-simple-execute-cypher-tool/",
			want: map[string]any{
				"my-simple-execute-cypher-tool": map[string]any{
					"description": "Simple tool to test end to end functionality.",
					"parameters": []any{
						map[string]any{
							"name":         "cypher",
							"type":         "string",
							"required":     true,
							"description":  "The cypher to execute.",
							"authServices": []any{},
						},
						map[string]any{
							"name":         "dry_run",
							"type":         "boolean",
							"required":     false,
							"description":  "If set to true, the query will be validated and information about the execution will be returned without running the query. Defaults to false.",
							"default":      false,
							"authServices": []any{},
						},
					},
					"authRequired": []any{},
				},
			},
		},
		{
			name: "get my-schema-tool",
			api:  "http://127.0.0.1:5000/api/tool/my-schema-tool/",
			want: map[string]any{
				"my-schema-tool": map[string]any{
					"description":  "A tool to get the Neo4j schema.",
					"parameters":   []any{},
					"authRequired": []any{},
				},
			},
		},
		{
			name: "get my-schema-tool-with-cache",
			api:  "http://127.0.0.1:5000/api/tool/my-schema-tool-with-cache/",
			want: map[string]any{
				"my-schema-tool-with-cache": map[string]any{
					"description":  "A schema tool with a custom cache expiration.",
					"parameters":   []any{},
					"authRequired": []any{},
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Get(tc.api)
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("response status code is not 200")
			}

			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["tools"]
			if !ok {
				t.Fatalf("unable to find tools in response body")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	// Test tool `invoke` endpoints to verify their functionality.
	runNeo4jInvokeTests(t, ctx)

	// Semantic search tests
	semanticInsertWant := `[{"result":1}]`
	semanticSearchWant := `[{"content":"The quick brown fox jumps over the lazy dog"}]`
	tests.RunSemanticSearchToolInvokeTest(t, semanticInsertWant, semanticInsertWant, semanticSearchWant)
}

type neo4jExecConfig struct {
	isMCP bool
}

type neo4jExecOption func(*neo4jExecConfig)

func withMCPExec() neo4jExecOption {
	return func(c *neo4jExecConfig) {
		c.isMCP = true
	}
}

// runNeo4jInvokeTests runs the Neo4j tool invocation cases against either the
// REST API (default) or the MCP endpoint (when withMCPExec is passed).
func runNeo4jInvokeTests(t *testing.T, ctx context.Context, opts ...neo4jExecOption) {
	cfg := &neo4jExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	for _, tc := range getNeo4jInvokeTestCases() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.prepareData != nil {
				tc.prepareData(t)
			}

			var got string
			if cfg.isMCP {
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.args, nil)
				if err != nil {
					t.Fatalf("native error executing %s: %s", tc.toolName, err)
				}
				if statusCode != http.StatusOK {
					t.Fatalf("expected status %d, got %d", http.StatusOK, statusCode)
				}
				if mcpResp.Error != nil {
					t.Fatalf("%s returned JSON-RPC error: %v", tc.toolName, mcpResp.Error)
				}

				if tc.wantErr {
					if !mcpResp.Result.IsError {
						t.Fatalf("%s: expected an error result, got: %v", tc.toolName, mcpResp.Result)
					}
					var errText strings.Builder
					for _, content := range mcpResp.Result.Content {
						errText.WriteString(content.Text)
					}
					got = errText.String()
				} else {
					if mcpResp.Result.IsError {
						t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
					}
					// Neo4j results are returned as a single JSON document, which the
					// MCP server sends as one text content block.
					if len(mcpResp.Result.Content) != 1 {
						t.Fatalf("%s returned %d content blocks, want 1: %v", tc.toolName, len(mcpResp.Result.Content), mcpResp.Result.Content)
					}
					got = mcpResp.Result.Content[0].Text
				}
			} else {
				api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
				reqBytes, err := json.Marshal(tc.args)
				if err != nil {
					t.Fatalf("error marshaling request body: %s", err)
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, api, bytes.NewBuffer(reqBytes))
				if err != nil {
					t.Fatalf("error creating request: %s", err)
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("error when sending a request: %s", err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					bodyBytes, _ := io.ReadAll(resp.Body)
					t.Fatalf("response status code: got %d, want %d: %s", resp.StatusCode, http.StatusOK, string(bodyBytes))
				}

				var body map[string]interface{}
				err = json.NewDecoder(resp.Body).Decode(&body)
				if err != nil {
					t.Fatalf("error parsing response body")
				}
				var ok bool
				got, ok = body["result"].(string)
				if !ok {
					t.Fatalf("unable to find result in response body")
				}
			}

			if tc.validateFunc != nil {
				tc.validateFunc(t, got)
			} else if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

// neo4jInvokeTestCase describes one tool invocation shared by the REST and MCP
// Neo4j integration tests. wantErr marks invocations the tool is expected to
// reject; the MCP test asserts these return an error result.
type neo4jInvokeTestCase struct {
	name         string
	toolName     string
	args         map[string]any
	want         string
	wantErr      bool
	prepareData  func(t *testing.T)
	validateFunc func(t *testing.T, body string)
}

// getNeo4jInvokeTestCases returns the tool invocations exercised by both the
// REST and MCP Neo4j integration tests.
func getNeo4jInvokeTestCases() []neo4jInvokeTestCase {
	return []neo4jInvokeTestCase{
		{
			name:     "invoke my-simple-cypher-tool",
			toolName: "my-simple-cypher-tool",
			args:     map[string]any{},
			want:     "[{\"a\":1}]",
		},
		{
			name:     "invoke my-empty-cypher-tool returns an empty slice, not null",
			toolName: "my-empty-cypher-tool",
			args:     map[string]any{},
			validateFunc: func(t *testing.T, body string) {
				if body != "[]" {
					t.Fatalf("a query that matches no rows should serialize as [], got %q", body)
				}
			},
		},
		{
			name:     "invoke my-simple-execute-cypher-tool",
			toolName: "my-simple-execute-cypher-tool",
			args:     map[string]any{"cypher": "RETURN 1 as a;"},
			want:     "[{\"a\":1}]",
		},
		{
			name:     "invoke my-simple-execute-cypher-tool with dry_run",
			toolName: "my-simple-execute-cypher-tool",
			args:     map[string]any{"cypher": "MATCH (n:Test) RETURN n", "dry_run": true},
			validateFunc: func(t *testing.T, body string) {
				var result []map[string]any
				if err := json.Unmarshal([]byte(body), &result); err != nil {
					t.Fatalf("failed to unmarshal dry_run result: %v", err)
				}
				if len(result) == 0 {
					t.Fatalf("expected a query plan, but got an empty result")
				}

				operatorValue, ok := result[0]["operator"]
				if !ok {
					t.Fatalf("expected key 'Operator' not found in dry_run response: %s", body)
				}

				operatorStr, ok := operatorValue.(string)
				if !ok {
					t.Fatalf("expected 'Operator' to be a string, but got %T", operatorValue)
				}

				if operatorStr != "ProduceResults@neo4j" {
					t.Errorf("unexpected operator: got %q, want %q", operatorStr, "ProduceResults@neo4j")
				}

				childrenCount, ok := result[0]["childrenCount"]
				if !ok {
					t.Fatalf("expected key 'ChildrenCount' not found in dry_run response: %s", body)
				}

				if childrenCount.(float64) != 1 {
					t.Errorf("unexpected children count: got %v, want %d", childrenCount, 1)
				}
			},
		},
		{
			name:     "invoke my-simple-execute-cypher-tool with dry_run and invalid syntax",
			toolName: "my-simple-execute-cypher-tool",
			args:     map[string]any{"cypher": "RTN 1", "dry_run": true},
			wantErr:  true,
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, "unable to execute query") {
					t.Errorf("expected error message not found in body: %s", body)
				}
			},
		},
		{
			name:     "invoke readonly tool with write query",
			toolName: "my-readonly-execute-cypher-tool",
			args:     map[string]any{"cypher": "CREATE (n:TestNode)"},
			wantErr:  true,
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, "this tool is read-only and cannot execute write queries") {
					t.Errorf("expected error message not found in body: %s", body)
				}
			},
		},
		{
			name:     "invoke readonly tool with write query and dry_run",
			toolName: "my-readonly-execute-cypher-tool",
			args:     map[string]any{"cypher": "CREATE (n:TestNode)", "dry_run": true},
			wantErr:  true,
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, "this tool is read-only and cannot execute write queries") {
					t.Errorf("expected error message not found in body: %s", body)
				}
			},
		},
		{
			// The keyword check reads "//" inside the string literal as the start
			// of a comment, so it classifies this write as a read. Neo4j must still
			// reject it, because readOnly queries run in a READ access mode
			// transaction.
			name:     "invoke readonly tool with write query that the keyword check misses",
			toolName: "my-readonly-execute-cypher-tool",
			args:     map[string]any{"cypher": "WITH 'http://example.com' AS url CREATE (n:TestNode {url: url})"},
			wantErr:  true,
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, "Neo.ClientError.Statement.AccessMode") {
					t.Errorf("expected Neo4j access mode error not found in body: %s", body)
				}
			},
		},
		{
			name:     "invoke my-schema-tool",
			toolName: "my-schema-tool",
			args:     map[string]any{},
			validateFunc: func(t *testing.T, body string) {
				var result map[string]any
				if err := json.Unmarshal([]byte(body), &result); err != nil {
					t.Fatalf("failed to unmarshal schema result: %v", err)
				}
				// Check for the presence of top-level keys in the schema response.
				expectedKeys := []string{"nodeLabels", "relationships", "constraints", "indexes", "databaseInfo", "statistics"}
				for _, key := range expectedKeys {
					if _, ok := result[key]; !ok {
						t.Errorf("expected key %q not found in schema response", key)
					}
				}
			},
		},
		{
			name:     "invoke my-schema-tool-with-cache",
			toolName: "my-schema-tool-with-cache",
			args:     map[string]any{},
			validateFunc: func(t *testing.T, body string) {
				var result map[string]any
				if err := json.Unmarshal([]byte(body), &result); err != nil {
					t.Fatalf("failed to unmarshal schema result: %v", err)
				}
				// Also check the structure of the schema response for the cached tool.
				expectedKeys := []string{"nodeLabels", "relationships", "constraints", "indexes", "databaseInfo", "statistics"}
				for _, key := range expectedKeys {
					if _, ok := result[key]; !ok {
						t.Errorf("expected key %q not found in schema response", key)
					}
				}
			},
		},
		{
			name:     "invoke my-schema-tool with populated data",
			toolName: "my-populated-schema-tool",
			args:     map[string]any{},
			prepareData: func(t *testing.T) {
				ctx := context.Background()
				driver, err := neo4j.NewDriver(Neo4jUri, neo4j.BasicAuth(Neo4jUser, Neo4jPass, ""))
				if err != nil {
					t.Fatalf("failed to create neo4j driver: %v", err)
				}
				t.Cleanup(func() {
					if err := driver.Close(ctx); err != nil {
						t.Errorf("failed to close driver during cleanup: %v", err)
					}
				})

				// Helper to execute queries for setup and teardown.
				execute := func(query string) {
					session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: Neo4jDatabase})
					defer session.Close(ctx)
					// Use ExecuteWrite to ensure the query is committed before proceeding.
					_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
						_, err := tx.Run(ctx, query, nil)
						return nil, err
					})

					// Don't fail the test on teardown errors (e.g., entity doesn't exist).
					if err != nil && !strings.Contains(query, "DROP") {
						t.Fatalf("query failed: %s\nerror: %v", query, err)
					}
				}

				// Teardown logic is registered in t.Cleanup (LIFO) so it runs before
				// driver.Close even if the test or cleanup queries fail.
				t.Cleanup(func() {
					execute("DROP CONSTRAINT PersonNameUnique IF EXISTS")
					execute("DROP INDEX MovieTitleIndex IF EXISTS")
					execute("MATCH (n) DETACH DELETE n")
				})

				// Setup: Create constraints, indexes, and data.
				execute("MERGE (p:Person {name: 'Alice'}) MERGE (m:Movie {title: 'The Matrix'}) MERGE (p)-[:ACTED_IN]->(m)")
				execute("CREATE CONSTRAINT PersonNameUnique IF NOT EXISTS FOR (p:Person) REQUIRE p.name IS UNIQUE")
				execute("CREATE INDEX MovieTitleIndex IF NOT EXISTS FOR (m:Movie) ON (m.title)")
			},
			validateFunc: func(t *testing.T, body string) {
				// Define structs for unmarshaling the detailed schema.
				type Property struct {
					Name  string   `json:"name"`
					Types []string `json:"types"`
				}
				type NodeLabel struct {
					Name       string     `json:"name"`
					Properties []Property `json:"properties"`
				}
				type Relationship struct {
					Type      string `json:"type"`
					StartNode string `json:"startNode"`
					EndNode   string `json:"endNode"`
				}
				type Constraint struct {
					Name       string   `json:"name"`
					Label      string   `json:"label"`
					Properties []string `json:"properties"`
				}
				type Index struct {
					Name       string   `json:"name"`
					Label      string   `json:"label"`
					Properties []string `json:"properties"`
				}
				type Schema struct {
					NodeLabels    []NodeLabel    `json:"nodeLabels"`
					Relationships []Relationship `json:"relationships"`
					Constraints   []Constraint   `json:"constraints"`
					Indexes       []Index        `json:"indexes"`
				}

				var schema Schema
				if err := json.Unmarshal([]byte(body), &schema); err != nil {
					t.Fatalf("failed to unmarshal schema json: %v\nResponse body: %s", err, body)
				}

				// --- Validate Node Labels and Properties ---
				var personLabelFound, movieLabelFound bool
				for _, l := range schema.NodeLabels {
					if l.Name == "Person" {
						personLabelFound = true
						propFound := false
						for _, p := range l.Properties {
							if p.Name == "name" {
								propFound = true
								break
							}
						}
						if !propFound {
							t.Errorf("expected Person label to have 'name' property, but it was not found")
						}
					}
					if l.Name == "Movie" {
						movieLabelFound = true
						propFound := false
						for _, p := range l.Properties {
							if p.Name == "title" {
								propFound = true
								break
							}
						}
						if !propFound {
							t.Errorf("expected Movie label to have 'title' property, but it was not found")
						}
					}
				}
				if !personLabelFound {
					t.Error("expected to find 'Person' in nodeLabels")
				}
				if !movieLabelFound {
					t.Error("expected to find 'Movie' in nodeLabels")
				}

				// --- Validate Relationships ---
				relFound := false
				for _, r := range schema.Relationships {
					if r.Type == "ACTED_IN" && r.StartNode == "Person" && r.EndNode == "Movie" {
						relFound = true
						break
					}
				}
				if !relFound {
					t.Errorf("expected to find relationship '(:Person)-[:ACTED_IN]->(:Movie)', but it was not found")
				}

				// --- Validate Constraints ---
				constraintFound := false
				for _, c := range schema.Constraints {
					if c.Name == "PersonNameUnique" && c.Label == "Person" {
						propFound := false
						for _, p := range c.Properties {
							if p == "name" {
								propFound = true
								break
							}
						}
						if propFound {
							constraintFound = true
							break
						}
					}
				}
				if !constraintFound {
					t.Errorf("expected to find constraint 'PersonNameUnique' on Person(name), but it was not found")
				}

				// --- Validate Indexes ---
				indexFound := false
				for _, i := range schema.Indexes {
					if i.Name == "MovieTitleIndex" && i.Label == "Movie" {
						propFound := false
						for _, p := range i.Properties {
							if p == "title" {
								propFound = true
								break
							}
						}
						if propFound {
							indexFound = true
							break
						}
					}
				}
				if !indexFound {
					t.Errorf("expected to find index 'MovieTitleIndex' on Movie(title), but it was not found")
				}
			},
		},
	}
}

// GE01 CI probe touch
