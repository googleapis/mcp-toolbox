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

package tools_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

// Compile-time check: MockToolConfig satisfies ToolMeta.
var _ tools.ToolMeta = testutils.MockToolConfig{}

func TestConfigBaseAnnotationsYAML(t *testing.T) {
	data := []byte(`name: my-tool
annotations:
  readOnlyHint: true
  destructiveHint: false
`)
	var cfg struct {
		tools.ConfigBase `yaml:",inline"`
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	want := &tools.ToolAnnotations{
		ReadOnlyHint:    testutils.BoolPtr(true),
		DestructiveHint: testutils.BoolPtr(false),
	}
	if diff := cmp.Diff(want, cfg.Annotations); diff != "" {
		t.Errorf("ConfigBase.Annotations mismatch (-want +got):\n%s", diff)
	}
}

func newBaseTool() (tools.BaseTool[testutils.MockToolConfig], tools.Manifest) {
	cfg := testutils.MockToolConfig{
		ConfigBase: tools.ConfigBase{
			Name:           "my-tool",
			Description:    "my tool description",
			AuthRequired:   []string{"google"},
			ScopesRequired: []string{"scope-a", "scope-b"},
		},
		Source: "my-source",
	}
	manifest := tools.Manifest{
		Description:  "manifest description",
		AuthRequired: []string{"google"},
	}
	b := tools.NewBaseTool(
		cfg,
		tools.NewReadOnlyAnnotations(),
		manifest,
		parameters.Parameters{parameters.NewStringParameter("p1", "first param")},
	)
	return b, manifest
}

func TestBaseToolGetters(t *testing.T) {
	b, wantManifest := newBaseTool()

	if got, want := b.GetName(), "my-tool"; got != want {
		t.Errorf("GetName() = %q, want %q", got, want)
	}
	if got, want := b.GetSourceName(), "my-source"; got != want {
		t.Errorf("GetSourceName() = %q, want %q", got, want)
	}
	if got, want := b.GetDescription(), "my tool description"; got != want {
		t.Errorf("GetDescription() = %q, want %q", got, want)
	}
	if diff := cmp.Diff([]string{"google"}, b.GetAuthRequired()); diff != "" {
		t.Errorf("GetAuthRequired() mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(tools.NewReadOnlyAnnotations(), b.GetAnnotations(nil)); diff != "" {
		t.Errorf("GetAnnotations() mismatch (-want +got):\n%s", diff)
	}
	gotManifest, err := b.Manifest(nil)
	if err != nil {
		t.Fatalf("Manifest() error = %v", err)
	}
	if diff := cmp.Diff(wantManifest, gotManifest); diff != "" {
		t.Errorf("Manifest() mismatch (-want +got):\n%s", diff)
	}
	p, err := b.GetParameters(nil)
	if err != nil {
		t.Fatalf("GetParameters() error = %v", err)
	}
	if len(p) != 1 || p[0].GetName() != "p1" {
		t.Errorf("GetParameters() = %+v, want one param named p1", p)
	}
	if diff := cmp.Diff([]string{"scope-a", "scope-b"}, b.GetScopesRequired()); diff != "" {
		t.Errorf("GetScopesRequired() mismatch (-want +got):\n%s", diff)
	}
}

func TestBaseToolGetSourceName(t *testing.T) {
	tcs := []struct {
		desc   string
		source string
		want   string
	}{
		{"non-empty source", "my-db", "my-db"},
		{"empty source", "", ""},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			b := tools.NewBaseTool(testutils.MockToolConfig{Source: tc.source}, nil, tools.Manifest{}, nil)
			if got := b.GetSourceName(); got != tc.want {
				t.Errorf("GetSourceName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIsAuthorized(t *testing.T) {
	tcs := []struct {
		desc         string
		authRequired []string
		verified     []string
		want         bool
	}{
		{"empty required is always authorized", nil, nil, true},
		{"empty required ignores verified", nil, []string{"foo"}, true},
		{"verified includes required", []string{"google"}, []string{"google", "github"}, true},
		{"verified missing required", []string{"google"}, []string{"github"}, false},
		{"verified empty when required non-empty", []string{"google"}, nil, false},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			b := tools.NewBaseTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{AuthRequired: tc.authRequired}}, nil, tools.Manifest{}, nil)
			if got := tools.IsAuthorized(b.GetAuthRequired(), tc.verified); got != tc.want {
				t.Errorf("IsAuthorized(%v, %v) = %v, want %v", tc.authRequired, tc.verified, got, tc.want)
			}
		})
	}
}

type clientAuthMockSource struct {
	testutils.MockSource
	useClientAuth bool
}

func (s clientAuthMockSource) UseClientAuthorization() bool {
	return s.useClientAuth
}

type oauthProxyMockSource struct {
	testutils.MockSource
	clientOAuth bool
}

var _ sources.OAuthProxySource = oauthProxyMockSource{}

func (s oauthProxyMockSource) ClientOAuthEnabled() bool { return s.clientOAuth }
func (s oauthProxyMockSource) OAuthAuthorizationEndpoint() string {
	return "https://auth.example/authorize"
}
func (s oauthProxyMockSource) OAuthTokenEndpoint() string { return "https://auth.example/token" }

type dualAuthMockSource struct {
	oauthProxyMockSource
	useClientAuth bool
}

func (s dualAuthMockSource) UseClientAuthorization() bool {
	return s.useClientAuth
}

func TestBaseToolRequiresClientAuthorization(t *testing.T) {
	sourceless := tools.NewBaseTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "sourceless"}}, nil, tools.Manifest{}, nil)
	sourced := tools.NewBaseTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "sourced"}, Source: "my-src"}, nil, tools.Manifest{}, nil)

	tcs := []struct {
		desc    string
		tool    tools.BaseTool[testutils.MockToolConfig]
		src     sources.Source
		want    bool
		wantErr bool
	}{
		{
			desc: "sourceless tool with nil source",
			tool: sourceless,
			src:  nil,
			want: false,
		},
		{
			desc: "sourceless tool with client OAuth source still checks source",
			tool: sourceless,
			src:  clientAuthMockSource{useClientAuth: true},
			want: true,
		},
		{
			desc:    "sourced tool with nil source fails closed",
			tool:    sourced,
			src:     nil,
			wantErr: true,
		},
		{
			desc: "sourced tool with non-oauth source",
			tool: sourced,
			src:  testutils.MockSource{},
			want: false,
		},
		{
			desc: "UseClientAuthorization false",
			tool: sourced,
			src:  clientAuthMockSource{useClientAuth: false},
			want: false,
		},
		{
			desc: "UseClientAuthorization true",
			tool: sourced,
			src:  clientAuthMockSource{useClientAuth: true},
			want: true,
		},
		{
			desc: "OAuthProxySource ClientOAuthEnabled false",
			tool: sourced,
			src:  oauthProxyMockSource{clientOAuth: false},
			want: false,
		},
		{
			desc: "OAuthProxySource ClientOAuthEnabled true",
			tool: sourced,
			src:  oauthProxyMockSource{clientOAuth: true},
			want: true,
		},
		{
			desc: "dual source fails closed if either reports client OAuth enabled",
			tool: sourced,
			src: dualAuthMockSource{
				oauthProxyMockSource: oauthProxyMockSource{clientOAuth: true},
				useClientAuth:        false,
			},
			want: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := tc.tool.RequiresClientAuthorization(tc.src)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("RequiresClientAuthorization() = (%v, nil), want error", got)
				}
				if got {
					t.Errorf("RequiresClientAuthorization() = true on error, want false")
				}
				return
			}
			if err != nil {
				t.Fatalf("RequiresClientAuthorization() error = %v", err)
			}
			if got != tc.want {
				t.Errorf("RequiresClientAuthorization() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBaseToolGetAuthTokenHeaderName(t *testing.T) {
	b := tools.NewBaseTool(testutils.MockToolConfig{}, nil, tools.Manifest{}, nil)
	got, err := b.GetAuthTokenHeaderName(nil)
	if err != nil {
		t.Fatalf("GetAuthTokenHeaderName() error = %v", err)
	}
	if got != "Authorization" {
		t.Errorf("GetAuthTokenHeaderName() = %q, want %q", got, "Authorization")
	}
}

func TestBaseToolEmbedParamsPassthrough(t *testing.T) {
	b := tools.NewBaseTool(
		testutils.MockToolConfig{},
		nil,
		tools.Manifest{},
		parameters.Parameters{parameters.NewStringParameter("p1", "first")},
	)
	values := parameters.ParamValues{{Name: "p1", Value: "hello"}}
	got, err := b.EmbedParams(context.Background(), values, nil)
	if err != nil {
		t.Fatalf("EmbedParams() error = %v", err)
	}
	if diff := cmp.Diff(values, got); diff != "" {
		t.Errorf("EmbedParams() mismatch (-want +got):\n%s", diff)
	}
}

func TestShouldSuppress(t *testing.T) {
	roSource := testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{ReadOnly: true}}
	rwSource := testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{ReadOnly: false}}

	tests := []struct {
		desc        string
		src         sources.Source
		annotations *tools.ToolAnnotations
		want        bool
	}{
		{
			desc:        "nil source -> not suppressed",
			src:         nil,
			annotations: tools.NewWriteAnnotations(),
			want:        false,
		},
		{
			desc:        "read-write source with write tool -> not suppressed",
			src:         rwSource,
			annotations: tools.NewWriteAnnotations(),
			want:        false,
		},
		{
			desc:        "read-only source with write tool (readOnlyHint: false) -> suppressed",
			src:         roSource,
			annotations: tools.NewWriteAnnotations(),
			want:        true,
		},
		{
			desc:        "read-only source with destructive write tool (readOnlyHint: false, destructiveHint: true) -> suppressed",
			src:         roSource,
			annotations: tools.NewDestructiveAnnotations(),
			want:        true,
		},
		{
			desc:        "read-only source with read tool (readOnlyHint: true) -> not suppressed",
			src:         roSource,
			annotations: tools.NewReadOnlyAnnotations(),
			want:        false,
		},
		{
			desc:        "read-only source with nil annotations -> not suppressed",
			src:         roSource,
			annotations: nil,
			want:        false,
		},
		{
			desc: "read-only source with custom tool explicitly setting readOnlyHint: false -> suppressed",
			src:  roSource,
			annotations: &tools.ToolAnnotations{
				ReadOnlyHint: func(b bool) *bool { return &b }(false),
			},
			want: true,
		},
		{
			desc: "read-only source with custom tool explicitly setting readOnlyHint: true -> not suppressed",
			src:  roSource,
			annotations: &tools.ToolAnnotations{
				ReadOnlyHint: func(b bool) *bool { return &b }(true),
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			cfg := testutils.MockToolConfig{
				ConfigBase: tools.ConfigBase{Name: "my-tool", Annotations: tt.annotations},
			}
			tool, err := cfg.Initialize(context.Background())
			if err != nil {
				t.Fatalf("unexpected error initializing mock tool: %v", err)
			}
			if got := tools.ShouldSuppress(context.Background(), tool, tt.src); got != tt.want {
				t.Errorf("ShouldSuppress() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConfigBase_GetToolUIMetadata(t *testing.T) {
	tests := []struct {
		name     string
		config   tools.ConfigBase
		expected *tools.ToolUIMetadata
	}{
		{
			name:     "no ui config",
			config:   tools.ConfigBase{},
			expected: nil,
		},
		{
			name: "ui config with resource",
			config: tools.ConfigBase{
				UI: &tools.ToolUIMetadata{
					Resource: "my-resource",
				},
			},
			expected: &tools.ToolUIMetadata{
				Resource:   "my-resource",
				Visibility: []tools.ToolVisibility{tools.VisibilityModel, tools.VisibilityApp},
			},
		},
		{
			name: "ui config with visibility",
			config: tools.ConfigBase{
				UI: &tools.ToolUIMetadata{
					Resource:   "my-resource",
					Visibility: []tools.ToolVisibility{tools.VisibilityApp},
				},
			},
			expected: &tools.ToolUIMetadata{
				Resource:   "my-resource",
				Visibility: []tools.ToolVisibility{tools.VisibilityApp},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.config.GetToolUIMetadata()
			if !reflect.DeepEqual(got, tc.expected) {
				t.Errorf("GetToolUIMetadata() mismatch: expected %v, got %v", tc.expected, got)
			}
		})
	}
}
