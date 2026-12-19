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

package postgreslisttables_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	postgreslisttables "github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslisttables"
)

func TestParseFromYamlPostgresListTables(t *testing.T) {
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
            type: postgres-list-tables
            source: my-postgres-instance
            description: some description
            authRequired:
                - my-google-auth-service
                - other-auth-service
			`,
			want: server.ToolConfigs{
				"example_tool": postgreslisttables.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:   "postgres-list-tables",
					Source: "my-postgres-instance",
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

func TestInitializePostgresIncludesCompactFormat(t *testing.T) {
	cfg := postgreslisttables.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "list_tables",
			Description: "Lists tables",
		},
		Type:   "postgres-list-tables",
		Source: "my-pg",
	}
	tool, err := cfg.Initialize(t.Context())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	manifest := tool.StaticManifest()
	for _, p := range manifest.Parameters {
		if p.Name == "output_format" {
			if !strings.Contains(p.Description, "compact") {
				t.Fatalf("output_format description missing 'compact': %q", p.Description)
			}
			return
		}
	}
	t.Fatal("output_format parameter missing from manifest")
}
