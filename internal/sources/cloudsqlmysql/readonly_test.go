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

package cloudsqlmysql

import (
	"net/url"
	"strings"
	"testing"

	gomysql "github.com/go-sql-driver/mysql"
)

func TestBuildDSNReadOnly(t *testing.T) {
	const readOnlyAttr = ",read_only_connection:true"

	tests := []struct {
		name         string
		user         string
		pass         string
		useIAM       bool
		readOnly     bool
		wantDSN      string
		wantReadOnly bool
	}{
		{
			name:         "password auth with readOnly true",
			user:         "dbuser",
			pass:         "dbpass",
			useIAM:       false,
			readOnly:     true,
			wantDSN:      "dbuser:dbpass@cloudsql-mysql-test(my-proj:us-central1:my-inst)/mydb?parseTime=true&connectionAttributes=program_name:test-agent,read_only_connection:true",
			wantReadOnly: true,
		},
		{
			name:         "password auth with readOnly false",
			user:         "dbuser",
			pass:         "dbpass",
			useIAM:       false,
			readOnly:     false,
			wantDSN:      "dbuser:dbpass@cloudsql-mysql-test(my-proj:us-central1:my-inst)/mydb?parseTime=true&connectionAttributes=program_name:test-agent",
			wantReadOnly: false,
		},
		{
			name:         "IAM auth with readOnly true",
			user:         "iam-user@example.com",
			pass:         "",
			useIAM:       true,
			readOnly:     true,
			wantDSN:      "iam-user@example.com@cloudsql-mysql-test(my-proj:us-central1:my-inst)/mydb?parseTime=true&connectionAttributes=program_name:test-agent,read_only_connection:true",
			wantReadOnly: true,
		},
		{
			name:         "IAM auth with readOnly false",
			user:         "iam-user@example.com",
			pass:         "",
			useIAM:       true,
			readOnly:     false,
			wantDSN:      "iam-user@example.com@cloudsql-mysql-test(my-proj:us-central1:my-inst)/mydb?parseTime=true&connectionAttributes=program_name:test-agent",
			wantReadOnly: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dsn := buildDSN(tc.user, tc.pass, "cloudsql-mysql-test", "my-proj", "us-central1", "my-inst", "mydb", "test-agent", tc.useIAM, tc.readOnly)
			if dsn != tc.wantDSN {
				t.Errorf("buildDSN() = %q, want %q", dsn, tc.wantDSN)
			}

			_, rawQuery, ok := strings.Cut(dsn, "?")
			if !ok {
				t.Fatalf("buildDSN() = %q missing query string", dsn)
			}
			query, err := url.ParseQuery(rawQuery)
			if err != nil {
				t.Fatalf("url.ParseQuery(%q) error = %v", rawQuery, err)
			}
			cfg, err := gomysql.ParseDSN(dsn)
			if err != nil {
				t.Fatalf("mysql.ParseDSN(%q) error = %v", dsn, err)
			}
			if !cfg.ParseTime {
				t.Errorf("buildDSN() = %q, want parseTime=true so that DATE, DATETIME and TIMESTAMP values are returned as time.Time", dsn)
			}
			connAttrs := query.Get("connectionAttributes")
			hasReadOnly := strings.Contains(connAttrs, readOnlyAttr)
			if hasReadOnly != tc.wantReadOnly {
				t.Errorf("connectionAttributes %q contains %q = %v, want %v", connAttrs, readOnlyAttr, hasReadOnly, tc.wantReadOnly)
			}
			if !tc.wantReadOnly && strings.Contains(connAttrs, "read_only_connection") {
				t.Errorf("connectionAttributes %q unexpectedly contains read_only_connection when readOnly is false", connAttrs)
			}
		})
	}
}
