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

package cloudsqlpg

import (
	"context"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGetConnectionConfigEscaping(t *testing.T) {
	// Clear libpq env vars that CI runners (such as windows-latest) may set,
	// so ParseConfig reflects only the DSN returned by getConnectionConfig.
	for _, env := range []string{"PGPASSWORD", "PGPASSFILE", "PGHOST", "PGOPTIONS", "PGSSLMODE", "PGAPPNAME", "PGUSER", "PGDATABASE"} {
		t.Setenv(env, "")
	}

	ctx := util.WithUserAgent(context.Background(), "test-agent")

	tests := []struct {
		name       string
		user       string
		pass       string
		dbname     string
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
			if gotApp := cfg.ConnConfig.RuntimeParams["application_name"]; gotApp != "genai-toolbox/test-agent" {
				t.Errorf("RuntimeParams[\"application_name\"] = %q, want %q", gotApp, "genai-toolbox/test-agent")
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
