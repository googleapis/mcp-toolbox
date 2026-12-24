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

package alloydbainl

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/alloydbconn"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/jackc/pgx/v5"
)

func TestAlloyDBAINLListTools(t *testing.T) {
	sourceConfig := getAlloyDBAINLVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	toolsFile := getAINLToolsConfig(sourceConfig)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	// Verify list of tools
	expectedTools := []tests.MCPToolManifest{
		{
			Name:        "my-simple-tool",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question": map[string]any{
						"description": "The natural language question to ask.",
						"type":        "string",
					},
				},
				"required": []any{"question"},
			},
		},
		{
			Name:        "my-auth-tool",
			Description: "Tool to test authenticated parameters.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question": map[string]any{
						"description": "The natural language question to ask.",
						"type":        "string",
					},
					"email": map[string]any{
						"description": "user email",
						"type":        "string",
					},
				},
				"required": []any{"question", "email"},
			},
		},
		{
			Name:        "my-auth-required-tool",
			Description: "Tool to test auth required invocation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question": map[string]any{
						"description": "The natural language question to ask.",
						"type":        "string",
					},
				},
				"required": []any{"question"},
			},
		},
	}

	tests.RunMCPToolsListMethod(t, expectedTools)
}

func TestAlloyDBAINLCallTool(t *testing.T) {
	sourceConfig := getAlloyDBAINLVars(t)
	requireNLConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	toolsFile := getAINLToolsConfig(sourceConfig)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	defer cleanup()

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	idToken, err := tests.GetGoogleIdToken(t)
	if err != nil {
		t.Fatalf("error getting Google ID token: %s", err)
	}

	invokeTcs := []struct {
		name           string
		toolName       string
		args           map[string]any
		requestHeader  map[string]string
		want           string
		wantRe         string
		isErr          bool
		wantStatusCode int
	}{
		{
			name:     "invoke my-simple-tool",
			toolName: "my-simple-tool",
			args:     map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			// The model picks the column alias, so match any single column set to 1.
			wantRe: `^\{"execute_nl_query":\{"[^"]+":1\}\}$`,
			isErr:  false,
		},
		{
			name:          "Invoke my-auth-tool with auth token",
			toolName:      "my-auth-tool",
			args:          map[string]any{"question": "can you show me the name of this user?"},
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			want:          "{\"execute_nl_query\":{\"name\":\"Alice\"}}",
			isErr:         false,
		},
		{
			name:          "Invoke my-auth-tool with invalid auth token",
			toolName:      "my-auth-tool",
			args:          map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			requestHeader: map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			isErr:         true,
		},
		{
			name:     "Invoke my-auth-tool without auth token",
			toolName: "my-auth-tool",
			args:     map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			isErr:    true,
		},
		{
			name:          "Invoke my-auth-required-tool with auth token",
			toolName:      "my-auth-required-tool",
			args:          map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			requestHeader: map[string]string{"my-google-auth_token": idToken},
			isErr:         false,
			wantRe:        `^\{"execute_nl_query":\{"[^"]+":1\}\}$`,
		},
		{
			name:           "Invoke my-auth-required-tool with invalid auth token",
			toolName:       "my-auth-required-tool",
			args:           map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			requestHeader:  map[string]string{"my-google-auth_token": "INVALID_TOKEN"},
			isErr:          true,
			wantStatusCode: 401,
		},
		{
			name:           "Invoke my-auth-required-tool without auth token",
			toolName:       "my-auth-required-tool",
			args:           map[string]any{"question": "SELECT the integer 1 and explicitly alias the output column as 'number_one'"},
			isErr:          true,
			wantStatusCode: 401,
		},
		{
			name:     "Invoke invalid tool",
			toolName: "foo",
			args:     map[string]any{},
			isErr:    true,
		},
		{
			name:     "Invoke my-auth-tool without parameters",
			toolName: "my-auth-tool",
			args:     map[string]any{},
			isErr:    true,
		},
	}

	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.toolName, tc.args, tc.requestHeader)
			if err != nil {
				t.Fatalf("native error executing %s: %s", tc.toolName, err)
			}

			expectedStatus := tc.wantStatusCode
			if expectedStatus == 0 {
				expectedStatus = http.StatusOK
			}
			if statusCode != expectedStatus {
				t.Fatalf("expected status %d, got %d", expectedStatus, statusCode)
			}

			if tc.isErr {
				if mcpResp.Error == nil && !mcpResp.Result.IsError {
					t.Fatalf("expected error result or JSON-RPC error, got success")
				}
			} else {
				if mcpResp.Error != nil {
					t.Fatalf("expected success, got JSON-RPC error: %v", mcpResp.Error)
				}
				if mcpResp.Result.IsError {
					t.Fatalf("expected success result, got tool error: %v", mcpResp.Result)
				}
				if len(mcpResp.Result.Content) == 0 {
					t.Fatalf("expected at least one content item, got none")
				}
				got := mcpResp.Result.Content[0].Text
				if tc.wantRe != "" {
					if !regexp.MustCompile(tc.wantRe).MatchString(got) {
						t.Fatalf("unexpected value: got %q, want match for %q", got, tc.wantRe)
					}
				} else if got != tc.want {
					t.Fatalf("unexpected value: got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

var (
	AlloyDBAINLSourceType = "alloydb-postgres"
	AlloyDBAINLToolType   = "alloydb-ai-nl"
	AlloyDBAINLProject    = os.Getenv("ALLOYDB_AI_NL_PROJECT")
	AlloyDBAINLRegion     = os.Getenv("ALLOYDB_AI_NL_REGION")
	AlloyDBAINLCluster    = os.Getenv("ALLOYDB_AI_NL_CLUSTER")
	AlloyDBAINLInstance   = os.Getenv("ALLOYDB_AI_NL_INSTANCE")
	AlloyDBAINLDatabase   = os.Getenv("ALLOYDB_AI_NL_DATABASE")
	AlloyDBAINLUser       = os.Getenv("ALLOYDB_AI_NL_USER")
	AlloyDBAINLPass       = os.Getenv("ALLOYDB_AI_NL_PASS")
)

const (
	// AlloyDBAINLConfig is the AlloyDB AI natural language configuration used by
	// these read-only tests. It is provisioned out of band on the shared test
	// instance alongside its parameterized secure view, Vertex AI schema context,
	// and seeded rows; requireNLConfig verifies it exists so a missing config
	// fails fast with an actionable error instead of opaque tool failures.
	AlloyDBAINLConfig = "my_nl_config"

	nlPreflightTimeout      = time.Minute
	nlPreflightCloseTimeout = 10 * time.Second
)

type nlRowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type nlConfigChecker struct {
	once sync.Once
	err  error
}

func (c *nlConfigChecker) check(fn func() error) error {
	c.once.Do(func() {
		c.err = fn()
	})
	return c.err
}

var defaultNLConfigChecker nlConfigChecker

func buildNLPreflightConnConfig(database, user, password string, dialFn func(context.Context, string, string) (net.Conn, error)) (*pgx.ConnConfig, error) {
	config, err := pgx.ParseConfig("sslmode=disable")
	if err != nil {
		return nil, fmt.Errorf("unable to parse connection config: %w", err)
	}
	config.Database = database
	config.User = user
	config.Password = password
	config.DialFunc = dialFn
	return config, nil
}

func verifyNLConfig(ctx context.Context, q nlRowQuerier, configID, instanceURI string) error {
	var extExists bool
	if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'alloydb_ai_nl')").Scan(&extExists); err != nil {
		return fmt.Errorf("unable to check alloydb_ai_nl extension on %s: %w", instanceURI, err)
	}
	if !extExists {
		return fmt.Errorf("extension \"alloydb_ai_nl\" is not installed on %s; it must be provisioned on the test instance before running these tests", instanceURI)
	}

	var configExists bool
	if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM alloydb_ai_nl.g_magic_configuration WHERE configuration_id = $1)", configID).Scan(&configExists); err != nil {
		return fmt.Errorf("unable to look up natural language configuration %q on %s: %w", configID, instanceURI, err)
	}
	if !configExists {
		return fmt.Errorf("natural language configuration %q does not exist on %s; it must be provisioned out of band on the test instance before running these tests", configID, instanceURI)
	}
	return nil
}

