// Copyright 2026 Google LLC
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

package cloudgda_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bigqueryapi "cloud.google.com/go/bigquery"
	bq "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"
)

func TestIsCloudGDATestAgent(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"toolbox-it-1730000000-0123abcd", true},
		{"test0123456789abcdef0123456789abcdef", true},
		{"toolbox-it-manual", false},
		{"toolbox-it-173000000-0123abcd", false},
		{"toolbox-it-1730000000-0123abcg", false},
		{"toolbox-it-1730000000-0123abcd-extra", false},
		{"prefix-toolbox-it-1730000000-0123abcd", false},
		{"test-manual", false},
		{"test-eval", false},
		{"test-1730000000-0123abcd", false},
		{"test0123456789abcdef0123456789abcde", false},
		{"test0123456789abcdef0123456789abcdef0", false},
		{"test0123456789abcdef0123456789abcdeg", false},
		{"prefix-test0123456789abcdef0123456789abcdef", false},
		{"", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if got := isCloudGDATestAgent(tc.id); got != tc.want {
				t.Errorf("isCloudGDATestAgent(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

func TestIsCloudGDAOrphan(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		created time.Time
		want    bool
	}{
		{"stale", now.Add(-cloudGDAOrphanTTL - time.Second), true},
		{"boundary", now.Add(-cloudGDAOrphanTTL), false},
		{"fresh", now.Add(-time.Minute), false},
		{"future", now.Add(time.Hour), false},
		{"missing", time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCloudGDAOrphan(tc.created, now); got != tc.want {
				t.Errorf("isCloudGDAOrphan(%v, %v) = %v, want %v", tc.created, now, got, tc.want)
			}
		})
	}
}

func TestCleanupOldDatasets(t *testing.T) {
	const (
		zeroID         = "toolbox_it_cloudgda_0123456789abcdef0123456789abcde0"
		boundaryID     = "toolbox_it_cloudgda_0123456789abcdef0123456789abcde1"
		staleID        = "toolbox_it_cloudgda_0123456789abcdef0123456789abcde2"
		legacyID       = "data_agent_test_0123456789abcdef0123456789abcde3"
		freshID        = "toolbox_it_cloudgda_0123456789abcdef0123456789abcde4"
		project        = "test-project"
		datasetsPrefix = "/projects/" + project + "/datasets"
	)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	creationTimes := map[string]time.Time{
		zeroID:               time.Time{},
		boundaryID:           now.Add(-cloudGDAOrphanTTL),
		staleID:              now.Add(-4 * time.Hour),
		legacyID:             now.Add(-5 * time.Hour),
		freshID:              now.Add(-15 * time.Minute),
		"production_dataset": now.Add(-48 * time.Hour),
	}

	var (
		mu              sync.Mutex
		metadataFetched []string
		deleted         []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == datasetsPrefix:
			resp := &bq.DatasetList{}
			for _, id := range []string{staleID, legacyID, freshID, zeroID, boundaryID,
				"production_dataset", "toolbox_it_other_suite", "data_agent_test_manual",
				"toolbox_it_cloudgda_manual", staleID + "0", legacyID + "-extra",
				staleID[:len(staleID)-1], legacyID[:len(legacyID)-1] + "g"} {
				resp.Datasets = append(resp.Datasets, &bq.DatasetListDatasets{
					DatasetReference: &bq.DatasetReference{ProjectId: project, DatasetId: id},
				})
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, datasetsPrefix+"/"):
			if gotView := r.URL.Query().Get("datasetView"); gotView != string(bigqueryapi.DatasetMetadataView) {
				t.Errorf("expected datasetView=%q on %s, got %q", bigqueryapi.DatasetMetadataView, r.URL.Path, gotView)
			}
			datasetID := strings.TrimPrefix(r.URL.Path, datasetsPrefix+"/")
			mu.Lock()
			metadataFetched = append(metadataFetched, datasetID)
			mu.Unlock()
			created, ok := creationTimes[datasetID]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Not found"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(&bq.Dataset{
				DatasetReference: &bq.DatasetReference{ProjectId: project, DatasetId: datasetID},
				CreationTime: func() int64 {
					if created.IsZero() {
						return 0
					}
					return created.UnixMilli()
				}(),
			})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, datasetsPrefix+"/"):
			if r.URL.Query().Get("deleteContents") != "true" {
				t.Errorf("expected deleteContents=true on %s, got query %q", r.URL.Path, r.URL.RawQuery)
			}
			datasetID := strings.TrimPrefix(r.URL.Path, datasetsPrefix+"/")
			mu.Lock()
			deleted = append(deleted, datasetID)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	ctx := context.Background()
	client, err := bigqueryapi.NewClient(ctx, project, option.WithoutAuthentication(), option.WithEndpoint(srv.URL))
	if err != nil {
		t.Fatalf("bigquery.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	cleanupOldDatasets(ctx, client, now)

	wantFetched := []string{staleID, legacyID, freshID, zeroID, boundaryID}
	if !slices.Equal(metadataFetched, wantFetched) {
		t.Errorf("fetched dataset metadata = %v, want %v", metadataFetched, wantFetched)
	}
	wantDeleted := []string{staleID, legacyID}
	if !slices.Equal(deleted, wantDeleted) {
		t.Errorf("deleted datasets = %v, want %v", deleted, wantDeleted)
	}
}
