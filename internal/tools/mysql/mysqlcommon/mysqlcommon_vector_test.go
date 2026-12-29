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

// vectorTestDriver returns one column with the given database type name and
// scan type. A sql.ColumnType can only be obtained from a driver.
type vectorTestDriver struct {
	typeName string
	scanType reflect.Type
}

func (d vectorTestDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d vectorTestDriver) Driver() driver.Driver                        { return nil }
func (d vectorTestDriver) Prepare(string) (driver.Stmt, error)          { return d, nil }
func (d vectorTestDriver) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (d vectorTestDriver) Close() error                                 { return nil }
func (d vectorTestDriver) NumInput() int                                { return 0 }
func (d vectorTestDriver) Exec([]driver.Value) (driver.Result, error)   { return nil, driver.ErrSkip }
func (d vectorTestDriver) Query([]driver.Value) (driver.Rows, error)    { return d, nil }
func (d vectorTestDriver) Columns() []string                            { return []string{"v"} }
func (d vectorTestDriver) Next([]driver.Value) error                    { return io.EOF }
func (d vectorTestDriver) ColumnTypeDatabaseTypeName(int) string        { return d.typeName }
func (d vectorTestDriver) ColumnTypeScanType(int) reflect.Type          { return d.scanType }

func vectorTestColumnType(t *testing.T, typeName string, scanType reflect.Type) *sql.ColumnType {
	t.Helper()
	db := sql.OpenDB(vectorTestDriver{typeName: typeName, scanType: scanType})
	t.Cleanup(func() { _ = db.Close() })
	rows, err := db.Query("SELECT v")
	if err != nil {
		t.Fatalf("unable to query: %s", err)
	}
	t.Cleanup(func() { _ = rows.Close() })
	colTypes, err := rows.ColumnTypes()
	if err != nil {
		t.Fatalf("unable to get column types: %s", err)
	}
	return colTypes[0]
}

func TestConvertToTypeVector(t *testing.T) {
	bytesType := reflect.TypeOf([]byte{})
	tcs := []struct {
		name     string
		typeName string
		in       []byte
		// want is the expected JSON; empty means the value is returned as a
		// string, as before.
		want string
	}{
		{
			// STRING_TO_VECTOR('[1,2.5,-0.1]'), HEX 0000803F00002040CDCCCCBD
			name:     "VECTOR(3)",
			typeName: "VECTOR",
			in:       []byte{0x00, 0x00, 0x80, 0x3f, 0x00, 0x00, 0x20, 0x40, 0xcd, 0xcc, 0xcc, 0xbd},
			want:     `[1,2.5,-0.1]`,
		},
		{
			name:     "VECTOR with zeros",
			typeName: "VECTOR",
			in:       []byte{0, 0, 0, 0, 0, 0, 0, 0},
			want:     `[0,0]`,
		},
		{
			name:     "VECTOR that is not a whole number of floats is left as before",
			typeName: "VECTOR",
			in:       []byte{0x41, 0x42, 0x43},
			want:     "",
		},
		{
			name:     "VECTOR holding NaN is left as before",
			typeName: "VECTOR",
			in:       []byte{0x00, 0x00, 0xc0, 0x7f},
			want:     "",
		},
		{
			name:     "VARBINARY is not decoded as a vector",
			typeName: "VARBINARY",
			in:       []byte("abcd"),
			want:     `"abcd"`,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			converted, err := mysqlcommon.ConvertToType(vectorTestColumnType(t, tc.typeName, bytesType), tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if tc.want == "" {
				if s, ok := converted.(string); !ok || s != string(tc.in) {
					t.Fatalf("got %#v, want the string %q", converted, tc.in)
				}
				return
			}
			got, err := json.Marshal(converted)
			if err != nil {
				t.Fatalf("unable to marshal result: %s", err)
			}
			if string(got) != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