func checkNLConfigOnInstance(ctx context.Context) error {
	dialer, err := alloydbconn.NewDialer(
		ctx,
		alloydbconn.WithDefaultDialOptions(alloydbconn.WithPublicIP()),
		alloydbconn.WithLazyRefresh(),
		alloydbconn.WithOptOutOfBuiltInTelemetry(),
	)
	if err != nil {
		return fmt.Errorf("unable to create AlloyDB dialer: %w", err)
	}
	defer func() { _ = dialer.Close() }()

	instanceURI := fmt.Sprintf("projects/%s/locations/%s/clusters/%s/instances/%s", AlloyDBAINLProject, AlloyDBAINLRegion, AlloyDBAINLCluster, AlloyDBAINLInstance)
	config, err := buildNLPreflightConnConfig(
		AlloyDBAINLDatabase,
		AlloyDBAINLUser,
		AlloyDBAINLPass,
		func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.Dial(ctx, instanceURI)
		},
	)
	if err != nil {
		return err
	}

	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("unable to connect to the AlloyDB AI NL test instance %s: %w", instanceURI, err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), nlPreflightCloseTimeout)
		defer closeCancel()
		_ = conn.Close(closeCtx)
	}()

	return verifyNLConfig(ctx, conn, AlloyDBAINLConfig, instanceURI)
}

