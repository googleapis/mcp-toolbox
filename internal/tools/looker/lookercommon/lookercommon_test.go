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

package lookercommon_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools/looker/lookercommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

func TestExtractLookerFieldProperties(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	// Helper function to create string pointers
	stringPtr := func(s string) *string { return &s }
	stringArrayPtr := func(s []string) *[]string { return &s }
	boolPtr := func(b bool) *bool { return &b }

	tcs := []struct {
		desc   string
		fields []v4.LookmlModelExploreField
		want   []any
	}{
		{
			desc: "field with all properties including description",
			fields: []v4.LookmlModelExploreField{
				{
					Name:             stringPtr("dimension_name"),
					Type:             stringPtr("string"),
					Label:            stringPtr("Dimension Label"),
					LabelShort:       stringPtr("Dim Label"),
					Description:      stringPtr("This is a dimension description"),
					Suggestable:      boolPtr(true),
					SuggestExplore:   stringPtr("explore"),
					SuggestDimension: stringPtr("dimension"),
					Suggestions:      stringArrayPtr([]string{"foo", "bar", "baz"}),
					ValueFormat:      stringPtr("$#,##0.00"),
					ValueFormatName:  stringPtr("usd"),
				},
			},
			want: []any{
				map[string]any{
					"name":              "dimension_name",
					"type":              "string",
					"label":             "Dimension Label",
					"label_short":       "Dim Label",
					"description":       "This is a dimension description",
					"suggestable":       true,
					"suggest_explore":   "explore",
					"suggest_dimension": "dimension",
					"suggestions":       []string{"foo", "bar", "baz"},
					"value_format":      "$#,##0.00",
					"value_format_name": "usd",
				},
			},
		},
		{
			desc: "field with only value_format set",
			fields: []v4.LookmlModelExploreField{
				{
					Name:        stringPtr("measure_name"),
					Type:        stringPtr("number"),
					ValueFormat: stringPtr("0.00%"),
					// ValueFormatName is nil
				},
			},
			want: []any{
				map[string]any{
					"name":         "measure_name",
					"type":         "number",
					"value_format": "0.00%",
					// value_format_name should not be present in the map
				},
			},
		},
		{
			desc: "field with empty value formats",
			fields: []v4.LookmlModelExploreField{
				{
					Name:            stringPtr("measure_name"),
					Type:            stringPtr("number"),
					ValueFormat:     stringPtr(""),
					ValueFormatName: stringPtr(""),
				},
			},
			want: []any{
				map[string]any{
					"name": "measure_name",
					"type": "number",
					// neither value_format nor value_format_name should be present in the map
				},
			},
		},
		{
			desc: "field with only value_format_name set",
			fields: []v4.LookmlModelExploreField{
				{
					Name:            stringPtr("measure_name"),
					Type:            stringPtr("number"),
					ValueFormatName: stringPtr("percent_2"),
					// ValueFormat is nil
				},
			},
			want: []any{
				map[string]any{
					"name":              "measure_name",
					"type":              "number",
					"value_format_name": "percent_2",
					// value_format should not be present in the map
				},
			},
		},
		{
			desc: "field with missing description",
			fields: []v4.LookmlModelExploreField{
				{
					Name:       stringPtr("dimension_name"),
					Type:       stringPtr("string"),
					Label:      stringPtr("Dimension Label"),
					LabelShort: stringPtr("Dim Label"),
					// Description is nil
				},
			},
			want: []any{
				map[string]any{
					"name":        "dimension_name",
					"type":        "string",
					"label":       "Dimension Label",
					"label_short": "Dim Label",
					// description should not be present in the map
				},
			},
		},
		{
			desc: "field with only required fields",
			fields: []v4.LookmlModelExploreField{
				{
					Name: stringPtr("simple_dimension"),
					Type: stringPtr("number"),
				},
			},
			want: []any{
				map[string]any{
					"name": "simple_dimension",
					"type": "number",
				},
			},
		},
		{
			desc:   "empty fields list",
			fields: []v4.LookmlModelExploreField{},
			want:   []any{},
		},
		{
			desc: "multiple fields with mixed properties",
			fields: []v4.LookmlModelExploreField{
				{
					Name:        stringPtr("dim1"),
					Type:        stringPtr("string"),
					Label:       stringPtr("First Dimension"),
					Description: stringPtr("First dimension description"),
				},
				{
					Name:       stringPtr("dim2"),
					Type:       stringPtr("number"),
					LabelShort: stringPtr("Dim2"),
				},
			},
			want: []any{
				map[string]any{
					"name":        "dim1",
					"type":        "string",
					"label":       "First Dimension",
					"description": "First dimension description",
				},
				map[string]any{
					"name":        "dim2",
					"type":        "number",
					"label_short": "Dim2",
				},
			},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := lookercommon.ExtractLookerFieldProperties(ctx, &tc.fields, true)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect result: diff %v", diff)
			}
		})
	}
}

func TestExtractLookerFieldPropertiesWithNilFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	got, err := lookercommon.ExtractLookerFieldProperties(ctx, nil, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []any{}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect result: diff %v", diff)
	}
}

func TestProcessQueryArgsStripsWrappingQuotes(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tcs := []struct {
		desc       string
		filtersIn  map[string]any
		filtersOut map[string]any
	}{
		{
			desc:       "bare string value passed through unchanged",
			filtersIn:  map[string]any{"view.attribution_model": "first_touch"},
			filtersOut: map[string]any{"view.attribution_model": "first_touch"},
		},
		{
			desc:       "double-quoted value has wrapping quotes stripped",
			filtersIn:  map[string]any{"view.attribution_model": `"first_touch"`},
			filtersOut: map[string]any{"view.attribution_model": "first_touch"},
		},
		{
			desc:       "single-quoted value has wrapping quotes stripped",
			filtersIn:  map[string]any{"view.attribution_model": "'first_touch'"},
			filtersOut: map[string]any{"view.attribution_model": "first_touch"},
		},
		{
			desc:       "single-quoted key has wrapping quotes stripped",
			filtersIn:  map[string]any{"'view.field'": "value"},
			filtersOut: map[string]any{"view.field": "value"},
		},
		{
			desc:       "quoted key and quoted value are both stripped",
			filtersIn:  map[string]any{`"view.field"`: `"value"`},
			filtersOut: map[string]any{"view.field": "value"},
		},
		{
			desc:       "non-string values are not touched",
			filtersIn:  map[string]any{"view.threshold": 42, "view.enabled": true},
			filtersOut: map[string]any{"view.threshold": 42, "view.enabled": true},
		},
		{
			desc:       "non-comparable values are passed through without panic",
			filtersIn:  map[string]any{"view.ids": []any{"a", "b"}, "view.meta": map[string]any{"k": "v"}},
			filtersOut: map[string]any{"view.ids": []any{"a", "b"}, "view.meta": map[string]any{"k": "v"}},
		},
		{
			desc:       "single-character string is not mangled by the length check",
			filtersIn:  map[string]any{"view.code": "x"},
			filtersOut: map[string]any{"view.code": "x"},
		},
		{
			desc:       "mismatched wrapping characters are left alone",
			filtersIn:  map[string]any{"view.f": `"value'`},
			filtersOut: map[string]any{"view.f": `"value'`},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			params := parameters.ParamValues{
				{Name: "model", Value: "marketing"},
				{Name: "explore", Value: "cohort_marketing_performance"},
				{Name: "fields", Value: []any{"view.channel"}},
				{Name: "filters", Value: tc.filtersIn},
				{Name: "pivots", Value: []any{}},
				{Name: "sorts", Value: []any{}},
				{Name: "limit", Value: 10},
				{Name: "tz", Value: "Etc/UTC"},
			}
			wq, err := lookercommon.ProcessQueryArgs(ctx, params)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if wq.Filters == nil {
				t.Fatalf("expected non-nil Filters")
			}
			if diff := cmp.Diff(tc.filtersOut, *wq.Filters); diff != "" {
				t.Fatalf("incorrect filters: diff %v", diff)
			}
		})
	}
}

