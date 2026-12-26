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

package mysqlcommon_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlcommon"
)

// jsonColumn is a minimal driver that describes its only column the way
// go-sql-driver/mysql describes a JSON column: database type name "JSON" and
// scan type []byte. sql.ColumnType cannot be constructed directly.
type jsonColumn struct{}

func (jsonColumn) Connect(context.Context) (driver.Conn, error) { return jsonColumn{}, nil }
func (jsonColumn) Driver() driver.Driver                        { return nil }
func (jsonColumn) Prepare(string) (driver.Stmt, error)          { return jsonColumn{}, nil }
func (jsonColumn) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (jsonColumn) Close() error                                 { return nil }
func (jsonColumn) NumInput() int                                { return 0 }
func (jsonColumn) Exec([]driver.Value) (driver.Result, error)   { return nil, driver.ErrSkip }
func (jsonColumn) Query([]driver.Value) (driver.Rows, error)    { return jsonColumn{}, nil }
func (jsonColumn) Columns() []string                            { return []string{"doc"} }
func (jsonColumn) Next([]driver.Value) error                    { return io.EOF }
func (jsonColumn) ColumnTypeDatabaseTypeName(int) string        { return "JSON" }
func (jsonColumn) ColumnTypeScanType(int) reflect.Type          { return reflect.TypeOf([]byte{}) }

func TestConvertToTypeJSONKeepsNumbers(t *testing.T) {
	db := sql.OpenDB(jsonColumn{})
	defer db.Close()
	rows, err := db.Query("SELECT doc")
	if err != nil {
		t.Fatalf("unable to query: %s", err)
	}
	defer rows.Close()
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("unable to get column types: %s", err)
	}

	tcs := []struct {
		name string
		in   string
		want string
	}{
		{name: "integer above 2^53", in: `{"id": 9007199254740993}`, want: `{"id":9007199254740993}`},
		{name: "max unsigned 64-bit integer", in: `{"big": 18446744073709551615}`, want: `{"big":18446744073709551615}`},
		{name: "decimal", in: `{"price": 12.5}`, want: `{"price":12.5}`},
		{name: "array and nested object", in: `[1, {"b": [9007199254740993, true, null], "a": "x"}]`, want: `[1,{"a":"x","b":[9007199254740993,true,null]}]`},
		{name: "scalar", in: `9007199254740993`, want: `9007199254740993`},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mysqlcommon.ConvertToType(colTypes[0], []byte(tc.in))
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("unable to marshal result: %s", err)
			}
			if string(encoded) != tc.want {
				t.Errorf("got %s, want %s", encoded, tc.want)
			}
		})
	}

	if _, err := mysqlcommon.ConvertToType(colTypes[0], []byte(`{"id":`)); err == nil {
		t.Errorf("expected an error for invalid JSON")
	}
}
