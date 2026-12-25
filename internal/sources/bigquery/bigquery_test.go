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

package bigquery_test

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	bigqueryapi "cloud.google.com/go/bigquery"
	"cloud.google.com/go/civil"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestParseFromYamlBigQuery(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "all fields specified",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: asia
			writeMode: blocked
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "asia",
					WriteMode:          "blocked",
					UseClientOAuth:     "",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with readOnly true",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					ReadOnly:           func() *bool { b := true; return &b }(),
					WriteMode:          "blocked",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with readOnly false",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			readOnly: false
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					ReadOnly:           func() *bool { b := false; return &b }(),
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "use client auth example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			useClientOAuth: "true"
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					UseClientOAuth:     "true",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with custom auth header name example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			useClientOAuth: X-Custom-Auth
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					UseClientOAuth:     "X-Custom-Auth",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "use client auth with unquoted true",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			useClientOAuth: true
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					UseClientOAuth:     "true",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "use client auth with unquoted false",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			useClientOAuth: false
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					UseClientOAuth:     "false",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "quota project with client auth example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			useClientOAuth: true
			quotaProject: billing-project
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					UseClientOAuth:     "true",
					QuotaProject:       "billing-project",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with allowed datasets example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			allowedDatasets:
			- my_dataset
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					AllowedDatasets:    []string{"my_dataset"},
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with service account impersonation example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			impersonateServiceAccount: service-account@my-project.iam.gserviceaccount.com
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:                      "my-instance",
					Type:                      bigquery.SourceType,
					Project:                   "my-project",
					Location:                  "us",
					ImpersonateServiceAccount: "service-account@my-project.iam.gserviceaccount.com",
					WriteMode:                 "allowed",
					MaxQueryResultRows:        50,
				},
			},
		},
		{
			desc: "with custom scopes example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			scopes:
			- https://www.googleapis.com/auth/bigquery
			- https://www.googleapis.com/auth/cloud-platform
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					Scopes:             []string{"https://www.googleapis.com/auth/bigquery", "https://www.googleapis.com/auth/cloud-platform"},
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with max query result rows example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			maxQueryResultRows: 10
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					MaxQueryResultRows: 10,
					WriteMode:          "allowed",
				},
			},
		},
		{
			desc: "with maximum bytes billed example",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			maximumBytesBilled: 10737418240
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					Location:           "us",
					MaximumBytesBilled: 10737418240,
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with api endpoint",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			apiEndpoint: http://localhost:9050
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					APIEndpoint:        "http://localhost:9050",
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
				},
			},
		},
		{
			desc: "with sql commenter",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			sqlCommenter: true
			`,
			want: map[string]sources.SourceConfig{
				"my-instance": bigquery.Config{
					Name:               "my-instance",
					Type:               bigquery.SourceType,
					Project:            "my-project",
					SQLCommenter:       testutils.BoolPtr(true),
					WriteMode:          "allowed",
					MaxQueryResultRows: 50,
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
				t.Fatalf("incorrect parse (-want +got):\n%s", diff)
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
			name: my-instance
			type: bigquery
			project: my-project
			location: us
			foo: bar
			`,
			err: "error unmarshaling source: unable to parse source \"my-instance\" as \"bigquery\": [1:1] unknown field \"foo\"\n>  1 | foo: bar\n       ^\n   2 | location: us\n   3 | name: my-instance\n   4 | project: my-project\n   5 | ",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			location: us
			`,
			err: "error unmarshaling source: unable to parse source \"my-instance\" as \"bigquery\": Key: 'Config.Project' Error:Field validation for 'Project' failed on the 'required' tag",
		},
		{
			desc: "negative maximum bytes billed",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			maximumBytesBilled: -1
			`,
			err: "error unmarshaling source: unable to parse source \"my-instance\" as \"bigquery\": [1:21] Key: 'Config.MaximumBytesBilled' Error:Field validation for 'MaximumBytesBilled' failed on the 'gte' tag\n>  1 | maximumBytesBilled: -1\n                           ^\n   2 | name: my-instance\n   3 | project: my-project\n   4 | type: bigquery",
		},
		{
			desc: "invalid value for write mode",
			in: `
			kind: source
			name: my-instance
			type: bigquery
			project: my-project
			writeMode: foo
			`,
			err: "error unmarshaling source: unable to parse source \"my-instance\" as \"bigquery\": [4:12] Key: 'Config.WriteMode' Error:Field validation for 'WriteMode' failed on the 'oneof' tag\n   1 | name: my-instance\n   2 | project: my-project\n   3 | type: bigquery\n>  4 | writeMode: foo\n                  ^\n",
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

func TestNormalizeEndpoint(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want string
	}{
		{desc: "empty", in: "", want: ""},
		{desc: "whitespace only", in: "  ", want: ""},
		{desc: "https with host, no port", in: "https://proxy.example.com", want: "https://proxy.example.com:443"},
		{desc: "http with localhost and explicit port", in: "http://localhost:9050", want: "http://localhost:9050"},
		{desc: "bare host defaults to https and port 443", in: "proxy.example.com", want: "https://proxy.example.com:443"},
		{desc: "bare host with port keeps port and adds https", in: "host:8443", want: "https://host:8443"},
		{desc: "root trailing slash stripped", in: "https://proxy.example.com/", want: "https://proxy.example.com:443"},
		{desc: "custom path trailing slash preserved", in: "https://proxy.example.com/custom/path/", want: "https://proxy.example.com:443/custom/path/"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := bigquery.NormalizeEndpoint(tc.in)
			if got != tc.want {
				t.Errorf("NormalizeEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeValue(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected any
	}{
		{
			name:     "big.Rat 1/3 (NUMERIC scale 9)",
			input:    new(big.Rat).SetFrac64(1, 3),               // 0.33333333333...
			expected: "0.33333333333333333333333333333333333333", // FloatString(38)
		},
		{
			name:     "big.Rat 19/2 (9.5)",
			input:    new(big.Rat).SetFrac64(19, 2),
			expected: "9.5",
		},
		{
			name:     "big.Rat 12341/10 (1234.1)",
			input:    new(big.Rat).SetFrac64(12341, 10),
			expected: "1234.1",
		},
		{
			name:     "big.Rat 10/1 (10)",
			input:    new(big.Rat).SetFrac64(10, 1),
			expected: "10",
		},
		{
			name:     "string",
			input:    "hello",
			expected: "hello",
		},
		{
			name:     "float64 finite",
			input:    1.5,
			expected: 1.5,
		},
		{
			name:     "float64 NaN",
			input:    math.NaN(),
			expected: "NaN",
		},
		{
			name:     "float64 +Infinity",
			input:    math.Inf(1),
			expected: "Infinity",
		},
		{
			name:     "float64 -Infinity",
			input:    math.Inf(-1),
			expected: "-Infinity",
		},
		{
			name:     "slice with NaN and Infinity (ARRAY or STRUCT values)",
			input:    []any{1.0, math.NaN(), math.Inf(1), math.Inf(-1)},
			expected: []any{1.0, "NaN", "Infinity", "-Infinity"},
		},
		{
			name:     "nested slice with NaN (STRUCT inside ARRAY)",
			input:    []any{[]any{math.NaN(), "a"}},
			expected: []any{[]any{"NaN", "a"}},
		},
		{
			name:     "int",
			input:    123,
			expected: 123,
		},
		{
			name: "nested slice of big.Rat",
			input: []any{
				new(big.Rat).SetFrac64(19, 2),
				new(big.Rat).SetFrac64(1, 4),
			},
			expected: []any{"9.5", "0.25"},
		},
		{
			name: "nested map of big.Rat",
			input: map[string]any{
				"val1": new(big.Rat).SetFrac64(19, 2),
				"val2": new(big.Rat).SetFrac64(1, 2),
			},
			expected: map[string]any{
				"val1": "9.5",
				"val2": "0.5",
			},
		},
		{
			name: "complex nested structure",
			input: map[string]any{
				"list": []any{
					map[string]any{
						"rat": new(big.Rat).SetFrac64(3, 2),
					},
				},
			},
			expected: map[string]any{
				"list": []any{
					map[string]any{
						"rat": "1.5",
					},
				},
			},
		},
		{
			name: "slice of *big.Rat",
			input: []*big.Rat{
				new(big.Rat).SetFrac64(19, 2),
				new(big.Rat).SetFrac64(1, 4),
			},
			expected: []any{"9.5", "0.25"},
		},
		{
			name:     "slice of strings",
			input:    []string{"a", "b"},
			expected: []any{"a", "b"},
		},
		{
			name:     "byte slice (BYTES)",
			input:    []byte("hello"),
			expected: []byte("hello"),
		},
		{
			name:     "INTERVAL",
			input:    &bigqueryapi.IntervalValue{Days: 1},
			expected: "0-0 1 0:0:0",
		},
		{
			name: "INTERVAL with every part and fractional seconds",
			input: &bigqueryapi.IntervalValue{
				Years: 1, Months: 2, Days: 3, Hours: 4, Minutes: 5, Seconds: 6, SubSecondNanos: 789000000,
			},
			expected: "1-2 3 4:5:6.789",
		},
		{
			name: "negative INTERVAL",
			input: &bigqueryapi.IntervalValue{
				Years: -1, Months: -2, Days: -3, Hours: -4, Minutes: -5, Seconds: -6,
			},
			expected: "-1-2 -3 -4:5:6",
		},
		{
			name:     "INTERVAL half second is padded to milliseconds",
			input:    &bigqueryapi.IntervalValue{SubSecondNanos: 500000000},
			expected: "0-0 0 0:0:0.500",
		},
		{
			name:     "INTERVAL hundredths are padded to milliseconds",
			input:    &bigqueryapi.IntervalValue{SubSecondNanos: 120000000},
			expected: "0-0 0 0:0:0.120",
		},
		{
			name:     "INTERVAL microseconds keep 6 digits",
			input:    &bigqueryapi.IntervalValue{SubSecondNanos: 123456000},
			expected: "0-0 0 0:0:0.123456",
		},
		{
			name:     "INTERVAL below a millisecond is padded to microseconds",
			input:    &bigqueryapi.IntervalValue{SubSecondNanos: 500000},
			expected: "0-0 0 0:0:0.000500",
		},
		{
			name:     "INTERVAL one microsecond",
			input:    &bigqueryapi.IntervalValue{SubSecondNanos: 1000},
			expected: "0-0 0 0:0:0.000001",
		},
		{
			name:     "INTERVAL whole seconds have no fraction",
			input:    &bigqueryapi.IntervalValue{Seconds: 1},
			expected: "0-0 0 0:0:1",
		},
		{
			name:     "non-canonical INTERVAL is canonicalized",
			input:    &bigqueryapi.IntervalValue{Months: 14, Minutes: 90},
			expected: "1-2 0 1:30:0",
		},
		{
			name:     "nil INTERVAL pointer",
			input:    (*bigqueryapi.IntervalValue)(nil),
			expected: nil,
		},
		{
			name: "ARRAY of INTERVAL",
			input: []bigqueryapi.Value{
				&bigqueryapi.IntervalValue{Days: 1},
				&bigqueryapi.IntervalValue{Hours: 2},
			},
			expected: []any{"0-0 1 0:0:0", "0-0 0 2:0:0"},
		},
		{
			name: "RANGE<DATE>",
			input: &bigqueryapi.RangeValue{
				Start: civil.Date{Year: 2024, Month: 1, Day: 1},
				End:   civil.Date{Year: 2024, Month: 2, Day: 1},
			},
			expected: "[2024-01-01, 2024-02-01)",
		},
		{
			name:     "RANGE<DATE> with unbounded end",
			input:    &bigqueryapi.RangeValue{Start: civil.Date{Year: 2024, Month: 1, Day: 1}},
			expected: "[2024-01-01, UNBOUNDED)",
		},
		{
			name: "RANGE<DATETIME> with unbounded start",
			input: &bigqueryapi.RangeValue{
				End: civil.DateTime{
					Date: civil.Date{Year: 2024, Month: 2, Day: 1},
					Time: civil.Time{Hour: 12, Minute: 30},
				},
			},
			expected: "[UNBOUNDED, 2024-02-01T12:30:00)",
		},
		{
			name: "RANGE<TIMESTAMP>",
			input: &bigqueryapi.RangeValue{
				Start: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
				End:   time.Date(2024, 1, 1, 6, 0, 0, 500000000, time.UTC),
			},
			expected: "[2024-01-01T00:00:00Z, 2024-01-01T06:00:00.5Z)",
		},
		{
			name:     "RANGE unbounded on both sides",
			input:    &bigqueryapi.RangeValue{},
			expected: "[UNBOUNDED, UNBOUNDED)",
		},
		{
			name:     "nil RANGE pointer",
			input:    (*bigqueryapi.RangeValue)(nil),
			expected: nil,
		},
		{
			name: "ARRAY of RANGE",
			input: []bigqueryapi.Value{
				&bigqueryapi.RangeValue{Start: civil.Date{Year: 2024, Month: 1, Day: 1}},
				&bigqueryapi.RangeValue{End: civil.Date{Year: 2024, Month: 3, Day: 1}},
			},
			expected: []any{"[2024-01-01, UNBOUNDED)", "[UNBOUNDED, 2024-03-01)"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := bigquery.NormalizeValue(tt.input)
			if !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("NormalizeValue() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestBigQuerySource_IsReadOnly(t *testing.T) {
	tests := []struct {
		name          string
		source        *bigquery.Source
		wantReadOnly  bool
		wantWriteMode string
	}{
		{
			name: "writeMode: blocked is read-only",
			source: &bigquery.Source{
				Config: bigquery.Config{
					Name:      "test-source",
					Type:      bigquery.SourceType,
					WriteMode: bigquery.WriteModeBlocked,
				},
			},
			wantReadOnly:  true,
			wantWriteMode: bigquery.WriteModeBlocked,
		},
		{
			name: "writeMode: protected is read-only",
			source: &bigquery.Source{
				Config: bigquery.Config{
					Name:      "test-source",
					Type:      bigquery.SourceType,
					WriteMode: bigquery.WriteModeProtected,
				},
			},
			wantReadOnly:  true,
			wantWriteMode: bigquery.WriteModeProtected,
		},
		{
			name: "writeMode: allowed is not read-only",
			source: &bigquery.Source{
				Config: bigquery.Config{
					Name:      "test-source",
					Type:      bigquery.SourceType,
					WriteMode: bigquery.WriteModeAllowed,
				},
			},
			wantReadOnly:  false,
			wantWriteMode: bigquery.WriteModeAllowed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.source.IsReadOnly(); got != tt.wantReadOnly {
				t.Errorf("IsReadOnly() = %v, want %v", got, tt.wantReadOnly)
			}
			toCfg, ok := tt.source.ToConfig().(bigquery.Config)
			if !ok {
				t.Fatalf("ToConfig() did not return bigquery.Config, got %T", tt.source.ToConfig())
			}
			if toCfg.ReadOnly == nil {
				t.Errorf("ToConfig().ReadOnly is nil, want %v", tt.wantReadOnly)
			} else if *toCfg.ReadOnly != tt.wantReadOnly {
				t.Errorf("ToConfig().ReadOnly = %v, want %v", *toCfg.ReadOnly, tt.wantReadOnly)
			}
			if toCfg.WriteMode != tt.wantWriteMode {
				t.Errorf("ToConfig().WriteMode = %q, want %q", toCfg.WriteMode, tt.wantWriteMode)
			}
		})
	}
}

func TestInitialize_ReadOnlyAndWriteModeValidation(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")
	tracer := noop.NewTracerProvider().Tracer("")

	tests := []struct {
		name          string
		cfg           bigquery.Config
		wantWriteMode string
		wantReadOnly  bool
		wantErr       string
	}{
		// Valid defaulting and success cases
		{
			name: "readOnly: true with empty writeMode defaults to blocked",
			cfg: bigquery.Config{
				ReadOnly:       testutils.BoolPtr(true),
				UseClientOAuth: "true",
			},
			wantWriteMode: bigquery.WriteModeBlocked,
			wantReadOnly:  true,
		},
		{
			name: "readOnly: false with empty writeMode defaults to allowed",
			cfg: bigquery.Config{
				ReadOnly:       testutils.BoolPtr(false),
				UseClientOAuth: "true",
			},
			wantWriteMode: bigquery.WriteModeAllowed,
			wantReadOnly:  false,
		},
		{
			name: "nil readOnly with empty writeMode defaults to allowed",
			cfg: bigquery.Config{
				UseClientOAuth: "true",
			},
			wantWriteMode: bigquery.WriteModeAllowed,
			wantReadOnly:  false,
		},
		{
			name: "readOnly: true with explicit writeMode: blocked",
			cfg: bigquery.Config{
				ReadOnly:       testutils.BoolPtr(true),
				WriteMode:      bigquery.WriteModeBlocked,
				UseClientOAuth: "true",
			},
			wantWriteMode: bigquery.WriteModeBlocked,
			wantReadOnly:  true,
		},
		// Conflict error cases
		{
			name: "readOnly: true + writeMode: allowed",
			cfg: bigquery.Config{
				ReadOnly:  testutils.BoolPtr(true),
				WriteMode: bigquery.WriteModeAllowed,
			},
			wantErr: `conflicting source configuration: readOnly is true, but writeMode is "allowed"`,
		},
		{
			name: "readOnly: false + writeMode: blocked",
			cfg: bigquery.Config{
				ReadOnly:  testutils.BoolPtr(false),
				WriteMode: bigquery.WriteModeBlocked,
			},
			wantErr: `conflicting source configuration: readOnly is false, but writeMode is "blocked"`,
		},
		{
			name: "readOnly: false + writeMode: protected",
			cfg: bigquery.Config{
				ReadOnly:  testutils.BoolPtr(false),
				WriteMode: bigquery.WriteModeProtected,
			},
			wantErr: `conflicting source configuration: readOnly is false, but writeMode is "protected"`,
		},
		{
			name: "writeMode: protected + useClientOAuth: true",
			cfg: bigquery.Config{
				WriteMode:      bigquery.WriteModeProtected,
				UseClientOAuth: "true",
			},
			wantErr: `writeMode 'protected' cannot be used with useClientOAuth enabled`,
		},
		{
			name: "invalid writeMode",
			cfg: bigquery.Config{
				WriteMode: "invalid-mode",
			},
			wantErr: `invalid writeMode "invalid-mode": must be one of "allowed", "protected", or "blocked"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.cfg.Name == "" {
				tt.cfg.Name = "test-source"
				tt.cfg.Type = bigquery.SourceType
				tt.cfg.Project = "test-project"
			}
			src, err := tt.cfg.Initialize(ctx, tracer)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Errorf("Initialize() error = %q, want %q", err.Error(), tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			bqSrc, ok := src.(*bigquery.Source)
			if !ok {
				t.Fatalf("expected *bigquery.Source, got %T", src)
			}
			if bqSrc.WriteMode != tt.wantWriteMode {
				t.Errorf("WriteMode = %q, want %q", bqSrc.WriteMode, tt.wantWriteMode)
			}
			if bqSrc.IsReadOnly() != tt.wantReadOnly {
				t.Errorf("IsReadOnly() = %v, want %v", bqSrc.IsReadOnly(), tt.wantReadOnly)
			}
		})
	}
}

func TestBigQueryAllowedDatasets_Sorted(t *testing.T) {
	emptySrc := &bigquery.Source{}
	if got := emptySrc.BigQueryAllowedDatasets(); got != nil {
		t.Fatalf("BigQueryAllowedDatasets() on empty source = %v, want nil", got)
	}

	src := &bigquery.Source{
		AllowedDatasets: map[string]struct{}{
			"my-project.zeta":  {},
			"my-project.alpha": {},
			"my-project.gamma": {},
			"my-project.beta":  {},
			"other-proj.delta": {},
		},
	}

	want := []string{
		"my-project.alpha",
		"my-project.beta",
		"my-project.gamma",
		"my-project.zeta",
		"other-proj.delta",
	}

	for i := 0; i < 20; i++ {
		got := src.BigQueryAllowedDatasets()
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("iteration %d: BigQueryAllowedDatasets() mismatch (-want +got):\n%s", i, diff)
		}
	}
}

func TestInitialize_SharedSessionWarning(t *testing.T) {
	credsFile := filepath.Join(t.TempDir(), "creds.json")
	credsJSON := `{"type":"authorized_user","client_id":"id","client_secret":"secret","refresh_token":"token"}`
	if err := os.WriteFile(credsFile, []byte(credsJSON), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", credsFile)

	tests := []struct {
		name      string
		writeMode string
		wantWarn  bool
	}{
		{name: "protected logs shared session warning", writeMode: bigquery.WriteModeProtected, wantWarn: true},
		{name: "allowed does not log warning", writeMode: bigquery.WriteModeAllowed, wantWarn: false},
		{name: "blocked does not log warning", writeMode: bigquery.WriteModeBlocked, wantWarn: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			logger, err := log.NewStdLogger(&out, &errOut, "warn")
			if err != nil {
				t.Fatalf("unable to create logger: %s", err)
			}
			ctx := util.WithUserAgent(util.WithLogger(context.Background(), logger), "test-agent")

			cfg := bigquery.Config{
				Name:      "test-source",
				Type:      bigquery.SourceType,
				Project:   "test-project",
				WriteMode: tt.writeMode,
			}
			if _, err := cfg.Initialize(ctx, noop.NewTracerProvider().Tracer("")); err != nil {
				t.Fatalf("Initialize() unexpected error: %s", err)
			}

			gotWarn := strings.Contains(out.String()+errOut.String(), "share a single BigQuery session")
			if gotWarn != tt.wantWarn {
				t.Errorf("shared session warning logged = %v, want %v (logs: %q)", gotWarn, tt.wantWarn, out.String()+errOut.String())
			}
		})
	}
}

func TestSource_AppendJobLabels(t *testing.T) {
	explicit := map[string]string{"mcp-toolbox-tool": "bigquery-analyze-contribution"}

	tcs := []struct {
		desc                string
		global              bool
		sqlCommenter        *bool
		wantCommenterLabels bool
	}{
		{desc: "global off, override on", global: false, sqlCommenter: testutils.BoolPtr(true), wantCommenterLabels: true},
		{desc: "global off, override off", global: false, sqlCommenter: testutils.BoolPtr(false), wantCommenterLabels: false},
		{desc: "global off, override unset falls back to global", global: false, sqlCommenter: nil, wantCommenterLabels: false},
		{desc: "global on, override unset falls back to global", global: true, sqlCommenter: nil, wantCommenterLabels: true},
		{desc: "global on, override off wins", global: true, sqlCommenter: testutils.BoolPtr(false), wantCommenterLabels: false},
		{desc: "global on, override on", global: true, sqlCommenter: testutils.BoolPtr(true), wantCommenterLabels: true},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			ctx := util.WithSQLCommenterEnabled(context.Background(), tc.global)
			ctx = util.WithGenAIMetricAttrs(ctx, &util.GenAIMetricAttrs{ToolName: "analyze_contribution"})
			s := &bigquery.Source{Config: bigquery.Config{SQLCommenter: tc.sqlCommenter}}
			got := s.AppendJobLabels(ctx, explicit)
			if got["mcp-toolbox-tool"] != "bigquery-analyze-contribution" {
				t.Errorf("explicit label not preserved: %v", got)
			}
			if hasToolName := got["tool_name"] != ""; hasToolName != tc.wantCommenterLabels {
				t.Errorf("tool_name present = %v, want %v (labels: %v)", hasToolName, tc.wantCommenterLabels, got)
			}
		})
	}
}

func TestNormalizeFieldValue(t *testing.T) {
	structAB := &bigqueryapi.FieldSchema{
		Name: "s",
		Type: bigqueryapi.RecordFieldType,
		Schema: bigqueryapi.Schema{
			{Name: "a", Type: bigqueryapi.IntegerFieldType},
			{Name: "b", Type: bigqueryapi.StringFieldType},
		},
	}
	tests := []struct {
		name  string
		field *bigqueryapi.FieldSchema
		input any
		want  string
	}{
		{
			name:  "plain value is unchanged",
			field: &bigqueryapi.FieldSchema{Name: "n", Type: bigqueryapi.IntegerFieldType},
			input: int64(7),
			want:  `7`,
		},
		{
			name:  "NUMERIC outside a struct still becomes a decimal string",
			field: &bigqueryapi.FieldSchema{Name: "n", Type: bigqueryapi.NumericFieldType},
			input: new(big.Rat).SetFrac64(3, 2),
			want:  `"1.5"`,
		},
		{
			name:  "STRUCT keeps field names in schema order",
			field: structAB,
			input: []bigqueryapi.Value{int64(1), "x"},
			want:  `{"a":1,"b":"x"}`,
		},
		{
			name: "STRUCT reported with type name STRUCT",
			field: &bigqueryapi.FieldSchema{
				Name: "s",
				Type: bigqueryapi.FieldType("STRUCT"),
				Schema: bigqueryapi.Schema{
					{Name: "a", Type: bigqueryapi.FieldType("INT64")},
					{Name: "b", Type: bigqueryapi.FieldType("STRING")},
				},
			},
			input: []bigqueryapi.Value{int64(1), "x"},
			want:  `{"a":1,"b":"x"}`,
		},
		{
			name:  "NULL STRUCT",
			field: structAB,
			input: nil,
			want:  `null`,
		},
		{
			name: "nested STRUCT",
			field: &bigqueryapi.FieldSchema{
				Name: "s",
				Type: bigqueryapi.RecordFieldType,
				Schema: bigqueryapi.Schema{
					{
						Name:   "inner_s",
						Type:   bigqueryapi.RecordFieldType,
						Schema: bigqueryapi.Schema{{Name: "inner_val", Type: bigqueryapi.IntegerFieldType}},
					},
					{Name: "b", Type: bigqueryapi.StringFieldType},
				},
			},
			input: []bigqueryapi.Value{[]bigqueryapi.Value{int64(1)}, "x"},
			want:  `{"inner_s":{"inner_val":1},"b":"x"}`,
		},
		{
			name: "ARRAY of STRUCT",
			field: &bigqueryapi.FieldSchema{
				Name:     "arr",
				Type:     bigqueryapi.RecordFieldType,
				Repeated: true,
				Schema: bigqueryapi.Schema{
					{Name: "id", Type: bigqueryapi.IntegerFieldType},
					{Name: "name", Type: bigqueryapi.StringFieldType},
				},
			},
			input: []bigqueryapi.Value{
				[]bigqueryapi.Value{int64(1), "x"},
				[]bigqueryapi.Value{int64(2), "y"},
			},
			want: `[{"id":1,"name":"x"},{"id":2,"name":"y"}]`,
		},
		{
			name: "STRUCT containing an ARRAY and a NUMERIC",
			field: &bigqueryapi.FieldSchema{
				Name: "s",
				Type: bigqueryapi.RecordFieldType,
				Schema: bigqueryapi.Schema{
					{Name: "tags", Type: bigqueryapi.StringFieldType, Repeated: true},
					{Name: "price", Type: bigqueryapi.NumericFieldType},
				},
			},
			input: []bigqueryapi.Value{[]bigqueryapi.Value{"a", "b"}, new(big.Rat).SetFrac64(19, 2)},
			want:  `{"tags":["a","b"],"price":"9.5"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(bigquery.NormalizeFieldValue(tt.field, tt.input))
			if err != nil {
				t.Fatalf("json.Marshal() error: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("NormalizeFieldValue() = %s, want %s", got, tt.want)
			}
		})
	}
}
