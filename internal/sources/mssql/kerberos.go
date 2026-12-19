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
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// KerberosConfig configures pure-Go Kerberos (krb5) Windows Authentication for SQL Server.
type KerberosConfig struct {
	Realm          string `yaml:"realm"`
	KDC            string `yaml:"kdc"`
	Krb5ConfigFile string `yaml:"krb5ConfigFile"`
	KeytabFile     string `yaml:"keytabFile"`
	KeytabBase64   string `yaml:"keytabBase64"`
	CredCacheFile  string `yaml:"credCacheFile"`
	DNSLookupKDC   *bool  `yaml:"dnsLookupKdc"`
	SPN            string `yaml:"spn"`
}

// Validate checks that the MSSQL source configuration has a valid, unambiguous
// credential mode and that Kerberos fields are safe against config injection.
func (c Config) Validate() error {
	if c.Kerberos == nil {
		if strings.TrimSpace(c.User) == "" {
			return errors.New("user is required when kerberos is not configured")
		}
		if c.Password == "" {
			return errors.New("password is required when kerberos is not configured")
		}
		return nil
	}

	k := c.Kerberos
	if containsControlChar(k.Realm) {
		return errors.New("kerberos.realm must not contain control characters or newlines")
	}
	if strings.TrimSpace(k.Realm) == "" {
		return errors.New("kerberos.realm is required")
	}
	if containsWhitespaceOrChars(k.Realm, "#;={}[]") {
		return errors.New("kerberos.realm contains invalid whitespace or delimiter characters")
	}

	if k.KDC != "" {
		if containsControlChar(k.KDC) {
			return errors.New("kerberos.kdc must not contain control characters or newlines")
		}
		if strings.TrimSpace(k.KDC) == "" {
			return errors.New("kerberos.kdc cannot be whitespace-only")
		}
		if containsWhitespaceOrChars(k.KDC, "#;={}") {
			return errors.New("kerberos.kdc contains invalid whitespace or delimiter characters")
		}
	}

	if containsControlChar(k.SPN) {
		return errors.New("kerberos.spn must not contain control characters or newlines")
	}
	if containsControlChar(k.Krb5ConfigFile) {
		return errors.New("kerberos.krb5ConfigFile must not contain control characters or newlines")
	}
	if containsControlChar(k.KeytabFile) {
		return errors.New("kerberos.keytabFile must not contain control characters or newlines")
	}
	if containsControlChar(k.CredCacheFile) {
		return errors.New("kerberos.credCacheFile must not contain control characters or newlines")
	}

	hasUser := strings.TrimSpace(c.User) != ""
	hasPassword := c.Password != ""
	hasKrb5ConfigFile := strings.TrimSpace(k.Krb5ConfigFile) != ""
	hasKDC := strings.TrimSpace(k.KDC) != ""
	hasKeytabFile := strings.TrimSpace(k.KeytabFile) != ""
	hasKeytabB64 := strings.TrimSpace(k.KeytabBase64) != ""
	hasCredCache := strings.TrimSpace(k.CredCacheFile) != ""

	if hasKrb5ConfigFile && hasKDC {
		return errors.New("kerberos.kdc cannot be set together with kerberos.krb5ConfigFile")
	}
	if hasKeytabFile && hasKeytabB64 {
		return errors.New("kerberos.keytabFile and kerberos.keytabBase64 are mutually exclusive; specify only one")
	}
	hasKeytab := hasKeytabFile || hasKeytabB64

	modes := 0
	if hasPassword {
		modes++
	}
	if hasKeytab {
		modes++
	}
	if hasCredCache {
		modes++
	}

	if modes == 0 {
		return errors.New("kerberos authentication requires credentials: specify password (with user), keytabFile or keytabBase64 (with user), or credCacheFile")
	}
	if modes > 1 {
		return errors.New("ambiguous kerberos credentials: password, keytab (keytabFile/keytabBase64), and credCacheFile are mutually exclusive")
	}
	if (hasPassword || hasKeytab) && !hasUser {
		return errors.New("user is required when using kerberos password or keytab authentication")
	}
	if hasCredCache && hasUser {
		return errors.New("user must not be set when using kerberos.credCacheFile; the principal is read from the credential cache")
	}

	return nil
}

func containsControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func containsWhitespaceOrChars(s, disallowed string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || strings.ContainsRune(disallowed, r) {
			return true
		}
	}
	return false
}

// generateKrb5Conf builds a minimal MIT krb5.conf document for pure-Go gokrb5.
func generateKrb5Conf(k *KerberosConfig) (string, error) {
	if k == nil {
		return "", errors.New("kerberos configuration is nil")
	}
	if containsControlChar(k.Realm) || strings.TrimSpace(k.Realm) == "" || containsWhitespaceOrChars(k.Realm, "#;={}[]") {
		return "", errors.New("invalid kerberos.realm for krb5.conf generation")
	}
	if k.KDC != "" && (containsControlChar(k.KDC) || strings.TrimSpace(k.KDC) == "" || containsWhitespaceOrChars(k.KDC, "#;={}")) {
		return "", errors.New("invalid kerberos.kdc for krb5.conf generation")
	}

	dnsLookupKDC := true
	if k.DNSLookupKDC != nil {
		dnsLookupKDC = *k.DNSLookupKDC
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[libdefaults]\n  default_realm = %s\n  dns_lookup_kdc = %t\n  udp_preference_limit = 1\n", k.Realm, dnsLookupKDC)
	if k.KDC != "" {
		fmt.Fprintf(&b, "\n[realms]\n  %s = {\n    kdc = %s\n  }\n", k.Realm, k.KDC)
	}
	return b.String(), nil
}

// prepareKerberosFiles materializes an auto-generated krb5.conf (when krb5ConfigFile is omitted)
// and/or a base64-decoded keytab file (when keytabBase64 is set) inside a per-source 0700
// temporary directory with 0600 file permissions.
func prepareKerberosFiles(k *KerberosConfig) (krb5ConfPath string, keytabPath string, tempDir string, err error) {
	if k == nil {
		return "", "", "", nil
	}

	krb5ConfPath = strings.TrimSpace(k.Krb5ConfigFile)
	keytabPath = strings.TrimSpace(k.KeytabFile)
	needGenConf := krb5ConfPath == ""
	needGenKeytab := strings.TrimSpace(k.KeytabBase64) != ""

	if !needGenConf && !needGenKeytab {
		return krb5ConfPath, keytabPath, "", nil
	}

	tempDir, err = os.MkdirTemp("", "mcp-toolbox-mssql-krb5-*")
	if err != nil {
		return "", "", "", fmt.Errorf("unable to create temporary kerberos directory: %w", err)
	}
	if err := os.Chmod(tempDir, 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return "", "", "", fmt.Errorf("unable to set permissions on temporary kerberos directory: %w", err)
	}

	cleanupOnErr := func() {
		_ = os.RemoveAll(tempDir)
	}

	if needGenConf {
		confContent, err := generateKrb5Conf(k)
		if err != nil {
			cleanupOnErr()
			return "", "", "", err
		}
		krb5ConfPath = filepath.Join(tempDir, "krb5.conf")
		if err := writePrivateFile(krb5ConfPath, []byte(confContent)); err != nil {
			cleanupOnErr()
			return "", "", "", fmt.Errorf("unable to write generated krb5.conf: %w", err)
		}
	}

	if needGenKeytab {
		cleanedB64 := stripWhitespace(k.KeytabBase64)
		decoded, err := base64.StdEncoding.DecodeString(cleanedB64)
		if err != nil {
			cleanupOnErr()
			return "", "", "", fmt.Errorf("invalid kerberos.keytabBase64: %w", err)
		}
		if len(decoded) == 0 {
			cleanupOnErr()
			return "", "", "", errors.New("invalid kerberos.keytabBase64: decoded keytab is empty")
		}
		keytabPath = filepath.Join(tempDir, "client.keytab")
		if err := writePrivateFile(keytabPath, decoded); err != nil {
			cleanupOnErr()
			return "", "", "", fmt.Errorf("unable to write decoded keytab file: %w", err)
		}
	}

	return krb5ConfPath, keytabPath, tempDir, nil
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func stripWhitespace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// buildConnectionURL constructs the sqlserver:// URL using url.Values while preserving
// existing connection parameters and adding pure-Go krb5 parameters when configured.
func buildConnectionURL(cfg Config, userAgent, krb5ConfPath, keytabPath string) *url.URL {
	query := url.Values{}
	query.Set("app name", userAgent)
	query.Set("database", cfg.Database)
	if cfg.Encrypt != "" {
		query.Set("encrypt", cfg.Encrypt)
	}

	var userInfo *url.Userinfo
	if cfg.Kerberos == nil {
		userInfo = url.UserPassword(cfg.User, cfg.Password)
	} else {
		k := cfg.Kerberos
		query.Set("authenticator", "krb5")
		query.Set("krb5-realm", k.Realm)
		if krb5ConfPath != "" {
			query.Set("krb5-configfile", krb5ConfPath)
		}
		if k.DNSLookupKDC != nil {
			query.Set("krb5-dnslookupkdc", strconv.FormatBool(*k.DNSLookupKDC))
		}
		if spn := strings.TrimSpace(k.SPN); spn != "" {
			query.Set("ServerSPN", spn)
		}

		switch {
		case keytabPath != "":
			userInfo = url.User(strings.TrimSpace(cfg.User))
			query.Set("krb5-keytabfile", keytabPath)
		case strings.TrimSpace(k.CredCacheFile) != "":
			// Omit UserInfo in credcache mode so go-mssqldb derives the principal
			// from the credential cache rather than falling back to /etc/krb5.keytab.
			query.Set("krb5-credcachefile", strings.TrimSpace(k.CredCacheFile))
		default:
			userInfo = url.UserPassword(strings.TrimSpace(cfg.User), cfg.Password)
		}
	}

	hostPort := net.JoinHostPort(strings.Trim(cfg.Host, "[]"), cfg.Port)
	return &url.URL{
		Scheme:   "sqlserver",
		User:     userInfo,
		Host:     hostPort,
		RawQuery: query.Encode(),
	}
}

// redactSecrets ensures sensitive credentials (passwords, URL userinfo, or base64 keytabs)
// are scrubbed if an underlying library ever includes them in an error string.
func redactSecrets(err error, cfg Config) error {
	if err == nil {
		return nil
	}

	var secrets []string
	if cfg.Password != "" {
		secrets = append(secrets,
			url.UserPassword(cfg.User, cfg.Password).String(),
			url.UserPassword(strings.TrimSpace(cfg.User), cfg.Password).String(),
			url.QueryEscape(cfg.Password),
			cfg.Password,
		)
	}
	if cfg.Kerberos != nil && cfg.Kerberos.KeytabBase64 != "" {
		secrets = append(secrets, cfg.Kerberos.KeytabBase64)
		if stripped := stripWhitespace(cfg.Kerberos.KeytabBase64); stripped != "" {
			secrets = append(secrets, stripped)
		}
	}

	msg := err.Error()
	redacted := msg
	for _, secret := range secrets {
		if secret != "" && strings.Contains(redacted, secret) {
			redacted = strings.ReplaceAll(redacted, secret, "[REDACTED]")
		}
	}
	if redacted != msg {
		// Intentionally discard the original error rather than wrapping it so
		// downstream errors.Unwrap callers cannot re-expose scrubbed secrets.
		return errors.New(redacted)
	}
	return err
}
