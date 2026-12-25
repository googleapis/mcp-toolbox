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
	"net"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// startMetricReceiver serves the OTLP metrics service on a local port.
func startMetricReceiver(t *testing.T) (string, *batchReceiver) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	receiver := &batchReceiver{}
	collector.RegisterMetricsServiceServer(server, receiver)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)
	return lis.Addr().String(), receiver
}

// newLocalGCPOTLPMetricExporter builds the --telemetry-gcp-otlp metric
// exporter, point limit included, pointed at addr without TLS or OAuth.
func newLocalGCPOTLPMetricExporter(t *testing.T, addr string) metric.Exporter {
	t.Helper()
	opts := append(gcpOTLPMetricOptions(grpc.EmptyDialOption{}, "my-project"),
		otlpmetricgrpc.WithEndpoint(addr),
		otlpmetricgrpc.WithTLSCredentials(insecure.NewCredentials()),
		otlpmetricgrpc.WithRetry(otlpmetricgrpc.RetryConfig{Enabled: false}),
	)
	exp, err := otlpmetricgrpc.New(t.Context(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return newPointLimitExporter(exp, gcpOTLPMaxPointsPerRequest)
}

// receivedMetrics returns the metrics the receiver got, by name.
func receivedMetrics(r *batchReceiver) map[string]*metricpb.Metric {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := map[string]*metricpb.Metric{}
	for _, req := range r.requests {
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					got[m.Name] = m
				}
			}
		}
	}
	return got
}

func TestGCPOTLPMetricsKeepDurationBuckets(t *testing.T) {
	addr, receiver := startMetricReceiver(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	mp := metric.NewMeterProvider(
		metric.WithReader(metric.NewPeriodicReader(newLocalGCPOTLPMetricExporter(t, addr), metric.WithInterval(time.Hour))),
		metric.WithView(durationViews()...),
	)
	defer func() { _ = mp.Shutdown(ctx) }()

	meter := mp.Meter("test")
	for _, name := range durationHistogramNames {
		h, err := meter.Float64Histogram(name)
		if err != nil {
			t.Fatal(err)
		}
		h.Record(ctx, 0.3)
	}
	if err := mp.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush() returned error: %v", err)
	}

	got := receivedMetrics(receiver)
	for _, name := range durationHistogramNames {
		m, ok := got[name]
		if !ok || m.GetHistogram() == nil || len(m.GetHistogram().DataPoints) != 1 {
			t.Errorf("%s: want one histogram data point, got %v", name, m)
			continue
		}
		if bounds := m.GetHistogram().DataPoints[0].ExplicitBounds; !slices.Equal(bounds, durationBuckets) {
			t.Errorf("%s: bucket bounds = %v, want %v", name, bounds, durationBuckets)
		}
	}
}

func TestGCPOTLPShutdownFlushesMetrics(t *testing.T) {
	addr, receiver := startMetricReceiver(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// An hour-long interval, so only Shutdown can export the point.
	mp := metric.NewMeterProvider(
		metric.WithReader(metric.NewPeriodicReader(newLocalGCPOTLPMetricExporter(t, addr), metric.WithInterval(time.Hour))),
	)
	counter, err := mp.Meter("test").Int64Counter("toolbox.test.pending")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(ctx, 1)

	if err := mp.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() returned error: %v", err)
	}
	if _, ok := receivedMetrics(receiver)["toolbox.test.pending"]; !ok {
		t.Error("Shutdown() did not export the pending metric")
	}
}

func TestNewResourceMergesWithGCPOTLPResource(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "cloud.region=us-central1")
	ctx := context.Background()

	res, err := newResource(ctx, "1.2.3", "toolbox")
	if err != nil {
		t.Fatalf("newResource() returned error: %v", err)
	}
	got, err := gcpOTLPResource(ctx, res, "my-project")
	if errors.Is(err, resource.ErrSchemaURLConflict) {
		t.Fatalf("gcpOTLPResource() hit a SchemaURL conflict: %v", err)
	}
	if err != nil {
		t.Fatalf("gcpOTLPResource() returned error: %v", err)
	}

	if got.SchemaURL() != res.SchemaURL() {
		t.Errorf("SchemaURL = %q, want newResource's %q", got.SchemaURL(), res.SchemaURL())
	}
	set := got.Set()
	for key, want := range map[string]string{
		gcpProjectIDAttribute:             "my-project",
		string(semconv.ServiceNameKey):    "toolbox",
		string(semconv.ServiceVersionKey): "1.2.3",
		string(semconv.CloudRegionKey):    "us-central1",
	} {
		if v, _ := set.Value(attribute.Key(key)); v.AsString() != want {
			t.Errorf("%s = %q, want %q", key, v.AsString(), want)
		}
	}
}

// gcpOTLPResource adds no schema of its own, so a newResource built by a
// later SDK, with a newer schema, still merges (#4749).
func TestGCPOTLPResourceKeepsAnySchemaURL(t *testing.T) {
	const futureSchema = "https://opentelemetry.io/schemas/9.99.0"
	res := resource.NewWithAttributes(futureSchema,
		semconv.ServiceName("toolbox"),
		semconv.CloudRegion("us-central1"),
	)
	got, err := gcpOTLPResource(context.Background(), res, "my-project")
	if err != nil {
		t.Fatalf("gcpOTLPResource() returned error: %v", err)
	}
	if got.SchemaURL() != futureSchema {
		t.Errorf("SchemaURL = %q, want %q", got.SchemaURL(), futureSchema)
	}
}
