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
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGetConnectionConfigReadOnly(t *testing.T) {
	ctx := util.WithUserAgent(context.Background(), "test-agent")
	const readOnlyOption = "options='-c cloudsql_session_read_only=locked'"

	tests := []struct {
		name         string
		user         string
		pass         string
		dbname       string
		readOnly     bool
		wantUseIAM   bool
		wantReadOnly bool
	}{
		{
			name:         "password auth with readOnly true",
			user:         "dbuser",
			pass:         "dbpass",
			dbname:       "testdb",
			readOnly:     true,
			wantUseIAM:   false,
			wantReadOnly: true,
		},
		{
			name:         "password auth with readOnly false",
			user:         "dbuser",
			pass:         "dbpass",
			dbname:       "testdb",
			readOnly:     false,
			wantUseIAM:   false,
			wantReadOnly: false,
		},
		{
			name:         "IAM auth with username and readOnly true",
			user:         "iam-user@example.com",
			pass:         "",
			dbname:       "testdb",
			readOnly:     true,
			wantUseIAM:   true,
			wantReadOnly: true,
		},
		{
			name:         "IAM auth with username and readOnly false",
			user:         "iam-user@example.com",
			pass:         "",
			dbname:       "testdb",
			readOnly:     false,
			wantUseIAM:   true,
			wantReadOnly: false,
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

			hasOption := strings.Contains(dsn, readOnlyOption)
			if hasOption != tc.wantReadOnly {
				t.Errorf("dsn %q contains %q = %v, want %v", dsn, readOnlyOption, hasOption, tc.wantReadOnly)
			}
			if !tc.wantReadOnly && strings.Contains(dsn, "cloudsql_session_read_only") {
				t.Errorf("dsn %q unexpectedly contains cloudsql_session_read_only when readOnly is false", dsn)
			}

			cfg, err := pgxpool.ParseConfig(dsn)
			if err != nil {
				t.Fatalf("pgxpool.ParseConfig(%q) error = %v", dsn, err)
			}
			gotOptions := cfg.ConnConfig.RuntimeParams["options"]
			if tc.wantReadOnly {
				if gotOptions != "-c cloudsql_session_read_only=locked" {
					t.Errorf("RuntimeParams[\"options\"] = %q, want %q", gotOptions, "-c cloudsql_session_read_only=locked")
				}
			} else if gotOptions != "" {
				t.Errorf("RuntimeParams[\"options\"] = %q, want empty", gotOptions)
			}
		})
	}
}
