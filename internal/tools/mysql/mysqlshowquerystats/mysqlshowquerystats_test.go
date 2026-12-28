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

package mysqlshowquerystats_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	mysqlds "github.com/googleapis/mcp-toolbox/internal/sources/mysql"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	mysqlshowquerystats "github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlshowquerystats"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlMySQLShowQueryStats(t *testing.T) {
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
			type: mysql-show-query-stats
			source: my-mysql-instance
			description: some description
			authRequired:
				- my-google-auth-service
				- other-auth-service
			`,
			want: server.ToolConfigs{
				"example_tool": mysqlshowquerystats.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:   "mysql-show-query-stats",
					Source: "my-mysql-instance",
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
	*mysqlds.Source
}

func (fakeMySQLSource) PerformanceSchemaEnabled(context.Context) (bool, error) {
	return true, nil
}

func TestInvokeSchemaCheckUsesSourceDatabase(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	src := fakeMySQLSource{
		Source: &mysqlds.Source{
			Config: mysqlds.Config{Name: "m", Type: "mysql", Database: "db_a"},
		},
	}
	tl, err := (mysqlshowquerystats.Config{
		ConfigBase: tools.ConfigBase{Name: "t", Description: "t"},
		Type:       "mysql-show-query-stats",
		Source:     "m",
	}).Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	toolParams, err := tl.GetParameters(src)
	if err != nil {
		t.Fatalf("GetParameters failed: %v", err)
	}
	for _, p := range toolParams {
		if p.GetName() == "connected_schema" {
			t.Fatalf("connected_schema must not be exposed as a tool parameter")
		}
	}

	cases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "mismatched table_schema is rejected",
			args: map[string]any{"table_schema": "db_b"},
		},
		{
			name: "extra connected_schema argument does not bypass schema check",
			args: map[string]any{"table_schema": "db_b", "connected_schema": "db_b"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vals, err := parameters.ParseParams(toolParams, tc.args, nil)
			if err != nil {
				t.Fatalf("ParseParams failed: %v", err)
			}
			_, tbErr := tl.Invoke(ctx, src, vals, "")
			if tbErr == nil || !strings.Contains(tbErr.Error(), "SCHEMA_MATCH_FAILED") {
				t.Fatalf("expected schema match error, got: %v", tbErr)
			}
		})
	}
}