func TestEscapeFiltersForUnquotedParameters(t *testing.T) {
	unquoted := map[string]bool{
		"v.attribution_model_selector": true,
		"v.cohort_anchor_selector":     true,
		"v.period_type_selector":       true,
	}

	tcs := []struct {
		desc string
		in   map[string]any
		out  map[string]any
	}{
		{
			desc: "underscore in unquoted-parameter value is escaped",
			in:   map[string]any{"v.attribution_model_selector": "first_touch"},
			out:  map[string]any{"v.attribution_model_selector": "first^_touch"},
		},
		{
			desc: "multiple metacharacters escaped in one value",
			in:   map[string]any{"v.attribution_model_selector": "a_b%c,d"},
			out:  map[string]any{"v.attribution_model_selector": "a^_b^%c^,d"},
		},
		{
			desc: "already-escaped value passes through unchanged (idempotence)",
			in:   map[string]any{"v.cohort_anchor_selector": "signup^_date"},
			out:  map[string]any{"v.cohort_anchor_selector": "signup^_date"},
		},
		{
			desc: "mixed pre-escaped and unescaped metacharacters",
			in:   map[string]any{"v.attribution_model_selector": "first^_touch_v2"},
			out:  map[string]any{"v.attribution_model_selector": "first^_touch^_v2"},
		},
		{
			desc: "all four escape sequences pass through unchanged",
			in:   map[string]any{"v.attribution_model_selector": "a^_b^%c^,d^^e"},
			out:  map[string]any{"v.attribution_model_selector": "a^_b^%c^,d^^e"},
		},
		{
			desc: "lone caret followed by non-metachar is doubled",
			in:   map[string]any{"v.cohort_anchor_selector": "a^b"},
			out:  map[string]any{"v.cohort_anchor_selector": "a^^b"},
		},
		{
			desc: "trailing lone caret is doubled",
			in:   map[string]any{"v.cohort_anchor_selector": "tail^"},
			out:  map[string]any{"v.cohort_anchor_selector": "tail^^"},
		},
		{
			desc: "value with no metacharacters is unchanged",
			in:   map[string]any{"v.period_type_selector": "monthly"},
			out:  map[string]any{"v.period_type_selector": "monthly"},
		},
		{
			desc: "filter keyed to a non-parameter field is left alone",
			in:   map[string]any{"v.signup_date": "after 2026-01-01"},
			out:  map[string]any{"v.signup_date": "after 2026-01-01"},
		},
		{
			desc: "non-string values are not touched",
			in:   map[string]any{"v.attribution_model_selector": 42},
			out:  map[string]any{"v.attribution_model_selector": 42},
		},
		{
			desc: "mixed filters: unquoted is escaped, others pass through",
			in: map[string]any{
				"v.attribution_model_selector": "first_touch",
				"v.signup_date":                "after 2026-01-01",
				"v.user_count":                 ">= 100",
			},
			out: map[string]any{
				"v.attribution_model_selector": "first^_touch",
				"v.signup_date":                "after 2026-01-01",
				"v.user_count":                 ">= 100",
			},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			filters := map[string]any{}
			for k, v := range tc.in {
				filters[k] = v
			}
			wq := &v4.WriteQuery{Model: "m", View: "v", Filters: &filters}
			lookercommon.EscapeFiltersForUnquotedParameters(wq, unquoted)
			if diff := cmp.Diff(tc.out, *wq.Filters); diff != "" {
				t.Fatalf("incorrect filters: diff %v", diff)
			}
		})
	}
}

func TestEscapeFiltersForUnquotedParameters_NoopGuards(t *testing.T) {
	// Empty unquoted set: should not touch filters.
	filters := map[string]any{"v.x": "a_b"}
	wq := &v4.WriteQuery{Model: "m", View: "v", Filters: &filters}
	lookercommon.EscapeFiltersForUnquotedParameters(wq, map[string]bool{})
	if got := (*wq.Filters)["v.x"]; got != "a_b" {
		t.Fatalf("expected empty unquoted set to be a no-op, got %v", got)
	}

	// nil Filters pointer: must not panic.
	lookercommon.EscapeFiltersForUnquotedParameters(&v4.WriteQuery{}, map[string]bool{"v.x": true})

	// nil WriteQuery: must not panic.
	lookercommon.EscapeFiltersForUnquotedParameters(nil, map[string]bool{"v.x": true})
}

func TestRequestRunInlineQuery2(t *testing.T) {
	fields := make([]string, 1)
	fields[0] = "foo.bar"
	wq := v4.WriteQuery{
		Model:  "model",
		View:   "explore",
		Fields: &fields,
	}
	req2 := lookercommon.RequestRunInlineQuery2{
		Query: wq,
		RenderOpts: lookercommon.RenderOptions{
			Format: "json",
		},
		QueryApiClientCtx: lookercommon.QueryApiClientContext{
			Name: "MCP Toolbox",
		},
	}
	json, err := json.Marshal(req2)
	if err != nil {
		t.Fatalf("Could not marshall req2 as json")
	}
	got := string(json)
	want := `{"query":{"model":"model","view":"explore","fields":["foo.bar"]},"render_options":{"format":"json"},"query_api_client_context":{"name":"MCP Toolbox"}}`
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect result: diff %v", diff)
	}
}

func TestProcessQueryArgsWithFilterExpression(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tcs := []struct {
		desc             string
		filterExpression any
		wantVal          *string
		wantErr          bool
	}{
		{
			desc:             "filter expression is nil",
			filterExpression: nil,
			wantVal:          nil,
			wantErr:          false,
		},
		{
			desc:             "filter expression is empty string",
			filterExpression: "   ",
			wantVal:          nil,
			wantErr:          false,
		},
		{
			desc:             "filter expression is valid string",
			filterExpression: "matches_filter(${order.order_month}, `24 months`)",
			wantVal:          func() *string { s := "matches_filter(${order.order_month}, `24 months`)"; return &s }(),
			wantErr:          false,
		},
		{
			desc:             "filter expression is not a string",
			filterExpression: 123,
			wantVal:          nil,
			wantErr:          true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			params := parameters.ParamValues{
				{Name: "model", Value: "marketing"},
				{Name: "explore", Value: "cohort_marketing_performance"},
				{Name: "fields", Value: []any{"view.channel"}},
				{Name: "filters", Value: map[string]any{}},
				{Name: "pivots", Value: []any{}},
				{Name: "sorts", Value: []any{}},
				{Name: "limit", Value: 10},
				{Name: "tz", Value: "Etc/UTC"},
			}
			if tc.filterExpression != nil {
				params = append(params, parameters.ParamValue{Name: "filter_expression", Value: tc.filterExpression})
			}
			wq, err := lookercommon.ProcessQueryArgs(ctx, params)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if wq.FilterExpression == nil && tc.wantVal != nil {
				t.Fatalf("expected FilterExpression %v, got nil", *tc.wantVal)
			}
			if wq.FilterExpression != nil && tc.wantVal == nil {
				t.Fatalf("expected FilterExpression nil, got %v", *wq.FilterExpression)
			}
			if wq.FilterExpression != nil && tc.wantVal != nil {
				if *wq.FilterExpression != *tc.wantVal {
					t.Fatalf("expected FilterExpression %v, got %v", *tc.wantVal, *wq.FilterExpression)
				}
			}
		})
	}
}

func TestProcessQueryArgsWithDynamicFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tcs := []struct {
		desc          string
		dynamicFields any
		wantVal       *string
		wantErr       bool
	}{
		{
			desc:          "dynamic fields is nil",
			dynamicFields: nil,
			wantVal:       nil,
			wantErr:       false,
		},
		{
			desc: "dynamic fields is valid array of maps",
			dynamicFields: []any{
				map[string]any{
					"category":          "table_calculation",
					"expression":        "${order_items.total_sale_price} * 0.8",
					"label":             "test",
					"table_calculation": "test",
					"_type_hint":        "number",
				},
			},
			wantVal: func() *string {
				s := `[{"_type_hint":"number","category":"table_calculation","expression":"${order_items.total_sale_price} * 0.8","label":"test","table_calculation":"test"}]`
				return &s
			}(),
			wantErr: false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			params := parameters.ParamValues{
				{Name: "model", Value: "marketing"},
				{Name: "explore", Value: "cohort_marketing_performance"},
				{Name: "fields", Value: []any{"view.channel"}},
				{Name: "filters", Value: map[string]any{}},
				{Name: "pivots", Value: []any{}},
				{Name: "sorts", Value: []any{}},
				{Name: "limit", Value: 10},
				{Name: "tz", Value: "Etc/UTC"},
			}
			if tc.dynamicFields != nil {
				params = append(params, parameters.ParamValue{Name: "dynamic_fields", Value: tc.dynamicFields})
			}
			wq, err := lookercommon.ProcessQueryArgs(ctx, params)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if wq.DynamicFields == nil && tc.wantVal != nil {
				t.Fatalf("expected DynamicFields %v, got nil", *tc.wantVal)
			}
			if wq.DynamicFields != nil && tc.wantVal == nil {
				t.Fatalf("expected DynamicFields nil, got %v", *wq.DynamicFields)
			}
			if wq.DynamicFields != nil && tc.wantVal != nil {
				var gotObj, wantObj any
				if err := json.Unmarshal([]byte(*wq.DynamicFields), &gotObj); err != nil {
					t.Fatalf("failed to unmarshal got dynamic fields: %v", err)
				}
				if err := json.Unmarshal([]byte(*tc.wantVal), &wantObj); err != nil {
					t.Fatalf("failed to unmarshal want dynamic fields: %v", err)
				}
				if diff := cmp.Diff(wantObj, gotObj); diff != "" {
					t.Fatalf("incorrect DynamicFields: diff %v", diff)
				}
			}
		})
	}
}

func TestExtractLookerErrorMessage(t *testing.T) {
	tcs := []struct {
		desc    string
		inErr   error
		wantMsg string
	}{
		{
			desc:    "extracts message from 400 Bad Request JSON error",
			inErr:   lookerTestError(`response error. status=400 Bad Request. error={"message":"Missing values were not filled because too many fill rows would be generated. Try filtering to reduce the size of the result.","documentation_url":"https://docs.cloud.google.com/looker/docs/r/err/4.0/400/post/queries/run/:result_format"}`),
			wantMsg: "Missing values were not filled because too many fill rows would be generated. Try filtering to reduce the size of the result.",
		},
		{
			desc:    "extracts message from nested errors array",
			inErr:   lookerTestError(`response error. status=422 Unprocessable Entity. error={"errors":[{"message":"Invalid filter expression for users.created_date"}]}`),
			wantMsg: "Invalid filter expression for users.created_date",
		},
		{
			desc:    "preserves 404 Sinatra::NotFound error unchanged",
			inErr:   lookerTestError(`response error. status=404 Not Found. error={"message":"Sinatra::NotFound"}`),
			wantMsg: `response error. status=404 Not Found. error={"message":"Sinatra::NotFound"}`,
		},
		{
			desc:    "preserves plain non-JSON error unchanged",
			inErr:   lookerTestError("connection refused"),
			wantMsg: "connection refused",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := lookercommon.ExtractLookerErrorMessage(tc.inErr)
			if got == nil {
				t.Fatalf("expected non-nil error")
			}
			if got.Error() != tc.wantMsg {
				t.Errorf("ExtractLookerErrorMessage() = %q, want %q", got.Error(), tc.wantMsg)
			}
		})
	}
}

type lookerTestError string

func (e lookerTestError) Error() string { return string(e) }

func TestStripDrillLinks(t *testing.T) {
	detailResp := map[string]any{
		"sql":             "SELECT * FROM orders",
		"applied_filters": map[string]any{"orders.status": "complete"},
		"from_cache":      true,
		"data": []any{
			map[string]any{
				"orders.status": map[string]any{
					"value":            "complete",
					"filterable_value": "complete",
					"links":            []any{map[string]any{"label": "Drill", "url": "/explore/x"}},
				},
				"orders.count": map[string]any{
					"2025": map[string]any{
						"value":            42,
						"rendered":         "42",
						"filterable_value": "42",
						"links":            []any{map[string]any{"label": "Show All 42", "url": "/explore/y"}},
					},
				},
			},
		},
		"pivots": []any{
			map[string]any{
				"key": "2025",
				"metadata": map[string]any{
					"orders.created_year": map[string]any{
						"value":            "2025",
						"filterable_value": "2025",
						"links":            []any{map[string]any{"label": "Drill Year", "url": "/explore/p"}},
					},
				},
			},
		},
		"totals_data": map[string]any{
			"orders.count": map[string]any{
				"value":            42,
				"filterable_value": "42",
				"links":            []any{map[string]any{"label": "Total Drill", "url": "/explore/z"}},
			},
		},
		"fields": map[string]any{
			"measures": []any{
				map[string]any{
					"name":                        "orders.count",
					"label":                       "Order Count",
					"drill_fields":                []any{"orders.id", "orders.created_date"},
					"sql":                         "${TABLE}.id",
					"can":                         map[string]any{"filter": true},
					"user_attribute_filter_types": []any{"number"},
					"available_custom_timeframes": []any{"day"},
					"suggest_dimension":           "orders.count",
				},
			},
		},
	}

	lookercommon.StripDrillLinks(detailResp)

	for _, topKey := range []string{"sql", "applied_filters", "from_cache"} {
		if _, exists := detailResp[topKey]; exists {
			t.Errorf("expected top-level %q to be stripped from detailResp", topKey)
		}
	}

	row := detailResp["data"].([]any)[0].(map[string]any)
	statusCell := row["orders.status"].(map[string]any)
	for _, k := range []string{"links", "filterable_value"} {
		if _, exists := statusCell[k]; exists {
			t.Errorf("expected %q to be stripped from flat cell, got %v", k, statusCell)
		}
	}
	if statusCell["value"] != "complete" {
		t.Errorf("expected value to be preserved, got %v", statusCell["value"])
	}

	pivotCell := row["orders.count"].(map[string]any)["2025"].(map[string]any)
	for _, k := range []string{"links", "filterable_value"} {
		if _, exists := pivotCell[k]; exists {
			t.Errorf("expected %q to be stripped from pivoted cell, got %v", k, pivotCell)
		}
	}
	if pivotCell["value"] != 42 {
		t.Errorf("expected pivoted cell value 42 to be preserved, got %v", pivotCell["value"])
	}

	pivotMeta := detailResp["pivots"].([]any)[0].(map[string]any)["metadata"].(map[string]any)["orders.created_year"].(map[string]any)
	for _, k := range []string{"links", "filterable_value"} {
		if _, exists := pivotMeta[k]; exists {
			t.Errorf("expected %q to be stripped from pivot metadata cell, got %v", k, pivotMeta)
		}
	}

	totalsCell := detailResp["totals_data"].(map[string]any)["orders.count"].(map[string]any)
	for _, k := range []string{"links", "filterable_value"} {
		if _, exists := totalsCell[k]; exists {
			t.Errorf("expected %q to be stripped from totals_data cell, got %v", k, totalsCell)
		}
	}

	measureField := detailResp["fields"].(map[string]any)["measures"].([]any)[0].(map[string]any)
	for _, strippedKey := range []string{"drill_fields", "sql", "can", "user_attribute_filter_types", "available_custom_timeframes", "suggest_dimension"} {
		if _, exists := measureField[strippedKey]; exists {
			t.Errorf("expected %q to be stripped from field metadata, got %v", strippedKey, measureField)
		}
	}
	if measureField["name"] != "orders.count" || measureField["label"] != "Order Count" {
		t.Errorf("expected essential field metadata to be preserved, got %v", measureField)
	}
}

