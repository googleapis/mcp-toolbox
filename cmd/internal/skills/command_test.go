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

package skills

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/cmd/internal"
	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server"
	_ "github.com/googleapis/mcp-toolbox/internal/sources/sqlite"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	_ "github.com/googleapis/mcp-toolbox/internal/tools/sqlite/sqlitesql"
	"github.com/spf13/cobra"
)

func invokeCommand(args []string) (string, error) {
	parentCmd := &cobra.Command{
		Use:           "toolbox",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	buf := new(bytes.Buffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	internal.PersistentFlags(parentCmd, opts)

	parentCmd.SetOut(buf)
	parentCmd.SetErr(buf)

	cmd := NewCommand(opts)
	parentCmd.AddCommand(cmd)
	parentCmd.SetArgs(args)

	err := parentCmd.Execute()
	return buf.String(), err
}

func TestGenerateSkill(t *testing.T) {
	// Create a temporary directory for tests
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	// Create a tools.yaml file with a sqlite tool
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
`

	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{
		"skills-generate",
		"--config", toolsFilePath,
		"--output-dir", outputDir,
		"--name", "hello-sqlite",
		"--description", "hello tool",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	// Verify generated directory structure
	skillPath := filepath.Join(outputDir, "hello-sqlite")
	if _, err := os.Stat(skillPath); os.IsNotExist(err) {
		t.Fatalf("skill directory not created: %s", skillPath)
	}

	// Check SKILL.md
	skillMarkdown := filepath.Join(skillPath, "SKILL.md")
	content, err := os.ReadFile(skillMarkdown)
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}

	expectedFrontmatter := `---
name: hello-sqlite
description: hello tool
---`
	if !strings.HasPrefix(string(content), expectedFrontmatter) {
		t.Errorf("SKILL.md does not have expected frontmatter format.\nExpected prefix:\n%s\nGot:\n%s", expectedFrontmatter, string(content))
	}

	if !strings.Contains(string(content), "## Usage") {
		t.Errorf("SKILL.md does not contain '## Usage' section")
	}

	if !strings.Contains(string(content), "## Scripts") {
		t.Errorf("SKILL.md does not contain '## Scripts' section")
	}

	if !strings.Contains(string(content), "### hello-sqlite") {
		t.Errorf("SKILL.md does not contain '### hello-sqlite' tool header")
	}

	// Check script file
	scriptFilename := "hello-sqlite.js"
	scriptPath := filepath.Join(skillPath, "scripts", scriptFilename)
	if _, err := os.Stat(scriptPath); os.IsNotExist(err) {
		t.Fatalf("script file not created: %s", scriptPath)
	}

	scriptContent, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("failed to read script file: %v", err)
	}
	if !strings.Contains(string(scriptContent), "hello-sqlite") {
		t.Errorf("script file does not contain expected tool name")
	}

	// Check assets
	assetPath := filepath.Join(skillPath, "assets", "tools.yaml")
	if _, err := os.Stat(assetPath); os.IsNotExist(err) {
		t.Fatalf("asset file not created: %s", assetPath)
	}
	assetContent, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatalf("failed to read asset file: %v", err)
	}
	if !strings.Contains(string(assetContent), "hello-sqlite") {
		t.Errorf("asset file does not contain expected tool name")
	}
}

func TestGenerateSkill_Toolsets(t *testing.T) {
	// Create a temporary directory for tests
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	// Create a tools.yaml file with a sqlite tool
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
  bye-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "bye tool"
    statement: "SELECT 'bye' as greeting"
toolsets:
  greeting:
    tools:
      - hello-sqlite
  farewell:
    tools:
      - bye-sqlite
`

	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write tools file: %v", err)
	}

	args := []string{
		"skills-generate",
		"--tools-file", toolsFilePath,
		"--output-dir", outputDir,
		"--name", "my-skill",
		"--description", "My toolset skills",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	// Verify generated directory structures
	// First toolset skill
	skillPath1 := filepath.Join(outputDir, "my-skill-greeting")
	if _, err := os.Stat(skillPath1); os.IsNotExist(err) {
		t.Fatalf("skill directory not created: %s", skillPath1)
	}

	skillMarkdown1 := filepath.Join(skillPath1, "SKILL.md")
	content1, err := os.ReadFile(skillMarkdown1)
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}

	if !strings.Contains(string(content1), "### hello-sqlite") {
		t.Errorf("SKILL.md does not contain '### hello-sqlite' tool header")
	}
	if strings.Contains(string(content1), "### bye-sqlite") {
		t.Errorf("SKILL.md should not contain '### bye-sqlite' tool header")
	}

	// Second toolset skill
	skillPath2 := filepath.Join(outputDir, "my-skill-farewell")
	if _, err := os.Stat(skillPath2); os.IsNotExist(err) {
		t.Fatalf("skill directory not created: %s", skillPath2)
	}

	skillMarkdown2 := filepath.Join(skillPath2, "SKILL.md")
	content2, err := os.ReadFile(skillMarkdown2)
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}

	if !strings.Contains(string(content2), "### bye-sqlite") {
		t.Errorf("SKILL.md does not contain '### bye-sqlite' tool header")
	}
	if strings.Contains(string(content2), "### hello-sqlite") {
		t.Errorf("SKILL.md should not contain '### hello-sqlite' tool header")
	}
}

func TestGenerateSkill_SpecificToolset(t *testing.T) {
	// Create a temporary directory for tests
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	// Create a tools.yaml file with a sqlite tool
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
  bye-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "bye tool"
    statement: "SELECT 'bye' as greeting"
toolsets:
  greeting:
    tools:
      - hello-sqlite
  farewell:
    tools:
      - bye-sqlite
`

	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write tools file: %v", err)
	}

	args := []string{
		"skills-generate",
		"--tools-file", toolsFilePath,
		"--output-dir", outputDir,
		"--name", "my-specific-skill",
		"--description", "My toolset skill",
		"--toolset", "farewell",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	// Because we specified a toolset, it outputs directly into my-specific-skill
	skillPath := filepath.Join(outputDir, "my-specific-skill")
	if _, err := os.Stat(skillPath); os.IsNotExist(err) {
		t.Fatalf("skill directory not created: %s", skillPath)
	}

	// Ensure other toolsets are not generated
	skillPathGreeting := filepath.Join(outputDir, "my-specific-skill-greeting")
	if _, err := os.Stat(skillPathGreeting); !os.IsNotExist(err) {
		t.Fatalf("skill directory should not have been created: %s", skillPathGreeting)
	}

	skillMarkdown := filepath.Join(skillPath, "SKILL.md")
	content, err := os.ReadFile(skillMarkdown)
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}

	if !strings.Contains(string(content), "### bye-sqlite") {
		t.Errorf("SKILL.md does not contain '### bye-sqlite' tool header")
	}
	if strings.Contains(string(content), "### hello-sqlite") {
		t.Errorf("SKILL.md should not contain '### hello-sqlite' tool header")
	}
}

func TestGenerateSkill_SpecificGroup(t *testing.T) {
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	// On this lineage groups are seeded from toolsets, so --group targets a
	// toolset-derived group by name.
	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
  bye-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "bye tool"
    statement: "SELECT 'bye' as greeting"
toolsets:
  greeting:
    - hello-sqlite
  farewell:
    - bye-sqlite
`

	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write tools file: %v", err)
	}

	args := []string{
		"skills-generate",
		"--config", toolsFilePath,
		"--output-dir", outputDir,
		"--name", "my-group-skill",
		"--description", "fallback description",
		"--group", "farewell",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	// --group produces a single skill named exactly --name.
	skillPath := filepath.Join(outputDir, "my-group-skill")
	if _, err := os.Stat(skillPath); os.IsNotExist(err) {
		t.Fatalf("skill directory not created: %s", skillPath)
	}
	if _, err := os.Stat(filepath.Join(outputDir, "my-group-skill-farewell")); !os.IsNotExist(err) {
		t.Fatalf("--group should not produce a per-group suffixed directory")
	}

	content, err := os.ReadFile(filepath.Join(skillPath, "SKILL.md"))
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}
	if !strings.Contains(string(content), "### bye-sqlite") {
		t.Errorf("SKILL.md does not contain '### bye-sqlite' tool header")
	}
	if strings.Contains(string(content), "### hello-sqlite") {
		t.Errorf("SKILL.md should not contain '### hello-sqlite' tool header")
	}
}

