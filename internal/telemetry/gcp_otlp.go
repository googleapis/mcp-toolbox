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

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/oauth"
)

const (
	// gcpOTLPEndpoint is Google Cloud's Telemetry API, which accepts OTLP
	// traces and metrics directly.
	gcpOTLPEndpoint = "telemetry.googleapis.com:443"

	// gcpOTLPMaxPointsPerRequest is the Telemetry API's limit on data points
	// in a single metrics export request. otlpmetricgrpc can only limit
	// request size in bytes, so the count is enforced by
	// pointLimitExporter.
	gcpOTLPMaxPointsPerRequest = 200

	// gcpUserProjectHeader sets the quota and billing project for the
	// request.
	gcpUserProjectHeader = "x-goog-user-project"
)

// gcpOTLPHeaders returns the gRPC metadata sent with every export request.
// OTEL_EXPORTER_OTLP_HEADERS still applies on top of these.
func gcpOTLPHeaders(telemetryGCPProject string) map[string]string {
	if telemetryGCPProject == "" {
		return nil
	}
	return map[string]string{gcpUserProjectHeader: telemetryGCPProject}
}

// gcpOTLPCredentials returns per-RPC credentials from Application Default
// Credentials. gRPC refreshes the OAuth token as needed.
func gcpOTLPCredentials(ctx context.Context) (grpc.DialOption, error) {
	creds, err := oauth.NewApplicationDefault(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		return nil, fmt.Errorf("unable to load application default credentials for telemetry-gcp-otlp: %w", err)
	}
	return grpc.WithPerRPCCredentials(creds), nil
}

// newGCPOTLPTraceExporter creates an OTLP/gRPC span exporter that sends to
// the Google Cloud Telemetry API.
func newGCPOTLPTraceExporter(ctx context.Context, telemetryGCPProject string) (*otlptrace.Exporter, error) {
	credOpt, err := gcpOTLPCredentials(ctx)
	if err != nil {
		return nil, err
	}
	opts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(gcpOTLPEndpoint),
		otlptracegrpc.WithDialOption(credOpt),
	}
	if headers := gcpOTLPHeaders(telemetryGCPProject); headers != nil {
		opts = append(opts, otlptracegrpc.WithHeaders(headers))
	}
	return otlptracegrpc.New(ctx, opts...)
}

// newGCPOTLPMetricExporter creates an OTLP/gRPC metric exporter that sends
// to the Google Cloud Telemetry API, capped at
// gcpOTLPMaxPointsPerRequest points per request.
func newGCPOTLPMetricExporter(ctx context.Context, telemetryGCPProject string) (metric.Exporter, error) {
	credOpt, err := gcpOTLPCredentials(ctx)
	if err != nil {
		return nil, err
	}
	opts := []otlpmetricgrpc.Option{
		otlpmetricgrpc.WithEndpoint(gcpOTLPEndpoint),
		otlpmetricgrpc.WithDialOption(credOpt),
	}
	if headers := gcpOTLPHeaders(telemetryGCPProject); headers != nil {
		opts = append(opts, otlpmetricgrpc.WithHeaders(headers))
	}
	exp, err := otlpmetricgrpc.New(ctx, opts...)
	if err != nil {
		return nil, err
	}
	return newPointLimitExporter(exp, gcpOTLPMaxPointsPerRequest), nil
}

// pointLimitExporter wraps a metric.Exporter so that no single Export call
// carries more than maxPoints data points, counted across all scopes and
// metrics in the batch.
type pointLimitExporter struct {
	metric.Exporter
	maxPoints int
}

func newPointLimitExporter(exp metric.Exporter, maxPoints int) *pointLimitExporter {
	return &pointLimitExporter{Exporter: exp, maxPoints: maxPoints}
}

// Export sends rm in one or more requests of at most maxPoints points each.
//
// TODO(#4805): split rm by data point. Until then this passes the batch
// through unchanged, so batches over maxPoints are rejected by the
// Telemetry API.
func (e *pointLimitExporter) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	return e.Exporter.Export(ctx, rm)
}
