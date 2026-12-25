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
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/detectors/gcp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"golang.org/x/oauth2/google"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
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

	// gcpProjectIDAttribute is the resource attribute the Telemetry API
	// uses to route traces and metrics. Requests without it are rejected.
	gcpProjectIDAttribute = "gcp.project_id"
)

// gcpOTLPResource adds the resource attributes the Telemetry API requires.
//
//   - gcp.project_id routes traces and metrics. It comes from
//     telemetryGCPProject, or from Application Default Credentials when that
//     is empty.
//
//   - service.instance.id becomes the instance label of the
//     prometheus_target monitored resource that OTLP metrics are written
//     to. When unset, a random ID is generated for this process, as the
//     OpenTelemetry semantic conventions recommend.
//
//   - cloud.region or cloud.availability_zone becomes the location label of
//     prometheus_target. On Google Cloud they are detected from the
//     metadata server. Elsewhere they must be set, for example with
//     OTEL_RESOURCE_ATTRIBUTES=cloud.region=us-central1; the API rejects
//     "global".
//
// Attributes already on res, for example from OTEL_RESOURCE_ATTRIBUTES,
// are kept.
func gcpOTLPResource(ctx context.Context, res *resource.Resource, telemetryGCPProject string) (*resource.Resource, error) {
	detected, err := resource.New(ctx, resource.WithDetectors(gcp.NewDetector()))
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, fmt.Errorf("unable to detect Google Cloud resource: %w", err)
	}
	if detected != nil {
		if res, err = resource.Merge(resource.NewSchemaless(detected.Attributes()...), res); err != nil {
			return nil, err
		}
	}
	_, hasRegion := res.Set().Value(semconv.CloudRegionKey)
	_, hasZone := res.Set().Value(semconv.CloudAvailabilityZoneKey)
	if !hasRegion && !hasZone {
		return nil, errors.New("telemetry-gcp-otlp needs a location outside Google Cloud: set OTEL_RESOURCE_ATTRIBUTES=cloud.region=<region>, for example us-central1")
	}

	var attrs []attribute.KeyValue

	if _, ok := res.Set().Value(gcpProjectIDAttribute); !ok {
		project := telemetryGCPProject
		if project == "" {
			if creds, err := google.FindDefaultCredentials(ctx); err == nil {
				project = creds.ProjectID
			}
		}
		if project == "" {
			return nil, errors.New("telemetry-gcp-otlp needs a Google Cloud project: set --telemetry-gcp-project or GOOGLE_CLOUD_PROJECT")
		}
		attrs = append(attrs, attribute.String(gcpProjectIDAttribute, project))
	}
	if _, ok := res.Set().Value(semconv.ServiceInstanceIDKey); !ok {
		attrs = append(attrs, semconv.ServiceInstanceID(uuid.NewString()))
	}

	if len(attrs) == 0 {
		return res, nil
	}
	return resource.Merge(resource.NewSchemaless(attrs...), res)
}

// gcpOTLPHeaders returns the gRPC metadata sent with every export request
// for signal ("TRACES" or "METRICS").
//
// The exporters' WithHeaders replaces the headers they read from the
// environment instead of merging with them, so the environment headers are
// read here and kept: OTEL_EXPORTER_OTLP_<signal>_HEADERS, or
// OTEL_EXPORTER_OTLP_HEADERS when that is unset, as the exporters do.
// x-goog-user-project is added from telemetryGCPProject unless the
// environment already sets it.
func gcpOTLPHeaders(signal, telemetryGCPProject string) map[string]string {
	headers := envOTLPHeaders(signal)
	if telemetryGCPProject == "" {
		return headers
	}
	for k := range headers {
		if strings.EqualFold(k, gcpUserProjectHeader) {
			return headers
		}
	}
	if headers == nil {
		headers = make(map[string]string, 1)
	}
	headers[gcpUserProjectHeader] = telemetryGCPProject
	return headers
}

// envOTLPHeaders parses the OTLP header variables the way the OpenTelemetry
// exporters do: comma-separated key=value pairs with URL-encoded values.
// Malformed pairs are skipped.
func envOTLPHeaders(signal string) map[string]string {
	value := os.Getenv("OTEL_EXPORTER_OTLP_" + signal + "_HEADERS")
	if value == "" {
		value = os.Getenv("OTEL_EXPORTER_OTLP_HEADERS")
	}
	if value == "" {
		return nil
	}
	headers := make(map[string]string)
	for _, pair := range strings.Split(value, ",") {
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		decoded, err := url.PathUnescape(v)
		if err != nil {
			continue
		}
		decoded = strings.TrimSpace(decoded)
		// gRPC fails every export when one header is invalid, so drop it here.
		if !validGRPCHeader(k, decoded) {
			continue
		}
		headers[k] = decoded
	}
	return headers
}

// validGRPCHeader applies the checks gRPC runs on outgoing metadata.
func validGRPCHeader(key, value string) bool {
	key = strings.ToLower(key)
	if strings.TrimLeft(key, "abcdefghijklmnopqrstuvwxyz0123456789-_.") != "" {
		return false
	}
	if strings.HasSuffix(key, "-bin") {
		return true
	}
	for _, c := range value {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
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
	return otlptracegrpc.New(ctx, gcpOTLPTraceOptions(credOpt, telemetryGCPProject)...)
}

func gcpOTLPTraceOptions(credOpt grpc.DialOption, telemetryGCPProject string) []otlptracegrpc.Option {
	opts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(gcpOTLPEndpoint),
		// Explicit, so OTEL_EXPORTER_OTLP_INSECURE cannot turn off the TLS the OAuth credentials need.
		otlptracegrpc.WithTLSCredentials(credentials.NewTLS(nil)),
		otlptracegrpc.WithDialOption(credOpt),
	}
	if headers := gcpOTLPHeaders("TRACES", telemetryGCPProject); headers != nil {
		opts = append(opts, otlptracegrpc.WithHeaders(headers))
	}
	return opts
}

