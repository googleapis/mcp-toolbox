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

package mysql_test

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
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlexecutesql"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlgetqueryplan"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllistactivequeries"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllistalllocks"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllisttablefragmentation"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllisttables"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllisttablesmissinguniqueindexes"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqllisttablestats"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlshowquerystats"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlsql"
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

// TestCompatibleSources pins which of the sources in allSources each MySQL
// tool accepts, so that a change to a tool's compatibleSource interface or to
// one of those sources' method sets cannot add or drop a pairing unnoticed.
func TestCompatibleSources(t *testing.T) {
	// MindsDB runs MySQL statements but has no database name, performance
	// schema or server version to report, so the tools that need those do not
	// accept it.
	mysqlSources := []string{"mysql", "cloud-sql-mysql"}
	mysqlAndMindsDB := []string{"mysql", "cloud-sql-mysql", "mindsdb"}
	tcs := []struct {
		name       string
		tool       sourceValidator
		compatible []string
	}{
		{name: "mysql-execute-sql", tool: mysqlexecutesql.Tool{}, compatible: mysqlAndMindsDB},
		{name: "mysql-get-query-plan", tool: mysqlgetqueryplan.Tool{}, compatible: mysqlAndMindsDB},
		// mysql-list-active-queries accepts any source with the marker and RunSQL
		// here, but its Invoke picks a statement by source type and returns
		// "unsupported source type" for anything except mysql and
		// cloud-sql-mysql, so the mindsdb pairing fails when the tool is called.
		{name: "mysql-list-active-queries", tool: mysqllistactivequeries.Tool{}, compatible: mysqlAndMindsDB},
		{name: "mysql-list-all-locks", tool: mysqllistalllocks.Tool{}, compatible: mysqlSources},
		{name: "mysql-list-table-fragmentation", tool: mysqllisttablefragmentation.Tool{}, compatible: mysqlAndMindsDB},
		{name: "mysql-list-table-stats", tool: mysqllisttablestats.Tool{}, compatible: mysqlSources},
		{name: "mysql-list-tables", tool: mysqllisttables.Tool{}, compatible: mysqlAndMindsDB},
		{name: "mysql-list-tables-missing-unique-indexes", tool: mysqllisttablesmissinguniqueindexes.Tool{}, compatible: mysqlAndMindsDB},
		{name: "mysql-show-query-stats", tool: mysqlshowquerystats.Tool{}, compatible: mysqlSources},
		{name: "mysql-sql", tool: mysqlsql.Tool{}, compatible: mysqlAndMindsDB},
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
