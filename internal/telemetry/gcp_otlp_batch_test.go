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
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
)

type batchReceiver struct {
	collector.UnimplementedMetricsServiceServer
	mu       sync.Mutex
	requests []*collector.ExportMetricsServiceRequest
}

func (r *batchReceiver) Export(_ context.Context, req *collector.ExportMetricsServiceRequest) (*collector.ExportMetricsServiceResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, req)
	return &collector.ExportMetricsServiceResponse{}, nil
}

func batchHistograms(sizes []int) (metricdata.ResourceMetrics, map[string]uint64) {
	rm := metricdata.ResourceMetrics{Resource: resource.Empty()}
	want := map[string]uint64{}
	for i, size := range sizes {
		scope := fmt.Sprintf("scope-%d", i)
		h := metricdata.Histogram[int64]{Temporality: metricdata.CumulativeTemporality}
		for j := 1; j <= size; j++ {
			id := fmt.Sprintf("%s/%d", scope, j)
			want[id] = uint64(j)
			h.DataPoints = append(h.DataPoints, metricdata.HistogramDataPoint[int64]{
				Attributes:   attribute.NewSet(attribute.String("id", id)),
				StartTime:    time.Unix(1, 0),
				Time:         time.Unix(2, 0),
				Count:        uint64(j + 1),
				Sum:          int64(j + 2),
				Bounds:       []float64{1},
				BucketCounts: []uint64{uint64(j), 1},
			})
		}
		rm.ScopeMetrics = append(rm.ScopeMetrics, metricdata.ScopeMetrics{
			Scope:   instrumentation.Scope{Name: scope},
			Metrics: []metricdata.Metrics{{Name: "toolbox.duration", Data: h}},
		})
	}
	return rm, want
}
