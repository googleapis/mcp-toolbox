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

package mssql

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/microsoft/go-mssqldb/integratedauth"
	"github.com/microsoft/go-mssqldb/msdsn"
	"go.opentelemetry.io/otel/trace/noop"
)

func testBoolPtr(v bool) *bool {
	return &v
}

func TestBuildConnectionURL(t *testing.T) {
	tcs := []struct {
		desc         string
		cfg          Config
		userAgent    string
		krb5ConfPath string
		keytabPath   string
		wantUser     string
		wantPass     string
		wantHasPass  bool
		wantNilUser  bool
		wantHost     string
		wantQuery    map[string]string
		absentKeys   []string
	}{
		{
			desc: "legacy SQL Server auth preserves exact behavior",
			cfg: Config{
				Host:     "10.0.0.15",
				Port:     "1433",
				User:     "sa",
				Password: "s@cret!Pass",
				Database: "SalesDB",
				Encrypt:  "strict",
			},
			userAgent:   "genai-toolbox/1.0",
			wantUser:    "sa",
			wantPass:    "s@cret!Pass",
			wantHasPass: true,
			wantHost:    "10.0.0.15:1433",
			wantQuery: map[string]string{
				"app name": "genai-toolbox/1.0",
				"database": "SalesDB",
				"encrypt":  "strict",
			},
			absentKeys: []string{"authenticator", "krb5-realm", "krb5-configfile", "krb5-keytabfile", "krb5-credcachefile", "krb5-dnslookupkdc", "ServerSPN"},
		},
		{
			desc: "kerberos AD password mode with omitted dnsLookupKdc and spn",
			cfg: Config{
				Host:     "sqlprod01.corp.example.com",
				Port:     "1433",
				User:     "svc_mcp_reader",
				Password: "adPassword123!",
				Database: "FinanceDB",
				Kerberos: &KerberosConfig{
					Realm: "CORP.EXAMPLE.COM",
				},
			},
			userAgent:    "genai-toolbox/1.0",
			krb5ConfPath: "/tmp/mcp-toolbox-mssql-krb5-123/krb5.conf",
			wantUser:     "svc_mcp_reader",
			wantPass:     "adPassword123!",
			wantHasPass:  true,
			wantHost:     "sqlprod01.corp.example.com:1433",
			wantQuery: map[string]string{
				"app name":        "genai-toolbox/1.0",
				"database":        "FinanceDB",
				"authenticator":   "krb5",
				"krb5-realm":      "CORP.EXAMPLE.COM",
				"krb5-configfile": "/tmp/mcp-toolbox-mssql-krb5-123/krb5.conf",
			},
			absentKeys: []string{"krb5-keytabfile", "krb5-credcachefile", "krb5-dnslookupkdc", "ServerSPN", "encrypt"},
		},
		{
			desc: "kerberos keytab mode with explicit dnsLookupKdc false and ServerSPN",
			cfg: Config{
				Host:     "sqlprod01.corp.example.com",
				Port:     "1433",
				User:     "svc_mcp_reader",
				Database: "FinanceDB",
				Encrypt:  "true",
				Kerberos: &KerberosConfig{
					Realm:        "CORP.EXAMPLE.COM",
					DNSLookupKDC: testBoolPtr(false),
					SPN:          "MSSQLSvc/sqlprod01.corp.example.com:1433",
				},
			},
			userAgent:    "genai-toolbox/1.0",
			krb5ConfPath: "/etc/krb5.conf",
			keytabPath:   "/secrets/svc_mcp_reader.keytab",
			wantUser:     "svc_mcp_reader",
			wantHasPass:  false,
			wantHost:     "sqlprod01.corp.example.com:1433",
			wantQuery: map[string]string{
				"app name":          "genai-toolbox/1.0",
				"database":          "FinanceDB",
				"encrypt":           "true",
				"authenticator":     "krb5",
				"krb5-realm":        "CORP.EXAMPLE.COM",
				"krb5-configfile":   "/etc/krb5.conf",
				"krb5-keytabfile":   "/secrets/svc_mcp_reader.keytab",
				"krb5-dnslookupkdc": "false",
				"ServerSPN":         "MSSQLSvc/sqlprod01.corp.example.com:1433",
			},
			absentKeys: []string{"krb5-credcachefile"},
		},
		{
			desc: "kerberos credcache mode with explicit dnsLookupKdc true and IPv6 host",
			cfg: Config{
				Host: "::1",
				Port: "1433",
				// Config.Validate rejects user with credCacheFile; kept here to verify
				// buildConnectionURL still omits UserInfo defensively.
				User:     "optional_ignored_user",
				Database: "FinanceDB",
				Kerberos: &KerberosConfig{
					Realm:         "CORP.EXAMPLE.COM",
					CredCacheFile: "/tmp/krb5cc_1000",
					DNSLookupKDC:  testBoolPtr(true),
				},
			},
			userAgent:    "genai-toolbox/1.0",
			krb5ConfPath: "/tmp/generated/krb5.conf",
			wantNilUser:  true,
			wantHost:     "[::1]:1433",
			wantQuery: map[string]string{
				"app name":           "genai-toolbox/1.0",
				"database":           "FinanceDB",
				"authenticator":      "krb5",
				"krb5-realm":         "CORP.EXAMPLE.COM",
				"krb5-configfile":    "/tmp/generated/krb5.conf",
				"krb5-credcachefile": "/tmp/krb5cc_1000",
				"krb5-dnslookupkdc":  "true",
			},
			absentKeys: []string{"krb5-keytabfile", "ServerSPN"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			u := buildConnectionURL(tc.cfg, tc.userAgent, tc.krb5ConfPath, tc.keytabPath)
			parsed, err := url.Parse(u.String())
			if err != nil {
				t.Fatalf("url.Parse failed: %v", err)
			}
			if parsed.Scheme != "sqlserver" {
				t.Fatalf("got scheme %q, want sqlserver", parsed.Scheme)
			}
			if parsed.Host != tc.wantHost {
				t.Fatalf("got host %q, want %q", parsed.Host, tc.wantHost)
			}

			if tc.wantNilUser {
				if parsed.User != nil {
					t.Fatalf("expected nil UserInfo in credcache mode, got %q", parsed.User.String())
				}
			} else {
				if parsed.User == nil {
					t.Fatalf("expected non-nil UserInfo")
				}
				if parsed.User.Username() != tc.wantUser {
					t.Fatalf("got username %q, want %q", parsed.User.Username(), tc.wantUser)
				}
				gotPass, gotHasPass := parsed.User.Password()
				if gotHasPass != tc.wantHasPass || gotPass != tc.wantPass {
					t.Fatalf("got password (%q, %v), want (%q, %v)", gotPass, gotHasPass, tc.wantPass, tc.wantHasPass)
				}
			}

			q := parsed.Query()
			for k, wantVal := range tc.wantQuery {
				if gotVal := q.Get(k); gotVal != wantVal {
					t.Errorf("query[%q] = %q, want %q", k, gotVal, wantVal)
				}
			}
			for _, absent := range tc.absentKeys {
				if q.Has(absent) {
					t.Errorf("expected query parameter %q to be absent, got %q", absent, q.Get(absent))
				}
			}
		})
	}
}

