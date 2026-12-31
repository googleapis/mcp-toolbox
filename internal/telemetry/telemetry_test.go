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
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"cloud.google.com/go/trace/apiv2/tracepb"
	mexporter "github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/metric"
	texporter "github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/trace"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/api/option"
	metricpb "google.golang.org/genproto/googleapis/api/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/emptypb"
)

type fakeTraceServer struct {
	tracepb.UnimplementedTraceServiceServer
	mu    sync.Mutex
	spans []*tracepb.Span
}

func (s *fakeTraceServer) BatchWriteSpans(ctx context.Context, req *tracepb.BatchWriteSpansRequest) (*emptypb.Empty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spans = append(s.spans, req.GetSpans()...)
	return &emptypb.Empty{}, nil
}

func (s *fakeTraceServer) spanNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.spans))
	for _, sp := range s.spans {
		if sp.GetDisplayName() != nil {
			names = append(names, sp.GetDisplayName().GetValue())
		}
	}
	return names
}

type fakeMetricServer struct {
	monitoringpb.UnimplementedMetricServiceServer
	mu         sync.Mutex
	timeSeries []*monitoringpb.TimeSeries
}

func (s *fakeMetricServer) CreateMetricDescriptor(ctx context.Context, req *monitoringpb.CreateMetricDescriptorRequest) (*metricpb.MetricDescriptor, error) {
	return req.GetMetricDescriptor(), nil
}

func (s *fakeMetricServer) CreateTimeSeries(ctx context.Context, req *monitoringpb.CreateTimeSeriesRequest) (*emptypb.Empty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.timeSeries = append(s.timeSeries, req.GetTimeSeries()...)
	return &emptypb.Empty{}, nil
}

func (s *fakeMetricServer) timeSeriesCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.timeSeries)
}

func TestGCPExportersDoNotSelfTrace(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	defer lis.Close()

	traceSrv := &fakeTraceServer{}
	metricSrv := &fakeMetricServer{}
	grpcSrv := grpc.NewServer()
	tracepb.RegisterTraceServiceServer(grpcSrv, traceSrv)
	monitoringpb.RegisterMetricServiceServer(grpcSrv, metricSrv)
	go func() {
		_ = grpcSrv.Serve(lis)
	}()
	defer grpcSrv.Stop()

	testClientOpts := []option.ClientOption{
		option.WithEndpoint(lis.Addr().String()),
		option.WithoutAuthentication(),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
	}

	traceExporter, err := texporter.New(gcpTraceExporterOpts("test-project", testClientOpts...)...)
	if err != nil {
		t.Fatalf("failed to create trace exporter: %v", err)
	}

	tp := tracesdk.NewTracerProvider(
		tracesdk.WithBatcher(traceExporter, tracesdk.WithBatchTimeout(20*time.Millisecond)),
	)
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer func() {
		otel.SetTracerProvider(prevTP)
		_ = tp.Shutdown(context.Background())
	}()

	metricExporter, err := mexporter.New(gcpMetricExporterOpts("test-project", testClientOpts...)...)
	if err != nil {
		t.Fatalf("failed to create metric exporter: %v", err)
	}
	reader := metric.NewPeriodicReader(metricExporter)
	mp := metric.NewMeterProvider(metric.WithReader(reader))
	defer func() {
		_ = mp.Shutdown(context.Background())
		_ = metricExporter.Shutdown(context.Background())
	}()

	// Emit a single application span and metric.
	_, span := tp.Tracer("test").Start(context.Background(), "app-span")
	span.End()

	counter, err := mp.Meter("test").Int64Counter("test_counter")
	if err != nil {
		t.Fatalf("failed to create counter: %v", err)
	}
	counter.Add(context.Background(), 1)

	if err := mp.ForceFlush(context.Background()); err != nil {
		t.Fatalf("failed to flush meter provider: %v", err)
	}
	if err := tp.ForceFlush(context.Background()); err != nil {
		t.Fatalf("failed to flush trace provider: %v", err)
	}

	// Wait across multiple batch timeouts to ensure no self-tracing loop occurs.
	time.Sleep(100 * time.Millisecond)

	if got := metricSrv.timeSeriesCount(); got != 1 {
		t.Fatalf("expected 1 exported time series, got %d", got)
	}

	names := traceSrv.spanNames()
	if len(names) != 1 || names[0] != "app-span" {
		t.Fatalf("expected only [app-span], got %v", names)
	}
}

