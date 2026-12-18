// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package lookercommon

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
	"github.com/thlib/go-timezone-local/tzlocal"
)

const (
	DimensionsFields = "fields(dimensions(name,type,label,label_short,description,synonyms,tags,hidden,suggestable,suggestions,suggest_dimension,suggest_explore,value_format,value_format_name))"
	FiltersFields    = "fields(filters(name,type,label,label_short,description,synonyms,tags,hidden,suggestable,suggestions,suggest_dimension,suggest_explore,value_format,value_format_name))"
	MeasuresFields   = "fields(measures(name,type,label,label_short,description,synonyms,tags,hidden,suggestable,suggestions,suggest_dimension,suggest_explore,value_format,value_format_name))"
	ParametersFields = "fields(parameters(name,type,label,label_short,description,synonyms,tags,hidden,suggestable,suggestions,suggest_dimension,suggest_explore,value_format,value_format_name))"
)

// ExtractLookerFieldProperties extracts common properties from Looker field objects.
func ExtractLookerFieldProperties(ctx context.Context, fields *[]v4.LookmlModelExploreField, showHiddenFields bool) ([]any, error) {
	data := make([]any, 0)

	// Handle nil fields pointer
	if fields == nil {
		return data, nil
	}

	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		// This should ideally not happen if the context is properly set up.
		// Log and return an empty map or handle as appropriate for your error strategy.
		return data, fmt.Errorf("error getting logger from context in ExtractLookerFieldProperties: %v", err)
	}

	for _, v := range *fields {
		logger.DebugContext(ctx, "Got response element of %v\n", v)
		if v.Name != nil && strings.HasSuffix(*v.Name, "_raw") {
			continue
		}
		if !showHiddenFields && v.Hidden != nil && *v.Hidden {
			continue
		}
		vMap := make(map[string]any)
		if v.Name != nil {
			vMap["name"] = *v.Name
		}
		if v.Type != nil {
			vMap["type"] = *v.Type
		}
		if v.Label != nil {
			vMap["label"] = *v.Label
		}
		if v.LabelShort != nil {
			vMap["label_short"] = *v.LabelShort
		}
		if v.Description != nil {
			vMap["description"] = *v.Description
		}
		if v.Tags != nil && len(*v.Tags) > 0 {
			vMap["tags"] = *v.Tags
		}
		if v.Synonyms != nil && len(*v.Synonyms) > 0 {
			vMap["synonyms"] = *v.Synonyms
		}
		if v.ValueFormat != nil && *v.ValueFormat != "" {
			vMap["value_format"] = *v.ValueFormat
		}
		if v.ValueFormatName != nil && *v.ValueFormatName != "" {
			vMap["value_format_name"] = *v.ValueFormatName
		}
		if v.Suggestable != nil {
			vMap["suggestable"] = *v.Suggestable
		}
		if v.Suggestable != nil && *v.Suggestable {
			if v.Suggestions != nil && len(*v.Suggestions) > 0 {
				vMap["suggestions"] = *v.Suggestions
			}
			if v.SuggestExplore != nil && v.SuggestDimension != nil {
				vMap["suggest_explore"] = *v.SuggestExplore
				vMap["suggest_dimension"] = *v.SuggestDimension
			}
		}
		logger.DebugContext(ctx, "Converted to %v\n", vMap)
		data = append(data, vMap)
	}

	return data, nil
}

// CheckLookerExploreFields checks if the Fields object in LookmlModelExplore is nil before accessing its sub-fields.
func CheckLookerExploreFields(resp *v4.LookmlModelExplore) error {
	if resp == nil || resp.Fields == nil {
		return fmt.Errorf("looker API response or its fields object is nil")
	}
	return nil
}

func GetFieldParameters() parameters.Parameters {
	modelParameter := parameters.NewStringParameter("model", "The model containing the explore.")
	exploreParameter := parameters.NewStringParameter("explore", "The explore containing the fields.")
	return parameters.Parameters{modelParameter, exploreParameter}
}

func GetQueryParameters() parameters.Parameters {
	modelParameter := parameters.NewStringParameter("model", "The model containing the explore.")
	exploreParameter := parameters.NewStringParameter("explore", "The explore to be queried.")
	fieldsParameter := parameters.NewArrayParameter("fields",
		"The fields to be retrieved.",
		parameters.NewStringParameter("field", "A field to be returned in the query"),
	)
	return append(parameters.Parameters{modelParameter, exploreParameter, fieldsParameter}, getQueryParameters()...)
}

func GetDashboardElementQueryParameters() parameters.Parameters {
	modelParameter := parameters.NewStringParameter(
		"model",
		"The model containing the explore (required if type is 'vis' or 'data').",
		parameters.WithStringRequired(false),
	)
	exploreParameter := parameters.NewStringParameter(
		"explore",
		"The explore to be queried (required if type is 'vis' or 'data').",
		parameters.WithStringRequired(false),
	)
	fieldsParameter := parameters.NewArrayParameter(
		"fields",
		"The fields to be retrieved (required if type is 'vis' or 'data').",
		parameters.NewStringParameter("field", "A field to be returned in the query"),
		parameters.WithArrayRequired(false),
	)
	return append(parameters.Parameters{modelParameter, exploreParameter, fieldsParameter}, getQueryParameters()...)
}

func getQueryParameters() parameters.Parameters {
	filtersParameter := parameters.NewMapParameter(
		"filters",
		"The filters for the query. Keys are fully-qualified field names "+
			"(e.g. \"view.field\") and values are filter expressions or "+
			"parameter values. Pass values bare — do not wrap them in extra "+
			"quote characters. For LookML `parameter` fields, use the raw "+
			"allowed_value (e.g. `first_touch`), not `\"first_touch\"`."+
			" To retrieve valid filter values for a suggestible field, "+
			"use the 'get_field_value_suggestions' tool.",
		"",
		parameters.WithMapDefault(map[string]any{}),
	)
	pivotsParameter := parameters.NewArrayParameter(
		"pivots",
		"The query pivots (must be included in fields as well).",
		parameters.NewStringParameter("pivot_field", "A field to be used as a pivot in the query"),
		parameters.WithArrayDefault([]any{}),
	)
	sortsParameter := parameters.NewArrayParameter(
		"sorts",
		"The sorts like \"field.id desc 0\".",
		parameters.NewStringParameter("sort_field", "A field to be used as a sort in the query"),
		parameters.WithArrayDefault([]any{}),
	)
	limitParameter := parameters.NewIntParameter("limit", "The row limit.", parameters.WithIntDefault(500))
	tzParameter := parameters.NewStringParameter("tz", "The query timezone.", parameters.WithStringRequired(false))
	filterExpressionParameter := parameters.NewStringParameter("filter_expression", "An optional filter expression string.", parameters.WithStringRequired(false))
	dynamicFieldsParameter := parameters.NewArrayParameter(
		"dynamic_fields",
		"An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
		parameters.NewMapParameter("dynamic_field", "A dynamic field definition", ""),
		parameters.WithArrayDefault([]any{}),
	)

	return parameters.Parameters{
		filtersParameter,
		pivotsParameter,
		sortsParameter,
		limitParameter,
		tzParameter,
		filterExpressionParameter,
		dynamicFieldsParameter,
	}
}