func TestDataAppExtensionValidationHelpers(t *testing.T) {
	t.Run("GenerateDataAppExtensionName", func(t *testing.T) {
		got := lookercommon.GenerateDataAppExtensionName("Revenue & Margin Explorer (Q4)!")
		if !strings.HasPrefix(got, "data-app-revenue-margin-explorer-q4-") {
			t.Errorf("unexpected generated name prefix: %q", got)
		}
		if err := lookercommon.ValidateDataAppExtensionName(got); err != nil {
			t.Errorf("generated name %q failed validation: %v", got, err)
		}

		fallback := lookercommon.GenerateDataAppExtensionName("   !!!   ")
		if !strings.HasPrefix(fallback, "data-app-untitled-") {
			t.Errorf("expected untitled fallback prefix, got %q", fallback)
		}

		longLabel := strings.Repeat("a", 200)
		longName := lookercommon.GenerateDataAppExtensionName(longLabel)
		if err := lookercommon.ValidateDataAppExtensionName(longName); err != nil {
			t.Errorf("generated long-label name %q failed validation: %v", longName, err)
		}
	})

	t.Run("ValidateDataAppExtensionName", func(t *testing.T) {
		if err := lookercommon.ValidateDataAppExtensionName("valid_App-Name_01"); err != nil {
			t.Errorf("unexpected error for valid name: %v", err)
		}
		for _, bad := range []string{"", "has space", "bad/slash", strings.Repeat("x", 256)} {
			if err := lookercommon.ValidateDataAppExtensionName(bad); err == nil {
				t.Errorf("expected error for invalid name %q, got nil", bad)
			}
		}
	})

	t.Run("NormalizeDataAppExtensionID", func(t *testing.T) {
		id, err := lookercommon.NormalizeDataAppExtensionID("db::550e8400-e29b-41d4-a716-446655440000")
		if err != nil || id != "550e8400-e29b-41d4-a716-446655440000" {
			t.Fatalf("expected stripped UUID, got %q (err=%v)", id, err)
		}
		id, err = lookercommon.NormalizeDataAppExtensionID("550e8400-e29b-41d4-a716-446655440000")
		if err != nil || id != "550e8400-e29b-41d4-a716-446655440000" {
			t.Fatalf("expected raw UUID, got %q (err=%v)", id, err)
		}
		for _, bad := range []string{"", "db::", "../inline_extension/123", "id?dashboard_id=1", "id/bundle.js"} {
			if _, err := lookercommon.NormalizeDataAppExtensionID(bad); err == nil {
				t.Errorf("expected path/format error for %q, got nil", bad)
			}
		}
	})

	t.Run("ValidateDataAppExtensionCodeAndLabel", func(t *testing.T) {
		if err := lookercommon.ValidateDataAppExtensionLabel("My Data App"); err != nil {
			t.Errorf("unexpected label error: %v", err)
		}
		if err := lookercommon.ValidateDataAppExtensionLabel("   "); err == nil {
			t.Errorf("expected empty label error")
		}
		if err := lookercommon.ValidateDataAppExtensionLabel(strings.Repeat("é", 256)); err == nil {
			t.Errorf("expected >255 rune label error")
		}
		if err := lookercommon.ValidateDataAppExtensionCode("export default () => null;"); err != nil {
			t.Errorf("unexpected code error: %v", err)
		}
		if err := lookercommon.ValidateDataAppExtensionCode("   "); err == nil {
			t.Errorf("expected empty code error")
		}
		if err := lookercommon.ValidateDataAppExtensionCode(strings.Repeat("a", lookercommon.MaxDataAppExtensionCodeBytes+1)); err == nil {
			t.Errorf("expected >5MB code error")
		}
	})
}

