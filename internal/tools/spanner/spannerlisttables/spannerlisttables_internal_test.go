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

package spannerlisttables

import (
	"reflect"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestCompactStatementsUseValidInterleaveSyntax(t *testing.T) {
	for name, stmt := range map[string]string{
		"googlesql":  compactGoogleSQLStatement,
		"postgresql": compactPostgresqlStatement,
	} {
		if strings.Contains(stmt, "INTERLEAVED") {
			t.Errorf("%s compact statement contains invalid keyword INTERLEAVED; must be INTERLEAVE", name)
		}
		if !strings.Contains(stmt, "INTERLEAVE_TYPE") {
			t.Errorf("%s compact statement missing INTERLEAVE_TYPE support", name)
		}
	}
}

func TestExtractCompactDDLRows(t *testing.T) {
	var typedNilVal *structpb.Value
	rows := []any{
		orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: structpb.NewStringValue("CREATE TABLE users (id INT64 NOT NULL) PRIMARY KEY (id);")}}},
		orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: structpb.NewNullValue()}}},
		orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: typedNilVal}}},
		&orderedmap.Row{Columns: []orderedmap.Column{{Name: "DDL", Value: "CREATE TABLE orders (id INT64 NOT NULL) PRIMARY KEY (id);"}}},
		map[string]any{"ddl": "CREATE TABLE items (id INT64 NOT NULL) PRIMARY KEY (id);"},
	}
	got := extractCompactDDLRows(rows)
	want := []any{
		"CREATE TABLE users (id INT64 NOT NULL) PRIMARY KEY (id);",
		"CREATE TABLE orders (id INT64 NOT NULL) PRIMARY KEY (id);",
		"CREATE TABLE items (id INT64 NOT NULL) PRIMARY KEY (id);",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractCompactDDLRows() = %#v, want %#v", got, want)
	}
	if empty := extractCompactDDLRows(nil); len(empty) != 0 {
		t.Fatalf("expected empty slice for nil input, got %#v", empty)
	}
}
