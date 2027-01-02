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

package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/alloydbadmin"
	"github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudhealthcare"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudloggingadmin"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudmonitoring"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqladmin"
	"github.com/googleapis/mcp-toolbox/internal/sources/looker"
	"github.com/googleapis/mcp-toolbox/internal/sources/spanner"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"go.opentelemetry.io/otel/trace"
)

// recordingSourceConfig records whether Initialize was called, so tests can
// check that a rejected config never opens a source connection. It implements
// sources.ClientOAuthConfig, and clientOAuth sets what it reports.
type recordingSourceConfig struct {
	sourceType  string
	clientOAuth bool
	initialized *bool // not recorded if nil
}

var _ sources.ClientOAuthConfig = recordingSourceConfig{}

func (c recordingSourceConfig) SourceConfigType() string { return c.sourceType }

func (c recordingSourceConfig) UseClientAuthorization() bool { return c.clientOAuth }

func (c recordingSourceConfig) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	if c.initialized != nil {
		*c.initialized = true
	}
	return testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Type: c.sourceType}}, nil
}

// recordingToolConfig records whether Initialize was called, so tests can
// check that a rejected config never initializes any tool.
type recordingToolConfig struct {
	name        string
	toolType    string
	source      string
	initialized *bool
}

func (c recordingToolConfig) ToolConfigType() string {
	if c.toolType != "" {
		return c.toolType
	}
	return "mock-tool"
}

func (c recordingToolConfig) GetSourceName() string { return c.source }

func (c recordingToolConfig) Initialize(ctx context.Context) (tools.Tool, error) {
	*c.initialized = true
	return testutils.MockToolConfig{
		ConfigBase: tools.ConfigBase{Name: c.name, Description: "mock tool"},
		Type:       c.ToolConfigType(),
		Source:     c.source,
	}.Initialize(ctx)
}

// errLines joins lines with newlines to build a multi-line error message.
func errLines(lines ...string) string {
	return strings.Join(lines, "\n")
}