func TestCreateAndUpdateDataAppExtensionTransport(t *testing.T) {
	var lastMethod, lastPath, lastRawQuery string
	var lastBody map[string]any

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/4.0/login" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-token",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})
			return
		}
		lastMethod = r.Method
		lastPath = r.URL.Path
		lastRawQuery = r.URL.RawQuery
		lastBody = nil
		_ = json.NewDecoder(r.Body).Decode(&lastBody)

		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           "abc-123",
			"name":         "data-app-sales-abc",
			"label":        "Sales App",
			"user_id":      7,
			"code_size":    42,
			"mount_points": map[string]any{"dashboard_tile": true},
			"entitlements": map[string]any{
				"core_api_methods":  []string{"run_inline_query", "dashboard", "dashboard_element"},
				"external_api_urls": []string{},
			},
		})
	}))
	defer ts.Close()

	settings := rtl.ApiSettings{
		BaseUrl:      ts.URL,
		ApiVersion:   "4.0",
		ClientId:     "id",
		ClientSecret: "secret",
	}
	sdk := v4.NewLookerSDK(rtl.NewAuthSession(settings))

	name := "data-app-sales-abc"
	label := "Sales App"
	code := "console.log('hi');"
	created, err := lookercommon.CreateDataAppExtension(sdk, lookercommon.WriteDataAppExtension{
		Name:  &name,
		Label: &label,
		Code:  &code,
	}, &settings)
	if err != nil {
		t.Fatalf("CreateDataAppExtension failed: %v", err)
	}
	if lastMethod != http.MethodPost || lastPath != "/api/4.0/data_app_extension" {
		t.Fatalf("unexpected request %s %s", lastMethod, lastPath)
	}
	if created.ExtensionId != "db::abc-123" {
		t.Errorf("expected ExtensionId 'db::abc-123', got %q", created.ExtensionId)
	}
	sentCode, _ := lastBody["code"].(string)
	if !strings.Contains(sentCode, "window.__lookerDataAppMeta") || !strings.Contains(sentCode, "publishedAt") || !strings.HasSuffix(sentCode, "console.log('hi');") {
		t.Errorf("expected __lookerDataAppMeta header prepended to code, got %q", sentCode)
	}

	updatedLabel := "Sales App v2"
	updated, err := lookercommon.UpdateDataAppExtension(sdk, "db::abc-123", "99", lookercommon.WriteDataAppExtension{
		Label: &updatedLabel,
	}, &settings)
	if err != nil {
		t.Fatalf("UpdateDataAppExtension failed: %v", err)
	}
	if lastMethod != http.MethodPatch || lastPath != "/api/4.0/data_app_extension/abc-123" || lastRawQuery != "dashboard_id=99" {
		t.Fatalf("unexpected PATCH request: %s %s?%s", lastMethod, lastPath, lastRawQuery)
	}
	if _, hasName := lastBody["name"]; hasName {
		t.Errorf("expected omitted 'name' in PATCH body, got %v", lastBody)
	}
	if updated.ExtensionId != "db::abc-123" {
		t.Errorf("expected ExtensionId 'db::abc-123', got %q", updated.ExtensionId)
	}
}

func TestEnsureDataAppMeta(t *testing.T) {
	raw := "export default class MyApp {};"
	stamped := lookercommon.EnsureDataAppMeta(raw)
	if !strings.HasPrefix(stamped, "window.__lookerDataAppMeta = Object.assign(") {
		t.Fatalf("expected __lookerDataAppMeta prefix, got %q", stamped)
	}
	if !strings.HasSuffix(stamped, raw) {
		t.Fatalf("expected original code preserved at end, got %q", stamped)
	}
	if again := lookercommon.EnsureDataAppMeta(stamped); again != stamped {
		t.Fatalf("expected EnsureDataAppMeta to be idempotent, got %q", again)
	}
}

// TestWriteQueryFromSavedQueryPreservesOptions is the regression for saved
// query options being dropped when a Look or a dashboard tile is re-run. The
// fields below are what make the result match Looker's own output: without
// them a saved query loses its custom measures and dimensions, its table
// calculations (dynamic_fields) and its custom filter expression.
func TestWriteQueryFromSavedQueryPreservesOptions(t *testing.T) {
	str := func(s string) *string { return &s }
	strs := func(s ...string) *[]string { return &s }
	b := func(v bool) *bool { return &v }

	filters := map[string]any{"orders.status": "complete"}
	visConfig := map[string]any{"type": "looker_column"}
	filterConfig := map[string]any{"orders.status": []any{"ui-state"}}

	q := v4.Query{
		Model:            "thelook",
		View:             "orders",
		Fields:           strs("orders.count", "calc_1"),
		Pivots:           strs("orders.status"),
		FillFields:       strs("orders.created_date"),
		Filters:          &filters,
		FilterExpression: str(`${orders.count} > 10 OR ${users.age} < 30`),
		Sorts:            strs("orders.count desc"),
		Limit:            str("500"),
		ColumnLimit:      str("50"),
		Total:            b(true),
		RowTotal:         str("right"),
		Subtotals:        strs("orders.status"),
		VisConfig:        &visConfig,
		DynamicFields:    str(`[{"table_calculation":"calc_1","expression":"${orders.count}*2"}]`),
		QueryTimezone:    str("America/Los_Angeles"),

		// Not part of a runnable query; see the helper's doc comment.
		FilterConfig:      &filterConfig,
		ClientId:          str("abcdefghijklmnopqrstuv"),
		VisibleUiSections: str("data,visualization"),

		// Read-only metadata on the saved query.
		Id:                   str("42"),
		Slug:                 str("abc123"),
		ShareUrl:             str("https://looker.example.com/x/abc123"),
		HasTableCalculations: b(true),
	}

	want := v4.WriteQuery{
		Model:            "thelook",
		View:             "orders",
		Fields:           strs("orders.count", "calc_1"),
		Pivots:           strs("orders.status"),
		FillFields:       strs("orders.created_date"),
		Filters:          &filters,
		FilterExpression: str(`${orders.count} > 10 OR ${users.age} < 30`),
		Sorts:            strs("orders.count desc"),
		Limit:            str("500"),
		ColumnLimit:      str("50"),
		Total:            b(true),
		RowTotal:         str("right"),
		Subtotals:        strs("orders.status"),
		VisConfig:        &visConfig,
		DynamicFields:    str(`[{"table_calculation":"calc_1","expression":"${orders.count}*2"}]`),
		QueryTimezone:    str("America/Los_Angeles"),
	}

	got := lookercommon.WriteQueryFromSavedQuery(q)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("WriteQueryFromSavedQuery mismatch (-want +got):\n%s", diff)
	}
}

// TestWriteQueryFromSavedQueryOmitsNonRunnableFields states the three
// omissions separately, so a later change that starts copying them fails here
// with the reason rather than inside an unrelated diff.
func TestWriteQueryFromSavedQueryOmitsNonRunnableFields(t *testing.T) {
	str := func(s string) *string { return &s }
	filterConfig := map[string]any{"orders.status": []any{"ui-state"}}

	got := lookercommon.WriteQueryFromSavedQuery(v4.Query{
		Model:             "thelook",
		View:              "orders",
		FilterConfig:      &filterConfig,
		ClientId:          str("abcdefghijklmnopqrstuv"),
		VisibleUiSections: str("data,visualization"),
	})

	if got.FilterConfig != nil {
		t.Errorf("FilterConfig = %v, want nil: the API requires it to be null on a new query", *got.FilterConfig)
	}
	if got.ClientId != nil {
		t.Errorf("ClientId = %q, want nil: it must be unique per query", *got.ClientId)
	}
	if got.VisibleUiSections != nil {
		t.Errorf("VisibleUiSections = %q, want nil: it does not affect the rows returned", *got.VisibleUiSections)
	}
}

// TestWriteQueryFromSavedQueryEmpty checks that an unset saved query maps to an
// unset WriteQuery rather than to zero values the API would treat as filters.
func TestWriteQueryFromSavedQueryEmpty(t *testing.T) {
	got := lookercommon.WriteQueryFromSavedQuery(v4.Query{Model: "m", View: "v"})
	want := v4.WriteQuery{Model: "m", View: "v"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("WriteQueryFromSavedQuery mismatch (-want +got):\n%s", diff)
	}
}

func TestExceedsMCPPayloadLimit(t *testing.T) {
	small := map[string]any{"status": "success"}
	if size, exceeded := lookercommon.ExceedsMCPPayloadLimit(small, 1024); exceeded || size == 0 {
		t.Errorf("expected small payload not to exceed 1024 bytes, got size=%d exceeded=%v", size, exceeded)
	}
	if _, exceeded := lookercommon.ExceedsMCPPayloadLimit(small, 5); !exceeded {
		t.Errorf("expected small payload to exceed 5 bytes")
	}
	if _, exceeded := lookercommon.ExceedsMCPPayloadLimit(small, 0); exceeded {
		t.Errorf("expected maxBytes=0 to default to MaxMCPPayloadBytes (small payload should not exceed)")
	}
	if _, exceeded := lookercommon.ExceedsMCPPayloadLimit(func() {}, 1024); !exceeded {
		t.Errorf("expected unmarshalable payload to fail closed (exceeded=true)")
	}
}

