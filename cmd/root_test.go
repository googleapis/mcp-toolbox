// Copyright 2024 Google LLC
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

package cmd

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/googleapis/mcp-toolbox/cmd/internal"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/telemetry"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/spf13/cobra"
)

func withDefaults(c server.ServerConfig) server.ServerConfig {
	data, _ := os.ReadFile("version.txt")
	version := strings.TrimSpace(string(data)) // Preserving 'data', new var for clarity
	c.Version = version + "+" + strings.Join([]string{"dev", runtime.GOOS, runtime.GOARCH}, ".")

	if c.Address == "" {
		c.Address = "127.0.0.1"
	}
	if c.Port == 0 {
		c.Port = 5000
	}
	if c.TelemetryServiceName == "" {
		c.TelemetryServiceName = "toolbox"
	}
	if c.AllowedOrigins == nil {
		c.AllowedOrigins = []string{"*"}
	}
	if c.AllowedHosts == nil {
		c.AllowedHosts = []string{"*"}
	}
	if c.UserAgentMetadata == nil {
		c.UserAgentMetadata = []string{}
	}
	if c.DisableExt == nil {
		c.DisableExt = []string{}
	}
	if c.HttpMaxRequestBytes == 0 {
		c.HttpMaxRequestBytes = server.DefaultHTTPMaxRequestBytes
	}
	return c
}

type threadSafeBuffer struct {
	b bytes.Buffer
	m sync.Mutex
}

func (b *threadSafeBuffer) Read(p []byte) (n int, err error) {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.Read(p)
}

func (b *threadSafeBuffer) Write(p []byte) (n int, err error) {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.Write(p)
}

func (b *threadSafeBuffer) String() string {
	b.m.Lock()
	defer b.m.Unlock()
	return b.b.String()
}

func invokeCommand(args []string) (*cobra.Command, *internal.ToolboxOptions, string, error) {
	buf := new(threadSafeBuffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	c := NewCommand(opts)

	// Keep the test output quiet
	c.SilenceUsage = true
	c.SilenceErrors = true

	// Capture output
	c.SetOut(buf)
	c.SetErr(buf)
	c.SetArgs(args)

	// Disable execute behavior
	c.RunE = func(*cobra.Command, []string) error {
		return nil
	}

	err := c.Execute()

	return c, opts, buf.String(), err
}

// invokeCommandWithContext executes the command with a context and returns the captured output.
func invokeCommandWithContext(ctx context.Context, args []string) (*cobra.Command, *internal.ToolboxOptions, string, error) {
	buf := new(threadSafeBuffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	c := NewCommand(opts)

	// Capture output using a buffer
	c.SetArgs(args)
	c.SilenceUsage = true
	c.SilenceErrors = true
	c.SetContext(ctx)

	err := c.Execute()
	return c, opts, buf.String(), err
}

func TestVersion(t *testing.T) {
	data, err := os.ReadFile("version.txt")
	if err != nil {
		t.Fatalf("failed to read version.txt: %v", err)
	}
	want := strings.TrimSpace(string(data))

	_, _, got, err := invokeCommand([]string{"--version"})
	if err != nil {
		t.Fatalf("error invoking command: %s", err)
	}

	if !strings.Contains(got, want) {
		t.Errorf("cli did not return correct version: want %q, got %q", want, got)
	}
}

func TestServerConfigFlags(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
		want server.ServerConfig
	}{
		{
			desc: "default values",
			args: []string{},
			want: withDefaults(server.ServerConfig{}),
		},
		{
			desc: "address short",
			args: []string{"-a", "127.0.1.1"},
			want: withDefaults(server.ServerConfig{
				Address: "127.0.1.1",
			}),
		},
		{
			desc: "address long",
			args: []string{"--address", "0.0.0.0"},
			want: withDefaults(server.ServerConfig{
				Address: "0.0.0.0",
			}),
		},
		{
			desc: "port short",
			args: []string{"-p", "5052"},
			want: withDefaults(server.ServerConfig{
				Port: 5052,
			}),
		},
		{
			desc: "port long",
			args: []string{"--port", "5050"},
			want: withDefaults(server.ServerConfig{
				Port: 5050,
			}),
		},
		{
			desc: "logging format",
			args: []string{"--logging-format", "JSON"},
			want: withDefaults(server.ServerConfig{
				LoggingFormat: "JSON",
			}),
		},
		{
			desc: "debug logs",
			args: []string{"--log-level", "WARN"},
			want: withDefaults(server.ServerConfig{
				LogLevel: "WARN",
			}),
		},
		{
			desc: "telemetry gcp",
			args: []string{"--telemetry-gcp"},
			want: withDefaults(server.ServerConfig{
				TelemetryGCP: true,
			}),
		},
		{
			desc: "telemetry otlp",
			args: []string{"--telemetry-otlp", "http://127.0.0.1:4553"},
			want: withDefaults(server.ServerConfig{
				TelemetryOTLP: "http://127.0.0.1:4553",
			}),
		},
		{
			desc: "telemetry service name",
			args: []string{"--telemetry-service-name", "toolbox-custom"},
			want: withDefaults(server.ServerConfig{
				TelemetryServiceName: "toolbox-custom",
			}),
		},
		{
			desc: "stdio",
			args: []string{"--stdio"},
			want: withDefaults(server.ServerConfig{
				Stdio: true,
			}),
		},
		{
			desc: "disable reload",
			args: []string{"--disable-reload"},
			want: withDefaults(server.ServerConfig{
				DisableReload: true,
			}),
		},
		{
			desc: "allowed origin",
			args: []string{"--allowed-origins", "http://foo.com,http://bar.com"},
			want: withDefaults(server.ServerConfig{
				AllowedOrigins: []string{"http://foo.com", "http://bar.com"},
			}),
		},
		{
			desc: "allowed hosts",
			args: []string{"--allowed-hosts", "http://foo.com,http://bar.com"},
			want: withDefaults(server.ServerConfig{
				AllowedHosts: []string{"http://foo.com", "http://bar.com"},
			}),
		},
		{
			desc: "http max request bytes",
			args: []string{"--http-max-request-bytes", "2097152"},
			want: withDefaults(server.ServerConfig{
				HttpMaxRequestBytes: 2097152,
			}),
		},
		{
			desc: "user agent metadata",
			args: []string{"--user-agent-metadata", "foo,bar"},
			want: withDefaults(server.ServerConfig{
				UserAgentMetadata: []string{"foo", "bar"},
			}),
		},
		{
			desc: "cert file",
			args: []string{"--tls-cert", "cert.pem"},
			want: withDefaults(server.ServerConfig{
				CertFile: "cert.pem",
			}),
		},
		{
			desc: "key file",
			args: []string{"--tls-key", "key.pem"},
			want: withDefaults(server.ServerConfig{
				KeyFile: "key.pem",
			}),
		},
		{
			desc: "disable ext",
			args: []string{"--disable-ext", "io.modelcontextprotocol/tasks"},
			want: withDefaults(server.ServerConfig{
				DisableExt: []string{"io.modelcontextprotocol/tasks"},
			}),
		},
		{
			desc: "disable extension check",
			args: []string{"--disable-extension-check"},
			want: withDefaults(server.ServerConfig{
				DisableExtensionCheck: true,
			}),
		},
		{
			desc: "disable version check",
			args: []string{"--disable-version-check"},
			want: withDefaults(server.ServerConfig{
				DisableVersionCheck: true,
			}),
		},
		{
			desc: "openai apps challenge file",
			args: []string{"--openai-apps-challenge-file", "openai-token.txt"},
			want: withDefaults(server.ServerConfig{
				OpenAIAppsChallengeFile: "openai-token.txt",
			}),
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, opts, _, err := invokeCommand(tc.args)
			if err != nil {
				t.Fatalf("unexpected error invoking command: %s", err)
			}

			if !cmp.Equal(opts.Cfg, tc.want) {
				t.Fatalf("got %v, want %v", opts.Cfg, tc.want)
			}
		})
	}
}