func TestGenerateKrb5Conf(t *testing.T) {
	t.Run("minimal realm with DNS KDC lookup default true", func(t *testing.T) {
		kCfg := &KerberosConfig{
			Realm: "CORP.EXAMPLE.COM",
		}
		confStr, err := generateKrb5Conf(kCfg)
		if err != nil {
			t.Fatalf("generateKrb5Conf error: %v", err)
		}
		expected := "[libdefaults]\n  default_realm = CORP.EXAMPLE.COM\n  dns_lookup_kdc = true\n  udp_preference_limit = 1\n"
		if confStr != expected {
			t.Errorf("got:\n%s\nwant:\n%s", confStr, expected)
		}

		// Verify go-mssqldb's krb5 authenticator parses the generated krb5.conf end-to-end.
		confPath, _, tempDir, err := prepareKerberosFiles(kCfg)
		if err != nil {
			t.Fatalf("prepareKerberosFiles error: %v", err)
		}
		defer os.RemoveAll(tempDir)

		connURL := buildConnectionURL(Config{
			Host:     "sqlprod01.corp.example.com",
			Port:     "1433",
			User:     "svc_mcp_reader",
			Password: "adPassword123!",
			Database: "FinanceDB",
			Kerberos: kCfg,
		}, "genai-toolbox", confPath, "")
		dsnCfg, err := msdsn.Parse(connURL.String())
		if err != nil {
			t.Fatalf("msdsn.Parse error: %v", err)
		}
		auth, err := integratedauth.GetIntegratedAuthenticator(dsnCfg)
		if err != nil || auth == nil {
			t.Fatalf("GetIntegratedAuthenticator failed to parse generated krb5.conf: auth=%v, err=%v", auth, err)
		}
		auth.Free()
	})

	t.Run("explicit KDC and dnsLookupKdc false", func(t *testing.T) {
		kCfg := &KerberosConfig{
			Realm:        "CORP.EXAMPLE.COM",
			KDC:          "dc01.corp.example.com:88",
			DNSLookupKDC: testBoolPtr(false),
		}
		confStr, err := generateKrb5Conf(kCfg)
		if err != nil {
			t.Fatalf("generateKrb5Conf error: %v", err)
		}
		expected := "[libdefaults]\n  default_realm = CORP.EXAMPLE.COM\n  dns_lookup_kdc = false\n  udp_preference_limit = 1\n\n[realms]\n  CORP.EXAMPLE.COM = {\n    kdc = dc01.corp.example.com:88\n  }\n"
		if confStr != expected {
			t.Errorf("got:\n%s\nwant:\n%s", confStr, expected)
		}

		confPath, _, tempDir, err := prepareKerberosFiles(kCfg)
		if err != nil {
			t.Fatalf("prepareKerberosFiles error: %v", err)
		}
		defer os.RemoveAll(tempDir)

		connURL := buildConnectionURL(Config{
			Host:     "sqlprod01.corp.example.com",
			Port:     "1433",
			User:     "svc_mcp_reader",
			Password: "adPassword123!",
			Database: "FinanceDB",
			Kerberos: kCfg,
		}, "genai-toolbox", confPath, "")
		dsnCfg, err := msdsn.Parse(connURL.String())
		if err != nil {
			t.Fatalf("msdsn.Parse error: %v", err)
		}
		auth, err := integratedauth.GetIntegratedAuthenticator(dsnCfg)
		if err != nil || auth == nil {
			t.Fatalf("GetIntegratedAuthenticator failed to parse generated krb5.conf with realms block: auth=%v, err=%v", auth, err)
		}
		auth.Free()
	})

	t.Run("rejects config injection in realm and kdc", func(t *testing.T) {
		badInputs := []*KerberosConfig{
			nil,
			{Realm: ""},
			{Realm: "CORP.EXAMPLE.COM\n[libdefaults]"},
			{Realm: "CORP.EXAMPLE.COM\r"},
			{Realm: "CORP.EXAMPLE.COM = {"},
			{Realm: "[CORP.EXAMPLE.COM]"},
			{Realm: "CORP.EXAMPLE.COM", KDC: "dc01:88\n  admin_server = evil:749"},
			{Realm: "CORP.EXAMPLE.COM", KDC: "dc01:88;injected"},
			{Realm: "CORP.EXAMPLE.COM", KDC: "dc01:88}"},
		}
		for i, in := range badInputs {
			if _, err := generateKrb5Conf(in); err == nil {
				t.Errorf("case %d (%+v): expected error, got nil", i, in)
			}
		}
	})
}

