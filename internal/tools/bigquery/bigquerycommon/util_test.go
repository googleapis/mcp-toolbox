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

package bigquerycommon_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerycommon"
	"google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"
)

type mockDatasetValidator struct{}

func (m mockDatasetValidator) IsDatasetAllowed(projectID, datasetID string) bool {
	if projectID == "google.com:corp-proj" && datasetID == "allowed_ds" {
		return true
	}
	return projectID == "proj" && datasetID == "allowed_ds"
}

func TestValidateQueryAgainstAllowedDatasets(t *testing.T) {
	testCases := []struct {
		name             string
		sql              string
		referencedTables []*bigquery.TableReference
		ddlTargetTable   *bigquery.TableReference
		statementType    string
		opts             []bigquerycommon.ValidateOption
		wantErr          bool
		wantErrSubs      []string
	}{
		{
			name: "authorized view allowed",
			sql:  "SELECT * FROM proj.allowed_ds.v",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			statementType: "SELECT",
			wantErr:       false,
		},
		{
			name: "explicit reference forbidden",
			sql:  "SELECT * FROM proj.forbidden_ds.base",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
		},
		{
			name: "domain-scoped project explicit reference forbidden",
			sql:  "SELECT * FROM `google.com:corp-proj.forbidden_ds.base`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "google.com:corp-proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"access to dataset 'google.com:corp-proj.forbidden_ds' is not allowed"},
		},
		{
			name: "domain-scoped project authorized view allowed",
			sql:  "SELECT * FROM `google.com:corp-proj.allowed_ds.v`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "google.com:corp-proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			statementType: "SELECT",
			wantErr:       false,
		},
		{
			// Note: SQL with wildcards like `events_*` does not match literal table references like
			// `events_20240101` in IsAnyTableExplicitlyReferenced, but is caught by TableParser
			// checking `proj.forbidden_ds.events_*` against the allowed dataset list.
			name: "wildcard reference forbidden",
			sql:  "SELECT * FROM `proj.forbidden_ds.events_*`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "events_20240101"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
		},
		{
			name: "CTE prefix attempt does not bypass forbidden dataset",
			sql:  "WITH forbidden_ds.dummy AS (SELECT 1) SELECT * FROM `proj.forbidden_ds.events_*`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "events_20240101"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
		},
		{
			name: "unqualified table name forbidden when dry run references disallowed dataset",
			sql:  "SELECT * FROM secret_table",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_table"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"query references table \"secret_table\" without a dataset qualifier"},
		},
		{
			name: "unqualified table name forbidden even when dry run references allowed dataset",
			sql:  "SELECT * FROM t",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"query references table \"t\" without a dataset qualifier"},
		},
		{
			name: "mixed authorized view and unqualified table forbidden",
			sql:  "SELECT * FROM proj.allowed_ds.v JOIN t ON true",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "t"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"without a dataset qualifier"},
		},
		{
			name: "all allowed",
			sql:  "SELECT * FROM proj.allowed_ds.t",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			statementType: "SELECT",
			wantErr:       false,
		},
		{
			name: "multiple forbidden datasets",
			sql:  "SELECT * FROM proj.forbidden_a.t1 JOIN proj.forbidden_b.t2 ON true",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_a", TableId: "t1"},
				{ProjectId: "proj", DatasetId: "forbidden_b", TableId: "t2"},
			},
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"is not allowed", "proj.forbidden_a", "proj.forbidden_b"},
		},
		{
			name:             "statement type gate",
			sql:              "CREATE TABLE FUNCTION ds.f() AS (SELECT 1)",
			referencedTables: nil,
			statementType:    "CREATE_TABLE_FUNCTION",
			wantErr:          true,
			wantErrSubs:      []string{"creating stored routines ('CREATE_TABLE_FUNCTION') is not allowed"},
		},
		{
			name:             "statement type gate CREATE_SCHEMA",
			sql:              "CREATE SCHEMA ds",
			referencedTables: nil,
			statementType:    "CREATE_SCHEMA",
			wantErr:          true,
			wantErrSubs:      []string{"dataset-level operations like 'CREATE_SCHEMA' are not allowed"},
		},
		{
			name:             "statement type gate CALL",
			sql:              "CALL ds.p()",
			referencedTables: nil,
			statementType:    "CALL",
			wantErr:          true,
			wantErrSubs:      []string{"calling stored procedures ('CALL') is not allowed"},
		},
		{
			name:             "statement type gate SET",
			sql:              "SET @@dataset_id = 'disallowed_ds'",
			referencedTables: nil,
			statementType:    "SET",
			wantErr:          true,
			wantErrSubs:      []string{"session variable assignment ('SET') is not allowed"},
		},
		{
			// The deferred lexical analysis error takes precedence over the SCRIPT
			// statement type gate so callers receive the specific EXECUTE IMMEDIATE error.
			name:          "EXECUTE IMMEDIATE rejected even when dry run succeeds",
			sql:           "EXECUTE IMMEDIATE 'SELECT * FROM proj.forbidden_ds.secret'",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSubs:   []string{"EXECUTE IMMEDIATE is not allowed"},
		},
		{
			// Even when dry run reports the forbidden table, the deferred lexical
			// analysis error takes precedence and rejects EXECUTE IMMEDIATE directly.
			name: "EXECUTE IMMEDIATE rejected even when dry run reports the forbidden table",
			sql:  "EXECUTE IMMEDIATE 'SELECT * FROM proj.forbidden_ds.secret'",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret"},
			},
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSubs:   []string{"EXECUTE IMMEDIATE is not allowed"},
		},
		{
			name:          "EXTERNAL_QUERY rejected even when dry run succeeds",
			sql:           "SELECT * FROM EXTERNAL_QUERY('proj.us.conn', 'SELECT * FROM secret')",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"EXTERNAL_QUERY is not allowed"},
		},
		{
			name:          "region-level INFORMATION_SCHEMA rejected even when dry run succeeds",
			sql:           "SELECT * FROM `region-us`.INFORMATION_SCHEMA.SCHEMATA",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSubs:   []string{"non-dataset-level INFORMATION_SCHEMA view \"SCHEMATA\" is not allowed"},
		},
		{
			name: "CREATE TEMP MODEL over allowed table with session temp object option",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr: false,
		},
		{
			name: "CREATE TEMP MODEL over authorized view with session temp object option",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS (SELECT * FROM `proj.allowed_ds.v`)",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr: false,
		},
		{
			name: "CREATE TEMP MODEL with BigQuery session-prefixed ddlTargetTable succeeds",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2c3d4e5f6",
				TableId:   "_01234567_89ab_cdef_0123_456789abcdef_contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr: false,
		},
		{
			name: "CREATE TEMP MODEL over authorized view with BigQuery session-prefixed ddlTargetTable succeeds",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS (SELECT * FROM `proj.allowed_ds.v`)",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2c3d4e5f6",
				TableId:   "_01234567_89ab_cdef_0123_456789abcdef_contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr: false,
		},
		{
			name: "Session temp object option does not exempt non-anonymous dataset in ddlTargetTable",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "_01234567_89ab_cdef_0123_456789abcdef_contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr:     true,
			wantErrSubs: []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
		},
		{
			name: "Session temp object option does not exempt ReferencedTables even in underscore dataset",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
				{ProjectId: "proj", DatasetId: "_secret_ds", TableId: "_01234567_89ab_cdef_0123_456789abcdef_contribution_analysis_model_123"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2c3d4e5f6",
				TableId:   "_01234567_89ab_cdef_0123_456789abcdef_contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr:     true,
			wantErrSubs: []string{"access to dataset 'proj._secret_ds' is not allowed"},
		},
		{
			name: "CREATE TEMP MODEL without session temp object option fails on unqualified model name",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			wantErr:       true,
			wantErrSubs:   []string{"query references table \"contribution_analysis_model_123\" without a dataset qualifier"},
		},
		{
			name: "CREATE TEMP MODEL with session temp object option still rejects unqualified table in body",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS (SELECT * FROM secret_table)",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_table"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr:     true,
			wantErrSubs: []string{"query references table \"secret_table\" without a dataset qualifier"},
		},
		{
			name: "CREATE TEMP MODEL with session temp object option still rejects forbidden dataset in body",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.forbidden_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_123"),
			},
			wantErr:     true,
			wantErrSubs: []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
		},
		{
			name: "CREATE TEMP MODEL with mismatched session temp object option fails",
			sql:  "CREATE TEMP MODEL contribution_analysis_model_123 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM `proj.allowed_ds.t`",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			ddlTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_anon_session_ds",
				TableId:   "contribution_analysis_model_123",
			},
			statementType: "CREATE_MODEL",
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("contribution_analysis_model_other"),
			},
			wantErr:     true,
			wantErrSubs: []string{"query references table \"contribution_analysis_model_123\" without a dataset qualifier"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tables/") {
					tblType := "TABLE"
					if strings.HasSuffix(r.URL.Path, "/tables/v") {
						tblType = "VIEW"
					}
					if err := json.NewEncoder(w).Encode(&bigquery.Table{Type: tblType}); err != nil {
						t.Errorf("failed to encode mock table response: %v", err)
					}
					return
				}
				job := &bigquery.Job{
					Statistics: &bigquery.JobStatistics{
						Query: &bigquery.JobStatistics2{
							ReferencedTables: tc.referencedTables,
							DdlTargetTable:   tc.ddlTargetTable,
							StatementType:    tc.statementType,
						},
					},
				}
				if err := json.NewEncoder(w).Encode(job); err != nil {
					t.Errorf("failed to encode mock response: %v", err)
				}
			}))
			defer server.Close()

			restService, err := bigquery.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
			if err != nil {
				t.Fatalf("failed to create bigquery service: %v", err)
			}

			_, errToolbox := bigquerycommon.ValidateQueryAgainstAllowedDatasets(
				context.Background(),
				restService,
				"proj",
				"US",
				tc.sql,
				nil,
				nil,
				mockDatasetValidator{},
				0,
				false,
				tc.opts...,
			)

			if tc.wantErr {
				if errToolbox == nil {
					t.Fatalf("expected error containing %v, got nil", tc.wantErrSubs)
				}
				for _, sub := range tc.wantErrSubs {
					if !strings.Contains(errToolbox.Error(), sub) {
						t.Errorf("error = %q, want it to contain %q", errToolbox.Error(), sub)
					}
				}
			} else if errToolbox != nil {
				t.Fatalf("expected no error, got %v", errToolbox)
			}
		})
	}
}

