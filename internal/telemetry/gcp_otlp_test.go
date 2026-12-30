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
	"testing"

	"cloud.google.com/go/compute/metadata"
	"github.com/google/go-cmp/cmp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/grpc"
)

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
	if metadata.OnGCE() {
		t.Skip("running on Google Cloud, where the location is detected")
	}
	res := resource.NewSchemaless(attribute.String("service.name", "toolbox"))
	if _, err := gcpOTLPResource(context.Background(), res, "my-project"); err == nil {
		t.Fatal("gcpOTLPResource() returned no error for a resource without cloud.region or cloud.availability_zone")
	}
}
