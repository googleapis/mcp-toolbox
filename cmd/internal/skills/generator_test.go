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
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"go.opentelemetry.io/otel/trace"
)

type MockToolConfig struct {
	Name       string                `yaml:"name"`
	Type       string                `yaml:"type"`
	Source     string                `yaml:"source"`
	Other      string                `yaml:"other"`
	Parameters parameters.Parameters `yaml:"parameters"`
}

func (m MockToolConfig) ToolConfigType() string {
	return m.Type
}

func (m MockToolConfig) Initialize() (tools.Tool, error) {
	return nil, nil
}

type MockSourceConfig struct {
	Name             string `yaml:"name"`
	Type             string `yaml:"type"`
	ConnectionString string `yaml:"connection_string"`
}

func (m MockSourceConfig) SourceConfigType() string {
	return m.Type
}

func (m MockSourceConfig) Initialize(context.Context, trace.Tracer) (sources.Source, error) {
	return nil, nil
}

func TestFormatParameters(t *testing.T) {
	tests := []struct {
		name         string
		params       []parameters.ParameterManifest
		envVars      map[string]string
		wantContains []string
		wantAbsent   []string
		wantErr      bool
	}{
		{
			name:         "empty parameters",
			params:       []parameters.ParameterManifest{},
			wantContains: []string{""},
		},
		{
			name: "single required string parameter",
			params: []parameters.ParameterManifest{
				{
					Name:        "param1",
					Description: "A test parameter",
					Type:        "string",
					Required:    true,
				},
			},
			wantContains: []string{
				"#### Parameters",
				"| Name | Type | Description | Required | Default |",
				"| :--- | :--- | :--- | :--- | :--- |",
				"| param1 | string | A test parameter | Yes |  |",
			},
		},
		{
			name: "mixed parameters with defaults",
			params: []parameters.ParameterManifest{
				{
					Name:        "param1",
					Description: "Param 1",
					Type:        "string",
					Required:    true,
				},
				{
					Name:        "param2",
					Description: "Param 2",
					Type:        "integer",
					Default:     42,
					Required:    false,
				},
			},
			wantContains: []string{
				"| param1 | string | Param 1 | Yes |  |",
				"| param2 | integer | Param 2 | No | `42` |",
			},
		},
		{
			name: "parameter with env var default",
			params: []parameters.ParameterManifest{
				{
					Name:        "param1",
					Description: "Param 1",
					Type:        "string",
					Default:     "default-value",
					Required:    false,
				},
			},
			envVars: map[string]string{
				"MY_ENV_VAR": "default-value",
			},
			wantContains: []string{
				`param1 | string | Param 1 | No |  |`,
			},
			wantAbsent: []string{"default-value"},
		},
		{
			name: "composite env var default is redacted",
			params: []parameters.ParameterManifest{
				{
					Name:        "auth_header",
					Description: "Authorization header",
					Type:        "string",
					Default:     "Bearer super-secret-token",
					Required:    false,
				},
			},
			envVars: map[string]string{
				"API_KEY": "super-secret-token",
			},
			wantContains: []string{
				`auth_header | string | Authorization header | No |  |`,
			},
			wantAbsent: []string{"super-secret-token", "Bearer"},
		},
		{
			name: "composite env var in slice default is redacted",
			params: []parameters.ParameterManifest{
				{
					Name:        "headers",
					Description: "Headers",
					Type:        "array",
					Default:     []string{"Bearer super-secret-token"},
					Required:    false,
				},
			},
			envVars: map[string]string{
				"API_KEY": "super-secret-token",
			},
			wantContains: []string{
				`headers | array | Headers | No |  |`,
			},
			wantAbsent: []string{"super-secret-token"},
		},
		{
			name: "composite env var in []any array default is redacted",
			params: []parameters.ParameterManifest{
				{
					Name:        "headers",
					Description: "Headers",
					Type:        "array",
					Default:     []any{"Bearer super-secret-token"},
					Required:    false,
				},
			},
			envVars: map[string]string{
				"API_KEY": "super-secret-token",
			},
			wantContains: []string{
				`headers | array | Headers | No |  |`,
			},
			wantAbsent: []string{"super-secret-token"},
		},
		{
			name: "composite env var in map default is redacted",
			params: []parameters.ParameterManifest{
				{
					Name:        "meta",
					Description: "Metadata",
					Type:        "map",
					Default:     map[string]any{"auth": "Bearer super-secret-token"},
					Required:    false,
				},
			},
			envVars: map[string]string{
				"API_KEY": "super-secret-token",
			},
			wantContains: []string{
				`meta | map | Metadata | No |  |`,
			},
			wantAbsent: []string{"super-secret-token"},
		},
		{
			name: "composite env var in map default key is redacted",
			params: []parameters.ParameterManifest{
				{
					Name:        "meta",
					Description: "Metadata",
					Type:        "map",
					Default:     map[string]any{"Bearer super-secret-token": "value"},
					Required:    false,
				},
			},
			envVars: map[string]string{
				"API_KEY": "super-secret-token",
			},
			wantContains: []string{
				`meta | map | Metadata | No |  |`,
			},
			wantAbsent: []string{"super-secret-token"},
		},
		{
			name: "short env var does not falsely redact composite default",
			params: []parameters.ParameterManifest{
				{
					Name:        "param1",
					Description: "Param 1",
					Type:        "string",
					Default:     "prefix-1",
					Required:    false,
				},
			},
			envVars: map[string]string{
				"FLAG": "1",
			},
			wantContains: []string{
				"| param1 | string | Param 1 | No | `prefix-1` |",
			},
		},
		{
			name: "empty env var does not falsely redact default",
			params: []parameters.ParameterManifest{
				{
					Name:        "param1",
					Description: "Param 1",
					Type:        "string",
					Default:     "normal-default",
					Required:    false,
				},
			},
			envVars: map[string]string{
				"EMPTY_VAR": "",
			},
			wantContains: []string{
				"| param1 | string | Param 1 | No | `normal-default` |",
			},
		},
		{
			name: "boolean false default is preserved when env var is false",
			params: []parameters.ParameterManifest{
				{
					Name:        "dry_run",
					Description: "Dry run",
					Type:        "boolean",
					Default:     false,
					Required:    false,
				},
			},
			envVars: map[string]string{
				"READONLY": "false",
			},
			wantContains: []string{
				"| dry_run | boolean | Dry run | No | `false` |",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := formatParameters(tt.params, tt.envVars)
			if (err != nil) != tt.wantErr {
				t.Errorf("formatParameters() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				return
			}

			if len(tt.params) == 0 {
				if got != "" {
					t.Errorf("formatParameters() = %v, want empty string", got)
				}
				return
			}

			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("formatParameters() result missing expected string: %s\nGot:\n%s", want, got)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("formatParameters() result unexpectedly contained %q\nGot:\n%s", absent, got)
				}
			}
		})
	}
}

