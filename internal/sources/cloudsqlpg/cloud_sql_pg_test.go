// Copyright 2024 Google LLC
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

package cloudsqlpg

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseFromYamlCloudSQLPg(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "public",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "public ipType",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			ipType: Public
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "public",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "private ipType",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			ipType: private 
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "private",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "psc ipType",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			ipType: psc 
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "psc",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "readOnly set to true",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			database: my_db
			user: my_user
			password: my_pass
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "public",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
					ReadOnly: true,
				},
			},
		},
		{
			desc: "readOnly set to false",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			database: my_db
			user: my_user
			password: my_pass
			readOnly: false
			`,
			want: map[string]sources.SourceConfig{
				"my-pg-instance": Config{
					Name:     "my-pg-instance",
					Type:     SourceType,
					Project:  "my-project",
					Region:   "my-region",
					Instance: "my-instance",
					IPType:   "public",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
					ReadOnly: false,
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
			}
		})
	}

}

func TestCloudSQLPgSource_IsReadOnly(t *testing.T) {
	srcReadOnly := &Source{
		Config: Config{ReadOnly: true},
	}
	if !srcReadOnly.IsReadOnly() {
		t.Errorf("expected IsReadOnly() to be true")
	}

	srcWrite := &Source{
		Config: Config{ReadOnly: false},
	}
	if srcWrite.IsReadOnly() {
		t.Errorf("expected IsReadOnly() to be false")
	}
}

func TestFailParseFromYaml(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "invalid ipType",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			ipType: fail 
			database: my_db
			user: my_user
			password: my_pass
			`,
			err: "error unmarshaling source: unable to parse source \"my-pg-instance\" as \"cloud-sql-postgres\": ipType invalid: must be one of \"public\", \"private\", or \"psc\"",
		},
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			project: my-project
			region: my-region
			instance: my-instance
			database: my_db
			user: my_user
			password: my_pass
			foo: bar
			`,
			err: "error unmarshaling source: unable to parse source \"my-pg-instance\" as \"cloud-sql-postgres\": [2:1] unknown field \"foo\"\n   1 | database: my_db\n>  2 | foo: bar\n       ^\n   3 | instance: my-instance\n   4 | name: my-pg-instance\n   5 | password: my_pass\n   6 | ",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-pg-instance
			type: cloud-sql-postgres
			region: my-region
			instance: my-instance
			database: my_db
			user: my_user
			password: my_pass
			`,
			err: "error unmarshaling source: unable to parse source \"my-pg-instance\" as \"cloud-sql-postgres\": Key: 'Config.Project' Error:Field validation for 'Project' failed on the 'required' tag",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