// errString returns err.Error(), or "" if err is nil.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestCheckRestrictions(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)
	l, err := util.LoggerFromContext(ctx)
	if err != nil {
		t.Fatalf("error getting logger: %s", err)
	}

	defaultSources := SourceConfigs{
		"pg":    testutils.MockSourceConfig{Name: "pg", Type: "cloud-sql-postgres"},
		"bq":    testutils.MockSourceConfig{Name: "bq", Type: "bigquery"},
		"local": testutils.MockSourceConfig{Name: "local", Type: "sqlite"},
	}
	defaultTools := ToolConfigs{
		"list":    testutils.MockToolConfig{Type: "postgres-list-tables"},
		"exec":    testutils.MockToolConfig{Type: "postgres-execute-sql"},
		"sleeper": testutils.MockToolConfig{Type: "wait"},
	}
	gcpSources := make(SourceConfigs, len(sourcePresets["gcp-sources"]))
	for _, st := range sourcePresets["gcp-sources"] {
		gcpSources[st] = testutils.MockSourceConfig{Name: st, Type: st}
	}
	// clientOAuthSources has two sources that use client OAuth (bq, sp), one
	// that supports it but has it off (mon), and one that does not support
	// it (pg).
	clientOAuthSources := SourceConfigs{
		"pg":  testutils.MockSourceConfig{Name: "pg", Type: "cloud-sql-postgres"},
		"bq":  recordingSourceConfig{sourceType: "bigquery", clientOAuth: true},
		"sp":  recordingSourceConfig{sourceType: "spanner", clientOAuth: true},
		"mon": recordingSourceConfig{sourceType: "cloud-monitoring"},
	}

	tests := []struct {
		name               string
		allowedSources     []string
		disallowedTools    []string
		disableClientOAuth bool
		sources            SourceConfigs // defaultSources if nil
		tools              ToolConfigs   // defaultTools if nil
		wantErr            string
	}{
		{
			name: "no restrictions",
		},
		{
			name:            "empty and whitespace-only entries mean no restriction",
			allowedSources:  []string{"", "   "},
			disallowedTools: []string{"", "   "},
		},
		{
			name:           "allowlisted source types pass",
			allowedSources: []string{"cloud-sql-postgres", "bigquery", "sqlite"},
		},
		{
			name:           "allowlist matching is case-insensitive and trimmed",
			allowedSources: []string{" Cloud-SQL-Postgres ", "BigQuery", "SQLite"},
		},
		{
			name:           "sources not in allowlist are rejected in sorted order",
			allowedSources: []string{"cloud-sql-postgres"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - bq (type: bigquery)",
				"    - local (type: sqlite)",
			),
		},
		{
			name:           "gcp-sources alone rejects non-gcp sources",
			allowedSources: []string{"gcp-sources"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - local (type: sqlite)",
			),
		},
		{
			name:           "gcp-sources allows every gcp source type",
			allowedSources: []string{"gcp-sources"},
			sources:        gcpSources,
		},
		{
			name:           "gcp-sources combined with non-overlapping source",
			allowedSources: []string{"gcp-sources", "sqlite"},
		},
		{
			name:           "gcp-sources combined with overlapping source",
			allowedSources: []string{"gcp-sources", "bigquery", "sqlite"},
		},
		{
			name:           "gcp-sources is case-insensitive and trimmed",
			allowedSources: []string{" GCP-Sources ", "sqlite"},
		},
		{
			name:            "tools not in denylist pass",
			disallowedTools: []string{"spanner-execute-sql"},
		},
		{
			name:            "denylisted tools are rejected in sorted order",
			disallowedTools: []string{"wait", "postgres-execute-sql"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - exec (type: postgres-execute-sql)",
				"    - sleeper (type: wait)",
			),
		},
		{
			name:            "denylist matching is case-insensitive and trimmed",
			disallowedTools: []string{" Postgres-Execute-SQL "},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - exec (type: postgres-execute-sql)",
			),
		},
		{
			name:            "gcp-sources is not expanded in denylist",
			disallowedTools: []string{"gcp-sources"},
			tools:           ToolConfigs{"bq-tool": testutils.MockToolConfig{Type: "bigquery"}},
		},
		{
			name:            "source and tool violations are both reported",
			allowedSources:  []string{"cloud-sql-postgres", "sqlite"},
			disallowedTools: []string{"wait"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - bq (type: bigquery)",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - sleeper (type: wait)",
			),
		},
		{
			name:           "tools using rejected sources are listed",
			allowedSources: []string{"cloud-sql-postgres"},
			tools: ToolConfigs{
				"bq-query":  testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"bq-schema": testutils.MockToolConfig{Type: "bigquery-get-table-info", Source: "bq"},
				"pg-query":  testutils.MockToolConfig{Type: "postgres-sql", Source: "pg"},
				"sleeper":   testutils.MockToolConfig{Type: "wait"},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - bq (type: bigquery), used by tools: bq-query, bq-schema",
				"    - local (type: sqlite)",
			),
		},
		{
			name:           "every tool using a rejected source is listed",
			allowedSources: []string{"cloud-sql-postgres", "sqlite"},
			tools: ToolConfigs{
				"t1": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"t2": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"t3": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"t4": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"t5": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - bq (type: bigquery), used by tools: t1, t2, t3, t4, t5",
			),
		},
		{
			name:            "denylisted tool is not listed as used by a rejected source",
			allowedSources:  []string{"cloud-sql-postgres", "sqlite"},
			disallowedTools: []string{"bigquery-execute-sql"},
			tools: ToolConfigs{
				"bq-exec":  testutils.MockToolConfig{Type: "bigquery-execute-sql", Source: "bq"},
				"bq-query": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - bq (type: bigquery), used by tools: bq-query",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - bq-exec (type: bigquery-execute-sql)",
			),
		},
		{
			name:    "client OAuth sources pass when TOOLBOX_DISABLE_CLIENT_OAUTH is unset",
			sources: clientOAuthSources,
		},
		{
			name:               "sources without client OAuth pass",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"pg":  testutils.MockSourceConfig{Name: "pg", Type: "cloud-sql-postgres"},
				"mon": recordingSourceConfig{sourceType: "cloud-monitoring"},
			},
		},
		{
			name:               "client OAuth sources are rejected in sorted order with the tools using them",
			disableClientOAuth: true,
			sources:            clientOAuthSources,
			tools: ToolConfigs{
				"bq-query":  testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"bq-schema": testutils.MockToolConfig{Type: "bigquery-get-table-info", Source: "bq"},
				"pg-query":  testutils.MockToolConfig{Type: "postgres-sql", Source: "pg"},
				"sleeper":   testutils.MockToolConfig{Type: "wait"},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"    - bq (type: bigquery), used by tools: bq-query, bq-schema",
				"    - sp (type: spanner)",
			),
		},
		{
			name:               "client OAuth, allowlist and denylist violations are all reported",
			allowedSources:     []string{"bigquery", "cloud-sql-postgres", "cloud-monitoring"},
			disallowedTools:    []string{"wait"},
			disableClientOAuth: true,
			sources:            clientOAuthSources,
			tools: ToolConfigs{
				"bq-query": testutils.MockToolConfig{Type: "bigquery-sql", Source: "bq"},
				"sp-query": testutils.MockToolConfig{Type: "spanner-sql", Source: "sp"},
				"sleeper":  testutils.MockToolConfig{Type: "wait"},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - sp (type: spanner), used by tools: sp-query",
				"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"    - bq (type: bigquery), used by tools: bq-query",
				"    - sp (type: spanner), used by tools: sp-query",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - sleeper (type: wait)",
			),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ServerConfig{
				AllowedSources:     tc.allowedSources,
				DisallowedTools:    tc.disallowedTools,
				DisableClientOAuth: tc.disableClientOAuth,
				SourceConfigs:      tc.sources,
				ToolConfigs:        tc.tools,
			}
			if cfg.SourceConfigs == nil {
				cfg.SourceConfigs = defaultSources
			}
			if cfg.ToolConfigs == nil {
				cfg.ToolConfigs = defaultTools
			}

			err := checkRestrictions(ctx, cfg, l)
			if got := errString(err); got != tc.wantErr {
				t.Errorf("checkRestrictions() error = %q, want %q", got, tc.wantErr)
			}
		})
	}
}