func GetDashboardElementParameters() parameters.Parameters {
	return parameters.Parameters{
		parameters.NewStringParameter("type", "The type of dashboard element: 'vis' (visualization), 'data' (data table), 'text' (text/markdown tile), or 'extension' (extension/data app tile). Note that 'extension' is automatically inferred when extension_id is provided.", parameters.WithStringRequired(false), parameters.WithStringAllowedValues([]any{"vis", "data", "text", "extension"})),
		parameters.NewStringParameter("extension_id", "The ID of the extension (e.g. 'db::<id>' from create_data_app_extension or 'app::<id>' from LookML extensions) for 'extension' tiles. For extension tiles, query fields (model, explore, fields) should be omitted as the extension manages its own queries via the Looker SDK.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("body_text", "The text, Markdown, HTML, or Slate JSON body content for 'text' tiles.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("title_text", "The title text for 'text' tiles.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("subtitle_text", "The subtitle text displayed below the title.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("rich_content_json", "A JSON string containing properties for rich text (Slate) elements (e.g. '{\"format\":\"slate\"}').", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("note_text", "The note text attached to the tile.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("note_display", "Where the note appears on the tile: 'above', 'below', or 'hover'.", parameters.WithStringRequired(false)),
		parameters.NewStringParameter("note_state", "The display state of the note: 'expanded' or 'collapsed'.", parameters.WithStringRequired(false)),
		parameters.NewBooleanParameter("title_hidden", "Whether to hide the tile title.", parameters.WithBooleanRequired(false)),
		parameters.NewStringParameter("refresh_interval", "The auto-refresh interval for the tile.", parameters.WithStringRequired(false)),
	}
}

func ProcessFieldArgs(ctx context.Context, params parameters.ParamValues) (*string, *string, error) {
	mapParams := params.AsMap()
	model, ok := mapParams["model"].(string)
	if !ok {
		return nil, nil, fmt.Errorf("'model' must be a string, got %T", mapParams["model"])
	}
	explore, ok := mapParams["explore"].(string)
	if !ok {
		return nil, nil, fmt.Errorf("'explore' must be a string, got %T", mapParams["explore"])
	}
	return &model, &explore, nil
}

// escapeUnquotedParameterValue escapes Looker filter-expression metacharacters
// so the value reaches a type: unquoted parameter without being interpreted as
// a wildcard pattern. Looker treats `_` as a single-character wildcard and `%`
// as a multi-character wildcard, and rejects either inside unquoted-parameter
// values; `,` is the filter-expression value separator; `^` is the escape
// character itself. Already-escaped sequences (`^_`, `^%`, `^,`, `^^`) pass
// through unchanged, which keeps the function idempotent for callers that pass
// pre-escaped forms (e.g. round-tripping `default_filter_value` from the
// explore metadata). Lone metacharacters get a `^` prefix; lone `^` is doubled
// to `^^`. Walking rune-by-rune (not whole-string scanning) means a value with
// both an already-escaped sequence and an unescaped metacharacter gets each
// half handled correctly — e.g. `first^_touch_v2` becomes `first^_touch^_v2`.
func escapeUnquotedParameterValue(value string) string {
	var sb strings.Builder
	sb.Grow(len(value))
	runes := []rune(value)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '^' {
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '_' || next == '%' || next == ',' || next == '^' {
					sb.WriteRune('^')
					sb.WriteRune(next)
					i++
					continue
				}
			}
			sb.WriteString("^^")
			continue
		}
		if r == '_' || r == '%' || r == ',' {
			sb.WriteRune('^')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// EscapeFiltersForUnquotedParameters mutates wq.Filters so every string value
// keyed to a fully-qualified parameter name listed in unquotedNames is escaped
// per Looker filter-expression syntax. Non-string values and filters targeting
// other fields are left untouched.
func EscapeFiltersForUnquotedParameters(wq *v4.WriteQuery, unquotedNames map[string]bool) {
	if wq == nil || wq.Filters == nil || len(unquotedNames) == 0 {
		return
	}
	for k, v := range *wq.Filters {
		if !unquotedNames[k] {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		(*wq.Filters)[k] = escapeUnquotedParameterValue(s)
	}
}

// ExtractDynamicFieldNames extracts trimmed custom dimension, custom measure,
// and table calculation names from a serialized Looker dynamic_fields JSON
// array, skipping malformed or non-object entries.
func ExtractDynamicFieldNames(dynamicFieldsJSON *string) []string {
	if dynamicFieldsJSON == nil || strings.TrimSpace(*dynamicFieldsJSON) == "" {
		return nil
	}
	var parsed []any
	if err := json.Unmarshal([]byte(*dynamicFieldsJSON), &parsed); err != nil {
		return nil
	}
	names := make([]string, 0, len(parsed))
	for _, raw := range parsed {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"table_calculation", "dimension", "measure"} {
			if name, ok := entry[key].(string); ok && strings.TrimSpace(name) != "" {
				names = append(names, strings.TrimSpace(name))
			}
		}
	}
	return names
}

// resolveUnquotedParameterNames fetches the parameter metadata for the explore
// targeted by wq and returns the set of fully-qualified parameter names whose
// LookML type is `unquoted`. When wq.Filters contains keys without a dot (`.`)
// that include an underscore (`_`) and do not match an already-known query or
// dynamic field name, it also requests dimension/measure/filter names as a
// temporary workaround to resolve underscored keys until the upstream issue
// causing dot replacement in filter names (e.g., in Vertex OpenAPI tool
// calling) is fixed.
func resolveUnquotedParameterNames(ctx context.Context, sdk *v4.LookerSDK, wq *v4.WriteQuery, opts *rtl.ApiSettings) (map[string]bool, error) {
	if wq == nil || wq.Filters == nil || len(*wq.Filters) == 0 || wq.Model == "" || wq.View == "" {
		return map[string]bool{}, nil
	}
	queryFields := make(map[string]bool)
	var knownFields []string
	if wq.Fields != nil {
		for _, f := range *wq.Fields {
			if trimmed := strings.TrimSpace(f); trimmed != "" {
				queryFields[trimmed] = true
				knownFields = append(knownFields, trimmed)
			}
		}
	}
	for _, dynName := range ExtractDynamicFieldNames(wq.DynamicFields) {
		queryFields[dynName] = true
		knownFields = append(knownFields, dynName)
	}
	hasDotlessKey := false
	for k := range *wq.Filters {
		if !strings.Contains(k, ".") && strings.Contains(k, "_") && !queryFields[k] {
			hasDotlessKey = true
			break
		}
	}
	fields := ParametersFields
	if hasDotlessKey {
		fields = "fields(dimensions(name),measures(name),filters(name),parameters(name,type))"
	}
	req := v4.RequestLookmlModelExplore{
		LookmlModelName: wq.Model,
		ExploreName:     wq.View,
		Fields:          &fields,
	}
	resp, err := sdk.LookmlModelExplore(req, opts)
	if err != nil {
		// When explore metadata lookup fails (for example, caller lacks explore
		// read permission), still apply heuristic dotless-key normalization so
		// Vertex OpenAPI dot-replacement workarounds continue to function.
		if hasDotlessKey {
			hints := []string{wq.View}
			if wq.Pivots != nil {
				hints = append(hints, *wq.Pivots...)
			}
			if wq.Sorts != nil {
				hints = append(hints, *wq.Sorts...)
			}
			*wq.Filters = NormalizeFilterKeys(*wq.Filters, knownFields, hints...)
		}
		return nil, err
	}
	out := map[string]bool{}
	if resp.Fields == nil {
		return out, nil
	}
	if hasDotlessKey {
		exploreFieldNames := append([]string(nil), knownFields...)
		for _, slicePtr := range []*[]v4.LookmlModelExploreField{
			resp.Fields.Dimensions,
			resp.Fields.Measures,
			resp.Fields.Filters,
			resp.Fields.Parameters,
		} {
			if slicePtr == nil {
				continue
			}
			for _, f := range *slicePtr {
				if f.Name != nil && *f.Name != "" {
					exploreFieldNames = append(exploreFieldNames, *f.Name)
				}
			}
		}
		normalized := NormalizeFilterKeys(*wq.Filters, exploreFieldNames, wq.View)
		*wq.Filters = normalized
	}
	if resp.Fields.Parameters == nil {
		return out, nil
	}
	for _, p := range *resp.Fields.Parameters {
		if p.Name != nil && p.Type != nil && *p.Type == "unquoted" {
			out[*p.Name] = true
		}
	}
	return out, nil
}

// EscapeUnquotedParameterFilters looks up the explore's parameter metadata and
// escapes filter-expression metacharacters in any filter value that targets a
// type: unquoted parameter. Looker's filter parser interprets `_` and `%` as
// wildcards and rejects them for unquoted parameters, so an unescaped value
// like `first_touch` is parsed as `first<single-char-wildcard>touch` and 400s
// with "The filter \"first_touch\" is not allowed." This is a no-op when no
// filters target unquoted parameters. Metadata-lookup failures are returned to
// the caller, which should log and proceed: callers without explore-read
// permission still need their non-parameter queries to succeed.
func EscapeUnquotedParameterFilters(ctx context.Context, sdk *v4.LookerSDK, wq *v4.WriteQuery, opts *rtl.ApiSettings) error {
	unquoted, err := resolveUnquotedParameterNames(ctx, sdk, wq, opts)
	if err != nil {
		return err
	}
	EscapeFiltersForUnquotedParameters(wq, unquoted)
	return nil
}

// stripWrappingQuotesAndBrackets iteratively removes matching outer single or
// double quotes (and, for filter keys where stripBrackets is true, matching
// outer square brackets). Stripping quotes prevents extra quotes from breaking
// LookML `type: unquoted` parameters substituted bare via `{% parameter %}`;
// brackets are only stripped on keys so bracketed filter expressions stay
// intact in values.
func stripWrappingQuotesAndBrackets(s string, stripBrackets bool) string {
	for len(s) >= 2 {
		if (s[0] == '\'' || s[0] == '"') && s[0] == s[len(s)-1] {
			inner := s[1 : len(s)-1]
			if !strings.ContainsRune(inner, rune(s[0])) {
				s = inner
				continue
			}
		}
		if stripBrackets && s[0] == '[' && s[len(s)-1] == ']' {
			inner := s[1 : len(s)-1]
			if !strings.ContainsAny(inner, "[]") {
				s = inner
				continue
			}
		}
		break
	}
	return s
}

// NormalizeFilterKeys strips wrapping quotes/brackets from filter keys and
// string values, and temporarily works around upstream MCP client tool-calling
// layers (such as Vertex OpenAPI) that replace dots with underscores in map
// keys by rewriting dotless underscored filter keys (e.g.,
// "order_items_created_date" -> "order_items.created_date" or
// "users_state" -> "users.state") until that dot-replacement issue is fixed.
func NormalizeFilterKeys(filters map[string]any, fields []string, hints ...string) map[string]any {
	return normalizeFilterKeys(filters, fields, hints, true)
}

func normalizeFilterKeys(filters map[string]any, fields []string, hints []string, allowHeuristic bool) map[string]any {
	if filters == nil {
		return nil
	}

	var knownFields []string
	exactDotlessFields := make(map[string]bool)
	viewPrefixSet := make(map[string]bool)
	addCandidate := func(raw string, isField bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		token := strings.Fields(raw)[0]
		token = stripWrappingQuotesAndBrackets(token, true)
		if dotIdx := strings.IndexByte(token, '.'); dotIdx > 0 {
			knownFields = append(knownFields, token)
			viewPrefixSet[token[:dotIdx]] = true
		} else if token != "" {
			if isField {
				exactDotlessFields[token] = true
			} else {
				viewPrefixSet[token] = true
			}
		}
	}
	for _, f := range fields {
		addCandidate(f, true)
	}
	for _, h := range hints {
		addCandidate(h, false)
	}

	viewPrefixes := make([]string, 0, len(viewPrefixSet))
	for vp := range viewPrefixSet {
		viewPrefixes = append(viewPrefixes, vp)
	}
	sort.Slice(viewPrefixes, func(i, j int) bool {
		if len(viewPrefixes[i]) != len(viewPrefixes[j]) {
			return len(viewPrefixes[i]) > len(viewPrefixes[j])
		}
		return viewPrefixes[i] < viewPrefixes[j]
	})

	processed := make(map[string]any, len(filters))
	canonicalAssigned := make(map[string]bool, len(filters))
	for _, k := range slices.Sorted(maps.Keys(filters)) {
		v := filters[k]
		newKey := stripWrappingQuotesAndBrackets(k, true)
		if !exactDotlessFields[newKey] && !strings.Contains(newKey, ".") && strings.Contains(newKey, "_") {
			matched := false
			for _, vf := range knownFields {
				if strings.ReplaceAll(vf, ".", "_") == newKey {
					newKey = vf
					matched = true
					break
				}
			}
			if allowHeuristic {
				if !matched {
					for _, vp := range viewPrefixes {
						prefix := vp + "_"
						if strings.HasPrefix(newKey, prefix) && len(newKey) > len(prefix) {
							newKey = vp + "." + newKey[len(prefix):]
							matched = true
							break
						}
					}
				}
				if !matched && strings.Count(newKey, "_") == 1 {
					newKey = strings.Replace(newKey, "_", ".", 1)
				}
			}
		}

		newVal := v
		if s, ok := v.(string); ok {
			newVal = stripWrappingQuotesAndBrackets(s, false)
		}
		isCanonical := newKey == k && strings.Contains(k, ".")
		if canonicalAssigned[newKey] && !isCanonical {
			continue
		}
		processed[newKey] = newVal
		if isCanonical {
			canonicalAssigned[newKey] = true
		}
	}
	return processed
}

// EnsurePivotsInFields validates that every pivot field not already present in
// fields is formatted as "view.field" and ensures each pivot field is included
// in fields (preserving dotless custom/dynamic field pivots already listed in
// fields).
func EnsurePivotsInFields(fields, pivots []string) ([]string, error) {
	if len(pivots) == 0 {
		return fields, nil
	}
	fieldSet := make(map[string]bool, len(fields))
	for _, f := range fields {
		fieldSet[f] = true
	}
	out := append([]string(nil), fields...)
	for _, p := range pivots {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if fieldSet[trimmed] {
			continue
		}
		if !strings.Contains(trimmed, ".") {
			return nil, fmt.Errorf("invalid pivot field %q: pivot fields must be in 'view.field' format and included in fields", trimmed)
		}
		out = append(out, trimmed)
		fieldSet[trimmed] = true
	}
	return out, nil
}

// ExtractFatalDetailErrorMessage returns the first fatal error message from a
// Looker json_detail response's "errors" array, or an empty string if none is
// present. When dataRows is non-empty, only entries explicitly marked
// `"fatal": true` are treated as fatal so non-fatal warnings without a `fatal`
// flag do not discard valid result rows.
func ExtractFatalDetailErrorMessage(detailResp map[string]any) string {
	rawErrs, ok := detailResp["errors"].([]any)
	if !ok {
		return ""
	}
	dataRows, _ := detailResp["data"].([]any)
	hasRows := len(dataRows) > 0
	for _, e := range rawErrs {
		errMap, ok := e.(map[string]any)
		if !ok {
			continue
		}
		fatal, hasFatal := errMap["fatal"].(bool)
		if hasFatal && !fatal {
			continue
		}
		if hasRows && !fatal {
			continue
		}
		msg, _ := errMap["message"].(string)
		if strings.TrimSpace(msg) == "" {
			msg, _ = errMap["message_details"].(string)
		}
		if msg = strings.TrimSpace(msg); msg != "" {
			return msg
		}
	}
	return ""
}

// ValidatePivotsInDetailResponse checks a Looker json_detail response when
// pivots were requested. If Looker silently dropped any requested pivot field
// (omitting it from fields.pivots) or returned a fatal query error in
// json_detail, an actionable error is returned so the caller/agent can correct
// the pivot field.
func ValidatePivotsInDetailResponse(requestedPivots []string, detailResp map[string]any) error {
	if len(requestedPivots) == 0 || detailResp == nil {
		return nil
	}
	if msg := ExtractFatalDetailErrorMessage(detailResp); msg != "" {
		return fmt.Errorf("error running pivoted query: %s", msg)
	}
	fieldsMap, ok := detailResp["fields"].(map[string]any)
	if !ok {
		return nil
	}
	rawFieldPivots, hasFieldPivots := fieldsMap["pivots"]
	if !hasFieldPivots {
		return nil
	}
	pivotSlice, _ := rawFieldPivots.([]any)
	activePivotFields := make(map[string]bool, len(pivotSlice))
	for _, item := range pivotSlice {
		if m, ok := item.(map[string]any); ok {
			if name, _ := m["name"].(string); name != "" {
				activePivotFields[name] = true
			}
		}
	}
	for _, reqPivot := range requestedPivots {
		reqPivot = strings.TrimSpace(reqPivot)
		if reqPivot != "" && !activePivotFields[reqPivot] {
			return fmt.Errorf("invalid pivot field %q: Looker ignored the pivot because the field does not exist in this explore or cannot be pivoted; use get_dimensions to verify valid dimension names", reqPivot)
		}
	}
	return nil
}

func ProcessQueryArgs(ctx context.Context, params parameters.ParamValues) (*v4.WriteQuery, error) {
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to get logger from ctx: %s", err)
	}

	logger.DebugContext(ctx, "params = ", params)
	paramsMap := params.AsMap()

	modelName, ok := paramsMap["model"].(string)
	modelName = strings.TrimSpace(modelName)
	if !ok || modelName == "" {
		return nil, fmt.Errorf("'model' must be a non-empty string")
	}
	exploreName, ok := paramsMap["explore"].(string)
	exploreName = strings.TrimSpace(exploreName)
	if !ok || exploreName == "" {
		return nil, fmt.Errorf("'explore' must be a non-empty string")
	}
	fieldsRaw, ok := paramsMap["fields"].([]any)
	if !ok || len(fieldsRaw) == 0 {
		return nil, fmt.Errorf("'fields' must be a non-empty array of strings")
	}
	f, err := parameters.ConvertAnySliceToTyped(fieldsRaw, "string")
	if err != nil {
		return nil, fmt.Errorf("can't convert fields to array of strings: %s", err)
	}
	fields := f.([]string)
	var pivots []string
	if rawPivots, ok := paramsMap["pivots"].([]any); ok {
		p, err := parameters.ConvertAnySliceToTyped(rawPivots, "string")
		if err != nil {
			return nil, fmt.Errorf("can't convert pivots to array of strings: %s", err)
		}
		pivots = p.([]string)
	}
	fields, err = EnsurePivotsInFields(fields, pivots)
	if err != nil {
		return nil, err
	}
	var sorts []string
	if rawSorts, ok := paramsMap["sorts"].([]any); ok {
		s, err := parameters.ConvertAnySliceToTyped(rawSorts, "string")
		if err != nil {
			return nil, fmt.Errorf("can't convert sorts to array of strings: %s", err)
		}
		sorts = s.([]string)
	}

	var dynamicFieldsPtr *string
	if val, ok := paramsMap["dynamic_fields"]; ok && val != nil {
		sliceVal, ok := val.([]any)
		if !ok {
			return nil, fmt.Errorf("'dynamic_fields' must be an array, got %T", val)
		}
		if len(sliceVal) > 0 {
			jsonBytes, err := json.Marshal(sliceVal)
			if err != nil {
				return nil, fmt.Errorf("error marshaling dynamic_fields: %w", err)
			}
			jsonStr := string(jsonBytes)
			dynamicFieldsPtr = &jsonStr
		}
	}

	rawFilters := map[string]any{}
	if val, ok := paramsMap["filters"]; ok && val != nil {
		fMap, ok := val.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("'filters' must be a map, got %T", val)
		}
		rawFilters = fMap
	}
	knownFilterFields := append(slices.Clone(fields), ExtractDynamicFieldNames(dynamicFieldsPtr)...)
	hints := make([]string, 0, 1+len(pivots)+len(sorts))
	hints = append(hints, exploreName)
	hints = append(hints, pivots...)
	hints = append(hints, sorts...)
	// Resolve exact field/dynamic-field matches and strip quotes/brackets here;
	// defer heuristic dotless-key rewriting until EscapeUnquotedParameterFilters
	// inspects explore metadata so joined views (e.g. order_items on explore
	// order) and filter-only custom fields are not prematurely mangled.
	filters := normalizeFilterKeys(rawFilters, knownFilterFields, hints, false)
	limit := "500"
	if val, ok := paramsMap["limit"]; ok && val != nil {
		l, ok := val.(int)
		if !ok {
			return nil, fmt.Errorf("'limit' must be an integer, got %T", val)
		}
		if l == 0 || l < -1 {
			return nil, fmt.Errorf("'limit' must be a positive integer or -1, got %d", l)
		}
		limit = fmt.Sprintf("%d", l)
	}

	var tz string
	if val, ok := paramsMap["tz"]; ok && val != nil {
		tzStr, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("'tz' must be a string, got %T", val)
		}
		tz = strings.TrimSpace(tzStr)
	}
	if tz == "" {
		tzname, err := tzlocal.RuntimeTZ()
		if err != nil {
			logger.ErrorContext(ctx, fmt.Sprintf("Error getting local timezone: %s", err))
			tzname = "Etc/UTC"
		}
		tz = tzname
	}

	var filterExpressionPtr *string
	if val, ok := paramsMap["filter_expression"]; ok && val != nil {
		strVal, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("'filter_expression' must be a string, got %T", val)
		}
		if trimmed := strings.TrimSpace(strVal); trimmed != "" {
			filterExpressionPtr = &trimmed
		}
	}

	wq := v4.WriteQuery{
		Model:            modelName,
		View:             exploreName,
		Fields:           &fields,
		Pivots:           &pivots,
		Filters:          &filters,
		Sorts:            &sorts,
		QueryTimezone:    &tz,
		Limit:            &limit,
		FilterExpression: filterExpressionPtr,
		DynamicFields:    dynamicFieldsPtr,
	}
	return &wq, nil
}

func optionalStringPtr(paramsMap map[string]any, key string) *string {
	if v, ok := paramsMap[key].(string); ok {
		return &v
	}
	return nil
}

// BuildWriteDashboardElement constructs a v4.WriteDashboardElement for both
// query-backed ("vis", "data") and non-query ("text") dashboard elements.
func BuildWriteDashboardElement(ctx context.Context, sdk *v4.LookerSDK, dashboardId string, params parameters.ParamValues, opts *rtl.ApiSettings) (v4.WriteDashboardElement, util.ToolboxError) {
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return v4.WriteDashboardElement{}, util.NewClientServerError("unable to get logger from ctx", http.StatusInternalServerError, err)
	}

	paramsMap := params.AsMap()

	elemType, _ := paramsMap["type"].(string)
	if elemType != "" && elemType != "vis" && elemType != "data" && elemType != "text" && elemType != "extension" {
		return v4.WriteDashboardElement{}, util.NewAgentError(fmt.Sprintf("invalid element type %q: must be 'vis', 'data', 'text', or 'extension'", elemType), nil)
	}

	title, _ := paramsMap["title"].(string)
	visConfig, ok := paramsMap["vis_config"].(map[string]any)
	if !ok {
		visConfig = make(map[string]any)
	}

	extensionIdPtr := optionalStringPtr(paramsMap, "extension_id")
	bodyTextPtr := optionalStringPtr(paramsMap, "body_text")
	titleTextPtr := optionalStringPtr(paramsMap, "title_text")
	subtitleTextPtr := optionalStringPtr(paramsMap, "subtitle_text")
	richContentJsonPtr := optionalStringPtr(paramsMap, "rich_content_json")
	noteTextPtr := optionalStringPtr(paramsMap, "note_text")
	noteDisplayPtr := optionalStringPtr(paramsMap, "note_display")
	noteStatePtr := optionalStringPtr(paramsMap, "note_state")
	refreshIntervalPtr := optionalStringPtr(paramsMap, "refresh_interval")

	var titleHiddenPtr *bool
	if v, ok := paramsMap["title_hidden"].(bool); ok {
		titleHiddenPtr = &v
	}

	if elemType == "" {
		model, _ := paramsMap["model"].(string)
		explore, _ := paramsMap["explore"].(string)
		if extensionIdPtr != nil && *extensionIdPtr != "" {
			elemType = "extension"
		} else if model == "" && explore == "" && (bodyTextPtr != nil || titleTextPtr != nil || subtitleTextPtr != nil || richContentJsonPtr != nil) {
			elemType = "text"
		} else if len(visConfig) > 0 {
			elemType = "vis"
		} else {
			elemType = "data"
		}
	}

	wde := v4.WriteDashboardElement{
		DashboardId:     &dashboardId,
		Type:            &elemType,
		TitleText:       titleTextPtr,
		SubtitleText:    subtitleTextPtr,
		BodyText:        bodyTextPtr,
		RichContentJson: richContentJsonPtr,
		NoteText:        noteTextPtr,
		NoteDisplay:     noteDisplayPtr,
		NoteState:       noteStatePtr,
		TitleHidden:     titleHiddenPtr,
		RefreshInterval: refreshIntervalPtr,
		ExtensionId:     extensionIdPtr,
	}

	if elemType == "text" {
		if wde.TitleText == nil && title != "" {
			wde.TitleText = &title
		}
		return wde, nil
	}

	if elemType == "extension" {
		if _, isUpdate := paramsMap["dashboard_element_id"]; !isUpdate {
			if extensionIdPtr == nil || strings.TrimSpace(*extensionIdPtr) == "" {
				return v4.WriteDashboardElement{}, util.NewAgentError("'extension_id' is required when creating an 'extension' dashboard element", nil)
			}
			if wde.TitleHidden == nil {
				hideTitle := true
				wde.TitleHidden = &hideTitle
			}
		}
		if title != "" {
			// wde initializes TitleText above; set Title explicitly for extension tiles.
			wde.Title = &title
		}

		dashFilters := []any{}
		if v, ok := paramsMap["dashboard_filters"]; ok && v != nil {
			if df, ok := v.([]any); ok {
				dashFilters = df
			}
		}

		var filterables []v4.ResultMakerFilterables
		var listeners []v4.ResultMakerFilterablesListen
		for _, m := range dashFilters {
			f, ok := m.(map[string]any)
			if !ok {
				return v4.WriteDashboardElement{}, util.NewAgentError("invalid dashboard filter structure", nil)
			}
			name, ok := f["dashboard_filter_name"].(string)
			if !ok {
				return v4.WriteDashboardElement{}, util.NewAgentError("error processing dashboard filter: missing dashboard_filter_name", nil)
			}
			field, ok := f["field"].(string)
			if !ok {
				return v4.WriteDashboardElement{}, util.NewAgentError("error processing dashboard filter: missing field", nil)
			}
			listener := v4.ResultMakerFilterablesListen{
				DashboardFilterName: &name,
				Field:               &field,
			}
			listeners = append(listeners, listener)
		}

		if len(listeners) > 0 {
			filterables = []v4.ResultMakerFilterables{
				{
					Listen: &listeners,
				},
			}
			wde.ResultMaker = &v4.WriteResultMakerWithIdVisConfigAndDynamicFields{
				Filterables: &filterables,
			}
		}

		return wde, nil
	}

	wq, err := ProcessQueryArgs(ctx, params)
	if err != nil {
		return v4.WriteDashboardElement{}, util.NewAgentError("error building query request", err)
	}
	wq.VisConfig = &visConfig

	if escErr := EscapeUnquotedParameterFilters(ctx, sdk, wq, opts); escErr != nil {
		logger.WarnContext(ctx, "skipping unquoted-parameter escape, metadata lookup failed", "error", escErr)
	}

	qresp, err := sdk.CreateQuery(*wq, "id", opts)
	if err != nil {
		return v4.WriteDashboardElement{}, ProcessLookerAPIError(err)
	}

	dashFilters := []any{}
	if v, ok := paramsMap["dashboard_filters"]; ok && v != nil {
		if df, ok := v.([]any); ok {
			dashFilters = df
		}
	}

	var filterables []v4.ResultMakerFilterables
	var listeners []v4.ResultMakerFilterablesListen
	for _, m := range dashFilters {
		f, ok := m.(map[string]any)
		if !ok {
			return v4.WriteDashboardElement{}, util.NewAgentError("invalid dashboard filter structure", nil)
		}
		name, ok := f["dashboard_filter_name"].(string)
		if !ok {
			return v4.WriteDashboardElement{}, util.NewAgentError("error processing dashboard filter: missing dashboard_filter_name", nil)
		}
		field, ok := f["field"].(string)
		if !ok {
			return v4.WriteDashboardElement{}, util.NewAgentError("error processing dashboard filter: missing field", nil)
		}
		listener := v4.ResultMakerFilterablesListen{
			DashboardFilterName: &name,
			Field:               &field,
		}
		listeners = append(listeners, listener)
	}

	if len(listeners) > 0 {
		filterables = []v4.ResultMakerFilterables{
			{
				Listen: &listeners,
			},
		}
	}

	wrm := v4.WriteResultMakerWithIdVisConfigAndDynamicFields{
		Query:       wq,
		VisConfig:   &visConfig,
		Filterables: &filterables,
	}
	wde.Title = &title
	wde.ResultMaker = &wrm
	wde.Query = wq
	wde.QueryId = qresp.Id

	return wde, nil
}

