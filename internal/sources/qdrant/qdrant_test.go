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

package qdrant_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/qdrant"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestParseFromYamlQdrant(t *testing.T) {
	in := `
	kind: source
	name: my-qdrant
	type: qdrant
	url: http://localhost:6333
	apiKey: my-api-key
	`
	want := server.SourceConfigs{
		"my-qdrant": qdrant.Config{
			Name:   "my-qdrant",
			Type:   qdrant.SourceType,
			URL:    "http://localhost:6333",
			APIKey: "my-api-key",
		},
	}
	got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(in))
	if err != nil {
		t.Fatalf("unable to unmarshal: %s", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect parse (-want +got):\n%s", diff)
	}
}

func TestFailParseFromYamlQdrant(t *testing.T) {
	in := `
	kind: source
	name: my-qdrant
	type: qdrant
	`
	_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(in))
	if err == nil || !strings.Contains(err.Error(), "'Config.URL' Error:Field validation for 'URL' failed on the 'required' tag") {
		t.Fatalf("got error %v, want a missing url error", err)
	}
}

func newSource(t *testing.T, handler http.HandlerFunc, apiKey string) (sources.Source, error) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cfg := qdrant.Config{Name: "q", Type: qdrant.SourceType, URL: srv.URL + "/", APIKey: apiKey}
	ctx := util.WithUserAgent(context.Background(), "test")
	return cfg.Initialize(ctx, noop.NewTracerProvider().Tracer("test"))
}

func TestInitializeChecksAPIKey(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"result":{"collections":[]}}`)
	}
	if _, err := newSource(t, handler, "secret"); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if _, err := newSource(t, handler, "wrong"); err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("got error %v, want a 401 error", err)
	}
}

func TestQueryAndUpsert(t *testing.T) {
	bodies := map[string]any{}
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies[r.Method+" "+r.URL.RequestURI()] = body
		switch r.URL.Path {
		case "/collections":
			_, _ = io.WriteString(w, `{"result":{"collections":[]}}`)
		case "/collections/docs/points/query":
			_, _ = io.WriteString(w, `{"result":{"points":[{"id":1,"score":0.9,"payload":{"text":"hello"}}]}}`)
		case "/collections/docs/points":
			_, _ = io.WriteString(w, `{"result":{"operation_id":1,"status":"completed"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"status":{"error":"Not found: Collection doesn't exist!"}}`)
		}
	}
	src, err := newSource(t, handler, "")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	s := src.(*qdrant.Source)
	ctx := context.Background()

	points, err := s.QueryPoints(ctx, "docs", map[string]any{"query": []float32{0.5}})
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	wantPoints := []any{map[string]any{"id": 1.0, "score": 0.9, "payload": map[string]any{"text": "hello"}}}
	if diff := cmp.Diff(wantPoints, points); diff != "" {
		t.Errorf("unexpected points (-want +got):\n%s", diff)
	}

	if err := s.UpsertPoint(ctx, "docs", map[string]any{"id": "a", "vector": []float32{1}}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	wantBody := map[string]any{"points": []any{map[string]any{"id": "a", "vector": []any{1.0}}}}
	if diff := cmp.Diff(wantBody, bodies["PUT /collections/docs/points?wait=true"]); diff != "" {
		t.Errorf("unexpected upsert body (-want +got):\n%s", diff)
	}

	_, err = s.QueryPoints(ctx, "missing", map[string]any{"query": []float32{0.5}})
	if err == nil || !strings.Contains(err.Error(), "status 404") || !strings.Contains(err.Error(), "doesn't exist") {
		t.Fatalf("got error %v, want a 404 error with the Qdrant message", err)
	}
}
