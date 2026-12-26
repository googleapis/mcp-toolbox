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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqladmin"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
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
				for name, gotErr := range map[string]error{
					"direct":          err,
					"ProcessGcpError": util.ProcessGcpError(err),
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

func TestGetWaitForOperations_ClientOAuth(t *testing.T) {
	t.Parallel()
	const connTemplate = "project={{.Project}} region={{.Region}} instance={{.Instance}} db={{.Database}} type={{.DBType}} upper={{.DBTypeUpper}}"

	tcs := []struct {
		desc              string
		accessToken       string
		opResponse        string
		instanceStatus    int
		instanceResponse  string
		wantOpsCalls      int
		wantInstanceCalls int
		wantAuth          string
		wantMessage       string
		wantRawOperation  bool
		wantNil           bool
	}{
		{
			desc:              "CREATE_DATABASE DONE reuses authenticated service to fetch instance data",
			accessToken:       "Bearer test-oauth-token",
			opResponse:        `{"name":"op-123","status":"DONE","operationType":"CREATE_DATABASE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance/databases/test-db"}`,
			instanceStatus:    http.StatusOK,
			instanceResponse:  `{"name":"test-instance","region":"us-central1","databaseVersion":"POSTGRES_15"}`,
			wantOpsCalls:      1,
			wantInstanceCalls: 1,
			wantAuth:          "Bearer test-oauth-token",
			wantMessage:       "project=test-project region=us-central1 instance=test-instance db=test-db type=postgres upper=POSTGRES",
		},
		{
			desc:              "lowercase bearer prefix reuses authenticated service with single Bearer header",
			accessToken:       "bearer test-oauth-token",
			opResponse:        `{"name":"op-123","status":"DONE","operationType":"CREATE_DATABASE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance/databases/app-db"}`,
			instanceStatus:    http.StatusOK,
			instanceResponse:  `{"name":"test-instance","region":"europe-west1","databaseVersion":"MYSQL_8_0"}`,
			wantOpsCalls:      1,
			wantInstanceCalls: 1,
			wantAuth:          "Bearer test-oauth-token",
			wantMessage:       "project=test-project region=europe-west1 instance=test-instance db=app-db type=mysql upper=MYSQL",
		},
		{
			desc:              "instance fetch HTTP error falls back to raw operation JSON",
			accessToken:       "Bearer test-oauth-token",
			opResponse:        `{"name":"op-123","status":"DONE","operationType":"CREATE_DATABASE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance/databases/test-db"}`,
			instanceStatus:    http.StatusNotFound,
			instanceResponse:  `{"error":{"code":404,"message":"not found"}}`,
			wantOpsCalls:      1,
			wantInstanceCalls: 1,
			wantAuth:          "Bearer test-oauth-token",
			wantRawOperation:  true,
		},
		{
			desc:              "non-CREATE_DATABASE DONE operation returns raw JSON without fetching instance",
			accessToken:       "Bearer test-oauth-token",
			opResponse:        `{"name":"op-123","status":"DONE","operationType":"CREATE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance"}`,
			wantOpsCalls:      1,
			wantInstanceCalls: 0,
			wantAuth:          "Bearer test-oauth-token",
			wantRawOperation:  true,
		},
		{
			desc:              "incomplete operation returns nil without fetching instance",
			accessToken:       "Bearer test-oauth-token",
			opResponse:        `{"name":"op-123","status":"RUNNING","operationType":"CREATE_DATABASE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance/databases/test-db"}`,
			wantOpsCalls:      1,
			wantInstanceCalls: 0,
			wantAuth:          "Bearer test-oauth-token",
			wantNil:           true,
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var opsCalls int
			var instanceCalls int
			var authHeaders []string

			httpClient := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					defer mu.Unlock()
					authHeaders = append(authHeaders, r.Header.Get("Authorization"))
					switch {
					case strings.HasSuffix(r.URL.Path, "/operations/op-123"):
						opsCalls++
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(tc.opResponse)),
						}, nil
					case strings.HasSuffix(r.URL.Path, "/instances/test-instance"):
						instanceCalls++
						status := tc.instanceStatus
						if status == 0 {
							status = http.StatusOK
						}
						return &http.Response{
							StatusCode: status,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(tc.instanceResponse)),
						}, nil
					default:
						return &http.Response{
							StatusCode: http.StatusNotFound,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{}`)),
						}, nil
					}
				}),
			}

			baseCtx, err := testutils.ContextWithNewLogger()
			if err != nil {
				t.Fatalf("ContextWithNewLogger failed: %v", err)
			}
			ctx := context.WithValue(baseCtx, oauth2.HTTPClient, httpClient)

			src := &cloudsqladmin.Source{
				Config: cloudsqladmin.Config{
					Name:           "my-cloud-sql-admin",
					Type:           cloudsqladmin.SourceType,
					UseClientOAuth: true,
				},
			}

			svc, err := src.GetService(ctx, tc.accessToken)
			if err != nil {
				t.Fatalf("GetService(%q) failed: %v", tc.accessToken, err)
			}

			got, err := src.GetWaitForOperations(ctx, svc, "test-project", "op-123", connTemplate, time.Millisecond)
			if err != nil {
				t.Fatalf("GetWaitForOperations failed: %v", err)
			}

			mu.Lock()
			gotOpsCalls := opsCalls
			gotInstanceCalls := instanceCalls
			gotAuthHeaders := append([]string(nil), authHeaders...)
			mu.Unlock()

			if gotOpsCalls != tc.wantOpsCalls {
				t.Errorf("operations calls = %d, want %d", gotOpsCalls, tc.wantOpsCalls)
			}
			if gotInstanceCalls != tc.wantInstanceCalls {
				t.Errorf("instances calls = %d, want %d", gotInstanceCalls, tc.wantInstanceCalls)
			}
			for i, auth := range gotAuthHeaders {
				if auth != tc.wantAuth {
					t.Errorf("request %d Authorization header = %q, want %q", i, auth, tc.wantAuth)
				}
			}

			if tc.wantNil {
				if got != nil {
					t.Fatalf("GetWaitForOperations = %#v, want nil", got)
				}
				return
			}

			gotStr, ok := got.(string)
			if !ok {
				t.Fatalf("GetWaitForOperations returned %T (%#v), want string", got, got)
			}
			if tc.wantRawOperation {
				var wantObj, gotObj map[string]any
				if err := json.Unmarshal([]byte(tc.opResponse), &wantObj); err != nil {
					t.Fatalf("unmarshal want op: %v", err)
				}
				if err := json.Unmarshal([]byte(gotStr), &gotObj); err != nil {
					t.Fatalf("GetWaitForOperations returned non-JSON %q: %v", gotStr, err)
				}
				if diff := cmp.Diff(wantObj, gotObj); diff != "" {
					t.Errorf("raw operation mismatch (-want +got):\n%s", diff)
				}
				return
			}
			if gotStr != tc.wantMessage {
				t.Errorf("GetWaitForOperations = %q, want %q", gotStr, tc.wantMessage)
			}
		})
	}
}

func TestGetWaitForOperations_NilService(t *testing.T) {
	t.Parallel()
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("ContextWithNewLogger failed: %v", err)
	}
	src := &cloudsqladmin.Source{
		Config: cloudsqladmin.Config{
			Name:           "my-cloud-sql-admin",
			Type:           cloudsqladmin.SourceType,
			UseClientOAuth: true,
		},
	}
	if _, err := src.GetWaitForOperations(ctx, nil, "test-project", "op-123", "", time.Millisecond); err == nil {
		t.Fatal("expected error when service is nil, got nil")
	}
}
