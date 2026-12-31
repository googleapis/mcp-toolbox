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

package postgres_test

import (
	"slices"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/alloydbpg"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqlmysql"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudsqlpg"
	"github.com/googleapis/mcp-toolbox/internal/sources/cockroachdb"
	"github.com/googleapis/mcp-toolbox/internal/sources/mindsdb"
	"github.com/googleapis/mcp-toolbox/internal/sources/mysql"
	"github.com/googleapis/mcp-toolbox/internal/sources/postgres"
	"github.com/googleapis/mcp-toolbox/internal/tools/alloydbainl"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistapplyspec"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistdefinespec"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistdeletespec"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistgeneratequery"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistgetspec"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistimprovequeryrecall"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistlistspecs"
	"github.com/googleapis/mcp-toolbox/internal/tools/cloudsqlpg/vectorassistmodifyspec"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresdatabaseoverview"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresexecutesql"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresgetcolumncardinality"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistactivequeries"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistavailableextensions"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistdatabasestats"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistindexes"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistinstalledextensions"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistlocks"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistpgsettings"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistpublicationtables"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistquerystats"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistroles"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistschemas"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistsequences"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresliststoredprocedure"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslisttables"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslisttablespaces"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslisttablestats"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslisttriggers"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslistviews"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgreslongrunningtransactions"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresreplicationstats"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgressql"
)

// allSources lists the sources this test checks. Add a source here when it
// gains a dialect marker; a source that is not listed is not covered.
// ValidateSource only inspects the source's method set, so zero values are
// enough.
var allSources = map[string]sources.Source{
	"postgres":           &postgres.Source{},
	"alloydb-postgres":   &alloydbpg.Source{},
	"cloud-sql-postgres": &cloudsqlpg.Source{},
	"cockroachdb":        &cockroachdb.Source{},
	"mysql":              &mysql.Source{},
	"cloud-sql-mysql":    &cloudsqlmysql.Source{},
	"mindsdb":            &mindsdb.Source{},
}

type sourceValidator interface {
	ValidateSource(sources.Source) error
}

// TestCompatibleSources pins which of the sources in allSources each Postgres
// tool accepts, so that a change to a tool's compatibleSource interface or to
// one of those sources' method sets cannot add or drop a pairing unnoticed.
func TestCompatibleSources(t *testing.T) {
	postgresSources := []string{"postgres", "alloydb-postgres", "cloud-sql-postgres"}
	tcs := []struct {
		name       string
		tool       sourceValidator
		compatible []string
	}{
		{name: "alloydb-ai-nl", tool: alloydbainl.Tool{}, compatible: postgresSources},
		{name: "postgres-database-overview", tool: postgresdatabaseoverview.Tool{}, compatible: postgresSources},
		{name: "postgres-execute-sql", tool: postgresexecutesql.Tool{}, compatible: postgresSources},
		{name: "postgres-get-column-cardinality", tool: postgresgetcolumncardinality.Tool{}, compatible: postgresSources},
		{name: "postgres-list-active-queries", tool: postgreslistactivequeries.Tool{}, compatible: postgresSources},
		{name: "postgres-list-available-extensions", tool: postgreslistavailableextensions.Tool{}, compatible: postgresSources},
		{name: "postgres-list-database-stats", tool: postgreslistdatabasestats.Tool{}, compatible: postgresSources},
		{name: "postgres-list-indexes", tool: postgreslistindexes.Tool{}, compatible: postgresSources},
		{name: "postgres-list-installed-extensions", tool: postgreslistinstalledextensions.Tool{}, compatible: postgresSources},
		{name: "postgres-list-locks", tool: postgreslistlocks.Tool{}, compatible: postgresSources},
		{name: "postgres-list-pg-settings", tool: postgreslistpgsettings.Tool{}, compatible: postgresSources},
		{name: "postgres-list-publication-tables", tool: postgreslistpublicationtables.Tool{}, compatible: postgresSources},
		{name: "postgres-list-query-stats", tool: postgreslistquerystats.Tool{}, compatible: postgresSources},
		{name: "postgres-list-roles", tool: postgreslistroles.Tool{}, compatible: postgresSources},
		{name: "postgres-list-schemas", tool: postgreslistschemas.Tool{}, compatible: postgresSources},
		{name: "postgres-list-sequences", tool: postgreslistsequences.Tool{}, compatible: postgresSources},
		{name: "postgres-list-stored-procedure", tool: postgresliststoredprocedure.Tool{}, compatible: postgresSources},
		{name: "postgres-list-table-stats", tool: postgreslisttablestats.Tool{}, compatible: postgresSources},
		{name: "postgres-list-tables", tool: postgreslisttables.Tool{}, compatible: postgresSources},
		{name: "postgres-list-tablespaces", tool: postgreslisttablespaces.Tool{}, compatible: postgresSources},
		{name: "postgres-list-triggers", tool: postgreslisttriggers.Tool{}, compatible: postgresSources},
		{name: "postgres-list-views", tool: postgreslistviews.Tool{}, compatible: postgresSources},
		{name: "postgres-long-running-transactions", tool: postgreslongrunningtransactions.Tool{}, compatible: postgresSources},
		{name: "postgres-replication-stats", tool: postgresreplicationstats.Tool{}, compatible: postgresSources},
		{name: "postgres-sql", tool: postgressql.Tool{}, compatible: postgresSources},
		{name: "vector-assist-apply-spec", tool: vectorassistapplyspec.Tool{}, compatible: postgresSources},
		{name: "vector-assist-define-spec", tool: vectorassistdefinespec.Tool{}, compatible: postgresSources},
		{name: "vector-assist-delete-spec", tool: vectorassistdeletespec.Tool{}, compatible: postgresSources},
		{name: "vector-assist-generate-query", tool: vectorassistgeneratequery.Tool{}, compatible: postgresSources},
		{name: "vector-assist-get-spec", tool: vectorassistgetspec.Tool{}, compatible: postgresSources},
		{name: "vector-assist-improve-query-recall", tool: vectorassistimprovequeryrecall.Tool{}, compatible: postgresSources},
		{name: "vector-assist-list-specs", tool: vectorassistlistspecs.Tool{}, compatible: postgresSources},
		{name: "vector-assist-modify-spec", tool: vectorassistmodifyspec.Tool{}, compatible: postgresSources},
	}
	for _, tc := range tcs {
		for sourceType, source := range allSources {
			t.Run(tc.name+"/"+sourceType, func(t *testing.T) {
				want := slices.Contains(tc.compatible, sourceType)
				err := tc.tool.ValidateSource(source)
				if got := err == nil; got != want {
					t.Errorf("ValidateSource() compatible = %t, want %t (err: %v)", got, want, err)
				}
			})
		}
	}
}