// TestCheckRestrictionsClientOAuthSourceTypes runs the real config of every
// source type that supports client OAuth through checkRestrictions, so each
// one is rejected from its config alone, before it is initialized.
func TestCheckRestrictionsClientOAuthSourceTypes(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)
	l, err := util.LoggerFromContext(ctx)
	if err != nil {
		t.Fatalf("error getting logger: %s", err)
	}

	tests := []struct {
		name         string
		source       sources.SourceConfig
		wantRejected string // source type in the error; "" if the source is allowed
	}{
		{name: "alloydb-admin on", source: alloydbadmin.Config{UseClientOAuth: true}, wantRejected: "alloydb-admin"},
		{name: "alloydb-admin off", source: alloydbadmin.Config{}},
		{name: "bigquery true", source: bigquery.Config{UseClientOAuth: "true"}, wantRejected: "bigquery"},
		{name: "bigquery custom header name", source: bigquery.Config{UseClientOAuth: "X-Custom-Auth"}, wantRejected: "bigquery"},
		{name: "bigquery unset", source: bigquery.Config{}},
		{name: "bigquery false", source: bigquery.Config{UseClientOAuth: "false"}},
		{name: "bigquery FALSE", source: bigquery.Config{UseClientOAuth: "FALSE"}},
		{name: "cloud-gemini-data-analytics on", source: cloudgda.Config{UseClientOAuth: true}, wantRejected: "cloud-gemini-data-analytics"},
		{name: "cloud-gemini-data-analytics off", source: cloudgda.Config{}},
		{name: "cloud-healthcare on", source: cloudhealthcare.Config{UseClientOAuth: true}, wantRejected: "cloud-healthcare"},
		{name: "cloud-healthcare off", source: cloudhealthcare.Config{}},
		{name: "cloud-logging-admin on", source: cloudloggingadmin.Config{UseClientOAuth: true}, wantRejected: "cloud-logging-admin"},
		{name: "cloud-logging-admin off", source: cloudloggingadmin.Config{}},
		{name: "cloud-monitoring on", source: cloudmonitoring.Config{UseClientOAuth: true}, wantRejected: "cloud-monitoring"},
		{name: "cloud-monitoring off", source: cloudmonitoring.Config{}},
		{name: "cloud-sql-admin on", source: cloudsqladmin.Config{UseClientOAuth: true}, wantRejected: "cloud-sql-admin"},
		{name: "cloud-sql-admin off", source: cloudsqladmin.Config{}},
		{name: "looker true", source: looker.Config{UseClientOAuth: "true"}, wantRejected: "looker"},
		{name: "looker custom header name", source: looker.Config{UseClientOAuth: "X-Looker-Token"}, wantRejected: "looker"},
		// Looker treats every value other than "false" as on, including an
		// empty value. An omitted field defaults to "false".
		{name: "looker empty string", source: looker.Config{UseClientOAuth: ""}, wantRejected: "looker"},
		{name: "looker false", source: looker.Config{UseClientOAuth: "false"}},
		{name: "looker FALSE", source: looker.Config{UseClientOAuth: "FALSE"}},
		{name: "spanner on", source: spanner.Config{UseClientOAuth: true}, wantRejected: "spanner"},
		{name: "spanner off", source: spanner.Config{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ServerConfig{
				DisableClientOAuth: true,
				SourceConfigs:      SourceConfigs{"my-source": tc.source},
			}
			wantErr := ""
			if tc.wantRejected != "" {
				wantErr = errLines(
					"config contains disallowed sources or tools:",
					"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
					"    - my-source (type: "+tc.wantRejected+")",
				)
			}

			err := checkRestrictions(ctx, cfg, l)
			if got := errString(err); got != wantErr {
				t.Errorf("checkRestrictions() error = %q, want %q", got, wantErr)
			}
		})
	}
}

