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

package falkordbcypher

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlFalkorDB(t *testing.T) {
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
            type: falkordb-cypher
            source: my-falkordb-instance
            description: some tool description
            authRequired:
                - my-google-auth-service
                - other-auth-service
            statement: |
                MATCH (c:Country) WHERE c.name = $country RETURN c.id as id;
            parameters:
                - name: country
                  type: string
                  description: country parameter description
			`,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some tool description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:      "falkordb-cypher",
					Source:    "my-falkordb-instance",
					Statement: "MATCH (c:Country) WHERE c.name = $country RETURN c.id as id;\n",
					Parameters: []parameters.Parameter{
						parameters.NewStringParameter("country", "country parameter description"),
					},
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

func TestAnnotations(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	boolTrue := true
	boolFalse := false
	tcs := []struct {
		desc string
		cfg  Config
		want *tools.ToolAnnotations
	}{
		{
			desc: "default annotations",
			cfg: Config{
				ConfigBase: tools.ConfigBase{Name: "example_tool", Description: "some tool description"},
				Type:       "falkordb-cypher",
				Source:     "my-falkordb-instance",
				Statement:  "MATCH (n) RETURN n;",
			},
			want: &tools.ToolAnnotations{ReadOnlyHint: &boolFalse, DestructiveHint: &boolTrue},
		},
		{
			desc: "custom annotations override default",
			cfg: Config{
				ConfigBase: tools.ConfigBase{
					Name:        "example_tool",
					Description: "some tool description",
					Annotations: &tools.ToolAnnotations{ReadOnlyHint: &boolTrue},
				},
				Type:      "falkordb-cypher",
				Source:    "my-falkordb-instance",
				Statement: "MATCH (n) RETURN n;",
			},
			want: &tools.ToolAnnotations{ReadOnlyHint: &boolTrue},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			tl, err := tc.cfg.Initialize(ctx)
			if err != nil {
				t.Fatalf("failed to initialize tool: %s", err)
			}
			if diff := cmp.Diff(tc.want, tl.GetAnnotations(nil)); diff != "" {
				t.Fatalf("unexpected annotations (-want +got):\n%s", diff)
			}
		})
	}
}
