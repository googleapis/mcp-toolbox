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

package oceanbase

import (
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestOceanBaseDSN(t *testing.T) {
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
			name:      "ordinary without timeout",
			host:      "127.0.0.1",
			port:      "2881",
			user:      "ob_user",
			pass:      "ob_pass",
			dbname:    "ob_db",
			legacyDSN: "ob_user:ob_pass@tcp(127.0.0.1:2881)/ob_db?parseTime=true",
		},
		{
			name:            "ordinary with timeout",
			host:            "127.0.0.1",
			port:            "2881",
			user:            "ob_user",
			pass:            "ob_pass",
			dbname:          "ob_db",
			queryTimeout:    "30s",
			wantReadTimeout: 30 * time.Second,
			legacyDSN:       "ob_user:ob_pass@tcp(127.0.0.1:2881)/ob_db?parseTime=true&readTimeout=30s",
		},
		{
			name:   "dbname with query parameter injection",
			host:   "127.0.0.1",
			port:   "2881",
			user:   "ob_user",
			pass:   "ob_pass",
			dbname: "d?allowAllFiles=true&x=",
		},
		{
			name:   "password with dsn delimiters",
			host:   "127.0.0.1",
			port:   "2881",
			user:   "ob_user",
			pass:   "p@ss/w?rd:1",
			dbname: "ob_db",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dsn, err := oceanbaseDSN(tc.host, tc.port, tc.user, tc.pass, tc.dbname, tc.queryTimeout)
			if err != nil {
				t.Fatalf("oceanbaseDSN() unexpected error = %v", err)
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

func TestOceanBaseDSNInvalidQueryTimeout(t *testing.T) {
	t.Parallel()

	_, err := oceanbaseDSN("127.0.0.1", "2881", "ob_user", "ob_pass", "ob_db", "not-a-duration")
	if err == nil {
		t.Fatal("oceanbaseDSN() expected error for invalid queryTimeout, got nil")
	}
	if !strings.Contains(err.Error(), "invalid queryTimeout") {
		t.Errorf("error = %q, want substring %q", err.Error(), "invalid queryTimeout")
	}
}
