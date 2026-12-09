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

package oracle

import (
	"testing"

	"github.com/godror/godror"
)

func TestBuildGodrorConnString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		user          string
		password      string
		connectString string
		legacyDSN     string
	}{
		{
			name:          "ordinary values",
			user:          "scott",
			password:      "tiger",
			connectString: "dbhost:1521/XEPDB1",
			legacyDSN:     `user="scott" password="tiger" connectString="dbhost:1521/XEPDB1"`,
		},
		{
			name:          "TNS descriptor connect string",
			user:          "scott",
			password:      "tiger",
			connectString: "(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=h)(PORT=1521))(CONNECT_DATA=(SERVICE_NAME=s)))",
			legacyDSN:     `user="scott" password="tiger" connectString="(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=h)(PORT=1521))(CONNECT_DATA=(SERVICE_NAME=s)))"`,
		},
		{
			name:          "password with quote and backslash",
			user:          "scott",
			password:      `p"a\ss\"w\`,
			connectString: "dbhost:1521/XEPDB1",
		},
		{
			name:          "password attempting libDir parameter injection",
			user:          "scott",
			password:      `x" libDir="/tmp/evil`,
			connectString: "dbhost:1521/XEPDB1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dsn := buildGodrorConnString(tc.user, tc.password, tc.connectString)
			p, err := godror.ParseDSN(dsn)
			if err != nil {
				t.Fatalf("godror.ParseDSN(%q) error = %v", dsn, err)
			}

			if p.Username != tc.user {
				t.Errorf("Username = %q, want %q", p.Username, tc.user)
			}
			if gotPass := p.Password.Secret(); gotPass != tc.password {
				t.Errorf("Password = %q, want %q", gotPass, tc.password)
			}
			if p.ConnectString != tc.connectString {
				t.Errorf("ConnectString = %q, want %q", p.ConnectString, tc.connectString)
			}
			if p.LibDir != "" {
				t.Errorf("LibDir = %q, want empty", p.LibDir)
			}

			if tc.legacyDSN != "" {
				legacyP, err := godror.ParseDSN(tc.legacyDSN)
				if err != nil {
					t.Fatalf("godror.ParseDSN(legacy %q) error = %v", tc.legacyDSN, err)
				}
				if p.StringWithPassword() != legacyP.StringWithPassword() {
					t.Errorf("StringWithPassword() = %q, want legacy equivalent %q", p.StringWithPassword(), legacyP.StringWithPassword())
				}
			}
		})
	}
}