func TestNormalizeFilterKeys(t *testing.T) {
	tcs := []struct {
		desc    string
		filters map[string]any
		fields  []string
		hints   []string
		want    map[string]any
	}{
		{
			desc:    "rewrites underscored key matching field in fields",
			filters: map[string]any{"order_items_created_date": "12 months"},
			fields:  []string{"order_items.created_date", "order_items.count"},
			want:    map[string]any{"order_items.created_date": "12 months"},
		},
		{
			desc:    "rewrites underscored key matching multi-word view prefix from explore or fields",
			filters: map[string]any{"order_items_created_month": "2024"},
			fields:  []string{"order_items.count"},
			hints:   []string{"order_items"},
			want:    map[string]any{"order_items.created_month": "2024"},
		},
		{
			desc:    "rewrites single-underscore key when view is not in fields",
			filters: map[string]any{"users_state": "California"},
			fields:  []string{"order_items.count"},
			hints:   []string{"order_items"},
			want:    map[string]any{"users.state": "California"},
		},
		{
			desc:    "strips surrounding square brackets and quotes from keys",
			filters: map[string]any{"[order_items.status]": "'Complete'"},
			fields:  []string{"order_items.count"},
			want:    map[string]any{"order_items.status": "Complete"},
		},
		{
			desc:    "leaves dotted keys untouched",
			filters: map[string]any{"inventory_items.created_date": "7 days"},
			fields:  []string{"inventory_items.count"},
			want:    map[string]any{"inventory_items.created_date": "7 days"},
		},
		{
			desc:    "preserves exact dotless custom/dynamic field names present in fields",
			filters: map[string]any{"my_tier": "High"},
			fields:  []string{"my_tier", "orders.count"},
			hints:   []string{"orders"},
			want:    map[string]any{"my_tier": "High"},
		},
		{
			desc:    "preserves values with internal quotes",
			filters: map[string]any{"orders.status": `"Complete", "Pending"`},
			fields:  []string{"orders.count"},
			want:    map[string]any{"orders.status": `"Complete", "Pending"`},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := lookercommon.NormalizeFilterKeys(tc.filters, tc.fields, tc.hints...)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("NormalizeFilterKeys() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestEnsurePivotsInFieldsAndValidateDetailResponse(t *testing.T) {
	fields, err := lookercommon.EnsurePivotsInFields([]string{"orders.created_year", "orders.count"}, []string{"orders.status"})
	if err != nil {
		t.Fatalf("unexpected error from EnsurePivotsInFields: %v", err)
	}
	wantFields := []string{"orders.created_year", "orders.count", "orders.status"}
	if diff := cmp.Diff(wantFields, fields); diff != "" {
		t.Errorf("EnsurePivotsInFields() mismatch (-want +got):\n%s", diff)
	}

	if _, err := lookercommon.EnsurePivotsInFields([]string{"orders.count"}, []string{"invalid_pivot_without_dot"}); err == nil {
		t.Errorf("expected error for pivot field without dot")
	}

	// Dotless custom/dynamic field already present in fields is preserved as a valid pivot
	customFields, err := lookercommon.EnsurePivotsInFields([]string{"my_tier", "orders.count"}, []string{"my_tier"})
	if err != nil {
		t.Fatalf("unexpected error for dotless pivot already in fields: %v", err)
	}
	if diff := cmp.Diff([]string{"my_tier", "orders.count"}, customFields); diff != "" {
		t.Errorf("EnsurePivotsInFields() custom field mismatch (-want +got):\n%s", diff)
	}

	// Valid pivot present in fields.pivots
	validDetail := map[string]any{
		"fields": map[string]any{
			"pivots": []any{
				map[string]any{"name": "orders.status"},
			},
		},
	}
	if err := lookercommon.ValidatePivotsInDetailResponse([]string{"orders.status"}, validDetail); err != nil {
		t.Errorf("expected valid pivot to pass, got %v", err)
	}

	// Invalid pivot dropped by Looker (fields.pivots is empty)
	droppedDetail := map[string]any{
		"fields": map[string]any{
			"pivots": []any{},
		},
	}
	if err := lookercommon.ValidatePivotsInDetailResponse([]string{"order_items.status"}, droppedDetail); err == nil {
		t.Errorf("expected error when Looker drops invalid pivot and returns empty fields.pivots")
	}

	// Non-fatal warning lacking "fatal" with non-empty data should NOT fail validation.
	warnWithData := map[string]any{
		"data":   []any{map[string]any{"orders.status": map[string]any{"value": "ok"}}},
		"errors": []any{map[string]any{"message": "Row limit reached"}},
		"fields": map[string]any{
			"pivots": []any{map[string]any{"name": "orders.status"}},
		},
	}
	if err := lookercommon.ValidatePivotsInDetailResponse([]string{"orders.status"}, warnWithData); err != nil {
		t.Errorf("expected non-fatal warning with non-empty data to pass, got %v", err)
	}

	// Explicit fatal:true with non-empty data MUST fail validation.
	fatalWithData := map[string]any{
		"data":   []any{map[string]any{"orders.status": map[string]any{"value": "ok"}}},
		"errors": []any{map[string]any{"message": "Fatal pivot error", "fatal": true}},
		"fields": map[string]any{
			"pivots": []any{map[string]any{"name": "orders.status"}},
		},
	}
	if err := lookercommon.ValidatePivotsInDetailResponse([]string{"orders.status"}, fatalWithData); err == nil {
		t.Errorf("expected explicit fatal:true error to fail even when data is non-empty")
	}
}

func TestProcessQueryArgsEmptyAndInvalidTimezone(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wq, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "tz", Value: "  "},
	})
	if err != nil {
		t.Fatalf("unexpected error for empty tz: %v", err)
	}
	if wq.QueryTimezone == nil || strings.TrimSpace(*wq.QueryTimezone) == "" {
		t.Errorf("expected fallback runtime timezone for empty tz, got %v", wq.QueryTimezone)
	}

	_, err = lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "tz", Value: 123},
	})
	if err == nil || !strings.Contains(err.Error(), "'tz' must be a string") {
		t.Errorf("expected error for non-string tz, got %v", err)
	}
}

