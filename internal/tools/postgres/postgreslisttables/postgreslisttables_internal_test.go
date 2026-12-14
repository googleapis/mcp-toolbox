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

package postgreslisttables

import (
	"reflect"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
)

func TestExtractCompactDDLRows(t *testing.T) {
	row1 := orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: "CREATE TABLE public.users (id integer NOT NULL, PRIMARY KEY (id));"}}}
	rowNil := orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: nil}}}
	rowEmpty := orderedmap.Row{Columns: []orderedmap.Column{{Name: "ddl", Value: ""}}}
	rowPtr := &orderedmap.Row{Columns: []orderedmap.Column{{Name: "DDL", Value: "CREATE TABLE public.orders (id integer NOT NULL);"}}}
	rowMap := map[string]any{"ddl": "CREATE TABLE public.items (id integer NOT NULL);"}

	got := extractCompactDDLRows([]any{row1, rowNil, rowEmpty, rowPtr, rowMap})
	want := []any{
		"CREATE TABLE public.users (id integer NOT NULL, PRIMARY KEY (id));",
		"CREATE TABLE public.orders (id integer NOT NULL);",
		"CREATE TABLE public.items (id integer NOT NULL);",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractCompactDDLRows() = %#v, want %#v", got, want)
	}
	if empty := extractCompactDDLRows("not-a-slice"); len(empty) != 0 {
		t.Fatalf("expected empty slice for non-slice input, got %#v", empty)
	}
}