type QueryApiClientContext struct {
	Name            string            `json:"name"`
	Attributes      map[string]string `json:"attributes,omitempty"`
	ExtraAttributes map[string]string `json:"extra_attributes,omitempty"`
}

type RenderOptions struct {
	Format             string `json:"format"`
	GenerateDrillLinks *bool  `json:"generate_drill_links,omitempty"`
}

type RequestRunInlineQuery2 struct {
	Query             v4.WriteQuery         `json:"query"`
	RenderOpts        RenderOptions         `json:"render_options"`
	QueryApiClientCtx QueryApiClientContext `json:"query_api_client_context"`
}

func RunInlineQuery2(l *v4.LookerSDK, request RequestRunInlineQuery2, options *rtl.ApiSettings) (string, error) {
	var result string
	err := l.AuthSession.Do(&result, "POST", "/4.0", "/queries/run_inline", nil, request, options)
	return result, err
}

func RunInlineQuery(ctx context.Context, sdk *v4.LookerSDK, wq *v4.WriteQuery, format string, options *rtl.ApiSettings) (string, error) {
	return RunInlineQueryWithDrillLinks(ctx, sdk, wq, format, nil, options)
}

func RunInlineQueryWithDrillLinks(ctx context.Context, sdk *v4.LookerSDK, wq *v4.WriteQuery, format string, generateDrillLinks *bool, options *rtl.ApiSettings) (string, error) {
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return "", fmt.Errorf("unable to get logger from ctx: %s", err)
	}
	req := v4.RequestRunInlineQuery{
		Body:               *wq,
		ResultFormat:       format,
		GenerateDrillLinks: generateDrillLinks,
	}
	req2 := RequestRunInlineQuery2{
		Query: *wq,
		RenderOpts: RenderOptions{
			Format:             format,
			GenerateDrillLinks: generateDrillLinks,
		},
		QueryApiClientCtx: QueryApiClientContext{
			Name: "MCP Toolbox",
		},
	}
	resp, err := RunInlineQuery2(sdk, req2, options)
	if err != nil {
		logger.DebugContext(ctx, "error querying with new endpoint, trying again with original", err)
		resp, err = sdk.RunInlineQuery(req, options)
	}
	return resp, err
}

