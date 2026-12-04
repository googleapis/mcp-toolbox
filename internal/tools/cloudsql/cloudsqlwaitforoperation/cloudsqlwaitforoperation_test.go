// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudsqlwaitforoperation_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqladmin"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudsqlwaitforoperation "github.com/googleapis/mcp-toolbox/internal/tools/cloudsql/cloudsqlwaitforoperation"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"golang.org/x/oauth2"
)

func TestParseFromYaml(t *testing.T) {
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
			name: wait-for-thing
			type: cloud-sql-wait-for-operation
			source: some-source
			description: some description
			delay: 1s
			maxDelay: 5s
			multiplier: 1.5
			maxRetries: 5
			`,
			want: server.ToolConfigs{
				"wait-for-thing": cloudsqlwaitforoperation.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "wait-for-thing",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:       "cloud-sql-wait-for-operation",
					Source:     "some-source",
					Delay:      "1s",
					MaxDelay:   "5s",
					Multiplier: 1.5,
					MaxRetries: 5,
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestInvoke_ClientOAuth(t *testing.T) {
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
					Body: io.NopCloser(strings.NewReader(
						`{"name":"op-123","status":"DONE","operationType":"CREATE_DATABASE","targetLink":"https://sqladmin.googleapis.com/sql/v1/projects/test-project/instances/test-instance/databases/test-db"}`,
					)),
				}, nil
			case strings.HasSuffix(r.URL.Path, "/instances/test-instance"):
				instanceCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(
						`{"name":"test-instance","region":"us-central1","databaseVersion":"POSTGRES_15"}`,
					)),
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

	cfg := cloudsqlwaitforoperation.Config{
		ConfigBase: tools.ConfigBase{Name: "wait-for-thing"},
		Type:       "cloud-sql-wait-for-operation",
		Source:     "my-cloud-sql-admin",
		Delay:      "1ms",
		MaxDelay:   "5ms",
		Multiplier: 1.5,
		MaxRetries: 2,
	}
	tool, err := cfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	src := &cloudsqladmin.Source{
		Config: cloudsqladmin.Config{
			Name:           "my-cloud-sql-admin",
			Type:           cloudsqladmin.SourceType,
			UseClientOAuth: true,
		},
	}

	params := parameters.ParamValues{
		{Name: "project", Value: "test-project"},
		{Name: "operation", Value: "op-123"},
	}

	got, tbErr := tool.Invoke(ctx, src, params, tools.AccessToken("Bearer test-oauth-token"))
	if tbErr != nil {
		t.Fatalf("Invoke failed: %v", tbErr)
	}

	mu.Lock()
	gotOpsCalls := opsCalls
	gotInstanceCalls := instanceCalls
	gotAuthHeaders := append([]string(nil), authHeaders...)
	mu.Unlock()

	if gotOpsCalls != 1 {
		t.Errorf("operations calls = %d, want 1", gotOpsCalls)
	}
	if gotInstanceCalls != 1 {
		t.Errorf("instances calls = %d, want 1", gotInstanceCalls)
	}
	for i, auth := range gotAuthHeaders {
		if auth != "Bearer test-oauth-token" {
			t.Errorf("request %d Authorization header = %q, want %q", i, auth, "Bearer test-oauth-token")
		}
	}

	gotMsg, ok := got.(string)
	if !ok {
		t.Fatalf("Invoke returned %T (%#v), want string", got, got)
	}
	for _, wantSubstr := range []string{
		"Your Cloud SQL resource is ready.",
		`"CLOUD_SQL_POSTGRES_PROJECT": "test-project"`,
		`"CLOUD_SQL_POSTGRES_REGION": "us-central1"`,
		`"CLOUD_SQL_POSTGRES_INSTANCE": "test-instance"`,
		`"CLOUD_SQL_POSTGRES_DATABASE": "test-db"`,
	} {
		if !strings.Contains(gotMsg, wantSubstr) {
			t.Errorf("rendered message missing %q:\n%s", wantSubstr, gotMsg)
		}
	}
}