func TestNewResource(t *testing.T) {
	res, err := newResource(context.Background(), "1.2.3", "toolbox-test")
	if err != nil {
		t.Fatalf("newResource returned unexpected error: %v", err)
	}
	if res.SchemaURL() == "" {
		t.Errorf("expected non-empty SchemaURL from SDK resource detectors")
	}

	attrs := res.Set()
	if got, ok := attrs.Value(attribute.Key("service.name")); !ok || got.AsString() != "toolbox-test" {
		t.Errorf("expected service.name=toolbox-test, got %v (present=%v)", got, ok)
	}
	if got, ok := attrs.Value(attribute.Key("service.version")); !ok || got.AsString() != "1.2.3" {
		t.Errorf("expected service.version=1.2.3, got %v (present=%v)", got, ok)
	}
}

func TestResolveOTLPEndpointURL(t *testing.T) {
	tcs := []struct {
		desc       string
		endpoint   string
		signalPath string
		wantURL    string
		wantIsURL  bool
		wantErr    string
	}{
		{
			desc:       "bare host and port preserves WithEndpoint",
			endpoint:   "127.0.0.1:4318",
			signalPath: otlpTracesPath,
			wantURL:    "",
			wantIsURL:  false,
		},
		{
			desc:       "bare hostname without port preserves WithEndpoint",
			endpoint:   "otel.example.com",
			signalPath: otlpMetricsPath,
			wantURL:    "",
			wantIsURL:  false,
		},
		{
			desc:       "http URL appends traces signal path",
			endpoint:   "http://127.0.0.1:4318",
			signalPath: otlpTracesPath,
			wantURL:    "http://127.0.0.1:4318/v1/traces",
			wantIsURL:  true,
		},
		{
			desc:       "http URL appends metrics signal path",
			endpoint:   "http://127.0.0.1:4318",
			signalPath: otlpMetricsPath,
			wantURL:    "http://127.0.0.1:4318/v1/metrics",
			wantIsURL:  true,
		},
		{
			desc:       "http URL with trailing slash avoids double slash",
			endpoint:   "http://127.0.0.1:4318/",
			signalPath: otlpTracesPath,
			wantURL:    "http://127.0.0.1:4318/v1/traces",
			wantIsURL:  true,
		},
		{
			desc:       "https URL with base path prefix",
			endpoint:   "https://collector.example.com/otel/",
			signalPath: otlpMetricsPath,
			wantURL:    "https://collector.example.com/otel/v1/metrics",
			wantIsURL:  true,
		},
		{
			desc:       "URL already ending in signal path is not duplicated",
			endpoint:   "http://127.0.0.1:4318/v1/traces",
			signalPath: otlpTracesPath,
			wantURL:    "http://127.0.0.1:4318/v1/traces",
			wantIsURL:  true,
		},
		{
			desc:       "uppercase scheme is normalized",
			endpoint:   "HTTP://127.0.0.1:4318",
			signalPath: otlpTracesPath,
			wantURL:    "http://127.0.0.1:4318/v1/traces",
			wantIsURL:  true,
		},
		{
			desc:       "unsupported scheme returns error",
			endpoint:   "grpc://127.0.0.1:4317",
			signalPath: otlpTracesPath,
			wantErr:    "unsupported OTLP endpoint scheme",
		},
		{
			desc:       "missing host returns error",
			endpoint:   "http://",
			signalPath: otlpTracesPath,
			wantErr:    "missing host",
		},
		{
			desc:       "malformed URL returns error",
			endpoint:   "http://[::1",
			signalPath: otlpTracesPath,
			wantErr:    "invalid OTLP endpoint URL",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			gotURL, gotIsURL, err := resolveOTLPEndpointURL(tc.endpoint, tc.signalPath)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotIsURL != tc.wantIsURL {
				t.Errorf("isURL: got %v, want %v", gotIsURL, tc.wantIsURL)
			}
			if gotURL != tc.wantURL {
				t.Errorf("endpointURL: got %q, want %q", gotURL, tc.wantURL)
			}
		})
	}
}

