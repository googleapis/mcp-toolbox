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

package mongodb

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestMongoDBMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	uri, cleanupContainer := setupMongoDBContainer(ctx, t)
	t.Cleanup(cleanupContainer)

	sourceConfig := getMongoDBVars(uri)

	database, err := initMongoDbDatabase(ctx, uri, MongoDbDatabase)
	if err != nil {
		t.Fatalf("unable to create MongoDB connection: %s", err)
	}

	teardownDB := setupMongoDB(t, ctx, database)
	t.Cleanup(func() { teardownDB(t) })

	toolsFile := getMongoDBToolsConfig(sourceConfig, MongoDbToolType)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Expected Manifest (my-secure-tool is excluded from tools/list in this protocol version)
	expectedTools := tests.GetBaseMCPExpectedTools()
	for i := range expectedTools {
		switch expectedTools[i].Name {
		case "my-array-tool":
			expectedTools[i].Description = "Tool to test invocation with array."
			expectedTools[i].InputSchema = map[string]any{
				"type": "object",
				"properties": map[string]any{
					"nameArray": map[string]any{"description": "user names", "items": map[string]any{"description": "string item", "type": "string"}, "type": "array"},
				},
				"required": []any{"nameArray"},
			}
		case "my-tool", "my-tool-by-id":
			props := expectedTools[i].InputSchema["properties"].(map[string]any)
			props["id"].(map[string]any)["description"] = "user id"
		}
	}
	expectedTools = append(expectedTools,
		tests.MCPToolManifest{
			Name:        "my-aggregate-tool",
			Description: "Tool to test an aggregation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"description": "user name", "type": "string"},
				},
				"required": []any{"name"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-delete-many-tool",
			Description: "Tool to test deleting multiple entries.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}},
		},
		tests.MCPToolManifest{
			Name:        "my-delete-one-tool",
			Description: "Tool to test deleting an entry.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}},
		},
		tests.MCPToolManifest{
			Name:        "my-insert-many-tool",
			Description: "Tool to test inserting multiple entries.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"data": map[string]any{"description": "the JSON payload to insert, should be a JSON array of documents", "type": "string"},
				},
				"required": []any{"data"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-insert-one-tool",
			Description: "Tool to test inserting an entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"data": map[string]any{"description": "the JSON payload to insert, should be a JSON object", "type": "string"},
				},
				"required": []any{"data"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-read-only-aggregate-tool",
			Description: "Tool to test an aggregation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"description": "user name", "type": "string"},
				},
				"required": []any{"name"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-read-write-aggregate-tool",
			Description: "Tool to test an aggregation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"description": "user name", "type": "string"},
				},
				"required": []any{"name"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-runtime-collection-tool",
			Description: "Tool to test runtime collection selection.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"description": "The name of the collection to operate on.", "type": "string"},
					"id":         map[string]any{"description": "user id", "type": "integer"},
				},
				"required": []any{"id", "collection"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-update-many-tool",
			Description: "Tool to test updating multiple entries.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":   map[string]any{"description": "id", "type": "integer"},
					"name": map[string]any{"description": "user name", "type": "string"},
				},
				"required": []any{"id", "name"},
			},
		},
		tests.MCPToolManifest{
			Name:        "my-update-one-tool",
			Description: "Tool to test updating an entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":   map[string]any{"description": "id", "type": "integer"},
					"name": map[string]any{"description": "user name", "type": "string"},
				},
				"required": []any{"id", "name"},
			},
		},
	)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestMongoDBMCPCallTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	uri, cleanupContainer := setupMongoDBContainer(ctx, t)
	t.Cleanup(cleanupContainer)

	sourceConfig := getMongoDBVars(uri)

	database, err := initMongoDbDatabase(ctx, uri, MongoDbDatabase)
	if err != nil {
		t.Fatalf("unable to create MongoDB connection: %s", err)
	}

	teardownDB := setupMongoDB(t, ctx, database)
	t.Cleanup(func() { teardownDB(t) })

	toolsFile := getMongoDBToolsConfig(sourceConfig, MongoDbToolType)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	select1Want := `[{"_id":3,"id":3,"name":"Sid"}]`
	myToolId3NameAliceWant := `[{"_id":5,"id":3,"name":"Alice"}]`
	myToolById4Want := `[]`
	mcpMyFailToolWant := `invalid JSON input: missing colon after key `
	mcpMyToolId3NameAliceWant := `{"jsonrpc":"2.0","id":"my-tool","result":{"content":[{"type":"text","text":"{\"_id\":5,\"id\":3,\"name\":\"Alice\"}"}]}}`
	mcpAuthRequiredWant := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"_id\":3,\"id\":3,\"name\":\"Sid\"}"}]}}`

	tests.RunToolInvokeTest(t, select1Want,
		tests.WithMCP(),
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
	runToolDeleteInvokeTest(t, delete1Want, deleteManyWant, withMCPExec())

	insert1Want := `"68666e1035bb36bf1b4d47fb"`
	insertManyWant := `["68667a6436ec7d0363668db7","68667a6436ec7d0363668db8","68667a6436ec7d0363668db9"]`
	runToolInsertInvokeTest(t, insert1Want, insertManyWant, withMCPExec())

	update1Want := "1"
	updateManyWant := "[2,0,2]"
	runToolUpdateInvokeTest(t, update1Want, updateManyWant, withMCPExec())

	aggregate1Want := `[{"id":2}]`
	aggregateManyWant := `[{"id":500},{"id":501}]`
	runToolAggregateInvokeTest(t, aggregate1Want, aggregateManyWant, withMCPExec())

	runToolRuntimeCollectionInvokeTest(t, select1Want, withMCPExec())
}
