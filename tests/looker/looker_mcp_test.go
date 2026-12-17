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

package looker

import (
	"context"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestLookerMCPListTools(t *testing.T) {
	sourceConfig := getLookerVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	toolsFile := getLookerToolsConfig(sourceConfig)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	expectedTools := []tests.MCPToolManifest{
		{
			Name:        "get_models",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"show_selfservice_models": map[string]any{
						"type":        "boolean",
						"description": "Whether to include Looker self-service models (such as models created from CSV/Excel uploads, Google Sheets, database tables, or Visual Modeling). Defaults to false.",
						"default":     false,
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "get_explores",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explores.",
					},
				},
				"required": []any{"model"},
			},
		},
		{
			Name:        "get_explore",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to get metadata for.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
				},
				"required": []any{"model", "explore"},
			},
		},
		{
			Name:        "get_dimensions",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore containing the fields.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
				},
				"required": []any{"model", "explore"},
			},
		},
		{
			Name:        "get_field_value_suggestions",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore containing the fields.",
					},
					"field": map[string]any{
						"type":        "string",
						"description": "The name of the field to get suggestions for.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "Optional filters to enable conditional suggestions (restricting suggestions based on other field values).",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
					"term": map[string]any{
						"type":        "string",
						"description": "Optional search term pattern.",
					},
				},
				"required": []any{"model", "explore", "field"},
			},
		},
		{
			Name:        "get_measures",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore containing the fields.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
				},
				"required": []any{"model", "explore"},
			},
		},
		{
			Name:        "get_filters",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore containing the fields.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
				},
				"required": []any{"model", "explore"},
			},
		},
		{
			Name:        "get_parameters",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore containing the fields.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
				},
				"required": []any{"model", "explore"},
			},
		},
		{
			Name:        "query",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried (required if query_id is not provided).",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved (required if query_id is not provided).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"generate_drill_links": map[string]any{
						"type":        "boolean",
						"description": "Optional flag indicating whether to generate drill links in the query result.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore (required if query_id is not provided).",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"query_id": map[string]any{
						"type":        "string",
						"description": "Optional unique identifier (numeric ID or slug) of a saved Looker query to run. If provided, model, explore, and fields are not required.",
					},
					"result_format": map[string]any{
						"type":        "string",
						"description": "The output format: 'json' (raw row array) or 'json_detail' (includes fields, pivots, and data). Default is 'json'.",
						"default":     "json",
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
					"vis_config": map[string]any{
						"type":        "string",
						"description": "Optional visualization configuration JSON string to associate with the query response.",
						"default":     "",
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "query_sql",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried.",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved.",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
				},
				"required": []any{"model", "explore", "fields"},
			},
		},
		{
			Name:        "query_url",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried.",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved.",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
					"vis_config": map[string]any{
						"type":                 "object",
						"description":          "The visualization config for the query",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
				},
				"required": []any{"model", "explore", "fields"},
			},
		},
		{
			Name:        "get_looks",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"desc": map[string]any{
						"type":        "string",
						"description": "The description of the look.",
						"default":     "",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The number of looks to fetch. Default 100",
						"default":     float64(100),
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "The number of looks to skip before fetching. Default 0",
						"default":     float64(0),
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the look.",
						"default":     "",
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "make_look",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"description": map[string]any{
						"type":        "string",
						"description": "The description of the Look",
						"default":     "",
					},
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried.",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved.",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"folder": map[string]any{
						"type":        "string",
						"description": "The folder id where the Look will be created. Leave blank to use the user's personal folder",
						"default":     "",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore.",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the Look",
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
					"vis_config": map[string]any{
						"type":                 "object",
						"description":          "The visualization config for the query",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
				},
				"required": []any{"model", "explore", "fields", "title"},
			},
		},
		{
			Name:        "get_dashboards",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"desc": map[string]any{
						"type":        "string",
						"description": "The description of the dashboard.",
						"default":     "",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The number of dashboards to fetch. Default 100",
						"default":     float64(100),
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "The number of dashboards to skip before fetching. Default 0",
						"default":     float64(0),
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the dashboard.",
						"default":     "",
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "run_dashboard",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The id of the dashboard to run.",
					},
				},
				"required": []any{"dashboard_id"},
			},
		},
		{
			Name:        "make_dashboard",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"description": map[string]any{
						"type":        "string",
						"description": "The description of the Dashboard",
						"default":     "",
					},
					"folder": map[string]any{
						"type":        "string",
						"description": "The folder id where the Dashboard will be created. Leave blank to use the user's personal folder",
						"default":     "",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the Dashboard",
					},
				},
				"required": []any{"title"},
			},
		},
		{
			Name:        "import_dashboard_from_lookml",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"folder": map[string]any{
						"type":        "string",
						"description": "The folder id where the Dashboard will be created. Leave blank to use the user's personal folder",
						"default":     "",
					},
					"lookml": map[string]any{
						"type":        "string",
						"description": "The LookML YAML definition of the dashboard to import",
					},
				},
				"required": []any{"lookml"},
			},
		},
		{
			Name:        "add_dashboard_filter",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"allow_multiple_values": map[string]any{
						"type":        "boolean",
						"description": "The Dashboard Filter should allow multiple values (default true)",
						"default":     true,
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The id of the dashboard where this filter will exist",
					},
					"default_value": map[string]any{
						"type":        "string",
						"description": "The default_value of the Dashboard Filter (optional)",
					},
					"dimension": map[string]any{
						"type":        "string",
						"description": "The dimension of a field type Dashboard Filter (required if type field)",
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore of a field type Dashboard Filter (required if type field)",
					},
					"filter_type": map[string]any{
						"type":        "string",
						"description": "The filter_type of the Dashboard Filter: date_filter, number_filter, string_filter, field_filter (default field_filter)",
						"default":     "field_filter",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model of a field type Dashboard Filter (required if type field)",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "The name of the Dashboard Filter",
					},
					"required": map[string]any{
						"type":        "boolean",
						"description": "The Dashboard Filter is required to run dashboard (default false)",
						"default":     false,
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the Dashboard Filter",
					},
				},
				"required": []any{"dashboard_id", "name", "title"},
			},
		},
		{
			Name:        "add_dashboard_element",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"body_text": map[string]any{
						"type":        "string",
						"description": "The text, Markdown, HTML, or Slate JSON body content for 'text' tiles.",
					},
					"dashboard_filters": map[string]any{
						"type":        "array",
						"description": "An array of dashboard filters like [{\"dashboard_filter_name\": \"name\", \"field\": \"view_name.field_name\"}, ...]",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dashboard filter like {\"dashboard_filter_name\": \"name\", \"field\": \"view_name.field_name\"}",
							"additionalProperties": true,
						},
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The id of the dashboard where this tile will exist",
					},
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried (required if type is 'vis' or 'data').",
					},
					"extension_id": map[string]any{
						"type":        "string",
						"description": "The ID of the extension (e.g. 'db::<id>' from create_data_app_extension or 'app::<id>' from LookML extensions) for 'extension' tiles. For extension tiles, query fields (model, explore, fields) should be omitted as the extension manages its own queries via the Looker SDK.",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved (required if type is 'vis' or 'data').",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore (required if type is 'vis' or 'data').",
					},
					"note_display": map[string]any{
						"type":        "string",
						"description": "Where the note appears on the tile: 'above', 'below', or 'hover'.",
					},
					"note_state": map[string]any{
						"type":        "string",
						"description": "The display state of the note: 'expanded' or 'collapsed'.",
					},
					"note_text": map[string]any{
						"type":        "string",
						"description": "The note text attached to the tile.",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"refresh_interval": map[string]any{
						"type":        "string",
						"description": "The auto-refresh interval for the tile.",
					},
					"rich_content_json": map[string]any{
						"type":        "string",
						"description": "A JSON string containing properties for rich text (Slate) elements (e.g. '{\"format\":\"slate\"}').",
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"subtitle_text": map[string]any{
						"type":        "string",
						"description": "The subtitle text displayed below the title.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The title of the Dashboard Element",
						"default":     "",
					},
					"title_hidden": map[string]any{
						"type":        "boolean",
						"description": "Whether to hide the tile title.",
					},
					"title_text": map[string]any{
						"type":        "string",
						"description": "The title text for 'text' tiles.",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "The type of dashboard element: 'vis' (visualization), 'data' (data table), 'text' (text/markdown tile), or 'extension' (extension/data app tile). Note that 'extension' is automatically inferred when extension_id is provided.",
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
					"vis_config": map[string]any{
						"type":                 "object",
						"description":          "The visualization config for the query",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
				},
				"required": []any{"dashboard_id"},
			},
		},
		{
			Name:        "conversational_analytics",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"explore_references": map[string]any{
						"type":        "array",
						"description": "An Array of at least one and up to 5 explore references like [{'model': 'MODEL_NAME', 'explore': 'EXPLORE_NAME'}]",
						"items": map[string]any{
							"type":                 "object",
							"description":          "An explore reference like {'model': 'MODEL_NAME', 'explore': 'EXPLORE_NAME'}",
							"additionalProperties": true,
						},
					},
					"user_query_with_context": map[string]any{
						"type":        "string",
						"description": "The user's question, potentially including conversation history and system instructions for context.",
					},
				},
				"required": []any{"user_query_with_context", "explore_references"},
			},
		},
		{
			Name:        "health_pulse",
			Description: "Checks the health of a Looker instance by running a series of checks on the system.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"description": "The health check to run. Can be either: `check_db_connections`, `check_dashboard_performance`,`check_dashboard_errors`,`check_explore_performance`,`check_schedule_failures`, or `check_legacy_features`",
					},
				},
				"required": []any{"action"},
			},
		},
		{
			Name:        "health_analyze",
			Description: "Provides analysis of a Looker instance's projects, models, or explores.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"description": "The analysis to run. Can be 'projects', 'models', or 'explores'.",
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The Looker explore to analyze (optional).",
					},
					"min_queries": map[string]any{
						"type":        "integer",
						"description": "The minimum number of queries for a model or explore to be considered used.",
						"default":     float64(0),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The Looker model to analyze (optional).",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "The Looker project to analyze (optional).",
					},
					"timeframe": map[string]any{
						"type":        "integer",
						"description": "The timeframe in days to analyze.",
						"default":     float64(90),
					},
				},
				"required": []any{"action"},
			},
		},
		{
			Name:        "health_vacuum",
			Description: "Vacuums unused content from a Looker instance.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"description": "The vacuum action to run. Can be 'models', or 'explores'.",
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The Looker explore to vacuum (optional).",
						"default":     "",
					},
					"min_queries": map[string]any{
						"type":        "integer",
						"description": "The minimum number of queries for a model or explore to be considered used.",
						"default":     float64(1),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The Looker model to vacuum (optional).",
						"default":     "",
					},
					"project": map[string]any{
						"type":        "string",
						"description": "The Looker project to vacuum (optional).",
						"default":     "",
					},
					"timeframe": map[string]any{
						"type":        "integer",
						"description": "The timeframe in days to analyze.",
						"default":     float64(90),
					},
				},
				"required": []any{"action"},
			},
		},
		{
			Name:        "dev_mode",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"devMode": map[string]any{
						"type":        "boolean",
						"description": "Whether to set Dev Mode.",
						"default":     true,
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "get_projects",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []any{},
			},
		},
		{
			Name:        "get_project_files",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project containing the files",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "get_project_file",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path": map[string]any{
						"type":        "string",
						"description": "The path of the file within the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project containing the files",
					},
				},
				"required": []any{"project_id", "file_path"},
			},
		},
		{
			Name:        "create_project_file",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_content": map[string]any{
						"type":        "string",
						"description": "The content of the file",
					},
					"file_path": map[string]any{
						"type":        "string",
						"description": "The path of the file within the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project containing the files",
					},
				},
				"required": []any{"project_id", "file_path", "file_content"},
			},
		},
		{
			Name:        "update_project_file",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_content": map[string]any{
						"type":        "string",
						"description": "The content of the file",
					},
					"file_path": map[string]any{
						"type":        "string",
						"description": "The path of the file within the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project containing the files",
					},
				},
				"required": []any{"project_id", "file_path", "file_content"},
			},
		},
		{
			Name:        "delete_project_file",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_path": map[string]any{
						"type":        "string",
						"description": "The path of the file within the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project containing the files",
					},
				},
				"required": []any{"project_id", "file_path"},
			},
		},
		{
			Name:        "get_project_directories",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "create_project_directory",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"directory_path": map[string]any{
						"type":        "string",
						"description": "The path to create in the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project",
					},
				},
				"required": []any{"project_id", "directory_path"},
			},
		},
		{
			Name:        "delete_project_directory",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"directory_path": map[string]any{
						"type":        "string",
						"description": "The path to delete in the project",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project",
					},
				},
				"required": []any{"project_id", "directory_path"},
			},
		},
		{
			Name:        "validate_project",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project to validate",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "generate_embed_url",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "The ID of the content to embed.",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "Type of Looker content to embed (e.g. dashboards, looks, query-visualizations, or explores).",
					},
				},
				"required": []any{"type", "id"},
			},
		},
		{
			Name:        "get_connections",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []any{},
			},
		},
		{
			Name:        "get_connection_schemas",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conn": map[string]any{
						"type":        "string",
						"description": "The connection containing the schemas.",
					},
					"db": map[string]any{
						"type":        "string",
						"description": "The optional database to search",
					},
				},
				"required": []any{"conn"},
			},
		},
		{
			Name:        "get_connection_databases",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conn": map[string]any{
						"type":        "string",
						"description": "The connection containing the databases.",
					},
				},
				"required": []any{"conn"},
			},
		},
		{
			Name:        "get_connection_tables",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conn": map[string]any{
						"type":        "string",
						"description": "The connection containing the tables.",
					},
					"db": map[string]any{
						"type":        "string",
						"description": "The optional database to search",
					},
					"schema": map[string]any{
						"type":        "string",
						"description": "The schema containing the tables.",
					},
				},
				"required": []any{"conn", "schema"},
			},
		},
		{
			Name:        "get_connection_table_columns",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conn": map[string]any{
						"type":        "string",
						"description": "The connection containing the tables.",
					},
					"db": map[string]any{
						"type":        "string",
						"description": "The optional database to search",
					},
					"schema": map[string]any{
						"type":        "string",
						"description": "The schema containing the tables.",
					},
					"tables": map[string]any{
						"type":        "string",
						"description": "A comma separated list of tables containing the columns.",
					},
				},
				"required": []any{"conn", "schema", "tables"},
			},
		},
		{
			Name:        "get_lookml_tests",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_id": map[string]any{
						"type":        "string",
						"description": "Optional ID of the file to filter tests by. This must be the complete file path from the project root (e.g., 'models/my_model.model.lkml').",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The unique ID of the LookML project.",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "run_lookml_tests",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file_id": map[string]any{
						"type":        "string",
						"description": "Optional id of the file to run tests for.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "Optional name of the model to run tests for.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project to run LookML tests for.",
					},
					"test": map[string]any{
						"type":        "string",
						"description": "Optional name of the test to run.",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "create_view_from_table",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"connection": map[string]any{
						"type":        "string",
						"description": "The database connection name.",
					},
					"database": map[string]any{
						"type":        "string",
						"description": "The BigQuery project or database where the target table resides. May be required even when using the connection's default database.",
						"default":     "",
					},
					"folder_name": map[string]any{
						"type":        "string",
						"description": "The folder to place the view files in (e.g., 'views').",
						"default":     "views",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The id of the project to create the view in.",
					},
					"tables": map[string]any{
						"type":        "array",
						"description": "The tables to generate views for.\n\t\tEach item must be a map with:\n\t\t- schema (string, optional)\n\t\t- table_name (string, required)\n\t\t- primary_key (string, optional)\n\t\t- base_view (boolean, optional)\n\t\t- columns (array of objects, optional): Each object must have 'column_name' (string).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "Table definition.",
							"additionalProperties": true,
						},
					},
				},
				"required": []any{"project_id", "connection", "tables"},
			},
		},
		{
			Name:        "list_git_branches",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{
						"type":        "string",
						"description": "The project_id",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "get_git_branch",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{
						"type":        "string",
						"description": "The project_id",
					},
				},
				"required": []any{"project_id"},
			},
		},
		{
			Name:        "create_git_branch",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"branch": map[string]any{
						"type":        "string",
						"description": "The git branch to create",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The project_id",
					},
					"ref": map[string]any{
						"type":        "string",
						"description": "The ref to use as the start of a new branch. Defaults to HEAD of current branch if not specified.",
						"default":     "",
					},
				},
				"required": []any{"project_id", "branch"},
			},
		},
		{
			Name:        "switch_git_branch",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"branch": map[string]any{
						"type":        "string",
						"description": "The git branch to switch to",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The project_id",
					},
					"ref": map[string]any{
						"type":        "string",
						"description": "The ref to switch the branch to using `reset --hard`.",
						"default":     "",
					},
				},
				"required": []any{"project_id", "branch"},
			},
		},
		{
			Name:        "delete_git_branch",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"branch": map[string]any{
						"type":        "string",
						"description": "The git branch to delete",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "The project_id",
					},
				},
				"required": []any{"project_id", "branch"},
			},
		},
		{
			Name:        "list_agents",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
				"required":   []any{},
			},
		},
		{
			Name:        "get_agent",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent_id": map[string]any{
						"type":        "string",
						"description": "The ID of the agent.",
						"default":     "",
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "create_agent",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code_interpreter": map[string]any{
						"type":        "boolean",
						"description": "Optional. Enables Code Interpreter for this Agent.",
						"default":     false,
					},
					"description": map[string]any{
						"type":        "string",
						"description": "The description of the agent.",
						"default":     "",
					},
					"instructions": map[string]any{
						"type":        "string",
						"description": "The instructions (system prompt) for the agent.",
						"default":     "",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "The name of the agent.",
						"default":     "",
					},
					"sources": map[string]any{
						"type":        "array",
						"description": "Optional. A list of JSON-encoded data sources for the agent (e.g., [{\"model\": \"my_model\", \"explore\": \"my_explore\"}]).",
						"items": map[string]any{
							"type":        "object",
							"description": "A JSON-encoded source object with 'model' and 'explore' keys.",
							"additionalProperties": map[string]any{
								"type": "string",
							},
						},
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "update_agent",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent_id": map[string]any{
						"type":        "string",
						"description": "The ID of the agent.",
						"default":     "",
					},
					"code_interpreter": map[string]any{
						"type":        "boolean",
						"description": "Optional. Enables Code Interpreter for this Agent.",
						"default":     false,
					},
					"description": map[string]any{
						"type":        "string",
						"description": "The description of the agent.",
						"default":     "",
					},
					"instructions": map[string]any{
						"type":        "string",
						"description": "The instructions (system prompt) for the agent.",
						"default":     "",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "The name of the agent.",
						"default":     "",
					},
					"sources": map[string]any{
						"type":        "array",
						"description": "Optional. A list of JSON-encoded data sources for the agent (e.g., [{\"model\": \"my_model\", \"explore\": \"my_explore\"}]).",
						"items": map[string]any{
							"type":        "object",
							"description": "A JSON-encoded source object with 'model' and 'explore' keys.",
							"additionalProperties": map[string]any{
								"type": "string",
							},
						},
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "delete_agent",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"agent_id": map[string]any{
						"type":        "string",
						"description": "The ID of the agent.",
						"default":     "",
					},
				},
				"required": []any{},
			},
		},
		{
			Name:        "get_dashboard",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The id of the dashboard to retrieve.",
					},
				},
				"required": []any{"dashboard_id"},
			},
		},
		{
			Name:        "update_dashboard",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"appearance": map[string]any{
						"type":                 "object",
						"description":          "Optional appearance settings map to customize colors and styling.",
						"additionalProperties": true,
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard to update.",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional updated description for the dashboard.",
					},
					"hidden": map[string]any{
						"type":        "boolean",
						"description": "Whether to hide the dashboard in navigation.",
					},
					"page_side_margins": map[string]any{
						"type":        "integer",
						"description": "The page margin width in pixels (e.g. 0 for full bleed).",
					},
					"refresh_interval": map[string]any{
						"type":        "string",
						"description": "Auto-refresh interval phrase (e.g. '1 hour', '30 minutes').",
					},
					"show_dashboard_header": map[string]any{
						"type":        "boolean",
						"description": "Whether to display Looker's native top header bar (title, filter bar, reload icon, menu). Set to false for full-bleed Data Apps.",
					},
					"tile_shadow": map[string]any{
						"type":        "boolean",
						"description": "Whether dashboard tiles display a shadow border (e.g. false for full bleed).",
					},
					"tile_space_between": map[string]any{
						"type":        "integer",
						"description": "The spacing between dashboard tiles in pixels (e.g. 0 for full bleed).",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional updated title for the dashboard.",
					},
				},
				"required": []any{"dashboard_id"},
			},
		},
		{
			Name:        "update_dashboard_element",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"body_text": map[string]any{
						"type":        "string",
						"description": "The text, Markdown, HTML, or Slate JSON body content for 'text' tiles.",
					},
					"dashboard_element_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard element to update.",
					},
					"dashboard_filters": map[string]any{
						"type":        "array",
						"description": "An array of dashboard filters like [{\"dashboard_filter_name\": \"name\", \"field\": \"view_name.field_name\"}, ...]",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dashboard filter like {\"dashboard_filter_name\": \"name\", \"field\": \"view_name.field_name\"}",
							"additionalProperties": true,
						},
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard containing the element.",
					},
					"dynamic_fields": map[string]any{
						"type":        "array",
						"description": "An optional array of dynamic fields (table calculations, custom measures, custom dimensions).",
						"items": map[string]any{
							"type":                 "object",
							"description":          "A dynamic field definition",
							"additionalProperties": true,
						},
						"default": []any{},
					},
					"explore": map[string]any{
						"type":        "string",
						"description": "The explore to be queried (required if type is 'vis' or 'data').",
					},
					"extension_id": map[string]any{
						"type":        "string",
						"description": "The ID of the extension (e.g. 'db::<id>' from create_data_app_extension or 'app::<id>' from LookML extensions) for 'extension' tiles. For extension tiles, query fields (model, explore, fields) should be omitted as the extension manages its own queries via the Looker SDK.",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "The fields to be retrieved (required if type is 'vis' or 'data').",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be returned in the query",
						},
					},
					"filter_expression": map[string]any{
						"type":        "string",
						"description": "An optional filter expression string.",
					},
					"filters": map[string]any{
						"type":                 "object",
						"description":          "The filters for the query. Keys are fully-qualified field names (e.g. \"view.field\") and values are filter expressions or parameter values. Pass values bare \u2014 do not wrap them in extra quote characters. For LookML `parameter` fields, use the raw allowed_value (e.g. `first_touch`), not `\"first_touch\"`. To retrieve valid filter values for a suggestible field, use the 'get_field_value_suggestions' tool.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "The row limit.",
						"default":     float64(500),
					},
					"model": map[string]any{
						"type":        "string",
						"description": "The model containing the explore (required if type is 'vis' or 'data').",
					},
					"note_display": map[string]any{
						"type":        "string",
						"description": "Where the note appears on the tile: 'above', 'below', or 'hover'.",
					},
					"note_state": map[string]any{
						"type":        "string",
						"description": "The display state of the note: 'expanded' or 'collapsed'.",
					},
					"note_text": map[string]any{
						"type":        "string",
						"description": "The note text attached to the tile.",
					},
					"pivots": map[string]any{
						"type":        "array",
						"description": "The query pivots (must be included in fields as well).",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a pivot in the query",
						},
						"default": []any{},
					},
					"refresh_interval": map[string]any{
						"type":        "string",
						"description": "The auto-refresh interval for the tile.",
					},
					"rich_content_json": map[string]any{
						"type":        "string",
						"description": "A JSON string containing properties for rich text (Slate) elements (e.g. '{\"format\":\"slate\"}').",
					},
					"sorts": map[string]any{
						"type":        "array",
						"description": "The sorts like \"field.id desc 0\".",
						"items": map[string]any{
							"type":        "string",
							"description": "A field to be used as a sort in the query",
						},
						"default": []any{},
					},
					"subtitle_text": map[string]any{
						"type":        "string",
						"description": "The subtitle text displayed below the title.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "The new title of the element.",
						"default":     "",
					},
					"title_hidden": map[string]any{
						"type":        "boolean",
						"description": "Whether to hide the tile title.",
					},
					"title_text": map[string]any{
						"type":        "string",
						"description": "The title text for 'text' tiles.",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "The type of dashboard element: 'vis' (visualization), 'data' (data table), 'text' (text/markdown tile), or 'extension' (extension/data app tile). Note that 'extension' is automatically inferred when extension_id is provided.",
					},
					"tz": map[string]any{
						"type":        "string",
						"description": "The query timezone.",
					},
					"vis_config": map[string]any{
						"type":                 "object",
						"description":          "The new visualization configuration.",
						"additionalProperties": true,
						"default":              map[string]any{},
					},
				},
				"required": []any{"dashboard_id", "dashboard_element_id"},
			},
		},
		{
			Name:        "create_dashboard_layout",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"active": map[string]any{
						"type":        "boolean",
						"description": "Whether this layout should be active.",
						"default":     false,
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard to create the layout for.",
					},
					"label": map[string]any{
						"type":        "string",
						"description": "The label (title) of the layout/tab.",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "The type of layout (e.g. 'newspaper', 'grid'). Defaults to 'newspaper'.",
						"default":     "newspaper",
					},
				},
				"required": []any{"dashboard_id", "label"},
			},
		},
		{
			Name:        "update_dashboard_layout",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"active": map[string]any{
						"type":        "boolean",
						"description": "Whether to make this layout the active layout for the dashboard.",
					},
					"dashboard_layout_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard layout to update.",
					},
					"label": map[string]any{
						"type":        "string",
						"description": "The display label for this layout tab.",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "The layout type for this dashboard layout: 'newspaper' (responsive 24-column grid), 'extension' (frameless full-bleed single extension tile), or 'grid'.",
					},
				},
				"required": []any{"dashboard_layout_id"},
			},
		},
		{
			Name:        "update_dashboard_layout_component",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"column": map[string]any{
						"type":        "integer",
						"description": "The new column position.",
					},
					"dashboard_layout_component_id": map[string]any{
						"type":        "string",
						"description": "The ID of the dashboard layout component to update.",
					},
					"dashboard_layout_id": map[string]any{
						"type":        "string",
						"description": "The ID of the target dashboard layout (tab) to move the component to.",
					},
					"height": map[string]any{
						"type":        "integer",
						"description": "The new height.",
					},
					"row": map[string]any{
						"type":        "integer",
						"description": "The new row position.",
					},
					"width": map[string]any{
						"type":        "integer",
						"description": "The new width.",
					},
				},
				"required": []any{"dashboard_layout_component_id"},
			},
		},
		{
			Name:        "create_data_app_extension",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "The uncompressed JavaScript ES module source code payload (up to 5 MB). Must be a native ES module (<script type=\"module\">), not CommonJS or an IIFE bundle. Relative imports (e.g. '/runtime/data-app.js') must be rewritten to absolute CDN URLs (e.g. 'https://www.gstatic.com/looker-data-apps/versions/1.2.0/data-app.js' and 'https://www.gstatic.com/looker-data-apps/vendor/lit/3.3.1/lit.mjs'). Must end with the custom element registration guard: if (!customElements.get(elementName)) { customElements.define(elementName, AppClass); } export default AppClass;",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional description of the Data App Extension.",
					},
					"label": map[string]any{
						"type":        "string",
						"description": "The user-friendly display label for the Data App Extension (up to 255 characters).",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "Optional unique system name matching [a-zA-Z0-9-_]+. Leave empty to auto-generate a collision-free name.",
						"default":     "",
					},
				},
				"required": []any{"label", "code"},
			},
		},
		{
			Name:        "update_data_app_extension",
			Description: "Simple tool to test end to end functionality.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "Optional updated uncompressed JavaScript ES module source code payload (up to 5 MB). Must be a native ES module (<script type=\"module\">), not CommonJS or an IIFE bundle. Relative imports (e.g. '/runtime/data-app.js') must be rewritten to absolute CDN URLs (e.g. 'https://www.gstatic.com/looker-data-apps/versions/1.2.0/data-app.js' and 'https://www.gstatic.com/looker-data-apps/vendor/lit/3.3.1/lit.mjs'). Must end with the custom element registration guard: if (!customElements.get(elementName)) { customElements.define(elementName, AppClass); } export default AppClass;",
					},
					"dashboard_id": map[string]any{
						"type":        "string",
						"description": "Optional ID of the shared dashboard containing this Data App tile, used for contextual edit authorization when updating an extension in a shared folder.",
						"default":     "",
					},
					"data_app_extension_id": map[string]any{
						"type":        "string",
						"description": "The ID of the Data App Extension to update (accepts '<id>' or 'db::<id>').",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional updated description of the Data App Extension.",
					},
					"label": map[string]any{
						"type":        "string",
						"description": "Optional updated display label for the Data App Extension (up to 255 characters).",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "Optional updated unique system name matching [a-zA-Z0-9-_]+. Usually omitted on update to avoid unique-index collisions.",
					},
				},
				"required": []any{"data_app_extension_id"},
			},
		},
	}

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestLookerMCPCallTools(t *testing.T) {
	sourceConfig := getLookerVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	toolsFile := getLookerToolsConfig(sourceConfig)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	runLookerCallTools(t, withMCPExec())
}