func TestConfigFlag(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
		want string
	}{
		{
			desc: "default value",
			args: []string{},
			want: "",
		},
		{
			desc: "foo file",
			args: []string{"--config", "foo.yaml"},
			want: "foo.yaml",
		},
		{
			desc: "address long",
			args: []string{"--config", "bar.yaml"},
			want: "bar.yaml",
		},
		{
			desc: "deprecated flag",
			args: []string{"--tools-file", "foo.yaml"},
			want: "foo.yaml",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, opts, _, err := invokeCommand(tc.args)
			if err != nil {
				t.Fatalf("unexpected error invoking command: %s", err)
			}
			if opts.Config != tc.want {
				t.Fatalf("got %v, want %v", opts.Cfg, tc.want)
			}
		})
	}
}

func TestConfigsFlag(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
		want []string
	}{
		{
			desc: "no value",
			args: []string{},
			want: []string{},
		},
		{
			desc: "single file",
			args: []string{"--configs", "foo.yaml"},
			want: []string{"foo.yaml"},
		},
		{
			desc: "multiple files",
			args: []string{"--configs", "foo.yaml,bar.yaml"},
			want: []string{"foo.yaml", "bar.yaml"},
		},
		{
			desc: "deprecated flag",
			args: []string{"--tools-files", "foo.yaml,bar.yaml"},
			want: []string{"foo.yaml", "bar.yaml"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, opts, _, err := invokeCommand(tc.args)
			if err != nil {
				t.Fatalf("unexpected error invoking command: %s", err)
			}
			if diff := cmp.Diff(opts.Configs, tc.want); diff != "" {
				t.Fatalf("got %v, want %v", opts.Configs, tc.want)
			}
		})
	}
}

func TestConfigFolderFlag(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
		want string
	}{
		{
			desc: "no value",
			args: []string{},
			want: "",
		},
		{
			desc: "folder set",
			args: []string{"--config-folder", "test-folder"},
			want: "test-folder",
		},
		{
			desc: "deprecated flag",
			args: []string{"--tools-folder", "test-folder"},
			want: "test-folder",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, opts, _, err := invokeCommand(tc.args)
			if err != nil {
				t.Fatalf("unexpected error invoking command: %s", err)
			}
			if opts.ConfigFolder != tc.want {
				t.Fatalf("got %v, want %v", opts.ConfigFolder, tc.want)
			}
		})
	}
}

func TestPrebuiltFlag(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
		want []string
	}{
		{
			desc: "default value",
			args: []string{},
			want: []string{},
		},
		{
			desc: "single prebuilt flag",
			args: []string{"--prebuilt", "alloydb"},
			want: []string{"alloydb"},
		},
		{
			desc: "multiple prebuilt flags",
			args: []string{"--prebuilt", "alloydb", "--prebuilt", "bigquery"},
			want: []string{"alloydb", "bigquery"},
		},
		{
			desc: "comma separated prebuilt flags",
			args: []string{"--prebuilt", "alloydb,bigquery"},
			want: []string{"alloydb", "bigquery"},
		},
		{
			desc: "prebuilt toolset flag",
			args: []string{"--prebuilt", "alloydb-postgres/monitor"},
			want: []string{"alloydb-postgres/monitor"},
		},
		{
			desc: "bigtable prebuilt flag",
			args: []string{"--prebuilt", "bigtable"},
			want: []string{"bigtable"},
		},
		{
			desc: "bigtable prebuilt toolset flag",
			args: []string{"--prebuilt", "bigtable/data"},
			want: []string{"bigtable/data"},
		},
		{
			desc: "multiple bigtable prebuilt toolset flags",
			args: []string{"--prebuilt", "bigtable/admin,bigtable/views"},
			want: []string{"bigtable/admin", "bigtable/views"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, opts, _, err := invokeCommand(tc.args)
			if err != nil {
				t.Fatalf("unexpected error invoking command: %s", err)
			}
			if diff := cmp.Diff(opts.PrebuiltConfigs, tc.want); diff != "" {
				t.Fatalf("got %v, want %v, diff %s", opts.PrebuiltConfigs, tc.want, diff)
			}
		})
	}
}

func TestFailServerConfigFlags(t *testing.T) {
	tcs := []struct {
		desc string
		args []string
	}{
		{
			desc: "logging format",
			args: []string{"--logging-format", "fail"},
		},
		{
			desc: "debug logs",
			args: []string{"--log-level", "fail"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, err := invokeCommand(tc.args)
			if err == nil {
				t.Fatalf("expected an error, but got nil")
			}
		})
	}
}

func TestDefaultLoggingFormat(t *testing.T) {
	_, opts, _, err := invokeCommand([]string{})
	if err != nil {
		t.Fatalf("unexpected error invoking command: %s", err)
	}
	got := opts.Cfg.LoggingFormat.String()
	want := "standard"
	if got != want {
		t.Fatalf("unexpected default logging format flag: got %v, want %v", got, want)
	}
}

func TestDefaultLogLevel(t *testing.T) {
	_, opts, _, err := invokeCommand([]string{})
	if err != nil {
		t.Fatalf("unexpected error invoking command: %s", err)
	}
	got := opts.Cfg.LogLevel.String()
	want := "info"
	if got != want {
		t.Fatalf("unexpected default log level flag: got %v, want %v", got, want)
	}
}

// normalizeFilepaths is a helper function to allow same filepath formats for Mac and Windows.
// this prevents needing multiple "want" cases for TestResolveWatcherInputs
func normalizeFilepaths(m map[string]bool) map[string]bool {
	newMap := make(map[string]bool)
	for k, v := range m {
		newMap[filepath.ToSlash(k)] = v
	}
	return newMap
}

