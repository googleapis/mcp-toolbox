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

package cockroachdbexecutesql_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/cockroachdb"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/cockroachdb/cockroachdbexecutesql"
	"github.com/googleapis/mcp-toolbox/internal/tools/cockroachdb/cockroachdbsql"
)

func TestParseFromYamlCockroachDBExecuteSQL(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
            kind: tool
            name: execute_sql_tool
            type: cockroachdb-execute-sql
            source: my-crdb-instance
            description: Execute SQL on CockroachDB
			`,
			want: server.ToolConfigs{
				"execute_sql_tool": cockroachdbexecutesql.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "execute_sql_tool",
						Description:  "Execute SQL on CockroachDB",
						AuthRequired: []string{},
					},
					Type:   "cockroachdb-execute-sql",
					Source: "my-crdb-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

func TestCockroachDBExecuteSQLToolConfigType(t *testing.T) {
	cfg := cockroachdbexecutesql.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test-tool",
			Description: "test description",
		},
		Type:   "cockroachdb-execute-sql",
		Source: "test-source",
	}

	if cfg.ToolConfigType() != "cockroachdb-execute-sql" {
		t.Errorf("expected ToolConfigType 'cockroachdb-execute-sql', got %q", cfg.ToolConfigType())
	}
}

func TestGetAnnotations(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	boolPtr := func(b bool) *bool { return &b }
	readOnlySrc := &cockroachdb.Source{Config: cockroachdb.Config{ReadOnlyMode: true}}
	readWriteSrc := &cockroachdb.Source{Config: cockroachdb.Config{ReadOnlyMode: false, EnableWriteMode: true}}

	tests := []struct {
		desc        string
		src         sources.Source
		annotations *tools.ToolAnnotations
		want        *tools.ToolAnnotations
	}{
		{
			desc: "nil source returns default destructive annotations unmodified",
			src:  nil,
			want: tools.NewDestructiveAnnotations(),
		},
		{
			desc: "writable source returns default destructive annotations unmodified",
			src:  readWriteSrc,
			want: tools.NewDestructiveAnnotations(),
		},
		{
			desc: "read-only source dynamically flips default destructive annotations to read-only",
			src:  readOnlySrc,
			want: tools.NewReadOnlyAnnotations(),
		},
		{
			desc:        "read-only source with explicit read-only base remains read-only",
			src:         readOnlySrc,
			annotations: tools.NewReadOnlyAnnotations(),
			want:        tools.NewReadOnlyAnnotations(),
		},
		{
			desc: "read-only source preserves custom hints (idempotent, openWorld) when flipped",
			src:  readOnlySrc,
			annotations: &tools.ToolAnnotations{
				DestructiveHint: boolPtr(true),
				ReadOnlyHint:    boolPtr(false),
				IdempotentHint:  boolPtr(true),
				OpenWorldHint:   boolPtr(true),
			},
			want: &tools.ToolAnnotations{
				ReadOnlyHint:   boolPtr(true),
				IdempotentHint: boolPtr(true),
				OpenWorldHint:  boolPtr(true),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.desc, func(t *testing.T) {
			cfg := cockroachdbexecutesql.Config{
				ConfigBase: tools.ConfigBase{Name: "cockroachdb-execute-sql", Description: "execute sql query", Annotations: tc.annotations},
				Type:       "cockroachdb-execute-sql",
				Source:     "my-crdb-instance",
			}
			tool, err := cfg.Initialize(ctx)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}

			got := tool.GetAnnotations(tc.src)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("GetAnnotations() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestShouldSuppressWithCockroachDBSource(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	readOnlySrc := &cockroachdb.Source{Config: cockroachdb.Config{ReadOnlyMode: true}}
	readWriteSrc := &cockroachdb.Source{Config: cockroachdb.Config{ReadOnlyMode: false, EnableWriteMode: true}}

	execTool, err := cockroachdbexecutesql.Config{
		ConfigBase: tools.ConfigBase{Name: "exec_sql", Description: "Execute SQL"},
		Type:       "cockroachdb-execute-sql",
		Source:     "my-crdb-instance",
	}.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize cockroachdb-execute-sql: %v", err)
	}

	unannotatedSQLTool, err := cockroachdbsql.Config{
		ConfigBase: tools.ConfigBase{Name: "unannotated_sql", Description: "Run SQL"},
		Type:       "cockroachdb-sql",
		Source:     "my-crdb-instance",
		Statement:  "SELECT 1",
	}.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize unannotated cockroachdb-sql: %v", err)
	}

	readOnlySQLTool, err := cockroachdbsql.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "readonly_sql",
			Description: "Run read-only SQL",
			Annotations: tools.NewReadOnlyAnnotations(),
		},
		Type:      "cockroachdb-sql",
		Source:    "my-crdb-instance",
		Statement: "SELECT 1",
	}.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize read-only cockroachdb-sql: %v", err)
	}

	tests := []struct {
		desc string
		tool tools.Tool
		src  sources.Source
		want bool
	}{
		{
			desc: "cockroachdb-execute-sql on read-only source is not suppressed",
			tool: execTool,
			src:  readOnlySrc,
			want: false,
		},
		{
			desc: "cockroachdb-execute-sql on writable source is not suppressed",
			tool: execTool,
			src:  readWriteSrc,
			want: false,
		},
		{
			desc: "unannotated cockroachdb-sql on read-only source is suppressed",
			tool: unannotatedSQLTool,
			src:  readOnlySrc,
			want: true,
		},
		{
			desc: "read-only annotated cockroachdb-sql on read-only source is not suppressed",
			tool: readOnlySQLTool,
			src:  readOnlySrc,
			want: false,
		},
		{
			desc: "unannotated cockroachdb-sql on writable source is not suppressed",
			tool: unannotatedSQLTool,
			src:  readWriteSrc,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.desc, func(t *testing.T) {
			if got := tools.ShouldSuppress(ctx, tc.tool, tc.src); got != tc.want {
				t.Errorf("ShouldSuppress() = %v, want %v", got, tc.want)
			}
		})
	}
}