// newGCPOTLPMetricExporter creates an OTLP/gRPC metric exporter that sends
// to the Google Cloud Telemetry API, capped at
// gcpOTLPMaxPointsPerRequest points per request.
func newGCPOTLPMetricExporter(ctx context.Context, telemetryGCPProject string) (metric.Exporter, error) {
	credOpt, err := gcpOTLPCredentials(ctx)
	if err != nil {
		return nil, err
	}
	exp, err := otlpmetricgrpc.New(ctx, gcpOTLPMetricOptions(credOpt, telemetryGCPProject)...)
	if err != nil {
		return nil, err
	}
	return newPointLimitExporter(exp, gcpOTLPMaxPointsPerRequest), nil
}

func gcpOTLPMetricOptions(credOpt grpc.DialOption, telemetryGCPProject string) []otlpmetricgrpc.Option {
	opts := []otlpmetricgrpc.Option{
		otlpmetricgrpc.WithEndpoint(gcpOTLPEndpoint),
		// Explicit, so OTEL_EXPORTER_OTLP_INSECURE cannot turn off the TLS the OAuth credentials need.
		otlpmetricgrpc.WithTLSCredentials(credentials.NewTLS(nil)),
		otlpmetricgrpc.WithDialOption(credOpt),
	}
	if headers := gcpOTLPHeaders("METRICS", telemetryGCPProject); headers != nil {
		opts = append(opts, otlpmetricgrpc.WithHeaders(headers))
	}
	return opts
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
// Batches within the limit are passed through unchanged. Larger batches are
// split by data point, keeping the resource, scope and metric metadata on
// every request. A failed request does not stop the rest; the errors are
// joined.
func (e *pointLimitExporter) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	if e.maxPoints <= 0 || countDataPoints(rm) <= e.maxPoints {
		return e.Exporter.Export(ctx, rm)
	}

	var errs []error
	var batch *metricdata.ResourceMetrics
	points, lastScope := 0, -1
	flush := func() {
		if batch != nil {
			if err := e.Exporter.Export(ctx, batch); err != nil {
				errs = append(errs, err)
			}
		}
		batch, points, lastScope = nil, 0, -1
	}
	add := func(scope int, m metricdata.Metrics) {
		if batch == nil {
			batch = &metricdata.ResourceMetrics{Resource: rm.Resource}
		}
		if lastScope != scope {
			batch.ScopeMetrics = append(batch.ScopeMetrics, metricdata.ScopeMetrics{Scope: rm.ScopeMetrics[scope].Scope})
			lastScope = scope
		}
		sm := &batch.ScopeMetrics[len(batch.ScopeMetrics)-1]
		sm.Metrics = append(sm.Metrics, m)
	}

	for i, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			total := dataPointCount(m.Data)
			if total == 0 {
				add(i, m)
				continue
			}
			for start := 0; start < total; {
				if points == e.maxPoints {
					flush()
				}
				end := min(total, start+e.maxPoints-points)
				part := m
				part.Data = sliceDataPoints(m.Data, start, end)
				add(i, part)
				points += end - start
				start = end
			}
		}
	}
	flush()
	return errors.Join(errs...)
}

func countDataPoints(rm *metricdata.ResourceMetrics) int {
	n := 0
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			n += dataPointCount(m.Data)
		}
	}
	return n
}

// dataPointCount returns the number of data points in an aggregation. Types
// it does not know count as zero, so they are never split.
func dataPointCount(data metricdata.Aggregation) int {
	switch d := data.(type) {
	case metricdata.Gauge[int64]:
		return len(d.DataPoints)
	case metricdata.Gauge[float64]:
		return len(d.DataPoints)
	case metricdata.Sum[int64]:
		return len(d.DataPoints)
	case metricdata.Sum[float64]:
		return len(d.DataPoints)
	case metricdata.Histogram[int64]:
		return len(d.DataPoints)
	case metricdata.Histogram[float64]:
		return len(d.DataPoints)
	case metricdata.ExponentialHistogram[int64]:
		return len(d.DataPoints)
	case metricdata.ExponentialHistogram[float64]:
		return len(d.DataPoints)
	case metricdata.Summary:
		return len(d.DataPoints)
	default:
		return 0
	}
}

// sliceDataPoints returns a copy of data holding only points [start, end),
// with the rest of the aggregation (temporality, monotonicity) unchanged.
func sliceDataPoints(data metricdata.Aggregation, start, end int) metricdata.Aggregation {
	switch d := data.(type) {
	case metricdata.Gauge[int64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Gauge[float64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Sum[int64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Sum[float64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Histogram[int64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Histogram[float64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.ExponentialHistogram[int64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.ExponentialHistogram[float64]:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	case metricdata.Summary:
		d.DataPoints = d.DataPoints[start:end:end]
		return d
	default:
		return data
	}
}