func TestWriteQueryFromSavedQueryDeepClonesFields(t *testing.T) {
	fields := []string{"orders.status", "orders.count"}
	pivots := []string{"orders.created_year"}
	fillFields := []string{"orders.created_year"}
	filters := map[string]any{"orders.status": "complete"}
	sorts := []string{"orders.count desc 0"}
	limit := "100"
	colLimit := "50"
	total := true
	rowTotal := "right"
	subtotals := []string{"orders.status"}
	visConfig := map[string]any{"type": "looker_column"}
	clientID := "cid123"
	filterConfig := map[string]any{"orders.status": []any{}}

	q := v4.Query{
		Model:        "thelook",
		View:         "orders",
		Fields:       &fields,
		Pivots:       &pivots,
		FillFields:   &fillFields,
		Filters:      &filters,
		FilterConfig: &filterConfig,
		ClientId:     &clientID,
		Sorts:        &sorts,
		Limit:        &limit,
		ColumnLimit:  &colLimit,
		Total:        &total,
		RowTotal:     &rowTotal,
		Subtotals:    &subtotals,
		VisConfig:    &visConfig,
	}

	wq := lookercommon.WriteQueryFromSavedQuery(q)
	if wq.Total == nil || !*wq.Total {
		t.Errorf("expected Total=true to be preserved, got %v", wq.Total)
	}
	if wq.RowTotal == nil || *wq.RowTotal != "right" {
		t.Errorf("expected RowTotal=right to be preserved, got %v", wq.RowTotal)
	}
	if wq.ColumnLimit == nil || *wq.ColumnLimit != "50" {
		t.Errorf("expected ColumnLimit=50 to be preserved, got %v", wq.ColumnLimit)
	}
	if wq.Subtotals == nil || len(*wq.Subtotals) != 1 || (*wq.Subtotals)[0] != "orders.status" {
		t.Errorf("expected Subtotals to be preserved, got %v", wq.Subtotals)
	}
	if wq.FillFields == nil || len(*wq.FillFields) != 1 || (*wq.FillFields)[0] != "orders.created_year" {
		t.Errorf("expected FillFields to be preserved, got %v", wq.FillFields)
	}
	if wq.FilterConfig != nil || wq.ClientId != nil {
		t.Errorf("expected FilterConfig and ClientId to be nil on WriteQuery")
	}

	// Mutating cloned maps/slices on wq must not mutate q.
	(*wq.Filters)["orders.status"] = "cancelled"
	(*wq.VisConfig)["type"] = "looker_bar"
	(*wq.Fields)[0] = "orders.id"
	(*wq.Pivots)[0] = "orders.mutated_pivot"
	(*wq.Sorts)[0] = "orders.mutated_sort"
	(*wq.FillFields)[0] = "orders.mutated"
	(*wq.Subtotals)[0] = "orders.mutated"
	if (*q.Filters)["orders.status"] != "complete" {
		t.Errorf("expected q.Filters not to be mutated")
	}
	if (*q.VisConfig)["type"] != "looker_column" {
		t.Errorf("expected q.VisConfig not to be mutated")
	}
	if (*q.Fields)[0] != "orders.status" {
		t.Errorf("expected q.Fields not to be mutated")
	}
	if (*q.Pivots)[0] != "orders.created_year" {
		t.Errorf("expected q.Pivots not to be mutated")
	}
	if (*q.Sorts)[0] != "orders.count desc 0" {
		t.Errorf("expected q.Sorts not to be mutated")
	}
	if (*q.FillFields)[0] != "orders.created_year" {
		t.Errorf("expected q.FillFields not to be mutated")
	}
	if (*q.Subtotals)[0] != "orders.status" {
		t.Errorf("expected q.Subtotals not to be mutated")
	}
}

func TestProcessLookerAPIError(t *testing.T) {
	if got := lookercommon.ProcessLookerAPIError(nil); got != nil {
		t.Errorf("expected nil for ProcessLookerAPIError(nil), got %v", got)
	}

	unauthErr := lookercommon.ProcessLookerAPIError(lookerTestError(`response error. status=401 Unauthorized. error={"message":"Invalid credentials"}`))
	if cs, ok := unauthErr.(*util.ClientServerError); !ok || cs.Code != http.StatusUnauthorized || !strings.Contains(cs.Error(), "Invalid credentials") {
		t.Errorf("expected 401 ClientServerError with clean message, got %T (%v)", unauthErr, unauthErr)
	}

	forbiddenErr := lookercommon.ProcessLookerAPIError(lookerTestError(`response error. status=403 Forbidden. error={"message":"Permission denied"}`))
	if cs, ok := forbiddenErr.(*util.ClientServerError); !ok || cs.Code != http.StatusForbidden || !strings.Contains(cs.Error(), "Permission denied") {
		t.Errorf("expected 403 ClientServerError with clean message, got %T (%v)", forbiddenErr, forbiddenErr)
	}

	rateLimitErr := lookercommon.ProcessLookerAPIError(lookerTestError(`response error. status=429 Too Many Requests. error={"message":"Rate limit exceeded"}`))
	if cs, ok := rateLimitErr.(*util.ClientServerError); !ok || cs.Code != http.StatusTooManyRequests || !strings.Contains(cs.Error(), "Rate limit exceeded") {
		t.Errorf("expected 429 ClientServerError with clean message, got %T (%v)", rateLimitErr, rateLimitErr)
	}

	badReqErr := lookercommon.ProcessLookerAPIError(lookerTestError(`context={foo} response error. status=400 Bad Request. error={"message":"Validation Failed","errors":[{"message":"Unknown field orders.bad"}]}`))
	if badReqErr == nil || !strings.Contains(badReqErr.Error(), "Validation Failed: Unknown field orders.bad") {
		t.Errorf("expected combined Looker error message, got %v", badReqErr)
	}
}

func TestNormalizeFilterKeysPreservesMultiQuotedValuesAndCanonicalPrecedence(t *testing.T) {
	for i := 0; i < 20; i++ {
		got := lookercommon.NormalizeFilterKeys(
			map[string]any{
				"orders.status":   "complete",
				"orders_status":   "cancelled",
				"orders.category": "'complete', 'pending'",
			},
			[]string{"orders.status", "orders.category"},
		)
		if got["orders.status"] != "complete" {
			t.Fatalf("iteration %d: expected canonical key orders.status=complete to win over orders_status, got %v", i, got["orders.status"])
		}
		if got["orders.category"] != "'complete', 'pending'" {
			t.Fatalf("iteration %d: expected multi-quoted filter expression to be preserved, got %q", i, got["orders.category"])
		}
	}
}

func TestProcessQueryArgsValidatesLimitFiltersAndDynamicFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Whitespace-only model rejected
	if _, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "   "},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
	}); err == nil {
		t.Errorf("expected error for whitespace-only model")
	}

	// limit = -1 allowed, limit = -2 rejected
	wq, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "limit", Value: -1},
	})
	if err != nil || wq.Limit == nil || *wq.Limit != "-1" {
		t.Errorf("expected limit=-1 to succeed, got wq.Limit=%v err=%v", wq.Limit, err)
	}
	if _, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "limit", Value: -2},
	}); err == nil {
		t.Errorf("expected error for limit=-2")
	}
	if _, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "limit", Value: 0},
	}); err == nil {
		t.Errorf("expected error for limit=0")
	}

	// Non-map filters rejected
	if _, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "filters", Value: "invalid"},
	}); err == nil {
		t.Errorf("expected error for non-map filters")
	}

	// Non-slice dynamic_fields rejected
	if _, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "dynamic_fields", Value: "invalid"},
	}); err == nil {
		t.Errorf("expected error for non-slice dynamic_fields")
	}
}

