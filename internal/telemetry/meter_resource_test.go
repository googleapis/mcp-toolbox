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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// TestMeterProviderUsesResource checks that exported metrics carry the
// Toolbox resource (service name and version), like traces do.
func TestMeterProviderUsesResource(t *testing.T) {
	var mu sync.Mutex
	var reqs []*collector.ExportMetricsServiceRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading request: %v", err)
			return
		}
		req := &collector.ExportMetricsServiceRequest{}
		if err := proto.Unmarshal(body, req); err != nil {
			t.Errorf("decoding request: %v", err)
			return
		}
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")

	ctx := context.Background()
	res := resource.NewSchemaless(
		attribute.String("service.name", "toolbox-test"),
		attribute.String("service.version", "1.2.3"),
	)
	mp, err := newMeterProvider(ctx, res, strings.TrimPrefix(srv.URL, "http://"), false, "")
	if err != nil {
		t.Fatalf("newMeterProvider() returned error: %v", err)
	}
	counter, err := mp.Meter("test").Int64Counter("toolbox.test.count")
	if err != nil {
		t.Fatalf("creating counter: %v", err)
	}
	counter.Add(ctx, 1)
	if err := mp.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown() returned error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) == 0 || len(reqs[0].ResourceMetrics) == 0 {
		t.Fatal("no metrics were exported")
	}
	got := map[string]string{}
	for _, kv := range reqs[0].ResourceMetrics[0].Resource.GetAttributes() {
		got[kv.Key] = kv.Value.GetStringValue()
	}
	if got["service.name"] != "toolbox-test" || got["service.version"] != "1.2.3" {
		t.Errorf("metric resource service.name = %q, service.version = %q; want %q, %q",
			got["service.name"], got["service.version"], "toolbox-test", "1.2.3")
	}
}
