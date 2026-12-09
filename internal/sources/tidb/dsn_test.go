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

package tidb

import (
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestTiDBDSN(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		host      string
		port      string
		user      string
		pass      string
		dbname    string
		useSSL    bool
		wantTLS   string
		legacyDSN string
	}{
		{
			name:      "ordinary without ssl",
			host:      "127.0.0.1",
			port:      "4000",
			user:      "my_user",
			pass:      "my_pass",
			dbname:    "my_db",
			useSSL:    false,
			wantTLS:   "false",
			legacyDSN: "my_user:my_pass@tcp(127.0.0.1:4000)/my_db?parseTime=true&charset=utf8mb4&tls=false",
		},
		{
			name:      "ordinary with ssl",
			host:      "gateway01.us-west-2.prod.aws.tidbcloud.com",
			port:      "4000",
			user:      "cloud_user",
			pass:      "cloud_pass",
			dbname:    "test_db",
			useSSL:    true,
			wantTLS:   "true",
			legacyDSN: "cloud_user:cloud_pass@tcp(gateway01.us-west-2.prod.aws.tidbcloud.com:4000)/test_db?parseTime=true&charset=utf8mb4&tls=true",
		},
		{
			name:    "dbname with query parameter injection",
			host:    "127.0.0.1",
			port:    "4000",
			user:    "my_user",
			pass:    "my_pass",
			dbname:  "d?allowAllFiles=true&x=",
			useSSL:  false,
			wantTLS: "false",
		},
		{
			name:    "password with dsn delimiters",
			host:    "127.0.0.1",
			port:    "4000",
			user:    "my_user",
			pass:    "p@ss/w?rd:1",
			dbname:  "my_db",
			useSSL:  false,
			wantTLS: "false",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dsn := tidbDSN(tc.host, tc.port, tc.user, tc.pass, tc.dbname, tc.useSSL)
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
			if cfg.TLSConfig != tc.wantTLS {
				t.Errorf("TLSConfig = %q, want %q", cfg.TLSConfig, tc.wantTLS)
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
