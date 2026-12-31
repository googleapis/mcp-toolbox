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

package dataformcompilelocal_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/dataform/dataformcompilelocal"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlDataformCompile(t *testing.T) {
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
			type: dataform-compile-local
			description: some description
			`,
			want: server.ToolConfigs{
				"example_tool": dataformcompilelocal.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type: "dataform-compile-local",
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

func TestAnnotations(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	boolTrue := true
	boolFalse := false
	tcs := []struct {
		desc string
		cfg  dataformcompilelocal.Config
		want *tools.ToolAnnotations
	}{
		{
			desc: "default annotations",
			cfg: dataformcompilelocal.Config{
				ConfigBase: tools.ConfigBase{Name: "example_tool", Description: "some description"},
				Type:       "dataform-compile-local",
			},
			want: &tools.ToolAnnotations{ReadOnlyHint: &boolFalse, DestructiveHint: &boolTrue},
		},
		{
			desc: "custom annotations override default",
			cfg: dataformcompilelocal.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "example_tool",
					Description: "some description",
					Annotations: &tools.ToolAnnotations{ReadOnlyHint: &boolTrue},
				},
				Type: "dataform-compile-local",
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

func TestInvokeValidation(t *testing.T) {
	// With no dataform CLI on PATH, an accepted project_dir fails only when the
	// CLI is run, so its error differs from a validation error.
	t.Setenv("PATH", "")

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	cfg := dataformcompilelocal.Config{
		ConfigBase: tools.ConfigBase{Name: "example_tool", Description: "some description"},
		Type:       "dataform-compile-local",
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %s", err)
	}

	tcs := []struct {
		desc       string
		projectDir string
		wantErr    string
	}{
		{
			desc:       "absolute path",
			projectDir: "/path/to/project",
			wantErr:    "error executing dataform compile",
		},
		{
			desc:       "relative path",
			projectDir: "project",
			wantErr:    "error executing dataform compile",
		},
		{
			desc:       "relative path to a directory starting with dash",
			projectDir: "./-project",
			wantErr:    "error executing dataform compile",
		},
		{
			desc:       "long flag with value",
			projectDir: "--project-dir=/etc",
			wantErr:    "must not start with '-'",
		},
		{
			desc:       "long boolean flag",
			projectDir: "--watch",
			wantErr:    "must not start with '-'",
		},
		{
			desc:       "short flag",
			projectDir: "-h",
			wantErr:    "must not start with '-'",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			params := parameters.ParamValues{{Name: "project_dir", Value: tc.projectDir}}
			_, err := tool.Invoke(ctx, nil, params, "")
			if err == nil {
				t.Fatalf("expect error, got nil")
			}
			if err.Category() != util.CategoryAgent {
				t.Fatalf("expected error category %q, got %q", util.CategoryAgent, err.Category())
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("unexpected error: got %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}