func TestResolveWatcherInputs(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("unable to get the working directory: %v", err)
	}
	tcs := []struct {
		description       string
		toolsFile         string
		toolsFiles        []string
		toolsFolder       string
		allowlistFile     string
		watchConfigs      bool
		wantWatchDirs     map[string]bool
		wantWatchedFiles  map[string]bool
		wantWatchedFolder string
	}{
		{
			description:      "single config",
			toolsFile:        "tools_folder/example_tools.yaml",
			toolsFiles:       []string{},
			toolsFolder:      "",
			watchConfigs:     true,
			wantWatchDirs:    map[string]bool{"tools_folder": true},
			wantWatchedFiles: map[string]bool{"tools_folder/example_tools.yaml": true},
		},
		{
			description:      "default config (root dir)",
			toolsFile:        "tools.yaml",
			toolsFiles:       []string{},
			toolsFolder:      "",
			watchConfigs:     true,
			wantWatchDirs:    map[string]bool{".": true},
			wantWatchedFiles: map[string]bool{"tools.yaml": true},
		},
		{
			description:      "no config specified (root dir)",
			toolsFile:        "",
			toolsFiles:       []string{},
			toolsFolder:      "",
			watchConfigs:     true,
			wantWatchDirs:    map[string]bool{".": true},
			wantWatchedFiles: map[string]bool{"tools.yaml": true},
		},
		{
			description:   "multiple files in different folders",
			toolsFile:     "",
			toolsFiles:    []string{"tools_folder/example_tools.yaml", "tools_folder2/example_tools.yaml"},
			toolsFolder:   "",
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{"tools_folder": true, "tools_folder2": true},
			wantWatchedFiles: map[string]bool{
				"tools_folder/example_tools.yaml":  true,
				"tools_folder2/example_tools.yaml": true,
			},
		},
		{
			description:   "multiple files in same folder",
			toolsFile:     "",
			toolsFiles:    []string{"tools_folder/example_tools.yaml", "tools_folder/example_tools2.yaml"},
			toolsFolder:   "",
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{"tools_folder": true},
			wantWatchedFiles: map[string]bool{
				"tools_folder/example_tools.yaml":  true,
				"tools_folder/example_tools2.yaml": true,
			},
		},
		{
			description: "multiple files in different levels",
			toolsFile:   "",
			toolsFiles: []string{
				"tools_folder/example_tools.yaml",
				"tools_folder/special_tools/example_tools2.yaml"},
			toolsFolder:   "",
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{"tools_folder": true, "tools_folder/special_tools": true},
			wantWatchedFiles: map[string]bool{
				"tools_folder/example_tools.yaml":                true,
				"tools_folder/special_tools/example_tools2.yaml": true,
			},
		},
		{
			description:       "tools folder",
			toolsFile:         "",
			toolsFiles:        []string{},
			toolsFolder:       "tools_folder",
			watchConfigs:      true,
			wantWatchDirs:     map[string]bool{"tools_folder": true},
			wantWatchedFiles:  map[string]bool{},
			wantWatchedFolder: "tools_folder",
		},
		{
			description:      "config files take precedence over a folder and a file",
			toolsFile:        "tools_folder/example_tools.yaml",
			toolsFiles:       []string{"tools_folder2/example_tools.yaml"},
			toolsFolder:      "tools_folder3",
			watchConfigs:     true,
			wantWatchDirs:    map[string]bool{"tools_folder2": true},
			wantWatchedFiles: map[string]bool{"tools_folder2/example_tools.yaml": true},
		},
		{
			description:       "folder takes precedence over a file",
			toolsFile:         "tools_folder/example_tools.yaml",
			toolsFolder:       "tools_folder2",
			watchConfigs:      true,
			wantWatchDirs:     map[string]bool{"tools_folder2": true},
			wantWatchedFiles:  map[string]bool{},
			wantWatchedFolder: "tools_folder2",
		},
		{
			description:      "nothing to watch (prebuilt configs only)",
			watchConfigs:     false,
			wantWatchDirs:    map[string]bool{},
			wantWatchedFiles: map[string]bool{},
		},
		{
			description:      "allowlist file only (prebuilt configs)",
			allowlistFile:    "allow/allowlist.yaml",
			watchConfigs:     false,
			wantWatchDirs:    map[string]bool{"allow": true},
			wantWatchedFiles: map[string]bool{"allow/allowlist.yaml": true},
		},
		{
			description:   "no config specified and allowlist file",
			allowlistFile: "allow/allowlist.yaml",
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{".": true, "allow": true},
			wantWatchedFiles: map[string]bool{
				"tools.yaml":           true,
				"allow/allowlist.yaml": true,
			},
		},
		{
			description:   "single config and allowlist file",
			toolsFile:     "tools_folder/example_tools.yaml",
			allowlistFile: "allow/allowlist.yaml",
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{"tools_folder": true, "allow": true},
			wantWatchedFiles: map[string]bool{
				"tools_folder/example_tools.yaml": true,
				"allow/allowlist.yaml":            true,
			},
		},
		{
			description:       "tools folder and allowlist file",
			toolsFolder:       "tools_folder",
			allowlistFile:     "allow/allowlist.yaml",
			watchConfigs:      true,
			wantWatchDirs:     map[string]bool{"tools_folder": true, "allow": true},
			wantWatchedFiles:  map[string]bool{"allow/allowlist.yaml": true},
			wantWatchedFolder: "tools_folder",
		},
		{
			description:   "relative config and absolute allowlist file in the same folder",
			toolsFile:     "tools.yaml",
			allowlistFile: filepath.Join(cwd, "allowlist.yaml"),
			watchConfigs:  true,
			wantWatchDirs: map[string]bool{".": true},
			wantWatchedFiles: map[string]bool{
				"tools.yaml":     true,
				"allowlist.yaml": true,
			},
		},
	}
	// The returned paths are absolute, and the wanted ones are relative to the
	// working directory.
	wantPath := func(p string) string { return filepath.ToSlash(filepath.Join(cwd, p)) }
	wantPaths := func(m map[string]bool) map[string]bool {
		paths := make(map[string]bool, len(m))
		for p, v := range m {
			paths[wantPath(p)] = v
		}
		return paths
	}
	for _, tc := range tcs {
		t.Run(tc.description, func(t *testing.T) {
			gotWatchDirs, gotWatchedFiles, gotWatchedFolder := resolveWatcherInputs(tc.toolsFile, tc.toolsFiles, tc.toolsFolder, tc.allowlistFile, tc.watchConfigs)

			normalizedGotWatchDirs := normalizeFilepaths(gotWatchDirs)
			normalizedGotWatchedFiles := normalizeFilepaths(gotWatchedFiles)

			if diff := cmp.Diff(wantPaths(tc.wantWatchDirs), normalizedGotWatchDirs); diff != "" {
				t.Errorf("incorrect watchDirs: diff %v", diff)
			}
			if diff := cmp.Diff(wantPaths(tc.wantWatchedFiles), normalizedGotWatchedFiles); diff != "" {
				t.Errorf("incorrect watchedFiles: diff %v", diff)
			}
			wantWatchedFolder := ""
			if tc.wantWatchedFolder != "" {
				wantWatchedFolder = wantPath(tc.wantWatchedFolder)
			}
			if got := filepath.ToSlash(gotWatchedFolder); got != wantWatchedFolder {
				t.Errorf("incorrect watchedFolder: got %q, want %q", got, wantWatchedFolder)
			}

		})
	}
}