func TestValidateQueryAgainstAllowedDatasetsBeforeDryRun(t *testing.T) {
	testCases := []struct {
		name          string
		projectID     string
		sql           string
		wantDryRun    bool
		wantErrSubs   []string
		unwantedInErr string
	}{
		{
			name:          "forbidden dataset surfaces allowlist error before dry run 404",
			projectID:     "proj",
			sql:           "SELECT * FROM forbidden_ds.no_such_table",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "domain-scoped default project forbidden dataset surfaces allowlist error before dry run 404",
			projectID:     "google.com:corp-proj",
			sql:           "SELECT * FROM forbidden_ds.no_such_table",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'google.com:corp-proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "allowed dataset still surfaces dry run 404",
			projectID:     "proj",
			sql:           "SELECT * FROM allowed_ds.no_such_table",
			wantDryRun:    true,
			wantErrSubs:   []string{"no_such_table"},
			unwantedInErr: "is not allowed",
		},
		{
			name:          "restricted statement on non-existent object surfaces restriction error instead of 404",
			projectID:     "proj",
			sql:           "CALL forbidden_ds.no_such_proc()",
			wantDryRun:    true,
			wantErrSubs:   []string{"CALL is not allowed when dataset restrictions are in place"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "GRANT ON SCHEMA forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "GRANT `roles/bigquery.dataViewer` ON SCHEMA proj.forbidden_ds TO 'user:alice@example.com'",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "REVOKE ON SCHEMA forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "REVOKE `roles/bigquery.dataViewer` ON SCHEMA proj.forbidden_ds FROM 'user:alice@example.com'",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "CREATE EXTERNAL SCHEMA forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "CREATE EXTERNAL SCHEMA proj.forbidden_ds OPTIONS(location='US')",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "DROP EXTERNAL SCHEMA domain-scoped forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "DROP EXTERNAL SCHEMA IF EXISTS `google.com:corp-proj.forbidden_ds`",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'google.com:corp-proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "LOAD DATA OVERWRITE forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "LOAD DATA OVERWRITE proj.forbidden_ds.t FROM FILES(format='CSV', uris=['gs://b/f.csv'])",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "SELECT DISTINCT star forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT DISTINCT * FROM proj.forbidden_ds.no_such_table",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "pipe SQL EXISTS forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT EXISTS(FROM proj.forbidden_ds.no_such_table |> SELECT 1)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "VECTOR_SEARCH forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM VECTOR_SEARCH(TABLE proj.forbidden_ds.emb, 'embedding', (SELECT embedding FROM proj.allowed_ds.q), top_k => 5)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "VECTOR_SEARCH subquery then forbidden TABLE rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM VECTOR_SEARCH((SELECT embedding FROM proj.allowed_ds.base), 'embedding', TABLE proj.forbidden_ds.no_such_table)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "DROP TABLE FUNCTION forbidden target rejected before dry run",
			projectID:     "proj",
			sql:           "DROP TABLE FUNCTION proj.forbidden_ds.no_such_tvf",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "EXPORT MODEL forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "EXPORT MODEL proj.forbidden_ds.secret_model OPTIONS(uri='gs://bucket/m')",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "GAP_FILL named TABLE arg forbidden dataset rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM GAP_FILL(table => TABLE proj.forbidden_ds.no_such_table, ts_column => 'ts', bucket_width => INTERVAL 1 MINUTE)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "pipe SQL CALL forbidden TVF rejected before dry run",
			projectID:     "proj",
			sql:           "FROM proj.allowed_ds.t |> CALL proj.forbidden_ds.no_such_tvf()",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "CROSS JOIN comma ML.FEATURE_INFO forbidden model rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM proj.allowed_ds.a CROSS JOIN proj.allowed_ds.b, ML.FEATURE_INFO(MODEL proj.forbidden_ds.m)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "parenthesized FROM ML.PREDICT forbidden model rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM (ML.PREDICT(MODEL proj.forbidden_ds.m, TABLE proj.allowed_ds.t) CROSS JOIN proj.allowed_ds.u)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "parenthesized FROM join forbidden table rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM (proj.forbidden_ds.no_such_table CROSS JOIN proj.allowed_ds.u)",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
		{
			name:          "comma after JOIN ON forbidden table rejected before dry run",
			projectID:     "proj",
			sql:           "SELECT * FROM proj.allowed_ds.a JOIN proj.allowed_ds.b ON a.id = b.id, proj.forbidden_ds.no_such_table",
			wantDryRun:    false,
			wantErrSubs:   []string{"access to dataset 'proj.forbidden_ds' is not allowed"},
			unwantedInErr: "no_such_table",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dryRunCalled := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				dryRunCalled = true
				http.Error(w, "Not found: Table no_such_table", http.StatusNotFound)
			}))
			defer server.Close()

			restService, err := bigquery.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
			if err != nil {
				t.Fatalf("failed to create bigquery service: %v", err)
			}

			_, errToolbox := bigquerycommon.ValidateQueryAgainstAllowedDatasets(
				context.Background(),
				restService,
				tc.projectID,
				"US",
				tc.sql,
				nil,
				nil,
				mockDatasetValidator{},
				0,
				false,
			)
			if errToolbox == nil {
				t.Fatalf("expected error containing %v, got nil", tc.wantErrSubs)
			}
			for _, sub := range tc.wantErrSubs {
				if !strings.Contains(errToolbox.Error(), sub) {
					t.Errorf("error = %q, want it to contain %q", errToolbox.Error(), sub)
				}
			}
			if tc.unwantedInErr != "" && strings.Contains(errToolbox.Error(), tc.unwantedInErr) {
				t.Errorf("error = %q, want it NOT to contain %q", errToolbox.Error(), tc.unwantedInErr)
			}
			if dryRunCalled != tc.wantDryRun {
				t.Errorf("dryRunCalled = %v, want %v", dryRunCalled, tc.wantDryRun)
			}
		})
	}
}

