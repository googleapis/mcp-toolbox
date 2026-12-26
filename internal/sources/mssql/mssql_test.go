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

package mssql_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/mssql"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
)

func boolPtr(v bool) *bool {
	return &v
}

func TestParseFromYamlMssql(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-instance": mssql.Config{
					Name:     "my-mssql-instance",
					Type:     mssql.SourceType,
					Host:     "0.0.0.0",
					Port:     "my-port",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
				},
			},
		},
		{
			desc: "with encrypt field",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			encrypt: strict
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-instance": mssql.Config{
					Name:     "my-mssql-instance",
					Type:     mssql.SourceType,
					Host:     "0.0.0.0",
					Port:     "my-port",
					Database: "my_db",
					User:     "my_user",
					Password: "my_pass",
					Encrypt:  "strict",
				},
			},
		},
		{
			desc: "kerberos AD password mode with explicit kdc, dnsLookupKdc, and spn",
			in: `
			kind: source
			name: my-mssql-krb5-pass
			type: mssql
			host: sqlprod01.corp.example.com
			port: 1433
			database: FinanceDB
			user: svc_mcp_reader
			password: ad_secret_password
			encrypt: true
			kerberos:
				realm: CORP.EXAMPLE.COM
				kdc: dc01.corp.example.com:88
				dnsLookupKdc: false
				spn: MSSQLSvc/sqlprod01.corp.example.com:1433
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-krb5-pass": mssql.Config{
					Name:     "my-mssql-krb5-pass",
					Type:     mssql.SourceType,
					Host:     "sqlprod01.corp.example.com",
					Port:     "1433",
					Database: "FinanceDB",
					User:     "svc_mcp_reader",
					Password: "ad_secret_password",
					Encrypt:  "true",
					Kerberos: &mssql.KerberosConfig{
						Realm:        "CORP.EXAMPLE.COM",
						KDC:          "dc01.corp.example.com:88",
						DNSLookupKDC: boolPtr(false),
						SPN:          "MSSQLSvc/sqlprod01.corp.example.com:1433",
					},
				},
			},
		},
		{
			desc: "kerberos AD password mode with custom krb5ConfigFile",
			in: `
			kind: source
			name: my-mssql-krb5-pass-conf
			type: mssql
			host: sqlprod01.corp.example.com
			port: 1433
			database: FinanceDB
			user: svc_mcp_reader
			password: ad_secret_password
			kerberos:
				realm: CORP.EXAMPLE.COM
				krb5ConfigFile: /etc/krb5.conf
				dnsLookupKdc: false
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-krb5-pass-conf": mssql.Config{
					Name:     "my-mssql-krb5-pass-conf",
					Type:     mssql.SourceType,
					Host:     "sqlprod01.corp.example.com",
					Port:     "1433",
					Database: "FinanceDB",
					User:     "svc_mcp_reader",
					Password: "ad_secret_password",
					Kerberos: &mssql.KerberosConfig{
						Realm:          "CORP.EXAMPLE.COM",
						Krb5ConfigFile: "/etc/krb5.conf",
						DNSLookupKDC:   boolPtr(false),
					},
				},
			},
		},
		{
			desc: "kerberos keytabFile mode without password",
			in: `
			kind: source
			name: my-mssql-krb5-keytab-file
			type: mssql
			host: sqlprod01.corp.example.com
			port: 1433
			database: FinanceDB
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
				keytabFile: /secrets/svc_mcp_reader.keytab
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-krb5-keytab-file": mssql.Config{
					Name:     "my-mssql-krb5-keytab-file",
					Type:     mssql.SourceType,
					Host:     "sqlprod01.corp.example.com",
					Port:     "1433",
					Database: "FinanceDB",
					User:     "svc_mcp_reader",
					Kerberos: &mssql.KerberosConfig{
						Realm:      "CORP.EXAMPLE.COM",
						KeytabFile: "/secrets/svc_mcp_reader.keytab",
					},
				},
			},
		},
		{
			desc: "kerberos keytabBase64 mode without password",
			in: `
			kind: source
			name: my-mssql-krb5-keytab-b64
			type: mssql
			host: sqlprod01.corp.example.com
			port: 1433
			database: FinanceDB
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
				kdc: dc01.corp.example.com:88
				keytabBase64: BQIAAABRAAIACkNPUlAuRVhBTVBMRS5DT00=
				dnsLookupKdc: true
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-krb5-keytab-b64": mssql.Config{
					Name:     "my-mssql-krb5-keytab-b64",
					Type:     mssql.SourceType,
					Host:     "sqlprod01.corp.example.com",
					Port:     "1433",
					Database: "FinanceDB",
					User:     "svc_mcp_reader",
					Kerberos: &mssql.KerberosConfig{
						Realm:        "CORP.EXAMPLE.COM",
						KDC:          "dc01.corp.example.com:88",
						KeytabBase64: "BQIAAABRAAIACkNPUlAuRVhBTVBMRS5DT00=",
						DNSLookupKDC: boolPtr(true),
					},
				},
			},
		},
		{
			desc: "kerberos credCacheFile mode without user or password",
			in: `
			kind: source
			name: my-mssql-krb5-ccache
			type: mssql
			host: sqlprod01.corp.example.com
			port: 1433
			database: FinanceDB
			kerberos:
				realm: CORP.EXAMPLE.COM
				credCacheFile: /tmp/krb5cc_1000
			`,
			want: map[string]sources.SourceConfig{
				"my-mssql-krb5-ccache": mssql.Config{
					Name:     "my-mssql-krb5-ccache",
					Type:     mssql.SourceType,
					Host:     "sqlprod01.corp.example.com",
					Port:     "1433",
					Database: "FinanceDB",
					Kerberos: &mssql.KerberosConfig{
						Realm:         "CORP.EXAMPLE.COM",
						CredCacheFile: "/tmp/krb5cc_1000",
					},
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
				t.Fatalf("incorrect psarse: want %v, got %v", tc.want, got)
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
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			password: my_pass
			foo: bar
			`,
			err: "error unmarshaling source: unable to parse source \"my-mssql-instance\" as \"mssql\": [2:1] unknown field \"foo\"\n   1 | database: my_db\n>  2 | foo: bar\n       ^\n   3 | host: 0.0.0.0\n   4 | name: my-mssql-instance\n   5 | password: my_pass\n   6 | ",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: my-port
			database: my_db
			user: my_user
			`,
			err: "error unmarshaling source: unable to parse source \"my-mssql-instance\" as \"mssql\": password is required when kerberos is not configured",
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

func TestFailParseFromYamlKerberos(t *testing.T) {
	tcs := []struct {
		desc    string
		in      string
		wantErr string
	}{
		{
			desc: "extra field in kerberos block",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: my_user
			password: my_pass
			kerberos:
				realm: CORP.EXAMPLE.COM
				unknownKrbField: true
			`,
			wantErr: `unknown field "unknownKrbField"`,
		},
		{
			desc: "missing user when kerberos is nil",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: my-port
			database: my_db
			password: my_pass
			`,
			wantErr: "user is required when kerberos is not configured",
		},
		{
			desc: "kerberos missing realm",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: my_pass
			kerberos:
				kdc: dc01.corp.example.com:88
			`,
			wantErr: "kerberos.realm is required",
		},
		{
			desc: "kerberos missing credentials",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
			`,
			wantErr: "kerberos authentication requires credentials",
		},
		{
			desc: "kerberos mutually exclusive keytabFile and keytabBase64",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
				keytabFile: /secrets/svc.keytab
				keytabBase64: BQIAAABRAAIA
			`,
			wantErr: "kerberos.keytabFile and kerberos.keytabBase64 are mutually exclusive",
		},
		{
			desc: "kerberos ambiguous password and keytabFile",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: CORP.EXAMPLE.COM
				keytabFile: /secrets/svc.keytab
			`,
			wantErr: "ambiguous kerberos credentials",
		},
		{
			desc: "kerberos ambiguous password and credCacheFile",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: CORP.EXAMPLE.COM
				credCacheFile: /tmp/krb5cc_1000
			`,
			wantErr: "ambiguous kerberos credentials",
		},
		{
			desc: "kerberos ambiguous keytabFile and credCacheFile",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
				keytabFile: /secrets/svc.keytab
				credCacheFile: /tmp/krb5cc_1000
			`,
			wantErr: "ambiguous kerberos credentials",
		},
		{
			desc: "kerberos keytab mode missing user",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			kerberos:
				realm: CORP.EXAMPLE.COM
				keytabFile: /secrets/svc.keytab
			`,
			wantErr: "user is required when using kerberos password or keytab authentication",
		},
		{
			desc: "kerberos password mode missing user",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			password: secret
			kerberos:
				realm: CORP.EXAMPLE.COM
			`,
			wantErr: "user is required when using kerberos password or keytab authentication",
		},
		{
			desc: "kerberos realm newline injection",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: "CORP.EXAMPLE.COM\n  allow_weak_crypto = true"
			`,
			wantErr: "kerberos.realm must not contain control characters or newlines",
		},
		{
			desc: "kerberos kdc newline injection",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: CORP.EXAMPLE.COM
				kdc: "dc01.corp.example.com:88\n  }\n[libdefaults]"
			`,
			wantErr: "kerberos.kdc must not contain control characters or newlines",
		},
		{
			desc: "kerberos mutually exclusive kdc and krb5ConfigFile",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: CORP.EXAMPLE.COM
				kdc: dc01.corp.example.com:88
				krb5ConfigFile: /etc/krb5.conf
			`,
			wantErr: "kerberos.kdc cannot be set together with kerberos.krb5ConfigFile",
		},
		{
			desc: "kerberos credCacheFile mode rejects user",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			kerberos:
				realm: CORP.EXAMPLE.COM
				credCacheFile: /tmp/krb5cc_1000
			`,
			wantErr: "user must not be set when using kerberos.credCacheFile",
		},
		{
			desc: "kerberos realm delimiter injection",
			in: `
			kind: source
			name: my-mssql-instance
			type: mssql
			host: 0.0.0.0
			port: 1433
			database: my_db
			user: svc_mcp_reader
			password: secret
			kerberos:
				realm: "CORP.EXAMPLE.COM#injected"
			`,
			wantErr: "kerberos.realm contains invalid whitespace or delimiter characters",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(context.Background(), testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if !strings.Contains(errStr, tc.wantErr) {
				t.Fatalf("unexpected error: got %q, want substring %q", errStr, tc.wantErr)
			}
		})
	}
}