// helper function for testing file detection in dynamic reloading
func tmpFileWithCleanup(t *testing.T, content []byte) (string, func(), error) {
	dir := resolvedTempDir(t)
	f, err := os.CreateTemp(dir, "*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.Remove(f.Name()) }

	if _, err := f.Write(content); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return f.Name(), cleanup, err
}

func TestSingleEdit(t *testing.T) {
	ctx, cancelCtx := context.WithTimeout(context.Background(), time.Minute)
	defer cancelCtx()

	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	fileToWatch, cleanup, err := tmpFileWithCleanup(t, []byte("initial content"))
	if err != nil {
		t.Fatalf("error editing config %s", err)
	}
	defer cleanup()

	logger, err := log.NewStdLogger(pw, pw, "DEBUG")
	if err != nil {
		t.Fatalf("failed to setup logger %s", err)
	}
	ctx = util.WithLogger(ctx, logger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation(versionString)
	if err != nil {
		t.Fatalf("failed to setup instrumentation %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	mockServer := &server.Server{}

	cleanFileToWatch := filepath.Clean(fileToWatch)
	watchDir := filepath.Dir(cleanFileToWatch)

	watchedFiles := map[string]bool{cleanFileToWatch: true}
	watchDirs := map[string]bool{watchDir: true}

	watcherDone := make(chan struct{})
	// watchChanges holds an fsnotify watcher on watchDir and only closes it
	// when it returns, which it does once the context is cancelled. Wait for
	// that here: t.Cleanup runs last registered first, and t.TempDir
	// registered its RemoveAll back in tmpFileWithCleanup, so this closes the
	// watcher before the directory it is holding open is removed. Without the
	// wait the test returns while the watcher is still live, and on macOS the
	// kqueue backend still has descriptors on that directory when RemoveAll
	// runs, which fails the test in cleanup after every assertion has passed.
	t.Cleanup(func() {
		cancelCtx()
		select {
		case <-watcherDone:
		case <-time.After(10 * time.Second):
			t.Error("file watcher did not shut down within 10s of the context being cancelled")
		}
	})
	go func() {
		defer close(watcherDone)
		watchChanges(ctx, watchDirs, watchedFiles, "", mockServer, &internal.ToolboxOptions{})
	}()

	// escape backslash so regex doesn't fail on windows filepaths
	regexEscapedPathFile := strings.ReplaceAll(cleanFileToWatch, `\`, `\\\\*\\`)
	regexEscapedPathFile = path.Clean(regexEscapedPathFile)

	regexEscapedPathDir := strings.ReplaceAll(watchDir, `\`, `\\\\*\\`)
	regexEscapedPathDir = path.Clean(regexEscapedPathDir)

	begunWatchingDir := regexp.MustCompile(fmt.Sprintf(`DEBUG "Added directory %s to watcher."`, regexEscapedPathDir))
	out, err := testutils.WaitForString(ctx, begunWatchingDir, pr)
	if err != nil {
		t.Fatalf("timeout or error waiting for watcher to start: %s\noutput:\n%s", err, out)
	}

	err = os.WriteFile(fileToWatch, []byte("modification"), 0777)
	if err != nil {
		t.Fatalf("error writing to file: %v", err)
	}

	// only check substring of DEBUG message due to some OS/editors firing different operations
	detectedFileChange := regexp.MustCompile(fmt.Sprintf(`event detected in %s"`, regexEscapedPathFile))
	out, err = testutils.WaitForString(ctx, detectedFileChange, pr)
	if err != nil {
		t.Fatalf("timeout or error waiting for file to detect write: %s\noutput:\n%s", err, out)
	}
}

// waitForCount waits until s appears at least n times in buf.
func waitForCount(ctx context.Context, t *testing.T, buf *threadSafeBuffer, s string, n int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for strings.Count(buf.String(), s) < n {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %q to appear %d time(s); output:\n%s", s, n, buf.String())
		case <-ticker.C:
		}
	}
}

// resolvedTempDir returns a temporary directory with symlinks resolved, to
// match the paths that file watchers report.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if evalDir, err := filepath.EvalSymlinks(dir); err == nil {
		dir = evalDir
	}
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("unable to write %s: %v", path, err)
	}
}

const reloadingLog = "File change detected, attempting to reload server..."

// checkNoReload writes path, waits until the watcher sees the write, and checks
// that the watcher does not reload.
func checkNoReload(ctx context.Context, t *testing.T, buf *threadSafeBuffer, path string) {
	t.Helper()
	reloads := strings.Count(buf.String(), reloadingLog)
	// The log quotes the message, so match the path as it appears there.
	event := "event detected in " + strings.Trim(strconv.Quote(path), `"`)
	events := strings.Count(buf.String(), event)
	writeTestFile(t, path, "")
	waitForCount(ctx, t, buf, event, events+1)
	// Wait past the debounce delay, in case the write triggers a reload.
	time.Sleep(500 * time.Millisecond)
	if strings.Count(buf.String(), reloadingLog) != reloads {
		t.Fatalf("unexpected reload after writing %s; output:\n%s", path, buf.String())
	}
}

func TestScanWatchedFiles(t *testing.T) {
	configFolder := t.TempDir()
	configFile := filepath.Join(configFolder, "tools.yaml")
	writeTestFile(t, configFile, "")
	allowlistFile := filepath.Join(t.TempDir(), "allowlist.yaml")
	writeTestFile(t, allowlistFile, "")
	watchedFiles := map[string]bool{allowlistFile: true}
	lastSeen := make(map[string]time.Time)

	// Files outside the config folder are scanned along with the folder.
	gotFiles, changed, err := scanWatchedFiles(configFolder, watchedFiles, lastSeen)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !changed {
		t.Errorf("expected the first scan to report a change")
	}
	if _, ok := gotFiles[configFile]; !ok {
		t.Errorf("expected %s in scanned files", configFile)
	}
	if _, ok := gotFiles[allowlistFile]; !ok {
		t.Errorf("expected %s in scanned files", allowlistFile)
	}
	// lastSeen is not mutated until the caller commits after a successful reload,
	// so a failed reload will be retried on the next poll.
	if _, changed, err := scanWatchedFiles(configFolder, watchedFiles, lastSeen); err != nil || !changed {
		t.Errorf("expected uncommitted change to still be reported: changed %v, err %v", changed, err)
	}

	lastSeen = gotFiles
	if _, changed, err := scanWatchedFiles(configFolder, watchedFiles, lastSeen); err != nil || changed {
		t.Errorf("expected no change when no file was modified: changed %v, err %v", changed, err)
	}

	// Rolling back to an earlier mtime is also detected as a change.
	earlier := time.Now().Add(-time.Hour)
	if err := os.Chtimes(allowlistFile, earlier, earlier); err != nil {
		t.Fatalf("unable to update the modification time: %v", err)
	}
	if _, changed, err := scanWatchedFiles(configFolder, watchedFiles, lastSeen); err != nil || !changed {
		t.Errorf("expected an earlier mtime on the allowlist file to be detected: changed %v, err %v", changed, err)
	}
}

func TestWatchFolderAndAllowlistFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	buf := new(threadSafeBuffer)
	logger, err := log.NewStdLogger(buf, buf, "DEBUG")
	if err != nil {
		t.Fatalf("failed to setup logger %s", err)
	}
	ctx = util.WithLogger(ctx, logger)
	instrumentation, err := telemetry.CreateTelemetryInstrumentation(versionString)
	if err != nil {
		t.Fatalf("failed to setup instrumentation %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	configFolder := resolvedTempDir(t)
	allowlistDir := resolvedTempDir(t)
	allowlistFile := filepath.Join(allowlistDir, "allowlist.yaml")
	writeTestFile(t, allowlistFile, "tools: []\n")

	watchDirs := map[string]bool{configFolder: true, allowlistDir: true}
	watchedFiles := map[string]bool{allowlistFile: true}
	// A missing config makes every reload stop before it reaches the server.
	opts := &internal.ToolboxOptions{Config: filepath.Join(t.TempDir(), "missing.yaml")}
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchChanges(ctx, watchDirs, watchedFiles, configFolder, &server.Server{}, opts)
	}()
	// Stop the watcher before the temporary directories are removed.
	defer func() {
		cancel()
		<-done
	}()
	// The directories are added to the watcher before polling is set up.
	waitForCount(ctx, t, buf, "NFS polling disabled", 1)

	// A YAML file next to the allowlist file does not trigger a reload.
	checkNoReload(ctx, t, buf, filepath.Join(allowlistDir, "other.yaml"))

	writeTestFile(t, allowlistFile, "tools: [tool_a]\n")
	waitForCount(ctx, t, buf, reloadingLog, 1)

	writeTestFile(t, filepath.Join(configFolder, "tools.yaml"), "")
	waitForCount(ctx, t, buf, reloadingLog, 2)
}

// startCommand runs the toolbox command with args in the background, on a free
// port and without the version check. It returns the command's output and a
// channel that receives its result.
func startCommand(ctx context.Context, args ...string) (*threadSafeBuffer, <-chan error) {
	buf := new(threadSafeBuffer)
	c := NewCommand(internal.NewToolboxOptions(internal.WithIOStreams(buf, buf)))
	c.SetArgs(append([]string{"--port", "0", "--disable-version-check"}, args...))
	c.SetContext(ctx)
	cmdErr := make(chan error, 1)
	go func() { cmdErr <- c.Execute() }()
	return buf, cmdErr
}

func TestAllowlistFileReload(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	allowlistDir := resolvedTempDir(t)
	allowlistFile := filepath.Join(allowlistDir, "allowlist.yaml")
	writeTestFile(t, allowlistFile, "tools:\n  - list_tables\n")

	buf, cmdErr := startCommand(ctx, "--prebuilt", "sqlite", "--allowlist-file", allowlistFile, "--log-level", "debug")

	waitForCount(ctx, t, buf, "Initialized 1 tools: list_tables", 1)
	// Only the allowlist's directory is watched, though no custom config is used.
	waitForCount(ctx, t, buf, "NFS polling disabled", 1)
	if got := strings.Count(buf.String(), "to watcher."); got != 1 {
		t.Errorf("expected 1 watched directory, got %d; output:\n%s", got, buf.String())
	}
	// A config file next to the allowlist is not loaded, so it does not trigger
	// a reload.
	checkNoReload(ctx, t, buf, filepath.Join(allowlistDir, "tools.yaml"))

	writeTestFile(t, allowlistFile, "tools:\n  - execute_sql\n")
	waitForCount(ctx, t, buf, "Initialized 1 tools: execute_sql", 1)

	// An invalid allowlist makes the reload fail.
	writeTestFile(t, allowlistFile, "tool:\n  - list_tables\n")
	waitForCount(ctx, t, buf, "Error reloading config", 1)

	cancel()
	if err := <-cmdErr; err != nil && err != context.Canceled {
		t.Fatalf("unexpected error: %v; output:\n%s", err, buf.String())
	}
}

func TestAllowlistFileSymlinkReload(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")

	t.Run("symlink target swap inside symlinked folder", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		targetDir1 := resolvedTempDir(t)
		v1File := filepath.Join(targetDir1, "v1.yaml")
		writeTestFile(t, v1File, "tools: [list_tables, execute_sql]\n")

		targetDir2 := resolvedTempDir(t)
		v2File := filepath.Join(targetDir2, "v2.yaml")
		writeTestFile(t, v2File, "tools: [list_tables]\n")

		// Mount linkDir through a symlinked parent directory (like /var/run -> /run).
		realParent := resolvedTempDir(t)
		realLinkDir := filepath.Join(realParent, "toolbox")
		if err := os.Mkdir(realLinkDir, 0755); err != nil {
			t.Fatalf("unable to create dir: %v", err)
		}
		symlinkParent := filepath.Join(resolvedTempDir(t), "parent-link")
		if err := os.Symlink(realParent, symlinkParent); err != nil {
			t.Fatalf("unable to create parent symlink: %v", err)
		}
		linkFile := filepath.Join(symlinkParent, "toolbox", "allowlist.yaml")
		if err := os.Symlink(v1File, linkFile); err != nil {
			t.Fatalf("unable to create allowlist symlink: %v", err)
		}

		buf, cmdErr := startCommand(ctx, "--prebuilt", "sqlite", "--allowlist-file", linkFile, "--log-level", "debug")
		waitForCount(ctx, t, buf, "Initialized 2 tools:", 1)
		waitForCount(ctx, t, buf, "NFS polling disabled", 1)

		// Repoint symlink from v1.yaml to v2.yaml inside the symlinked parent folder.
		tmpLink := filepath.Join(realLinkDir, "allowlist.yaml.tmp")
		if err := os.Symlink(v2File, tmpLink); err != nil {
			t.Fatalf("unable to create temp symlink: %v", err)
		}
		if err := os.Rename(tmpLink, filepath.Join(realLinkDir, "allowlist.yaml")); err != nil {
			t.Fatalf("unable to swap allowlist symlink: %v", err)
		}
		waitForCount(ctx, t, buf, "Initialized 1 tools: list_tables", 1)

		// Subsequent edits to the new target (v2.yaml) should also trigger a reload.
		writeTestFile(t, v2File, "tools: [execute_sql]\n")
		waitForCount(ctx, t, buf, "Initialized 1 tools: execute_sql", 1)

		cancel()
		if err := <-cmdErr; err != nil && err != context.Canceled {
			t.Fatalf("unexpected error: %v; output:\n%s", err, buf.String())
		}
	})

	t.Run("nested kubernetes configmap ..data swap", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		mountDir := resolvedTempDir(t)
		v1Dir := filepath.Join(mountDir, "..2026_01_01_00_00_00")
		if err := os.MkdirAll(filepath.Join(v1Dir, "policy"), 0755); err != nil {
			t.Fatalf("unable to create v1 dir: %v", err)
		}
		writeTestFile(t, filepath.Join(v1Dir, "policy", "allowlist.yaml"), "tools: [list_tables, execute_sql]\n")

		dataLink := filepath.Join(mountDir, "..data")
		if err := os.Symlink(filepath.Base(v1Dir), dataLink); err != nil {
			t.Fatalf("unable to create ..data symlink: %v", err)
		}
		policyLink := filepath.Join(mountDir, "policy")
		if err := os.Symlink(filepath.Join("..data", "policy"), policyLink); err != nil {
			t.Fatalf("unable to create policy symlink: %v", err)
		}
		allowlistPath := filepath.Join(policyLink, "allowlist.yaml")

		buf, cmdErr := startCommand(ctx, "--prebuilt", "sqlite", "--allowlist-file", allowlistPath, "--log-level", "debug")
		waitForCount(ctx, t, buf, "Initialized 2 tools:", 1)
		waitForCount(ctx, t, buf, "NFS polling disabled", 1)

		// Simulate a ConfigMap update: write v2 dir and atomically swap ..data.
		v2Dir := filepath.Join(mountDir, "..2026_01_01_00_01_00")
		if err := os.MkdirAll(filepath.Join(v2Dir, "policy"), 0755); err != nil {
			t.Fatalf("unable to create v2 dir: %v", err)
		}
		writeTestFile(t, filepath.Join(v2Dir, "policy", "allowlist.yaml"), "tools: [list_tables]\n")
		dataTmp := filepath.Join(mountDir, "..data_tmp")
		if err := os.Symlink(filepath.Base(v2Dir), dataTmp); err != nil {
			t.Fatalf("unable to create ..data_tmp symlink: %v", err)
		}
		if err := os.Rename(dataTmp, dataLink); err != nil {
			t.Fatalf("unable to swap ..data symlink: %v", err)
		}

		waitForCount(ctx, t, buf, "Initialized 1 tools: list_tables", 1)

		cancel()
		if err := <-cmdErr; err != nil && err != context.Canceled {
			t.Fatalf("unexpected error: %v; output:\n%s", err, buf.String())
		}
	})
}

