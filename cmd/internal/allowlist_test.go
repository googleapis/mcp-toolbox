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

package internal

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("unable to write %s: %v", path, err)
	}
	return path
}

func TestLoadAllowlist(t *testing.T) {
	tcs := []struct {
		desc    string
		content string
		want    Allowlist
		wantErr string
	}{
		{
			desc:    "tools",
			content: "tools:\n  - tool_a\n  - tool_b\n",
			want:    Allowlist{Tools: []string{"tool_a", "tool_b"}},
		},
		{
			desc:    "empty file",
			content: "",
			want:    Allowlist{},
		},
		{
			desc:    "comments only",
			content: "# No tools are enabled yet.\n",
			want:    Allowlist{},
		},
		{
			desc:    "no value",
			content: "tools:\n",
			want:    Allowlist{},
		},
		{
			desc:    "empty list",
			content: "tools: []\n",
			want:    Allowlist{},
		},
		{
			desc:    "unknown field",
			content: "tool:\n  - tool_a\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "prompts are not supported yet",
			content: "tools: [tool_a]\nprompts: [prompt_a]\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "group fields other than tools",
			content: "kind: group\nname: my_group\ntools: [tool_a]\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "not a list",
			content: "tools: tool_a\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "invalid YAML",
			content: "tools: [tool_a\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "duplicate field",
			content: "tools: [tool_a]\ntools: [tool_b]\n",
			wantErr: "unable to parse allowlist file",
		},
		{
			desc:    "field that is not a string",
			content: "true: [tool_a]\n",
			wantErr: "unknown field true",
		},
		{
			desc:    "binary key",
			content: "!!binary \"\": []\n",
			wantErr: "unknown field",
		},
		{
			desc:    "multiple documents",
			content: "tools: [tool_a, tool_b]\n---\ntools: [tool_a]\n",
			wantErr: "multiple YAML documents",
		},
		{
			desc:    "null tool name",
			content: "tools: [tool_a, null]\n",
			wantErr: "tool names must not be empty",
		},
		{
			desc:    "empty tool name",
			content: "tools: [\"\"]\n",
			wantErr: "tool names must not be empty",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			path := writeTestFile(t, t.TempDir(), "allowlist.yaml", tc.content)
			got, err := LoadAllowlist(path)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("unexpected error: got %v, want an error containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("unexpected allowlist (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		_, err := LoadAllowlist(filepath.Join(t.TempDir(), "missing.yaml"))
		if err == nil || !strings.Contains(err.Error(), "unable to read allowlist file") {
			t.Fatalf("unexpected error: got %v, want an error about reading the file", err)
		}
	})
}

const allowlistTestConfig = `
kind: source
name: my-http
type: http
baseUrl: http://example.com
---
kind: tool
name: tool_a
type: http
source: my-http
method: GET
path: /a
description: Tool A
---
kind: tool
name: tool_b
type: http
source: my-http
method: GET
path: /b
description: Tool B
---
kind: prompt
name: prompt_a
description: Prompt A
messages:
- content: Hello
---
kind: resource
name: resource_a
type: text
uri: text://resource_a
text: Resource A
---
kind: group
name: group_all
tools: [tool_a, tool_b]
prompts: [prompt_a]
resources: [resource_a]
---
kind: group
name: group_b
tools: [tool_b]
---
kind: group
name: group_missing
tools: [tool_b, missing_tool]
`

func TestApplyAllowlist(t *testing.T) {
	tcs := []struct {
		desc           string
		allowlist      Allowlist
		wantTools      []string
		wantGroupTools map[string][]string
		wantWarning    string
	}{
		{
			desc:      "some tools",
			allowlist: Allowlist{Tools: []string{"tool_a"}},
			wantTools: []string{"tool_a"},
			wantGroupTools: map[string][]string{
				"group_all":     {"tool_a"},
				"group_b":       {},
				"group_missing": {"missing_tool"},
			},
		},
		{
			desc:      "empty allowlist",
			allowlist: Allowlist{},
			wantGroupTools: map[string][]string{
				"group_all":     {},
				"group_b":       {},
				"group_missing": {"missing_tool"},
			},
		},
		{
			desc:      "names that are not loaded are skipped with a warning",
			allowlist: Allowlist{Tools: []string{"tool_a", "unknown_tool", "unknown_tool"}},
			wantTools: []string{"tool_a"},
			wantGroupTools: map[string][]string{
				"group_all":     {"tool_a"},
				"group_b":       {},
				"group_missing": {"missing_tool"},
			},
			wantWarning: `"Skipping allowlisted tools that are not loaded: unknown_tool"`,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			var buf bytes.Buffer
			logger, err := log.NewStdLogger(&buf, &buf, "DEBUG")
			if err != nil {
				t.Fatalf("unable to create logger: %v", err)
			}
			ctx := util.WithLogger(context.Background(), logger)
			cfg, err := (&ConfigParser{}).ParseConfig(ctx, []byte(allowlistTestConfig))
			if err != nil {
				t.Fatalf("unable to parse config: %v", err)
			}

			got := applyAllowlist(ctx, logger, cfg, tc.allowlist)

			opt := cmpopts.EquateEmpty()
			if diff := cmp.Diff(tc.wantTools, slices.Sorted(maps.Keys(got.Tools)), opt); diff != "" {
				t.Errorf("unexpected tools (-want +got):\n%s", diff)
			}
			gotGroupTools := make(map[string][]string, len(got.Groups))
			for name, g := range got.Groups {
				gotGroupTools[name] = g.ToolNames
			}
			if diff := cmp.Diff(tc.wantGroupTools, gotGroupTools, opt); diff != "" {
				t.Errorf("unexpected group tools (-want +got):\n%s", diff)
			}

			// Everything other than tools is kept as loaded.
			if diff := cmp.Diff([]string{"my-http"}, slices.Sorted(maps.Keys(got.Sources))); diff != "" {
				t.Errorf("unexpected sources (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"prompt_a"}, slices.Sorted(maps.Keys(got.Prompts))); diff != "" {
				t.Errorf("unexpected prompts (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"resource_a"}, slices.Sorted(maps.Keys(got.Resources))); diff != "" {
				t.Errorf("unexpected resources (-want +got):\n%s", diff)
			}
			groupAll := got.Groups["group_all"]
			if diff := cmp.Diff([]string{"prompt_a"}, groupAll.PromptNames); diff != "" {
				t.Errorf("unexpected group prompts (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"resource_a"}, groupAll.ResourceNames); diff != "" {
				t.Errorf("unexpected group resources (-want +got):\n%s", diff)
			}

			if tc.wantWarning != "" && !strings.Contains(buf.String(), tc.wantWarning) {
				t.Errorf("expected warning %s in output:\n%s", tc.wantWarning, buf.String())
			}
			if tc.wantWarning == "" && strings.Contains(buf.String(), "WARN") {
				t.Errorf("unexpected warning in output:\n%s", buf.String())
			}

			// The input config is left as it was.
			if diff := cmp.Diff([]string{"tool_a", "tool_b"}, cfg.Groups["group_all"].ToolNames); diff != "" {
				t.Errorf("input config was modified (-want +got):\n%s", diff)
			}
			if len(cfg.Tools) != 2 {
				t.Errorf("input config was modified: got %d tools, want 2", len(cfg.Tools))
			}
		})
	}
}

func TestLoadConfigWithAllowlist(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")
	t.Setenv("LOOKER_BASE_URL", "https://looker.example.com")
	t.Setenv("POSTGRES_HOST", "localhost")
	t.Setenv("POSTGRES_PORT", "5432")
	t.Setenv("POSTGRES_DATABASE", "mock")
	t.Setenv("POSTGRES_USER", "mock")
	t.Setenv("POSTGRES_PASSWORD", "mock")

	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	dir := t.TempDir()
	customFile := writeTestFile(t, dir, "custom.yaml", `
kind: source
name: my-http
type: http
baseUrl: http://example.com
---
kind: tool
name: custom_tool
type: http
source: my-http
method: GET
path: /
description: A custom tool
`)

	tcs := []struct {
		desc            string
		prebuiltConfigs []string
		config          string
		configs         []string
		configFolder    string
		allowlist       string
		wantTools       []string
		wantGroupTools  map[string][]string
		wantErr         string
	}{
		{
			desc:            "prebuilt config",
			prebuiltConfigs: []string{"sqlite"},
			allowlist:       "tools: [list_tables]\n",
			wantTools:       []string{"list_tables"},
			wantGroupTools:  map[string][]string{"sqlite_database_tools": {"list_tables"}},
		},
		{
			desc:            "two prebuilt configs",
			prebuiltConfigs: []string{"looker", "looker-dev"},
			allowlist:       "tools: [query, dev_mode]\n",
			wantTools:       []string{"dev_mode", "query"},
			wantGroupTools: map[string][]string{
				"looker_tools":     {"query"},
				"looker_dev_tools": {"dev_mode"},
			},
		},
		{
			desc:            "intersection with a prebuilt toolset",
			prebuiltConfigs: []string{"postgres/health"},
			allowlist:       "tools: [list_table_stats, list_tables]\n",
			wantTools:       []string{"list_table_stats"},
			wantGroupTools:  map[string][]string{"health": {"list_table_stats"}},
		},
		{
			desc:            "invalid allowlist",
			prebuiltConfigs: []string{"sqlite"},
			allowlist:       "tool: [list_tables]\n",
			wantErr:         "unable to parse allowlist file",
		},
		{
			desc:      "without prebuilt",
			allowlist: "tools: [list_tables]\n",
			wantErr:   "--allowlist-file can only be used with --prebuilt",
		},
		{
			desc:      "custom config without prebuilt",
			config:    customFile,
			allowlist: "tools: [custom_tool]\n",
			wantErr:   "--allowlist-file can only be used with --prebuilt",
		},
		{
			desc:            "prebuilt and custom config",
			prebuiltConfigs: []string{"sqlite"},
			config:          customFile,
			allowlist:       "tools: [list_tables]\n",
			wantErr:         "--allowlist-file cannot be used with --config, --configs, or --config-folder",
		},
		{
			desc:            "prebuilt and custom configs",
			prebuiltConfigs: []string{"sqlite"},
			configs:         []string{customFile},
			allowlist:       "tools: [list_tables]\n",
			wantErr:         "--allowlist-file cannot be used with --config, --configs, or --config-folder",
		},
		{
			desc:            "prebuilt and config folder",
			prebuiltConfigs: []string{"sqlite"},
			configFolder:    dir,
			allowlist:       "tools: [list_tables]\n",
			wantErr:         "--allowlist-file cannot be used with --config, --configs, or --config-folder",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			opts := &ToolboxOptions{
				PrebuiltConfigs: tc.prebuiltConfigs,
				Config:          tc.config,
				Configs:         tc.configs,
				ConfigFolder:    tc.configFolder,
				AllowlistFile:   writeTestFile(t, t.TempDir(), "allowlist.yaml", tc.allowlist),
			}
			_, err := opts.LoadConfig(ctx, &ConfigParser{})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("unexpected error: got %v, want an error containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error loading config: %v", err)
			}
			if diff := cmp.Diff(tc.wantTools, slices.Sorted(maps.Keys(opts.Cfg.ToolConfigs))); diff != "" {
				t.Errorf("unexpected tools (-want +got):\n%s", diff)
			}
			gotGroupTools := make(map[string][]string, len(opts.Cfg.GroupConfigs))
			for name, g := range opts.Cfg.GroupConfigs {
				gotGroupTools[name] = g.ToolNames
			}
			if diff := cmp.Diff(tc.wantGroupTools, gotGroupTools, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("unexpected group tools (-want +got):\n%s", diff)
			}
		})
	}
}
