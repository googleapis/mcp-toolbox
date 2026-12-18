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

package pinotlisttables

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/pinot"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlPinotListTables(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	in := `
            kind: tool
            name: example_tool
            type: pinot-list-tables
            source: my-pinot
            description: some description
            `
	want := server.ToolConfigs{
		"example_tool": Config{
			ConfigBase: tools.ConfigBase{
				Name:         "example_tool",
				Description:  "some description",
				AuthRequired: []string{},
			},
			Type:   "pinot-list-tables",
			Source: "my-pinot",
		},
	}
	_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(in))
	if err != nil {
		t.Fatalf("unable to unmarshal: %s", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect parse: diff %v", diff)
	}
}

func newTool(t *testing.T) Tool {
	t.Helper()
	tool, err := Config{
		ConfigBase: tools.ConfigBase{Name: "my-tool", Description: "some description"},
		Type:       resourceType,
		Source:     "my-pinot",
	}.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}
	return tool.(Tool)
}

func TestManifestParams(t *testing.T) {
	var got []string
	for _, p := range newTool(t).StaticManifest().Parameters {
		got = append(got, fmt.Sprintf("%s required=%t", p.Name, p.Required))
	}
	want := []string{"table_names required=false", "output_format required=false"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("incorrect manifest parameters: diff %v", diff)
	}
}

// fakeSource is a Pinot-compatible source that records how it was called.
type fakeSource struct {
	controller bool
	err        error
	names      []string
	namesOnly  bool
}

func (f *fakeSource) SourceType() string             { return "pinot" }
func (f *fakeSource) ToConfig() sources.SourceConfig { return nil }
func (f *fakeSource) IsReadOnly() bool               { return false }
func (f *fakeSource) HasController() bool            { return f.controller }
func (f *fakeSource) ListTables(_ context.Context, names []string, namesOnly bool) ([]any, error) {
	f.names, f.namesOnly = names, namesOnly
	if f.err != nil {
		return nil, f.err
	}
	return []any{map[string]any{"name": "baseballStats"}}, nil
}

func TestValidateSourceRequiresController(t *testing.T) {
	tool := newTool(t)
	if err := tool.ValidateSource(&fakeSource{controller: true}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if err := tool.ValidateSource(&fakeSource{}); err == nil {
		t.Fatalf("expected an error for a source without a controller")
	}
}

func TestInvoke(t *testing.T) {
	tcs := []struct {
		desc          string
		params        parameters.ParamValues
		wantNames     []string
		wantNamesOnly bool
	}{
		{
			desc:   "all tables, detailed",
			params: parameters.ParamValues{{Name: tableNamesKey, Value: ""}, {Name: outputFormatKey, Value: "detailed"}},
		},
		{
			desc:          "named tables, simple",
			params:        parameters.ParamValues{{Name: tableNamesKey, Value: " a, ,b "}, {Name: outputFormatKey, Value: "simple"}},
			wantNames:     []string{"a", "b"},
			wantNamesOnly: true,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			src := &fakeSource{controller: true}
			got, toolErr := newTool(t).Invoke(context.Background(), src, tc.params, "")
			if toolErr != nil {
				t.Fatalf("unexpected error: %s", toolErr)
			}
			if diff := cmp.Diff(tc.wantNames, src.names); diff != "" {
				t.Errorf("incorrect table names: diff %v", diff)
			}
			if src.namesOnly != tc.wantNamesOnly {
				t.Errorf("namesOnly = %t, want %t", src.namesOnly, tc.wantNamesOnly)
			}
			if diff := cmp.Diff([]any{map[string]any{"name": "baseballStats"}}, got); diff != "" {
				t.Errorf("incorrect result: diff %v", diff)
			}
		})
	}
}

func TestInvokeErrors(t *testing.T) {
	_, toolErr := newTool(t).Invoke(context.Background(), &fakeSource{controller: true}, parameters.ParamValues{{Name: tableNamesKey, Value: ""}, {Name: outputFormatKey, Value: "verbose"}}, "")
	if toolErr == nil || toolErr.Category() != util.CategoryAgent {
		t.Fatalf("got %v, want an agent error for an unknown output format", toolErr)
	}

	src := &fakeSource{controller: true, err: &pinot.QueryError{Code: 190, Message: `table "nope" does not exist`}}
	_, toolErr = newTool(t).Invoke(context.Background(), src, parameters.ParamValues{{Name: tableNamesKey, Value: "nope"}, {Name: outputFormatKey, Value: "detailed"}}, "")
	if toolErr == nil || toolErr.Category() != util.CategoryAgent {
		t.Fatalf("got %v, want an agent error for a missing table", toolErr)
	}
}