func TestAllowlistFileWithDisallowedTools(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")
	t.Setenv("TOOLBOX_DISALLOWED_TOOLS", "sqlite-execute-sql")
	testCases := []struct {
		desc      string
		allowlist string
		wantErr   string
	}{
		{
			desc:      "starts when the disallowed tool is not allowlisted",
			allowlist: "tools: [list_tables]\n",
		},
		{
			desc:      "fails when the disallowed tool is allowlisted",
			allowlist: "tools: [execute_sql]\n",
			wantErr:   "tools disallowed by TOOLBOX_DISALLOWED_TOOLS",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			allowlistFile := filepath.Join(t.TempDir(), "allowlist.yaml")
			writeTestFile(t, allowlistFile, tc.allowlist)

			buf, cmdErr := startCommand(ctx, "--prebuilt", "sqlite", "--allowlist-file", allowlistFile)
			if tc.wantErr != "" {
				if err := <-cmdErr; err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("unexpected error: got %v, want an error containing %q", err, tc.wantErr)
				}
				return
			}
			waitForCount(ctx, t, buf, "Server ready to serve!", 1)
			cancel()
			if err := <-cmdErr; err != nil && err != context.Canceled {
				t.Fatalf("unexpected error: %v; output:\n%s", err, buf.String())
			}
		})
	}
}

