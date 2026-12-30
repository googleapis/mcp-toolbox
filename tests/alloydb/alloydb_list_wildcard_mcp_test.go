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
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// TestAlloyDBListWildcardMCP verifies the exact request path the list tools
// send for "-" wildcards, and that every returned resource is passed through.
// The live list tests only require the test's own resource to be present, so
// they cannot tell a wildcard request from a single-location one.
//
// It swaps http.DefaultClient.Transport and must not run with t.Parallel.
func TestAlloyDBListWildcardMCP(t *testing.T) {
	const (
		cluster1  = "projects/p1/locations/l1/clusters/c1"
		cluster2  = "projects/p1/locations/l2/clusters/c2"
		instance1 = cluster1 + "/instances/i1"
		instance2 = "projects/p1/locations/l1/clusters/c3/instances/i3"
		instance3 = cluster2 + "/instances/i2"
	)

	// Each path returns a different set, so requesting the wrong scope fails
	// on the result as well as on the path.
	responses := map[string]map[string][]string{
		"/v1/projects/p1/locations/-/clusters":               {"clusters": {cluster1, cluster2}},
		"/v1/projects/p1/locations/l1/clusters":              {"clusters": {cluster1}},
		"/v1/projects/p1/locations/-/clusters/-/instances":   {"instances": {instance1, instance2, instance3}},
		"/v1/projects/p1/locations/l1/clusters/-/instances":  {"instances": {instance1, instance2}},
		"/v1/projects/p1/locations/l1/clusters/c1/instances": {"instances": {instance1}},
	}

	requests := make(chan string, 10)
	setupMockAPIServerMCP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		response, ok := responses[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		body := map[string][]map[string]string{}
		for key, names := range response {
			for _, name := range names {
				body[key] = append(body[key], map[string]string{"name": name})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Errorf("failed to write mock response: %v", err)
		}
	}))

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)

	// Client OAuth keeps the test hermetic: the mock never checks the token, so
	// no Application Default Credentials are needed.
	toolsFile := map[string]any{
		"sources": map[string]any{
			"alloydb-admin-source": map[string]any{
				"type":           "alloydb-admin",
				"useClientOAuth": true,
			},
		},
		"tools": map[string]any{
			"alloydb-list-clusters": map[string]any{
				"type":        "alloydb-list-clusters",
				"source":      "alloydb-admin-source",
				"description": "Lists AlloyDB clusters.",
			},
			"alloydb-list-instances": map[string]any{
				"type":        "alloydb-list-instances",
				"source":      "alloydb-admin-source",
				"description": "Lists AlloyDB instances.",
			},
		},
	}
	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %v", err)
	}

	tcs := []struct {
		name     string
		tool     string
		args     map[string]any
		wantPath string
	}{
		{
			name:     "clusters in all locations",
			tool:     "alloydb-list-clusters",
			args:     map[string]any{"project": "p1", "location": "-"},
			wantPath: "/v1/projects/p1/locations/-/clusters",
		},
		{
			name:     "clusters default to all locations",
			tool:     "alloydb-list-clusters",
			args:     map[string]any{"project": "p1"},
			wantPath: "/v1/projects/p1/locations/-/clusters",
		},
		{
			name:     "clusters in one location",
			tool:     "alloydb-list-clusters",
			args:     map[string]any{"project": "p1", "location": "l1"},
			wantPath: "/v1/projects/p1/locations/l1/clusters",
		},
		{
			name:     "instances in all locations and clusters",
			tool:     "alloydb-list-instances",
			args:     map[string]any{"project": "p1", "location": "-", "cluster": "-"},
			wantPath: "/v1/projects/p1/locations/-/clusters/-/instances",
		},
		{
			name:     "instances default to all locations and clusters",
			tool:     "alloydb-list-instances",
			args:     map[string]any{"project": "p1"},
			wantPath: "/v1/projects/p1/locations/-/clusters/-/instances",
		},
		{
			name:     "instances in all clusters of one location",
			tool:     "alloydb-list-instances",
			args:     map[string]any{"project": "p1", "location": "l1", "cluster": "-"},
			wantPath: "/v1/projects/p1/locations/l1/clusters/-/instances",
		},
		{
			name:     "instances in one cluster",
			tool:     "alloydb-list-instances",
			args:     map[string]any{"project": "p1", "location": "l1", "cluster": "c1"},
			wantPath: "/v1/projects/p1/locations/l1/clusters/c1/instances",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, mcpResp, err := tests.InvokeMCPTool(t, tc.tool, tc.args, map[string]string{"Authorization": "Bearer fake-token"})
			if err != nil {
				t.Fatalf("native error executing %s: %v", tc.tool, err)
			}

			var gotRequests []string
			for len(requests) > 0 {
				gotRequests = append(gotRequests, <-requests)
			}
			if diff := cmp.Diff([]string{"GET " + tc.wantPath}, gotRequests); diff != "" {
				t.Errorf("unexpected AlloyDB API requests (-want +got):\n%s", diff)
			}

			if statusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d", statusCode)
			}
			if mcpResp.Error != nil {
				t.Fatalf("unexpected JSON-RPC error: %v", mcpResp.Error)
			}
			if mcpResp.Result.IsError || len(mcpResp.Result.Content) != 1 {
				t.Fatalf("expected one successful content item, got %+v", mcpResp.Result)
			}

			var result map[string][]struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal([]byte(mcpResp.Result.Content[0].Text), &result); err != nil {
				t.Fatalf("error parsing result JSON: %v", err)
			}
			got := map[string][]string{}
			for key, resources := range result {
				for _, resource := range resources {
					got[key] = append(got[key], resource.Name)
				}
			}
			if diff := cmp.Diff(responses[tc.wantPath], got); diff != "" {
				t.Errorf("unexpected resources (-want +got):\n%s", diff)
			}
		})
	}
}
