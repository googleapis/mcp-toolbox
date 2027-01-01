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

package pinotexecutesql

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

func TestParseFromYamlPinotExecuteSQL(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	in := `
            kind: tool
            name: example_tool
            type: pinot-execute-sql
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
			Type:   "pinot-execute-sql",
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

func TestInitializeRequiresDescription(t *testing.T) {
	_, err := Config{ConfigBase: tools.ConfigBase{Name: "my-tool"}, Type: resourceType, Source: "my-pinot"}.Initialize(context.Background())
	if err == nil {
		t.Fatalf("expected an error for a tool without a description")
	}
}

func TestManifestParams(t *testing.T) {
	var got []string
	for _, p := range newTool(t).StaticManifest().Parameters {
		got = append(got, fmt.Sprintf("%s required=%t", p.Name, p.Required))
	}
	if diff := cmp.Diff([]string{"sql required=true"}, got); diff != "" {
		t.Errorf("incorrect manifest parameters: diff %v", diff)
	}
}

// fakeSource is a Pinot-compatible source that records the statement it ran.
type fakeSource struct {
	readOnly  bool
	err       error
	statement string
}

func (f *fakeSource) SourceType() string             { return "pinot" }
func (f *fakeSource) ToConfig() sources.SourceConfig { return nil }
func (f *fakeSource) IsReadOnly() bool               { return f.readOnly }
func (f *fakeSource) RunSQL(_ context.Context, statement string) (any, error) {
	f.statement = statement
	if f.err != nil {
		return nil, f.err
	}
	return []any{map[string]any{"n": 1}}, nil
}

func TestAnnotationsFollowReadOnlySource(t *testing.T) {
	tool := newTool(t)
	if got := tool.GetAnnotations(&fakeSource{}); got.ReadOnlyHint == nil || *got.ReadOnlyHint {
		t.Fatalf("want a write-capable annotation for a writable source, got %+v", got)
	}
	got := tool.GetAnnotations(&fakeSource{readOnly: true})
	if got.ReadOnlyHint == nil || !*got.ReadOnlyHint {
		t.Fatalf("want a read-only annotation for a read-only source, got %+v", got)
	}
	if got.DestructiveHint != nil && *got.DestructiveHint {
		t.Fatalf("want no destructive hint for a read-only source, got %+v", got)
	}
}

func TestInvoke(t *testing.T) {
	tool := newTool(t)
	src := &fakeSource{}
	if err := tool.ValidateSource(src); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	got, toolErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "sql", Value: "SELECT 1"}}, "")
	if toolErr != nil {
		t.Fatalf("unexpected error: %s", toolErr)
	}
	if src.statement != "SELECT 1" {
		t.Fatalf("ran %q, want %q", src.statement, "SELECT 1")
	}
	if diff := cmp.Diff([]any{map[string]any{"n": 1}}, got); diff != "" {
		t.Fatalf("incorrect result: diff %v", diff)
	}
}

func TestInvokeMapsErrors(t *testing.T) {
	tcs := []struct {
		desc string
		err  error
		want util.ErrorCategory
	}{
		{"query error", &pinot.QueryError{Code: 150, Message: "syntax error"}, util.CategoryAgent},
		{"write on a read-only source", pinot.ErrNotReadOnly, util.CategoryAgent},
		{"unavailable cluster", &pinot.QueryError{Code: 425, Message: "no segment available"}, util.CategoryServer},
		{"rejected credentials", &pinot.HTTPError{StatusCode: 401}, util.CategoryServer},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, toolErr := newTool(t).Invoke(context.Background(), &fakeSource{err: tc.err}, parameters.ParamValues{{Name: "sql", Value: "SELECT 1"}}, "")
			if toolErr == nil || toolErr.Category() != tc.want {
				t.Fatalf("got %v, want category %v", toolErr, tc.want)
			}
		})
	}
}