func GetProjectFileContent(l *v4.LookerSDK, projectId string, filePath string, options *rtl.ApiSettings) (string, error) {
	var result string
	path := fmt.Sprintf("/projects/%s/file/content", url.PathEscape(projectId))
	query := map[string]any{
		"file_path": filePath,
	}
	err := l.AuthSession.Do(&result, "GET", "/4.0", path, query, nil, options)
	return result, err
}

func DeleteProjectFile(l *v4.LookerSDK, projectId string, filePath string, options *rtl.ApiSettings) error {
	path := fmt.Sprintf("/projects/%s/files", url.PathEscape(projectId))
	query := map[string]any{
		"file_path": filePath,
	}
	err := l.AuthSession.Do(nil, "DELETE", "/4.0", path, query, nil, options)
	return err
}

type FileContent struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func CreateProjectFile(l *v4.LookerSDK, projectId string, fileContent FileContent, options *rtl.ApiSettings) error {
	path := fmt.Sprintf("/projects/%s/files", url.PathEscape(projectId))
	err := l.AuthSession.Do(nil, "POST", "/4.0", path, nil, fileContent, options)
	return err
}

func UpdateProjectFile(l *v4.LookerSDK, projectId string, fileContent FileContent, options *rtl.ApiSettings) error {
	path := fmt.Sprintf("/projects/%s/files", url.PathEscape(projectId))
	err := l.AuthSession.Do(nil, "PUT", "/4.0", path, nil, fileContent, options)
	return err
}