// requireNLConfig verifies once per test package run that the alloydb_ai_nl
// extension and AlloyDBAINLConfig exist on the test instance. It only reads
// catalog tables and never mutates shared state.
func requireNLConfig(t *testing.T) {
	t.Helper()
	err := defaultNLConfigChecker.check(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), nlPreflightTimeout)
		defer cancel()
		return checkNLConfigOnInstance(ctx)
	})
	if err != nil {
		t.Fatalf("%s", err)
	}
}

func getAlloyDBAINLVars(t *testing.T) map[string]any {
	switch "" {
	case AlloyDBAINLProject:
		t.Fatal("'ALLOYDB_AI_NL_PROJECT' not set")
	case AlloyDBAINLRegion:
		t.Fatal("'ALLOYDB_AI_NL_REGION' not set")
	case AlloyDBAINLCluster:
		t.Fatal("'ALLOYDB_AI_NL_CLUSTER' not set")
	case AlloyDBAINLInstance:
		t.Fatal("'ALLOYDB_AI_NL_INSTANCE' not set")
	case AlloyDBAINLDatabase:
		t.Fatal("'ALLOYDB_AI_NL_DATABASE' not set")
	case AlloyDBAINLUser:
		t.Fatal("'ALLOYDB_AI_NL_USER' not set")
	case AlloyDBAINLPass:
		t.Fatal("'ALLOYDB_AI_NL_PASS' not set")
	}
	return map[string]any{
		"type":     AlloyDBAINLSourceType,
		"project":  AlloyDBAINLProject,
		"cluster":  AlloyDBAINLCluster,
		"instance": AlloyDBAINLInstance,
		"region":   AlloyDBAINLRegion,
		"database": AlloyDBAINLDatabase,
		"user":     AlloyDBAINLUser,
		"password": AlloyDBAINLPass,
	}
}

func getAINLToolsConfig(sourceConfig map[string]any) map[string]any {
	// Write config into a file and pass it to command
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
				"type":        AlloyDBAINLToolType,
				"source":      "my-instance",
				"description": "Simple tool to test end to end functionality.",
				"nlConfig":    AlloyDBAINLConfig,
			},
			"my-auth-tool": map[string]any{
				"type":        AlloyDBAINLToolType,
				"source":      "my-instance",
				"description": "Tool to test authenticated parameters.",
				"nlConfig":    AlloyDBAINLConfig,
				"nlConfigParameters": []map[string]any{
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
			},
			"my-auth-required-tool": map[string]any{
				"type":        AlloyDBAINLToolType,
				"source":      "my-instance",
				"description": "Tool to test auth required invocation.",
				"nlConfig":    AlloyDBAINLConfig,
				"authRequired": []string{
					"my-google-auth",
				},
			},
		},
	}

	return toolsFile
}