func TestWriteQueryFromSavedQueryDeepClonesNestedVisConfig(t *testing.T) {
	hidden := []any{"orders.count"}
	visConfig := map[string]any{"type": "looker_column", "hidden_fields": hidden}
	q := v4.Query{
		Model:     "thelook",
		View:      "orders",
		VisConfig: &visConfig,
	}
	wq := lookercommon.WriteQueryFromSavedQuery(q)
	wqHidden := (*wq.VisConfig)["hidden_fields"].([]any)
	wqHidden[0] = "mutated"
	if (*q.VisConfig)["hidden_fields"].([]any)[0] != "orders.count" {
		t.Errorf("expected nested slice in q.VisConfig not to be mutated")
	}
}

func TestRunSavedQueryDoesNotRetryPostOnGetFailure(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	postCalled := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			postCalled = true
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Sinatra::NotFound"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Unknown field orders.invalid"}`))
	}))
	defer ts.Close()

	settings := &rtl.ApiSettings{BaseUrl: ts.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *ts.Client()
	sdk := v4.NewLookerSDK(session)

	_, runErr := lookercommon.RunSavedQuery(ctx, sdk, "42", "json_detail", nil, settings)
	if runErr == nil || !strings.Contains(runErr.Error(), "Unknown field orders.invalid") {
		t.Errorf("expected original GET 400 error to be preserved, got %v", runErr)
	}
	if postCalled {
		t.Errorf("expected RunSavedQuery not to issue a POST retry on GET failure")
	}
}

func TestEscapeUnquotedParameterFiltersPreservesDotlessCustomFields(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var requestedExploreFields []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/4.0/lookml_models/thelook/explores/orders" {
			requestedExploreFields = append(requestedExploreFields, r.URL.Query().Get("fields"))
			_, _ = w.Write([]byte(`{"fields":{"dimensions":[{"name":"orders.status"}],"parameters":[]}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	settings := &rtl.ApiSettings{BaseUrl: ts.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *ts.Client()
	sdk := v4.NewLookerSDK(session)

	// Case 1: Mixed dotless custom field (in wq.Fields) + dotless LookML filter key
	// preserves my_tier verbatim while normalizing orders_status -> orders.status.
	fields := []string{"my_tier", "orders.count"}
	filters := map[string]any{
		"my_tier":       "high",
		"orders_status": "complete",
	}
	wq := &v4.WriteQuery{
		Model:   "thelook",
		View:    "orders",
		Fields:  &fields,
		Filters: &filters,
	}
	if err := lookercommon.EscapeUnquotedParameterFilters(ctx, sdk, wq, settings); err != nil {
		t.Fatalf("EscapeUnquotedParameterFilters failed: %v", err)
	}
	if (*wq.Filters)["my_tier"] != "high" {
		t.Errorf("expected dotless custom field my_tier to be preserved verbatim, got %v", *wq.Filters)
	}
	if (*wq.Filters)["orders.status"] != "complete" {
		t.Errorf("expected orders_status to normalize to orders.status, got %v", *wq.Filters)
	}

	// Case 2: Only dotless custom field present in wq.Fields does not trigger full explore field lookup.
	onlyCustomFilters := map[string]any{"my_tier": "high"}
	wq2 := &v4.WriteQuery{
		Model:   "thelook",
		View:    "orders",
		Fields:  &fields,
		Filters: &onlyCustomFilters,
	}
	if err := lookercommon.EscapeUnquotedParameterFilters(ctx, sdk, wq2, settings); err != nil {
		t.Fatalf("EscapeUnquotedParameterFilters (case 2) failed: %v", err)
	}
	if len(requestedExploreFields) != 2 || requestedExploreFields[1] != lookercommon.ParametersFields {
		t.Errorf("expected case 2 to request only ParametersFields, got %v", requestedExploreFields)
	}
	if (*wq2.Filters)["my_tier"] != "high" {
		t.Errorf("expected my_tier to remain intact in case 2, got %v", *wq2.Filters)
	}
}

func TestProcessQueryArgsAndExploreFilterNormalization(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Filter-only custom dimension + dotless joined-view key on explore "order":
	// ProcessQueryArgs must preserve both verbatim so EscapeUnquotedParameterFilters
	// can resolve order_items_status -> order_items.status via explore metadata
	// without corrupting filter_only_tier.
	wq, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "order"},
		{Name: "fields", Value: []any{"order.count"}},
		{Name: "dynamic_fields", Value: []any{
			map[string]any{"dimension": "filter_only_tier", "label": "Tier", "expression": "1"},
		}},
		{Name: "filters", Value: map[string]any{
			"filter_only_tier":   "high",
			"order_items_status": "complete",
		}},
	})
	if err != nil {
		t.Fatalf("ProcessQueryArgs failed: %v", err)
	}
	if (*wq.Filters)["filter_only_tier"] != "high" {
		t.Errorf("expected ProcessQueryArgs to preserve filter_only_tier, got %v", *wq.Filters)
	}
	if (*wq.Filters)["order_items_status"] != "complete" {
		t.Errorf("expected ProcessQueryArgs not to prematurely mangle order_items_status into order.items_status, got %v", *wq.Filters)
	}

	exploreShouldFail := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if exploreShouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"fields":{"dimensions":[{"name":"order_items.status"}],"parameters":[]}}`))
	}))
	defer ts.Close()

	settings := &rtl.ApiSettings{BaseUrl: ts.URL}
	session := rtl.NewAuthSession(*settings)
	session.Client = *ts.Client()
	sdk := v4.NewLookerSDK(session)

	if err := lookercommon.EscapeUnquotedParameterFilters(ctx, sdk, wq, settings); err != nil {
		t.Fatalf("EscapeUnquotedParameterFilters failed: %v", err)
	}
	if (*wq.Filters)["filter_only_tier"] != "high" {
		t.Errorf("expected filter_only_tier to remain verbatim after explore normalization, got %v", *wq.Filters)
	}
	if (*wq.Filters)["order_items.status"] != "complete" {
		t.Errorf("expected order_items_status to resolve to order_items.status via explore metadata, got %v", *wq.Filters)
	}

	// When LookmlModelExplore fails, heuristic fallback still rewrites simple keys
	// while keeping dynamic fields intact.
	exploreShouldFail = true
	wqFallback, err := lookercommon.ProcessQueryArgs(ctx, parameters.ParamValues{
		{Name: "model", Value: "thelook"},
		{Name: "explore", Value: "orders"},
		{Name: "fields", Value: []any{"orders.count"}},
		{Name: "dynamic_fields", Value: []any{
			map[string]any{"dimension": "filter_only_tier", "label": "Tier", "expression": "1"},
		}},
		{Name: "filters", Value: map[string]any{
			"filter_only_tier": "high",
			"orders_status":    "complete",
		}},
	})
	if err != nil {
		t.Fatalf("ProcessQueryArgs fallback setup failed: %v", err)
	}
	// EscapeUnquotedParameterFilters still returns the explore lookup error so
	// callers can log it, while applying the heuristic fallback to wqFallback.Filters.
	if err := lookercommon.EscapeUnquotedParameterFilters(ctx, sdk, wqFallback, settings); err == nil {
		t.Fatalf("expected EscapeUnquotedParameterFilters to return explore lookup error")
	}
	if (*wqFallback.Filters)["filter_only_tier"] != "high" || (*wqFallback.Filters)["orders.status"] != "complete" {
		t.Errorf("expected fallback normalization to preserve filter_only_tier and normalize orders_status, got %v", *wqFallback.Filters)
	}
}
