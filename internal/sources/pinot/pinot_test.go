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

package pinot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"go.opentelemetry.io/otel"
)

func boolPtr(b bool) *bool { return &b }

func TestParseFromYamlPinot(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "all fields specified",
			in: `
			kind: source
			name: my-pinot
			type: pinot
			brokerUrl: https://broker.example.com:8099
			controllerUrl: https://controller.example.com:9000
			database: analytics
			user: admin
			password: secret
			queryTimeout: 30s
			useMultistageEngine: false
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-pinot": Config{
					Name:                "my-pinot",
					Type:                "pinot",
					BrokerURL:           "https://broker.example.com:8099",
					ControllerURL:       "https://controller.example.com:9000",
					Database:            "analytics",
					User:                "admin",
					Password:            "secret",
					QueryTimeout:        "30s",
					UseMultistageEngine: boolPtr(false),
					ReadOnly:            true,
				},
			},
		},
		{
			desc: "minimal configuration",
			in: `
			kind: source
			name: my-pinot
			type: pinot
			brokerUrl: http://localhost:8099
			`,
			want: map[string]sources.SourceConfig{
				"my-pinot": Config{
					Name:      "my-pinot",
					Type:      "pinot",
					BrokerURL: "http://localhost:8099",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

func TestFailParseFromYamlPinot(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-pinot
			type: pinot
			brokerUrl: http://localhost:8099
			foo: bar
			`,
			err: `unknown field "foo"`,
		},
		{
			desc: "missing broker URL",
			in: `
			kind: source
			name: my-pinot
			type: pinot
			`,
			err: `Field validation for 'BrokerURL' failed on the 'required' tag`,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			if !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("unexpected error: got %q, want it to contain %q", err.Error(), tc.err)
			}
		})
	}
}

func TestNewSourceRejectsInvalidConfig(t *testing.T) {
	tcs := []struct {
		desc string
		cfg  Config
		err  string
	}{
		{"scheme other than http(s)", Config{BrokerURL: "ftp://broker:8099"}, "scheme must be http or https"},
		{"missing host", Config{BrokerURL: "http://"}, "missing host"},
		{"credentials in the URL", Config{BrokerURL: "http://admin:secret@broker:8099"}, "not in the URL"},
		{"invalid controller URL", Config{BrokerURL: "http://broker:8099", ControllerURL: "controller:9000"}, "invalid controllerUrl"},
		{"unparseable timeout", Config{BrokerURL: "http://broker:8099", QueryTimeout: "soon"}, "invalid queryTimeout"},
		{"non-positive timeout", Config{BrokerURL: "http://broker:8099", QueryTimeout: "0s"}, "must be positive"},
		{"token and user", Config{BrokerURL: "http://broker:8099", AuthToken: "t", User: "admin"}, "not both"},
		{"password without user", Config{BrokerURL: "http://broker:8099", Password: "secret"}, "without user"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, err := newSource(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("got error %v, want it to contain %q", err, tc.err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error leaks the password: %v", err)
			}
		})
	}
}