func GetProjectDirectories(l *v4.LookerSDK, projectId string, options *rtl.ApiSettings) (string, error) {
	var result string
	path := fmt.Sprintf("/projects/%s/directories", url.PathEscape(projectId))
	err := l.AuthSession.Do(&result, "GET", "/4.0", path, nil, nil, options)
	return result, err
}

type Directory struct {
	Path string `json:"path"`
}

func CreateProjectDirectory(l *v4.LookerSDK, projectId string, directoryPath string, options *rtl.ApiSettings) error {
	d := Directory{
		Path: directoryPath,
	}
	var result string
	path := fmt.Sprintf("/projects/%s/directories", url.PathEscape(projectId))
	return l.AuthSession.Do(&result, "POST", "/4.0", path, nil, d, options)
}

func DeleteProjectDirectory(l *v4.LookerSDK, projectId string, directoryPath string, options *rtl.ApiSettings) error {
	var query = map[string]any{
		"path": directoryPath,
	}
	var result string
	path := fmt.Sprintf("/projects/%s/directories", url.PathEscape(projectId))
	return l.AuthSession.Do(&result, "DELETE", "/4.0", path, query, nil, options)
}

type ProjectGeneratorColumn struct {
	ColumnName string `json:"column_name"`
}

type ProjectGeneratorTable struct {
	Schema     *string                  `json:"schema,omitempty"`
	TableName  string                   `json:"table_name"`
	PrimaryKey *string                  `json:"primary_key,omitempty"`
	BaseView   *bool                    `json:"base_view,omitempty"`
	Columns    []ProjectGeneratorColumn `json:"columns,omitempty"`
}