func TestInitializeConfigsRestrictions(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)

	tests := []struct {
		name               string
		allowedSources     []string
		disallowedTools    []string
		disableClientOAuth bool
		sourceTypes        map[string]string // defaults to {"my-source": "mock-source"}
		clientOAuthSources []string          // names of the sources that use client OAuth
		toolSources        map[string]string // defaults to {"my-tool": "my-source"}
		wantErr            string
		wantInitialized    bool
	}{
		{
			name:            "allowed config initializes",
			allowedSources:  []string{"mock-source"},
			disallowedTools: []string{"wait"},
			wantInitialized: true,
		},
		{
			name:           "disallowed source fails before source or tool initializes",
			allowedSources: []string{"spanner"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - my-source (type: mock-source), used by tools: my-tool",
			),
		},
		{
			name:           "tool using disallowed source fails before any source or tool initializes",
			allowedSources: []string{"mock-source"},
			sourceTypes: map[string]string{
				"allowed-source":    "mock-source",
				"disallowed-source": "other-source",
			},
			toolSources: map[string]string{
				"allowed-tool":    "allowed-source",
				"disallowed-tool": "disallowed-source",
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - disallowed-source (type: other-source), used by tools: disallowed-tool",
			),
		},
		{
			name:            "disallowed tool fails before source or tool initializes",
			disallowedTools: []string{"mock-tool"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - my-tool (type: mock-tool)",
			),
		},
		{
			name:               "client OAuth source initializes when TOOLBOX_DISABLE_CLIENT_OAUTH is unset",
			clientOAuthSources: []string{"my-source"},
			wantInitialized:    true,
		},
		{
			name:               "client OAuth source fails before any source or tool initializes",
			disableClientOAuth: true,
			sourceTypes: map[string]string{
				"oauth-source": "mock-source",
				"plain-source": "mock-source",
			},
			clientOAuthSources: []string{"oauth-source"},
			toolSources: map[string]string{
				"oauth-tool": "oauth-source",
				"plain-tool": "plain-source",
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"    - oauth-source (type: mock-source), used by tools: oauth-tool",
			),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var sourceInitialized, toolInitialized bool
			sourceTypes := tc.sourceTypes
			if sourceTypes == nil {
				sourceTypes = map[string]string{"my-source": "mock-source"}
			}
			sourceConfigs := make(SourceConfigs, len(sourceTypes))
			for name, typ := range sourceTypes {
				sourceConfigs[name] = recordingSourceConfig{
					sourceType:  typ,
					clientOAuth: slices.Contains(tc.clientOAuthSources, name),
					initialized: &sourceInitialized,
				}
			}
			toolSources := tc.toolSources
			if toolSources == nil {
				toolSources = map[string]string{"my-tool": "my-source"}
			}
			toolConfigs := make(ToolConfigs, len(toolSources))
			for name, src := range toolSources {
				toolConfigs[name] = recordingToolConfig{name: name, toolType: "mock-tool", source: src, initialized: &toolInitialized}
			}
			cfg := ServerConfig{
				Version:            "0.0.0",
				AllowedSources:     tc.allowedSources,
				DisallowedTools:    tc.disallowedTools,
				DisableClientOAuth: tc.disableClientOAuth,
				SourceConfigs:      sourceConfigs,
				ToolConfigs:        toolConfigs,
			}

			_, _, _, _, _, _, _, _, err := InitializeConfigs(ctx, cfg)
			if got := errString(err); got != tc.wantErr {
				t.Errorf("InitializeConfigs() error = %q, want %q", got, tc.wantErr)
			}
			if sourceInitialized != tc.wantInitialized {
				t.Errorf("source initialized = %t, want %t", sourceInitialized, tc.wantInitialized)
			}
			if toolInitialized != tc.wantInitialized {
				t.Errorf("tool initialized = %t, want %t", toolInitialized, tc.wantInitialized)
			}
		})
	}
}

