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

package snowflake

import (
	"testing"

	gosnowflake "github.com/snowflakedb/gosnowflake/v2"
)

func TestSnowflakeDSN(t *testing.T) {
	tcs := []struct {
		desc          string
		account       string
		user          string
		password      string
		database      string
		schema        string
		warehouse     string
		role          string
		wantUser      string
		wantPassword  string
		wantDatabase  string
		wantSchema    string
		wantWarehouse string
		wantRole      string
	}{
		{
			desc:          "ordinary input",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "my_db",
			schema:        "my_schema",
			warehouse:     "MY_WH",
			role:          "ANALYST",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "my_db",
			wantSchema:    "my_schema",
			wantWarehouse: "MY_WH",
			wantRole:      "ANALYST",
		},
		{
			desc:          "empty role omitted",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "my_db",
			schema:        "my_schema",
			warehouse:     "MY_WH",
			role:          "",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "my_db",
			wantSchema:    "my_schema",
			wantWarehouse: "MY_WH",
			wantRole:      "",
		},
		{
			desc:          "empty warehouse defaults to COMPUTE_WH",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "my_db",
			schema:        "my_schema",
			warehouse:     "",
			role:          "ANALYST",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "my_db",
			wantSchema:    "my_schema",
			wantWarehouse: "COMPUTE_WH",
			wantRole:      "ANALYST",
		},
		{
			desc:          "password with DSN delimiters and empty role",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "p@ss/w?rd&role=ACCOUNTADMIN",
			database:      "my_db",
			schema:        "my_schema",
			warehouse:     "MY_WH",
			role:          "",
			wantUser:      "my_user",
			wantPassword:  "p@ss/w?rd&role=ACCOUNTADMIN",
			wantDatabase:  "my_db",
			wantSchema:    "my_schema",
			wantWarehouse: "MY_WH",
			wantRole:      "",
		},
		{
			desc:          "database with query delimiter and empty role",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "db?role=ACCOUNTADMIN",
			schema:        "my_schema",
			warehouse:     "MY_WH",
			role:          "",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "db?role=ACCOUNTADMIN",
			wantSchema:    "my_schema",
			wantWarehouse: "MY_WH",
			wantRole:      "",
		},
		{
			desc:          "warehouse with query delimiter and empty role",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "my_db",
			schema:        "my_schema",
			warehouse:     "wh&role=ACCOUNTADMIN",
			role:          "",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "my_db",
			wantSchema:    "my_schema",
			wantWarehouse: "wh&role=ACCOUNTADMIN",
			wantRole:      "",
		},
		{
			desc:          "schema with query delimiter and empty role",
			account:       "myorg-myaccount",
			user:          "my_user",
			password:      "my_pass",
			database:      "my_db",
			schema:        "sc?role=ACCOUNTADMIN&x=1",
			warehouse:     "MY_WH",
			role:          "",
			wantUser:      "my_user",
			wantPassword:  "my_pass",
			wantDatabase:  "my_db",
			wantSchema:    "sc?role=ACCOUNTADMIN&x=1",
			wantWarehouse: "MY_WH",
			wantRole:      "",
		},
		{
			desc:          "user, password, database, and role with reserved characters",
			account:       "myorg-myaccount",
			user:          "u:ser",
			password:      "p+ss%20word",
			database:      "db+1%20",
			schema:        "my_schema",
			warehouse:     "MY_WH",
			role:          "ANALYST&warehouse=OTHER_WH",
			wantUser:      "u:ser",
			wantPassword:  "p+ss%20word",
			wantDatabase:  "db+1%20",
			wantSchema:    "my_schema",
			wantWarehouse: "MY_WH",
			wantRole:      "ANALYST&warehouse=OTHER_WH",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			dsn := snowflakeDSN(tc.account, tc.user, tc.password, tc.database, tc.schema, tc.warehouse, tc.role)
			cfg, err := gosnowflake.ParseDSN(dsn)
			if err != nil {
				t.Fatalf("ParseDSN(%q) returned unexpected error: %v", dsn, err)
			}
			if cfg.Account != tc.account {
				t.Errorf("Account = %q, want %q", cfg.Account, tc.account)
			}
			if cfg.User != tc.wantUser {
				t.Errorf("User = %q, want %q", cfg.User, tc.wantUser)
			}
			if cfg.Password != tc.wantPassword {
				t.Errorf("Password = %q, want %q", cfg.Password, tc.wantPassword)
			}
			if cfg.Database != tc.wantDatabase {
				t.Errorf("Database = %q, want %q", cfg.Database, tc.wantDatabase)
			}
			if cfg.Schema != tc.wantSchema {
				t.Errorf("Schema = %q, want %q", cfg.Schema, tc.wantSchema)
			}
			if cfg.Warehouse != tc.wantWarehouse {
				t.Errorf("Warehouse = %q, want %q", cfg.Warehouse, tc.wantWarehouse)
			}
			if cfg.Role != tc.wantRole {
				t.Errorf("Role = %q, want %q", cfg.Role, tc.wantRole)
			}
		})
	}
}
