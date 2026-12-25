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
package lookerrenderdashboard

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/looker/lookercommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

const (
	resourceType        string = "looker-render-dashboard"
	defaultResourceName string = "looker_render_dashboard_ui"
	defaultResourceURI  string = "ui://looker/render_dashboard.html"
)

func init() {
	if !tools.Register(resourceType, newConfig) {
		panic(fmt.Sprintf("tool type %q already registered", resourceType))
	}
}

func newConfig(ctx context.Context, name string, decoder *yaml.Decoder) (tools.ToolConfig, error) {
	actual := Config{ConfigBase: tools.ConfigBase{Name: name}}
	if err := decoder.DecodeContext(ctx, &actual); err != nil {
		return nil, err
	}
	return actual, nil
}

type compatibleSource = lookercommon.LookerUISource

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`
}

// validate interface
var _ tools.ToolConfig = Config{}

func (cfg Config) ToolConfigType() string {
	return resourceType
}

func (cfg Config) GetSourceName() string {
	return cfg.Source
}

func getDashboardParameters() parameters.Parameters {
	dashboardIdParameter := parameters.NewStringParameter(
		"dashboard_id",
		"The unique identifier (or slug) of the dashboard to retrieve and render.",
	)
	filtersParameter := parameters.NewMapParameter(
		"filters",
		"Optional dashboard filter overrides as key-value pairs (e.g. {\"State\": \"California\"}).",
		"",
		parameters.WithMapDefault(map[string]any{}),
	)

	return parameters.Parameters{
		dashboardIdParameter,
		filtersParameter,
	}
}

func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}

	lookercommon.EnsureDefaultToolUIMetadata(&cfg.UI, defaultResourceName)

	allParameters := getDashboardParameters()
	resourceURI := defaultResourceURI
	if cfg.UI.Resource != defaultResourceName {
		resourceURI = fmt.Sprintf("ui://looker/%s.html", url.PathEscape(cfg.UI.Resource))
	}

	uiMgr := lookercommon.NewLookerUIResourceManager(lookercommon.LookerUIResourceConfig{
		ResourceName: cfg.UI.Resource,
		ResourceURI:  resourceURI,
		Description:  "Looker dashboard rendering interface",
		SceneName:    "render_dashboard",
		UILabel:      "dashboard",
	})

	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			lookercommon.ReadOnlyAnnotations(cfg.Annotations),
			tools.Manifest{
				Description:  cfg.Description,
				Parameters:   allParameters.Manifest(),
				AuthRequired: cfg.AuthRequired,
			},
			allParameters,
		),
		uiMgr: uiMgr,
	}, nil
}

// validate interfaces
var (
	_ tools.Tool                 = Tool{}
	_ resources.ResourceProvider = Tool{}
)

type Tool struct {
	tools.BaseTool[Config]
	uiMgr *lookercommon.LookerUIResourceManager
}

func (t Tool) GetResources() []resources.Resource {
	return t.uiMgr.GetResources()
}

func (t Tool) ToConfig() tools.ToolConfig {
	return t.Cfg
}

func (t Tool) ValidateSource(source sources.Source) error {
	cs, ok := source.(compatibleSource)
	if !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	t.uiMgr.SetSource(cs)
	return nil
}

func appendQueryFieldsAndView(qMap map[string]any, knownFields *[]string, viewHints *[]string) {
	if qMap == nil {
		return
	}
	if view, ok := qMap["view"].(string); ok && view != "" {
		*viewHints = append(*viewHints, view)
	}
	if fields, ok := qMap["fields"].([]any); ok {
		for _, rawF := range fields {
			if f, ok := rawF.(string); ok && f != "" {
				*knownFields = append(*knownFields, f)
			}
		}
	}
}

func stripWrappingTokens(s string, stripBrackets bool) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') || (stripBrackets && first == '[' && last == ']') {
			inner := strings.TrimSpace(s[1 : len(s)-1])
			if inner != "" {
				s = inner
				continue
			}
		}
		break
	}
	return s
}

func normalizeFilterValue(v any) any {
	if s, ok := v.(string); ok {
		return stripWrappingTokens(s, false)
	}
	return v
}

func validateDashboardID(id string) error {
	if id == "" || id == "." || id == ".." {
		return fmt.Errorf("dashboard_id parameter missing or invalid")
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`/\?#%`, r) {
			return fmt.Errorf("dashboard_id parameter contains invalid characters")
		}
	}
	return nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func normalizeDashboardFilters(filtersMap map[string]any, rawDashboard map[string]any) map[string]any {
	if len(filtersMap) == 0 || rawDashboard == nil {
		return filtersMap
	}
	var knownFields []string
	var viewHints []string
	canonicalNames := make(map[string]string)
	filterNamesBySpaced := make(map[string]string)
	filterNameByField := make(map[string]string)

	if filters, ok := rawDashboard["dashboard_filters"].([]any); ok {
		// Pass 1: register canonical filter names first so titles cannot hijack another filter's name.
		for _, rawDf := range filters {
			dfMap, ok := rawDf.(map[string]any)
			if !ok {
				continue
			}
			name, _ := dfMap["name"].(string)
			title, _ := dfMap["title"].(string)
			canonical := name
			if canonical == "" {
				canonical = title
			}
			if name != "" {
				lowerName := strings.ToLower(name)
				if _, exists := canonicalNames[lowerName]; !exists {
					canonicalNames[lowerName] = canonical
				}
				if _, exists := filterNamesBySpaced[lowerName]; !exists {
					filterNamesBySpaced[lowerName] = canonical
				}
			}
			if dim, ok := dfMap["dimension"].(string); ok && dim != "" {
				knownFields = append(knownFields, dim)
				if canonical != "" {
					lowerDim := strings.ToLower(dim)
					if _, exists := filterNameByField[lowerDim]; !exists {
						filterNameByField[lowerDim] = canonical
					}
				}
			}
		}
		// Pass 2: register filter titles only when not colliding with an existing canonical name.
		for _, rawDf := range filters {
			dfMap, ok := rawDf.(map[string]any)
			if !ok {
				continue
			}
			name, _ := dfMap["name"].(string)
			title, _ := dfMap["title"].(string)
			canonical := name
			if canonical == "" {
				canonical = title
			}
			if title != "" {
				lowerTitle := strings.ToLower(title)
				if _, exists := filterNamesBySpaced[lowerTitle]; !exists {
					filterNamesBySpaced[lowerTitle] = canonical
				}
			}
		}
	}
	if elements, ok := rawDashboard["dashboard_elements"].([]any); ok {
		for _, rawEl := range elements {
			elMap, ok := rawEl.(map[string]any)
			if !ok {
				continue
			}
			if qMap, ok := elMap["query"].(map[string]any); ok {
				appendQueryFieldsAndView(qMap, &knownFields, &viewHints)
			}
			if lookMap, ok := elMap["look"].(map[string]any); ok {
				if lookQuery, ok := lookMap["query"].(map[string]any); ok {
					appendQueryFieldsAndView(lookQuery, &knownFields, &viewHints)
				}
			}
			if rmMap, ok := elMap["result_maker"].(map[string]any); ok {
				if rmqMap, ok := rmMap["query"].(map[string]any); ok {
					appendQueryFieldsAndView(rmqMap, &knownFields, &viewHints)
				}
				if filterables, ok := rmMap["filterables"].([]any); ok {
					for _, rawFb := range filterables {
						fbMap, ok := rawFb.(map[string]any)
						if !ok {
							continue
						}
						if listens, ok := fbMap["listen"].([]any); ok {
							for _, rawL := range listens {
								lMap, ok := rawL.(map[string]any)
								if !ok {
									continue
								}
								field, _ := lMap["field"].(string)
								dfName, _ := lMap["dashboard_filter_name"].(string)
								if field != "" {
									knownFields = append(knownFields, field)
								}
								if dfName != "" {
									lowerDfName := strings.ToLower(dfName)
									if _, exists := canonicalNames[lowerDfName]; !exists {
										canonicalNames[lowerDfName] = dfName
									}
									if _, exists := filterNamesBySpaced[lowerDfName]; !exists {
										filterNamesBySpaced[lowerDfName] = dfName
									}
									if field != "" {
										lowerField := strings.ToLower(field)
										if _, exists := filterNameByField[lowerField]; !exists {
											filterNameByField[lowerField] = dfName
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}

	knownFieldSet := make(map[string]bool, len(knownFields))
	viewPrefixSet := make(map[string]bool, len(viewHints)+len(knownFields))
	for _, kf := range knownFields {
		lowerKF := strings.ToLower(strings.TrimSpace(kf))
		if lowerKF == "" {
			continue
		}
		knownFieldSet[lowerKF] = true
		if dotIdx := strings.IndexByte(lowerKF, '.'); dotIdx > 0 {
			viewPrefixSet[lowerKF[:dotIdx]] = true
		}
	}
	for _, vh := range viewHints {
		lowerVH := strings.ToLower(strings.TrimSpace(vh))
		if lowerVH != "" {
			viewPrefixSet[lowerVH] = true
		}
	}

	sortedKeys := slices.Sorted(maps.Keys(filtersMap))
	handled := make(map[string]bool, len(sortedKeys))
	assigned := make(map[string]bool, len(sortedKeys))
	out := make(map[string]any, len(sortedKeys))

	// Stage 1: exact case-sensitive canonical filter names take highest precedence.
	for _, k := range sortedKeys {
		cleanKey := stripWrappingTokens(k, true)
		if canonical, ok := canonicalNames[strings.ToLower(cleanKey)]; ok && cleanKey == canonical {
			out[canonical] = normalizeFilterValue(filtersMap[k])
			assigned[canonical] = true
			handled[k] = true
		}
	}

	// Stage 2: case-insensitive canonical filter names.
	for _, k := range sortedKeys {
		if handled[k] {
			continue
		}
		cleanKey := stripWrappingTokens(k, true)
		if canonical, ok := canonicalNames[strings.ToLower(cleanKey)]; ok {
			if !assigned[canonical] {
				out[canonical] = normalizeFilterValue(filtersMap[k])
				assigned[canonical] = true
			}
			handled[k] = true
		}
	}

	// Stage 3: filter titles, exact dimension fields, and underscore-to-space aliases.
	var remainingKeys []string
	for _, k := range sortedKeys {
		if handled[k] {
			continue
		}
		cleanKey := stripWrappingTokens(k, true)
		lowerClean := strings.ToLower(cleanKey)
		if canonical, ok := filterNamesBySpaced[lowerClean]; ok {
			if !assigned[canonical] {
				out[canonical] = normalizeFilterValue(filtersMap[k])
				assigned[canonical] = true
			}
			handled[k] = true
			continue
		}
		if canonical, ok := filterNameByField[lowerClean]; ok {
			if !assigned[canonical] {
				out[canonical] = normalizeFilterValue(filtersMap[k])
				assigned[canonical] = true
			}
			handled[k] = true
			continue
		}
		spaced := strings.ReplaceAll(cleanKey, "_", " ")
		if canonical, ok := filterNamesBySpaced[strings.ToLower(spaced)]; ok {
			if !assigned[canonical] {
				out[canonical] = normalizeFilterValue(filtersMap[k])
				assigned[canonical] = true
			}
			handled[k] = true
			continue
		}
		remainingKeys = append(remainingKeys, k)
	}

	// Stage 4: normalize remaining underscored keys against known dashboard fields/views
	// without blindly rewriting unrecognized human filter names via underscore->dot heuristics.
	for _, origKey := range remainingKeys {
		origVal := filtersMap[origKey]
		cleanKey := stripWrappingTokens(origKey, true)
		cleanVal := normalizeFilterValue(origVal)

		normalized := lookercommon.NormalizeFilterKeys(map[string]any{origKey: origVal}, knownFields, viewHints...)
		resolvedKey := cleanKey
		resolvedVal := cleanVal
		for nk, nv := range normalized {
			lowerNK := strings.ToLower(nk)
			if canonical, ok := filterNameByField[lowerNK]; ok {
				if !assigned[canonical] {
					out[canonical] = nv
					assigned[canonical] = true
				}
				resolvedKey = ""
				break
			}
			if canonical, ok := filterNamesBySpaced[lowerNK]; ok {
				if !assigned[canonical] {
					out[canonical] = nv
					assigned[canonical] = true
				}
				resolvedKey = ""
				break
			}
			if knownFieldSet[lowerNK] {
				resolvedKey = nk
				resolvedVal = nv
				break
			}
			if dotIdx := strings.IndexByte(lowerNK, '.'); dotIdx > 0 && viewPrefixSet[lowerNK[:dotIdx]] {
				resolvedKey = nk
				resolvedVal = nv
				break
			}
		}
		if resolvedKey != "" && !assigned[resolvedKey] {
			out[resolvedKey] = resolvedVal
			assigned[resolvedKey] = true
		}
	}
	return out
}

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return nil, util.NewClientServerError("unable to get logger from ctx", http.StatusInternalServerError, err)
	}

	paramMap := params.AsMap()
	dashboardId, ok := paramMap["dashboard_id"].(string)
	dashboardId = strings.TrimSpace(dashboardId)
	if !ok {
		return nil, util.NewAgentError("dashboard_id parameter missing or invalid", nil)
	}
	if idErr := validateDashboardID(dashboardId); idErr != nil {
		return nil, util.NewAgentError(idErr.Error(), nil)
	}

	filtersMap := map[string]any{}
	if rawFilters, exists := paramMap["filters"]; exists && rawFilters != nil {
		filtersMap, ok = rawFilters.(map[string]any)
		if !ok {
			return nil, util.NewAgentError(fmt.Sprintf("'filters' must be a map, got %T", rawFilters), nil)
		}
	}

	sdk, err := source.GetLookerSDK(ctx, string(accessToken))
	if err != nil {
		return nil, util.NewClientServerError("error getting sdk", http.StatusInternalServerError, err)
	}

	var rawDashboard map[string]any
	err = sdk.AuthSession.Do(&rawDashboard, "GET", "/4.0", fmt.Sprintf("/dashboards/%s", url.PathEscape(dashboardId)), nil, nil, source.LookerApiSettings())
	if err != nil {
		return nil, lookercommon.ProcessLookerAPIError(err)
	}
	canonicalID, _ := rawDashboard["id"].(string)
	canonicalID = strings.TrimSpace(canonicalID)
	if len(rawDashboard) == 0 || canonicalID == "" {
		return nil, util.NewClientServerError("empty or invalid dashboard response from Looker", http.StatusInternalServerError, nil)
	}

	appState := lookercommon.FetchMcpAppState(ctx, sdk, source.LookerApiSettings())

	filtersMap = normalizeDashboardFilters(filtersMap, rawDashboard)

	dashTitle, _ := rawDashboard["title"].(string)
	var tileCount int
	if els, ok := rawDashboard["dashboard_elements"].([]any); ok {
		tileCount = len(els)
	}
	var filterCount int
	if flts, ok := rawDashboard["dashboard_filters"].([]any); ok {
		filterCount = len(flts)
	}

	dashboardPayload := PruneDashboardMap(rawDashboard)

	dashboardData := map[string]any{
		"dashboard": dashboardPayload,
		"filters":   filtersMap,
	}

	logger.DebugContext(ctx, "dashboardData prepared", "dashboard_id", canonicalID)

	resultPayload := map[string]any{
		"dashboardData": dashboardData,
		"dashboard_id":  canonicalID,
	}
	if appState != nil {
		resultPayload["app_state"] = appState
	}
	if _, tooLarge := lookercommon.ExceedsMCPPayloadLimit(resultPayload, lookercommon.MaxMCPPayloadBytes); tooLarge {
		errMsg := "This dashboard is too large to display here. Open it in Looker to view the full dashboard."
		tooLargeTitle := truncateRunes(dashTitle, 512)
		// Omit dashboardData so McpRenderDashboardApp enters the non-renderable
		// error state and shows the "Dashboard is too large to display" screen.
		tooLargePayload := map[string]any{
			"status":             "response_too_large",
			"dashboard_id":       canonicalID,
			"title":              tooLargeTitle,
			"response_too_large": true,
			"error":              errMsg,
		}
		if appState != nil {
			tooLargePayload["app_state"] = appState
			if _, stillTooLarge := lookercommon.ExceedsMCPPayloadLimit(tooLargePayload, lookercommon.MaxMCPPayloadBytes); stillTooLarge {
				delete(tooLargePayload, "app_state")
			}
		}
		tooLargeSummary := map[string]any{
			"dashboard_id":       canonicalID,
			"title":              tooLargeTitle,
			"tile_count":         tileCount,
			"filter_count":       filterCount,
			"status":             "response_too_large",
			"response_too_large": true,
			"error":              errMsg,
		}
		return tools.StructuredToolResult{
			Content:           tooLargeSummary,
			StructuredContent: tooLargePayload,
		}, nil
	}

	summary := map[string]any{
		"dashboard_id": canonicalID,
		"title":        dashTitle,
		"tile_count":   tileCount,
		"filter_count": filterCount,
		"status":       "rendered_in_ui",
	}
	if len(filtersMap) > 0 {
		summary["applied_filters"] = filtersMap
	}

	return tools.StructuredToolResult{
		Content:           summary,
		StructuredContent: resultPayload,
	}, nil
}

var prunedFilterFieldKeys = []string{
	"can",
	"sql",
	"sql_case",
	"drill_fields",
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
	"field_group_label",
	"field_group_variant",
	"permanent",
	"scope",
}

var prunedLookKeys = []string{
	"space",
	"folder",
	"user",
	"user_name",
	"user_id",
	"last_updater_id",
	"deleter_id",
	"public_slug",
	"public_url",
	"embed_url",
	"image_embed_url",
	"excel_file_url",
	"google_spreadsheet_formula",
}

func queryIdentityString(q map[string]any, key string) string {
	v, ok := q[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func sameQueryOrUnidentified(rmQuery, otherQuery map[string]any) bool {
	for _, key := range []string{"id", "client_id"} {
		rmID := queryIdentityString(rmQuery, key)
		otherID := queryIdentityString(otherQuery, key)
		if rmID != "" && otherID != "" && rmID != otherID {
			return false
		}
	}
	return true
}

func pruneQueryMap(qMap map[string]any) {
	if qMap == nil {
		return
	}
	delete(qMap, "filter_config")
	delete(qMap, "runtime")
	delete(qMap, "expanded_share_url")
	delete(qMap, "url")
	if vcMap, ok := qMap["vis_config"].(map[string]any); ok {
		delete(vcMap, "query_fields")
	}
}

// PruneDashboardMap strips bulky or sensitive unused Looker API metadata (such
// as explore UI filter_config blobs, expanded_share_url/url, LookML SQL
// definitions, drill_fields, LookML edit_uri paths, public Look export URLs,
// and duplicate nested query objects) in-place from a dashboard map so large
// multi-tile dashboards stay well within MCP host tool response limits while
// preserving dashboard-, element-, and query-level `can` permission maps needed
// by the UI (e.g. `can.show`, `can.explore`).
func PruneDashboardMap(dashMap map[string]any) map[string]any {
	if dashMap == nil {
		return nil
	}

	delete(dashMap, "edit_uri")
	delete(dashMap, "space")

	if elements, ok := dashMap["dashboard_elements"].([]any); ok {
		for _, rawEl := range elements {
			elMap, ok := rawEl.(map[string]any)
			if !ok {
				continue
			}

			delete(elMap, "edit_uri")

			var rmQuery map[string]any
			var hasNonEmptyRMQuery bool
			if rmMap, ok := elMap["result_maker"].(map[string]any); ok {
				rmVisCfg, _ := rmMap["vis_config"].(map[string]any)
				if rmVisCfg != nil {
					delete(rmVisCfg, "query_fields")
				}
				if q, ok := rmMap["query"].(map[string]any); ok {
					rmQuery = q
					pruneQueryMap(rmQuery)
					if len(rmVisCfg) > 0 {
						delete(rmQuery, "vis_config")
					}
					if len(rmQuery) > 0 {
						hasNonEmptyRMQuery = true
						if elQuery, ok := elMap["query"].(map[string]any); ok && sameQueryOrUnidentified(rmQuery, elQuery) {
							delete(elMap, "query")
						}
					}
				}
			}
			if elQuery, ok := elMap["query"].(map[string]any); ok {
				pruneQueryMap(elQuery)
			}
			if lookMap, ok := elMap["look"].(map[string]any); ok {
				for _, lookKey := range prunedLookKeys {
					delete(lookMap, lookKey)
				}
				if lookQuery, ok := lookMap["query"].(map[string]any); ok {
					if hasNonEmptyRMQuery && sameQueryOrUnidentified(rmQuery, lookQuery) {
						delete(lookMap, "query")
					} else {
						pruneQueryMap(lookQuery)
					}
				}
			}
		}
	}

	if filters, ok := dashMap["dashboard_filters"].([]any); ok {
		for _, rawFilter := range filters {
			fMap, ok := rawFilter.(map[string]any)
			if !ok {
				continue
			}
			delete(fMap, "can")
			if fieldMap, ok := fMap["field"].(map[string]any); ok {
				for _, fieldKey := range prunedFilterFieldKeys {
					delete(fieldMap, fieldKey)
				}
			}
		}
	}

	if layouts, ok := dashMap["dashboard_layouts"].([]any); ok {
		for _, rawLayout := range layouts {
			lMap, ok := rawLayout.(map[string]any)
			if !ok {
				continue
			}
			delete(lMap, "can")
			if comps, ok := lMap["dashboard_layout_components"].([]any); ok {
				for _, rawComp := range comps {
					if cMap, ok := rawComp.(map[string]any); ok {
						delete(cMap, "can")
					}
				}
			}
		}
	}

	return dashMap
}

func (t Tool) RequiresClientAuthorization(source sources.Source) (bool, error) {
	s, ok := source.(compatibleSource)
	if !ok {
		return false, fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return s.UseClientAuthorization(), nil
}

func (t Tool) GetAuthTokenHeaderName(source sources.Source) (string, error) {
	s, ok := source.(compatibleSource)
	if !ok {
		return "", fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return s.GetAuthTokenHeaderName(), nil
}