func TestValidateQueryAgainstAllowedDatasetsFailClosed(t *testing.T) {
	testCases := []struct {
		name                   string
		sql                    string
		tableType              string
		tableGetStatus         int
		mainReferenced         []*bigquery.TableReference
		viewReferenced         []*bigquery.TableReference
		mainReferencedRoutines []*bigquery.RoutineReference
		viewReferencedRoutines []*bigquery.RoutineReference
		mainReferencedGraphs   []*bigquery.PropertyGraphReference
		viewReferencedGraphs   []*bigquery.PropertyGraphReference
		wantErr                bool
		wantErrSub             string
	}{
		{
			name: "triple-quoted backslash escape bypass rejected",
			sql:  `SELECT '''\'''' FROM proj.forbidden_ds.secret_table -- '`,
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_table"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "raw bytes br literal bypass rejected",
			sql:  `SELECT br'\'' FROM proj.forbidden_ds.secret_table -- '`,
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_table"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "backtick hex escape identifier rejected",
			sql:  "SELECT * FROM `proj`.`\\x73ecret_ds`.`secret_table`",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "secret_ds", TableId: "secret_table"},
			},
			wantErr:    true,
			wantErrSub: "could not safely analyze query with dataset restrictions",
		},
		{
			name: "disallowed dry-run reference with zero parsed allowed views rejected",
			sql:  "SELECT 1",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_table"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "disallowed dry-run table not backed by referenced authorized view rejected",
			sql:  "SELECT * FROM proj.allowed_ds.safe_view",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
				{ProjectId: "proj", DatasetId: "secret_cards_ds", TableId: "credit_cards"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.secret_cards_ds' is not allowed",
		},
		{
			name:      "non-view TABLE in allowed dataset cannot exempt disallowed base table",
			sql:       "SELECT * FROM proj.allowed_ds.regular_table",
			tableType: "TABLE",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "piggyback direct read of digit-prefixed underlying table rejected",
			sql:  "SELECT u.card_pin FROM proj.allowed_ds.user_names_view, proj.forbidden_ds.2026_users AS u",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "2026_users"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "2026_users"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "DELETE without FROM targeting forbidden dataset rejected",
			sql:  "DELETE proj.forbidden_ds.users WHERE true",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "users"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:           "transient 503 error on Tables.Get propagates API error instead of permission error",
			sql:            "SELECT * FROM proj.allowed_ds.safe_view",
			tableGetStatus: http.StatusServiceUnavailable,
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "backend unavailable",
		},
		{
			name: "disallowed dry-run table fully backed by referenced authorized view allowed",
			sql:  "SELECT * FROM proj.allowed_ds.safe_view",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr: false,
		},
		{
			name: "disallowed routine and property graph backed by referenced authorized view allowed",
			sql:  "SELECT * FROM proj.allowed_ds.safe_view",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			mainReferencedRoutines: []*bigquery.RoutineReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", RoutineId: "helper_udf"},
			},
			viewReferencedRoutines: []*bigquery.RoutineReference{
				{DatasetId: "forbidden_ds", RoutineId: "helper_udf"},
			},
			mainReferencedGraphs: []*bigquery.PropertyGraphReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", PropertyGraphId: "helper_graph"},
			},
			viewReferencedGraphs: []*bigquery.PropertyGraphReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", PropertyGraphId: "helper_graph"},
			},
			wantErr: false,
		},
		{
			name: "disallowed routine not backed by referenced authorized view rejected",
			sql:  "SELECT * FROM proj.allowed_ds.safe_view",
			mainReferencedRoutines: []*bigquery.RoutineReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", RoutineId: "other_udf"},
			},
			viewReferencedRoutines: []*bigquery.RoutineReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", RoutineId: "helper_udf"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name: "SELECT DISTINCT star from authorized view allowed",
			sql:  "SELECT DISTINCT * FROM proj.allowed_ds.auth_view",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr: false,
		},
		{
			name: "pipe SQL subquery from authorized view allowed",
			sql:  "SELECT (FROM proj.allowed_ds.auth_view |> SELECT COUNT(*))",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr: false,
		},
		{
			name: "VECTOR_SEARCH subquery followed by TABLE authorized view allowed",
			sql:  "SELECT * FROM VECTOR_SEARCH((SELECT embedding FROM proj.allowed_ds.base), 'embedding', TABLE proj.allowed_ds.auth_view)",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "base"},
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_base"},
			},
			wantErr: false,
		},
		{
			name: "GAP_FILL named TABLE arg authorized view allowed",
			sql:  "SELECT * FROM GAP_FILL(table => TABLE proj.allowed_ds.auth_view, ts_column => 'ts', bucket_width => INTERVAL 1 MINUTE)",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "secret_base"},
			},
			wantErr: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tables/") {
					if tc.tableGetStatus != 0 {
						http.Error(w, `{"error":{"code":503,"message":"backend unavailable"}}`, tc.tableGetStatus)
						return
					}
					tblType := tc.tableType
					if tblType == "" {
						if strings.HasSuffix(r.URL.Path, "/tables/base") {
							tblType = "TABLE"
						} else {
							tblType = "VIEW"
						}
					}
					_ = json.NewEncoder(w).Encode(&bigquery.Table{Type: tblType})
					return
				}
				var reqJob bigquery.Job
				_ = json.NewDecoder(r.Body).Decode(&reqJob)
				refs := tc.mainReferenced
				routines := tc.mainReferencedRoutines
				graphs := tc.mainReferencedGraphs
				if reqJob.Configuration != nil && reqJob.Configuration.Query != nil {
					q := reqJob.Configuration.Query.Query
					if strings.Contains(strings.ToUpper(q), "WHERE FALSE") {
						t.Errorf("view verification dry run must not use WHERE FALSE (causes BigQuery column/table pruning): %s", q)
					}
					if strings.HasPrefix(q, "SELECT * FROM `proj.allowed_ds.") {
						refs = tc.viewReferenced
						routines = tc.viewReferencedRoutines
						graphs = tc.viewReferencedGraphs
					}
				}
				job := &bigquery.Job{
					Statistics: &bigquery.JobStatistics{
						Query: &bigquery.JobStatistics2{
							ReferencedTables:         refs,
							ReferencedRoutines:       routines,
							ReferencedPropertyGraphs: graphs,
							StatementType:            "SELECT",
						},
					},
				}
				_ = json.NewEncoder(w).Encode(job)
			}))
			defer server.Close()

			restService, err := bigquery.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
			if err != nil {
				t.Fatalf("failed to create bigquery service: %v", err)
			}

			_, errToolbox := bigquerycommon.ValidateQueryAgainstAllowedDatasets(
				context.Background(),
				restService,
				"proj",
				"US",
				tc.sql,
				nil,
				nil,
				mockDatasetValidator{},
				0,
				false,
			)
			if tc.wantErr {
				if errToolbox == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(errToolbox.Error(), tc.wantErrSub) {
					t.Errorf("error = %q, want it to contain %q", errToolbox.Error(), tc.wantErrSub)
				}
			} else if errToolbox != nil {
				t.Fatalf("unexpected error: %v", errToolbox)
			}
		})
	}
}

