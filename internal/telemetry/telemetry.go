// Copyright 2024 Google LLC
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

	mexporter "github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/metric"
	texporter "github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/trace"
	"go.opentelemetry.io/contrib/propagators/autoprop"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"google.golang.org/api/option"
)

const (
	otlpTracesPath  = "/v1/traces"
	otlpMetricsPath = "/v1/metrics"
)

// resolveOTLPEndpointURL resolves an OTLP endpoint when it includes a URL
// scheme (e.g. "http://127.0.0.1:4318") into a full signal URL suitable for
// OTLP/HTTP WithEndpointURL. If telemetryOTLP has no scheme (e.g.
// "127.0.0.1:4318"), it returns ("", false, nil) so callers preserve existing
// WithEndpoint behavior.
func resolveOTLPEndpointURL(telemetryOTLP, signalPath string) (string, bool, error) {
	if !strings.Contains(telemetryOTLP, "://") {
		return "", false, nil
	}
	u, err := url.Parse(telemetryOTLP)
	if err != nil {
		return "", false, fmt.Errorf("invalid OTLP endpoint URL %q: %w", telemetryOTLP, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false, fmt.Errorf("unsupported OTLP endpoint scheme %q in %q: expected http or https", u.Scheme, telemetryOTLP)
	}
	if u.Host == "" {
		return "", false, fmt.Errorf("invalid OTLP endpoint URL %q: missing host", telemetryOTLP)
	}
	u.Scheme = scheme
	cleanPath := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(cleanPath, signalPath) {
		cleanPath += signalPath
	}
	u.Path = cleanPath
	u.RawPath = ""
	return u.String(), true, nil
}

func otlpTraceEndpointOption(telemetryOTLP string) (otlptracehttp.Option, error) {
	endpointURL, isURL, err := resolveOTLPEndpointURL(telemetryOTLP, otlpTracesPath)
	if err != nil {
		return nil, err
	}
	if isURL {
		return otlptracehttp.WithEndpointURL(endpointURL), nil
	}
	return otlptracehttp.WithEndpoint(telemetryOTLP), nil
}

func otlpMetricEndpointOption(telemetryOTLP string) (otlpmetrichttp.Option, error) {
	endpointURL, isURL, err := resolveOTLPEndpointURL(telemetryOTLP, otlpMetricsPath)
	if err != nil {
		return nil, err
	}
	if isURL {
		return otlpmetrichttp.WithEndpointURL(endpointURL), nil
	}
	return otlpmetrichttp.WithEndpoint(telemetryOTLP), nil
}

// setupOTelSDK bootstraps the OpenTelemetry pipeline.
// If it does not return an error, make sure to call shutdown for proper cleanup.
func SetupOTel(ctx context.Context, versionString, telemetryOTLP string, telemetryGCP bool, telemetryGCPProject, telemetryServiceName string) (shutdown func(context.Context) error, err error) {
	if telemetryGCPProject == "" {
		telemetryGCPProject = os.Getenv("GOOGLE_CLOUD_PROJECT")
	}

	var shutdownFuncs []func(context.Context) error

	// shutdown calls cleanup functions registered via shutdownFuncs.
	// The errors from the calls are joined.
	// Each registered cleanup will be invoked once.
	shutdown = func(ctx context.Context) error {
		var err error
		for _, fn := range shutdownFuncs {
			err = errors.Join(err, fn(ctx))
		}
		shutdownFuncs = nil
		return err
	}

	// handleErr calls shutdown for cleanup and makes sure that all errors are returned.
	handleErr := func(inErr error) {
		err = errors.Join(inErr, shutdown(ctx))
	}

	// Configure Context Propagation to use the default W3C traceparent format.
	otel.SetTextMapPropagator(autoprop.NewTextMapPropagator())

	res, err := newResource(ctx, versionString, telemetryServiceName)
	if err != nil {
		errMsg := fmt.Errorf("unable to set up resource: %w", err)
		handleErr(errMsg)
		return
	}

	tracerProvider, err := newTracerProvider(ctx, res, telemetryOTLP, telemetryGCP, telemetryGCPProject)
	if err != nil {
		errMsg := fmt.Errorf("unable to set up trace provider: %w", err)
		handleErr(errMsg)
		return
	}
	shutdownFuncs = append(shutdownFuncs, tracerProvider.Shutdown)
	otel.SetTracerProvider(tracerProvider)

	meterProvider, err := newMeterProvider(ctx, res, telemetryOTLP, telemetryGCP, telemetryGCPProject)
	if err != nil {
		errMsg := fmt.Errorf("unable to set up meter provider: %w", err)
		handleErr(errMsg)
		return
	}
	shutdownFuncs = append(shutdownFuncs, meterProvider.Shutdown)
	otel.SetMeterProvider(meterProvider)

	return shutdown, nil
}

// newResource create default resources for telemetry data.
// Resource represents the entity producing telemetry.
func newResource(ctx context.Context, versionString string, telemetryServiceName string) (*resource.Resource, error) {
	// Ensure default SDK resources and the required service name are set.
	// Omit resource.WithSchemaURL so the built-in SDK detectors supply the
	// SDK's native SchemaURL; hardcoding semconv.SchemaURL causes
	// resource.ErrSchemaURLConflict whenever go.opentelemetry.io/otel/sdk
	// advances its internal semconv schema version ahead of the import.
	r, err := resource.New(
		ctx,
		resource.WithFromEnv(),      // Discover and provide attributes from OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME environment variables.
		resource.WithTelemetrySDK(), // Discover and provide information about the OTel SDK used.
		resource.WithOS(),           // Discover and provide OS information.
		resource.WithContainer(),    // Discover and provide container information.
		resource.WithHost(),         // Discover and provide host information.
		resource.WithAttributes( // Add other custom resource attributes.
			semconv.ServiceName(telemetryServiceName),
			semconv.ServiceVersion(versionString),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("trace provider fail to set up resource: %w", err)
	}
	return r, nil
}

// newTracerProvider creates TracerProvider.
// TracerProvider is a factory for Tracers and is responsible for creating spans.
func newTracerProvider(ctx context.Context, r *resource.Resource, telemetryOTLP string, telemetryGCP bool, telemetryGCPProject string) (*tracesdk.TracerProvider, error) {
	traceOpts := []tracesdk.TracerProviderOption{}
	if telemetryOTLP != "" {
		// otlptracehttp provides an OTLP span exporter using HTTP with protobuf payloads.
		// By default, the telemetry is sent to https://localhost:4318/v1/traces.
		endpointOpt, err := otlpTraceEndpointOption(telemetryOTLP)
		if err != nil {
			return nil, err
		}
		otlpExporter, err := otlptracehttp.New(ctx, endpointOpt)
		if err != nil {
			return nil, err
		}
		traceOpts = append(traceOpts, tracesdk.WithBatcher(otlpExporter))
	}
	if telemetryGCP {
		gcpExporter, err := texporter.New(gcpTraceExporterOpts(telemetryGCPProject)...)
		if err != nil {
			return nil, wrapGCPProjectHint(err)
		}
		traceOpts = append(traceOpts, tracesdk.WithBatcher(gcpExporter))
	}
	traceOpts = append(traceOpts, tracesdk.WithResource(r))

	traceProvider := tracesdk.NewTracerProvider(traceOpts...)
	return traceProvider, nil
}

func gcpTraceExporterOpts(telemetryGCPProject string, extraClientOpts ...option.ClientOption) []texporter.Option {
	clientOpts := append([]option.ClientOption{option.WithTelemetryDisabled()}, extraClientOpts...)
	gcpExporterOpts := []texporter.Option{
		texporter.WithTraceClientOptions(clientOpts),
	}
	if telemetryGCPProject != "" {
		gcpExporterOpts = append(gcpExporterOpts, texporter.WithProjectID(telemetryGCPProject))
	}
	return gcpExporterOpts
}

func gcpMetricExporterOpts(telemetryGCPProject string, extraClientOpts ...option.ClientOption) []mexporter.Option {
	clientOpts := append([]option.ClientOption{option.WithTelemetryDisabled()}, extraClientOpts...)
	gcpExporterOpts := []mexporter.Option{
		mexporter.WithMonitoringClientOptions(clientOpts...),
	}
	if telemetryGCPProject != "" {
		gcpExporterOpts = append(gcpExporterOpts, mexporter.WithProjectID(telemetryGCPProject))
	}
	return gcpExporterOpts
}

// newMeterProvider creates MeterProvider.
// MeterProvider is a factory for Meters, and is responsible for creating metrics.
func newMeterProvider(ctx context.Context, r *resource.Resource, telemetryOTLP string, telemetryGCP bool, telemetryGCPProject string) (*metric.MeterProvider, error) {
	metricOpts := []metric.Option{}
	if telemetryOTLP != "" {
		// otlpmetrichttp provides an OTLP metrics exporter using HTTP with protobuf payloads.
		// By default, the telemetry is sent to https://localhost:4318/v1/metrics.
		endpointOpt, err := otlpMetricEndpointOption(telemetryOTLP)
		if err != nil {
			return nil, err
		}
		otlpExporter, err := otlpmetrichttp.New(ctx, endpointOpt)
		if err != nil {
			return nil, err
		}
		metricOpts = append(metricOpts, metric.WithReader(metric.NewPeriodicReader(otlpExporter)))
	}
	if telemetryGCP {
		gcpExporter, err := mexporter.New(gcpMetricExporterOpts(telemetryGCPProject)...)
		if err != nil {
			return nil, wrapGCPProjectHint(err)
		}
		metricOpts = append(metricOpts, metric.WithReader(metric.NewPeriodicReader(gcpExporter)))
	}

	// Configure custom histogram bucket boundaries for duration metrics as per MCP semantic conventions.
	// Source: https://opentelemetry.io/docs/specs/semconv/gen-ai/mcp/#metric-mcpserversessionduration
	durationBuckets := []float64{0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 2, 5, 10, 30, 60, 120, 300}

	// Create views for duration histograms
	durationHistogramNames := []string{
		mcpOperationDurationName,
		mcpSessionDurationName,
		toolExecutionDurationName,
	}

	views := make([]metric.View, 0, len(durationHistogramNames))
	for _, name := range durationHistogramNames {
		views = append(views, metric.NewView(
			metric.Instrument{Name: name},
			metric.Stream{
				Aggregation: metric.AggregationExplicitBucketHistogram{
					Boundaries: durationBuckets,
				},
			},
		))
	}
	metricOpts = append(metricOpts, metric.WithView(views...))

	meterProvider := metric.NewMeterProvider(metricOpts...)
	return meterProvider, nil
}

func wrapGCPProjectHint(err error) error {
	message := err.Error()
	if strings.Contains(message, "no project found with application default credentials") {
		projectHint := "please ensure that `--telemetry-gcp-project` flag or `GOOGLE_CLOUD_PROJECT` env var is set, and `GOOGLE_APPLICATION_CREDENTIALS` points to valid ADC credentials"
		return fmt.Errorf("%s: %s", projectHint, message)
	}
	return err
}