func TestInitializeOfflineConfigsRestrictions(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)

	tests := []struct {
		name               string
		allowedSources     []string
		disallowedTools    []string
		disableClientOAuth bool
		sources            SourceConfigs     // defaults to {"my-source": mock-source}
		toolSources        map[string]string // defaults to {"my-tool": "my-source"}
		wantErr            string
		wantInitialized    bool
	}{
		{
			name:            "allowed config initializes",
			allowedSources:  []string{"mock-source"},
			disallowedTools: []string{"wait"},
			wantInitialized: true,
		},
		{
			name:           "disallowed source fails before tool initializes",
			allowedSources: []string{"spanner"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - my-source (type: mock-source), used by tools: my-tool",
			),
		},
		{
			name:           "tool using disallowed source fails before any tool initializes",
			allowedSources: []string{"mock-source"},
			sources: SourceConfigs{
				"allowed-source":    testutils.MockSourceConfig{Name: "allowed-source", Type: "mock-source"},
				"disallowed-source": testutils.MockSourceConfig{Name: "disallowed-source", Type: "other-source"},
			},
			toolSources: map[string]string{
				"allowed-tool":    "allowed-source",
				"disallowed-tool": "disallowed-source",
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources not allowed by TOOLBOX_ALLOWED_SOURCES:",
				"    - disallowed-source (type: other-source), used by tools: disallowed-tool",
			),
		},
		{
			name:            "disallowed tool fails before tool initializes",
			disallowedTools: []string{"mock-tool"},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:",
				"    - my-tool (type: mock-tool)",
			),
		},
		{
			name: "client OAuth source initializes when TOOLBOX_DISABLE_CLIENT_OAUTH is unset",
			sources: SourceConfigs{
				"my-source": recordingSourceConfig{sourceType: "mock-source", clientOAuth: true},
			},
			wantInitialized: true,
		},
		{
			name:               "client OAuth source fails before tool initializes",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"my-source": recordingSourceConfig{sourceType: "mock-source", clientOAuth: true},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"    - my-source (type: mock-source), used by tools: my-tool",
			),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var toolInitialized bool
			sourceConfigs := tc.sources
			if sourceConfigs == nil {
				sourceConfigs = SourceConfigs{
					"my-source": testutils.MockSourceConfig{Name: "my-source", Type: "mock-source"},
				}
			}
			toolSources := tc.toolSources
			if toolSources == nil {
				toolSources = map[string]string{"my-tool": "my-source"}
			}
			toolConfigs := make(ToolConfigs, len(toolSources))
			for name, src := range toolSources {
				toolConfigs[name] = recordingToolConfig{name: name, toolType: "mock-tool", source: src, initialized: &toolInitialized}
			}
			cfg := ServerConfig{
				Version:            "0.0.0",
				AllowedSources:     tc.allowedSources,
				DisallowedTools:    tc.disallowedTools,
				DisableClientOAuth: tc.disableClientOAuth,
				SourceConfigs:      sourceConfigs,
				ToolConfigs:        toolConfigs,
			}

			_, _, err := InitializeOfflineConfigs(ctx, cfg)
			if got := errString(err); got != tc.wantErr {
				t.Errorf("InitializeOfflineConfigs() error = %q, want %q", got, tc.wantErr)
			}
			if toolInitialized != tc.wantInitialized {
				t.Errorf("tool initialized = %t, want %t", toolInitialized, tc.wantInitialized)
			}
		})
	}
}

