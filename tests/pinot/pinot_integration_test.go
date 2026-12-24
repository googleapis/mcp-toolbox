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

package pinot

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

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// pinotImage runs Pinot's batch QuickStart, which starts a controller, broker
// and server in one container and loads sample tables, including
// baseballStats.
const pinotImage = "apachepinot/pinot:1.4.0"

// baseballStatsRows is the row count of the QuickStart's baseballStats table.
const baseballStatsRows = 97889

var (
	PinotSourceType    = "pinot"
	PinotBrokerURL     = os.Getenv("PINOT_BROKER_URL")
	PinotControllerURL = os.Getenv("PINOT_CONTROLLER_URL")
)

// setupPinotInstance points the suite at a Pinot cluster. It defaults to an
// ephemeral QuickStart container; PINOT_BROKER_URL and PINOT_CONTROLLER_URL
// take precedence, to run the suite against an existing QuickStart cluster.
func setupPinotInstance(ctx context.Context, t *testing.T) {
	t.Helper()
	if PinotBrokerURL == "" || PinotControllerURL == "" {
		req := testcontainers.ContainerRequest{
			Image:        pinotImage,
			Cmd:          []string{"QuickStart", "-type", "batch"},
			ExposedPorts: []string{"8000/tcp", "9000/tcp"},
			Env:          map[string]string{"JAVA_OPTS": "-Xms1G -Xmx2G"},
			WaitingFor: wait.ForHTTP("/health").WithPort("8000/tcp").
				WithStartupTimeout(5 * time.Minute),
		}
		container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: req,
			Started:          true,
		})
		testcontainers.CleanupContainer(t, container)
		if err != nil {
			t.Fatalf("failed to start Pinot container: %s", err)
		}
		host, err := container.Host(ctx)
		if err != nil {
			t.Fatalf("failed to get container host: %s", err)
		}
		broker, err := container.MappedPort(ctx, "8000/tcp")
		if err != nil {
			t.Fatalf("failed to get the broker's mapped port: %s", err)
		}
		controller, err := container.MappedPort(ctx, "9000/tcp")
		if err != nil {
			t.Fatalf("failed to get the controller's mapped port: %s", err)
		}
		origBroker, origController := PinotBrokerURL, PinotControllerURL
		t.Cleanup(func() { PinotBrokerURL, PinotControllerURL = origBroker, origController })
		PinotBrokerURL = fmt.Sprintf("http://%s:%s", host, broker.Port())
		PinotControllerURL = fmt.Sprintf("http://%s:%s", host, controller.Port())
	}
	waitForBaseballStats(ctx, t)
}

// waitForBaseballStats waits until the QuickStart has loaded all of
// baseballStats: the broker answers its health check before the sample data
// is ingested.
func waitForBaseballStats(ctx context.Context, t *testing.T) {
	t.Helper()
	body := []byte(`{"sql": "SELECT COUNT(*) FROM baseballStats"}`)
	var last string
	for {
		// The request carries ctx, so a stalled call can't outlive the
		// test's timeout.
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, PinotBrokerURL+"/query/sql", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("failed to build the readiness request: %s", err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = string(raw)
			if strings.Contains(last, fmt.Sprintf("[[%d]]", baseballStatsRows)) {
				return
			}
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			t.Fatalf("baseballStats was not loaded in time; last response: %s", last)
		case <-time.After(2 * time.Second):
		}
	}
}

