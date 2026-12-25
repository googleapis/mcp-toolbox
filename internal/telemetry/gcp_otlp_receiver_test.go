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
	"bytes"
	"context"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	metricscollector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracecollector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

type otlpTraceReceiver struct {
	tracecollector.UnimplementedTraceServiceServer
	mu    sync.Mutex
	spans []*tracepb.Span
}

func (r *otlpTraceReceiver) Export(_ context.Context, req *tracecollector.ExportTraceServiceRequest) (*tracecollector.ExportTraceServiceResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rs := range req.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			r.spans = append(r.spans, ss.Spans...)
		}
	}
	return &tracecollector.ExportTraceServiceResponse{}, nil
}

// newLocalGCPOTLPTraceExporter builds the --telemetry-gcp-otlp trace exporter,
// pointed at addr without TLS or OAuth.
func newLocalGCPOTLPTraceExporter(t *testing.T, addr string) *otlptrace.Exporter {
	t.Helper()
	opts := append(gcpOTLPTraceOptions(grpc.EmptyDialOption{}, "my-project"),
		otlptracegrpc.WithEndpoint(addr),
		otlptracegrpc.WithTLSCredentials(insecure.NewCredentials()),
		otlptracegrpc.WithRetry(otlptracegrpc.RetryConfig{Enabled: false}),
	)
	exp, err := otlptracegrpc.New(t.Context(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return exp
}

// Check the incoming metadata on both services, including duplicate values.
func checkExportHeaders(t *testing.T, project string) grpc.UnaryServerInterceptor {
	want := map[string]string{"x-goog-user-project": project, "x-team": "core"}
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		for key, value := range want {
			if got := metadata.ValueFromIncomingContext(ctx, key); !slices.Equal(got, []string{value}) {
				t.Errorf("%s: %s = %q, want [%q]", info.FullMethod, key, got, value)
			}
		}
		return handler(ctx, req)
	}
}

func TestGCPOTLPTraceAndMetricExport(t *testing.T) {
	for _, tc := range []struct {
		name, headers, wantProject string
	}{
		{"project from flag", "x-team=core", "my-project"},
		{"env overrides flag", "x-team=core,X-Goog-User-Project=billing-project", "billing-project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", tc.headers)
			t.Setenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", "")
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_HEADERS", "")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			server := grpc.NewServer(grpc.UnaryInterceptor(checkExportHeaders(t, tc.wantProject)))
			traces, metrics := &otlpTraceReceiver{}, &batchReceiver{}
			tracecollector.RegisterTraceServiceServer(server, traces)
			metricscollector.RegisterMetricsServiceServer(server, metrics)
			lis, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			go func() { _ = server.Serve(lis) }()
			defer server.Stop()
			addr := lis.Addr().String()

			tp := tracesdk.NewTracerProvider(
				tracesdk.WithSampler(tracesdk.AlwaysSample()),
				// Keep the single span pending until Shutdown.
				tracesdk.WithBatcher(newLocalGCPOTLPTraceExporter(t, addr), tracesdk.WithBatchTimeout(time.Hour), tracesdk.WithMaxExportBatchSize(2)),
			)
			_, span := tp.Tracer(TracerName).Start(ctx, "toolbox.test.span")
			traceID := span.SpanContext().TraceID()
			span.End()
			if err := tp.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}

			m := newLocalGCPOTLPMetricExporter(t, addr)
			defer func() { _ = m.Shutdown(ctx) }()
			rm, _ := batchHistograms([]int{1})
			if err := m.Export(ctx, &rm); err != nil {
				t.Fatal(err)
			}
			if got := receivedMetrics(metrics)["toolbox.duration"].GetHistogram().GetDataPoints(); len(got) != 1 {
				t.Errorf("received %d histogram points, want 1", len(got))
			}

			traces.mu.Lock()
			defer traces.mu.Unlock()
			if len(traces.spans) != 1 {
				t.Errorf("received %d spans, want 1", len(traces.spans))
			} else if got := traces.spans[0]; got.Name != "toolbox.test.span" || !bytes.Equal(got.TraceId, traceID[:]) {
				t.Errorf("received span %q with trace ID %x, want toolbox.test.span with %s", got.Name, got.TraceId, traceID)
			}
		})
	}
}
