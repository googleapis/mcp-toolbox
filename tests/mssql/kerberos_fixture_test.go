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
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	defaultKerberosADDCImage  = "us-central1-docker.pkg.dev/toolbox-testing-438616/testcontainers/krb5-ad-dc:v1"
	defaultKerberosMSSQLImage = "us-central1-docker.pkg.dev/toolbox-testing-438616/testcontainers/krb5-mssql:v1"

	krb5TestRealm         = "CORP.EXAMPLE.COM"
	krb5TestDomain        = "CORP"
	krb5TestAdminPass     = "Str0ngAdminPass!"
	krb5TestSVCUser       = "svc_mcp_reader"
	krb5TestSVCPass       = "McpReaderPass123!"
	krb5TestExpectedLogin = "CORP\\svc_mcp_reader"
	krb5TestDatabase      = "test_database"
	krb5TestSAPassword    = "MssqlTestPass123!"
	krb5TestDCHostname    = "dc1.corp.example.com"
	krb5TestSQLHostname   = "sql1.corp.example.com"
	krb5TestSQLSPN        = "MSSQLSvc/sql1.corp.example.com:1433"
)

// kerberosFixture holds endpoints and credential artifacts for an ephemeral AD + SQL Server stack.
type kerberosFixture struct {
	Realm              string
	KDCAddr            string
	SQLHost            string
	SQLPort            string
	Database           string
	User               string
	Password           string
	ExpectedLogin      string
	SPN                string
	KeytabFilePath     string
	KeytabBase64       string
	CredCacheFilePath  string
	Krb5ConfigFilePath string
	SAPassword         string
}

// kerberosContainerImage resolves an optional environment override for a prebuilt test image.
func kerberosContainerImage(envVar, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(envVar)); v != "" {
		return v
	}
	return fallback
}

// copyContainerFile reads a file out of a running container into dstPath with 0600 permissions.
func copyContainerFile(ctx context.Context, t *testing.T, c testcontainers.Container, containerPath, dstPath string) []byte {
	t.Helper()
	rc, err := c.CopyFileFromContainer(ctx, containerPath)
	if err != nil {
		t.Fatalf("CopyFileFromContainer(%q): %v", containerPath, err)
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%q): %v", containerPath, err)
	}
	if err := os.WriteFile(dstPath, data, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q): %v", dstPath, err)
	}
	return data
}

