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

// allSources holds one instance of every source that a MySQL tool could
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

// TestCompatibleSources pins which sources each MySQL tool accepts, so that a
// change to a tool's compatibleSource interface or to a source's method set
// cannot add or drop a pairing unnoticed.
func TestCompatibleSources(t *testing.T) {
	// MindsDB runs MySQL statements but has no database name, performance
	// schema or server version to report, so the tools that need those do not
	// accept it.
	mysqlSources := []string{"mysql", "cloud-sql-mysql"}
	mysqlAndMindsDB := []string{"mysql", "cloud-sql-mysql", "mindsdb"}
	tcs := map[string]struct {
		tool       sourceValidator
		compatible []string
	}{
		"mysql-execute-sql":                        {mysqlexecutesql.Tool{}, mysqlAndMindsDB},
		"mysql-get-query-plan":                     {mysqlgetqueryplan.Tool{}, mysqlAndMindsDB},
		"mysql-list-active-queries":                {mysqllistactivequeries.Tool{}, mysqlAndMindsDB},
		"mysql-list-all-locks":                     {mysqllistalllocks.Tool{}, mysqlSources},
		"mysql-list-table-fragmentation":           {mysqllisttablefragmentation.Tool{}, mysqlAndMindsDB},
		"mysql-list-table-stats":                   {mysqllisttablestats.Tool{}, mysqlSources},
		"mysql-list-tables":                        {mysqllisttables.Tool{}, mysqlAndMindsDB},
		"mysql-list-tables-missing-unique-indexes": {mysqllisttablesmissinguniqueindexes.Tool{}, mysqlAndMindsDB},
		"mysql-show-query-stats":                   {mysqlshowquerystats.Tool{}, mysqlSources},
		"mysql-sql":                                {mysqlsql.Tool{}, mysqlAndMindsDB},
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