func TestGetConnectionConfigEscaping(t *testing.T) {
	// Clear libpq env vars that CI runners (such as windows-latest) may set,
	// so ParseConfig reflects only the DSN returned by getConnectionConfig.
	for _, env := range []string{"PGPASSWORD", "PGPASSFILE", "PGHOST", "PGOPTIONS", "PGSSLMODE", "PGAPPNAME", "PGUSER", "PGDATABASE"} {
		t.Setenv(env, "")
	}

	const hostileUserAgent = `v1\' host=evil.example.com sslmode=require options='-c search_path=evil`

	tests := []struct {
		name       string
		user       string
		pass       string
		dbname     string
		userAgent  string // version passed to util.WithUserAgent; "test-agent" if empty
		readOnly   bool
		wantUseIAM bool
	}{
		{
			name:       "ordinary password auth",
			user:       "dbuser",
			pass:       "dbpass",
			dbname:     "testdb",
			wantUseIAM: false,
		},
		{
			name:       "ordinary IAM auth with username",
			user:       "iam-user@example.com",
			pass:       "",
			dbname:     "testdb",
			wantUseIAM: true,
		},
		{
			name:       "password with spaces quotes and injected parameters",
			user:       "dbuser",
			pass:       "p w' sslmode=require host=evil.example.com",
			dbname:     "testdb",
			wantUseIAM: false,
		},
		{
			name:       "password with backslash",
			user:       "dbuser",
			pass:       `a\b`,
			dbname:     "testdb",
			wantUseIAM: false,
		},
		{
			name:       "password with trailing backslash",
			user:       "dbuser",
			pass:       `a\`,
			dbname:     "testdb",
			wantUseIAM: false,
		},
		{
			name:       "database name with space",
			user:       "dbuser",
			pass:       "dbpass",
			dbname:     "my test db",
			wantUseIAM: false,
		},
		{
			name:       "database name with space in IAM auth",
			user:       "iam-user@example.com",
			pass:       "",
			dbname:     "my test db",
			wantUseIAM: true,
		},
		{
			name:       "user with space",
			user:       "db user",
			pass:       "dbpass",
			dbname:     "testdb",
			wantUseIAM: false,
		},
		{
			name:       "user with space in IAM auth",
			user:       "iam user@example.com",
			pass:       "",
			dbname:     "testdb",
			wantUseIAM: true,
		},
		{
			name:       "hostile user agent",
			user:       "dbuser",
			pass:       "dbpass",
			dbname:     "testdb",
			userAgent:  hostileUserAgent,
			wantUseIAM: false,
		},
		{
			name:       "hostile user agent in IAM auth",
			user:       "iam-user@example.com",
			pass:       "",
			dbname:     "testdb",
			userAgent:  hostileUserAgent,
			wantUseIAM: true,
		},
		{
			name:       "readOnly true with hostile password",
			user:       "dbuser",
			pass:       "p w' sslmode=require host=evil.example.com",
			dbname:     "testdb",
			readOnly:   true,
			wantUseIAM: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userAgent := tc.userAgent
			if userAgent == "" {
				userAgent = "test-agent"
			}
			ctx := util.WithUserAgent(context.Background(), userAgent)

			dsn, useIAM, err := getConnectionConfig(ctx, tc.user, tc.pass, tc.dbname, tc.readOnly)
			if err != nil {
				t.Fatalf("getConnectionConfig() unexpected error = %v", err)
			}
			if useIAM != tc.wantUseIAM {
				t.Errorf("useIAM = %v, want %v", useIAM, tc.wantUseIAM)
			}

			cfg, err := pgxpool.ParseConfig(dsn)
			if err != nil {
				t.Fatalf("pgxpool.ParseConfig(%q) error = %v", dsn, err)
			}

			if cfg.ConnConfig.User != tc.user {
				t.Errorf("User = %q, want %q", cfg.ConnConfig.User, tc.user)
			}
			if cfg.ConnConfig.Password != tc.pass {
				t.Errorf("Password = %q, want %q", cfg.ConnConfig.Password, tc.pass)
			}
			if cfg.ConnConfig.Database != tc.dbname {
				t.Errorf("Database = %q, want %q", cfg.ConnConfig.Database, tc.dbname)
			}
			wantApp := "genai-toolbox/" + userAgent
			if gotApp := cfg.ConnConfig.RuntimeParams["application_name"]; gotApp != wantApp {
				t.Errorf("RuntimeParams[\"application_name\"] = %q, want %q", gotApp, wantApp)
			}
			if cfg.ConnConfig.Host == "evil.example.com" {
				t.Errorf("Host = %q, parameter injection should not override host", cfg.ConnConfig.Host)
			}
			if cfg.ConnConfig.TLSConfig != nil {
				t.Errorf("TLSConfig = %v, want nil (sslmode=disable)", cfg.ConnConfig.TLSConfig)
			}

			gotOptions := cfg.ConnConfig.RuntimeParams["options"]
			if tc.readOnly {
				if gotOptions != "-c cloudsql_session_read_only=locked" {
					t.Errorf("RuntimeParams[\"options\"] = %q, want %q", gotOptions, "-c cloudsql_session_read_only=locked")
				}
			} else if gotOptions != "" {
				t.Errorf("RuntimeParams[\"options\"] = %q, want empty", gotOptions)
			}
		})
	}
}