func TestPrepareKerberosFilesAndIsolation(t *testing.T) {
	t.Run("no temp dir created when explicit files are provided", func(t *testing.T) {
		confPath, ktPath, tempDir, err := prepareKerberosFiles(&KerberosConfig{
			Realm:          "CORP.EXAMPLE.COM",
			Krb5ConfigFile: "/etc/krb5.conf",
			KeytabFile:     "/secrets/svc.keytab",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if tempDir != "" {
			t.Fatalf("expected empty tempDir, got %q", tempDir)
		}
		if confPath != "/etc/krb5.conf" || ktPath != "/secrets/svc.keytab" {
			t.Fatalf("got (%q, %q), want (/etc/krb5.conf, /secrets/svc.keytab)", confPath, ktPath)
		}
	})

	t.Run("creates isolated 0700 temp dirs and 0600 files for concurrent sources", func(t *testing.T) {
		rawKeytabA := []byte{0x05, 0x02, 0x00, 0x01, 0xaa, 0xbb}
		rawKeytabB := []byte{0x05, 0x02, 0x00, 0x02, 0xcc, 0xdd}
		// Include multiline whitespace in A to verify Secret Manager multiline base64 support.
		b64A := base64.StdEncoding.EncodeToString(rawKeytabA)[:4] + "\n  " + base64.StdEncoding.EncodeToString(rawKeytabA)[4:]
		b64B := base64.StdEncoding.EncodeToString(rawKeytabB)

		confA, ktA, dirA, err := prepareKerberosFiles(&KerberosConfig{
			Realm:        "FINANCE.EXAMPLE.COM",
			KDC:          "dc01.finance.example.com:88",
			KeytabBase64: b64A,
		})
		if err != nil {
			t.Fatalf("prepareKerberosFiles A failed: %v", err)
		}
		defer os.RemoveAll(dirA)

		confB, ktB, dirB, err := prepareKerberosFiles(&KerberosConfig{
			Realm:        "HR.EXAMPLE.COM",
			KDC:          "dc01.hr.example.com:88",
			KeytabBase64: b64B,
		})
		if err != nil {
			t.Fatalf("prepareKerberosFiles B failed: %v", err)
		}
		defer os.RemoveAll(dirB)

		if dirA == dirB || confA == confB || ktA == ktB {
			t.Fatalf("expected isolated directories and file paths, got dirA=%q dirB=%q", dirA, dirB)
		}

		for _, dir := range []string{dirA, dirB} {
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("stat dir %q: %v", dir, err)
			}
			if !info.IsDir() {
				t.Errorf("expected %q to be a directory", dir)
			}
			if runtime.GOOS != "windows" {
				if perm := info.Mode().Perm(); perm != 0o700 {
					t.Errorf("dir %q permissions = %04o, want 0700", dir, perm)
				}
			}
		}

		for _, file := range []string{confA, ktA, confB, ktB} {
			info, err := os.Stat(file)
			if err != nil {
				t.Fatalf("stat file %q: %v", file, err)
			}
			if runtime.GOOS != "windows" {
				if perm := info.Mode().Perm(); perm != 0o600 {
					t.Errorf("file %q permissions = %04o, want 0600", file, perm)
				}
			}
		}

		gotBytesA, err := os.ReadFile(ktA)
		if err != nil || !bytes.Equal(gotBytesA, rawKeytabA) {
			t.Fatalf("keytab A bytes mismatch: got %x, want %x (err=%v)", gotBytesA, rawKeytabA, err)
		}
		gotBytesB, err := os.ReadFile(ktB)
		if err != nil || !bytes.Equal(gotBytesB, rawKeytabB) {
			t.Fatalf("keytab B bytes mismatch: got %x, want %x (err=%v)", gotBytesB, rawKeytabB, err)
		}
	})

	t.Run("cleans up temp dir and redacts secret on corrupt keytabBase64", func(t *testing.T) {
		corruptSecret := "NOT_VALID_BASE64_SECRET_PAYLOAD!!!"
		_, _, tempDir, err := prepareKerberosFiles(&KerberosConfig{
			Realm:        "CORP.EXAMPLE.COM",
			KeytabBase64: corruptSecret,
		})
		if err == nil {
			t.Fatalf("expected error for corrupt base64")
		}
		if tempDir != "" {
			t.Errorf("expected empty returned tempDir on error, got %q", tempDir)
		}
		if strings.Contains(err.Error(), corruptSecret) {
			t.Errorf("error leaked raw keytabBase64 value: %q", err.Error())
		}
	})
}

func TestInitializeCleanupOnFailureAndSourceClose(t *testing.T) {
	t.Run("Initialize cleans up generated temp files when PingContext fails", func(t *testing.T) {
		// Bind and immediately close a local port to guarantee fast ECONNREFUSED.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		_, port, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			ln.Close()
			t.Fatalf("SplitHostPort: %v", err)
		}
		ln.Close()

		beforeEntries, err := filepath.Glob(filepath.Join(os.TempDir(), "mcp-toolbox-mssql-krb5-*"))
		if err != nil {
			t.Fatalf("Glob before: %v", err)
		}
		beforeSet := make(map[string]bool, len(beforeEntries))
		for _, p := range beforeEntries {
			beforeSet[p] = true
		}

		secretKeytabB64 := base64.StdEncoding.EncodeToString([]byte("dummy-keytab-secret-material"))
		cfg := Config{
			Name:     "test-krb5-unreachable",
			Type:     SourceType,
			Host:     "127.0.0.1",
			Port:     port,
			User:     "svc_mcp_reader",
			Database: "FinanceDB",
			Kerberos: &KerberosConfig{
				Realm:        "CORP.EXAMPLE.COM",
				KDC:          "127.0.0.1:88",
				KeytabBase64: secretKeytabB64,
				DNSLookupKDC: testBoolPtr(false),
			},
		}

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		_, err = cfg.Initialize(ctx, noop.NewTracerProvider().Tracer("test"))
		if err == nil {
			t.Fatalf("expected Initialize to fail against closed port")
		}
		if strings.Contains(err.Error(), "provider krb5 not found") {
			t.Fatalf("krb5 integratedauth provider was not registered: %v", err)
		}
		if strings.Contains(err.Error(), secretKeytabB64) {
			t.Fatalf("Initialize error leaked keytabBase64: %v", err)
		}

		afterEntries, err := filepath.Glob(filepath.Join(os.TempDir(), "mcp-toolbox-mssql-krb5-*"))
		if err != nil {
			t.Fatalf("Glob after: %v", err)
		}
		for _, p := range afterEntries {
			if !beforeSet[p] {
				t.Errorf("Initialize leaked temporary Kerberos directory: %s", p)
			}
		}
	})

	t.Run("Source.Close removes tempDir and is idempotent", func(t *testing.T) {
		_, _, tempDir, err := prepareKerberosFiles(&KerberosConfig{
			Realm:        "CORP.EXAMPLE.COM",
			KeytabBase64: base64.StdEncoding.EncodeToString([]byte("keytab-content")),
		})
		if err != nil {
			t.Fatalf("prepareKerberosFiles: %v", err)
		}

		src := &Source{
			tempDir: tempDir,
		}
		if _, err := os.Stat(tempDir); err != nil {
			t.Fatalf("expected tempDir to exist before Close: %v", err)
		}

		if err := src.Close(); err != nil {
			t.Fatalf("first Close() error: %v", err)
		}
		if _, err := os.Stat(tempDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected tempDir to be removed after Close, stat err = %v", err)
		}

		if err := src.Close(); err != nil {
			t.Fatalf("second Close() should be idempotent, got error: %v", err)
		}
	})
}