// mockClientOAuthSource reports client OAuth only once initialized: its
// config, mockClientOAuthSourceConfig, does not implement
// sources.ClientOAuthConfig. It exercises the check that runs after sources
// are initialized.
type mockClientOAuthSource struct {
	testutils.MockSource
	clientOAuth bool
}

func (s mockClientOAuthSource) UseClientAuthorization() bool { return s.clientOAuth }

type mockClientOAuthSourceConfig struct {
	name        string
	sourceType  string
	clientOAuth bool
}

func (c mockClientOAuthSourceConfig) SourceConfigType() string { return c.sourceType }

func (c mockClientOAuthSourceConfig) Initialize(_ context.Context, _ trace.Tracer) (sources.Source, error) {
	return mockClientOAuthSource{
		MockSource:  testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Name: c.name, Type: c.sourceType}},
		clientOAuth: c.clientOAuth,
	}, nil
}

// mockOAuthProxySource is a sources.OAuthProxySource whose config does not
// implement sources.ClientOAuthConfig, so it is also only caught after
// sources are initialized.
type mockOAuthProxySource struct {
	testutils.MockSource
	proxyEnabled bool
}

func (s mockOAuthProxySource) ClientOAuthEnabled() bool           { return s.proxyEnabled }
func (s mockOAuthProxySource) OAuthAuthorizationEndpoint() string { return "https://example.com/auth" }
func (s mockOAuthProxySource) OAuthTokenEndpoint() string         { return "https://example.com/token" }

type mockOAuthProxySourceConfig struct {
	name         string
	sourceType   string
	proxyEnabled bool
}

func (c mockOAuthProxySourceConfig) SourceConfigType() string { return c.sourceType }

func (c mockOAuthProxySourceConfig) Initialize(_ context.Context, _ trace.Tracer) (sources.Source, error) {
	return mockOAuthProxySource{
		MockSource:   testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Name: c.name, Type: c.sourceType}},
		proxyEnabled: c.proxyEnabled,
	}, nil
}

// clientAuthRequiringTool requires client authorization whatever its source
// reports, or returns clientAuthErr when set.
type clientAuthRequiringTool struct {
	testutils.MockTool
	clientAuthErr error
}

func (t clientAuthRequiringTool) RequiresClientAuthorization(_ sources.Source) (bool, error) {
	if t.clientAuthErr != nil {
		return false, t.clientAuthErr
	}
	return true, nil
}

type clientAuthRequiringToolConfig struct {
	name          string
	source        string
	clientAuthErr error
}

func (clientAuthRequiringToolConfig) ToolConfigType() string  { return "mock-client-auth-tool" }
func (c clientAuthRequiringToolConfig) GetSourceName() string { return c.source }
func (c clientAuthRequiringToolConfig) Initialize(ctx context.Context) (tools.Tool, error) {
	t, err := testutils.MockToolConfig{
		ConfigBase: tools.ConfigBase{Name: c.name, Description: "mock tool"},
		Type:       c.ToolConfigType(),
		Source:     c.source,
	}.Initialize(ctx)
	if err != nil {
		return nil, err
	}
	return clientAuthRequiringTool{
		MockTool:      t.(testutils.MockTool),
		clientAuthErr: c.clientAuthErr,
	}, nil
}

