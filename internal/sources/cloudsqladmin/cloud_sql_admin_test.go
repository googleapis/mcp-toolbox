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

package cloudsqladmin_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqladmin"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"golang.org/x/oauth2"
)

func TestParseFromYamlCloudSQLAdmin(t *testing.T) {
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-cloud-sql-admin-instance
			type: cloud-sql-admin
			`,
			want: map[string]sources.SourceConfig{
				"my-cloud-sql-admin-instance": cloudsqladmin.Config{
					Name:           "my-cloud-sql-admin-instance",
					Type:           cloudsqladmin.SourceType,
					UseClientOAuth: false,
				},
			},
		},
		{
			desc: "use client auth example",
			in: `
			kind: source
			name: my-cloud-sql-admin-instance
			type: cloud-sql-admin
			useClientOAuth: true
			`,
			want: map[string]sources.SourceConfig{
				"my-cloud-sql-admin-instance": cloudsqladmin.Config{
					Name:           "my-cloud-sql-admin-instance",
					Type:           cloudsqladmin.SourceType,
					UseClientOAuth: true,
				},
			},
		},
		{
			desc: "readOnly set to true",
			in: `
			kind: source
			name: my-cloud-sql-admin-instance
			type: cloud-sql-admin
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-cloud-sql-admin-instance": cloudsqladmin.Config{
					Name:           "my-cloud-sql-admin-instance",
					Type:           cloudsqladmin.SourceType,
					UseClientOAuth: false,
					ReadOnly:       true,
				},
			},
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
			}
			for _, sc := range got {
				if cfg, ok := sc.(cloudsqladmin.Config); ok {
					src := &cloudsqladmin.Source{Config: cfg}
					if src.IsReadOnly() != cfg.ReadOnly {
						t.Errorf("IsReadOnly() = %v, want %v", src.IsReadOnly(), cfg.ReadOnly)
					}
				}
			}
		})
	}
}

func TestFailParseFromYaml(t *testing.T) {
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-cloud-sql-admin-instance
			type: cloud-sql-admin
			project: test-project
			`,
			err: "error unmarshaling source: unable to parse source \"my-cloud-sql-admin-instance\" as \"cloud-sql-admin\": [2:1] unknown field \"project\"\n   1 | name: my-cloud-sql-admin-instance\n>  2 | project: test-project\n       ^\n   3 | type: cloud-sql-admin",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-cloud-sql-admin-instance
			useClientOAuth: true
			`,
			err: "error unmarshaling source: missing 'type' field or it is not a string",
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestGetService_BearerToken(t *testing.T) {
	t.Parallel()
	tcs := []struct {
		desc        string
		accessToken string
		wantAuth    string
		wantErr     bool
	}{
		{
			desc:        "valid Bearer token sends single Bearer prefix",
			accessToken: "Bearer test-oauth-token",
			wantAuth:    "Bearer test-oauth-token",
		},
		{
			desc:        "lowercase bearer prefix sends single Bearer prefix",
			accessToken: "bearer test-oauth-token",
			wantAuth:    "Bearer test-oauth-token",
		},
		{
			desc:        "empty token returns error",
			accessToken: "",
			wantErr:     true,
		},
		{
			desc:        "missing Bearer prefix returns error",
			accessToken: "test-oauth-token",
			wantErr:     true,
		},
		{
			desc:        "wrong auth scheme returns error",
			accessToken: "Basic dXNlcjpwYXNz",
			wantErr:     true,
		},
		{
			desc:        "malformed Bearer header with extra parts returns error",
			accessToken: "Bearer extra parts",
			wantErr:     true,
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			var gotAuth string
			var called bool
			httpClient := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					called = true
					gotAuth = r.Header.Get("Authorization")
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"name":"test-instance"}`)),
					}, nil
				}),
			}
			ctx := context.WithValue(context.Background(), oauth2.HTTPClient, httpClient)
			src := &cloudsqladmin.Source{
				Config: cloudsqladmin.Config{
					Name:           "my-cloud-sql-admin",
					Type:           cloudsqladmin.SourceType,
					UseClientOAuth: true,
				},
			}

			svc, err := src.GetService(ctx, tc.accessToken)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.accessToken)
				}
				if called {
					t.Fatalf("expected no outbound HTTP request on invalid token")
				}
				return
			}
			if err != nil {
				t.Fatalf("GetService(%q) failed: %v", tc.accessToken, err)
			}

			if _, err := svc.Instances.Get("test-project", "test-instance").Context(ctx).Do(); err != nil {
				t.Fatalf("Instances.Get failed: %v", err)
			}
			if !called {
				t.Fatal("expected outbound HTTP request, got none")
			}
			if gotAuth != tc.wantAuth {
				t.Errorf("Authorization header = %q, want %q", gotAuth, tc.wantAuth)
			}
		})
	}
}
