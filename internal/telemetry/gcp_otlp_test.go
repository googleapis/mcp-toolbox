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

package telemetry

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestGCPOTLPHeaders(t *testing.T) {
	tcs := []struct {
		desc    string
		project string
		want    map[string]string
	}{
		{
			desc:    "no project",
			project: "",
			want:    nil,
		},
		{
			desc:    "project set",
			project: "my-project",
			want:    map[string]string{"x-goog-user-project": "my-project"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := gcpOTLPHeaders(tc.project)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("gcpOTLPHeaders(%q) mismatch (-want +got):\n%s", tc.project, diff)
			}
		})
	}
}

type recordingExporter struct {
	metric.Exporter
	exported []*metricdata.ResourceMetrics
}

func (r *recordingExporter) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	r.exported = append(r.exported, rm)
	return nil
}

func TestPointLimitExporterPassesThroughSmallBatch(t *testing.T) {
	rec := &recordingExporter{}
	exp := newPointLimitExporter(rec, gcpOTLPMaxPointsPerRequest)

	rm := &metricdata.ResourceMetrics{
		ScopeMetrics: []metricdata.ScopeMetrics{{
			Metrics: []metricdata.Metrics{{
				Name: "toolbox.test",
				Data: metricdata.Sum[int64]{
					DataPoints: []metricdata.DataPoint[int64]{{Value: 1}},
				},
			}},
		}},
	}
	if err := exp.Export(context.Background(), rm); err != nil {
		t.Fatalf("Export() returned error: %v", err)
	}
	if len(rec.exported) != 1 || rec.exported[0] != rm {
		t.Fatalf("expected the batch to be exported once unchanged, got %d exports", len(rec.exported))
	}
}
