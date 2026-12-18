// Copyright 2025 Google LLC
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

package elasticsearch_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/elastic/elastic-transport-go/v8/elastictransport"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/elasticsearch"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
)

func TestParseFromYamlElasticsearch(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-es-instance
			type: elasticsearch
			addresses:
				- http://localhost:9200
			apikey: somekey
			`,
			want: map[string]sources.SourceConfig{
				"my-es-instance": elasticsearch.Config{
					Name:      "my-es-instance",
					Type:      elasticsearch.SourceType,
					Addresses: []string{"http://localhost:9200"},
					APIKey:    "somekey",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("failed to parse yaml: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("unexpected config diff (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFailParseFromYaml(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-es-instance
			type: elasticsearch
			addresses:
				- http://localhost:9200
			foo: bar
			`,
			err: "error unmarshaling source: unable to parse source \"my-es-instance\" as \"elasticsearch\": [3:1] unknown field \"foo\"\n   1 | addresses:\n   2 | - http://localhost:9200\n>  3 | foo: bar\n       ^\n   4 | name: my-es-instance\n   5 | type: elasticsearch",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

func TestTool_esqlToMap(t1 *testing.T) {
	tests := []struct {
		name   string
		result elasticsearch.EsqlResult
		want   []map[string]any
	}{
		{
			name: "simple case with two rows",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "first_name", Type: "text"},
					{Name: "last_name", Type: "text"},
				},
				Values: [][]any{
					{"John", "Doe"},
					{"Jane", "Smith"},
				},
			},
			want: []map[string]any{
				{"first_name": "John", "last_name": "Doe"},
				{"first_name": "Jane", "last_name": "Smith"},
			},
		},
		{
			name: "different data types",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
					{Name: "active", Type: "boolean"},
					{Name: "score", Type: "float"},
				},
				Values: [][]any{
					{1, true, 95.5},
					{2, false, 88.0},
				},
			},
			want: []map[string]any{
				{"id": 1, "active": true, "score": 95.5},
				{"id": 2, "active": false, "score": 88.0},
			},
		},
		{
			name: "no rows",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
					{Name: "name", Type: "text"},
				},
				Values: [][]any{},
			},
			want: []map[string]any{},
		},
		{
			name: "null values",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
					{Name: "name", Type: "text"},
				},
				Values: [][]any{
					{1, nil},
					{2, "Alice"},
				},
			},
			want: []map[string]any{
				{"id": 1, "name": nil},
				{"id": 2, "name": "Alice"},
			},
		},
		{
			name: "missing values in a row",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
					{Name: "name", Type: "text"},
					{Name: "age", Type: "integer"},
				},
				Values: [][]any{
					{1, "Bob"},
					{2, "Charlie", 30},
				},
			},
			want: []map[string]any{
				{"id": 1, "name": "Bob", "age": nil},
				{"id": 2, "name": "Charlie", "age": 30},
			},
		},
		{
			name: "all null row",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
					{Name: "name", Type: "text"},
				},
				Values: [][]any{
					nil,
				},
			},
			want: []map[string]any{
				{},
			},
		},
		{
			name: "empty columns",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{},
				Values: [][]any{
					{},
					{},
				},
			},
			want: []map[string]any{
				{},
				{},
			},
		},
		{
			name: "more values than columns",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{
					{Name: "id", Type: "integer"},
				},
				Values: [][]any{
					{1, "extra"},
				},
			},
			want: []map[string]any{
				{"id": 1},
			},
		},
		{
			name: "no columns but with values",
			result: elasticsearch.EsqlResult{
				Columns: []elasticsearch.EsqlColumn{},
				Values: [][]any{
					{1, "data"},
				},
			},
			want: []map[string]any{
				{},
			},
		},
	}
	for _, tt := range tests {
		t1.Run(tt.name, func(t1 *testing.T) {
			if got := elasticsearch.EsqlToMap(tt.result); !reflect.DeepEqual(got, tt.want) {
				t1.Errorf("esqlToMap() = %v, want %v", got, tt.want)
			}
		})
	}
}

// fakeEsTransport is a stub EsClient that returns a canned HTTP response,
// so RunSQL can be exercised without a live Elasticsearch cluster.
type fakeEsTransport struct {
	statusCode int
	body       string
}

func (f fakeEsTransport) Perform(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: f.statusCode,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(f.body)),
	}, nil
}

func (f fakeEsTransport) InstrumentationEnabled() elastictransport.Instrumentation {
	return nil
}

// TestRunSQLError covers the case where Elasticsearch answers a query with a
// JSON error object and a non-2xx status. RunSQL must report that as an error
// so the MCP layer marks the tool result with isError, rather than handing the
// error object back as a successful result.
func TestRunSQLError(t *testing.T) {
	tcs := []struct {
		name       string
		statusCode int
		body       string
		wantErr    []string
	}{
		{
			name:       "unknown index",
			statusCode: 400,
			body:       `{"error":{"root_cause":[{"type":"verification_exception","reason":"Unknown index [logs]"}],"type":"verification_exception","reason":"Unknown index [logs]"},"status":400}`,
			wantErr:    []string{"400 Bad Request", "Unknown index [logs]"},
		},
		{
			name:       "parse failure",
			statusCode: 400,
			body:       `{"error":{"type":"parsing_exception","reason":"line 1:1: mismatched input"},"status":400}`,
			wantErr:    []string{"400 Bad Request", "parsing_exception"},
		},
		{
			name:       "server error",
			statusCode: 500,
			body:       `{"error":{"type":"circuit_breaking_exception"},"status":500}`,
			wantErr:    []string{"500 Internal Server Error", "circuit_breaking_exception"},
		},
		{
			name:       "non-json error body falls back to status only",
			statusCode: 503,
			body:       `service unavailable`,
			wantErr:    []string{"503 Service Unavailable"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			s := &elasticsearch.Source{
				Client: fakeEsTransport{statusCode: tc.statusCode, body: tc.body},
			}

			got, err := s.RunSQL(context.Background(), "json", "FROM logs", nil)
			if err == nil {
				t.Fatalf("RunSQL returned no error for status %d, result: %v", tc.statusCode, got)
			}
			if got != nil {
				t.Errorf("RunSQL returned result %v alongside the error, want nil", got)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err.Error(), want)
				}
			}
		})
	}
}

// TestRunSQLSuccess guards the success path, so flagging errors does not turn
// ordinary 2xx responses into failures.
func TestRunSQLSuccess(t *testing.T) {
	body := `{"columns":[{"name":"first_name","type":"text"},{"name":"age","type":"integer"}],"values":[["John",30],["Jane",25]]}`
	s := &elasticsearch.Source{
		Client: fakeEsTransport{statusCode: 200, body: body},
	}

	got, err := s.RunSQL(context.Background(), "json", "FROM people", nil)
	if err != nil {
		t.Fatalf("RunSQL returned an unexpected error: %v", err)
	}

	want := []map[string]any{
		{"first_name": "John", "age": json.Number("30")},
		{"first_name": "Jane", "age": json.Number("25")},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("RunSQL result mismatch (-want +got):\n%s", diff)
	}
}