func TestRedactSecrets(t *testing.T) {
	cfg := Config{
		User:     "svc_mcp_reader",
		Password: "Super$ecretPassword!",
		Kerberos: &KerberosConfig{
			Realm:        "CORP.EXAMPLE.COM",
			KeytabBase64: "BQIAAABRAAIACkNPUlAuRVhBTVBMRS5DT00=",
		},
	}

	rawDSN := "sqlserver://" + url.UserPassword(cfg.User, cfg.Password).String() + "@sqlprod01:1433?authenticator=krb5"
	syntheticErr := errors.New("connection failed for " + rawDSN + " and keytab " + cfg.Kerberos.KeytabBase64 + " or raw pass " + cfg.Password)

	redacted := redactSecrets(syntheticErr, cfg)
	if redacted == nil {
		t.Fatalf("expected non-nil error")
	}
	got := redacted.Error()
	for _, secret := range []string{
		cfg.Password,
		url.QueryEscape(cfg.Password),
		cfg.Kerberos.KeytabBase64,
	} {
		if strings.Contains(got, secret) {
			t.Errorf("redacted error still contains secret %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in %q", got)
	}

	// Non-sensitive errors must retain their original error identity for errors.Is.
	sentinel := errors.New("network unreachable")
	if gotErr := redactSecrets(sentinel, cfg); !errors.Is(gotErr, sentinel) {
		t.Errorf("expected non-sensitive error to preserve identity")
	}
}