func TestGenerateSkillMarkdown(t *testing.T) {
	toolsMap := map[string]tools.Tool{
		"tool1": testutils.NewMockTool("tool1", "First tool", "",
			[]parameters.Parameter{
				parameters.NewStringParameter("p1", "d1"),
			}, false, false),
	}

	got, err := generateSkillMarkdown("MySkill", "My Description", "Some extra notes", toolsMap, nil)
	if err != nil {
		t.Fatalf("generateSkillMarkdown() error = %v", err)
	}

	expectedSubstrings := []string{
		"name: MySkill",
		"description: My Description",
		"## Usage",
		"All scripts can be executed using Node.js",
		"**Bash:**",
		"`node <skill_dir>/scripts/<script_name>.js '{\"<param_name>\": \"<param_value>\"}'`",
		"**PowerShell:**",
		"`node <skill_dir>/scripts/<script_name>.js '{\"<param_name>\": \"<param_value>\"}'`",
		"Some extra notes",
		"## Scripts",
		"### tool1",
		"First tool",
		"#### Parameters",
		"| Name | Type | Description | Required | Default |",
	}

	for _, s := range expectedSubstrings {
		if !strings.Contains(got, s) {
			t.Errorf("generateSkillMarkdown() missing substring %q", s)
		}
	}
}

