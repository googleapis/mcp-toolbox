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

package postgreslisttables

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"github.com/jackc/pgx/v5/pgxpool"
)

const resourceType string = "postgres-list-tables"

const listTablesStatement = `
    WITH desired_relkinds AS (
        SELECT ARRAY['r', 'p']::char[] AS kinds -- Always consider both 'TABLE' and 'PARTITIONED TABLE'
    ),
    table_info AS (
        SELECT
            t.oid AS table_oid,
            ns.nspname AS schema_name,
            t.relname AS table_name,
            pg_get_userbyid(t.relowner) AS table_owner,
            obj_description(t.oid, 'pg_class') AS table_comment,
            t.relkind AS object_kind
        FROM
            pg_class t
        JOIN
            pg_namespace ns ON ns.oid = t.relnamespace
        CROSS JOIN desired_relkinds dk
        WHERE
            t.relkind = ANY(dk.kinds) -- Filter by selected table relkinds ('r', 'p')
            AND (NULLIF(TRIM($1), '') IS NULL OR t.relname = ANY(string_to_array($1,','))) -- $1 is object_names
            AND ns.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast','google_ml')
            AND ns.nspname NOT LIKE 'pg_temp_%' AND ns.nspname NOT LIKE 'pg_toast_temp_%'
    ),
    columns_info AS (
        SELECT
            att.attrelid AS table_oid, att.attname AS column_name, format_type(att.atttypid, att.atttypmod) AS data_type,
            att.attnum AS column_ordinal_position, att.attnotnull AS is_not_nullable,
            pg_get_expr(ad.adbin, ad.adrelid) AS column_default, col_description(att.attrelid, att.attnum) AS column_comment
        FROM pg_attribute att LEFT JOIN pg_attrdef ad ON att.attrelid = ad.adrelid AND att.attnum = ad.adnum
        JOIN table_info ti ON att.attrelid = ti.table_oid WHERE att.attnum > 0 AND NOT att.attisdropped
    ),
    constraints_info AS (
        SELECT
            con.conrelid AS table_oid, con.conname AS constraint_name, pg_get_constraintdef(con.oid) AS constraint_definition,
            CASE con.contype WHEN 'p' THEN 'PRIMARY KEY' WHEN 'f' THEN 'FOREIGN KEY' WHEN 'u' THEN 'UNIQUE' WHEN 'c' THEN 'CHECK' ELSE con.contype::text END AS constraint_type,
            (SELECT array_agg(att.attname ORDER BY u.attposition) FROM unnest(con.conkey) WITH ORDINALITY AS u(attnum, attposition) JOIN pg_attribute att ON att.attrelid = con.conrelid AND att.attnum = u.attnum) AS constraint_columns,
            NULLIF(con.confrelid, 0)::regclass AS foreign_key_referenced_table,
            (SELECT array_agg(att.attname ORDER BY u.attposition) FROM unnest(con.confkey) WITH ORDINALITY AS u(attnum, attposition) JOIN pg_attribute att ON att.attrelid = con.confrelid AND att.attnum = u.attnum WHERE con.contype = 'f') AS foreign_key_referenced_columns
        FROM pg_constraint con JOIN table_info ti ON con.conrelid = ti.table_oid
    ),
    indexes_info AS (
        SELECT
            idx.indrelid AS table_oid, ic.relname AS index_name, pg_get_indexdef(idx.indexrelid) AS index_definition,
            idx.indisunique AS is_unique, idx.indisprimary AS is_primary, am.amname AS index_method,
            (SELECT array_agg(att.attname ORDER BY u.ord) FROM unnest(idx.indkey::int[]) WITH ORDINALITY AS u(colidx, ord) LEFT JOIN pg_attribute att ON att.attrelid = idx.indrelid AND att.attnum = u.colidx WHERE u.colidx <> 0) AS index_columns
        FROM pg_index idx JOIN pg_class ic ON ic.oid = idx.indexrelid JOIN pg_am am ON am.oid = ic.relam JOIN table_info ti ON idx.indrelid = ti.table_oid
    ),
    triggers_info AS (
        SELECT tg.tgrelid AS table_oid, tg.tgname AS trigger_name, pg_get_triggerdef(tg.oid) AS trigger_definition, tg.tgenabled AS trigger_enabled_state
        FROM pg_trigger tg JOIN table_info ti ON tg.tgrelid = ti.table_oid WHERE NOT tg.tgisinternal
    )
    SELECT
        ti.schema_name,
        ti.table_name AS object_name,
        CASE
          WHEN $2 = 'simple' THEN
              -- IF format is 'simple', return basic JSON
              json_build_object('name', ti.table_name)
          ELSE
            json_build_object(
                'schema_name', ti.schema_name,
                'object_name', ti.table_name,
                'object_type', CASE ti.object_kind
                                WHEN 'r' THEN 'TABLE'
                                WHEN 'p' THEN 'PARTITIONED TABLE'
                                ELSE ti.object_kind::text -- Should not happen due to WHERE clause
                            END,
                'owner', ti.table_owner,
                'comment', ti.table_comment,
                'columns', COALESCE((SELECT json_agg(json_build_object('column_name',ci.column_name,'data_type',ci.data_type,'ordinal_position',ci.column_ordinal_position,'is_not_nullable',ci.is_not_nullable,'column_default',ci.column_default,'column_comment',ci.column_comment) ORDER BY ci.column_ordinal_position) FROM columns_info ci WHERE ci.table_oid = ti.table_oid), '[]'::json),
                'constraints', COALESCE((SELECT json_agg(json_build_object('constraint_name',cons.constraint_name,'constraint_type',cons.constraint_type,'constraint_definition',cons.constraint_definition,'constraint_columns',cons.constraint_columns,'foreign_key_referenced_table',cons.foreign_key_referenced_table,'foreign_key_referenced_columns',cons.foreign_key_referenced_columns)) FROM constraints_info cons WHERE cons.table_oid = ti.table_oid), '[]'::json),
                'indexes', COALESCE((SELECT json_agg(json_build_object('index_name',ii.index_name,'index_definition',ii.index_definition,'is_unique',ii.is_unique,'is_primary',ii.is_primary,'index_method',ii.index_method,'index_columns',ii.index_columns)) FROM indexes_info ii WHERE ii.table_oid = ti.table_oid), '[]'::json),
                'triggers', COALESCE((SELECT json_agg(json_build_object('trigger_name',tri.trigger_name,'trigger_definition',tri.trigger_definition,'trigger_enabled_state',tri.trigger_enabled_state)) FROM triggers_info tri WHERE tri.table_oid = ti.table_oid), '[]'::json)
            )
        END AS object_details
    FROM table_info ti ORDER BY ti.schema_name, ti.table_name;
`

