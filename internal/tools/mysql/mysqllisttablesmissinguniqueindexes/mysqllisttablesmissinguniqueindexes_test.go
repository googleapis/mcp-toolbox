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

package mysqllisttablesmissinguniqueindexes_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllisttablesmissinguniqueindexes"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlExecuteSql(t *testing.T) {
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
            name: example_tool
            type: mysql-list-tables-missing-unique-indexes
            source: my-instance
            description: some description
            authRequired:
                - my-google-auth-service
                - other-auth-service
			`,
			want: server.ToolConfigs{
				"example_tool": mysqllisttablesmissinguniqueindexes.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:   "mysql-list-tables-missing-unique-indexes",
					Source: "my-instance",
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

type fakeMySQLSource struct {
	gotQuery string
	gotArgs  []any
	resp     any
	err      error
}

func (f *fakeMySQLSource) SourceType() string             { return "mysql" }
func (f *fakeMySQLSource) ToConfig() sources.SourceConfig { return nil }
func (f *fakeMySQLSource) IsReadOnly() bool               { return true }
func (f *fakeMySQLSource) MySQLPool() *sql.DB             { return nil }
func (f *fakeMySQLSource) RunSQL(_ context.Context, query string, args []any) (any, error) {
	f.gotQuery = query
	f.gotArgs = args
	return f.resp, f.err
}

func TestInvokeIncludesSystemVersionedTables(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	cfg := mysqllisttablesmissinguniqueindexes.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "list_tables_missing_unique_indexes",
			Description: "List MySQL/MariaDB tables missing unique indexes",
		},
		Type:   "mysql-list-tables-missing-unique-indexes",
		Source: "my-mysql",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	wantResp := []any{map[string]any{"table_schema": "shop", "table_name": "audit_nokey"}}
	src := &fakeMySQLSource{resp: wantResp}
	params := parameters.ParamValues{
		{Name: "table_schema", Value: "shop"},
		{Name: "limit", Value: 25},
	}

	got, tbErr := tool.Invoke(ctx, src, params, "")
	if tbErr != nil {
		t.Fatalf("Invoke returned unexpected error: %v", tbErr)
	}
	if !strings.Contains(src.gotQuery, "tab.table_type IN ('BASE TABLE', 'SYSTEM VERSIONED')") {
		t.Errorf("expected query to include both BASE TABLE and SYSTEM VERSIONED table types, got:\n%s", src.gotQuery)
	}
	if diff := cmp.Diff([]any{"shop", "shop", 25}, src.gotArgs); diff != "" {
		t.Errorf("RunSQL args mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantResp, got); diff != "" {
		t.Errorf("Invoke response mismatch (-want +got):\n%s", diff)
	}
}
