// Copyright 2025 Google LLC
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

package mysqlcommon

import (
	"database/sql"
	"encoding/json"
	"reflect"
)

// ConvertToType handles casting mysql returns to the right type
// types for mysql driver: https://github.com/go-sql-driver/mysql/blob/v1.9.3/fields.go
// all numeric type or unknown type will be return as is.
func ConvertToType(t *sql.ColumnType, v any) (any, error) {
	return convertValue(t.ScanType(), t.DatabaseTypeName(), v)
}

func convertValue(scanType reflect.Type, dbType string, v any) (any, error) {
	switch scanType {
	case reflect.TypeOf(""), reflect.TypeOf([]byte{}), reflect.TypeOf(sql.NullString{}):
		// unmarshal JSON data before returning to prevent double marshaling
		if dbType == "JSON" {
			// unmarshal JSON data before storing to prevent double marshaling
			var unmarshaledData any
			err := json.Unmarshal(v.([]byte), &unmarshaledData)
			if err != nil {
				return nil, err
			}
			return unmarshaledData, nil
		}
		return string(v.([]byte)), nil
	default:
		// The driver returns an UNSIGNED BIGINT above math.MaxInt64 as its
		// decimal digits in a []byte, which encoding/json would write as base64.
		if b, ok := v.([]byte); ok && dbType == "UNSIGNED BIGINT" {
			return json.Number(b), nil
		}
		return v, nil
	}
}
