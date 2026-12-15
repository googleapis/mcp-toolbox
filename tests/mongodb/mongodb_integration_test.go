// Copyright 2025 Google LLC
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

package mongodb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	tcmongodb "github.com/testcontainers/testcontainers-go/modules/mongodb"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var (
	MongoDbSourceType = "mongodb"
	MongoDbToolType   = "mongodb-find"
	MongoDbDatabase   = "testdb"
)

func setupMongoDBContainer(ctx context.Context, t *testing.T) (string, func()) {
	t.Helper()

	mongodbContainer, err := tcmongodb.Run(ctx, "mongo:6")
	if err != nil {
		t.Fatalf("failed to start mongodb container: %s", err)
	}

	cleanup := func() {
		if err := mongodbContainer.Terminate(context.Background()); err != nil {
			t.Logf("failed to terminate mongodb container: %s", err)
		}
	}

	endpoint, err := mongodbContainer.ConnectionString(ctx)
	if err != nil {
		cleanup()
		t.Fatalf("failed to get mongodb connection string: %s", err)
	}

	return endpoint, cleanup
}

func getMongoDBVars(uri string) map[string]any {
	return map[string]any{
		"type": MongoDbSourceType,
		"uri":  uri,
	}
}

func initMongoDbDatabase(ctx context.Context, uri, database string) (*mongo.Database, error) {
	// Create a new mongodb Database
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, fmt.Errorf("unable to connect to mongodb: %s", err)
	}
	err = client.Ping(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("unable to connect to mongodb: %s", err)
	}
	return client.Database(database), nil
}

func TestMongoDBToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	uri, cleanupContainer := setupMongoDBContainer(ctx, t)
	defer cleanupContainer()

	sourceConfig := getMongoDBVars(uri)

	args := []string{"--enable-api"}

	database, err := initMongoDbDatabase(ctx, uri, MongoDbDatabase)
	if err != nil {
		t.Fatalf("unable to create MongoDB connection: %s", err)
	}

	// set up data for param tool
	teardownDB := setupMongoDB(t, ctx, database)
	defer teardownDB(t)

	// Write config into a file and pass it to command
	toolsFile := getMongoDBToolsConfig(sourceConfig, MongoDbToolType)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Get configs for tests
	select1Want := `[{"_id":3,"id":3,"name":"Sid"}]`
	myToolId3NameAliceWant := `[{"_id":5,"id":3,"name":"Alice"}]`
	myToolById4Want := `[]`
	mcpMyFailToolWant := `invalid JSON input: missing colon after key `
	mcpMyToolId3NameAliceWant := `{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"_id\":5,\"id\":3,\"name\":\"Alice\"}"}]}}`
	mcpAuthRequiredWant := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"_id\":3,\"id\":3,\"name\":\"Sid\"}"}]}}`

	// Run tests
	tests.RunToolGetTest(t)
	tests.RunToolInvokeTest(t, select1Want,
		tests.WithMyToolId3NameAliceWant(myToolId3NameAliceWant),
		tests.WithMyArrayToolWant(myToolId3NameAliceWant),
		tests.WithMyToolById4Want(myToolById4Want),
	)
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, select1Want,
		tests.WithMcpMyToolId3NameAliceWant(mcpMyToolId3NameAliceWant),
		tests.WithMcpSelect1Want(mcpAuthRequiredWant),
	)

	delete1Want := "1"
	deleteManyWant := "2"
	runToolDeleteInvokeTest(t, delete1Want, deleteManyWant)

	insert1Want := `"68666e1035bb36bf1b4d47fb"`
	insertManyWant := `["68667a6436ec7d0363668db7","68667a6436ec7d0363668db8","68667a6436ec7d0363668db9"]`
	runToolInsertInvokeTest(t, insert1Want, insertManyWant)

	update1Want := "1"
	updateManyWant := "[2,0,2]"
	runToolUpdateInvokeTest(t, update1Want, updateManyWant)

	aggregate1Want := `[{"id":2}]`
	aggregateManyWant := `[{"id":500},{"id":501}]`
	runToolAggregateInvokeTest(t, aggregate1Want, aggregateManyWant)

	runToolRuntimeCollectionInvokeTest(t, select1Want)

	runToolListCollectionsInvokeTest(t)
}

// invokeToolResult posts to a tool's invoke endpoint and returns the result string.
func invokeToolResult(t *testing.T, api, body string) string {
	t.Helper()
	resp, err := http.Post(api, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("unable to send request: %s", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(b))
	}
	var parsed map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("error parsing response body: %s", err)
	}
	got, ok := parsed["result"].(string)
	if !ok {
		t.Fatalf("unable to find result in response body: %v", parsed)
	}
	return got
}

func runToolListCollectionsInvokeTest(t *testing.T) {
	got := invokeToolResult(t, "http://127.0.0.1:5000/api/tool/my-list-collections-tool/invoke", `{}`)
	if !strings.Contains(got, `"test_collection"`) {
		t.Fatalf("expected the seeded collection in the listing, got %q", got)
	}
}

type mongoDBExecConfig struct {
	isMCP bool
}

type mongoDBExecOption func(*mongoDBExecConfig)

func withMCPExec() mongoDBExecOption {
	return func(c *mongoDBExecConfig) {
		c.isMCP = true
	}
}

func runToolRuntimeCollectionInvokeTest(t *testing.T, want string, opts ...mongoDBExecOption) {
	cfg := &mongoDBExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	// The tool has no collection in its config, so it is supplied at runtime.
	invokeTcs := []struct {
		name        string
		requestBody io.Reader
		want        string
		wantMCPErr  string
	}{
		{
			name:        "invoke with runtime collection",
			requestBody: bytes.NewBuffer([]byte(`{ "id": 3, "collection": "test_collection" }`)),
			want:        want,
		},
		{
			name:        "invoke without collection returns an error",
			requestBody: bytes.NewBuffer([]byte(`{ "id": 3 }`)),
			want:        `{"error":"parameter \"collection\" is required"}`,
			wantMCPErr:  `parameter "collection" is required`,
		},
	}

	api := "http://127.0.0.1:5000/api/tool/my-runtime-collection-tool/invoke"
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			if cfg.isMCP {
				var args map[string]any
				if err := json.NewDecoder(tc.requestBody).Decode(&args); err != nil {
					t.Fatalf("error decoding request body: %s", err)
				}
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, "my-runtime-collection-tool", args, nil)
				if err != nil {
					t.Fatalf("native error executing my-runtime-collection-tool: %s", err)
				}
				if statusCode != http.StatusOK {
					t.Fatalf("expected status 200, got %d", statusCode)
				}
				if tc.wantMCPErr != "" {
					tests.AssertMCPError(t, mcpResp, tc.wantMCPErr)
					return
				}
				if mcpResp.Error != nil {
					t.Fatalf("my-runtime-collection-tool returned JSON-RPC error: %v", mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("my-runtime-collection-tool returned error result: %v", mcpResp.Result)
				}
				texts := make([]string, 0, len(mcpResp.Result.Content))
				for _, content := range mcpResp.Result.Content {
					texts = append(texts, content.Text)
				}
				got := "[" + strings.Join(texts, ",") + "]"
				if got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
				return
			}

			req, err := http.NewRequest(http.MethodPost, api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			var body map[string]interface{}
			if err = json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("error parsing response body")
			}
			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}
			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runToolDeleteInvokeTest(t *testing.T, delete1Want, deleteManyWant string, opts ...mongoDBExecOption) {
	cfg := &mongoDBExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		toolName      string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-delete-one-tool",
			toolName:      "my-delete-one-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-delete-one-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "id" : 100 }`)),
			want:          delete1Want,
			isErr:         false,
		},
		{
			name:          "invoke my-delete-many-tool",
			toolName:      "my-delete-many-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-delete-many-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "id" : 101 }`)),
			want:          deleteManyWant,
			isErr:         false,
		},
	}

	for _, tc := range invokeTcs {

		t.Run(tc.name, func(t *testing.T) {
			if cfg.isMCP {
				var args map[string]any
				if err := json.NewDecoder(tc.requestBody).Decode(&args); err != nil {
					t.Fatalf("error decoding request body: %s", err)
				}
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, args, tc.requestHeader)
				if err != nil {
					t.Fatalf("native error executing %s: %s", tc.toolName, err)
				}
				if statusCode != http.StatusOK {
					if tc.isErr {
						return
					}
					t.Fatalf("expected status 200, got %d", statusCode)
				}
				if mcpResp.Error != nil {
					t.Fatalf("%s returned JSON-RPC error: %v", tc.toolName, mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
				}
				if len(mcpResp.Result.Content) != 1 {
					t.Fatalf("%s returned %d content blocks, want 1: %v", tc.toolName, len(mcpResp.Result.Content), mcpResp.Result.Content)
				}
				if got := mcpResp.Result.Content[0].Text; got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
				return
			}

			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runToolInsertInvokeTest(t *testing.T, insert1Want, insertManyWant string, opts ...mongoDBExecOption) {
	cfg := &mongoDBExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		toolName      string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-insert-one-tool",
			toolName:      "my-insert-one-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-insert-one-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "data" : "{ \"_id\": { \"$oid\": \"68666e1035bb36bf1b4d47fb\" },  \"id\" : 200 }" }"`)),
			want:          insert1Want,
			isErr:         false,
		},
		{
			name:          "invoke my-insert-many-tool",
			toolName:      "my-insert-many-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-insert-many-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "data" : "[{ \"_id\": { \"$oid\": \"68667a6436ec7d0363668db7\"} , \"id\" : 201 }, { \"_id\" : { \"$oid\": \"68667a6436ec7d0363668db8\"}, \"id\" : 202 }, { \"_id\": { \"$oid\": \"68667a6436ec7d0363668db9\"}, \"id\": 203 }]" }`)),
			want:          insertManyWant,
			isErr:         false,
		},
	}

	for _, tc := range invokeTcs {

		t.Run(tc.name, func(t *testing.T) {
			if cfg.isMCP {
				var args map[string]any
				if err := json.NewDecoder(tc.requestBody).Decode(&args); err != nil {
					t.Fatalf("error decoding request body: %s", err)
				}
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, args, tc.requestHeader)
				if err != nil {
					t.Fatalf("native error executing %s: %s", tc.toolName, err)
				}
				if statusCode != http.StatusOK {
					if tc.isErr {
						return
					}
					t.Fatalf("expected status 200, got %d", statusCode)
				}
				if mcpResp.Error != nil {
					t.Fatalf("%s returned JSON-RPC error: %v", tc.toolName, mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
				}
				texts := make([]string, 0, len(mcpResp.Result.Content))
				for _, content := range mcpResp.Result.Content {
					texts = append(texts, content.Text)
				}
				var got string
				if strings.HasPrefix(tc.want, "[") {
					got = "[" + strings.Join(texts, ",") + "]"
				} else if len(texts) == 1 {
					got = texts[0]
				}
				if got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
				return
			}

			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runToolUpdateInvokeTest(t *testing.T, update1Want, updateManyWant string, opts ...mongoDBExecOption) {
	cfg := &mongoDBExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		toolName      string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		isErr         bool
	}{
		{
			name:          "invoke my-update-one-tool",
			toolName:      "my-update-one-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-update-one-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "id": 300, "name": "Bob" }`)),
			want:          update1Want,
			isErr:         false,
		},
		{
			name:          "invoke my-update-many-tool",
			toolName:      "my-update-many-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-update-many-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "id": 400, "name" : "Alice" }`)),
			want:          updateManyWant,
			isErr:         false,
		},
	}

	for _, tc := range invokeTcs {

		t.Run(tc.name, func(t *testing.T) {
			if cfg.isMCP {
				var args map[string]any
				if err := json.NewDecoder(tc.requestBody).Decode(&args); err != nil {
					t.Fatalf("error decoding request body: %s", err)
				}
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, args, tc.requestHeader)
				if err != nil {
					t.Fatalf("native error executing %s: %s", tc.toolName, err)
				}
				if statusCode != http.StatusOK {
					if tc.isErr {
						return
					}
					t.Fatalf("expected status 200, got %d", statusCode)
				}
				if mcpResp.Error != nil {
					t.Fatalf("%s returned JSON-RPC error: %v", tc.toolName, mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
				}
				texts := make([]string, 0, len(mcpResp.Result.Content))
				for _, content := range mcpResp.Result.Content {
					texts = append(texts, content.Text)
				}
				var got string
				if strings.HasPrefix(tc.want, "[") {
					got = "[" + strings.Join(texts, ",") + "]"
				} else if len(texts) == 1 {
					got = texts[0]
				}
				if got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
				return
			}

			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runToolAggregateInvokeTest(t *testing.T, aggregate1Want string, aggregateManyWant string, opts ...mongoDBExecOption) {
	cfg := &mongoDBExecConfig{}
	for _, opt := range opts {
		opt(cfg)
	}

	// Test tool invoke endpoint
	invokeTcs := []struct {
		name          string
		toolName      string
		api           string
		requestHeader map[string]string
		requestBody   io.Reader
		want          string
		wantMCPErr    string
		isErr         bool
	}{
		{
			name:          "invoke my-aggregate-tool",
			toolName:      "my-aggregate-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-aggregate-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "name": "Jane" }`)),
			want:          aggregate1Want,
			isErr:         false,
		},
		{
			name:          "invoke my-aggregate-tool",
			toolName:      "my-aggregate-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-aggregate-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "name" : "ToBeAggregated" }`)),
			want:          aggregateManyWant,
			isErr:         false,
		},
		{
			name:          "invoke my-read-only-aggregate-tool",
			toolName:      "my-read-only-aggregate-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-read-only-aggregate-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "name" : "ToBeAggregated" }`)),
			want:          `{"error":"error processing request: this is not a read-only pipeline: {\"$out\":\"target_collection\"}"}`,
			wantMCPErr:    "this is not a read-only pipeline",
			isErr:         false,
		},
		{
			name:          "invoke my-read-write-aggregate-tool",
			toolName:      "my-read-write-aggregate-tool",
			api:           "http://127.0.0.1:5000/api/tool/my-read-write-aggregate-tool/invoke",
			requestHeader: map[string]string{},
			requestBody:   bytes.NewBuffer([]byte(`{ "name" : "ToBeAggregated" }`)),
			want:          "[]",
			isErr:         false,
		},
	}

	for _, tc := range invokeTcs {

		t.Run(tc.name, func(t *testing.T) {
			if cfg.isMCP {
				var args map[string]any
				if err := json.NewDecoder(tc.requestBody).Decode(&args); err != nil {
					t.Fatalf("error decoding request body: %s", err)
				}
				statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, args, tc.requestHeader)
				if err != nil {
					t.Fatalf("native error executing %s: %s", tc.toolName, err)
				}
				if statusCode != http.StatusOK {
					if tc.isErr {
						return
					}
					t.Fatalf("expected status 200, got %d", statusCode)
				}
				if tc.wantMCPErr != "" {
					tests.AssertMCPError(t, mcpResp, tc.wantMCPErr)
					return
				}
				if mcpResp.Error != nil {
					t.Fatalf("%s returned JSON-RPC error: %v", tc.toolName, mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("%s returned error result: %v", tc.toolName, mcpResp.Result)
				}
				texts := make([]string, 0, len(mcpResp.Result.Content))
				for _, content := range mcpResp.Result.Content {
					texts = append(texts, content.Text)
				}
				got := "[" + strings.Join(texts, ",") + "]"
				if got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
				return
			}

			// Send Tool invocation request
			req, err := http.NewRequest(http.MethodPost, tc.api, tc.requestBody)
			if err != nil {
				t.Fatalf("unable to create request: %s", err)
			}
			req.Header.Add("Content-type", "application/json")
			for k, v := range tc.requestHeader {
				req.Header.Add(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				if tc.isErr {
					return
				}
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(bodyBytes))
			}

			// Check response body
			var body map[string]interface{}
			err = json.NewDecoder(resp.Body).Decode(&body)
			if err != nil {
				t.Fatalf("error parsing response body")
			}

			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body")
			}

			if got != tc.want {
				t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
			}
		})
	}
}

func setupMongoDB(t *testing.T, ctx context.Context, database *mongo.Database) func(*testing.T) {
	collectionName := "test_collection"

	if err := database.Collection(collectionName).Drop(ctx); err != nil {
		t.Logf("Warning: failed to drop collection before setup: %v", err)
	}

	documents := []map[string]any{
		{"_id": 1, "id": 1, "name": "Alice", "email": tests.ServiceAccountEmail},
		{"_id": 14, "id": 2, "name": "FakeAlice", "email": "fakeAlice@gmail.com"},
		{"_id": 2, "id": 2, "name": "Jane"},
		{"_id": 3, "id": 3, "name": "Sid"},
		{"_id": 5, "id": 3, "name": "Alice", "email": "alice@gmail.com"},
		{"_id": 6, "id": 100, "name": "ToBeDeleted", "email": "bob@gmail.com"},
		{"_id": 7, "id": 101, "name": "ToBeDeleted", "email": "bob1@gmail.com"},
		{"_id": 8, "id": 101, "name": "ToBeDeleted", "email": "bob2@gmail.com"},
		{"_id": 9, "id": 300, "name": "ToBeUpdatedToBob", "email": "bob@gmail.com"},
		{"_id": 10, "id": 400, "name": "ToBeUpdatedToAlice", "email": "alice@gmail.com"},
		{"_id": 11, "id": 400, "name": "ToBeUpdatedToAlice", "email": "alice@gmail.com"},
		{"_id": 12, "id": 500, "name": "ToBeAggregated", "email": "agatha@gmail.com"},
		{"_id": 13, "id": 501, "name": "ToBeAggregated", "email": "agatha@gmail.com"},
	}
	for _, doc := range documents {
		_, err := database.Collection(collectionName).InsertOne(ctx, doc)
		if err != nil {
			t.Fatalf("unable to insert test data: %s", err)
		}
	}

	return func(t *testing.T) {
		// tear down test
		err := database.Collection(collectionName).Drop(ctx)
		if err != nil {
			t.Errorf("Teardown failed: %s", err)
		}
	}

}

func getMongoDBToolsConfig(sourceConfig map[string]any, toolType string) map[string]any {
	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-instance": sourceConfig,
		},
		"authServices": map[string]any{
			"my-google-auth": map[string]any{
				"type":     "google",
				"clientId": tests.ClientId,
			},
		},
		"tools": map[string]any{
			"my-simple-tool": map[string]any{
				"type":           "mongodb-find-one",
				"source":         "my-instance",
				"description":    "Simple tool to test end to end functionality.",
				"collection":     "test_collection",
				"filterPayload":  `{ "_id" : 3 }`,
				"filterParams":   []any{},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
			},
			"my-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test invocation with params.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "id" : {{ .id }}, "name" : {{json .name }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "user id",
					},
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-secure-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test secure parameters.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "$or": [ { "id": 1, "name": {{json .name }} }, { "id": {{ .id }}, "name": "Sid" } ] }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "user id",
					},
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
						"secure":      true,
					},
				},
				"projectPayload": `{ "_id": 0, "id": 1, "name" : 1 }`,
				"sortPayload":    `{ "id": 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-tool-by-id": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test invocation with params.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "id" : {{ .id }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "user id",
					},
				},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-list-collections-tool": map[string]any{
				"type":        "mongodb-list-collections",
				"source":      "my-instance",
				"description": "Tool to test collection discovery.",
				"database":    MongoDbDatabase,
			},
			"my-runtime-collection-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test runtime collection selection.",
				"authRequired":  []string{},
				"filterPayload": `{ "_id" : {{ .id }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "user id",
					},
				},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-tool-by-name": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test invocation with params.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "name" : {{json .name }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
						"required":    false,
					},
				},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-array-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test invocation with array.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "name": { "$in": {{json .nameArray}} }, "_id": 5 }`,
				"filterParams": []map[string]any{
					{
						"name":        "nameArray",
						"type":        "array",
						"description": "user names",
						"items": map[string]any{
							"name":        "username",
							"type":        "string",
							"description": "string item"},
					},
				},
				"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-auth-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test authenticated parameters.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "email" : {{json .email }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "email",
						"type":        "string",
						"description": "user email",
						"authServices": []map[string]string{
							{
								"name":  "my-google-auth",
								"field": "email",
							},
						},
					},
				},
				"projectPayload": `{ "_id": 0, "name" : 1 }`,
				"database":       MongoDbDatabase,
				"limit":          10,
			},
			"my-auth-required-tool": map[string]any{
				"type":        toolType,
				"source":      "my-instance",
				"description": "Tool to test auth required invocation.",
				"authRequired": []string{
					"my-google-auth",
				},
				"collection":    "test_collection",
				"filterPayload": `{ "_id": 3, "id": 3 }`,
				"filterParams":  []any{},
				"database":      MongoDbDatabase,
				"limit":         10,
			},
			"my-fail-tool": map[string]any{
				"type":          toolType,
				"source":        "my-instance",
				"description":   "Tool to test statement with incorrect syntax.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "id" ; 1 }"}`,
				"filterParams":  []any{},
				"database":      MongoDbDatabase,
				"limit":         10,
			},
			"my-delete-one-tool": map[string]any{
				"type":          "mongodb-delete-one",
				"source":        "my-instance",
				"description":   "Tool to test deleting an entry.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "id" : 100 }"}`,
				"filterParams":  []any{},
				"database":      MongoDbDatabase,
			},
			"my-delete-many-tool": map[string]any{
				"type":          "mongodb-delete-many",
				"source":        "my-instance",
				"description":   "Tool to test deleting multiple entries.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"filterPayload": `{ "id" : 101 }"}`,
				"filterParams":  []any{},
				"database":      MongoDbDatabase,
			},
			"my-insert-one-tool": map[string]any{
				"type":         "mongodb-insert-one",
				"source":       "my-instance",
				"description":  "Tool to test inserting an entry.",
				"authRequired": []string{},
				"collection":   "test_collection",
				"canonical":    true,
				"database":     MongoDbDatabase,
			},
			"my-insert-many-tool": map[string]any{
				"type":         "mongodb-insert-many",
				"source":       "my-instance",
				"description":  "Tool to test inserting multiple entries.",
				"authRequired": []string{},
				"collection":   "test_collection",
				"canonical":    true,
				"database":     MongoDbDatabase,
			},
			"my-update-one-tool": map[string]any{
				"type":          "mongodb-update-one",
				"source":        "my-instance",
				"description":   "Tool to test updating an entry.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"canonical":     true,
				"filterPayload": `{ "id" : {{ .id }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "id",
					},
				},
				"updatePayload": `{ "$set" : { "name": {{json .name}} } }`,
				"updateParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"database": MongoDbDatabase,
			},
			"my-update-many-tool": map[string]any{
				"type":          "mongodb-update-many",
				"source":        "my-instance",
				"description":   "Tool to test updating multiple entries.",
				"authRequired":  []string{},
				"collection":    "test_collection",
				"canonical":     true,
				"filterPayload": `{ "id" : {{ .id }} }`,
				"filterParams": []map[string]any{
					{
						"name":        "id",
						"type":        "integer",
						"description": "id",
					},
				},
				"updatePayload": `{ "$set" : { "name": {{json .name}} } }`,
				"updateParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"database": MongoDbDatabase,
			},
			"my-aggregate-tool": map[string]any{
				"type":            "mongodb-aggregate",
				"source":          "my-instance",
				"description":     "Tool to test an aggregation.",
				"authRequired":    []string{},
				"collection":      "test_collection",
				"canonical":       true,
				"pipelinePayload": `[{ "$match" : { "name": {{json .name}} } }, { "$project" : { "id" : 1, "_id" : 0 }}]`,
				"pipelineParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"database": MongoDbDatabase,
			},
			"my-read-only-aggregate-tool": map[string]any{
				"type":            "mongodb-aggregate",
				"source":          "my-instance",
				"description":     "Tool to test an aggregation.",
				"authRequired":    []string{},
				"collection":      "test_collection",
				"canonical":       true,
				"readOnly":        true,
				"pipelinePayload": `[{ "$match" : { "name": {{json .name}} } }, { "$out" : "target_collection" }]`,
				"pipelineParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"database": MongoDbDatabase,
			},
			"my-read-write-aggregate-tool": map[string]any{
				"type":            "mongodb-aggregate",
				"source":          "my-instance",
				"description":     "Tool to test an aggregation.",
				"authRequired":    []string{},
				"collection":      "test_collection",
				"canonical":       true,
				"readOnly":        false,
				"pipelinePayload": `[{ "$match" : { "name": {{json .name}} } }, { "$out" : "target_collection" }]`,
				"pipelineParams": []map[string]any{
					{
						"name":        "name",
						"type":        "string",
						"description": "user name",
					},
				},
				"database": MongoDbDatabase,
			},
		},
	}

	return toolsFile

}

// allowedCollectionsToolsConfig builds a config whose source is scoped to a single collection.
func allowedCollectionsToolsConfig(sourceConfig map[string]any, collection string) map[string]any {
	tool := map[string]any{
		"type":          "mongodb-find",
		"source":        "my-instance",
		"description":   "Tool to test collection scoping.",
		"filterPayload": `{ "_id" : {{ .id }} }`,
		"filterParams": []map[string]any{
			{"name": "id", "type": "integer", "description": "user id"},
		},
		"projectPayload": `{ "_id": 1, "id": 1, "name" : 1 }`,
		"database":       MongoDbDatabase,
		"limit":          10,
	}
	if collection != "" {
		tool["collection"] = collection
	}
	return map[string]any{
		"sources": map[string]any{"my-instance": sourceConfig},
		"tools": map[string]any{
			"my-scoped-tool": tool,
			"my-list-collections-tool": map[string]any{
				"type":        "mongodb-list-collections",
				"source":      "my-instance",
				"description": "Tool to test scoped collection discovery.",
				"database":    MongoDbDatabase,
			},
		},
	}
}

func TestMongoDBAllowedCollections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	uri, cleanupContainer := setupMongoDBContainer(ctx, t)
	defer cleanupContainer()

	database, err := initMongoDbDatabase(ctx, uri, MongoDbDatabase)
	if err != nil {
		t.Fatalf("unable to create MongoDB connection: %s", err)
	}
	teardownDB := setupMongoDB(t, ctx, database)
	defer teardownDB(t)

	// A second collection that the source must keep out of reach.
	if _, err := database.Collection("secret_collection").InsertOne(ctx, map[string]any{"_id": 1, "id": 1, "name": "Secret"}); err != nil {
		t.Fatalf("unable to insert test data: %s", err)
	}
	defer func() {
		if err := database.Collection("secret_collection").Drop(ctx); err != nil {
			t.Errorf("teardown failed: %s", err)
		}
	}()

	sourceConfig := getMongoDBVars(uri)
	sourceConfig["allowedCollections"] = []string{MongoDbDatabase + ".test_collection"}

	t.Run("fixed collection outside the allow-list fails at startup", func(t *testing.T) {
		cmd, cleanup, err := tests.StartCmd(ctx, allowedCollectionsToolsConfig(sourceConfig, "secret_collection"), "--enable-api", "--port", "5002")
		if err != nil {
			t.Fatalf("command initialization returned an error: %s", err)
		}
		defer cleanup()

		waitCtx, waitCancel := context.WithTimeout(ctx, 15*time.Second)
		defer waitCancel()
		if _, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`is not in the allowedCollections`), cmd.Out); err != nil {
			t.Fatalf("expected the server to reject a collection outside the allow-list: %s", err)
		}
	})

	cmd, cleanup, err := tests.StartCmd(ctx, allowedCollectionsToolsConfig(sourceConfig, ""), "--enable-api", "--port", "5001")
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	invokeTcs := []struct {
		name string
		body string
		want string
	}{
		{
			name: "allowed collection is accepted",
			body: `{ "id": 3, "collection": "test_collection" }`,
			want: `[{"_id":3,"id":3,"name":"Sid"}]`,
		},
		{
			name: "collection outside the allow-list is rejected",
			body: `{ "id": 1, "collection": "secret_collection" }`,
			want: `secret_collection is not an allowed value`,
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post("http://127.0.0.1:5001/api/tool/my-scoped-tool/invoke", "application/json", bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatalf("unable to send request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code is not 200, got %d: %s", resp.StatusCode, string(body))
			}
			var body map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("error parsing response body: %s", err)
			}
			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body: %v", body)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("unexpected value: got %q, want it to contain %q", got, tc.want)
			}
		})
	}

	t.Run("discovery returns only the allowed collections", func(t *testing.T) {
		got := invokeToolResult(t, "http://127.0.0.1:5001/api/tool/my-list-collections-tool/invoke", `{}`)
		if got != `["test_collection"]` {
			t.Fatalf("expected only the allowed collection, got %q", got)
		}
	})

	t.Run("mcp schema advertises the allowed collections as an enum", func(t *testing.T) {
		req := `{"jsonrpc":"2.0","id":"list","method":"tools/list"}`
		resp, err := http.Post("http://127.0.0.1:5001/mcp", "application/json", bytes.NewBufferString(req))
		if err != nil {
			t.Fatalf("unable to send request: %s", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("unable to read response body: %s", err)
		}
		if !strings.Contains(string(body), `"enum":["test_collection"]`) {
			t.Fatalf("expected the collection enum in the tools/list schema, got: %s", body)
		}
	})
}