// setupKerberosFixture starts an unprivileged Samba AD DC container and a SQL Server 2025 + SSSD
// container linked via a private Docker bridge network, then extracts keytab/ccache test artifacts.
func setupKerberosFixture(ctx context.Context, t *testing.T) *kerberosFixture {
	t.Helper()

	nw, err := network.New(ctx)
	if err != nil {
		t.Fatalf("failed to create testcontainers network: %v", err)
	}
	t.Cleanup(func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := nw.Remove(rmCtx); err != nil {
			t.Logf("warning: failed to remove network %s: %v", nw.Name, err)
		}
	})

	adDCImage := kerberosContainerImage("MSSQL_KRB5_AD_IMAGE", defaultKerberosADDCImage)
	adDC, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        adDCImage,
			ExposedPorts: []string{"88/tcp"},
			Env: map[string]string{
				"KRB5_REALM":    krb5TestRealm,
				"AD_DOMAIN":     krb5TestDomain,
				"AD_ADMIN_PASS": krb5TestAdminPass,
				"AD_SVC_USER":   krb5TestSVCUser,
				"AD_SVC_PASS":   krb5TestSVCPass,
				"SQL_HOST":      "sql1",
				"SQL_FQDN":      krb5TestSQLHostname,
				"SQL_PORT":      "1433",
			},
			Networks: []string{nw.Name},
			NetworkAliases: map[string][]string{
				nw.Name: {krb5TestDCHostname, "dc1"},
			},
			WaitingFor: wait.ForAll(
				wait.ForLog("AD_DC_READY"),
				wait.ForListeningPort("88/tcp"),
			).WithDeadline(3 * time.Minute),
		},
		Started: true,
	})
	testcontainers.CleanupContainer(t, adDC)
	if err != nil {
		t.Fatalf("failed to start Samba AD DC container: %v", err)
	}

	kdcHost, err := adDC.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get AD DC host: %v", err)
	}
	kdcPort, err := adDC.MappedPort(ctx, "88/tcp")
	if err != nil {
		t.Fatalf("failed to get AD DC mapped KDC port: %v", err)
	}
	kdcAddr := net.JoinHostPort(kdcHost, kdcPort.Port())

	artifactsDir := t.TempDir()
	mssqlKeytabPath := filepath.Join(artifactsDir, "mssql.keytab")
	clientKeytabPath := filepath.Join(artifactsDir, "svc_mcp_reader.keytab")
	credCachePath := filepath.Join(artifactsDir, "krb5cc_test")
	krb5ConfPath := filepath.Join(artifactsDir, "krb5.conf")

	copyContainerFile(ctx, t, adDC, "/artifacts/mssql.keytab", mssqlKeytabPath)
	clientKeytabBytes := copyContainerFile(ctx, t, adDC, "/artifacts/svc_mcp_reader.keytab", clientKeytabPath)
	copyContainerFile(ctx, t, adDC, "/artifacts/krb5cc_test", credCachePath)

	krb5ConfContent := fmt.Sprintf(`[libdefaults]
  default_realm = %s
  dns_lookup_realm = false
  dns_lookup_kdc = false
  udp_preference_limit = 1

[realms]
  %s = {
    kdc = %s
  }
`, krb5TestRealm, krb5TestRealm, kdcAddr)
	if err := os.WriteFile(krb5ConfPath, []byte(krb5ConfContent), 0o600); err != nil {
		t.Fatalf("failed to write test krb5.conf: %v", err)
	}

	mssqlImage := kerberosContainerImage("MSSQL_KRB5_MSSQL_IMAGE", defaultKerberosMSSQLImage)
	mssqlC, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        mssqlImage,
			ExposedPorts: []string{"1433/tcp"},
			Env: map[string]string{
				"KRB5_REALM":            krb5TestRealm,
				"AD_DC_HOST":            krb5TestDCHostname,
				"AD_ADMIN_PASS":         krb5TestAdminPass,
				"MSSQL_SA_PASSWORD":     krb5TestSAPassword,
				"AD_SVC_LOGIN":          krb5TestExpectedLogin,
				"MSSQL_TEST_DB":         krb5TestDatabase,
				"MSSQL_MEMORY_LIMIT_MB": "2048",
			},
			// Cap CPU so sqlservr does not try to scale its thread pool and memory
			// targets to all host cores on large shared CI workers (e.g. 64 vCPU).
			HostConfigModifier: func(hc *container.HostConfig) {
				hc.NanoCPUs = 2_000_000_000
			},
			Files: []testcontainers.ContainerFile{
				{
					HostFilePath:      mssqlKeytabPath,
					ContainerFilePath: "/var/opt/mssql/secrets/mssql.keytab",
					FileMode:          0o600,
				},
			},
			Networks: []string{nw.Name},
			NetworkAliases: map[string][]string{
				nw.Name: {krb5TestSQLHostname, "sql1"},
			},
			WaitingFor: wait.ForAll(
				wait.ForLog("KERBEROS_MSSQL_READY"),
				wait.ForListeningPort("1433/tcp"),
			).WithDeadline(4 * time.Minute),
		},
		Started: true,
	})
	testcontainers.CleanupContainer(t, mssqlC)
	if err != nil {
		t.Fatalf("failed to start Kerberos SQL Server container: %v", err)
	}

	sqlHost, err := mssqlC.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get SQL Server host: %v", err)
	}
	sqlPort, err := mssqlC.MappedPort(ctx, "1433/tcp")
	if err != nil {
		t.Fatalf("failed to get SQL Server mapped port: %v", err)
	}

	return &kerberosFixture{
		Realm:              krb5TestRealm,
		KDCAddr:            kdcAddr,
		SQLHost:            sqlHost,
		SQLPort:            sqlPort.Port(),
		Database:           krb5TestDatabase,
		User:               krb5TestSVCUser,
		Password:           krb5TestSVCPass,
		ExpectedLogin:      krb5TestExpectedLogin,
		SPN:                krb5TestSQLSPN,
		KeytabFilePath:     clientKeytabPath,
		KeytabBase64:       base64.StdEncoding.EncodeToString(clientKeytabBytes),
		CredCacheFilePath:  credCachePath,
		Krb5ConfigFilePath: krb5ConfPath,
		SAPassword:         krb5TestSAPassword,
	}
}