func TestValidateQueryAgainstAllowedDatasetsResidualFixes(t *testing.T) {
	testCases := []struct {
		name               string
		sql                string
		statementType      string
		mainReferenced     []*bigquery.TableReference
		viewReferenced     []*bigquery.TableReference
		ddlTargetDataset   *bigquery.DatasetReference
		dclTargetDataset   *bigquery.DatasetReference
		dclTargetTable     *bigquery.TableReference
		dclTargetView      *bigquery.TableReference
		ddlTargetRAP       *bigquery.RowAccessPolicyReference
		referencedRoutines []*bigquery.RoutineReference
		referencedGraphs   []*bigquery.PropertyGraphReference
		wantErr            bool
		wantErrSub         string
	}{
		{
			name:           "CR-terminated dash comment cannot hide EXECUTE IMMEDIATE",
			sql:            "SELECT 1 -- comment\rEXECUTE IMMEDIATE \"SELECT * FROM proj.forbidden_ds.secret_table\"",
			statementType:  "SCRIPT",
			mainReferenced: nil,
			wantErr:        true,
			wantErrSub:     "EXECUTE IMMEDIATE is not allowed",
		},
		{
			name:           "CR-terminated hash comment cannot hide EXECUTE IMMEDIATE",
			sql:            "SELECT 1 # comment\rEXECUTE IMMEDIATE \"SELECT * FROM proj.forbidden_ds.secret_table\"",
			statementType:  "SCRIPT",
			mainReferenced: nil,
			wantErr:        true,
			wantErrSub:     "EXECUTE IMMEDIATE is not allowed",
		},
		{
			name:          "CR-terminated dash comment cannot hide piggyback UNION ALL behind allowed view",
			sql:           "SELECT (SELECT COUNT(*) FROM proj.allowed_ds.safe_view) -- comment\rUNION ALL SELECT secret_col FROM proj.forbidden_ds.base",
			statementType: "SELECT",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "CR-terminated hash comment cannot hide piggyback UNION ALL behind allowed view",
			sql:           "SELECT (SELECT COUNT(*) FROM proj.allowed_ds.safe_view) # comment\rUNION ALL SELECT secret_col FROM proj.forbidden_ds.base",
			statementType: "SELECT",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:           "slash-star-slash comment cannot hide EXECUTE IMMEDIATE",
			sql:            "EXECUTE/*/ ' */ IMMEDIATE \"SELECT * FROM proj.forbidden_ds.secret_table\" -- '",
			statementType:  "SCRIPT",
			mainReferenced: nil,
			wantErr:        true,
			wantErrSub:     "EXECUTE IMMEDIATE is not allowed",
		},
		{
			name:          "slash-star-slash comment cannot hide piggyback read behind allowed view",
			sql:           "SELECT (SELECT COUNT(*) FROM proj.allowed_ds.safe_view), secret_col/*/ ' */ FROM proj.forbidden_ds.base -- '",
			statementType: "SELECT",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "dash comment immediately after identifier cannot hide piggyback read behind allowed view",
			sql:           "SELECT (SELECT COUNT(*) FROM proj.allowed_ds.safe_view), secret_col--'\nFROM proj.forbidden_ds.base -- '",
			statementType: "SELECT",
			mainReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			viewReferenced: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "base"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "unclosed slash-star-slash in parseIdentifierSequence fails closed",
			sql:           "SELECT col/*/ FROM proj.forbidden_ds.base",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSub:    "unclosed string literal or multiline comment",
		},
		{
			name:          "UNDROP_SCHEMA statement type is rejected",
			sql:           "UNDROP SCHEMA proj.forbidden_ds",
			statementType: "UNDROP_SCHEMA",
			wantErr:       true,
			wantErrSub:    "dataset-level operations like 'UNDROP_SCHEMA' are not allowed",
		},
		{
			name:             "CREATE_EXTERNAL_SCHEMA statement type on allowed dataset is rejected",
			sql:              "CREATE EXTERNAL SCHEMA proj.allowed_ds OPTIONS(location='US')",
			statementType:    "CREATE_EXTERNAL_SCHEMA",
			ddlTargetDataset: &bigquery.DatasetReference{ProjectId: "proj", DatasetId: "allowed_ds"},
			wantErr:          true,
			wantErrSub:       "dataset-level operations like 'CREATE_EXTERNAL_SCHEMA' are not allowed",
		},
		{
			name:             "DROP_EXTERNAL_SCHEMA statement type on allowed dataset is rejected",
			sql:              "DROP EXTERNAL SCHEMA proj.allowed_ds",
			statementType:    "DROP_EXTERNAL_SCHEMA",
			ddlTargetDataset: &bigquery.DatasetReference{ProjectId: "proj", DatasetId: "allowed_ds"},
			wantErr:          true,
			wantErrSub:       "dataset-level operations like 'DROP_EXTERNAL_SCHEMA' are not allowed",
		},
		{
			name:             "ALTER_EXTERNAL_SCHEMA statement type on allowed dataset is rejected",
			sql:              "ALTER EXTERNAL SCHEMA proj.allowed_ds SET OPTIONS(description='x')",
			statementType:    "ALTER_EXTERNAL_SCHEMA",
			ddlTargetDataset: &bigquery.DatasetReference{ProjectId: "proj", DatasetId: "allowed_ds"},
			wantErr:          true,
			wantErrSub:       "dataset-level operations like 'ALTER_EXTERNAL_SCHEMA' are not allowed",
		},
		{
			name:          "disallowed DdlTargetDataset is rejected",
			sql:           "CREATE EXTERNAL SCHEMA proj.forbidden_ds OPTIONS(location='US')",
			statementType: "CREATE_EXTERNAL_SCHEMA",
			ddlTargetDataset: &bigquery.DatasetReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed DdlTargetDataset with empty ProjectId defaults to query project",
			sql:           "CREATE EXTERNAL SCHEMA forbidden_ds OPTIONS(location='US')",
			statementType: "CREATE_EXTERNAL_SCHEMA",
			ddlTargetDataset: &bigquery.DatasetReference{
				DatasetId: "forbidden_ds",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed DclTargetDataset is rejected",
			sql:           "GRANT `roles/bigquery.dataViewer` ON SCHEMA proj.forbidden_ds TO 'user:alice@example.com'",
			statementType: "GRANT_ON_SCHEMA",
			dclTargetDataset: &bigquery.DatasetReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "allowed DclTargetDataset is permitted",
			sql:           "GRANT `roles/bigquery.dataViewer` ON SCHEMA proj.allowed_ds TO 'user:alice@example.com'",
			statementType: "GRANT_ON_SCHEMA",
			dclTargetDataset: &bigquery.DatasetReference{
				ProjectId: "proj",
				DatasetId: "allowed_ds",
			},
			wantErr: false,
		},
		{
			name:          "disallowed DclTargetTable is rejected",
			sql:           "GRANT `roles/bigquery.dataViewer` ON TABLE proj.forbidden_ds.secret_table TO 'user:alice@example.com'",
			statementType: "GRANT_ON_TABLE",
			dclTargetTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "secret_table",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed DclTargetView is rejected",
			sql:           "GRANT `roles/bigquery.dataViewer` ON VIEW proj.forbidden_ds.secret_view TO 'user:alice@example.com'",
			statementType: "GRANT_ON_VIEW",
			dclTargetView: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "secret_view",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed DdlTargetRowAccessPolicy is rejected",
			sql:           "CREATE ROW ACCESS POLICY rap ON proj.forbidden_ds.secret_table GRANT TO ('user:alice@example.com') FILTER USING (TRUE)",
			statementType: "CREATE_ROW_ACCESS_POLICY",
			ddlTargetRAP: &bigquery.RowAccessPolicyReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "secret_table",
				PolicyId:  "rap",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed ReferencedRoutines is rejected",
			sql:           "SELECT proj.forbidden_ds.my_udf(1)",
			statementType: "SELECT",
			referencedRoutines: []*bigquery.RoutineReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", RoutineId: "my_udf"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed ReferencedPropertyGraphs is rejected",
			sql:           "GRAPH proj.forbidden_ds.my_graph MATCH (n) RETURN n",
			statementType: "SELECT",
			referencedGraphs: []*bigquery.PropertyGraphReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", PropertyGraphId: "my_graph"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tables/") {
					_ = json.NewEncoder(w).Encode(&bigquery.Table{Type: "VIEW"})
					return
				}
				var reqJob bigquery.Job
				_ = json.NewDecoder(r.Body).Decode(&reqJob)
				refs := tc.mainReferenced
				if reqJob.Configuration != nil && reqJob.Configuration.Query != nil {
					if strings.HasPrefix(reqJob.Configuration.Query.Query, "SELECT * FROM `proj.allowed_ds.") {
						refs = tc.viewReferenced
					}
				}
				job := &bigquery.Job{
					Statistics: &bigquery.JobStatistics{
						Query: &bigquery.JobStatistics2{
							StatementType:            tc.statementType,
							ReferencedTables:         refs,
							DdlTargetDataset:         tc.ddlTargetDataset,
							DclTargetDataset:         tc.dclTargetDataset,
							DclTargetTable:           tc.dclTargetTable,
							DclTargetView:            tc.dclTargetView,
							DdlTargetRowAccessPolicy: tc.ddlTargetRAP,
							ReferencedRoutines:       tc.referencedRoutines,
							ReferencedPropertyGraphs: tc.referencedGraphs,
						},
					},
				}
				_ = json.NewEncoder(w).Encode(job)
			}))
			defer server.Close()

			restService, err := bigquery.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
			if err != nil {
				t.Fatalf("failed to create bigquery service: %v", err)
			}

			_, errToolbox := bigquerycommon.ValidateQueryAgainstAllowedDatasets(
				context.Background(),
				restService,
				"proj",
				"US",
				tc.sql,
				nil,
				nil,
				mockDatasetValidator{},
				0,
				false,
			)
			if tc.wantErr {
				if errToolbox == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(errToolbox.Error(), tc.wantErrSub) {
					t.Errorf("error = %q, want it to contain %q", errToolbox.Error(), tc.wantErrSub)
				}
			} else if errToolbox != nil {
				t.Fatalf("unexpected error: %v", errToolbox)
			}
		})
	}
}