const compactListTablesStatement = `
    WITH desired_relkinds AS (
        SELECT ARRAY['r', 'p']::char[] AS kinds
    ),
    table_info AS (
        SELECT
            t.oid AS table_oid,
            ns.nspname AS schema_name,
            t.relname AS table_name
        FROM pg_class t
        JOIN pg_namespace ns ON ns.oid = t.relnamespace
        CROSS JOIN desired_relkinds dk
        WHERE
            t.relkind = ANY(dk.kinds)
            AND (NULLIF(TRIM($1), '') IS NULL OR t.relname = ANY(SELECT btrim(x) FROM unnest(string_to_array($1, ',')) x WHERE btrim(x) <> ''))
            AND ns.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast', 'google_ml')
            AND ns.nspname NOT LIKE 'pg_temp_%' AND ns.nspname NOT LIKE 'pg_toast_temp_%'
    ),
    columns_ddl AS (
        SELECT
            att.attrelid AS table_oid,
            string_agg(
                quote_ident(att.attname) || ' ' || format_type(att.atttypid, att.atttypmod) ||
                CASE WHEN att.attnotnull THEN ' NOT NULL' ELSE '' END,
                ', ' ORDER BY att.attnum
            ) AS cols
        FROM pg_attribute att
        JOIN table_info ti ON att.attrelid = ti.table_oid
        WHERE att.attnum > 0 AND NOT att.attisdropped
        GROUP BY att.attrelid
    ),
    constraints_ddl AS (
        SELECT
            con.conrelid AS table_oid,
            string_agg(
                pg_get_constraintdef(con.oid),
                ', ' ORDER BY CASE con.contype WHEN 'p' THEN 0 ELSE 1 END, con.conname
            ) AS cons
        FROM pg_constraint con
        JOIN table_info ti ON con.conrelid = ti.table_oid
        WHERE con.contype IN ('p', 'f')
          AND NOT EXISTS (
              SELECT 1 FROM pg_constraint pc
              WHERE pc.oid = con.conparentid AND pc.conrelid = con.conrelid
          )
        GROUP BY con.conrelid
    )
    SELECT
        'CREATE TABLE ' || quote_ident(ti.schema_name) || '.' || quote_ident(ti.table_name) || ' (' ||
        COALESCE(cd.cols, '') ||
        CASE WHEN cnd.cons IS NOT NULL THEN ', ' || cnd.cons ELSE '' END ||
        ');' AS ddl
    FROM table_info ti
    LEFT JOIN columns_ddl cd ON cd.table_oid = ti.table_oid
    LEFT JOIN constraints_ddl cnd ON cnd.table_oid = ti.table_oid
    ORDER BY ti.schema_name, ti.table_name;
`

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

