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

package firestorequery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"

	firestoreapi "cloud.google.com/go/firestore"
	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	fsUtil "github.com/googleapis/mcp-toolbox/internal/tools/firestore/util"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

// Constants for tool configuration
const (
	resourceType = "firestore-query"
	defaultLimit = 100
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

// compatibleSource defines the interface for sources that can provide a Firestore client
type compatibleSource interface {
	FirestoreClient() *firestoreapi.Client
	BuildQuery(string, firestoreapi.EntityFilter, []string, string, firestoreapi.Direction, int, bool) (*firestoreapi.Query, error)
	ExecuteQuery(context.Context, *firestoreapi.Query, bool) (any, error)
}

// Config represents the configuration for the Firestore query tool
type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`

	// Template fields
	CollectionPath string         `yaml:"collectionPath" validate:"required"`
	Filters        string         `yaml:"filters"`      // JSON string template
	Select         []string       `yaml:"select"`       // Fields to select
	OrderBy        map[string]any `yaml:"orderBy"`      // Order by configuration
	Limit          string         `yaml:"limit"`        // Limit template (can be a number or template)
	AnalyzeQuery   bool           `yaml:"analyzeQuery"` // Analyze query (boolean, not parameterizable)

	// Parameters for template substitution
	Parameters parameters.Parameters `yaml:"parameters"`
}

// validate interface
var _ tools.ToolConfig = Config{}

// ToolConfigType returns the type of tool configuration
func (cfg Config) ToolConfigType() string {
	return resourceType
}

// GetSourceName returns the name of the source the tool is configured to use.
func (cfg Config) GetSourceName() string {
	return cfg.Source
}

// Initialize creates a new Tool instance from the configuration
func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}

	// Set default limit if not specified
	if cfg.Limit == "" {
		cfg.Limit = fmt.Sprintf("%d", defaultLimit)
	}

	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewReadOnlyAnnotations),
			tools.Manifest{Description: cfg.Description, Parameters: cfg.Parameters.Manifest(), AuthRequired: cfg.AuthRequired},
			cfg.Parameters,
		),
	}, nil
}

// validate interface
var _ tools.Tool = Tool{}

// Tool represents the Firestore query tool
type Tool struct {
	tools.BaseTool[Config]
}

func (t Tool) ToConfig() tools.ToolConfig {
	return t.Cfg
}

func (t Tool) ValidateSource(source sources.Source) error {
	_, ok := source.(compatibleSource)
	if !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return nil
}

// OrderByConfig represents ordering configuration
type OrderByConfig struct {
	Field     string `json:"field"`
	Direction string `json:"direction"`
}

// GetDirection returns the Firestore direction constant
func (o *OrderByConfig) GetDirection() firestoreapi.Direction {
	if strings.EqualFold(o.Direction, "DESCENDING") || strings.EqualFold(o.Direction, "DESC") {
		return firestoreapi.Desc
	}
	return firestoreapi.Asc
}

// SimplifiedFilter represents the simplified filter format
type SimplifiedFilter struct {
	And   []SimplifiedFilter `json:"and,omitempty"`
	Or    []SimplifiedFilter `json:"or,omitempty"`
	Field string             `json:"field,omitempty"`
	Op    string             `json:"op,omitempty"`
	Value interface{}        `json:"value,omitempty"`
}

// Firestore operators
var validOperators = map[string]bool{
	"<":                  true,
	"<=":                 true,
	">":                  true,
	">=":                 true,
	"==":                 true,
	"!=":                 true,
	"array-contains":     true,
	"array-contains-any": true,
	"in":                 true,
	"not-in":             true,
}

// Invoke executes the Firestore query based on the provided parameters
func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	paramsMap := params.AsMap()
	// Process collection path with template substitution
	collectionPath, err := parameters.PopulateTemplate("collectionPath", t.Cfg.CollectionPath, paramsMap)
	if err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("failed to process collection path: %v", err), err)
	}
	// Reject absolute or malformed collection paths, matching the validation
	// applied by the other Firestore collection-path tools.
	if err := fsUtil.ValidateCollectionPath(collectionPath); err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("invalid collection path: %v", err), err)
	}

	var filter firestoreapi.EntityFilter
	// Process and apply filters if template is provided
	if t.Cfg.Filters != "" {
		// Apply template substitution to filters, JSON-escaping actions inside quoted strings
		filtersJSON, err := populateFiltersTemplate(t.Cfg.Filters, paramsMap)
		if err != nil {
			return nil, util.NewAgentError(fmt.Sprintf("failed to process filters template: %v", err), err)
		}

		// Parse the simplified filter format
		var simplifiedFilter SimplifiedFilter
		if err := json.Unmarshal([]byte(filtersJSON), &simplifiedFilter); err != nil {
			return nil, util.NewAgentError(fmt.Sprintf("failed to parse filters: %v", err), err)
		}

		// Convert simplified filter to Firestore filter
		filter, err = t.convertToFirestoreFilter(source, simplifiedFilter)
		if err != nil {
			return nil, util.NewAgentError(fmt.Sprintf("invalid filter: %v", err), err)
		}
	}
	// Process and apply ordering
	orderBy, err := t.getOrderBy(paramsMap)
	if err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("failed to process order by: %v", err), err)
	}
	// Process select fields
	selectFields, err := t.processSelectFields(paramsMap)
	if err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("failed to process select fields: %v", err), err)
	}
	// Process and apply limit
	limit, err := t.getLimit(paramsMap)
	if err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("failed to process limit: %v", err), err)
	}

	// prevent panic when accessing orderBy incase it is nil
	var orderByField string
	var orderByDirection firestoreapi.Direction
	if orderBy != nil {
		orderByField = orderBy.Field
		orderByDirection = orderBy.GetDirection()
	}

	// Build the query
	query, err := source.BuildQuery(collectionPath, filter, selectFields, orderByField, orderByDirection, limit, t.Cfg.AnalyzeQuery)
	if err != nil {
		return nil, util.ProcessGcpError(err)
	}
	// Execute the query and return results
	resp, err := source.ExecuteQuery(ctx, query, t.Cfg.AnalyzeQuery)
	if err != nil {
		return nil, util.ProcessGcpError(err)
	}
	return resp, nil
}

// convertToFirestoreFilter converts simplified filter format to Firestore EntityFilter.
// It fails closed on malformed, ambiguous, or incomplete filter conditions rather than
// silently dropping them.
func (t Tool) convertToFirestoreFilter(source compatibleSource, filter SimplifiedFilter) (firestoreapi.EntityFilter, error) {
	hasAnd := filter.And != nil
	hasOr := filter.Or != nil
	hasLeaf := filter.Field != "" || filter.Op != "" || filter.Value != nil

	kindCount := 0
	if hasAnd {
		kindCount++
	}
	if hasOr {
		kindCount++
	}
	if hasLeaf {
		kindCount++
	}
	if kindCount == 0 {
		return nil, fmt.Errorf("filter must specify 'and', 'or', or a field condition")
	}
	if kindCount > 1 {
		return nil, fmt.Errorf("filter cannot combine 'and', 'or', and field condition fields")
	}

	// Handle AND filters
	if hasAnd {
		if len(filter.And) == 0 {
			return nil, fmt.Errorf("filter 'and' must contain at least one condition")
		}
		filters := make([]firestoreapi.EntityFilter, 0, len(filter.And))
		for _, f := range filter.And {
			converted, err := t.convertToFirestoreFilter(source, f)
			if err != nil {
				return nil, err
			}
			filters = append(filters, converted)
		}
		return firestoreapi.AndFilter{Filters: filters}, nil
	}

	// Handle OR filters
	if hasOr {
		if len(filter.Or) == 0 {
			return nil, fmt.Errorf("filter 'or' must contain at least one condition")
		}
		filters := make([]firestoreapi.EntityFilter, 0, len(filter.Or))
		for _, f := range filter.Or {
			converted, err := t.convertToFirestoreFilter(source, f)
			if err != nil {
				return nil, err
			}
			filters = append(filters, converted)
		}
		return firestoreapi.OrFilter{Filters: filters}, nil
	}

	// Handle simple property filter
	if filter.Field == "" {
		return nil, fmt.Errorf("filter is missing required 'field'")
	}
	if filter.Op == "" {
		return nil, fmt.Errorf("filter for field %q is missing required 'op'", filter.Field)
	}
	if !validOperators[filter.Op] {
		return nil, fmt.Errorf("unsupported filter operator %q for field %q", filter.Op, filter.Field)
	}
	if filter.Value == nil {
		return nil, fmt.Errorf("filter for field %q is missing required 'value'", filter.Field)
	}

	// Convert the value using the Firestore native JSON converter
	convertedValue, err := fsUtil.JSONToFirestoreValue(filter.Value, source.FirestoreClient())
	if err != nil {
		// If conversion fails, use the original value
		convertedValue = filter.Value
	}

	return firestoreapi.PropertyFilter{
		Path:     filter.Field,
		Operator: filter.Op,
		Value:    convertedValue,
	}, nil
}

// processSelectFields processes the select fields with parameter substitution
func (t Tool) processSelectFields(params map[string]any) ([]string, error) {
	var selectFields []string

	// Process configured select fields with template substitution
	for _, field := range t.Cfg.Select {
		// Check if it's a template
		if strings.Contains(field, "{{") {
			processed, err := parameters.PopulateTemplate("selectField", field, params)
			if err != nil {
				return nil, err
			}
			if processed != "" {
				// The processed field might be an array format [a b c] or a single value
				trimmedProcessed := strings.TrimSpace(processed)

				// Check if it's in array format [a b c]
				if strings.HasPrefix(trimmedProcessed, "[") && strings.HasSuffix(trimmedProcessed, "]") {
					// Remove brackets and split by spaces
					arrayContent := strings.TrimPrefix(trimmedProcessed, "[")
					arrayContent = strings.TrimSuffix(arrayContent, "]")
					fields := strings.Fields(arrayContent) // Fields splits by any whitespace
					for _, f := range fields {
						if f != "" {
							selectFields = append(selectFields, f)
						}
					}
				} else {
					selectFields = append(selectFields, processed)
				}
			}
		} else {
			selectFields = append(selectFields, field)
		}
	}

	return selectFields, nil
}

// getOrderBy processes the orderBy configuration with parameter substitution
func (t Tool) getOrderBy(params map[string]any) (*OrderByConfig, error) {
	if t.Cfg.OrderBy == nil {
		return nil, nil
	}

	orderBy := &OrderByConfig{}

	// Process field
	field, err := t.getOrderByForKey("field", params)
	if err != nil {
		return nil, err
	}
	orderBy.Field = field

	// Process direction
	direction, err := t.getOrderByForKey("direction", params)
	if err != nil {
		return nil, err
	}
	orderBy.Direction = direction

	if orderBy.Field == "" {
		return nil, nil
	}

	return orderBy, nil
}

func (t Tool) getOrderByForKey(key string, params map[string]any) (string, error) {
	value, ok := t.Cfg.OrderBy[key].(string)
	if !ok {
		return "", nil
	}

	processedValue, err := parameters.PopulateTemplate(fmt.Sprintf("orderBy%s", key), value, params)
	if err != nil {
		return "", err
	}

	return processedValue, nil
}

// processLimit processes the limit field with parameter substitution
func (t Tool) getLimit(params map[string]any) (int, error) {
	limit := defaultLimit
	if t.Cfg.Limit != "" {
		processedValue, err := parameters.PopulateTemplate("limit", t.Cfg.Limit, params)
		if err != nil {
			return 0, err
		}

		// Try to parse as integer
		if processedValue != "" {
			parsedLimit, err := strconv.Atoi(processedValue)
			if err != nil {
				return 0, err
			}
			limit = parsedLimit
		}
	}
	return limit, nil
}

// populateFiltersTemplate evaluates the filters text/template after rewriting
// output actions that sit inside JSON string literals to pass through
// __jsonEscape, preventing unescaped JSON breakout from quoted strings, map
// keys, or nested values. Unquoted actions (such as raw JSON fragments or
// explicit {{json .param}} calls) are left untouched.
func populateFiltersTemplate(templateString string, data map[string]any) (string, error) {
	tmpl := template.New("filters").Funcs(template.FuncMap{
		"json":         convertParamToJSON,
		"__jsonEscape": jsonEscapeValue,
	})

	parsedTmpl, err := tmpl.Parse(templateString)
	if err != nil {
		return "", fmt.Errorf("error parsing template 'filters': %w", err)
	}

	visited := make(map[*parse.Tree]bool)
	if parsedTmpl.Tree != nil && parsedTmpl.Root != nil {
		visited[parsedTmpl.Tree] = true
		wrapActionsWithJSONEscape(parsedTmpl, parsedTmpl.Root, false, visited)
	}
	for _, sub := range parsedTmpl.Templates() {
		if sub.Tree != nil && sub.Root != nil && !visited[sub.Tree] {
			visited[sub.Tree] = true
			wrapActionsWithJSONEscape(parsedTmpl, sub.Root, false, visited)
		}
	}

	var result bytes.Buffer
	if err := parsedTmpl.Execute(&result, data); err != nil {
		return "", fmt.Errorf("error executing template 'filters': %w", err)
	}
	return result.String(), nil
}

func convertParamToJSON(param any) (string, error) {
	jsonData, err := json.Marshal(param)
	if err != nil {
		return "", fmt.Errorf("failed to marshal param to JSON: %w", err)
	}
	return string(jsonData), nil
}

// scanJSONStringState advances JSON double-quoted string state across literal
// template text, respecting backslash escapes inside strings.
func scanJSONStringState(text []byte, inString bool) bool {
	for i := 0; i < len(text); i++ {
		if inString && text[i] == '\\' {
			i++
			continue
		}
		if text[i] == '"' {
			inString = !inString
		}
	}
	return inString
}

func wrapActionsWithJSONEscape(root *template.Template, node parse.Node, inString bool, visited map[*parse.Tree]bool) bool {
	if node == nil {
		return inString
	}
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return inString
		}
		for _, child := range n.Nodes {
			inString = wrapActionsWithJSONEscape(root, child, inString, visited)
		}
		return inString
	case *parse.TextNode:
		return scanJSONStringState(n.Text, inString)
	case *parse.ActionNode:
		if !inString || n == nil || n.Pipe == nil || len(n.Pipe.Decl) > 0 || len(n.Pipe.Cmds) == 0 {
			return inString
		}
		lastCmd := n.Pipe.Cmds[len(n.Pipe.Cmds)-1]
		if lastCmd != nil && len(lastCmd.Args) > 0 {
			if ident, ok := lastCmd.Args[0].(*parse.IdentifierNode); ok && (ident.Ident == "json" || ident.Ident == "__jsonEscape") {
				return inString
			}
		}
		n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{
			NodeType: parse.NodeCommand,
			Pos:      n.Pipe.Pos,
			Args:     []parse.Node{parse.NewIdentifier("__jsonEscape")},
		})
		return inString
	case *parse.IfNode:
		if n == nil {
			return inString
		}
		return wrapBranchWithJSONEscape(root, n.List, n.ElseList, inString, visited)
	case *parse.RangeNode:
		if n == nil {
			return inString
		}
		return wrapBranchWithJSONEscape(root, n.List, n.ElseList, inString, visited)
	case *parse.WithNode:
		if n == nil {
			return inString
		}
		return wrapBranchWithJSONEscape(root, n.List, n.ElseList, inString, visited)
	case *parse.TemplateNode:
		if n == nil || root == nil {
			return inString
		}
		if sub := root.Lookup(n.Name); sub != nil && sub.Tree != nil && sub.Root != nil && !visited[sub.Tree] {
			visited[sub.Tree] = true
			return wrapActionsWithJSONEscape(root, sub.Root, inString, visited)
		}
		return inString
	}
	return inString
}

func wrapBranchWithJSONEscape(root *template.Template, list, elseList *parse.ListNode, inString bool, visited map[*parse.Tree]bool) bool {
	listOut := wrapActionsWithJSONEscape(root, list, inString, visited)
	if elseList != nil {
		wrapActionsWithJSONEscape(root, elseList, inString, visited)
	}
	return listOut
}

func jsonEscapeString(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return ""
	}
	return string(b[1 : len(b)-1])
}

func jsonEscapeValue(v any) string {
	switch val := v.(type) {
	case nil:
		return "<no value>"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, bool:
		return fmt.Sprint(val)
	case string:
		return jsonEscapeString(val)
	default:
		return jsonEscapeString(fmt.Sprint(val))
	}
}