func TestValidateQueryAgainstAllowedDatasetsScriptAndBypassFixes(t *testing.T) {
	testCases := []struct {
		name             string
		sql              string
		statementType    string
		referencedTables []*bigquery.TableReference
		destinationTable *bigquery.TableReference
		ddlTargetTable   *bigquery.TableReference
		dclTargetDataset *bigquery.DatasetReference
		opts             []bigquerycommon.ValidateOption
		wantErr          bool
		wantErrSub       string
	}{
		{
			name:          "multi-statement SCRIPT is rejected fail-closed",
			sql:           "DECLARE x INT64 DEFAULT 1; SELECT x FROM proj.allowed_ds.t;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "multi-statement scripts ('SCRIPT') are not allowed",
		},
		{
			name:          "BEGIN END SCRIPT is rejected fail-closed",
			sql:           "BEGIN SELECT * FROM proj.allowed_ds.t; END;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "multi-statement scripts ('SCRIPT') are not allowed",
		},
		{
			name:          "EXECUTE IMMEDIATE inside SCRIPT keeps specific error",
			sql:           "BEGIN EXECUTE IMMEDIATE 'SELECT * FROM proj.forbidden_ds.secret'; END;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "EXECUTE IMMEDIATE is not allowed",
		},
		{
			name:          "tuple SET session variable inside SCRIPT rejected",
			sql:           "SET (x, @@dataset_id) = (1, 'forbidden_ds'); SELECT * FROM secret;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "session variable assignment ('SET @@') is not allowed",
		},
		{
			name:          "commented SET session variable in BEGIN block rejected",
			sql:           "BEGIN SET /*c*/ @@dataset_id = 'forbidden_ds'; SELECT * FROM secret; END;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "session variable assignment ('SET @@') is not allowed",
		},
		{
			name:          "labeled SET session variable rejected",
			sql:           "lbl: SET @@dataset_id = 'forbidden_ds';",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "session variable assignment ('SET @@') is not allowed",
		},
		{
			name:          "REPEAT CALL rejected",
			sql:           "REPEAT CALL proj.allowed_ds.p(); UNTIL TRUE END REPEAT;",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "CALL is not allowed",
		},
		{
			name:          "labeled CALL rejected",
			sql:           "lbl: CALL proj.allowed_ds.p();",
			statementType: "SCRIPT",
			wantErr:       true,
			wantErrSub:    "CALL is not allowed",
		},
		{
			name:          "CTE prefix shadowing forbidden dataset rejected",
			sql:           "WITH proj AS (SELECT 1) SELECT * FROM proj.forbidden_ds.secret",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSub:    "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "CTE leaking out of subquery rejected as unqualified",
			sql:           "SELECT * FROM (WITH inner_cte AS (SELECT 1) SELECT * FROM inner_cte) sub JOIN inner_cte ON true",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSub:    "without a dataset qualifier",
		},
		{
			name:          "forward alias cannot bypass unqualified table check",
			sql:           "SELECT * FROM proj.allowed_ds.t AS secret, secret",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr:    true,
			wantErrSub: "without a dataset qualifier",
		},
		{
			name:          "multi-part backtick alias cannot hide forbidden dataset",
			sql:           "SELECT * FROM proj.allowed_ds.t AS `proj.forbidden_ds.secret`, proj.forbidden_ds.secret",
			statementType: "SELECT",
			wantErr:       true,
			wantErrSub:    "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "GRANT ON SCHEMA allowed dataset is permitted",
			sql:           "GRANT `roles/bigquery.dataViewer` ON SCHEMA proj.allowed_ds TO 'user:alice@example.com'",
			statementType: "GRANT_ON_SCHEMA",
			dclTargetDataset: &bigquery.DatasetReference{
				ProjectId: "proj",
				DatasetId: "allowed_ds",
			},
			wantErr: false,
		},
		{
			name:          "disallowed Configuration.Query.DestinationTable on non-SELECT rejected",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "CREATE_TABLE_AS_SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "out",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "disallowed Configuration.Query.DestinationTable on SELECT rejected",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "forbidden_ds",
				TableId:   "out",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "anonymous session DestinationTable on SELECT is permitted",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2c3d4",
				TableId:   "anon_result",
			},
			wantErr: false,
		},
		{
			name:          "cross-project anonymous DestinationTable on SELECT is rejected",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "other-proj",
				DatasetId: "_hidden",
				TableId:   "anon1",
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'other-proj._hidden' is not allowed",
		},
		{
			name:          "DestinationTable with empty ProjectId defaults to query project and is rejected",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{DatasetId: "forbidden_ds", TableId: "out"},
			wantErr:          true,
			wantErrSub:       "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "anonymous DestinationTable with empty ProjectId on SELECT is permitted",
			sql:           "SELECT * FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{DatasetId: "_a1b2c3d4", TableId: "anon_result"},
			wantErr:          false,
		},
		{
			name:          "same-project anonymous DestinationTable on EXPORT_DATA is permitted",
			sql:           "EXPORT DATA OPTIONS(uri='gs://bucket/*.csv', format='CSV') AS SELECT * FROM proj.allowed_ds.t",
			statementType: "EXPORT_DATA",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2",
				TableId:   "anon1",
			},
			wantErr: false,
		},
		{
			name:          "session temp DestinationTable on CREATE_MODEL with option is permitted",
			sql:           "CREATE TEMP MODEL tmp_model_1 OPTIONS(model_type = 'contribution_analysis') AS SELECT * FROM proj.allowed_ds.t",
			statementType: "CREATE_MODEL",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			destinationTable: &bigquery.TableReference{
				ProjectId: "proj",
				DatasetId: "_a1b2c3d4",
				TableId:   "_sess_tmp_model_1",
			},
			opts: []bigquerycommon.ValidateOption{
				bigquerycommon.WithSessionTempObject("tmp_model_1"),
			},
			wantErr: false,
		},
		{
			name:          "GRANT_ON_PROJECT statement type rejected",
			sql:           "GRANT `roles/bigquery.admin` ON PROJECT proj TO 'user:alice@example.com'",
			statementType: "GRANT_ON_PROJECT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'GRANT_ON_PROJECT' are not allowed",
		},
		{
			name:          "REVOKE_ON_PROJECT statement type rejected",
			sql:           "REVOKE `roles/bigquery.admin` ON PROJECT proj FROM 'user:alice@example.com'",
			statementType: "REVOKE_ON_PROJECT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'REVOKE_ON_PROJECT' are not allowed",
		},
		{
			name:          "ALTER_PROJECT statement type rejected",
			sql:           "ALTER PROJECT proj SET OPTIONS()",
			statementType: "ALTER_PROJECT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_PROJECT' are not allowed",
		},
		{
			name:          "ALTER_ORGANIZATION statement type rejected",
			sql:           "ALTER ORGANIZATION SET OPTIONS()",
			statementType: "ALTER_ORGANIZATION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_ORGANIZATION' are not allowed",
		},
		{
			name:          "CREATE_CONNECTION statement type rejected",
			sql:           "CREATE CONNECTION proj.us.conn OPTIONS()",
			statementType: "CREATE_CONNECTION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_CONNECTION' are not allowed",
		},
		{
			name:          "ALTER_CONNECTION statement type rejected",
			sql:           "ALTER CONNECTION proj.us.conn SET OPTIONS()",
			statementType: "ALTER_CONNECTION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_CONNECTION' are not allowed",
		},
		{
			name:          "DROP_CONNECTION statement type rejected",
			sql:           "DROP CONNECTION proj.us.conn",
			statementType: "DROP_CONNECTION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_CONNECTION' are not allowed",
		},
		{
			name:          "CREATE_DATA_POLICY statement type rejected",
			sql:           "CREATE DATA POLICY dp OPTIONS()",
			statementType: "CREATE_DATA_POLICY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_DATA_POLICY' are not allowed",
		},
		{
			name:          "ALTER_DATA_POLICY statement type rejected",
			sql:           "ALTER DATA POLICY dp SET OPTIONS()",
			statementType: "ALTER_DATA_POLICY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_DATA_POLICY' are not allowed",
		},
		{
			name:          "DROP_DATA_POLICY statement type rejected",
			sql:           "DROP DATA POLICY dp",
			statementType: "DROP_DATA_POLICY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_DATA_POLICY' are not allowed",
		},
		{
			name:          "CREATE_CAPACITY statement type rejected",
			sql:           "CREATE CAPACITY proj.us.cap OPTIONS()",
			statementType: "CREATE_CAPACITY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_CAPACITY' are not allowed",
		},
		{
			name:          "ALTER_CAPACITY statement type rejected",
			sql:           "ALTER CAPACITY proj.us.cap SET OPTIONS()",
			statementType: "ALTER_CAPACITY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_CAPACITY' are not allowed",
		},
		{
			name:          "DROP_CAPACITY statement type rejected",
			sql:           "DROP CAPACITY proj.us.cap",
			statementType: "DROP_CAPACITY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_CAPACITY' are not allowed",
		},
		{
			name:          "CREATE_RESERVATION statement type rejected",
			sql:           "CREATE RESERVATION proj.us.res OPTIONS()",
			statementType: "CREATE_RESERVATION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_RESERVATION' are not allowed",
		},
		{
			name:          "ALTER_RESERVATION statement type rejected",
			sql:           "ALTER RESERVATION proj.us.res SET OPTIONS()",
			statementType: "ALTER_RESERVATION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_RESERVATION' are not allowed",
		},
		{
			name:          "DROP_RESERVATION statement type rejected",
			sql:           "DROP RESERVATION proj.us.res",
			statementType: "DROP_RESERVATION",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_RESERVATION' are not allowed",
		},
		{
			name:          "CREATE_ASSIGNMENT statement type rejected",
			sql:           "CREATE ASSIGNMENT proj.us.res.a OPTIONS()",
			statementType: "CREATE_ASSIGNMENT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_ASSIGNMENT' are not allowed",
		},
		{
			name:          "DROP_ASSIGNMENT statement type rejected",
			sql:           "DROP ASSIGNMENT proj.us.res.a",
			statementType: "DROP_ASSIGNMENT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_ASSIGNMENT' are not allowed",
		},
		{
			name:          "ALTER_BI_CAPACITY statement type rejected",
			sql:           "ALTER BI_CAPACITY proj.us.default SET OPTIONS()",
			statementType: "ALTER_BI_CAPACITY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_BI_CAPACITY' are not allowed",
		},
		{
			name:          "GRANT_ON_DATA_POLICY statement type rejected",
			sql:           "GRANT `roles/bigquerydatapolicy.maskedReader` ON DATA POLICY dp TO 'user:alice@example.com'",
			statementType: "GRANT_ON_DATA_POLICY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'GRANT_ON_DATA_POLICY' are not allowed",
		},
		{
			name:          "REVOKE_ON_DATA_POLICY statement type rejected",
			sql:           "REVOKE `roles/bigquerydatapolicy.maskedReader` ON DATA POLICY dp FROM 'user:alice@example.com'",
			statementType: "REVOKE_ON_DATA_POLICY",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'REVOKE_ON_DATA_POLICY' are not allowed",
		},
		{
			name:          "ALTER_ASSIGNMENT statement type rejected",
			sql:           "ALTER ASSIGNMENT proj.us.res.a SET OPTIONS()",
			statementType: "ALTER_ASSIGNMENT",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_ASSIGNMENT' are not allowed",
		},
		{
			name:          "CREATE_RESERVATION_GROUP statement type rejected",
			sql:           "CREATE RESERVATION GROUP proj.us.rg OPTIONS()",
			statementType: "CREATE_RESERVATION_GROUP",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'CREATE_RESERVATION_GROUP' are not allowed",
		},
		{
			name:          "ALTER_RESERVATION_GROUP statement type rejected",
			sql:           "ALTER RESERVATION GROUP proj.us.rg SET OPTIONS()",
			statementType: "ALTER_RESERVATION_GROUP",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'ALTER_RESERVATION_GROUP' are not allowed",
		},
		{
			name:          "DROP_RESERVATION_GROUP statement type rejected",
			sql:           "DROP RESERVATION GROUP proj.us.rg",
			statementType: "DROP_RESERVATION_GROUP",
			wantErr:       true,
			wantErrSub:    "project- or organization-level operations like 'DROP_RESERVATION_GROUP' are not allowed",
		},
		{
			name:          "ASSERT statement type rejected",
			sql:           "ASSERT (SELECT COUNT(*) FROM proj.allowed_ds.t) > 0",
			statementType: "ASSERT",
			wantErr:       true,
			wantErrSub:    "ASSERT statements are not allowed",
		},
		{
			name:          "EXPORT_DATA from allowed dataset is permitted",
			sql:           "EXPORT DATA OPTIONS(uri='gs://bucket/*.csv', format='CSV') AS SELECT * FROM proj.allowed_ds.t",
			statementType: "EXPORT_DATA",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "EXPORT_DATA from forbidden dataset is rejected",
			sql:           "EXPORT DATA OPTIONS(uri='gs://bucket/*.csv', format='CSV') AS SELECT * FROM proj.forbidden_ds.t",
			statementType: "EXPORT_DATA",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "forbidden_ds", TableId: "t"},
			},
			wantErr:    true,
			wantErrSub: "access to dataset 'proj.forbidden_ds' is not allowed",
		},
		{
			name:          "legitimate EXTRACT TRIM SUBSTRING and IS NOT DISTINCT FROM query allowed",
			sql:           "SELECT EXTRACT(YEAR FROM ts), TRIM(a FROM b), SUBSTRING(c FROM 1 FOR 3), a IS NOT DISTINCT FROM b FROM proj.allowed_ds.t",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate WITH RECURSIVE and CTE column list query allowed",
			sql:           "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 5) SELECT * FROM r JOIN proj.allowed_ds.t ON r.n = t.id",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate TABLESAMPLE FOR SYSTEM_TIME and UNNEST WITH OFFSET query allowed",
			sql:           "SELECT x, off FROM proj.allowed_ds.t FOR SYSTEM_TIME AS OF TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL 1 HOUR) TABLESAMPLE SYSTEM (10 PERCENT), UNNEST(t.arr) AS x WITH OFFSET AS off",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate PIVOT query allowed",
			sql:           "SELECT * FROM proj.allowed_ds.t PIVOT(SUM(x) FOR y IN ('a', 'b'))",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate MERGE with INSERT ROW and UPDATE SET allowed",
			sql:           "MERGE proj.allowed_ds.target T USING proj.allowed_ds.source S ON T.id = S.id WHEN MATCHED THEN UPDATE SET T.val = S.val WHEN NOT MATCHED THEN INSERT ROW WHEN NOT MATCHED BY SOURCE THEN DELETE",
			statementType: "MERGE",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "target"},
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "source"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate UPDATE tuple SET allowed",
			sql:           "UPDATE proj.allowed_ds.t SET (a, b) = (@@project_id, 2) WHERE id = 1",
			statementType: "UPDATE",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate VECTOR_SEARCH over allowed tables allowed",
			sql:           "SELECT * FROM VECTOR_SEARCH(TABLE proj.allowed_ds.emb, 'embedding', (SELECT embedding FROM proj.allowed_ds.q), top_k => 5)",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "emb"},
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "q"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate CHANGES TVF over allowed table allowed",
			sql:           "SELECT * FROM CHANGES(TABLE proj.allowed_ds.t, TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL 1 HOUR))",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "unqualified table named changes rejected",
			sql:           "SELECT * FROM changes",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "changes"},
			},
			wantErr:    true,
			wantErrSub: "query references table \"changes\" without a dataset qualifier",
		},
		{
			name:          "legitimate top-level pipe SQL allowed",
			sql:           "FROM proj.allowed_ds.t |> SELECT a, b",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate QUALIFY with array literal allowed",
			sql:           "SELECT a, b FROM proj.allowed_ds.t QUALIFY [a, b] = [1, 2]",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "legitimate DROP TABLE FUNCTION on allowed dataset allowed",
			sql:           "DROP TABLE FUNCTION proj.allowed_ds.my_tvf",
			statementType: "DROP_TABLE_FUNCTION",
			wantErr:       false,
		},
		{
			name:          "legitimate DROP TABLE FUNCTION IF EXISTS on allowed dataset allowed",
			sql:           "DROP TABLE FUNCTION IF EXISTS proj.allowed_ds.my_tvf",
			statementType: "DROP_TABLE_FUNCTION",
			wantErr:       false,
		},
		{
			name:          "legitimate pipe SQL |> WITH CTE and INNER JOIN allowed",
			sql:           "SELECT 1 AS key |> WITH t AS (SELECT 1 AS key, 'v' AS val) |> INNER JOIN t USING (key)",
			statementType: "SELECT",
			wantErr:       false,
		},
		{
			name:          "legitimate pipe SQL |> DROP schema column allowed",
			sql:           "FROM proj.allowed_ds.t |> DROP schema",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr: false,
		},
		{
			name:          "pipe SQL |> CALL unqualified TVF rejected",
			sql:           "FROM proj.allowed_ds.t |> CALL secret_tvf()",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "t"},
			},
			wantErr:    true,
			wantErrSub: "without a dataset qualifier",
		},
		{
			name:          "parenthesized FROM join unqualified table rejected",
			sql:           "SELECT * FROM (secret_table CROSS JOIN proj.allowed_ds.u)",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "secret_table"},
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "u"},
			},
			wantErr:    true,
			wantErrSub: "without a dataset qualifier",
		},
		{
			name:          "comma after CROSS JOIN unqualified table rejected",
			sql:           "SELECT * FROM proj.allowed_ds.a CROSS JOIN proj.allowed_ds.b, secret_table",
			statementType: "SELECT",
			referencedTables: []*bigquery.TableReference{
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "a"},
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "b"},
				{ProjectId: "proj", DatasetId: "allowed_ds", TableId: "secret_table"},
			},
			wantErr:    true,
			wantErrSub: "without a dataset qualifier",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tables/") {
					_ = json.NewEncoder(w).Encode(&bigquery.Table{Type: "TABLE"})
					return
				}
				job := &bigquery.Job{
					Configuration: &bigquery.JobConfiguration{
						Query: &bigquery.JobConfigurationQuery{
							DestinationTable: tc.destinationTable,
						},
					},
					Statistics: &bigquery.JobStatistics{
						Query: &bigquery.JobStatistics2{
							StatementType:    tc.statementType,
							ReferencedTables: tc.referencedTables,
							DdlTargetTable:   tc.ddlTargetTable,
							DclTargetDataset: tc.dclTargetDataset,
						},
					},
				}
				_ = json.NewEncoder(w).Encode(job)
			}))
			defer server.Close()

			restService, err := bigquery.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
			if err != nil {
				t.Fatalf("failed to create bigquery service: %v", err)
			}

			_, errToolbox := bigquerycommon.ValidateQueryAgainstAllowedDatasets(
				context.Background(),
				restService,
				"proj",
				"US",
				tc.sql,
				nil,
				nil,
				mockDatasetValidator{},
				0,
				false,
				tc.opts...,
			)
			if tc.wantErr {
				if errToolbox == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(errToolbox.Error(), tc.wantErrSub) {
					t.Errorf("error = %q, want it to contain %q", errToolbox.Error(), tc.wantErrSub)
				}
			} else if errToolbox != nil {
				t.Fatalf("unexpected error: %v", errToolbox)
			}
		})
	}
}
