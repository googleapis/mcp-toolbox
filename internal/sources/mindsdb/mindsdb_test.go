// Copyright 2025 Google LLC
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
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
)

func TestParseFromYamlMindsDB(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-mindsdb-instance
			type: mindsdb
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-mindsdb-instance": Config{
					Name:     "my-mindsdb-instance",
					Type:     SourceType,
					Host:     "0.0.0.0",
					Port:     "my-port",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "with query timeout",
			in: `
			kind: source
			name: my-mindsdb-instance
			type: mindsdb
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			queryTimeout: 45s
			`,
			want: map[string]sources.SourceConfig{
				"my-mindsdb-instance": Config{
					Name:         "my-mindsdb-instance",
					Type:         SourceType,
					Host:         "0.0.0.0",
					Port:         "my-port",
					Database:     "my_db",
					User:         "my_user",
					Password:     "my_pass",
					QueryTimeout: "45s",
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

func TestFailParseFromYaml(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "extra field",
			in: `
			kind: source
			name: my-mindsdb-instance
			type: mindsdb
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			foo: bar
			`,
			err: "error unmarshaling source: unable to parse source \"my-mindsdb-instance\" as \"mindsdb\": [2:1] unknown field \"foo\"\n   1 | database: my_db\n>  2 | foo: bar\n       ^\n   3 | host: 0.0.0.0\n   4 | name: my-mindsdb-instance\n   5 | password: my_pass\n   6 | ",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-mindsdb-instance
			type: mindsdb
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			`,
			err: "error unmarshaling source: unable to parse source \"my-mindsdb-instance\" as \"mindsdb\": Key: 'Config.Host' Error:Field validation for 'Host' failed on the 'required' tag",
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

func TestMindsDBDriverConfig(t *testing.T) {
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
		{
			name:   "user with colon",
			host:   "127.0.0.1",
			port:   "47335",
			user:   "a:b",
			pass:   "c",
			dbname: "mindsdb",
		},
		{
			name:   "host with at sign and network override",
			host:   "x@unix(/path",
			port:   "47335",
			user:   "my_user",
			pass:   "my_pass",
			dbname: "mindsdb",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := mindsdbDriverConfig(tc.host, tc.port, tc.user, tc.pass, tc.dbname, tc.queryTimeout)
			if err != nil {
				t.Fatalf("mindsdbDriverConfig() unexpected error = %v", err)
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
			if _, err := mysql.NewConnector(cfg); err != nil {
				t.Errorf("mysql.NewConnector() error = %v", err)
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

func TestMindsDBDriverConfigInvalidQueryTimeout(t *testing.T) {
	t.Parallel()

	_, err := mindsdbDriverConfig("127.0.0.1", "47335", "my_user", "my_pass", "mindsdb", "not-a-duration")
	if err == nil {
		t.Fatal("mindsdbDriverConfig() expected error for invalid queryTimeout, got nil")
	}
	if !strings.Contains(err.Error(), "invalid queryTimeout") {
		t.Errorf("error = %q, want substring %q", err.Error(), "invalid queryTimeout")
	}
}