// TestInitializeConfigsDisableClientOAuth covers the checks that run after
// initialization, for sources and tools that checkRestrictions cannot see from
// the config, and checks that a real source is rejected before it is
// initialized.
func TestInitializeConfigsDisableClientOAuth(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)

	tests := []struct {
		name               string
		disableClientOAuth bool
		sources            SourceConfigs
		tools              ToolConfigs
		wantErr            string
	}{
		{
			name:               "allowed when TOOLBOX_DISABLE_CLIENT_OAUTH is false",
			disableClientOAuth: false,
			sources: SourceConfigs{
				"oauth-src": mockClientOAuthSourceConfig{name: "oauth-src", sourceType: "bigquery", clientOAuth: true},
				"plain":     testutils.MockSourceConfig{Name: "plain", Type: "mock-source"},
			},
			tools: ToolConfigs{
				"auth-tool": clientAuthRequiringToolConfig{name: "auth-tool", source: "plain"},
			},
		},
		{
			name:               "allows sources with client oauth disabled",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"plain-src": mockClientOAuthSourceConfig{name: "plain-src", sourceType: "bigquery", clientOAuth: false},
				"proxy-off": mockOAuthProxySourceConfig{name: "proxy-off", sourceType: "looker", proxyEnabled: false},
			},
		},
		{
			name:               "rejects initialized sources that report client OAuth in sorted order",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"z-src": mockClientOAuthSourceConfig{name: "z-src", sourceType: "spanner", clientOAuth: true},
				"a-src": mockOAuthProxySourceConfig{name: "a-src", sourceType: "looker", proxyEnabled: true},
			},
			wantErr: errLines(
				"config contains sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"  - a-src (type: looker)",
				"  - z-src (type: spanner)",
			),
		},
		{
			name:               "rejects every tool requiring client authorization in sorted order",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"plain": testutils.MockSourceConfig{Name: "plain", Type: "mock-source"},
			},
			tools: ToolConfigs{
				"e-auth-tool": clientAuthRequiringToolConfig{name: "e-auth-tool", source: "plain"},
				"b-auth-tool": clientAuthRequiringToolConfig{name: "b-auth-tool", source: "plain"},
				"d-auth-tool": clientAuthRequiringToolConfig{name: "d-auth-tool", source: "plain"},
				"a-auth-tool": clientAuthRequiringToolConfig{name: "a-auth-tool", source: "plain"},
				"c-auth-tool": clientAuthRequiringToolConfig{name: "c-auth-tool", source: "plain"},
				"plain-tool":  testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "plain-tool"}, Source: "plain"},
			},
			wantErr: errLines(
				"config contains tools requiring client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"  - a-auth-tool (type: mock-client-auth-tool)",
				"  - b-auth-tool (type: mock-client-auth-tool)",
				"  - c-auth-tool (type: mock-client-auth-tool)",
				"  - d-auth-tool (type: mock-client-auth-tool)",
				"  - e-auth-tool (type: mock-client-auth-tool)",
			),
		},
		{
			name:               "returns error when checking tool client authorization fails",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"plain": testutils.MockSourceConfig{Name: "plain", Type: "mock-source"},
			},
			tools: ToolConfigs{
				"broken-tool": clientAuthRequiringToolConfig{
					name:          "broken-tool",
					source:        "plain",
					clientAuthErr: errors.New("auth check failed"),
				},
			},
			wantErr: `unable to check client authorization requirement for tool "broken-tool": auth check failed`,
		},
		{
			// Initializing this source would fail, or open a client, so the
			// exact error shows it is rejected from its config instead.
			name:               "rejects real spanner source before it is initialized",
			disableClientOAuth: true,
			sources: SourceConfigs{
				"my-spanner": spanner.Config{
					Name:           "my-spanner",
					Type:           spanner.SourceType,
					Project:        "test-proj",
					Instance:       "test-instance",
					Database:       "test-db",
					Dialect:        "googlesql",
					UseClientOAuth: true,
				},
			},
			wantErr: errLines(
				"config contains disallowed sources or tools:",
				"  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:",
				"    - my-spanner (type: spanner)",
			),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ServerConfig{
				Version:            "0.0.0",
				DisableClientOAuth: tc.disableClientOAuth,
				SourceConfigs:      tc.sources,
				ToolConfigs:        tc.tools,
			}
			_, _, _, _, _, _, _, _, err := InitializeConfigs(ctx, cfg)
			if got := errString(err); got != tc.wantErr {
				t.Errorf("InitializeConfigs() error = %q, want %q", got, tc.wantErr)
			}
		})
	}
}
