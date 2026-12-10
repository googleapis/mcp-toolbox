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

package serverlessspark

import (
	"context"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/tests"
)

func TestServerlessSparkMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	setupServerlessSparkServer(t, ctx)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, getServerlessSparkMCPExpectedTools())
	})
}

func TestServerlessSparkMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	setupServerlessSparkServer(t, ctx)
	runServerlessSparkToolTests(t, ctx, withMCP())
}

// getServerlessSparkMCPExpectedTools returns the tools/list manifest for the
// tools configured by setupServerlessSparkServer. The tools are configured
// without a description, so none is listed.
func getServerlessSparkMCPExpectedTools() []tests.MCPToolManifest {
	var manifests []tests.MCPToolManifest
	for _, tool := range []struct {
		names       []string
		inputSchema func() map[string]any
	}{
		{names: []string{"list-batches", "list-batches-with-auth"}, inputSchema: listBatchesInputSchema},
		{names: []string{"list-sessions", "list-sessions-with-auth"}, inputSchema: listSessionsInputSchema},
		{names: []string{"get-batch", "get-batch-with-auth"}, inputSchema: getBatchInputSchema},
		{names: []string{"get-session", "get-session-with-auth"}, inputSchema: getSessionInputSchema},
		{names: []string{"get-session-template", "get-session-template-with-auth"}, inputSchema: getSessionTemplateInputSchema},
		{names: []string{"cancel-batch", "cancel-batch-with-auth"}, inputSchema: cancelBatchInputSchema},
		{names: []string{"create-pyspark-batch", "create-pyspark-batch-2-3", "create-pyspark-batch-with-auth"}, inputSchema: createPySparkBatchInputSchema},
		{names: []string{"create-spark-batch", "create-spark-batch-2-3", "create-spark-batch-with-auth"}, inputSchema: createSparkBatchInputSchema},
	} {
		for _, name := range tool.names {
			manifests = append(manifests, tests.MCPToolManifest{Name: name, InputSchema: tool.inputSchema()})
		}
	}
	return manifests
}

func listBatchesInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"filter": map[string]any{
				"description": "Filter expression to limit the batches. Filters are case sensitive, and may contain multiple clauses combined with logical operators (AND/OR, case sensitive). Supported fields are batch_id, batch_uuid, state, create_time, and labels. e.g. state = RUNNING AND create_time < \"2023-01-01T00:00:00Z\" filters for batches in state RUNNING that were created before 2023-01-01. state = RUNNING AND labels.environment=production filters for batches in state in a RUNNING state that have a production environment label. Valid states are STATE_UNSPECIFIED, PENDING, RUNNING, CANCELLING, CANCELLED, SUCCEEDED, FAILED. Valid operators are < > <= >= = !=, and : as \"has\" for labels, meaning any non-empty value)",
				"type":        "string",
			},
			"pageSize": map[string]any{
				"default":     float64(20),
				"description": "The maximum number of batches to return in a single page (default 20)",
				"type":        "integer",
			},
			"pageToken": map[string]any{
				"description": "A page token, received from a previous `ListBatches` call",
				"type":        "string",
			},
		},
		"required": []any{},
		"type":     "object",
	}
}

func listSessionsInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"filter": map[string]any{
				"description": "A filter for the sessions to return in the response. A filter is a logical expression constraining the values of various fields in each session resource. Filters are case sensitive, and may contain multiple clauses combined with logical operators (AND, OR). Supported fields are session_id, session_uuid, state, create_time, and labels. Example: state = ACTIVE and create_time < \"2023-01-01T00:00:00Z\" is a filter for sessions in an ACTIVE state that were created before 2023-01-01. state = ACTIVE and labels.environment=production is a filter for sessions in an ACTIVE state that have a production environment label.",
				"type":        "string",
			},
			"pageSize": map[string]any{
				"default":     float64(20),
				"description": "The maximum number of sessions to return in a single page (default 20)",
				"type":        "integer",
			},
			"pageToken": map[string]any{
				"description": "A page token, received from a previous `ListSessions` call",
				"type":        "string",
			},
		},
		"required": []any{},
		"type":     "object",
	}
}

func getBatchInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"name": map[string]any{
				"description": "The short name of the batch, e.g. for \"projects/my-project/locations/us-central1/batches/my-batch\", pass \"my-batch\" (the project and location are inherited from the source)",
				"type":        "string",
			},
		},
		"required": []any{"name"},
		"type":     "object",
	}
}

func getSessionInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"name": map[string]any{
				"description": "The short name of the session, e.g. for \"projects/my-project/locations/us-central1/sessions/my-session\", pass \"my-session\" (the project and location are inherited from the source)",
				"type":        "string",
			},
		},
		"required": []any{"name"},
		"type":     "object",
	}
}

func getSessionTemplateInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"name": map[string]any{
				"description": "The short name of the session template, e.g. for \"projects/my-project/locations/us-central1/sessionTemplates/my-template\", pass \"my-template\" (the project and location are inherited from the source)",
				"type":        "string",
			},
		},
		"required": []any{"name"},
		"type":     "object",
	}
}

func cancelBatchInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"operation": map[string]any{
				"description": "The name of the operation to cancel, e.g. for \"projects/my-project/locations/us-central1/operations/my-operation\", pass \"my-operation\"",
				"type":        "string",
			},
		},
		"required": []any{"operation"},
		"type":     "object",
	}
}

func createPySparkBatchInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"args": map[string]any{
				"description": "Optional. A list of arguments passed to the main file.",
				"items": map[string]any{
					"description": "An argument.",
					"type":        "string",
				},
				"type": "array",
			},
			"mainFile": map[string]any{
				"description": "The path to the main Python file, as a gs://... URI.",
				"type":        "string",
			},
			"version": map[string]any{
				"description": "Optional. The Serverless runtime version to execute with.",
				"type":        "string",
			},
		},
		"required": []any{"mainFile"},
		"type":     "object",
	}
}

func createSparkBatchInputSchema() map[string]any {
	return map[string]any{
		"properties": map[string]any{
			"args": map[string]any{
				"description": "Optional. A list of arguments passed to the driver.",
				"items": map[string]any{
					"description": "An argument.",
					"type":        "string",
				},
				"type": "array",
			},
			"jarFiles": map[string]any{
				"description": "Optional. A list of gs:// URIs of jar files to add to the CLASSPATHs of the Spark driver and tasks.",
				"items": map[string]any{
					"description": "A jar file URI.",
					"type":        "string",
				},
				"type": "array",
			},
			"mainClass": map[string]any{
				"description": "Optional. The name of the driver's main class. Exactly one of mainJarFile or mainClass must be specified.",
				"type":        "string",
			},
			"mainJarFile": map[string]any{
				"description": "Optional. The gs:// URI of the jar file that contains the main class. Exactly one of mainJarFile or mainClass must be specified.",
				"type":        "string",
			},
			"version": map[string]any{
				"description": "Optional. The Serverless runtime version to execute with.",
				"type":        "string",
			},
		},
		"required": []any{},
		"type":     "object",
	}
}
