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

	"cloud.google.com/go/compute/metadata"
	"github.com/google/go-cmp/cmp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/grpc"
)

func metadataOnGCE() bool { return metadata.OnGCE() }

func TestGCPOTLPHeaders(t *testing.T) {
	tcs := []struct {
		desc          string
		project       string
		envHeaders    string
		signalHeaders string
		want          map[string]string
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
		{
			desc:       "env headers are kept",
			project:    "my-project",
			envHeaders: "x-team=core, x-note=a%20b",
			want:       map[string]string{"x-goog-user-project": "my-project", "x-team": "core", "x-note": "a b"},
		},
		{
			desc:       "env overrides the quota project",
			project:    "my-project",
			envHeaders: "X-Goog-User-Project=billing-project",
			want:       map[string]string{"X-Goog-User-Project": "billing-project"},
		},
		{
			desc:       "env headers without a project",
			project:    "",
			envHeaders: "x-team=core",
			want:       map[string]string{"x-team": "core"},
		},
		{
			desc:          "signal headers replace the generic ones",
			project:       "my-project",
			envHeaders:    "x-team=core",
			signalHeaders: "x-signal=yes",
			want:          map[string]string{"x-goog-user-project": "my-project", "x-signal": "yes"},
		},
		{
			desc:       "malformed pairs are skipped",
			project:    "my-project",
			envHeaders: "no-equals,=empty-key,x-team=core",
			want:       map[string]string{"x-goog-user-project": "my-project", "x-team": "core"},
		},
		{
			desc:       "pairs gRPC rejects are skipped",
			project:    "my-project",
			envHeaders: `x"bad=1,x!bang=2,x team=3,x-newline=a%0Ab,X-Team=core`,
			want:       map[string]string{"x-goog-user-project": "my-project", "X-Team": "core"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", tc.envHeaders)
			t.Setenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", tc.signalHeaders)
			got := gcpOTLPHeaders("TRACES", tc.project)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("gcpOTLPHeaders(%q) mismatch (-want +got):\n%s", tc.project, diff)
			}
		})
	}
}

// transportSecureCreds stands in for the OAuth credentials, which gRPC only
// sends over TLS.
type transportSecureCreds struct{}

func (transportSecureCreds) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return nil, nil
}

func (transportSecureCreds) RequireTransportSecurity() bool { return true }

func TestGCPOTLPExportersKeepTLSWhenEnvSetsInsecure(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")
	credOpt := grpc.WithPerRPCCredentials(transportSecureCreds{})
	ctx := context.Background()

	traceExp, err := otlptracegrpc.New(ctx, gcpOTLPTraceOptions(credOpt, "my-project")...)
	if err != nil {
		t.Fatalf("trace exporter: %v", err)
	}
	_ = traceExp.Shutdown(ctx)

	metricExp, err := otlpmetricgrpc.New(ctx, gcpOTLPMetricOptions(credOpt, "my-project")...)
	if err != nil {
		t.Fatalf("metric exporter: %v", err)
	}
	_ = metricExp.Shutdown(ctx)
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

func TestGCPOTLPResource(t *testing.T) {
	tcs := []struct {
		desc         string
		res          *resource.Resource
		project      string
		wantProject  string
		wantInstance string // empty means any generated ID
	}{
		{
			desc: "adds project and instance",
			res: resource.NewSchemaless(
				attribute.String("service.name", "toolbox"),
				attribute.String("cloud.region", "us-central1"),
			),
			project:     "my-project",
			wantProject: "my-project",
		},
		{
			desc: "keeps attributes already on the resource",
			res: resource.NewSchemaless(
				attribute.String("service.name", "toolbox"),
				attribute.String(gcpProjectIDAttribute, "from-env"),
				attribute.String("service.instance.id", "pod-1"),
				attribute.String("cloud.availability_zone", "us-central1-a"),
			),
			project:      "my-project",
			wantProject:  "from-env",
			wantInstance: "pod-1",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := gcpOTLPResource(context.Background(), tc.res, tc.project)
			if err != nil {
				t.Fatalf("gcpOTLPResource() returned error: %v", err)
			}
			set := got.Set()
			if v, _ := set.Value(gcpProjectIDAttribute); v.AsString() != tc.wantProject {
				t.Errorf("gcp.project_id = %q, want %q", v.AsString(), tc.wantProject)
			}
			inst, _ := set.Value("service.instance.id")
			if inst.AsString() == "" || (tc.wantInstance != "" && inst.AsString() != tc.wantInstance) {
				t.Errorf("service.instance.id = %q, want %q", inst.AsString(), tc.wantInstance)
			}
			if v, _ := set.Value("service.name"); v.AsString() != "toolbox" {
				t.Errorf("service.name = %q, want it kept", v.AsString())
			}
		})
	}
}

func TestGCPOTLPResourceNeedsLocationOffGCP(t *testing.T) {
	if metadataOnGCE() {
		t.Skip("running on Google Cloud, where the location is detected")
	}
	res := resource.NewSchemaless(attribute.String("service.name", "toolbox"))
	if _, err := gcpOTLPResource(context.Background(), res, "my-project"); err == nil {
		t.Fatal("gcpOTLPResource() returned no error for a resource without cloud.region or cloud.availability_zone")
	}
}