func TestBuildAuthHeader(t *testing.T) {
	tcs := []struct {
		desc                  string
		user, password, token string
		want                  string
	}{
		{"no credentials", "", "", "", ""},
		{"basic auth", "admin", "secret", "", "Basic YWRtaW46c2VjcmV0"},
		{"user without password", "admin", "", "", "Basic YWRtaW46"},
		{"bare token is a bearer token", "", "", "abc", "Bearer abc"},
		{"token that names its scheme", "", "", "Basic YWRtaW46c2VjcmV0", "Basic YWRtaW46c2VjcmV0"},
		{"bearer token passed through", "", "", "Bearer abc", "Bearer abc"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := buildAuthHeader(tc.user, tc.password, tc.token)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// fakePinot serves a broker and controller from one test server.
type fakePinot struct {
	t        *testing.T
	queries  []map[string]string
	headers  []http.Header
	response string
	status   int
	tables   map[string]string
}

func (f *fakePinot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.headers = append(f.headers, r.Header.Clone())
	switch {
	case r.URL.Path == "/health":
		// Like Pinot, the health check only serves plain text.
		if accept := r.Header.Get("Accept"); accept != "" && !strings.Contains(accept, "text/plain") && !strings.Contains(accept, "*/*") {
			http.Error(w, `{"code":406,"error":"HTTP 406 Not Acceptable"}`, http.StatusNotAcceptable)
			return
		}
		_, _ = io.WriteString(w, "OK")
	case r.Method == http.MethodPost && r.URL.Path == "/query/sql":
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.t.Errorf("unable to decode query body: %s", err)
		}
		f.queries = append(f.queries, body)
		if f.status != 0 {
			w.WriteHeader(f.status)
		}
		_, _ = io.WriteString(w, f.response)
	case r.URL.Path == "/tables":
		names := []string{}
		for name := range f.tables {
			names = append(names, name)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tables": names})
	case strings.HasPrefix(r.URL.Path, "/tables/") && strings.HasSuffix(r.URL.Path, "/schema"):
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/tables/"), "/schema")
		schema, ok := f.tables[name]
		if !ok {
			// The controller lists a table in a named database by its
			// qualified name but serves its schema by either name.
			schema, ok = f.tables["analytics."+name]
		}
		if !ok {
			http.Error(w, `{"code":404,"error":"not found"}`, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, schema)
	default:
		http.NotFound(w, r)
	}
}

func newTestSource(t *testing.T, cfg Config, fake *fakePinot) *Source {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	cfg.Name, cfg.Type = "my-pinot", SourceType
	cfg.BrokerURL = srv.URL
	if cfg.ControllerURL == "" {
		cfg.ControllerURL = srv.URL
	}
	s, err := cfg.Initialize(context.Background(), otel.Tracer("test"))
	if err != nil {
		t.Fatalf("unable to initialize source: %s", err)
	}
	return s.(*Source)
}

func TestRunSQLReturnsRows(t *testing.T) {
	fake := &fakePinot{t: t, response: `{
		"resultTable": {
			"dataSchema": {"columnNames": ["teamID", "n", "big"], "columnDataTypes": ["STRING", "LONG", "LONG"]},
			"rows": [["CHN", 4720, 9007199254740993], ["PHI", 4621, null]]
		},
		"exceptions": [],
		"partialResult": false
	}`}
	s := newTestSource(t, Config{QueryTimeout: "30s"}, fake)

	got, err := s.RunSQL(context.Background(), "SELECT 1")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := []any{
		map[string]any{"teamID": "CHN", "n": json.Number("4720"), "big": json.Number("9007199254740993")},
		map[string]any{"teamID": "PHI", "n": json.Number("4621"), "big": nil},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect rows: diff %v", diff)
	}

	wantQuery := map[string]string{"sql": "SELECT 1", "queryOptions": "useMultistageEngine=true;timeoutMs=30000"}
	if diff := cmp.Diff(wantQuery, fake.queries[0]); diff != "" {
		t.Fatalf("incorrect query request: diff %v", diff)
	}
}

func TestRunSQLWithoutResultTable(t *testing.T) {
	fake := &fakePinot{t: t, response: `{"exceptions": [], "partialResult": false}`}
	s := newTestSource(t, Config{}, fake)
	got, err := s.RunSQL(context.Background(), "SELECT 1")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if diff := cmp.Diff([]any{}, got); diff != "" {
		t.Fatalf("incorrect rows: diff %v", diff)
	}
}

func TestRunSQLSingleStageEngine(t *testing.T) {
	fake := &fakePinot{t: t, response: `{"resultTable": {"dataSchema": {"columnNames": []}, "rows": []}}`}
	s := newTestSource(t, Config{UseMultistageEngine: boolPtr(false)}, fake)
	if _, err := s.RunSQL(context.Background(), "SELECT 1"); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if got := fake.queries[0]["queryOptions"]; got != "useMultistageEngine=false" {
		t.Fatalf("got query options %q, want the engine sent explicitly", got)
	}
}

func TestRunSQLErrors(t *testing.T) {
	tcs := []struct {
		desc       string
		response   string
		status     int
		wantErr    string
		wantServer bool
	}{
		{
			desc:     "query exception",
			response: `{"exceptions": [{"errorCode": 710, "message": "Unknown columnName 'nope'"}], "partialResult": true}`,
			wantErr:  "pinot query error 710: Unknown columnName 'nope'",
		},
		{
			desc:       "server unavailable",
			response:   `{"exceptions": [{"errorCode": 425, "message": "No segment available"}]}`,
			wantErr:    "pinot query error 425",
			wantServer: true,
		},
		{
			desc:       "partial result without exceptions",
			response:   `{"resultTable": {"dataSchema": {"columnNames": ["n"]}, "rows": [[1]]}, "exceptions": [], "partialResult": true}`,
			wantErr:    "partial result",
			wantServer: true,
		},
		{
			desc:     "unexpected HTTP status",
			response: "upstream unavailable",
			status:   http.StatusServiceUnavailable,
			wantErr:  "HTTP status 503: upstream unavailable",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			fake := &fakePinot{t: t, response: tc.response, status: tc.status}
			s := newTestSource(t, Config{}, fake)
			_, err := s.RunSQL(context.Background(), "SELECT 1")
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got error %v, want it to contain %q", err, tc.wantErr)
			}
			var queryErr *QueryError
			if errors.As(err, &queryErr) && queryErr.IsServerError() != tc.wantServer {
				t.Fatalf("IsServerError() = %t, want %t", queryErr.IsServerError(), tc.wantServer)
			}
		})
	}
}

func TestRunSQLReadOnly(t *testing.T) {
	fake := &fakePinot{t: t, response: `{"resultTable": {"dataSchema": {"columnNames": ["n"]}, "rows": [[1]]}}`}
	s := newTestSource(t, Config{ReadOnly: true}, fake)
	if !s.IsReadOnly() {
		t.Fatalf("IsReadOnly() = false, want true")
	}
	if _, err := s.RunSQL(context.Background(), "SET timeoutMs = 1000; SELECT 1"); err != nil {
		t.Fatalf("unexpected error for a query: %s", err)
	}
	_, err := s.RunSQL(context.Background(), "INSERT INTO t FROM FILE 's3://bucket/path'")
	if !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("got error %v, want ErrNotReadOnly", err)
	}
	if len(fake.queries) != 1 {
		t.Fatalf("the rejected statement reached the broker: %v", fake.queries)
	}
}

func TestRequestHeaders(t *testing.T) {
	fake := &fakePinot{t: t, response: `{}`}
	s := newTestSource(t, Config{Database: "analytics", User: "admin", Password: "secret"}, fake)
	fake.headers = nil
	if _, err := s.RunSQL(context.Background(), "SELECT 1"); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	h := fake.headers[0]
	if got := h.Get("database"); got != "analytics" {
		t.Errorf("database header = %q, want %q", got, "analytics")
	}
	if got := h.Get("Authorization"); got != "Basic YWRtaW46c2VjcmV0" {
		t.Errorf("Authorization header = %q", got)
	}

	// The default database is sent without a header, which pre-1.1 clusters
	// do not understand.
	fake = &fakePinot{t: t, response: `{}`}
	s = newTestSource(t, Config{Database: "default"}, fake)
	if _, err := s.RunSQL(context.Background(), "SELECT 1"); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if got := fake.headers[len(fake.headers)-1].Get("database"); got != "" {
		t.Errorf("database header = %q, want none for the default database", got)
	}
}

const baseballSchema = `{
	"schemaName": "baseballStats",
	"dimensionFieldSpecs": [
		{"name": "playerName", "dataType": "STRING"},
		{"name": "teams", "dataType": "STRING", "singleValueField": false}
	],
	"metricFieldSpecs": [{"name": "homeRuns", "dataType": "INT"}],
	"dateTimeFieldSpecs": [{"name": "ts", "dataType": "TIMESTAMP", "format": "TIMESTAMP", "granularity": "1:MILLISECONDS"}],
	"primaryKeyColumns": ["playerName"]
}`

const legacyTimeSchema = `{
	"schemaName": "events",
	"dimensionFieldSpecs": [{"name": "kind", "dataType": "STRING"}],
	"timeFieldSpec": {"incomingGranularitySpec": {"name": "daysSinceEpoch", "dataType": "INT", "timeType": "DAYS"}}
}`

func TestListTables(t *testing.T) {
	fake := &fakePinot{t: t, tables: map[string]string{"baseballStats": baseballSchema, "events": legacyTimeSchema}}
	s := newTestSource(t, Config{}, fake)

	got, err := s.ListTables(context.Background(), nil, false)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := []any{
		map[string]any{
			"name":     "baseballStats",
			"database": "default",
			"columns": []map[string]any{
				{"name": "playerName", "dataType": "STRING", "fieldType": "DIMENSION", "singleValue": true},
				{"name": "teams", "dataType": "STRING", "fieldType": "DIMENSION", "singleValue": false},
				{"name": "homeRuns", "dataType": "INT", "fieldType": "METRIC", "singleValue": true},
				{"name": "ts", "dataType": "TIMESTAMP", "fieldType": "DATE_TIME", "singleValue": true},
			},
			"primaryKeyColumns": []string{"playerName"},
		},
		map[string]any{
			"name":     "events",
			"database": "default",
			"columns": []map[string]any{
				{"name": "kind", "dataType": "STRING", "fieldType": "DIMENSION", "singleValue": true},
				{"name": "daysSinceEpoch", "dataType": "INT", "fieldType": "TIME", "singleValue": true},
			},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect tables: diff %v", diff)
	}
}

func TestListTablesNamesOnly(t *testing.T) {
	fake := &fakePinot{t: t, tables: map[string]string{"baseballStats": baseballSchema, "events": legacyTimeSchema}}
	s := newTestSource(t, Config{}, fake)
	fake.headers = nil

	got, err := s.ListTables(context.Background(), nil, true)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := []any{
		map[string]any{"name": "baseballStats", "database": "default"},
		map[string]any{"name": "events", "database": "default"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect tables: diff %v", diff)
	}
	if len(fake.headers) != 1 {
		t.Fatalf("got %d requests, want a single listing request", len(fake.headers))
	}
}

func TestListTablesInNamedDatabase(t *testing.T) {
	fake := &fakePinot{t: t, tables: map[string]string{"analytics.events": legacyTimeSchema}}
	s := newTestSource(t, Config{Database: "analytics"}, fake)
	got, err := s.ListTables(context.Background(), nil, true)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := []any{map[string]any{"name": "events", "database": "analytics"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect tables: diff %v", diff)
	}
}

func TestListTablesDropsOtherDatabases(t *testing.T) {
	// A controller that ignores the database header lists every database's
	// tables; only the configured database's are returned.
	tables := map[string]string{"baseballStats": baseballSchema, "analytics.events": legacyTimeSchema}
	tcs := []struct {
		database string
		want     []any
	}{
		{"", []any{map[string]any{"name": "baseballStats", "database": "default"}}},
		{"analytics", []any{map[string]any{"name": "events", "database": "analytics"}}},
	}
	for _, tc := range tcs {
		t.Run("database "+tc.database, func(t *testing.T) {
			s := newTestSource(t, Config{Database: tc.database}, &fakePinot{t: t, tables: tables})
			got, err := s.ListTables(context.Background(), nil, true)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect tables: diff %v", diff)
			}
		})
	}
}

func TestListTablesByName(t *testing.T) {
	fake := &fakePinot{t: t, tables: map[string]string{"baseballStats": baseballSchema}}
	s := newTestSource(t, Config{}, fake)

	got, err := s.ListTables(context.Background(), []string{"baseballStats"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if diff := cmp.Diff([]any{map[string]any{"name": "baseballStats", "database": "default"}}, got); diff != "" {
		t.Fatalf("incorrect tables: diff %v", diff)
	}

	_, err = s.ListTables(context.Background(), []string{"missing"}, false)
	var queryErr *QueryError
	if !errors.As(err, &queryErr) || !strings.Contains(err.Error(), `"missing" does not exist`) {
		t.Fatalf("got error %v, want a missing-table query error", err)
	}

	// A name is escaped as one path segment, so it cannot reach another
	// controller endpoint.
	_, err = s.ListTables(context.Background(), []string{"../tables"}, false)
	if !errors.As(err, &queryErr) {
		t.Fatalf("got error %v, want a missing-table query error", err)
	}
}

func TestListTablesWithoutController(t *testing.T) {
	s, err := newSource(Config{BrokerURL: "http://broker:8099"})
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if s.HasController() {
		t.Fatalf("HasController() = true, want false")
	}
	if _, err := s.ListTables(context.Background(), nil, false); !errors.Is(err, ErrNoController) {
		t.Fatalf("got error %v, want ErrNoController", err)
	}
}

func TestInitializeFailsWhenUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, err := Config{Name: "my-pinot", Type: SourceType, BrokerURL: srv.URL}.Initialize(context.Background(), otel.Tracer("test"))
	if err == nil || !strings.Contains(err.Error(), "broker health check failed") {
		t.Fatalf("got error %v, want a failed broker health check", err)
	}
}