func getPinotToolsConfig() map[string]any {
	source := map[string]any{
		"type":          PinotSourceType,
		"brokerUrl":     PinotBrokerURL,
		"controllerUrl": PinotControllerURL,
		"queryTimeout":  "30s",
	}
	readOnlySource := map[string]any{
		"type":      PinotSourceType,
		"brokerUrl": PinotBrokerURL,
		"readOnly":  true,
	}
	return map[string]any{
		"sources": map[string]any{
			"my-instance":          source,
			"my-readonly-instance": readOnlySource,
		},
		"tools": map[string]any{
			"my-exec-sql-tool": map[string]any{
				"type":        "pinot-execute-sql",
				"source":      "my-instance",
				"description": "Tool to execute SQL.",
			},
			"my-readonly-exec-sql-tool": map[string]any{
				"type":        "pinot-execute-sql",
				"source":      "my-readonly-instance",
				"description": "Tool to execute read-only SQL.",
			},
			"my-list-tables-tool": map[string]any{
				"type":        "pinot-list-tables",
				"source":      "my-instance",
				"description": "Tool to list tables.",
			},
		},
	}
}

// TestPinotToolEndpoints runs the Pinot tools through the native API and the
// MCP endpoint against a QuickStart cluster.
func TestPinotToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	setupPinotInstance(ctx, t)

	cmd, cleanup, err := tests.StartCmd(ctx, getPinotToolsConfig(), "--enable-api")
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, waitCancel := context.WithTimeout(ctx, 30*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	runToolGetTests(t)
	runToolInvokeTests(t)
	runMCPTests(t)
}