type compatibleSource interface {
	PostgresPool() *pgxpool.Pool
	RunSQL(context.Context, string, []any) (any, error)
}

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`
}

var _ tools.ToolConfig = Config{}

func (cfg Config) ToolConfigType() string {
	return resourceType
}

func (cfg Config) GetSourceName() string {
	return cfg.Source
}

func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}
	allParameters := parameters.Parameters{
		parameters.NewStringParameter("table_names", "Optional: A comma-separated list of table names. If empty, details for all tables will be listed.", parameters.WithStringDefault("")),
		parameters.NewStringParameter("output_format", "Optional: Use 'simple' for names only, 'compact' for compact DDL (columns, NOT NULL, PK/FK), or 'detailed' for full info.", parameters.WithStringDefault("detailed")),
	}

	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewReadOnlyAnnotations),
			tools.Manifest{Description: cfg.Description, Parameters: allParameters.Manifest(), AuthRequired: cfg.AuthRequired},
			allParameters,
		),
	}, nil
}

var _ tools.Tool = Tool{}

type Tool struct {
	tools.BaseTool[Config]
}

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	paramsMap := params.AsMap()

	tableNames, ok := paramsMap["table_names"].(string)
	if !ok {
		return nil, util.NewAgentError("invalid 'table_names' parameter; expected a string", nil)
	}
	outputFormat, _ := paramsMap["output_format"].(string)
	if outputFormat != "simple" && outputFormat != "compact" && outputFormat != "detailed" {
		return nil, util.NewAgentError(fmt.Sprintf("invalid value for output_format: must be 'simple', 'compact', or 'detailed', but got %q", outputFormat), nil)
	}
	if outputFormat == "compact" {
		resp, err := source.RunSQL(ctx, compactListTablesStatement, []any{tableNames})
		if err != nil {
			return nil, util.ProcessGeneralError(err)
		}
		return extractCompactDDLRows(resp), nil
	}
	resp, err := source.RunSQL(ctx, listTablesStatement, []any{tableNames, outputFormat})
	if err != nil {
		return nil, util.ProcessGeneralError(err)
	}
	resSlice, ok := resp.([]any)
	if !ok || len(resSlice) == 0 {
		return []any{}, nil
	}
	return resp, nil
}

func extractCompactDDLRows(resp any) []any {
	rows, ok := resp.([]any)
	if !ok || len(rows) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		switch row := r.(type) {
		case orderedmap.Row:
			for _, col := range row.Columns {
				if strings.EqualFold(col.Name, "ddl") {
					if ddl, ok := col.Value.(string); ok && ddl != "" {
						out = append(out, ddl)
					}
					break
				}
			}
		case *orderedmap.Row:
			if row != nil {
				for _, col := range row.Columns {
					if strings.EqualFold(col.Name, "ddl") {
						if ddl, ok := col.Value.(string); ok && ddl != "" {
							out = append(out, ddl)
						}
						break
					}
				}
			}
		case map[string]any:
			if ddl, ok := row["ddl"].(string); ok && ddl != "" {
				out = append(out, ddl)
			}
		}
	}
	return out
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