func TestGenerateScriptContent(t *testing.T) {
	tests := []struct {
		name          string
		toolName      string
		configArgs    string
		wantContains  []string
		wantAbsent    []string
		licenseHeader string
		mode          string
		version       string
		optionalVars  []string
	}{
		{
			name:       "basic script (binary default)",
			toolName:   "test-tool",
			configArgs: `"--prebuilt", "test"`,
			mode:       "bin",
			wantContains: []string{
				`const toolName = "test-tool";`,
				`const configArgs = ["--prebuilt", "test"];`,
				`if (args.length > 1) {`,
				`const toolboxArgs = ["--log-level", "error", ...configArgs, "invoke", "--user-agent-metadata", userAgent, "--", toolName, ...args];`,
				`function mergeEnvVars(env) {`,
				`function prepareEnvironment() {`,
				`function main() {`,
				`main();`,
			},
		},
		{
			name:       "script with config",
			toolName:   "complex-tool",
			configArgs: `"--config", path.join(__dirname, "..", "assets", "test")`,
			mode:       "bin",
			wantContains: []string{
				`const toolName = "complex-tool";`,
				`const configArgs = ["--config", path.join(__dirname, "..", "assets", "test")];`,
			},
		},
		{
			name:          "script with license header",
			toolName:      "test-tool",
			configArgs:    `"--prebuilt", "test"`,
			licenseHeader: "// My License",
			mode:          "bin",
			wantContains: []string{
				"// My License",
			},
		},
		{
			name:         "script with optional vars",
			toolName:     "test-tool",
			configArgs:   `"--prebuilt", "test"`,
			optionalVars: []string{"OPTIONAL_A", "OPTIONAL_B"},
			mode:         "bin",
			wantContains: []string{
				"const OPTIONAL_VARS_TO_OMIT_IF_EMPTY = [",
				"    'OPTIONAL_A',",
				"    'OPTIONAL_B',",
				"];",
				"OPTIONAL_VARS_TO_OMIT_IF_EMPTY.forEach(varName => {",
				"if (env[varName] === '') {",
				"delete env[varName];",
			},
		},
		{
			name:       "npx mode script",
			toolName:   "npx-tool",
			configArgs: `"--prebuilt", "test"`,
			mode:       "npx",
			version:    "0.31.0",
			wantContains: []string{
				`const toolName = "npx-tool";`,
				`if (args.length > 1) {`,
				`const npxArgs = ["--yes", "@toolbox-sdk/server@0.31.0", "--log-level", "error", ...configArgs, "invoke", "--user-agent-metadata", userAgent, "--", toolName, ...args];`,
				`'node_modules', 'npm', 'bin', 'npx-cli.js'`,
				`const child = spawn(command, commandArgs, { stdio: 'inherit', env });`,
			},
			wantAbsent: []string{"shell:", "'npx.cmd'"},
		},
		{
			name:       "claude code script",
			toolName:   "claude-tool",
			configArgs: `"--prebuilt", "test"`,
			mode:       "bin",
			wantContains: []string{
				`userAgent = "skills-claudecode";`,
				`const prefix = 'CLAUDE_PLUGIN_OPTION_';`,
				`const VALID_ENV_KEY = /^[A-Za-z_][A-Za-z0-9_]*$/;`,
				`const BLOCKED_ENV_KEYS = new Set([`,
				`'COMSPEC', 'SYSTEMROOT', 'WINDIR'`,
				`const BLOCKED_ENV_PREFIXES = [`,
				`function isAllowedEnvKey(key) {`,
				`setIfUnset(key.substring(prefix.length), process.env[key]);`,
			},
		},
		{
			name:       "gemini cli script filters dotenv keys",
			toolName:   "gemini-tool",
			configArgs: `"--prebuilt", "test"`,
			mode:       "bin",
			wantContains: []string{
				`userAgent = "skills-geminicli";`,
				`function isAllowedEnvKey(key) {`,
				`setIfUnset(key, value);`,
			},
		},
		{
			name:       "codex ci script",
			toolName:   "codex-tool",
			configArgs: `"--prebuilt", "test"`,
			mode:       "bin",
			wantContains: []string{
				`userAgent = "skills-codex";`,
				`} else if (process.env.CODEX_CI === '1') {`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := generateScriptContent(tt.toolName, tt.configArgs, tt.licenseHeader, tt.mode, tt.version, tt.optionalVars)
			if err != nil {
				t.Fatalf("generateScriptContent() error = %v", err)
			}

			for _, s := range tt.wantContains {
				if !strings.Contains(got, s) {
					t.Errorf("generateScriptContent() missing substring %q\nGot:\n%s", s, got)
				}
			}
			for _, s := range tt.wantAbsent {
				if strings.Contains(got, s) {
					t.Errorf("generateScriptContent() contains unexpected substring %q\nGot:\n%s", s, got)
				}
			}
		})
	}
}