func runToolGetTests(t *testing.T) {
	tcs := []struct {
		name string
		want map[string]any
	}{
		{
			name: "my-exec-sql-tool",
			want: map[string]any{
				"description": "Tool to execute SQL.",
				"parameters": []any{
					map[string]any{
						"name":         "sql",
						"type":         "string",
						"required":     true,
						"description":  "The SQL statement to execute.",
						"authServices": []any{},
					},
				},
				"authRequired": []any{},
			},
		},
		{
			name: "my-list-tables-tool",
			want: map[string]any{
				"description": "Tool to list tables.",
				"parameters": []any{
					map[string]any{
						"name":         "table_names",
						"type":         "string",
						"required":     false,
						"default":      "",
						"description":  "Optional: A comma-separated list of table names. If empty, all tables in the database are listed.",
						"authServices": []any{},
					},
					map[string]any{
						"name":         "output_format",
						"type":         "string",
						"required":     false,
						"default":      "detailed",
						"description":  "Optional: Use 'simple' for table names only or 'detailed' for each table's columns and primary key.",
						"authServices": []any{},
					},
				},
				"authRequired": []any{},
			},
		},
	}
	for _, tc := range tcs {
		t.Run("get "+tc.name, func(t *testing.T) {
			resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/", tc.name))
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("response status code is not 200")
			}
			var body map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("error parsing response body: %s", err)
			}
			got, ok := body["tools"].(map[string]any)[tc.name].(map[string]any)
			if !ok {
				t.Fatalf("unable to find %s in response body: %v", tc.name, body)
			}
			// Allowed values are not part of the comparison; they vary by
			// how the manifest renders them.
			for _, p := range got["parameters"].([]any) {
				delete(p.(map[string]any), "allowedValues")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// pinotInvokeTestCase is one tool invocation, run through the native API.
type pinotInvokeTestCase struct {
	name     string
	toolName string
	args     map[string]any
	want     string
	wantErr  string
	validate func(t *testing.T, result string)
}

func getPinotInvokeTestCases() []pinotInvokeTestCase {
	return []pinotInvokeTestCase{
		{
			name:     "count rows",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "SELECT COUNT(*) AS cnt FROM baseballStats"},
			want:     fmt.Sprintf(`[{"cnt":%d}]`, baseballStatsRows),
		},
		{
			name:     "group by on the multi-stage engine",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "SELECT teamID, COUNT(*) AS n FROM baseballStats GROUP BY teamID ORDER BY n DESC LIMIT 1"},
			want:     `[{"n":4720,"teamID":"CHN"}]`,
		},
		{
			name:     "unknown column",
			toolName: "my-exec-sql-tool",
			args:     map[string]any{"sql": "SELECT no_such_column FROM baseballStats"},
			wantErr:  "no_such_column",
		},
		{
			name:     "query on a read-only source",
			toolName: "my-readonly-exec-sql-tool",
			args:     map[string]any{"sql": "SET timeoutMs = 10000; SELECT COUNT(*) AS cnt FROM baseballStats"},
			want:     fmt.Sprintf(`[{"cnt":%d}]`, baseballStatsRows),
		},
		{
			name:     "ingestion rejected on a read-only source",
			toolName: "my-readonly-exec-sql-tool",
			args:     map[string]any{"sql": "INSERT INTO baseballStats FROM FILE 'file:///tmp/does-not-exist'"},
			wantErr:  "read-only",
		},
		{
			name:     "list table names",
			toolName: "my-list-tables-tool",
			args:     map[string]any{"output_format": "simple"},
			validate: func(t *testing.T, result string) {
				if !strings.Contains(result, `{"database":"default","name":"baseballStats"}`) {
					t.Fatalf("baseballStats not listed: %s", result)
				}
			},
		},
		{
			name:     "describe a table",
			toolName: "my-list-tables-tool",
			args:     map[string]any{"table_names": "baseballStats"},
			validate: func(t *testing.T, result string) {
				var tables []map[string]any
				if err := json.Unmarshal([]byte(result), &tables); err != nil {
					t.Fatalf("unable to parse result: %s", err)
				}
				if len(tables) != 1 || tables[0]["name"] != "baseballStats" {
					t.Fatalf("want only baseballStats, got %s", result)
				}
				want := map[string]any{"name": "playerName", "dataType": "STRING", "fieldType": "DIMENSION", "singleValue": true}
				for _, c := range tables[0]["columns"].([]any) {
					if reflect.DeepEqual(c, want) {
						return
					}
				}
				t.Fatalf("playerName column not found: %s", result)
			},
		},
		{
			name:     "describe a missing table",
			toolName: "my-list-tables-tool",
			args:     map[string]any{"table_names": "no_such_table"},
			wantErr:  "does not exist",
		},
	}
}

func runToolInvokeTests(t *testing.T) {
	for _, tc := range getPinotInvokeTestCases() {
		t.Run("invoke "+tc.name, func(t *testing.T) {
			reqBytes, err := json.Marshal(tc.args)
			if err != nil {
				t.Fatalf("error marshaling request body: %s", err)
			}
			api := fmt.Sprintf("http://127.0.0.1:5000/api/tool/%s/invoke", tc.toolName)
			resp, err := http.Post(api, "application/json", bytes.NewBuffer(reqBytes))
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("response status code: got %d, want %d: %s", resp.StatusCode, http.StatusOK, raw)
			}
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("error parsing response body: %s", err)
			}
			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body: %s", raw)
			}
			switch {
			case tc.wantErr != "":
				if !strings.Contains(got, tc.wantErr) {
					t.Fatalf("expected %q in result: %s", tc.wantErr, got)
				}
			case tc.validate != nil:
				tc.validate(t, got)
			case got != tc.want:
				t.Fatalf("unexpected result: got %q, want %q", got, tc.want)
			}
		})
	}
}

func runMCPTests(t *testing.T) {
	t.Run("mcp call my-exec-sql-tool", func(t *testing.T) {
		tests.RunMCPCustomToolCallMethod(t, "my-exec-sql-tool",
			map[string]any{"sql": "SELECT COUNT(*) AS cnt FROM baseballStats"},
			fmt.Sprintf(`{"cnt":%d}`, baseballStatsRows))
	})
	t.Run("mcp call my-readonly-exec-sql-tool with ingestion", func(t *testing.T) {
		statusCode, mcpResp, err := tests.InvokeMCPTool(t, "my-readonly-exec-sql-tool",
			map[string]any{"sql": "INSERT INTO baseballStats FROM FILE 'file:///tmp/does-not-exist'"}, nil)
		if err != nil {
			t.Fatalf("native error executing the tool: %s", err)
		}
		if statusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", statusCode)
		}
		tests.AssertMCPError(t, mcpResp, "read-only")
	})
}