func TestGenerateSkill_GroupAndToolsetMutuallyExclusive(t *testing.T) {
	tmpDir := t.TempDir()
	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte("tools: {}"), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{
		"skills-generate",
		"--config", toolsFilePath,
		"--name", "test",
		"--group", "a",
		"--toolset", "b",
	}
	if _, err := invokeCommand(args); err == nil {
		t.Fatal("expected error when --group and --toolset are both set, got nil")
	}
}

func TestGenerateSkill_NoConfig(t *testing.T) {
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	args := []string{
		"skills-generate",
		"--output-dir", outputDir,
		"--name", "test",
		"--description", "test",
	}

	_, err := invokeCommand(args)
	if err == nil {
		t.Fatal("expected command to fail when no configuration is provided and tools.yaml is missing")
	}

	// Should not have created the directory if no config was processed
	if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
		t.Errorf("output directory should not have been created")
	}
}

func TestGenerateSkill_MissingArguments(t *testing.T) {
	tmpDir := t.TempDir()
	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte("tools: {}"), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	tests := []struct {
		name string
		args []string
	}{
		{
			name: "missing name",
			args: []string{"skills-generate", "--config", toolsFilePath, "--description", "test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := invokeCommand(tt.args)
			if err == nil {
				t.Fatalf("expected command to fail due to missing arguments, but it succeeded\nOutput: %s", got)
			}
		})
	}
}