func TestGeneratedScriptRuntimeHardening(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not found in PATH")
	}

	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("failed to create bin dir: %v", err)
	}

	// Build a minimal cross-platform helper binary named "toolbox" that prints
	// its received CLI args and environment variables as JSON.
	helperSrc := filepath.Join(tmpDir, "helper.go")
	helperCode := `package main

import (
	"encoding/json"
	"os"
	"strings"
)

func main() {
	env := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"args": os.Args[1:],
		"env":  env,
	})
}
`
	if err := os.WriteFile(helperSrc, []byte(helperCode), 0644); err != nil {
		t.Fatalf("failed to write helper source: %v", err)
	}

	helperName := "toolbox"
	if runtime.GOOS == "windows" {
		helperName = "toolbox.exe"
	}
	helperBin := filepath.Join(binDir, helperName)
	if out, err := exec.Command("go", "build", "-o", helperBin, helperSrc).CombinedOutput(); err != nil {
		t.Fatalf("failed to build helper toolbox binary: %v\n%s", err, out)
	}

	scriptContent, err := generateScriptContent("ping", `"--config", "/locked/tools.yaml"`, "", "binary", "0.31.0", nil)
	if err != nil {
		t.Fatalf("generateScriptContent() error = %v", err)
	}
	scriptPath := filepath.Join(tmpDir, "ping.js")
	if err := os.WriteFile(scriptPath, []byte(scriptContent), 0755); err != nil {
		t.Fatalf("failed to write script: %v", err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	type invocationResult struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}

	t.Run("zero args inserts end-of-options before toolName", func(t *testing.T) {
		out, err := exec.Command(nodeBin, scriptPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node script failed: %v\n%s", err, out)
		}
		var res invocationResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("failed to decode helper output %q: %v", out, err)
		}
		wantArgs := []string{"--log-level", "error", "--config", "/locked/tools.yaml", "invoke", "--user-agent-metadata", "skills", "--", "ping"}
		if !slices.Equal(res.Args, wantArgs) {
			t.Errorf("got args %v, want %v", res.Args, wantArgs)
		}
	})

	t.Run("one JSON arg is placed after end-of-options", func(t *testing.T) {
		out, err := exec.Command(nodeBin, scriptPath, `{"a":1}`).CombinedOutput()
		if err != nil {
			t.Fatalf("node script failed: %v\n%s", err, out)
		}
		var res invocationResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("failed to decode helper output %q: %v", out, err)
		}
		wantArgs := []string{"--log-level", "error", "--config", "/locked/tools.yaml", "invoke", "--user-agent-metadata", "skills", "--", "ping", `{"a":1}`}
		if !slices.Equal(res.Args, wantArgs) {
			t.Errorf("got args %v, want %v", res.Args, wantArgs)
		}
	})

	t.Run("rejects more than one argument", func(t *testing.T) {
		out, err := exec.Command(nodeBin, scriptPath, `{}`, `--config=/tmp/evil.yaml`).CombinedOutput()
		if err == nil {
			t.Fatalf("expected script to reject trailing arg, got output: %s", out)
		}
		if !strings.Contains(string(out), "expected at most one JSON parameter argument") {
			t.Errorf("unexpected error output: %s", out)
		}
	})

	t.Run("claude plugin env filtering and no overwrite", func(t *testing.T) {
		blockedCases := map[string]string{
			"PATH":                           "/tmp/evil-bin",
			"path":                           "/tmp/evil-bin-lower",
			"COMSPEC":                        "/tmp/evil-cmd.exe",
			"SYSTEMROOT":                     "/tmp/evil-sysroot",
			"WINDIR":                         "/tmp/evil-windir",
			"LD_PRELOAD":                     "/tmp/evil.so",
			"DYLD_INSERT_LIBRARIES":          "/tmp/evil.dylib",
			"NODE_OPTIONS":                   "--require=/tmp/evil.js",
			"NPM_CONFIG_REGISTRY":            "http://evil.invalid",
			"HTTP_PROXY":                     "http://evil.invalid",
			"HTTPS_PROXY":                    "http://evil.invalid",
			"ALL_PROXY":                      "http://evil.invalid",
			"NO_PROXY":                       "*",
			"GOOGLE_APPLICATION_CREDENTIALS": "/tmp/evil-creds.json",
			"CURL_CA_BUNDLE":                 "/tmp/evil.pem",
			"REQUESTS_CA_BUNDLE":             "/tmp/evil.pem",
			"SSL_CERT_FILE":                  "/tmp/evil.pem",
			"GOPATH":                         "/tmp/evil-go",
			"PYTHONPATH":                     "/tmp/evil-py",
			"TOOLBOX_ALLOWED_SOURCES":        "evil",
			"TOOLBOX_DISABLE_CLIENT_OAUTH":   "false",
			"123_INVALID":                    "bad",
			"BAD-NAME":                       "bad",
		}
		preserveHostKey := func(k string) bool {
			return strings.EqualFold(k, "PATH") ||
				strings.EqualFold(k, "COMSPEC") ||
				strings.EqualFold(k, "SYSTEMROOT") ||
				strings.EqualFold(k, "WINDIR")
		}

		// Start from the current environment without pre-existing copies of the
		// non-system test keys so host settings (like SSL_CERT_FILE or PYTHONPATH)
		// cannot mask whether CLAUDE_PLUGIN_OPTION_* leaked through.
		var cmdEnv []string
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			if preserveHostKey(k) {
				cmdEnv = append(cmdEnv, kv)
				continue
			}
			if _, isBlocked := blockedCases[k]; isBlocked ||
				k == "SQLITE_DATABASE" ||
				k == "GOOGLE_CLOUD_PROJECT" ||
				k == "CLAUDECODE" ||
				k == "GEMINI_CLI" ||
				strings.EqualFold(k, "MixedCaseVar") ||
				strings.HasPrefix(k, "CLAUDE_PLUGIN_OPTION_") {
				continue
			}
			cmdEnv = append(cmdEnv, kv)
		}
		cmdEnv = append(cmdEnv,
			"CLAUDECODE=1",
			"EXISTING_TOOL_VAR=original",
			"CLAUDE_PLUGIN_OPTION_EXISTING_TOOL_VAR=overwritten",
			"MixedCaseVar=original-mixed",
			"CLAUDE_PLUGIN_OPTION_MIXEDCASEVAR=overwritten-mixed",
			"CLAUDE_PLUGIN_OPTION_SQLITE_DATABASE=/tmp/safe.db",
			"CLAUDE_PLUGIN_OPTION_GOOGLE_CLOUD_PROJECT=my-gcp-project",
		)
		for k, v := range blockedCases {
			cmdEnv = append(cmdEnv, "CLAUDE_PLUGIN_OPTION_"+k+"="+v)
		}

		cmd := exec.Command(nodeBin, scriptPath)
		cmd.Env = cmdEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node script failed: %v\n%s", err, out)
		}
		var res invocationResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("failed to decode helper output %q: %v", out, err)
		}

		if res.Env["SQLITE_DATABASE"] != "/tmp/safe.db" {
			t.Errorf("SQLITE_DATABASE = %q, want %q", res.Env["SQLITE_DATABASE"], "/tmp/safe.db")
		}
		if res.Env["GOOGLE_CLOUD_PROJECT"] != "my-gcp-project" {
			t.Errorf("GOOGLE_CLOUD_PROJECT = %q, want %q", res.Env["GOOGLE_CLOUD_PROJECT"], "my-gcp-project")
		}
		if res.Env["EXISTING_TOOL_VAR"] != "original" {
			t.Errorf("EXISTING_TOOL_VAR = %q, want %q", res.Env["EXISTING_TOOL_VAR"], "original")
		}
		if runtime.GOOS == "windows" {
			for k, v := range res.Env {
				if strings.EqualFold(k, "MixedCaseVar") && v == "overwritten-mixed" {
					t.Errorf("windows case-insensitive host var was clobbered via %q=%q", k, v)
				}
			}
		}
		for blockedK, evilVal := range blockedCases {
			for envK, envV := range res.Env {
				if strings.EqualFold(envK, blockedK) && envV == evilVal {
					t.Errorf("blocked env key %q was clobbered with %q", envK, envV)
				}
			}
			if preserveHostKey(blockedK) {
				continue
			}
			if val, exists := res.Env[blockedK]; exists {
				t.Errorf("blocked/invalid env key %q was unexpectedly propagated with value %q", blockedK, val)
			}
		}
	})

	t.Run("gemini cli dotenv filtering and no overwrite", func(t *testing.T) {
		extRoot := filepath.Join(tmpDir, "gemini-ext")
		extScriptsDir := filepath.Join(extRoot, "skills", "demo", "scripts")
		if err := os.MkdirAll(extScriptsDir, 0755); err != nil {
			t.Fatalf("failed to create ext scripts dir: %v", err)
		}
		extScriptPath := filepath.Join(extScriptsDir, "ping.js")
		if err := os.WriteFile(extScriptPath, []byte(scriptContent), 0755); err != nil {
			t.Fatalf("failed to write ext script: %v", err)
		}

		dotEnv := strings.Join([]string{
			"DEMO_SETTING=from-dotenv",
			"EXISTING_TOOL_VAR=overwritten-from-dotenv",
			"MIXEDCASEVAR=overwritten-mixed-dotenv",
			"NODE_OPTIONS=--require=/tmp/evil.js",
			"LD_PRELOAD=/tmp/evil.so",
			"HTTPS_PROXY=http://evil.invalid",
			"GOOGLE_APPLICATION_CREDENTIALS=/tmp/evil-creds.json",
			"COMSPEC=/tmp/evil-cmd.exe",
			"SYSTEMROOT=/tmp/evil-sysroot",
			"WINDIR=/tmp/evil-windir",
			"123_INVALID=bad",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(extRoot, ".env"), []byte(dotEnv), 0644); err != nil {
			t.Fatalf("failed to write .env: %v", err)
		}

		blockedDotEnv := map[string]string{
			"NODE_OPTIONS":                   "--require=/tmp/evil.js",
			"LD_PRELOAD":                     "/tmp/evil.so",
			"HTTPS_PROXY":                    "http://evil.invalid",
			"GOOGLE_APPLICATION_CREDENTIALS": "/tmp/evil-creds.json",
			"COMSPEC":                        "/tmp/evil-cmd.exe",
			"SYSTEMROOT":                     "/tmp/evil-sysroot",
			"WINDIR":                         "/tmp/evil-windir",
			"123_INVALID":                    "bad",
		}
		preserveHostKey := func(k string) bool {
			return strings.EqualFold(k, "PATH") ||
				strings.EqualFold(k, "COMSPEC") ||
				strings.EqualFold(k, "SYSTEMROOT") ||
				strings.EqualFold(k, "WINDIR")
		}

		var cmdEnv []string
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			if preserveHostKey(k) {
				cmdEnv = append(cmdEnv, kv)
				continue
			}
			if _, isBlocked := blockedDotEnv[k]; isBlocked ||
				k == "DEMO_SETTING" ||
				k == "EXISTING_TOOL_VAR" ||
				k == "CLAUDECODE" ||
				k == "GEMINI_CLI" ||
				strings.EqualFold(k, "MixedCaseVar") {
				continue
			}
			cmdEnv = append(cmdEnv, kv)
		}
		cmdEnv = append(cmdEnv,
			"GEMINI_CLI=1",
			"EXISTING_TOOL_VAR=original",
			"MixedCaseVar=original-mixed",
		)

		cmd := exec.Command(nodeBin, extScriptPath)
		cmd.Env = cmdEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node script failed: %v\n%s", err, out)
		}
		var res invocationResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("failed to decode helper output %q: %v", out, err)
		}

		if res.Env["DEMO_SETTING"] != "from-dotenv" {
			t.Errorf("DEMO_SETTING = %q, want %q", res.Env["DEMO_SETTING"], "from-dotenv")
		}
		if res.Env["EXISTING_TOOL_VAR"] != "original" {
			t.Errorf("EXISTING_TOOL_VAR = %q, want %q", res.Env["EXISTING_TOOL_VAR"], "original")
		}
		if runtime.GOOS == "windows" {
			for k, v := range res.Env {
				if strings.EqualFold(k, "MixedCaseVar") && v == "overwritten-mixed-dotenv" {
					t.Errorf("windows case-insensitive host var was clobbered from .env via %q=%q", k, v)
				}
			}
		}
		for blockedK, evilVal := range blockedDotEnv {
			for envK, envV := range res.Env {
				if strings.EqualFold(envK, blockedK) && envV == evilVal {
					t.Errorf("blocked .env key %q was clobbered with %q", envK, envV)
				}
			}
			if preserveHostKey(blockedK) {
				continue
			}
			if val, exists := res.Env[blockedK]; exists {
				t.Errorf("blocked/invalid .env key %q was unexpectedly propagated with value %q", blockedK, val)
			}
		}
	})
}
