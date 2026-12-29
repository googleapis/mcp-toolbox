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

package alloydbadmin_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/alloydbadmin"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"golang.org/x/oauth2"
)

func TestParseFromYamlAlloyDBAdmin(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-alloydb-admin-instance
			type: alloydb-admin
			`,
			want: map[string]sources.SourceConfig{
				"my-alloydb-admin-instance": alloydbadmin.Config{
					Name:           "my-alloydb-admin-instance",
					Type:           alloydbadmin.SourceType,
					UseClientOAuth: false,
				},
			},
		},
		{
			desc: "use client auth example",
			in: `
			kind: source
			name: my-alloydb-admin-instance
			type: alloydb-admin
			useClientOAuth: true
			`,
			want: map[string]sources.SourceConfig{
				"my-alloydb-admin-instance": alloydbadmin.Config{
					Name:           "my-alloydb-admin-instance",
					Type:           alloydbadmin.SourceType,
					UseClientOAuth: true,
				},
			},
		},
		{
			desc: "readOnly set to true",
			in: `
			kind: source
			name: my-alloydb-admin-instance
			type: alloydb-admin
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-alloydb-admin-instance": alloydbadmin.Config{
					Name:           "my-alloydb-admin-instance",
					Type:           alloydbadmin.SourceType,
					UseClientOAuth: false,
					ReadOnly:       true,
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
			got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
			}
			for _, sc := range got {
				if cfg, ok := sc.(alloydbadmin.Config); ok {
					src := &alloydbadmin.Source{Config: cfg}
					if src.IsReadOnly() != cfg.ReadOnly {
						t.Errorf("IsReadOnly() = %v, want %v", src.IsReadOnly(), cfg.ReadOnly)
					}
				}
			}
		})
	}
}

func TestFailParseFromYaml(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-alloydb-admin-instance
			type: alloydb-admin
			project: test-project
			`,
			err: "error unmarshaling source: unable to parse source \"my-alloydb-admin-instance\" as \"alloydb-admin\": [2:1] unknown field \"project\"\n   1 | name: my-alloydb-admin-instance\n>  2 | project: test-project\n       ^\n   3 | type: alloydb-admin",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-alloydb-admin-instance
			useClientOAuth: true
			`,
			err: "error unmarshaling source: missing 'type' field or it is not a string",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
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
						Body:       io.NopCloser(strings.NewReader(`{"clusters":[]}`)),
					}, nil
				}),
			}
			ctx := context.WithValue(context.Background(), oauth2.HTTPClient, httpClient)
			src := &alloydbadmin.Source{
				Config: alloydbadmin.Config{
					Name:           "my-alloydb-admin",
					Type:           alloydbadmin.SourceType,
					UseClientOAuth: true,
				},
			}

			_, err := src.ListCluster(ctx, "test-project", "us-central1", tc.accessToken)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.accessToken)
				}
				if called {
					t.Fatalf("expected no outbound HTTP request on invalid token")
				}
				for name, gotErr := range map[string]error{
					"direct":              err,
					"ProcessGcpError":     util.ProcessGcpError(err),
					"ProcessGeneralError": util.ProcessGeneralError(err),
				} {
					var csErr *util.ClientServerError
					if !errors.As(gotErr, &csErr) {
						t.Fatalf("%s: expected ClientServerError for %q, got %T (%v)", name, tc.accessToken, gotErr, gotErr)
					}
					if csErr.Code != http.StatusUnauthorized {
						t.Fatalf("%s: expected status %d for %q, got %d", name, http.StatusUnauthorized, tc.accessToken, csErr.Code)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("ListCluster(%q) failed: %v", tc.accessToken, err)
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
