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

package mindsdb

import (
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestMindsDBDSN(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		host            string
		port            string
		user            string
		pass            string
		dbname          string
		queryTimeout    string
		wantReadTimeout time.Duration
		legacyDSN       string
	}{
		{
			name:      "ordinary with password",
			host:      "127.0.0.1",
			port:      "47335",
			user:      "my_user",
			pass:      "my_pass",
			dbname:    "mindsdb",
			legacyDSN: "my_user:my_pass@tcp(127.0.0.1:47335)/mindsdb?parseTime=true",
		},
		{
			name:            "ordinary with password and timeout",
			host:            "127.0.0.1",
			port:            "47335",
			user:            "my_user",
			pass:            "my_pass",
			dbname:          "mindsdb",
			queryTimeout:    "45s",
			wantReadTimeout: 45 * time.Second,
			legacyDSN:       "my_user:my_pass@tcp(127.0.0.1:47335)/mindsdb?parseTime=true&readTimeout=45s",
		},
		{
			name:      "empty password",
			host:      "127.0.0.1",
			port:      "47335",
			user:      "my_user",
			pass:      "",
			dbname:    "mindsdb",
			legacyDSN: "my_user@tcp(127.0.0.1:47335)/mindsdb?parseTime=true",
		},
		{
			name:   "dbname with query parameter injection",
			host:   "127.0.0.1",
			port:   "47335",
			user:   "my_user",
			pass:   "my_pass",
			dbname: "d?allowAllFiles=true&x=",
		},
		{
			name:   "password with dsn delimiters",
			host:   "127.0.0.1",
			port:   "47335",
			user:   "my_user",
			pass:   "p@ss/w?rd:1",
			dbname: "mindsdb",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dsn, err := mindsdbDSN(tc.host, tc.port, tc.user, tc.pass, tc.dbname, tc.queryTimeout)
			if err != nil {
				t.Fatalf("mindsdbDSN() unexpected error = %v", err)
			}

			cfg, err := mysql.ParseDSN(dsn)
			if err != nil {
				t.Fatalf("mysql.ParseDSN(%q) error = %v", dsn, err)
			}

			if cfg.User != tc.user {
				t.Errorf("User = %q, want %q", cfg.User, tc.user)
			}
			if cfg.Passwd != tc.pass {
				t.Errorf("Passwd = %q, want %q", cfg.Passwd, tc.pass)
			}
			if cfg.Net != "tcp" {
				t.Errorf("Net = %q, want %q", cfg.Net, "tcp")
			}
			wantAddr := tc.host + ":" + tc.port
			if cfg.Addr != wantAddr {
				t.Errorf("Addr = %q, want %q", cfg.Addr, wantAddr)
			}
			if cfg.DBName != tc.dbname {
				t.Errorf("DBName = %q, want %q", cfg.DBName, tc.dbname)
			}
			if !cfg.ParseTime {
				t.Errorf("ParseTime = %v, want true", cfg.ParseTime)
			}
			if cfg.AllowAllFiles {
				t.Errorf("AllowAllFiles = %v, want false", cfg.AllowAllFiles)
			}
			if cfg.ReadTimeout != tc.wantReadTimeout {
				t.Errorf("ReadTimeout = %v, want %v", cfg.ReadTimeout, tc.wantReadTimeout)
			}

			if tc.legacyDSN != "" {
				legacyCfg, err := mysql.ParseDSN(tc.legacyDSN)
				if err != nil {
					t.Fatalf("mysql.ParseDSN(legacy %q) error = %v", tc.legacyDSN, err)
				}
				if cfg.FormatDSN() != legacyCfg.FormatDSN() {
					t.Errorf("FormatDSN() = %q, want legacy equivalent %q", cfg.FormatDSN(), legacyCfg.FormatDSN())
				}
			}
		})
	}
}

func TestMindsDBDSNInvalidQueryTimeout(t *testing.T) {
	t.Parallel()

	_, err := mindsdbDSN("127.0.0.1", "47335", "my_user", "my_pass", "mindsdb", "not-a-duration")
	if err == nil {
		t.Fatal("mindsdbDSN() expected error for invalid queryTimeout, got nil")
	}
	if !strings.Contains(err.Error(), "invalid queryTimeout") {
		t.Errorf("error = %q, want substring %q", err.Error(), "invalid queryTimeout")
	}
}
