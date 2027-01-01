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

package postgreslistdatabasestats_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistdatabasestats"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlPostgresListDatabaseStats(t *testing.T) {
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
			type: postgres-list-database-stats
			source: my-postgres-instance
			description: some description
			authRequired:
				- my-google-auth-service
				- other-auth-service
			`,
			want: server.ToolConfigs{
				"example_tool": postgreslistdatabasestats.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:   "postgres-list-database-stats",
					Source: "my-postgres-instance",
				},
			},
		},
		{
			desc: "basic example",
			in: `
			kind: tool
			name: example_tool
			type: postgres-list-database-stats
			source: my-postgres-instance
			description: some description
			`,
			want: server.ToolConfigs{
				"example_tool": postgreslistdatabasestats.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "postgres-list-database-stats",
					Source: "my-postgres-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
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

func TestOrderBy(t *testing.T) {
	cfg := postgreslistdatabasestats.Config{
		ConfigBase: tools.ConfigBase{Name: "example_tool"},
		Type:       "postgres-list-database-stats",
		Source:     "my-postgres-instance",
	}
	tool, err := cfg.Initialize(t.Context())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}
	toolParams, err := tool.GetParameters(nil)
	if err != nil {
		t.Fatalf("unable to get parameters: %s", err)
	}

	tcs := []struct {
		desc    string
		in      map[string]any
		wantErr string
	}{
		{desc: "omitted", in: map[string]any{}},
		{desc: "empty", in: map[string]any{"order_by": ""}},
		{desc: "size", in: map[string]any{"order_by": "size"}},
		{desc: "commit", in: map[string]any{"order_by": "commit"}},
		{desc: "unknown", in: map[string]any{"order_by": "sizes"}, wantErr: `"order_by"`},
		{desc: "column of the result", in: map[string]any{"order_by": "xact_commit"}, wantErr: `"order_by"`},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, err := parameters.ParseParams(toolParams, tc.in, nil)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got error %v, want one that names %s", err, tc.wantErr)
			}
		})
	}
}
