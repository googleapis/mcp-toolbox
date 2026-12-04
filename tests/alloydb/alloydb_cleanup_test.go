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

package alloydb

import (
	"net/http"
	"strings"
	"testing"
)

func TestValidateResourceNames(t *testing.T) {
	ownCluster := "projects/p1/locations/us-central1/clusters/my-cluster"

	tcs := []struct {
		name         string
		got          []string
		wantPrefix   string
		wantContains []string
		wantErrPart  string
	}{
		{
			name: "shared project clusters inside scope",
			got: []string{
				ownCluster,
				"projects/p1/locations/us-central1/clusters/other-cluster",
			},
			wantPrefix:   "projects/p1/locations/us-central1/clusters/",
			wantContains: []string{ownCluster},
		},
		{
			name: "rejects cluster outside scope including location prefix collision",
			got: []string{
				ownCluster,
				"projects/p1/locations/us-central10/clusters/other-cluster",
			},
			wantPrefix:   "projects/p1/locations/us-central1/clusters/",
			wantContains: []string{ownCluster},
			wantErrPart:  "outside the requested scope",
		},
		{
			name: "rejects missing own cluster",
			got: []string{
				"projects/p1/locations/us-central1/clusters/other-cluster",
			},
			wantPrefix:   "projects/p1/locations/us-central1/clusters/",
			wantContains: []string{ownCluster},
			wantErrPart:  "not found in",
		},
		{
			name: "negative case allows empty result",
			got:  nil,
		},
		{
			name:        "negative case rejects unexpected resources",
			got:         []string{ownCluster},
			wantErrPart: "expected no resources",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateResourceNames(tc.got, tc.wantPrefix, tc.wantContains)
			if tc.wantErrPart == "" {
				if len(errs) != 0 {
					t.Fatalf("expected no errors, got %v", errs)
				}
				return
			}
			if len(errs) == 0 || !strings.Contains(strings.Join(errs, "; "), tc.wantErrPart) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErrPart, errs)
			}
		})
	}
}

type noopRoundTripper struct{}

func (noopRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, http.ErrNotSupported
}

// This test mutates http.DefaultClient.Transport via setupTestServer helpers
// and must not run with t.Parallel.
func TestSetupTestServerCleanup(t *testing.T) {
	saved := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = saved })

	setupFns := []struct {
		name string
		fn   func(*testing.T, string) func()
	}{
		{name: "legacy", fn: setupTestServer},
		{name: "mcp", fn: setupTestServerMCP},
	}

	for _, sf := range setupFns {
		t.Run(sf.name+"/restores nil transport via t.Cleanup", func(t *testing.T) {
			http.DefaultClient.Transport = nil
			t.Run("subtest", func(t *testing.T) {
				_ = sf.fn(t, "clusterId")
				if http.DefaultClient.Transport == nil {
					t.Fatalf("expected mock transport to be installed")
				}
			})
			if http.DefaultClient.Transport != nil {
				t.Fatalf("expected http.DefaultClient.Transport to be restored to nil, got %T", http.DefaultClient.Transport)
			}
		})

		t.Run(sf.name+"/restores custom transport via returned cleanup and t.Cleanup", func(t *testing.T) {
			custom := noopRoundTripper{}
			http.DefaultClient.Transport = custom
			t.Run("subtest", func(t *testing.T) {
				cleanup := sf.fn(t, "clusterId")
				cleanup()
				if http.DefaultClient.Transport != custom {
					t.Fatalf("expected returned cleanup to restore custom transport, got %T", http.DefaultClient.Transport)
				}
			})
			if http.DefaultClient.Transport != custom {
				t.Fatalf("expected t.Cleanup to keep custom transport restored, got %T", http.DefaultClient.Transport)
			}
		})
	}
}