func TestSetupOTel_OTLPEndpointFormats(t *testing.T) {
	tcs := []struct {
		desc            string
		endpointFn      func(ts *httptest.Server) string
		insecureEnv     bool
		wantTracesPath  string
		wantMetricsPath string
	}{
		{
			desc:            "http URL sends traces and metrics to default signal paths",
			endpointFn:      func(ts *httptest.Server) string { return ts.URL },
			wantTracesPath:  "/v1/traces",
			wantMetricsPath: "/v1/metrics",
		},
		{
			desc:            "http URL with base path prefix",
			endpointFn:      func(ts *httptest.Server) string { return ts.URL + "/collector" },
			wantTracesPath:  "/collector/v1/traces",
			wantMetricsPath: "/collector/v1/metrics",
		},
		{
			desc:            "bare host:port preserves WithEndpoint behavior",
			endpointFn:      func(ts *httptest.Server) string { return ts.Listener.Addr().String() },
			insecureEnv:     true,
			wantTracesPath:  "/v1/traces",
			wantMetricsPath: "/v1/metrics",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			var mu sync.Mutex
			receivedPaths := make(map[string]int)

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				receivedPaths[r.URL.Path]++
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			}))
			defer ts.Close()

			if tc.insecureEnv {
				t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")
			}

			prevTP := otel.GetTracerProvider()
			prevMP := otel.GetMeterProvider()
			prevProp := otel.GetTextMapPropagator()
			defer func() {
				otel.SetTracerProvider(prevTP)
				otel.SetMeterProvider(prevMP)
				otel.SetTextMapPropagator(prevProp)
			}()

			ctx := context.Background()
			shutdown, err := SetupOTel(ctx, "1.0.0", tc.endpointFn(ts), false, "", "toolbox-test")
			if err != nil {
				t.Fatalf("SetupOTel returned unexpected error: %v", err)
			}

			_, span := otel.Tracer("test").Start(ctx, "test-span")
			span.End()

			counter, err := otel.Meter("test").Int64Counter("test_counter")
			if err != nil {
				t.Fatalf("failed to create counter: %v", err)
			}
			counter.Add(ctx, 1)

			if err := shutdown(ctx); err != nil {
				t.Fatalf("shutdown returned unexpected error: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if receivedPaths[tc.wantTracesPath] == 0 {
				t.Errorf("expected request to %q, got paths: %v", tc.wantTracesPath, receivedPaths)
			}
			if receivedPaths[tc.wantMetricsPath] == 0 {
				t.Errorf("expected request to %q, got paths: %v", tc.wantMetricsPath, receivedPaths)
			}
		})
	}
}

func TestSetupOTel_InvalidOTLPEndpointScheme(t *testing.T) {
	prevTP := otel.GetTracerProvider()
	prevMP := otel.GetMeterProvider()
	prevProp := otel.GetTextMapPropagator()
	defer func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	}()

	_, err := SetupOTel(context.Background(), "1.0.0", "grpc://127.0.0.1:4317", false, "", "toolbox-test")
	if err == nil {
		t.Fatal("expected error for unsupported scheme, got nil")
	}
	if !strings.Contains(err.Error(), "unsupported OTLP endpoint scheme") {
		t.Errorf("unexpected error: %v", err)
	}
}