type ProjectGeneratorRequestBody struct {
	Tables []ProjectGeneratorTable `json:"tables"`
}

type ProjectGeneratorQueryParams struct {
	Connection          string `json:"connection"`
	FileTypeForExplores string `json:"file_type_for_explores"`
	FolderName          string `json:"folder_name,omitempty"`
	Database            string `json:"database,omitempty"`
}

func CreateViewsFromTables(ctx context.Context, l *v4.LookerSDK, projectId string, queryParams ProjectGeneratorQueryParams, reqBody ProjectGeneratorRequestBody, options *rtl.ApiSettings) error {
	path := fmt.Sprintf("/projects/%s/generate", url.PathEscape(projectId))

	// Construct query parameter map
	query := map[string]any{
		"connection":             queryParams.Connection,
		"file_type_for_explores": queryParams.FileTypeForExplores,
		"folder_name":            queryParams.FolderName,
	}
	if queryParams.Database != "" {
		query["database"] = queryParams.Database
	}

	// The API expects a JSON object with a `tables` property containing the array.
	err := l.AuthSession.Do(nil, "POST", "/4.0", path, query, reqBody, options)

	logger, _ := util.LoggerFromContext(ctx)
	logger.DebugContext(ctx, fmt.Sprintf("generating views with request: query=%v body=%v error=%v", query, reqBody.Tables, err))
	return err
}

