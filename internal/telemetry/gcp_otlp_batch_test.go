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
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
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

func TestPointLimitExporterOTLP(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sizes []int
	}{
		{"at_limit", []int{200}},
		{"across_scopes", []int{120, 81}},
		{"single_histogram", []int{201}},
		{"multiple_splits", []int{401}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lis, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			receiver := &batchReceiver{}
			collector.RegisterMetricsServiceServer(server, receiver)
			go func() { _ = server.Serve(lis) }()
			defer server.Stop()

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			inner, err := otlpmetricgrpc.New(ctx,
				otlpmetricgrpc.WithEndpoint(lis.Addr().String()),
				otlpmetricgrpc.WithInsecure(),
				otlpmetricgrpc.WithRetry(otlpmetricgrpc.RetryConfig{Enabled: false}),
			)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = inner.Shutdown(ctx) }()
			exp := newPointLimitExporter(inner, gcpOTLPMaxPointsPerRequest)

			rm, want := batchHistograms(tc.sizes)
			if err := exp.Export(ctx, &rm); err != nil {
				t.Fatal(err)
			}
			receiver.mu.Lock()
			defer receiver.mu.Unlock()
			if len(want) == 200 && len(receiver.requests) != 1 {
				t.Errorf("200 points: got %d requests, want 1", len(receiver.requests))
			}
			for i, req := range receiver.requests {
				checkBatchRequest(t, i, req, want)
			}
			if len(want) != 0 {
				t.Errorf("%d missing points", len(want))
			}
		})
	}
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

// Count across the entire RPC. A valid split need not fill each request.
func checkBatchRequest(t *testing.T, i int, req *collector.ExportMetricsServiceRequest, want map[string]uint64) {
	t.Helper()
	points := 0
	for _, res := range req.ResourceMetrics {
		for _, sm := range res.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name != "toolbox.duration" || m.GetHistogram() == nil {
					t.Fatalf("unexpected metric %q", m.Name)
				}
				for _, p := range m.GetHistogram().DataPoints {
					points++
					if len(p.Attributes) != 1 || p.Attributes[0].Key != "id" {
						t.Fatal("missing or unexpected point attributes")
					}
					id := p.Attributes[0].Value.GetStringValue()
					j, ok := want[id]
					if !ok {
						t.Fatalf("duplicate or unknown point %q", id)
					}
					delete(want, id)
					if id != fmt.Sprintf("%s/%d", sm.Scope.GetName(), j) ||
						p.Count != j+1 || p.GetSum() != float64(j+2) ||
						!slices.Equal(p.ExplicitBounds, []float64{1}) ||
						!slices.Equal(p.BucketCounts, []uint64{j, 1}) {
						t.Fatalf("scope or histogram changed for %q", id)
					}
				}
			}
		}
	}
	if points == 0 || points > 200 {
		t.Errorf("request %d: got %d points, want 1..200", i, points)
	}
}
