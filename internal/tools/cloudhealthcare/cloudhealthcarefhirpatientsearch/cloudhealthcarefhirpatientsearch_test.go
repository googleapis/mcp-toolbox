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

package fhirpatientsearch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	fhirpatientsearch "github.com/googleapis/mcp-toolbox/internal/tools/cloudhealthcare/cloudhealthcarefhirpatientsearch"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/healthcare/v1"
	"google.golang.org/api/option"
)

func TestParseFromYamlHealthcareFHIRPatientSearch(t *testing.T) {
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
            name: example_tool
            type: cloud-healthcare-fhir-patient-search
            source: my-instance
            description: some description
			`,
			want: server.ToolConfigs{
				"example_tool": fhirpatientsearch.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "cloud-healthcare-fhir-patient-search",
					Source: "my-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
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

// mockSource sends the search options through a real Cloud Healthcare client,
// so a test can read the query string the API would receive.
type mockSource struct {
	sources.Source
	svc *healthcare.Service
}

func (m mockSource) AllowedFHIRStores() map[string]struct{} { return nil }
func (m mockSource) UseClientAuthorization() bool           { return false }

func (m mockSource) FHIRPatientSearch(storeID, _ string, opts []googleapi.CallOption) (any, error) {
	parent := "projects/p/locations/l/datasets/d/fhirStores/" + storeID
	resp, err := m.svc.Projects.Locations.Datasets.FhirStores.Fhir.SearchType(parent, "Patient", http.NoBody).Do(opts...)
	if err != nil {
		return nil, err
	}
	return nil, resp.Body.Close()
}

func TestInvokeNameSearch(t *testing.T) {
	tcs := []struct {
		desc string
		name string
		want []string
	}{
		{
			desc: "single word",
			name: "Smith",
			want: []string{"Smith"},
		},
		{
			desc: "given and family name",
			name: "John Smith",
			want: []string{"John", "Smith"},
		},
		{
			desc: "extra whitespace",
			name: " John  Smith ",
			want: []string{"John", "Smith"},
		},
		{
			desc: "whitespace only",
			name: "  ",
			want: nil,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			ctx := context.Background()
			var got []string
			var called bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				got = r.URL.Query()["name"]
				w.Header().Set("Content-Type", "application/fhir+json")
				_, _ = w.Write([]byte(`{"resourceType":"Bundle","type":"searchset","total":0}`))
			}))
			defer ts.Close()

			svc, err := healthcare.NewService(ctx, option.WithEndpoint(ts.URL), option.WithoutAuthentication())
			if err != nil {
				t.Fatalf("unable to create healthcare service: %s", err)
			}
			cfg := fhirpatientsearch.Config{
				ConfigBase: tools.ConfigBase{Name: "example_tool", Description: "some description"},
				Type:       "cloud-healthcare-fhir-patient-search",
				Source:     "my-instance",
			}
			tool, err := cfg.Initialize(ctx)
			if err != nil {
				t.Fatalf("unable to initialize tool: %s", err)
			}
			params := parameters.ParamValues{
				{Name: "storeID", Value: "my-store"},
				{Name: "name", Value: tc.name},
			}
			if _, err := tool.Invoke(ctx, mockSource{svc: svc}, params, ""); err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if !called {
				t.Fatalf("expected a search request, got none")
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect name query values: diff %v", diff)
			}
		})
	}
}
