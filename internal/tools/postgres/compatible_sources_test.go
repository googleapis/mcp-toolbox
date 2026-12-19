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

// allSources holds one instance of every source that a Postgres tool could
// plausibly be paired with. ValidateSource only inspects the source's method
// set, so zero values are enough.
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

// TestCompatibleSources pins which sources each Postgres tool accepts, so that
// a change to a tool's compatibleSource interface or to a source's method set
// cannot add or drop a pairing unnoticed.
func TestCompatibleSources(t *testing.T) {
	postgresSources := []string{"postgres", "alloydb-postgres", "cloud-sql-postgres"}
	tcs := map[string]struct {
		tool       sourceValidator
		compatible []string
	}{
		"alloydb-ai-nl":                      {alloydbainl.Tool{}, postgresSources},
		"postgres-database-overview":         {postgresdatabaseoverview.Tool{}, postgresSources},
		"postgres-execute-sql":               {postgresexecutesql.Tool{}, postgresSources},
		"postgres-get-column-cardinality":    {postgresgetcolumncardinality.Tool{}, postgresSources},
		"postgres-list-active-queries":       {postgreslistactivequeries.Tool{}, postgresSources},
		"postgres-list-available-extensions": {postgreslistavailableextensions.Tool{}, postgresSources},
		"postgres-list-database-stats":       {postgreslistdatabasestats.Tool{}, postgresSources},
		"postgres-list-indexes":              {postgreslistindexes.Tool{}, postgresSources},
		"postgres-list-installed-extensions": {postgreslistinstalledextensions.Tool{}, postgresSources},
		"postgres-list-locks":                {postgreslistlocks.Tool{}, postgresSources},
		"postgres-list-pg-settings":          {postgreslistpgsettings.Tool{}, postgresSources},
		"postgres-list-publication-tables":   {postgreslistpublicationtables.Tool{}, postgresSources},
		"postgres-list-query-stats":          {postgreslistquerystats.Tool{}, postgresSources},
		"postgres-list-roles":                {postgreslistroles.Tool{}, postgresSources},
		"postgres-list-schemas":              {postgreslistschemas.Tool{}, postgresSources},
		"postgres-list-sequences":            {postgreslistsequences.Tool{}, postgresSources},
		"postgres-list-stored-procedure":     {postgresliststoredprocedure.Tool{}, postgresSources},
		"postgres-list-table-stats":          {postgreslisttablestats.Tool{}, postgresSources},
		"postgres-list-tables":               {postgreslisttables.Tool{}, postgresSources},
		"postgres-list-tablespaces":          {postgreslisttablespaces.Tool{}, postgresSources},
		"postgres-list-triggers":             {postgreslisttriggers.Tool{}, postgresSources},
		"postgres-list-views":                {postgreslistviews.Tool{}, postgresSources},
		"postgres-long-running-transactions": {postgreslongrunningtransactions.Tool{}, postgresSources},
		"postgres-replication-stats":         {postgresreplicationstats.Tool{}, postgresSources},
		"postgres-sql":                       {postgressql.Tool{}, postgresSources},
		"vector-assist-apply-spec":           {vectorassistapplyspec.Tool{}, postgresSources},
		"vector-assist-define-spec":          {vectorassistdefinespec.Tool{}, postgresSources},
		"vector-assist-delete-spec":          {vectorassistdeletespec.Tool{}, postgresSources},
		"vector-assist-generate-query":       {vectorassistgeneratequery.Tool{}, postgresSources},
		"vector-assist-get-spec":             {vectorassistgetspec.Tool{}, postgresSources},
		"vector-assist-improve-query-recall": {vectorassistimprovequeryrecall.Tool{}, postgresSources},
		"vector-assist-list-specs":           {vectorassistlistspecs.Tool{}, postgresSources},
		"vector-assist-modify-spec":          {vectorassistmodifyspec.Tool{}, postgresSources},
	}
	for toolType, tc := range tcs {
		for sourceType, source := range allSources {
			t.Run(toolType+"/"+sourceType, func(t *testing.T) {
				want := slices.Contains(tc.compatible, sourceType)
				err := tc.tool.ValidateSource(source)
				if got := err == nil; got != want {
					t.Errorf("ValidateSource() compatible = %t, want %t (err: %v)", got, want, err)
				}
			})
		}
	}
}
