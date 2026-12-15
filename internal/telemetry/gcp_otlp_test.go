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
	"errors"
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
	err      error
}

func (r *recordingExporter) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	r.exported = append(r.exported, rm)
	return r.err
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

func intPoints(n int) []metricdata.DataPoint[int64] {
	pts := make([]metricdata.DataPoint[int64], n)
	for i := range pts {
		pts[i].Value = int64(i)
	}
	return pts
}

func TestPointLimitExporterSplitsMixedAggregations(t *testing.T) {
	rec := &recordingExporter{}
	exp := newPointLimitExporter(rec, 3)

	rm := &metricdata.ResourceMetrics{
		ScopeMetrics: []metricdata.ScopeMetrics{{
			Metrics: []metricdata.Metrics{
				{
					Name: "toolbox.sum",
					Unit: "1",
					Data: metricdata.Sum[int64]{
						Temporality: metricdata.DeltaTemporality,
						IsMonotonic: true,
						DataPoints:  intPoints(4),
					},
				},
				{Name: "toolbox.empty", Data: metricdata.Gauge[int64]{}},
				{
					Name: "toolbox.gauge",
					Data: metricdata.Gauge[float64]{DataPoints: make([]metricdata.DataPoint[float64], 1)},
				},
				{
					Name: "toolbox.summary",
					Data: metricdata.Summary{DataPoints: make([]metricdata.SummaryDataPoint, 2)},
				},
			},
		}},
	}
	if err := exp.Export(context.Background(), rm); err != nil {
		t.Fatalf("Export() returned error: %v", err)
	}

	type metricPoints struct {
		Name   string
		Points int
	}
	var got [][]metricPoints
	for _, req := range rec.exported {
		if n := countDataPoints(req); n > 3 {
			t.Errorf("request has %d points, want at most 3", n)
		}
		var ms []metricPoints
		for _, sm := range req.ScopeMetrics {
			for _, m := range sm.Metrics {
				ms = append(ms, metricPoints{m.Name, dataPointCount(m.Data)})
				if s, ok := m.Data.(metricdata.Sum[int64]); ok {
					if s.Temporality != metricdata.DeltaTemporality || !s.IsMonotonic || m.Unit != "1" {
						t.Errorf("sum metadata lost: %+v unit %q", s, m.Unit)
					}
				}
			}
		}
		got = append(got, ms)
	}
	want := [][]metricPoints{
		{{"toolbox.sum", 3}},
		{{"toolbox.sum", 1}, {"toolbox.empty", 0}, {"toolbox.gauge", 1}, {"toolbox.summary", 1}},
		{{"toolbox.summary", 1}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("requests mismatch (-want +got):\n%s", diff)
	}
}

func TestPointLimitExporterJoinsErrors(t *testing.T) {
	boom := errors.New("boom")
	rec := &recordingExporter{err: boom}
	exp := newPointLimitExporter(rec, 2)

	rm := &metricdata.ResourceMetrics{
		ScopeMetrics: []metricdata.ScopeMetrics{{
			Metrics: []metricdata.Metrics{{
				Name: "toolbox.sum",
				Data: metricdata.Sum[int64]{DataPoints: intPoints(5)},
			}},
		}},
	}
	err := exp.Export(context.Background(), rm)
	if !errors.Is(err, boom) {
		t.Fatalf("Export() error = %v, want it to wrap %v", err, boom)
	}
	if len(rec.exported) != 3 {
		t.Errorf("got %d requests, want 3: a failed request must not stop the rest", len(rec.exported))
	}
}
