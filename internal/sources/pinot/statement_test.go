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

package pinot

import "testing"

func TestIsReadOnlyStatement(t *testing.T) {
	tcs := []struct {
		statement string
		want      bool
	}{
		{"SELECT * FROM t", true},
		{"select * from t;", true},
		{"  \n\tSELECT 1", true},
		{"(SELECT 1)", true},
		{"WITH x AS (SELECT 1) SELECT * FROM x", true},
		{"EXPLAIN PLAN FOR SELECT COUNT(*) FROM t", true},
		{"SET useMultistageEngine = true; SELECT 1", true},
		{"SET a = 1; SET b = 'x;y'; SELECT 1", true},
		{"-- a comment\nSELECT 1", true},
		{"/* a ; comment */ SELECT 1 -- trailing", true},
		{"SELECT 'a;b' FROM t", true},
		{"SELECT \"weird;name\" FROM t", true},
		{"SELECT 'it''s' FROM t; ", true},

		{"", false},
		{";", false},
		{"INSERT INTO t FROM FILE 's3://bucket/path'", false},
		{"insert into t from file 's3://bucket/path'", false},
		{"SET a = 1; INSERT INTO t FROM FILE 's3://bucket/path'", false},
		{"SELECT 1; INSERT INTO t FROM FILE 's3://bucket/path'", false},
		{"/* SELECT */ INSERT INTO t FROM FILE 's3://bucket/path'", false},
		{"SET a = 'unterminated; SELECT 1", false},
		{"SET a = 1", false},
		{"DELETE FROM t", false},
		{"SELECTX 1", false},
	}
	for _, tc := range tcs {
		t.Run(tc.statement, func(t *testing.T) {
			if got := IsReadOnlyStatement(tc.statement); got != tc.want {
				t.Fatalf("IsReadOnlyStatement(%q) = %t, want %t", tc.statement, got, tc.want)
			}
		})
	}
}