// SearchLookmlDashboards calls GET /4.0/dashboards/lookml/search and unmarshals
// the response into []v4.Dashboard.
// Note: The generated v4.LookerSDK.SearchLookmlDashboards method cannot be used
// because Looker's OpenAPI spec declares its return type as a single DashboardLookml
// object whereas the endpoint actually returns a JSON array of Dashboard objects.
func SearchLookmlDashboards(l *v4.LookerSDK, params map[string]any, options *rtl.ApiSettings) ([]v4.Dashboard, error) {
	var result []v4.Dashboard
	err := l.AuthSession.Do(&result, "GET", "/4.0", "/dashboards/lookml/search", params, nil, options)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func RunSavedQuery(ctx context.Context, l *v4.LookerSDK, queryId string, format string, generateDrillLinks *bool, options *rtl.ApiSettings) (string, error) {
	var result string
	path := fmt.Sprintf("/queries/%s/run/%s", url.PathEscape(queryId), url.PathEscape(format))
	var queryParams map[string]any
	if generateDrillLinks != nil {
		queryParams = map[string]any{
			"generate_drill_links": *generateDrillLinks,
		}
	}
	err := l.AuthSession.Do(&result, "GET", "/4.0", path, queryParams, nil, options)
	return result, err
}

func stripCellLinks(val any) {
	cellMap, ok := val.(map[string]any)
	if !ok {
		return
	}
	delete(cellMap, "links")
	delete(cellMap, "filterable_value")
	for k, nestedVal := range cellMap {
		if k == "value" {
			continue
		}
		if nestedMap, ok := nestedVal.(map[string]any); ok {
			stripCellLinks(nestedMap)
		}
	}
}

func stripRowLinks(row map[string]any) {
	for _, cellVal := range row {
		stripCellLinks(cellVal)
	}
}

// StripDrillLinks removes drill link arrays ("links") and unused "filterable_value"
// strings from all cells in a Looker json_detail query response (data, totals_data,
// row_totals, subtotals_data, pivots[].metadata) as well as bulky unused field and
// top-level metadata so large query results remain compact.
func StripDrillLinks(detailResp map[string]any) {
	if detailResp == nil {
		return
	}
	for _, topKey := range []string{
		"sql",
		"sql_explain",
		"applied_filters",
		"added_params",
		"aggregate_table_used_info",
		"drill_menu_build_time",
		"always_filter",
		"conditionally_filter_applied",
		"applied_filter_expression",
		"null_sort_treatment",
		"supports_pivot_in_db",
		"expired",
		"ran_at",
		"from_cache",
		"result_source",
	} {
		delete(detailResp, topKey)
	}
	if dataRows, ok := detailResp["data"].([]any); ok {
		for _, r := range dataRows {
			if rowMap, ok := r.(map[string]any); ok {
				stripRowLinks(rowMap)
			}
		}
	}
	if totalsMap, ok := detailResp["totals_data"].(map[string]any); ok {
		stripRowLinks(totalsMap)
	}
	if rowTotalsMap, ok := detailResp["row_totals"].(map[string]any); ok {
		stripRowLinks(rowTotalsMap)
	}
	if subtotalsMap, ok := detailResp["subtotals_data"].(map[string]any); ok {
		for _, groupRows := range subtotalsMap {
			if rows, ok := groupRows.([]any); ok {
				for _, r := range rows {
					if rowMap, ok := r.(map[string]any); ok {
						stripRowLinks(rowMap)
					}
				}
			}
		}
	} else if subtotalsSlice, ok := detailResp["subtotals_data"].([]any); ok {
		for _, r := range subtotalsSlice {
			if rowMap, ok := r.(map[string]any); ok {
				stripRowLinks(rowMap)
			}
		}
	}
	if pivotsSlice, ok := detailResp["pivots"].([]any); ok {
		for _, p := range pivotsSlice {
			if pivotMap, ok := p.(map[string]any); ok {
				if metaMap, ok := pivotMap["metadata"].(map[string]any); ok {
					stripRowLinks(metaMap)
				}
			}
		}
	}
	if fieldsMap, ok := detailResp["fields"].(map[string]any); ok {
		for _, categoryVal := range fieldsMap {
			if fieldList, ok := categoryVal.([]any); ok {
				for _, f := range fieldList {
					if fieldMap, ok := f.(map[string]any); ok {
						for _, fieldKey := range []string{
							"drill_fields",
							"sql",
							"sql_case",
							"can",
							"source_file",
							"source_file_path",
							"lookml_link",
							"user_attribute_filter_types",
							"available_custom_timeframes",
							"liquid_expression",
							"lookml_expression",
							"synonyms",
							"tags",
							"times_used",
							"original_view",
							"field_group_label",
							"field_group_variant",
							"parameter",
							"permanent",
							"scope",
							"suggest_dimension",
							"suggest_explore",
							"suggestable",
							"suggestions",
							"enumerations",
						} {
							delete(fieldMap, fieldKey)
						}
					}
				}
			}
		}
	}
}

const (
	MaxDataAppExtensionCodeBytes = 5 * 1024 * 1024
	MaxDataAppExtensionFieldLen  = 255
)

var (
	dataAppExtensionIdentRegex = regexp.MustCompile(`^[a-zA-Z0-9\-_]+$`)
	nonAlphanumericSlugRegex   = regexp.MustCompile(`[^a-zA-Z0-9]+`)
)

// WriteDataAppExtension represents the writable request body for Looker's
// undocumented /api/4.0/data_app_extension endpoints.
type WriteDataAppExtension struct {
	Name        *string `json:"name,omitempty"`
	Label       *string `json:"label,omitempty"`
	Description *string `json:"description,omitempty"`
	Code        *string `json:"code,omitempty"`
}

// DataAppExtension represents the metadata response returned by Looker's
// undocumented /api/4.0/data_app_extension endpoints.
type DataAppExtension struct {
	Id           string          `json:"id,omitempty"`
	ExtensionId  string          `json:"extension_id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Label        string          `json:"label,omitempty"`
	Description  *string         `json:"description,omitempty"`
	UserId       any             `json:"user_id,omitempty"`
	MountPoints  map[string]any  `json:"mount_points,omitempty"`
	Entitlements map[string]any  `json:"entitlements,omitempty"`
	CodeSize     *int64          `json:"code_size,omitempty"`
	CreatedAt    *string         `json:"created_at,omitempty"`
	UpdatedAt    *string         `json:"updated_at,omitempty"`
	Can          map[string]bool `json:"can,omitempty"`
}

// GenerateDataAppExtensionName builds a unique system name (`data-app-<slug>-<uuid>`)
// satisfying Looker's `[a-zA-Z0-9-_]` format and <= 255-character constraint.
func GenerateDataAppExtensionName(label string) string {
	slug := strings.Trim(strings.ToLower(nonAlphanumericSlugRegex.ReplaceAllString(label, "-")), "-")
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-")
	}
	if slug == "" {
		slug = "untitled"
	}
	return fmt.Sprintf("data-app-%s-%s", slug, uuid.NewString())
}

// ValidateDataAppExtensionName validates a Data App Extension `name` against Looker's format and length rules.
func ValidateDataAppExtensionName(name string) error {
	if name == "" {
		return fmt.Errorf("'name' cannot be empty")
	}
	if len(name) > MaxDataAppExtensionFieldLen {
		return fmt.Errorf("'name' cannot exceed %d characters", MaxDataAppExtensionFieldLen)
	}
	if !dataAppExtensionIdentRegex.MatchString(name) {
		return fmt.Errorf("'name' may only contain letters, numbers, hyphens, and underscores")
	}
	return nil
}

// ValidateDataAppExtensionLabel validates a Data App Extension `label`.
func ValidateDataAppExtensionLabel(label string) error {
	if strings.TrimSpace(label) == "" {
		return fmt.Errorf("'label' cannot be empty")
	}
	if utf8.RuneCountInString(label) > MaxDataAppExtensionFieldLen {
		return fmt.Errorf("'label' cannot exceed %d characters", MaxDataAppExtensionFieldLen)
	}
	return nil
}

// ValidateDataAppExtensionCode validates a Data App Extension JavaScript payload.
func ValidateDataAppExtensionCode(code string) error {
	if strings.TrimSpace(code) == "" {
		return fmt.Errorf("'code' cannot be empty")
	}
	if len(code) > MaxDataAppExtensionCodeBytes {
		return fmt.Errorf("'code' size (%d bytes) cannot exceed %d bytes (5 MB)", len(code), MaxDataAppExtensionCodeBytes)
	}
	return nil
}

// NormalizeDataAppExtensionID strips an optional "db::" prefix and validates the raw ID
// against `[a-zA-Z0-9-_]` to prevent URL path traversal or query injection.
func NormalizeDataAppExtensionID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	rawID := strings.TrimPrefix(trimmed, "db::")
	if rawID == "" {
		return "", fmt.Errorf("'data_app_extension_id' cannot be empty")
	}
	if len(rawID) > MaxDataAppExtensionFieldLen || !dataAppExtensionIdentRegex.MatchString(rawID) {
		return "", fmt.Errorf("invalid 'data_app_extension_id' %q: must contain only letters, numbers, hyphens, or underscores", id)
	}
	return rawID, nil
}

// EnsureDataAppMeta prepends window.__lookerDataAppMeta with a UTC publishedAt
// timestamp if the code payload does not already define __lookerDataAppMeta.
// This ensures the Looker Data Apps runtime stamp displays the publish date
// rather than falling back to "- local dev".
func EnsureDataAppMeta(code string) string {
	if strings.TrimSpace(code) == "" || strings.Contains(code, "__lookerDataAppMeta") {
		return code
	}
	publishedAt := time.Now().UTC().Format("2006-01-02 15:04 UTC")
	metaLine := fmt.Sprintf("window.__lookerDataAppMeta = Object.assign(window.__lookerDataAppMeta || {}, {\"publishedAt\": %q});\n", publishedAt)
	return metaLine + code
}

// CreateDataAppExtension calls POST /api/4.0/data_app_extension via Looker SDK transport.
func CreateDataAppExtension(l *v4.LookerSDK, req WriteDataAppExtension, options *rtl.ApiSettings) (*DataAppExtension, error) {
	if req.Code != nil && *req.Code != "" {
		stamped := EnsureDataAppMeta(*req.Code)
		req.Code = &stamped
	}
	var result DataAppExtension
	if err := l.AuthSession.Do(&result, "POST", "/4.0", "/data_app_extension", nil, req, options); err != nil {
		return nil, err
	}
	if result.Id != "" {
		result.ExtensionId = "db::" + result.Id
	}
	return &result, nil
}

// UpdateDataAppExtension calls PATCH /api/4.0/data_app_extension/:data_app_extension_id via Looker SDK transport.
func UpdateDataAppExtension(l *v4.LookerSDK, id string, dashboardId string, req WriteDataAppExtension, options *rtl.ApiSettings) (*DataAppExtension, error) {
	rawID, err := NormalizeDataAppExtensionID(id)
	if err != nil {
		return nil, err
	}
	if req.Code != nil && *req.Code != "" {
		stamped := EnsureDataAppMeta(*req.Code)
		req.Code = &stamped
	}
	path := fmt.Sprintf("/data_app_extension/%s", url.PathEscape(rawID))
	var queryParams map[string]any
	if trimmedDashID := strings.TrimSpace(dashboardId); trimmedDashID != "" {
		queryParams = map[string]any{
			"dashboard_id": trimmedDashID,
		}
	}
	var result DataAppExtension
	if err := l.AuthSession.Do(&result, "PATCH", "/4.0", path, queryParams, req, options); err != nil {
		return nil, err
	}
	if result.Id != "" {
		result.ExtensionId = "db::" + result.Id
	}
	return &result, nil
}

// WriteQueryFromSavedQuery copies a saved query into the WriteQuery used to
// re-run it inline, so a Look or dashboard tile returns what Looker's own UI
// returns. Every field WriteQuery and Query have in common is copied except
// three, which are deliberately left unset:
//
//   - FilterConfig describes the filter UI, and the API documents that it must
//     be null when a query is created or modified; any other value can change
//     how the query filters.
//   - ClientId must be unique per query, so reusing the saved query's value
//     would collide with it.
//   - VisibleUiSections only affects how the explore page is drawn and has no
//     bearing on the rows returned.
//
// The caller may override individual fields afterwards, for example a Limit
// supplied as a tool parameter. Mutable slice and map fields are deep-cloned so
// caller overrides never mutate the source Query.
func WriteQueryFromSavedQuery(q v4.Query) v4.WriteQuery {
	cloneStrings := func(in *[]string) *[]string {
		if in == nil {
			return nil
		}
		cloned := slices.Clone(*in)
		return &cloned
	}
	var filtersPtr *map[string]any
	if q.Filters != nil {
		cloned := cloneJSONMap(*q.Filters)
		filtersPtr = &cloned
	}
	var visConfigPtr *map[string]any
	if q.VisConfig != nil {
		cloned := cloneJSONMap(*q.VisConfig)
		visConfigPtr = &cloned
	}
	return v4.WriteQuery{
		Model:            q.Model,
		View:             q.View,
		Fields:           cloneStrings(q.Fields),
		Pivots:           cloneStrings(q.Pivots),
		FillFields:       cloneStrings(q.FillFields),
		Filters:          filtersPtr,
		FilterExpression: q.FilterExpression,
		Sorts:            cloneStrings(q.Sorts),
		Limit:            q.Limit,
		ColumnLimit:      q.ColumnLimit,
		Total:            q.Total,
		RowTotal:         q.RowTotal,
		Subtotals:        cloneStrings(q.Subtotals),
		VisConfig:        visConfigPtr,
		DynamicFields:    q.DynamicFields,
		QueryTimezone:    q.QueryTimezone,
	}
}

// ExtractLookerErrorMessage extracts a human-readable error message from a
// Looker Go SDK HTTP error containing an embedded JSON error object
// (e.g., `response error. status=400 Bad Request. error={"message":"..."}`).
// If no human-readable message can be extracted (or if the message is an internal
// marker like "Sinatra::NotFound"), the original error is returned unchanged.
func ExtractLookerErrorMessage(err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	var startIdx int
	if errPrefixIdx := strings.Index(raw, "error={"); errPrefixIdx != -1 {
		startIdx = errPrefixIdx + len("error=")
	} else {
		startIdx = strings.Index(raw, "{")
	}
	endIdx := strings.LastIndex(raw, "}")
	if startIdx == -1 || endIdx <= startIdx {
		return err
	}

	var parsed struct {
		Message string `json:"message"`
		Errors  []struct {
			Message        string `json:"message"`
			MessageDetails string `json:"message_details"`
		} `json:"errors"`
	}
	if jsonErr := json.Unmarshal([]byte(raw[startIdx:endIdx+1]), &parsed); jsonErr != nil {
		return err
	}

	var parts []string
	seen := make(map[string]bool)
	addPart := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || strings.EqualFold(trimmed, "Sinatra::NotFound") || seen[trimmed] {
			return
		}
		seen[trimmed] = true
		parts = append(parts, trimmed)
	}

	addPart(parsed.Message)
	for _, item := range parsed.Errors {
		if strings.TrimSpace(item.Message) != "" {
			addPart(item.Message)
		} else {
			addPart(item.MessageDetails)
		}
	}

	if len(parts) == 0 {
		return err
	}

	return fmt.Errorf("%s", strings.Join(parts, ": "))
}

// ProcessLookerAPIError maps a Looker SDK HTTP error to a ToolboxError,
// preserving HTTP 401/403/429 ClientServerError classifications from the raw
// error while extracting human-readable Looker JSON error messages.
func ProcessLookerAPIError(err error) util.ToolboxError {
	if err == nil {
		return nil
	}
	extracted := ExtractLookerErrorMessage(err)
	if strings.Contains(err.Error(), "status=401") {
		return util.NewClientServerError("unauthorized error", http.StatusUnauthorized, extracted)
	}
	if generalErr := util.ProcessGeneralError(err); generalErr != nil {
		if csErr, ok := generalErr.(*util.ClientServerError); ok {
			return util.NewClientServerError(csErr.Msg, csErr.Code, extracted)
		}
	}
	return util.ProcessGeneralError(extracted)
}

// MaxMCPPayloadBytes is the maximum serialized JSON byte size for an MCP App
// tool response (900 KB) so responses stay safely under MCP host limits
// (such as Claude Desktop's 1 MB tool result cap).
const MaxMCPPayloadBytes = 900 * 1024

// ExceedsMCPPayloadLimit checks whether the JSON-serialized form of payload
// exceeds maxBytes (defaulting to MaxMCPPayloadBytes when maxBytes <= 0).
// Fails closed (returns true) if payload cannot be marshaled to JSON.
func ExceedsMCPPayloadLimit(payload any, maxBytes int) (int, bool) {
	if maxBytes <= 0 {
		maxBytes = MaxMCPPayloadBytes
	}
	rawBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, true
	}
	return len(rawBytes), len(rawBytes) > maxBytes
}
