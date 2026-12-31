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

// fakeColumn is a driver whose query returns a single column with the given
// type name and scan type. A sql.ColumnType can only come from a driver.
type fakeColumn struct {
	typeName string
	scanType reflect.Type
}

func (c fakeColumn) Connect(context.Context) (driver.Conn, error) { return c, nil }
func (c fakeColumn) Driver() driver.Driver                        { return nil }
func (c fakeColumn) Prepare(string) (driver.Stmt, error)          { return c, nil }
func (c fakeColumn) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }
func (c fakeColumn) Close() error                                 { return nil }
func (c fakeColumn) NumInput() int                                { return 0 }
func (c fakeColumn) Exec([]driver.Value) (driver.Result, error)   { return nil, driver.ErrSkip }
func (c fakeColumn) Query([]driver.Value) (driver.Rows, error)    { return c, nil }
func (c fakeColumn) Columns() []string                            { return []string{"v"} }
func (c fakeColumn) Next([]driver.Value) error                    { return io.EOF }
func (c fakeColumn) ColumnTypeDatabaseTypeName(int) string        { return c.typeName }
func (c fakeColumn) ColumnTypeScanType(int) reflect.Type          { return c.scanType }

func columnType(t *testing.T, typeName string, scanType reflect.Type) *sql.ColumnType {
	t.Helper()
	db := sql.OpenDB(fakeColumn{typeName: typeName, scanType: scanType})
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

func TestConvertToTypeBinary(t *testing.T) {
	bytesType := reflect.TypeOf([]byte{})
	stringType := reflect.TypeOf(sql.NullString{})
	tcs := []struct {
		name     string
		typeName string
		scanType reflect.Type
		in       []byte
		want     string
	}{
		{name: "VARBINARY that is not UTF-8", typeName: "VARBINARY", scanType: bytesType, in: []byte{0x00, 0xff}, want: `"AP8="`},
		{name: "BINARY", typeName: "BINARY", scanType: bytesType, in: []byte{0xde, 0xad, 0xbe, 0xef}, want: `"3q2+7w=="`},
		{name: "BLOB that is valid UTF-8", typeName: "BLOB", scanType: bytesType, in: []byte("Hello"), want: `"SGVsbG8="`},
		{name: "TINYBLOB", typeName: "TINYBLOB", scanType: bytesType, in: []byte{0xff}, want: `"/w=="`},
		{name: "MEDIUMBLOB", typeName: "MEDIUMBLOB", scanType: bytesType, in: []byte{0xff}, want: `"/w=="`},
		{name: "LONGBLOB", typeName: "LONGBLOB", scanType: bytesType, in: []byte{0xff}, want: `"/w=="`},
		{name: "GEOMETRY", typeName: "GEOMETRY", scanType: bytesType, in: []byte{0x00, 0x00, 0x00, 0x00, 0x01, 0x01}, want: `"AAAAAAEB"`},
		{name: "empty VARBINARY", typeName: "VARBINARY", scanType: bytesType, in: []byte{}, want: `""`},
		{name: "VARCHAR stays text", typeName: "VARCHAR", scanType: stringType, in: []byte("Hello"), want: `"Hello"`},
		{name: "TEXT stays text", typeName: "TEXT", scanType: stringType, in: []byte("Hello"), want: `"Hello"`},
		{name: "DECIMAL stays text", typeName: "DECIMAL", scanType: stringType, in: []byte("1.50"), want: `"1.50"`},
		{name: "JSON is still decoded", typeName: "JSON", scanType: stringType, in: []byte(`{"a":"b"}`), want: `{"a":"b"}`},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			converted, err := mysqlcommon.ConvertToType(columnType(t, tc.typeName, tc.scanType), tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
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