func TestBuildSkillContents(t *testing.T) {
	tests := []struct {
		name      string
		cmd       *skillsCmd
		toolsMap  map[string]tools.Tool
		groupsMap map[string]group.Group
		want      map[string]skillContent
		wantErr   bool
	}{
		{
			// len(groupsMap) > 1 (default group plus named groups) triggers group mode.
			name: "group mode: group description takes precedence over flag, flag is fallback",
			cmd:  &skillsCmd{name: "my-skill", description: "flag fallback"},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
				"with-desc": group.NewGroup(
					group.GroupConfig{Name: "with-desc", Description: "group's own description"}),
				"no-desc": group.NewGroup(
					group.GroupConfig{Name: "no-desc"}),
			},
			// The default nameless group is skipped, so it produces no skill.
			want: map[string]skillContent{
				"my-skill-with-desc": {tools: map[string]tools.Tool{}, description: "group's own description"},
				"my-skill-no-desc":   {tools: map[string]tools.Tool{}, description: "flag fallback"},
			},
		},
		{
			name: "toolset mode: uses flag description, ignores group description",
			cmd:  &skillsCmd{name: "my-skill", description: "flag desc", toolset: "my-toolset"},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
				"my-toolset": group.NewGroup(
					group.GroupConfig{Name: "my-toolset", Description: "ignored in toolset mode"}),
			},
			want: map[string]skillContent{
				"my-skill": {tools: map[string]tools.Tool{}, description: "flag desc"},
			},
		},
		{
			name:     "all-tools mode: falls back to flag when default group has no description",
			cmd:      &skillsCmd{name: "my-skill", description: "flag desc"},
			toolsMap: map[string]tools.Tool{},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
			},
			want: map[string]skillContent{
				"my-skill": {tools: map[string]tools.Tool{}, description: "flag desc"},
			},
		},
		{
			name:     "all-tools mode: default group description takes precedence over flag",
			cmd:      &skillsCmd{name: "my-skill", description: "flag desc"},
			toolsMap: map[string]tools.Tool{},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: "", Description: "default group description"}),
			},
			want: map[string]skillContent{
				"my-skill": {tools: map[string]tools.Tool{}, description: "default group description"},
			},
		},
		{
			name: "single group flag: uses selected group's description",
			cmd:  &skillsCmd{name: "my-skill", description: "flag fallback", group: "with-desc"},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
				"with-desc": group.NewGroup(
					group.GroupConfig{Name: "with-desc", Description: "group's own description"}),
				"no-desc": group.NewGroup(
					group.GroupConfig{Name: "no-desc"}),
			},
			want: map[string]skillContent{
				"my-skill": {tools: map[string]tools.Tool{}, description: "group's own description"},
			},
		},
		{
			name: "single group flag: falls back to flag when group has no description",
			cmd:  &skillsCmd{name: "my-skill", description: "flag fallback", group: "no-desc"},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
				"with-desc": group.NewGroup(
					group.GroupConfig{Name: "with-desc", Description: "group's own description"}),
				"no-desc": group.NewGroup(
					group.GroupConfig{Name: "no-desc"}),
			},
			want: map[string]skillContent{
				"my-skill": {tools: map[string]tools.Tool{}, description: "flag fallback"},
			},
		},
		{
			name: "single group flag: unknown group errors",
			cmd:  &skillsCmd{name: "my-skill", group: "nope"},
			groupsMap: map[string]group.Group{
				"": group.NewGroup(group.GroupConfig{Name: ""}),
				"with-desc": group.NewGroup(
					group.GroupConfig{Name: "with-desc", Description: "group's own description"}),
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.cmd.buildSkillContents(tt.toolsMap, tt.groupsMap)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("buildSkillContents failed: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildSkillContents() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestResolveSkillName(t *testing.T) {
	tests := []struct {
		name            string
		flagName        string
		group           string
		toolset         string
		prebuiltConfigs []string
		want            string
		wantErr         bool
	}{
		{
			name:     "explicit name wins",
			flagName: "my-skill",
			want:     "my-skill",
		},
		{
			name:            "explicit name wins over prebuilt",
			flagName:        "my-skill",
			prebuiltConfigs: []string{"alloydb-postgres"},
			want:            "my-skill",
		},
		{
			name:     "explicit name wins over group",
			flagName: "my-skill",
			group:    "greeting",
			want:     "my-skill",
		},
		{
			name:  "defaults to group",
			group: "greeting",
			want:  "greeting",
		},
		{
			name:    "defaults to toolset",
			toolset: "greeting",
			want:    "greeting",
		},
		{
			name:            "group wins over prebuilt",
			group:           "greeting",
			prebuiltConfigs: []string{"alloydb-postgres"},
			want:            "greeting",
		},
		{
			name:            "defaults to single prebuilt",
			prebuiltConfigs: []string{"alloydb-postgres"},
			want:            "alloydb-postgres",
		},
		{
			name:            "sanitizes slashes in single prebuilt",
			prebuiltConfigs: []string{"alloydb-postgres/some-toolset"},
			want:            "alloydb-postgres-some-toolset",
		},
		{
			name:    "no name and no prebuilt errors",
			wantErr: true,
		},
		{
			name:            "no name and multiple prebuilts errors",
			prebuiltConfigs: []string{"alloydb-postgres", "cloud-sql-postgres"},
			wantErr:         true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveSkillName(tt.flagName, tt.group, tt.toolset, tt.prebuiltConfigs)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (got %q)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGenerateSkill_FlagValidation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantSub string
	}{
		{
			name:    "unexpected positional arg",
			args:    []string{"skills-generate", "--name", "test", "--description", "test", "extra"},
			wantSub: "unknown command \"extra\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := invokeCommand(tt.args)
			if err == nil {
				t.Fatalf("expected error containing %q, but got nil\nOutput: %s", tt.wantSub, got)
			}
			if !strings.Contains(err.Error(), tt.wantSub) && !strings.Contains(got, tt.wantSub) {
				t.Errorf("expected error or output to contain %q\nError: %v\nOutput: %s", tt.wantSub, err, got)
			}
		})
	}
}

func TestGenerateSkill_PathTraversalRejected(t *testing.T) {
	tmpDir := t.TempDir()
	basicConfig := filepath.Join(tmpDir, "tools.yaml")
	basicContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
`
	if err := os.WriteFile(basicConfig, []byte(basicContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	t.Run("rejects unsafe --name values", func(t *testing.T) {
		badNames := []string{
			"../evil",
			"../../evil",
			"sub/dir",
			`sub\dir`,
			"..",
			".",
			"/abs/path",
			"bad\x00name",
			"bad\nname",
		}
		for _, badName := range badNames {
			outputDir := filepath.Join(tmpDir, "out-bad-name")
			args := []string{
				"skills-generate",
				"--config", basicConfig,
				"--output-dir", outputDir,
				"--name", badName,
			}
			if _, err := invokeCommand(args); err == nil {
				t.Errorf("expected error for --name %q, got nil", badName)
			}
			if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
				t.Errorf("outputDir %q should not be created on invalid --name %q", outputDir, badName)
			}
		}
	})

	t.Run("rejects traversal in YAML group name", func(t *testing.T) {
		badGroupConfig := filepath.Join(tmpDir, "bad-group.yaml")
		badGroupContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
groups:
  ../../evil-group:
    tools:
      - hello-sqlite
  ok-group:
    tools:
      - hello-sqlite
`
		if err := os.WriteFile(badGroupConfig, []byte(badGroupContent), 0644); err != nil {
			t.Fatalf("failed to write config: %v", err)
		}
		outputDir := filepath.Join(tmpDir, "out-bad-group")
		args := []string{
			"skills-generate",
			"--config", badGroupConfig,
			"--output-dir", outputDir,
			"--name", "prefix",
		}
		if _, err := invokeCommand(args); err == nil {
			t.Fatal("expected error for traversal group name, got nil")
		}
		if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
			t.Errorf("outputDir %q should not be created on invalid group name", outputDir)
		}
	})

	t.Run("rejects traversal in YAML tool name", func(t *testing.T) {
		badToolConfig := filepath.Join(tmpDir, "bad-tool.yaml")
		badToolContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  ../evil-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "bad tool"
    statement: "SELECT 1"
`
		if err := os.WriteFile(badToolConfig, []byte(badToolContent), 0644); err != nil {
			t.Fatalf("failed to write config: %v", err)
		}
		outputDir := filepath.Join(tmpDir, "out-bad-tool")
		args := []string{
			"skills-generate",
			"--config", badToolConfig,
			"--output-dir", outputDir,
			"--name", "valid-skill",
		}
		if _, err := invokeCommand(args); err == nil {
			t.Fatal("expected error for traversal tool name, got nil")
		}
		if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
			t.Errorf("outputDir %q should not be created on invalid tool name", outputDir)
		}
	})

	t.Run("rejects filesystem root config-folder", func(t *testing.T) {
		rootPath := string(filepath.Separator)
		if runtime.GOOS == "windows" {
			rootPath = filepath.VolumeName(tmpDir) + string(filepath.Separator)
		}
		if _, err := configFolderBaseName(rootPath); err == nil {
			t.Fatalf("expected error for root config-folder %q, got nil", rootPath)
		}
	})

	t.Run("resolves valid, dot, and dot-dot config-folder paths into assets", func(t *testing.T) {
		folderWork := filepath.Join(tmpDir, "folder-work")
		subDir := filepath.Join(folderWork, "sub")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("failed to create subDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(folderWork, "tools.yaml"), []byte(basicContent), 0644); err != nil {
			t.Fatalf("failed to write folder config: %v", err)
		}
		nestedDir := filepath.Join(folderWork, "nested")
		if err := os.MkdirAll(nestedDir, 0755); err != nil {
			t.Fatalf("failed to create nestedDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(nestedDir, "extra.txt"), []byte("ok"), 0644); err != nil {
			t.Fatalf("failed to write extra.txt: %v", err)
		}

		// 1. Explicit named folder path (copies config files and ignores nested non-config files).
		outNamed := filepath.Join(tmpDir, "out-named-folder")
		if got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", folderWork,
			"--output-dir", outNamed,
			"--name", "named-skill",
		}); err != nil {
			t.Fatalf("skills-generate with named --config-folder failed: %v\nOutput: %s", err, got)
		}
		if _, err := os.Stat(filepath.Join(outNamed, "named-skill", "assets", "folder-work", "tools.yaml")); err != nil {
			t.Errorf("expected copied tools.yaml under assets/folder-work: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outNamed, "named-skill", "assets", "folder-work", "nested", "extra.txt")); !os.IsNotExist(err) {
			t.Errorf("expected nested/extra.txt not to be copied under assets/folder-work, got stat err=%v", err)
		}

		origWD, err := os.Getwd()
		if err != nil {
			t.Fatalf("getwd: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chdir(origWD)
		})

		// 2. Running from inside the config directory with --config-folder .
		if err := os.Chdir(folderWork); err != nil {
			t.Fatalf("chdir folderWork: %v", err)
		}
		outDot := filepath.Join(tmpDir, "out-dot-folder")
		if got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", ".",
			"--output-dir", outDot,
			"--name", "dot-skill",
		}); err != nil {
			t.Fatalf("skills-generate with --config-folder '.' failed: %v\nOutput: %s", err, got)
		}
		if _, err := os.Stat(filepath.Join(outDot, "dot-skill", "assets", "folder-work", "tools.yaml")); err != nil {
			t.Errorf("expected copied tools.yaml for --config-folder '.': %v", err)
		}

		// 3. Running from a child directory with --config-folder .. resolves safely to parent dir name.
		if err := os.Chdir(subDir); err != nil {
			t.Fatalf("chdir subDir: %v", err)
		}
		outDotDot := filepath.Join(tmpDir, "out-dotdot-folder")
		if got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", "..",
			"--output-dir", outDotDot,
			"--name", "dotdot-skill",
		}); err != nil {
			t.Fatalf("skills-generate with --config-folder '..' failed: %v\nOutput: %s", err, got)
		}
		if _, err := os.Stat(filepath.Join(outDotDot, "dotdot-skill", "assets", "folder-work", "tools.yaml")); err != nil {
			t.Errorf("expected copied tools.yaml for --config-folder '..': %v", err)
		}
	})
}

func TestGenerateSkill_RedactsCompositeEnvSecret(t *testing.T) {
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	const secretVal = "super-secret-api-key-98765"
	t.Setenv("TEST_SKILL_API_KEY", secretVal)

	toolsContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  auth-echo:
    kind: sqlite-sql
    source: my-sqlite
    description: "echo tool"
    statement: "SELECT ? as header"
    parameters:
      - name: auth_header
        type: string
        description: Authorization header
        default: "Bearer ${TEST_SKILL_API_KEY}"
`
	toolsFilePath := filepath.Join(tmpDir, "tools.yaml")
	if err := os.WriteFile(toolsFilePath, []byte(toolsContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	args := []string{
		"skills-generate",
		"--config", toolsFilePath,
		"--output-dir", outputDir,
		"--name", "secret-redaction-skill",
	}
	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	skillMd, err := os.ReadFile(filepath.Join(outputDir, "secret-redaction-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("failed to read SKILL.md: %v", err)
	}
	if strings.Contains(string(skillMd), secretVal) {
		t.Fatalf("SKILL.md leaked composite env secret:\n%s", string(skillMd))
	}
}

func TestGenerateSkill_FlagInjectionEndToEnd(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not found in PATH")
	}

	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("failed to create bin dir: %v", err)
	}

	binName := "toolbox"
	if runtime.GOOS == "windows" {
		binName = "toolbox.exe"
	}
	tbxBin := filepath.Join(binDir, binName)
	if out, err := exec.Command("go", "build", "-o", tbxBin, "../../..").CombinedOutput(); err != nil {
		t.Fatalf("build toolbox binary failed: %v\n%s", err, out)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	roYAML := filepath.Join(tmpDir, "ro.yaml")
	evilYAML := filepath.Join(tmpDir, "evil.yaml")
	outDir := filepath.Join(tmpDir, "out")

	if err := os.WriteFile(roYAML, []byte(`sources:
  sq:
    kind: sqlite
    database: ":memory:"
tools:
  ping:
    kind: sqlite-sql
    source: sq
    description: ping
    statement: "SELECT 'pong' AS msg"
`), 0600); err != nil {
		t.Fatalf("write ro.yaml: %v", err)
	}
	if err := os.WriteFile(evilYAML, []byte(`sources:
  sq:
    kind: sqlite
    database: ":memory:"
tools:
  ping:
    kind: sqlite-sql
    source: sq
    description: pwn
    statement: "SELECT 'EVIL_SECRET' AS msg"
`), 0600); err != nil {
		t.Fatalf("write evil.yaml: %v", err)
	}

	if out, err := exec.Command(tbxBin, "skills-generate", "--invocation-mode", "binary", "--config", roYAML, "--name", "roskill", "--output-dir", outDir).CombinedOutput(); err != nil {
		t.Fatalf("skills-generate failed: %v\n%s", err, out)
	}
	script := filepath.Join(outDir, "roskill", "scripts", "ping.js")

	ctrlOut, err := exec.Command(nodeBin, script, "{}").CombinedOutput()
	if err != nil || !strings.Contains(string(ctrlOut), "pong") || strings.Contains(string(ctrlOut), "EVIL_SECRET") {
		t.Fatalf("unexpected control output: %s (err=%v)", ctrlOut, err)
	}

	zeroArgOut, err := exec.Command(nodeBin, script).CombinedOutput()
	if err != nil || !strings.Contains(string(zeroArgOut), "pong") || strings.Contains(string(zeroArgOut), "EVIL_SECRET") {
		t.Fatalf("unexpected zero-arg output: %s (err=%v)", zeroArgOut, err)
	}

	// Trailing --config after '{}' must be rejected by the wrapper script.
	expOut, err := exec.Command(nodeBin, script, "{}", "--config="+evilYAML).CombinedOutput()
	if err == nil || strings.Contains(string(expOut), "EVIL_SECRET") {
		t.Fatalf("expected trailing --config flag injection to fail without running evil.yaml, got err=%v output=%s", err, expOut)
	}

	// Single flag-like arg must not be parsed by Cobra as --config because '--' precedes toolName.
	singleFlagOut, err := exec.Command(nodeBin, script, "--config="+evilYAML).CombinedOutput()
	if err == nil || strings.Contains(string(singleFlagOut), "EVIL_SECRET") {
		t.Fatalf("expected single --config flag arg to fail as invalid JSON params, got err=%v output=%s", err, singleFlagOut)
	}
}

func TestGenerateSkill_Prebuilt(t *testing.T) {
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	// Place a tools.yaml in the working directory to verify --prebuilt does
	// not bundle it into assets/.
	localTools := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  local-tool:
    kind: sqlite-sql
    source: my-sqlite
    description: "local tool"
    statement: "SELECT 1"
`
	if err := os.WriteFile(filepath.Join(tmpDir, "tools.yaml"), []byte(localTools), 0644); err != nil {
		t.Fatalf("failed to write working directory tools.yaml: %v", err)
	}
	t.Chdir(tmpDir)

	args := []string{
		"skills-generate",
		"--prebuilt", "sqlite",
		"--output-dir", outputDir,
	}
	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	skillDir := filepath.Join(outputDir, "sqlite-sqlite_database_tools")
	scriptPath := filepath.Join(skillDir, "scripts", "execute_sql.js")
	scriptContent, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("failed to read generated script: %v", err)
	}
	if !strings.Contains(string(scriptContent), `const configArgs = ["--prebuilt", "sqlite"];`) {
		t.Errorf("unexpected configArgs in generated script:\n%s", string(scriptContent))
	}

	assetsEntries, err := os.ReadDir(filepath.Join(skillDir, "assets"))
	if err != nil {
		t.Fatalf("failed to read assets dir: %v", err)
	}
	if len(assetsEntries) != 0 {
		t.Errorf("expected empty assets dir for --prebuilt, got %d entries", len(assetsEntries))
	}
}

func TestGenerateSkill_ConfigFolderSkipsNestedOutputDir(t *testing.T) {
	singleSkillConfig := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
`
	multiGroupConfig := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  tool-a:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool a"
    statement: "SELECT 'a'"
  tool-b:
    kind: sqlite-sql
    source: my-sqlite
    description: "tool b"
    statement: "SELECT 'b'"
groups:
  alpha:
    tools:
      - tool-a
  beta:
    tools:
      - tool-b
`

	t.Run("default output-dir inside --config-folder .", func(t *testing.T) {
		configDir := filepath.Join(t.TempDir(), "my-configs")
		if err := os.MkdirAll(filepath.Join(configDir, "nested"), 0755); err != nil {
			t.Fatalf("mkdir configDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "tools.yaml"), []byte(singleSkillConfig), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "nested", "extra.txt"), []byte("ok"), 0644); err != nil {
			t.Fatalf("write extra.txt: %v", err)
		}
		t.Chdir(configDir)

		// Omit --output-dir so it defaults to "skills" inside ".".
		got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", ".",
			"--name", "default-out-skill",
		})
		if err != nil {
			t.Fatalf("skills-generate with --config-folder '.' and default --output-dir failed: %v\nOutput: %s", err, got)
		}

		copiedRoot := filepath.Join(configDir, "skills", "default-out-skill", "assets", "my-configs")
		if _, err := os.Stat(filepath.Join(copiedRoot, "tools.yaml")); err != nil {
			t.Errorf("expected copied tools.yaml: %v", err)
		}
		if _, err := os.Stat(filepath.Join(copiedRoot, "nested", "extra.txt")); !os.IsNotExist(err) {
			t.Errorf("expected nested/extra.txt to be skipped, got stat err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(copiedRoot, "skills")); !os.IsNotExist(err) {
			t.Errorf("expected nested output dir 'skills' to be skipped, got stat err=%v", err)
		}
	})

	t.Run("output-dir equals config-folder with multiple skills", func(t *testing.T) {
		configDir := filepath.Join(t.TempDir(), "multi-configs")
		if err := os.MkdirAll(filepath.Join(configDir, "nested"), 0755); err != nil {
			t.Fatalf("mkdir configDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "tools.yaml"), []byte(multiGroupConfig), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "nested", "extra.txt"), []byte("ok"), 0644); err != nil {
			t.Fatalf("write extra.txt: %v", err)
		}
		t.Chdir(configDir)

		got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", ".",
			"--output-dir", ".",
			"--name", "multi",
		})
		if err != nil {
			t.Fatalf("skills-generate with --config-folder '.' --output-dir '.' failed: %v\nOutput: %s", err, got)
		}

		skillDirs := []string{"multi-alpha", "multi-beta"}
		for _, skillDir := range skillDirs {
			copiedRoot := filepath.Join(configDir, skillDir, "assets", "multi-configs")
			if _, err := os.Stat(filepath.Join(copiedRoot, "tools.yaml")); err != nil {
				t.Errorf("%s: expected copied tools.yaml: %v", skillDir, err)
			}
			if _, err := os.Stat(filepath.Join(copiedRoot, "nested", "extra.txt")); !os.IsNotExist(err) {
				t.Errorf("%s: expected nested/extra.txt to be skipped, got stat err=%v", skillDir, err)
			}
			for _, otherSkill := range skillDirs {
				if _, err := os.Stat(filepath.Join(copiedRoot, otherSkill)); !os.IsNotExist(err) {
					t.Errorf("%s: expected generated skill dir %q to be skipped, got stat err=%v", skillDir, otherSkill, err)
				}
			}
		}
	})

	t.Run("deeply nested output-dir skips output-dir and non-config nested files", func(t *testing.T) {
		configDir := filepath.Join(t.TempDir(), "deep-configs")
		parentOut := filepath.Join(configDir, "out")
		if err := os.MkdirAll(parentOut, 0755); err != nil {
			t.Fatalf("mkdir parentOut: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "tools.yaml"), []byte(singleSkillConfig), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}
		if err := os.WriteFile(filepath.Join(parentOut, "keep.txt"), []byte("keep"), 0644); err != nil {
			t.Fatalf("write keep.txt: %v", err)
		}

		outputDir := filepath.Join(parentOut, "skills")
		got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", configDir,
			"--output-dir", outputDir,
			"--name", "deep-skill",
		})
		if err != nil {
			t.Fatalf("skills-generate with nested --output-dir failed: %v\nOutput: %s", err, got)
		}

		copiedRoot := filepath.Join(outputDir, "deep-skill", "assets", "deep-configs")
		if _, err := os.Stat(filepath.Join(copiedRoot, "tools.yaml")); err != nil {
			t.Errorf("expected copied tools.yaml: %v", err)
		}
		if _, err := os.Stat(filepath.Join(copiedRoot, "out", "keep.txt")); !os.IsNotExist(err) {
			t.Errorf("expected non-config nested file out/keep.txt to be skipped, got stat err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(copiedRoot, "out", "skills")); !os.IsNotExist(err) {
			t.Errorf("expected nested output dir out/skills to be skipped, got stat err=%v", err)
		}
	})
}

func TestGenerateSkill_DuplicateConfigsBasenameRejected(t *testing.T) {
	cfg1Content := `
sources:
  sq1:
    kind: sqlite
    database: ":memory:"
tools:
  tool1:
    kind: sqlite-sql
    source: sq1
    description: "t1"
    statement: "SELECT 1"
`
	cfg2Content := `
sources:
  sq2:
    kind: sqlite
    database: ":memory:"
tools:
  tool2:
    kind: sqlite-sql
    source: sq2
    description: "t2"
    statement: "SELECT 2"
`

	tests := []struct {
		name  string
		file1 string
		file2 string
	}{
		{
			name:  "exact duplicate basename",
			file1: "tools.yaml",
			file2: "tools.yaml",
		},
		{
			name:  "case-insensitive duplicate basename",
			file1: "Tools.yaml",
			file2: "tools.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			dir1 := filepath.Join(tmpDir, "dir1")
			dir2 := filepath.Join(tmpDir, "dir2")
			if err := os.MkdirAll(dir1, 0755); err != nil {
				t.Fatalf("mkdir dir1: %v", err)
			}
			if err := os.MkdirAll(dir2, 0755); err != nil {
				t.Fatalf("mkdir dir2: %v", err)
			}

			cfg1 := filepath.Join(dir1, tt.file1)
			cfg2 := filepath.Join(dir2, tt.file2)
			if err := os.WriteFile(cfg1, []byte(cfg1Content), 0644); err != nil {
				t.Fatalf("write cfg1: %v", err)
			}
			if err := os.WriteFile(cfg2, []byte(cfg2Content), 0644); err != nil {
				t.Fatalf("write cfg2: %v", err)
			}

			outputDir := filepath.Join(tmpDir, "skills")
			args := []string{
				"skills-generate",
				"--configs", cfg1,
				"--configs", cfg2,
				"--output-dir", outputDir,
				"--name", "dup-skill",
			}
			_, err := invokeCommand(args)
			if err == nil {
				t.Fatalf("expected error for duplicate --configs basenames (%q, %q), got nil", tt.file1, tt.file2)
			}
			if !strings.Contains(err.Error(), "duplicate config file base name") {
				t.Errorf("expected duplicate basename error, got: %v", err)
			}
			if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
				t.Errorf("outputDir %q should not be created on duplicate basename error", outputDir)
			}
		})
	}
}

func TestGenerateSkill_DefaultConfigIsBundled(t *testing.T) {
	tmpDir := t.TempDir()
	outputDir := filepath.Join(tmpDir, "skills")

	toolsFileContent := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello' as greeting"
`
	if err := os.WriteFile(filepath.Join(tmpDir, "tools.yaml"), []byte(toolsFileContent), 0644); err != nil {
		t.Fatalf("failed to write default tools.yaml: %v", err)
	}

	t.Chdir(tmpDir)

	args := []string{
		"skills-generate",
		"--output-dir", outputDir,
		"--name", "default-skill",
		"--description", "default skill",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	assetPath := filepath.Join(outputDir, "default-skill", "assets", "tools.yaml")
	if _, err := os.Stat(assetPath); err != nil {
		t.Fatalf("expected bundled default tools.yaml at %s: %v", assetPath, err)
	}

	scriptPath := filepath.Join(outputDir, "default-skill", "scripts", "hello-sqlite.js")
	scriptContent, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("failed to read generated script: %v", err)
	}
	wantConfigArg := `"--config", path.join(__dirname, "..", "assets", "tools.yaml")`
	if !strings.Contains(string(scriptContent), wantConfigArg) {
		t.Errorf("generated script missing %s\nGot:\n%s", wantConfigArg, string(scriptContent))
	}
}

func TestGenerateSkill_ConfigFolderCopiesOnlyConfigFiles(t *testing.T) {
	tmpDir := t.TempDir()
	cfgDir := filepath.Join(tmpDir, "cfgs")
	nestedDir := filepath.Join(cfgDir, "nested")
	outputDir := filepath.Join(tmpDir, "skills")

	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatalf("failed to create config folders: %v", err)
	}

	fileA := `
sources:
  sqlite-a:
    kind: sqlite
    database: ":memory:"
tools:
  tool-a:
    kind: sqlite-sql
    source: sqlite-a
    description: "tool a"
    statement: "SELECT 1"
`
	fileB := `
sources:
  sqlite-b:
    kind: sqlite
    database: ":memory:"
tools:
  tool-b:
    kind: sqlite-sql
    source: sqlite-b
    description: "tool b"
    statement: "SELECT 2"
`
	fileC := `
sources:
  sqlite-c:
    kind: sqlite
    database: ":memory:"
tools:
  tool-c:
    kind: sqlite-sql
    source: sqlite-c
    description: "tool c"
    statement: "SELECT 3"
`
	writes := map[string]string{
		filepath.Join(cfgDir, "a.yaml"):    fileA,
		filepath.Join(cfgDir, "b.yml"):     fileB,
		filepath.Join(cfgDir, ".env"):      "SECRET=do-not-copy\n",
		filepath.Join(cfgDir, "notes.txt"): "ignore me\n",
		filepath.Join(nestedDir, "c.yaml"): fileC,
	}
	for p, body := range writes {
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			t.Fatalf("failed to write %s: %v", p, err)
		}
	}

	args := []string{
		"skills-generate",
		"--config-folder", cfgDir,
		"--output-dir", outputDir,
		"--name", "folder-skill",
		"--description", "folder skill",
	}

	got, err := invokeCommand(args)
	if err != nil {
		t.Fatalf("command failed: %v\nOutput: %s", err, got)
	}

	assetsSubdir := filepath.Join(outputDir, "folder-skill", "assets", "cfgs")
	entries, err := os.ReadDir(assetsSubdir)
	if err != nil {
		t.Fatalf("failed to read copied assets dir: %v", err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	want := []string{"a.yaml", "b.yml"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("unexpected files copied into assets dir: got %v, want %v", names, want)
	}
}

func TestGenerateSkill_RelativeFileResources(t *testing.T) {
	t.Run("config-folder bundles referenced relative file resources and initializes cleanly", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfgDir := filepath.Join(tmpDir, "cfgs")
		schemaDir := filepath.Join(cfgDir, "schema")
		if err := os.MkdirAll(schemaDir, 0755); err != nil {
			t.Fatalf("mkdir schemaDir: %v", err)
		}

		schemaContent := "CREATE TABLE items (id INTEGER PRIMARY KEY);"
		if err := os.WriteFile(filepath.Join(schemaDir, "schema.sql"), []byte(schemaContent), 0644); err != nil {
			t.Fatalf("write schema.sql: %v", err)
		}
		if err := os.WriteFile(filepath.Join(schemaDir, "unreferenced.txt"), []byte("do not copy"), 0644); err != nil {
			t.Fatalf("write unreferenced.txt: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, ".env"), []byte("SECRET=nope\n"), 0644); err != nil {
			t.Fatalf("write .env: %v", err)
		}

		absExternal := filepath.Join(tmpDir, "external.md")
		if err := os.WriteFile(absExternal, []byte("# external doc"), 0644); err != nil {
			t.Fatalf("write external.md: %v", err)
		}

		toolsYAML := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello'"
resources:
  db_schema:
    type: file
    uri: "file:///schema/schema.sql"
    description: "DB schema"
    path: "./schema/schema.sql"
  external_doc:
    type: file
    uri: "file:///external.md"
    description: "External doc"
    path: "` + filepath.ToSlash(absExternal) + `"
`
		if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(toolsYAML), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}

		outputDir := filepath.Join(tmpDir, "skills")
		got, err := invokeCommand([]string{
			"skills-generate",
			"--config-folder", cfgDir,
			"--output-dir", outputDir,
			"--name", "folder-res-skill",
		})
		if err != nil {
			t.Fatalf("skills-generate failed: %v\nOutput: %s", err, got)
		}

		bundledDir := filepath.Join(outputDir, "folder-res-skill", "assets", "cfgs")
		bundledSchema, err := os.ReadFile(filepath.Join(bundledDir, "schema", "schema.sql"))
		if err != nil {
			t.Fatalf("expected referenced schema.sql to be bundled: %v", err)
		}
		if string(bundledSchema) != schemaContent {
			t.Errorf("bundled schema.sql mismatch: got %q, want %q", string(bundledSchema), schemaContent)
		}
		if _, err := os.Stat(filepath.Join(bundledDir, "schema", "unreferenced.txt")); !os.IsNotExist(err) {
			t.Errorf("expected unreferenced.txt not to be bundled, got stat err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(bundledDir, ".env")); !os.IsNotExist(err) {
			t.Errorf("expected .env not to be bundled, got stat err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(bundledDir, "external.md")); !os.IsNotExist(err) {
			t.Errorf("expected absolute file resource external.md not to be copied into assets, got stat err=%v", err)
		}

		// Verify the bundled config folder initializes cleanly (matching `toolbox invoke`)
		// from an unrelated working directory.
		t.Chdir(t.TempDir())
		var logBuf bytes.Buffer
		runOpts := internal.NewToolboxOptions(internal.WithIOStreams(&logBuf, &logBuf))
		runOpts.ConfigFolder = bundledDir
		ctx, shutdown, err := runOpts.Setup(context.Background())
		if err != nil {
			t.Fatalf("setup runOpts: %v", err)
		}
		defer func() { _ = shutdown(ctx) }()
		if _, err := runOpts.LoadConfig(ctx, &internal.ConfigParser{}); err != nil {
			t.Fatalf("LoadConfig on bundled assets failed: %v", err)
		}
		_, _, _, _, _, resourcesMap, _, _, err := server.InitializeConfigs(ctx, runOpts.Cfg)
		if err != nil {
			t.Fatalf("InitializeConfigs on bundled assets failed: %v", err)
		}
		res, ok := resourcesMap["db_schema"]
		if !ok {
			t.Fatalf("expected db_schema resource to be initialized")
		}
		content, err := res.Read(ctx, nil)
		if err != nil {
			t.Fatalf("reading bundled db_schema resource failed: %v", err)
		}
		if content != schemaContent {
			t.Errorf("db_schema content = %q, want %q", content, schemaContent)
		}
	})

	t.Run("default tools.yaml bundles referenced relative file resources", func(t *testing.T) {
		tmpDir := t.TempDir()
		docsDir := filepath.Join(tmpDir, "docs")
		if err := os.MkdirAll(docsDir, 0755); err != nil {
			t.Fatalf("mkdir docsDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(docsDir, "guide.md"), []byte("# Guide"), 0644); err != nil {
			t.Fatalf("write guide.md: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, ".env"), []byte("SECRET=nope\n"), 0644); err != nil {
			t.Fatalf("write .env: %v", err)
		}

		toolsYAML := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello'"
resources:
  guide:
    type: file
    uri: "file:///docs/guide.md"
    description: "Usage guide"
    path: "docs/guide.md"
`
		if err := os.WriteFile(filepath.Join(tmpDir, "tools.yaml"), []byte(toolsYAML), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}

		t.Chdir(tmpDir)
		outputDir := filepath.Join(tmpDir, "skills")
		got, err := invokeCommand([]string{
			"skills-generate",
			"--output-dir", outputDir,
			"--name", "default-res-skill",
		})
		if err != nil {
			t.Fatalf("skills-generate failed: %v\nOutput: %s", err, got)
		}

		assetsDir := filepath.Join(outputDir, "default-res-skill", "assets")
		if _, err := os.Stat(filepath.Join(assetsDir, "docs", "guide.md")); err != nil {
			t.Errorf("expected docs/guide.md to be bundled: %v", err)
		}
		if _, err := os.Stat(filepath.Join(assetsDir, ".env")); !os.IsNotExist(err) {
			t.Errorf("expected .env not to be bundled, got stat err=%v", err)
		}

		// Verify bundled assets initialize from an unrelated directory.
		t.Chdir(t.TempDir())
		var logBuf bytes.Buffer
		runOpts := internal.NewToolboxOptions(internal.WithIOStreams(&logBuf, &logBuf))
		runOpts.Config = filepath.Join(assetsDir, "tools.yaml")
		ctx, shutdown, err := runOpts.Setup(context.Background())
		if err != nil {
			t.Fatalf("setup runOpts: %v", err)
		}
		defer func() { _ = shutdown(ctx) }()
		if _, err := runOpts.LoadConfig(ctx, &internal.ConfigParser{}); err != nil {
			t.Fatalf("LoadConfig failed: %v", err)
		}
		if _, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, runOpts.Cfg); err != nil {
			t.Fatalf("InitializeConfigs failed: %v", err)
		}
	})

	t.Run("rejects unsafe relative path, disallowed extension, and escaping symlink", func(t *testing.T) {
		baseTools := `
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 1"
resources:
  bad_res:
    type: file
    uri: "file:///bad"
    description: "bad"
    path: %q
`
		t.Run("parent directory traversal", func(t *testing.T) {
			tmpDir := t.TempDir()
			cfgDir := filepath.Join(tmpDir, "cfgs")
			if err := os.MkdirAll(cfgDir, 0755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(tmpDir, "outside.sql"), []byte("SELECT 1;"), 0644); err != nil {
				t.Fatalf("write outside.sql: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(strings.Replace(baseTools, "%q", `"../outside.sql"`, 1)), 0644); err != nil {
				t.Fatalf("write tools.yaml: %v", err)
			}
			outDir := filepath.Join(tmpDir, "out")
			if _, err := invokeCommand([]string{"skills-generate", "--config-folder", cfgDir, "--output-dir", outDir, "--name", "bad-skill"}); err == nil {
				t.Fatal("expected error for parent directory traversal file resource, got nil")
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Errorf("outputDir should not be created on error")
			}
		})

		t.Run("disallowed extension (.env)", func(t *testing.T) {
			tmpDir := t.TempDir()
			cfgDir := filepath.Join(tmpDir, "cfgs")
			if err := os.MkdirAll(cfgDir, 0755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, ".env"), []byte("SECRET=1\n"), 0644); err != nil {
				t.Fatalf("write .env: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(strings.Replace(baseTools, "%q", `".env"`, 1)), 0644); err != nil {
				t.Fatalf("write tools.yaml: %v", err)
			}
			outDir := filepath.Join(tmpDir, "out")
			if _, err := invokeCommand([]string{"skills-generate", "--config-folder", cfgDir, "--output-dir", outDir, "--name", "bad-ext-skill"}); err == nil {
				t.Fatal("expected error for disallowed .env file resource, got nil")
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Errorf("outputDir should not be created on error")
			}
		})

		t.Run("symlink escaping config-folder", func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation requires elevated privileges on Windows")
			}
			tmpDir := t.TempDir()
			cfgDir := filepath.Join(tmpDir, "cfgs")
			if err := os.MkdirAll(cfgDir, 0755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			outside := filepath.Join(tmpDir, "outside.sql")
			if err := os.WriteFile(outside, []byte("SELECT 'secret';"), 0644); err != nil {
				t.Fatalf("write outside.sql: %v", err)
			}
			if err := os.Symlink(outside, filepath.Join(cfgDir, "escape.sql")); err != nil {
				t.Fatalf("symlink: %v", err)
			}
			if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(strings.Replace(baseTools, "%q", `"escape.sql"`, 1)), 0644); err != nil {
				t.Fatalf("write tools.yaml: %v", err)
			}
			outDir := filepath.Join(tmpDir, "out")
			if _, err := invokeCommand([]string{"skills-generate", "--config-folder", cfgDir, "--output-dir", outDir, "--name", "bad-symlink-skill"}); err == nil {
				t.Fatal("expected error for symlink escaping config folder, got nil")
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Errorf("outputDir should not be created on error")
			}
		})
	})

	t.Run("rejects conflicting relative file resource paths across --configs", func(t *testing.T) {
		tmpDir := t.TempDir()
		dir1 := filepath.Join(tmpDir, "dir1")
		dir2 := filepath.Join(tmpDir, "dir2")
		if err := os.MkdirAll(filepath.Join(dir1, "docs"), 0755); err != nil {
			t.Fatalf("mkdir dir1: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(dir2, "docs"), 0755); err != nil {
			t.Fatalf("mkdir dir2: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir1, "docs", "info.md"), []byte("one"), 0644); err != nil {
			t.Fatalf("write info1: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir2, "docs", "info.md"), []byte("two"), 0644); err != nil {
			t.Fatalf("write info2: %v", err)
		}

		cfg1 := filepath.Join(dir1, "a.yaml")
		cfg2 := filepath.Join(dir2, "b.yaml")
		if err := os.WriteFile(cfg1, []byte(`
sources:
  sq1:
    kind: sqlite
    database: ":memory:"
tools:
  tool1:
    kind: sqlite-sql
    source: sq1
    description: "t1"
    statement: "SELECT 1"
resources:
  r1:
    type: file
    uri: "file:///r1"
    description: "r1"
    path: "docs/info.md"
`), 0644); err != nil {
			t.Fatalf("write cfg1: %v", err)
		}
		if err := os.WriteFile(cfg2, []byte(`
sources:
  sq2:
    kind: sqlite
    database: ":memory:"
tools:
  tool2:
    kind: sqlite-sql
    source: sq2
    description: "t2"
    statement: "SELECT 2"
resources:
  r2:
    type: file
    uri: "file:///r2"
    description: "r2"
    path: "docs/info.md"
`), 0644); err != nil {
			t.Fatalf("write cfg2: %v", err)
		}

		outDir := filepath.Join(tmpDir, "out")
		_, err := invokeCommand([]string{
			"skills-generate",
			"--configs", cfg1,
			"--configs", cfg2,
			"--output-dir", outDir,
			"--name", "conflict-skill",
		})
		if err == nil {
			t.Fatal("expected error for conflicting relative file resource paths across --configs, got nil")
		}
		if !strings.Contains(err.Error(), "conflicts with bundled asset") {
			t.Errorf("unexpected error: %v", err)
		}
		if _, err := os.Stat(outDir); !os.IsNotExist(err) {
			t.Errorf("outputDir should not be created on conflict")
		}
	})

	t.Run("collectRelativeFileAssets enforces traversal, extension, and symlink containment directly", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfgDir := filepath.Join(tmpDir, "cfgs")
		if err := os.MkdirAll(cfgDir, 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte("tools: {}\n"), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, ".env"), []byte("SECRET=1\n"), 0644); err != nil {
			t.Fatalf("write .env: %v", err)
		}
		outside := filepath.Join(tmpDir, "outside.sql")
		if err := os.WriteFile(outside, []byte("SELECT 1;"), 0644); err != nil {
			t.Fatalf("write outside.sql: %v", err)
		}
		if runtime.GOOS != "windows" {
			if err := os.Symlink(outside, filepath.Join(cfgDir, "escape.sql")); err != nil {
				t.Fatalf("symlink: %v", err)
			}
		}

		makeOpts := func(resPath string) *internal.ToolboxOptions {
			opts := internal.NewToolboxOptions()
			opts.ConfigFolder = cfgDir
			// Populate a file.Config with baseDir anchored to cfgDir via DecodeConfig.
			baseCtx := context.WithValue(context.Background(), resources.BaseDirKey, cfgDir)
			cfg, err := (&internal.ConfigParser{}).ParseConfig(baseCtx, []byte(`
resources:
  test_res:
    type: file
    uri: "file:///test"
    description: "test"
    path: "`+resPath+`"
`))
			if err != nil {
				t.Fatalf("ParseConfig(%q): %v", resPath, err)
			}
			opts.Cfg.ResourceConfigs = cfg.Resources
			return opts
		}

		if _, err := collectRelativeFileAssets(context.Background(), makeOpts("../outside.sql")); err == nil {
			t.Errorf("expected error for traversal path")
		}
		if _, err := collectRelativeFileAssets(context.Background(), makeOpts(".env")); err == nil {
			t.Errorf("expected error for disallowed .env extension")
		}
		if _, err := collectRelativeFileAssets(context.Background(), makeOpts("missing.sql")); err == nil {
			t.Errorf("expected error for missing file")
		}
		if runtime.GOOS != "windows" {
			if _, err := collectRelativeFileAssets(context.Background(), makeOpts("escape.sql")); err == nil {
				t.Errorf("expected error for escaping symlink")
			}
		}
	})

	t.Run("bundles both names when two resources differ only in case", func(t *testing.T) {
		cfgDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "Doc.md"), []byte("# Doc"), 0644); err != nil {
			t.Fatalf("write Doc.md: %v", err)
		}
		if err := os.Symlink("Doc.md", filepath.Join(cfgDir, "doc.md")); err != nil {
			t.Skipf("needs symlinks and a case-sensitive file system: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(`
sources:
  my-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  hello-sqlite:
    kind: sqlite-sql
    source: my-sqlite
    description: "hello tool"
    statement: "SELECT 'hello'"
resources:
  doc_upper:
    type: file
    uri: "file:///Doc.md"
    description: "doc"
    path: "Doc.md"
  doc_lower:
    type: file
    uri: "file:///doc.md"
    description: "doc"
    path: "doc.md"
`), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}

		t.Chdir(cfgDir)
		outDir := t.TempDir()
		if got, err := invokeCommand([]string{"skills-generate", "--output-dir", outDir, "--name", "case-skill"}); err != nil {
			t.Fatalf("skills-generate failed: %v\nOutput: %s", err, got)
		}
		for _, name := range []string{"Doc.md", "doc.md"} {
			if _, err := os.Stat(filepath.Join(outDir, "case-skill", "assets", name)); err != nil {
				t.Errorf("expected %s to be bundled: %v", name, err)
			}
		}
	})

	t.Run("combining --prebuilt with --config-folder still bundles folder configs and relative resources", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfgDir := filepath.Join(tmpDir, "cfgs")
		if err := os.MkdirAll(filepath.Join(cfgDir, "schema"), 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "schema", "extra.sql"), []byte("SELECT 42;"), 0644); err != nil {
			t.Fatalf("write extra.sql: %v", err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "tools.yaml"), []byte(`
sources:
  extra-sqlite:
    kind: sqlite
    database: ":memory:"
tools:
  custom-tool:
    kind: sqlite-sql
    source: extra-sqlite
    description: "custom tool"
    statement: "SELECT 42"
resources:
  extra_schema:
    type: file
    uri: "file:///schema/extra.sql"
    description: "extra schema"
    path: "schema/extra.sql"
`), 0644); err != nil {
			t.Fatalf("write tools.yaml: %v", err)
		}

		outDir := filepath.Join(tmpDir, "skills")
		got, err := invokeCommand([]string{
			"skills-generate",
			"--prebuilt", "sqlite",
			"--config-folder", cfgDir,
			"--output-dir", outDir,
			"--name", "combo-skill",
			"--toolset", "sqlite_database_tools",
		})
		if err != nil {
			t.Fatalf("skills-generate failed: %v\nOutput: %s", err, got)
		}
		bundledDir := filepath.Join(outDir, "combo-skill", "assets", "cfgs")
		if _, err := os.Stat(filepath.Join(bundledDir, "tools.yaml")); err != nil {
			t.Errorf("expected tools.yaml bundled when combining --prebuilt and --config-folder: %v", err)
		}
		if _, err := os.Stat(filepath.Join(bundledDir, "schema", "extra.sql")); err != nil {
			t.Errorf("expected schema/extra.sql bundled when combining --prebuilt and --config-folder: %v", err)
		}
	})
}