func TestMutuallyExclusiveFlags(t *testing.T) {
	testCases := []struct {
		desc      string
		args      []string
		errString string
	}{
		{
			desc:      "--config and --configs",
			args:      []string{"--config", "my.yaml", "--configs", "a.yaml,b.yaml"},
			errString: "if any flags in the group [config configs config-folder tools-file tools-files tools-folder] are set none of the others can be; [config configs] were all set",
		},
		{
			desc:      "--config-folder and --configs",
			args:      []string{"--config-folder", "./", "--configs", "a.yaml,b.yaml"},
			errString: "if any flags in the group [config configs config-folder tools-file tools-files tools-folder] are set none of the others can be; [config-folder configs] were all set",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			buf := new(bytes.Buffer)
			opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
			cmd := NewCommand(opts)
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected an error but got none")
			}
			if !strings.Contains(err.Error(), tc.errString) {
				t.Errorf("expected error message to contain %q, but got %q", tc.errString, err.Error())
			}
		})
	}
}

func TestFileLoadingErrors(t *testing.T) {
	t.Run("non-existent config", func(t *testing.T) {
		buf := new(bytes.Buffer)
		opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
		cmd := NewCommand(opts)
		// Use a file that is guaranteed not to exist
		nonExistentFile := filepath.Join(t.TempDir(), "non-existent-tools.yaml")
		cmd.SetArgs([]string{"--config", nonExistentFile})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected an error for non-existent file but got none")
		}
		if !strings.Contains(err.Error(), "unable to read config") {
			t.Errorf("expected error about reading file, but got: %v", err)
		}
	})

	t.Run("non-existent config-folder", func(t *testing.T) {
		buf := new(bytes.Buffer)
		opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
		cmd := NewCommand(opts)
		nonExistentFolder := filepath.Join(t.TempDir(), "non-existent-folder")
		cmd.SetArgs([]string{"--config-folder", nonExistentFolder})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected an error for non-existent folder but got none")
		}
		if !strings.Contains(err.Error(), "unable to access config folder") {
			t.Errorf("expected error about accessing folder, but got: %v", err)
		}
	})
}

