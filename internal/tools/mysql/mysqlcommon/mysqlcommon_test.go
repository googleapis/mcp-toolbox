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

package mysqlcommon

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
)

func TestConvertValueUnsignedBigint(t *testing.T) {
	uint64Type := reflect.TypeOf(uint64(0))
	nullUint64Type := reflect.TypeOf(sql.Null[uint64]{})
	tcs := []struct {
		name     string
		scanType reflect.Type
		in       any
		want     string
	}{
		{
			name:     "above max int64",
			scanType: uint64Type,
			in:       []byte("9223372036854775808"),
			want:     "9223372036854775808",
		},
		{
			name:     "max uint64",
			scanType: uint64Type,
			in:       []byte("18446744073709551615"),
			want:     "18446744073709551615",
		},
		{
			name:     "nullable column",
			scanType: nullUint64Type,
			in:       []byte("18446744073709551615"),
			want:     "18446744073709551615",
		},
		{
			name:     "fits int64",
			scanType: uint64Type,
			in:       int64(9223372036854775807),
			want:     "9223372036854775807",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, err := convertValue(tc.scanType, "UNSIGNED BIGINT", tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("unable to marshal %v: %v", got, err)
			}
			if string(b) != tc.want {
				t.Fatalf("got %s, want %s", b, tc.want)
			}
		})
	}
}

func TestConvertValueStrings(t *testing.T) {
	got, err := convertValue(reflect.TypeOf(sql.NullString{}), "VARCHAR", []byte("abc"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "abc" {
		t.Fatalf("got %v, want abc", got)
	}
	got, err = convertValue(reflect.TypeOf(sql.NullString{}), "JSON", []byte(`{"a":1}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(got, map[string]any{"a": float64(1)}) {
		t.Fatalf("got %v, want map[a:1]", got)
	}
}