func TestPrebuiltAndCustomTools(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")
	// Setup custom config
	customContent := `
kind: tool
name: custom_tool
type: http
source: my-http
method: GET
path: /
description: "A custom tool for testing"
---
kind: source
name: my-http
type: http
baseUrl: http://example.com
`
	customFile := filepath.Join(t.TempDir(), "custom.yaml")
	if err := os.WriteFile(customFile, []byte(customContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Tool Conflict File
	// SQLite prebuilt has a tool named 'list_tables'
	toolConflictContent := `
kind: tool
name: list_tables
type: http
source: my-http
method: GET
path: /
description: "Conflicting tool"
---
kind: source
name: my-http
type: http
baseUrl: http://example.com
`
	toolConflictFile := filepath.Join(t.TempDir(), "tool_conflict.yaml")
	if err := os.WriteFile(toolConflictFile, []byte(toolConflictContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Source Conflict File
	// SQLite prebuilt has a source named 'sqlite-source'
	sourceConflictContent := `
kind: source
name: sqlite-source
type: http
baseUrl: http://example.com
---
kind: tool
name: dummy_tool
type: http
source: sqlite-source
method: GET
path: /
description: "Dummy"
`
	sourceConflictFile := filepath.Join(t.TempDir(), "source_conflict.yaml")
	if err := os.WriteFile(sourceConflictFile, []byte(sourceConflictContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Toolset Conflict File
	// SQLite prebuilt has a toolset named 'sqlite_database_tools'
	toolsetConflictContent := `
kind: source
name: dummy-src
type: http
baseUrl: http://example.com
---
kind: tool
name: dummy_tool
type: http
source: dummy-src
method: GET
path: /
description: "Dummy"
---
kind: toolset
name: sqlite_database_tools
tools:
- dummy_tool
`
	toolsetConflictFile := filepath.Join(t.TempDir(), "toolset_conflict.yaml")
	if err := os.WriteFile(toolsetConflictFile, []byte(toolsetConflictContent), 0644); err != nil {
		t.Fatal(err)
	}

	testCases := []struct {
		desc      string
		args      []string
		wantErr   bool
		errString string
		cfgCheck  func(server.ServerConfig) error
	}{
		{
			desc:    "success mixed",
			args:    []string{"--prebuilt", "sqlite", "--config", customFile},
			wantErr: false,
			cfgCheck: func(cfg server.ServerConfig) error {
				if _, ok := cfg.ToolConfigs["custom_tool"]; !ok {
					return fmt.Errorf("custom tool not found")
				}
				if _, ok := cfg.ToolConfigs["list_tables"]; !ok {
					return fmt.Errorf("prebuilt tool 'list_tables' not found")
				}
				return nil
			},
		},
		{
			desc:      "sqlite called twice error",
			args:      []string{"--prebuilt", "sqlite", "--prebuilt", "sqlite"},
			wantErr:   true,
			errString: "resource conflicts detected",
		},
		{
			desc:      "tool conflict error",
			args:      []string{"--prebuilt", "sqlite", "--config", toolConflictFile},
			wantErr:   true,
			errString: "resource conflicts detected",
		},
		{
			desc:      "source conflict error",
			args:      []string{"--prebuilt", "sqlite", "--config", sourceConflictFile},
			wantErr:   true,
			errString: "resource conflicts detected",
		},
		{
			desc:      "toolset conflict error",
			args:      []string{"--prebuilt", "sqlite", "--config", toolsetConflictFile},
			wantErr:   true,
			errString: "resource conflicts detected",
		},
		{
			desc:    "success toolset filtering",
			args:    []string{"--prebuilt", "sqlite/sqlite_database_tools"},
			wantErr: false,
			cfgCheck: func(cfg server.ServerConfig) error {
				if _, ok := cfg.ToolConfigs["execute_sql"]; !ok {
					return fmt.Errorf("expected tool 'execute_sql' not found")
				}
				if _, ok := cfg.ToolConfigs["list_tables"]; !ok {
					return fmt.Errorf("expected tool 'list_tables' not found")
				}
				if len(cfg.ToolConfigs) != 2 {
					return fmt.Errorf("expected exactly 2 tools, got %d", len(cfg.ToolConfigs))
				}
				if _, ok := cfg.GroupConfigs["sqlite_database_tools"]; !ok {
					return fmt.Errorf("expected group 'sqlite_database_tools' not found")
				}
				// Legacy toolsets are folded into groups, and the default nameless
				// collection is seeded later as a derived group, so only the named
				// group remains in the parsed config.
				if len(cfg.GroupConfigs) != 1 {
					var names []string
					for k := range cfg.GroupConfigs {
						names = append(names, k)
					}
					return fmt.Errorf("expected exactly 1 group, got %d: %v", len(cfg.GroupConfigs), names)
				}
				return nil
			},
		},
		{
			desc:      "toolset not found error",
			args:      []string{"--prebuilt", "sqlite/nonexistent"},
			wantErr:   true,
			errString: "toolset 'nonexistent' not found in prebuilt configuration 'sqlite'",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()

			_, opts, output, err := invokeCommandWithContext(ctx, tc.args)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error but got none")
				}
				if !strings.Contains(err.Error(), tc.errString) {
					t.Errorf("expected error message to contain %q, but got %q", tc.errString, err.Error())
				}
			} else {
				if err != nil && err != context.DeadlineExceeded && err != context.Canceled {
					t.Fatalf("unexpected error: %v", err)
				}
				if !strings.Contains(output, "Server ready to serve!") {
					t.Errorf("server did not start successfully (no ready message found). Output:\n%s", output)
				}
				if tc.cfgCheck != nil {
					if err := tc.cfgCheck(opts.Cfg); err != nil {
						t.Errorf("config check failed: %v. Output:\n%s", err, output)
					}
				}
			}
		})
	}
}

func TestDefaultConfigBehavior(t *testing.T) {
	t.Setenv("SQLITE_DATABASE", "\":memory:\"")
	testCases := []struct {
		desc      string
		args      []string
		expectRun bool
		errString string
	}{
		{
			desc:      "no flags (defaults to tools.yaml)",
			args:      []string{},
			expectRun: false,
			errString: "tools.yaml", // Expect error because tools.yaml doesn't exist in test env
		},
		{
			desc:      "prebuilt only (skips tools.yaml)",
			args:      []string{"--prebuilt", "sqlite"},
			expectRun: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_, _, output, err := invokeCommandWithContext(ctx, tc.args)

			if tc.expectRun {
				if err != nil && err != context.DeadlineExceeded && err != context.Canceled {
					t.Fatalf("expected server start, got error: %v", err)
				}
				// Verify it actually started
				if !strings.Contains(output, "Server ready to serve!") {
					t.Errorf("server did not start successfully (no ready message found). Output:\n%s", output)
				}
			} else {
				if err == nil {
					t.Fatalf("expected error reading default file, got nil")
				}
				if !strings.Contains(err.Error(), tc.errString) {
					t.Errorf("expected error message to contain %q, but got %q", tc.errString, err.Error())
				}
			}
		})
	}
}

func TestSubcommandWiring(t *testing.T) {
	buf := new(bytes.Buffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	baseCmd := NewCommand(opts)

	tests := []struct {
		args         []string
		expectedName string
	}{
		{[]string{"invoke"}, "invoke"},
		{[]string{"skills-generate"}, "skills-generate"},
		{[]string{"serve"}, "serve"},
	}

	for _, tc := range tests {
		// Find returns the Command struct and the remaining args
		cmd, _, err := baseCmd.Find(tc.args)

		if err != nil {
			t.Fatalf("Failed to find command %v: %v", tc.args, err)
		}

		if cmd.Name() != tc.expectedName {
			t.Errorf("Expected command name %q, got %q", tc.expectedName, cmd.Name())
		}
	}
}

func TestIgnoreUnknownToolsFlag(t *testing.T) {
	invalidContent := `
kind: tool
name: invalid_tool
type: unregistered-tool-type
source: my-http
description: "A tool with unregistered type"
---
kind: source
name: my-http
type: http
baseUrl: http://example.com
`
	invalidFile := filepath.Join(t.TempDir(), "invalid.yaml")
	if err := os.WriteFile(invalidFile, []byte(invalidContent), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("without ignore flag fails", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, _, _, err := invokeCommandWithContext(ctx, []string{"--config", invalidFile})
		if err == nil {
			t.Fatalf("expected error due to unregistered tool type, got nil")
		}
		if !strings.Contains(err.Error(), "unknown tool type") {
			t.Errorf("expected error containing 'unknown tool type', got: %v", err)
		}
	})

	t.Run("with ignore flag succeeds and skips tool", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, opts, output, err := invokeCommandWithContext(ctx, []string{"--config", invalidFile, "--ignore-unknown-tools"})
		if err != nil && err != context.DeadlineExceeded && err != context.Canceled {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(output, "Server ready to serve!") {
			t.Errorf("server did not start successfully. Output:\n%s", output)
		}
		if _, ok := opts.Cfg.ToolConfigs["invalid_tool"]; ok {
			t.Errorf("expected 'invalid_tool' to be skipped and filtered out, but it was found in ToolConfigs")
		}
	})
}

func TestMCPAuthEnableAPIClashCLI(t *testing.T) {
	tempDir := t.TempDir()
	configFile := filepath.Join(tempDir, "config.yaml")
	configContent := `
authServices:
  generic1:
    type: generic
    audience: aud
    mcpEnabled: true
    authorizationServer: https://example.com/oauth
`
	if err := os.WriteFile(configFile, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write temp config file: %v", err)
	}

	buf := new(bytes.Buffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	cmd := NewCommand(opts)
	cmd.SetArgs([]string{"--config", configFile, "--enable-api"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when running with MCP Auth and --enable-api, got nil")
	}
	if !strings.Contains(err.Error(), "MCP Auth cannot be enabled together with the legacy HTTP API") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestBigtablePrebuiltCLI(t *testing.T) {
	t.Run("missing BIGTABLE_PROJECT fails", func(t *testing.T) {
		os.Unsetenv("BIGTABLE_PROJECT")
		t.Setenv("BIGTABLE_INSTANCE", "test-instance")
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, _, _, err := invokeCommandWithContext(ctx, []string{"--prebuilt", "bigtable"})
		if err == nil {
			t.Fatal("expected error when BIGTABLE_PROJECT is unset, got nil")
		}
		if !strings.Contains(err.Error(), "BIGTABLE_PROJECT") {
			t.Errorf("expected error message to mention BIGTABLE_PROJECT, got: %v", err)
		}
	})

	t.Run("missing BIGTABLE_INSTANCE fails", func(t *testing.T) {
		t.Setenv("BIGTABLE_PROJECT", "test-project")
		os.Unsetenv("BIGTABLE_INSTANCE")
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, _, _, err := invokeCommandWithContext(ctx, []string{"--prebuilt", "bigtable"})
		if err == nil {
			t.Fatal("expected error when BIGTABLE_INSTANCE is unset, got nil")
		}
		if !strings.Contains(err.Error(), "BIGTABLE_INSTANCE") {
			t.Errorf("expected error message to mention BIGTABLE_INSTANCE, got: %v", err)
		}
	})

	t.Setenv("BIGTABLE_PROJECT", "test-project")
	t.Setenv("BIGTABLE_INSTANCE", "test-instance")
	t.Setenv("BIGTABLE_EMULATOR_HOST", "localhost:8086")

	testCases := []struct {
		desc         string
		args         []string
		wantErr      bool
		errString    string
		wantTools    int
		wantGroups   []string
		mustHaveTool string
	}{
		{
			desc:         "full bigtable prebuilt loads all 27 tools and 3 groups",
			args:         []string{"--prebuilt", "bigtable"},
			wantTools:    27,
			wantGroups:   []string{"admin", "data", "views"},
			mustHaveTool: "execute_sql",
		},
		{
			desc:         "bigtable/admin group loads 10 admin tools",
			args:         []string{"--prebuilt", "bigtable/admin"},
			wantTools:    10,
			wantGroups:   []string{"admin"},
			mustHaveTool: "create_instance",
		},
		{
			desc:         "bigtable/data group loads 7 data tools",
			args:         []string{"--prebuilt", "bigtable/data"},
			wantTools:    7,
			wantGroups:   []string{"data"},
			mustHaveTool: "list_schemas",
		},
		{
			desc:         "bigtable/views group loads 10 view tools",
			args:         []string{"--prebuilt", "bigtable/views"},
			wantTools:    10,
			wantGroups:   []string{"views"},
			mustHaveTool: "create_logical_view",
		},
		{
			desc:      "nonexistent bigtable group fails",
			args:      []string{"--prebuilt", "bigtable/nonexistent"},
			wantErr:   true,
			errString: "toolset 'nonexistent' not found in prebuilt configuration 'bigtable'",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()

			_, opts, output, err := invokeCommandWithContext(ctx, tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error but got nil")
				}
				if !strings.Contains(err.Error(), tc.errString) {
					t.Errorf("expected error containing %q, got %q", tc.errString, err.Error())
				}
				return
			}

			if err != nil && err != context.DeadlineExceeded && err != context.Canceled {
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(output, "Server ready to serve!") {
				t.Errorf("server did not start successfully. Output:\n%s", output)
			}
			if _, ok := opts.Cfg.SourceConfigs["bigtable-source"]; !ok {
				t.Errorf("expected source 'bigtable-source' in SourceConfigs")
			}
			if len(opts.Cfg.ToolConfigs) != tc.wantTools {
				t.Errorf("expected %d tools in ToolConfigs, got %d", tc.wantTools, len(opts.Cfg.ToolConfigs))
			}
			if _, ok := opts.Cfg.ToolConfigs[tc.mustHaveTool]; !ok {
				t.Errorf("expected tool %q in ToolConfigs, not found", tc.mustHaveTool)
			}
			for _, grp := range tc.wantGroups {
				if _, ok := opts.Cfg.GroupConfigs[grp]; !ok {
					t.Errorf("expected group %q in GroupConfigs, not found", grp)
				}
			}
		})
	}
}
