// Copyright 2024 Google LLC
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

package server_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/auth/generic"
	"github.com/googleapis/mcp-toolbox/internal/embeddingmodels"
	_ "github.com/googleapis/mcp-toolbox/internal/embeddingmodels/gemini"
	"github.com/googleapis/mcp-toolbox/internal/group"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/prompts"
	_ "github.com/googleapis/mcp-toolbox/internal/prompts/custom"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	_ "github.com/googleapis/mcp-toolbox/internal/resources/file"
	"github.com/googleapis/mcp-toolbox/internal/resources/text"
	"github.com/googleapis/mcp-toolbox/internal/server"
	v20260728 "github.com/googleapis/mcp-toolbox/internal/server/mcp/v20260728"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/alloydbpg"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudgda"
	_ "github.com/googleapis/mcp-toolbox/internal/sources/postgres"
	_ "github.com/googleapis/mcp-toolbox/internal/sources/sqlite"
	"github.com/googleapis/mcp-toolbox/internal/telemetry"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	_ "github.com/googleapis/mcp-toolbox/internal/tools/http"
	"github.com/googleapis/mcp-toolbox/internal/tools/mysql/mysqlexecutesql"
	"github.com/googleapis/mcp-toolbox/internal/tools/postgres/postgresexecutesql"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"go.opentelemetry.io/otel/trace"
)

// Helper function to create temporary self-signed certs for the test
func generateTestCerts(t *testing.T) (string, string, func()) {
	priv, _ := rsa.GenerateKey(rand.Reader, 2048)

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{Organization: []string{"Test Co"}},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("failed to create certificate: %v", err)
	}

	// Create temp files
	certFile, err := os.CreateTemp("", "cert.*.pem")
	if err != nil {
		t.Fatalf("failed to create temp cert file: %v", err)
	}

	keyFile, err := os.CreateTemp("", "key.*.pem")
	if err != nil {
		t.Fatalf("failed to create temp key file: %v", err)
	}

	// Check the error return values for pem.Encode
	if err := pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: derBytes}); err != nil {
		t.Fatalf("failed to encode certificate: %v", err)
	}

	if err := pem.Encode(keyFile, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}); err != nil {
		t.Fatalf("failed to encode key: %v", err)
	}

	certFile.Close()
	keyFile.Close()

	cleanup := func() {
		os.Remove(certFile.Name())
		os.Remove(keyFile.Name())
	}

	return certFile.Name(), keyFile.Name(), cleanup
}

func TestServe(t *testing.T) {
	certFile, keyFile, cleanupCerts := generateTestCerts(t)
	defer cleanupCerts()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	otelShutdown, err := telemetry.SetupOTel(ctx, "0.0.0", "", false, "", "toolbox")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	defer func() {
		err := otelShutdown(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
	}()

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	tests := []struct {
		name string
		cert string
		key  string
		addr string
		port int
	}{
		{
			name: "HTTP mode",
			addr: "127.0.0.1",
			port: 5001,
		},
		{
			name: "HTTPS mode",
			cert: certFile,
			key:  keyFile,
			addr: "127.0.0.1",
			port: 5002,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := server.ServerConfig{
				Version:      "0.0.0",
				Address:      tt.addr,
				Port:         tt.port,
				AllowedHosts: []string{"*"},
			}

			instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}

			ctx = util.WithInstrumentation(ctx, instrumentation)

			s, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("unable to initialize server: %v", err)
			}

			err = s.Listen(ctx, tt.cert, tt.key)
			if err != nil {
				t.Fatalf("unable to start server: %v", err)
			}

			// start server in background
			go func() {
				if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
					t.Errorf("server serve error: %v", err)
				}
			}()

			// Setup Client to handle self-signed certs
			client := &http.Client{
				Transport: &http.Transport{
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
				},
			}

			useTLS := tt.cert != "" || tt.key != ""
			protocol := "http"
			if useTLS {
				protocol = "https"
			}

			url := fmt.Sprintf("%s://%s:%d/", protocol, tt.addr, tt.port)
			resp, err := client.Get(url)
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatalf("response status code is not 200")
			}
			raw, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("error reading from request body: %s", err)
			}
			if got := string(raw); strings.Contains(got, "0.0.0") {
				t.Fatalf("version missing from output: %q", got)
			}
		})
	}

}

func TestHealthz(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, port := "127.0.0.1", 0
	cfg := server.ServerConfig{
		Version:      "0.0.0",
		Address:      addr,
		Port:         port,
		AllowedHosts: []string{"*"},
	}

	otelShutdown, err := telemetry.SetupOTel(ctx, "0.0.0", "", false, "", "toolbox")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	defer func() {
		err := otelShutdown(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
	}()

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("unable to initialize server: %v", err)
	}

	err = s.Listen(ctx, "", "")
	if err != nil {
		t.Fatalf("unable to start server: %v", err)
	}

	errCh := make(chan error)
	go func() {
		defer close(errCh)
		if serveErr := s.Serve(ctx); serveErr != nil {
			errCh <- serveErr
		}
	}()

	url := fmt.Sprintf("http://%s/healthz", s.Addr())
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("error when sending a request: %s", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %q", ct)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("error reading from request body: %s", err)
	}

	var body map[string]string
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("expected JSON body, got %q: %s", string(raw), err)
	}
	if body["status"] != "ok" {
		t.Fatalf(`expected {"status":"ok"}, got %q`, string(raw))
	}
}

// TestHealthzBypassesHostCheck verifies that /healthz is reachable even when
// AllowedHosts does not include the request host. Container probes (Kubernetes,
// Docker, Cloud Run) commonly hit the endpoint via the pod IP or localhost,
// so the strict host validation must not block them.
func TestHealthzBypassesHostCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, port := "127.0.0.1", 0
	cfg := server.ServerConfig{
		Version:      "0.0.0",
		Address:      addr,
		Port:         port,
		AllowedHosts: []string{"toolbox.example.com"},
	}

	otelShutdown, err := telemetry.SetupOTel(ctx, "0.0.0", "", false, "", "toolbox")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	defer func() {
		err := otelShutdown(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
	}()

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("unable to initialize server: %v", err)
	}

	err = s.Listen(ctx, "", "")
	if err != nil {
		t.Fatalf("unable to start server: %v", err)
	}

	errCh := make(chan error)
	go func() {
		defer close(errCh)
		if serveErr := s.Serve(ctx); serveErr != nil {
			errCh <- serveErr
		}
	}()

	// Hit /healthz via the pod IP (127.0.0.1), which is not in AllowedHosts.
	url := fmt.Sprintf("http://%s/healthz", s.Addr())
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("error when sending a request: %s", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected /healthz to bypass host check and return 200, got %d", resp.StatusCode)
	}

	// Sanity check: confirm the host check is still active for other paths.
	rootURL := fmt.Sprintf("http://%s/", s.Addr())
	rootResp, err := http.Get(rootURL)
	if err != nil {
		t.Fatalf("error when sending root request: %s", err)
	}
	defer rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected / to be blocked by host check (403), got %d", rootResp.StatusCode)
	}
}

func TestUpdateServer(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}

	addr, port := "127.0.0.1", 5000
	cfg := server.ServerConfig{
		Version: "0.0.0",
		Address: addr,
		Port:    port,
	}

	instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	ctx = util.WithInstrumentation(ctx, instrumentation)

	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("error setting up server: %s", err)
	}

	newSources := map[string]sources.Source{
		"example-source": &alloydbpg.Source{
			Config: alloydbpg.Config{
				Name: "example-alloydb-source",
				Type: "alloydb-postgres",
			},
		},
	}
	newAuth := map[string]auth.AuthService{"example-auth": nil}
	newEmbeddingModels := map[string]embeddingmodels.EmbeddingModel{"example-model": nil}
	newTools := map[string]tools.Tool{"example-tool": nil}
	newPrompts := map[string]prompts.Prompt{"example-prompt": testutils.NewMockPrompt("example-prompt", "", prompts.Arguments{})}
	newGroups := map[string]group.Group{
		"example-toolset": group.NewGroup(group.GroupConfig{Name: "example-toolset", ToolNames: []string{"example-tool"}}),
	}
	newResources := map[string]resources.Resource{"example-resource": nil}
	newResourceTemplates := map[string]resources.ResourceTemplate{"example-template": nil}
	s.PrimitiveMgr.SetPrimitives(newSources, newAuth, newEmbeddingModels, newTools, newPrompts, newResources, newResourceTemplates, newGroups)
	if err != nil {
		t.Errorf("error updating server: %s", err)
	}

	gotSource, _ := s.PrimitiveMgr.GetSource("example-source")
	if diff := cmp.Diff(gotSource, newSources["example-source"]); diff != "" {
		t.Errorf("error updating server, sources (-want +got):\n%s", diff)
	}

	gotAuthService, _ := s.PrimitiveMgr.GetAuthService("example-auth")
	if diff := cmp.Diff(gotAuthService, newAuth["example-auth"]); diff != "" {
		t.Errorf("error updating server, authServices (-want +got):\n%s", diff)
	}

	gotTool, _ := s.PrimitiveMgr.GetTool("example-tool")
	if diff := cmp.Diff(gotTool, newTools["example-tool"]); diff != "" {
		t.Errorf("error updating server, tools (-want +got):\n%s", diff)
	}

	wantGroup := newGroups["example-toolset"]
	gotGroup, ok := s.PrimitiveMgr.GetGroup("example-toolset")
	if !ok {
		t.Fatal("expected group \"example-toolset\" to exist")
	}
	if diff := cmp.Diff(wantGroup, gotGroup, cmp.AllowUnexported(group.Group{})); diff != "" {
		t.Errorf("error updating server, group (-want +got):\n%s", diff)
	}

	gotPrompt, _ := s.PrimitiveMgr.GetPrompt("example-prompt")
	if diff := cmp.Diff(gotPrompt, newPrompts["example-prompt"], cmp.AllowUnexported(testutils.MockPrompt{})); diff != "" {
		t.Errorf("error updating server, prompts (-want +got):\n%s", diff)
	}

	gotResource, _ := s.PrimitiveMgr.GetResource("example-resource")
	if diff := cmp.Diff(gotResource, newResources["example-resource"]); diff != "" {
		t.Errorf("error updating server, resources (-want +got):\n%s", diff)
	}

	gotTemplate, _ := s.PrimitiveMgr.GetResourceTemplate("example-template")
	if diff := cmp.Diff(gotTemplate, newResourceTemplates["example-template"]); diff != "" {
		t.Errorf("error updating server, resource templates (-want +got):\n%s", diff)
	}
}

func TestEndpointSecurityAllowedOrigin(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}

	testCases := []struct {
		desc           string
		allowedOrigins []string
		origin         string
		corsBlocked    bool
	}{
		{
			desc:           "allowed origin all",
			allowedOrigins: []string{"*"},
			origin:         "https://evil.com",
		},
		{
			desc:           "allowed origin trusted with trusted origin",
			allowedOrigins: []string{"https://trusted.com"},
			origin:         "https://trusted.com",
		},
		{
			desc:           "allowed origin trusted with evil origin",
			allowedOrigins: []string{"https://trusted.com"},
			origin:         "https://evil.com",
			corsBlocked:    true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			addr, port := "127.0.0.1", 0
			cfg := server.ServerConfig{
				Version:        "0.0.0",
				Address:        addr,
				Port:           port,
				EnableAPI:      true,
				AllowedOrigins: tc.allowedOrigins,
				AllowedHosts:   []string{"*"},
			}

			instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}

			ctx = util.WithInstrumentation(ctx, instrumentation)

			s, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("error setting up server: %s", err)
			}

			err = s.Listen(ctx, "", "")
			if err != nil {
				t.Fatalf("unable to start server: %v", err)
			}

			urlAddr := s.Addr()

			// start server in background
			go func() {
				if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
					t.Errorf("server serve error: %v", err)
				}
			}()

			// test every endpoints that we support in Toolbox
			endpoints := []struct {
				desc        string
				requestType string
				url         string
			}{
				{
					desc:        "GET api toolset",
					requestType: "GET",
					url:         "/api/toolset",
				},
				{
					desc:        "GET api tool",
					requestType: "GET",
					url:         "/api/tool/tool_one",
				},
				{
					desc:        "POST api tool",
					requestType: "POST",
					url:         "/api/tool/tool_one/invoke",
				},
				{
					desc:        "GET mcp sse",
					requestType: "GET",
					url:         "/mcp/sse",
				},
				{
					desc:        "GET mcp",
					requestType: "GET",
					url:         "/mcp",
				},
				{
					desc:        "POST mcp",
					requestType: "POST",
					url:         "/mcp",
				},
				{
					desc:        "DELETE mcp",
					requestType: "DELETE",
					url:         "/mcp",
				},
			}
			for _, e := range endpoints {
				t.Run(e.desc, func(t *testing.T) {
					url := fmt.Sprintf("http://%s%s", urlAddr, e.url)
					client := &http.Client{}
					req, err := http.NewRequest(e.requestType, url, nil)
					if err != nil {
						t.Fatalf("Failed to create request: %v", err)
					}
					req.Header.Set("Origin", tc.origin)
					resp, err := client.Do(req)
					if err != nil {
						t.Fatalf("Failed to send request: %v", err)
					}
					defer resp.Body.Close()

					gotOrigin := resp.Header.Get("Access-Control-Allow-Origin")
					if !tc.corsBlocked {
						// if cors is not blocked, the origin header should be
						// within allowedOrigins
						if !slices.Contains(tc.allowedOrigins, gotOrigin) {
							t.Errorf(`origin "%s" is not part of allowed origins %s`, gotOrigin, tc.allowedOrigins)
						}
					} else if tc.corsBlocked {
						// if cors is blocked, the origin header should not
						// contain origin
						if gotOrigin == "*" {
							t.Errorf("REGRESSION: Server is forcing a wildcard '*' header!")
						}
						if gotOrigin == tc.origin {
							t.Errorf("server allowed an origin not in the whitelist: %s", gotOrigin)
						}
					}
				})
			}
		})
	}
}

func TestEndpointSecurityAllowedHost(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}

	testCases := []struct {
		desc         string
		allowedHosts []string
		host         string
		wantStatus   int
	}{
		{
			desc:         "allowed hosts all",
			allowedHosts: []string{"*"},
			host:         "evil.com",
			wantStatus:   http.StatusOK,
		},
		{
			desc:         "allowed hosts trusted with trusted host",
			allowedHosts: []string{"trusted.com"},
			host:         "trusted.com",
			wantStatus:   http.StatusOK,
		},
		{
			desc:         "allowed hosts trusted with evil host",
			allowedHosts: []string{"trusted.com"},
			host:         "evil.com",
			wantStatus:   http.StatusForbidden,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			addr, port := "127.0.0.1", 0
			cfg := server.ServerConfig{
				Version:      "0.0.0",
				Address:      addr,
				Port:         port,
				EnableAPI:    true,
				AllowedHosts: tc.allowedHosts,
			}

			instrumentation, err := telemetry.CreateTelemetryInstrumentation(cfg.Version)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}

			ctx = util.WithInstrumentation(ctx, instrumentation)

			s, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("error setting up server: %s", err)
			}

			err = s.Listen(ctx, "", "")
			if err != nil {
				t.Fatalf("unable to start server: %v", err)
			}

			urlAddr := s.Addr()
			_, actualPort, err := net.SplitHostPort(urlAddr)
			if err != nil {
				t.Fatalf("failed to parse server address: %v", err)
			}
			hostWithPort := net.JoinHostPort(tc.host, actualPort)

			// start server in background
			go func() {
				if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
					t.Errorf("server serve error: %v", err)
				}
			}()

			// test every endpoints that we support in Toolbox
			endpoints := []struct {
				desc        string
				requestType string
				url         string
				requestErr  int
				errStr      string
			}{
				{
					desc:        "GET api toolset",
					requestType: "GET",
					url:         "/api/toolset",
				},
				{
					desc:        "GET api tool",
					requestType: "GET",
					url:         "/api/tool/tool_one",
					requestErr:  http.StatusNotFound,
					errStr:      "invalid tool name",
				},
				{
					desc:        "POST api tool",
					requestType: "POST",
					url:         "/api/tool/tool_one/invoke",
					requestErr:  http.StatusNotFound,
					errStr:      "invalid tool name",
				},
				{
					desc:        "GET mcp sse",
					requestType: "GET",
					url:         "/mcp/sse",
				},
				{
					desc:        "GET mcp",
					requestType: "GET",
					url:         "/mcp",
					requestErr:  http.StatusMethodNotAllowed,
					errStr:      "toolbox does not support streaming in streamable HTTP transport",
				},
				{
					desc:        "POST mcp",
					requestType: "POST",
					url:         "/mcp",
				},
				{
					desc:        "DELETE mcp",
					requestType: "DELETE",
					url:         "/mcp",
				},
			}
			for _, e := range endpoints {
				t.Run(e.desc, func(t *testing.T) {
					url := fmt.Sprintf("http://%s%s", urlAddr, e.url)
					client := &http.Client{}
					req, err := http.NewRequest(e.requestType, url, nil)
					if err != nil {
						t.Fatalf("Failed to create request: %v", err)
					}
					req.Host = hostWithPort
					resp, err := client.Do(req)
					if err != nil {
						t.Fatalf("Failed to send request: %v", err)
					}
					defer resp.Body.Close()

					if resp.StatusCode != tc.wantStatus {
						bodyBytes, _ := io.ReadAll(resp.Body)
						if resp.StatusCode == e.requestErr {
							if !strings.Contains(string(bodyBytes), e.errStr) {
								t.Fatalf("got err %s, expected error %s", string(bodyBytes), e.errStr)
							}
							return
						}
						t.Fatalf("expected status %d, got %d: %s", tc.wantStatus, resp.StatusCode, string(bodyBytes))
					}
				})
			}
		})
	}
}

func TestNameValidation(t *testing.T) {
	testCases := []struct {
		desc         string
		resourceName string
		errStr       string
	}{
		{
			desc:         "names with 0 length",
			resourceName: "",
			errStr:       "resource name SHOULD be between 1 and 128 characters in length (inclusive)",
		},
		{
			desc:         "names with allowed length",
			resourceName: "foo",
		},
		{
			desc:         "names with 128 length",
			resourceName: strings.Repeat("a", 128),
		},
		{
			desc:         "names with more than 128 length",
			resourceName: strings.Repeat("a", 129),
			errStr:       "resource name SHOULD be between 1 and 128 characters in length (inclusive)",
		},
		{
			desc:         "names with space",
			resourceName: "foo bar",
			errStr:       "invalid character for resource name; only uppercase and lowercase ASCII letters (A-Z, a-z), digits (0-9), underscore (_), hyphen (-), and dot (.) is allowed",
		},
		{
			desc:         "names with commas",
			resourceName: "foo,bar",
			errStr:       "invalid character for resource name; only uppercase and lowercase ASCII letters (A-Z, a-z), digits (0-9), underscore (_), hyphen (-), and dot (.) is allowed",
		},
		{
			desc:         "names with other special character",
			resourceName: "foo!",
			errStr:       "invalid character for resource name; only uppercase and lowercase ASCII letters (A-Z, a-z), digits (0-9), underscore (_), hyphen (-), and dot (.) is allowed",
		},
		{
			desc:         "names with allowed special character",
			resourceName: "foo_.-bar6",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			err := server.NameValidation(tc.resourceName)
			if err != nil {
				if tc.errStr != err.Error() {
					t.Fatalf("unexpected error: %s", err)
				}
			}
			if err == nil && tc.errStr != "" {
				t.Fatalf("expect error: %s", tc.errStr)
			}
		})
	}
}

func TestPRMEndpoint(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup telemetry and logging
	otelShutdown, err := telemetry.SetupOTel(ctx, "0.0.0", "", false, "", "toolbox")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	defer func() {
		if err := otelShutdown(ctx); err != nil {
			t.Fatalf("unexpected error shutting down otel: %s", err)
		}
	}()

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	// Create a mock OIDC server to bypass JWKS discovery during init
	mockOIDC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"issuer": "http://%s", "jwks_uri": "http://%s/jwks"}`, r.Host, r.Host)
			return
		}
		if r.URL.Path == "/jwks" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"keys": []}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockOIDC.Close()

	tests := []struct {
		name         string
		toolboxURL   string
		wantEndpoint string
		wantResource string
		wantErr      string
	}{
		{
			name:         "valid absolute url without path",
			toolboxURL:   "https://my-toolbox.example.com",
			wantEndpoint: "/.well-known/oauth-protected-resource",
			wantResource: "https://my-toolbox.example.com",
		},
		{
			name:         "valid absolute url with path",
			toolboxURL:   "https://my-toolbox.example.com/mcp",
			wantEndpoint: "/.well-known/oauth-protected-resource/mcp",
			wantResource: "https://my-toolbox.example.com/mcp",
		},
		{
			name:         "valid relative path without leading slash",
			toolboxURL:   "mcp",
			wantEndpoint: "/.well-known/oauth-protected-resource/mcp",
			wantResource: "mcp",
		},
		{
			name:         "valid relative path with leading slash",
			toolboxURL:   "/mcp",
			wantEndpoint: "/.well-known/oauth-protected-resource/mcp",
			wantResource: "/mcp",
		},
		{
			name:       "invalid absolute url missing host",
			toolboxURL: "http://",
			wantErr:    "must be a valid absolute URL with scheme and host",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := server.ServerConfig{
				Version:      "0.0.0",
				Address:      "127.0.0.1",
				Port:         0,
				ToolboxUrl:   tc.toolboxURL,
				AllowedHosts: []string{"*"},
				AuthServiceConfigs: map[string]auth.AuthServiceConfig{
					"generic1": generic.Config{
						Name:                "generic1",
						Type:                generic.AuthServiceType,
						McpEnabled:          true,
						AuthorizationServer: mockOIDC.URL,
						ScopesRequired:      []string{"read", "write"},
					},
				},
			}

			s, err := server.NewServer(ctx, cfg)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unable to initialize server: %v", err)
			}

			if err := s.Listen(ctx, "", ""); err != nil {
				t.Fatalf("unable to start server: %v", err)
			}

			go func() {
				if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
					t.Errorf("server serve error: %v", err)
				}
			}()
			defer func() {
				if err := s.Shutdown(ctx); err != nil {
					t.Errorf("failed to cleanly shutdown server: %v", err)
				}
			}()

			reqURL := fmt.Sprintf("http://%s%s", s.Addr(), tc.wantEndpoint)
			resp, err := http.Get(reqURL)
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status %d, got %d", http.StatusOK, resp.StatusCode)
			}

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("unexpected error reading body: %s", err)
			}

			var got map[string]any
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("unexpected error unmarshalling body: %s", err)
			}

			want := map[string]any{
				"resource": tc.wantResource,
				"authorization_servers": []any{
					mockOIDC.URL,
				},
				"scopes_supported":         []any{"read", "write"},
				"bearer_methods_supported": []any{"header"},
			}

			if !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected PRM response:\ngot  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestPRMOverride(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup a temporary PRM file
	prmContent := `{
		"resource": "https://override.example.com",
		"authorization_servers": ["https://auth.example.com"],
		"scopes_supported": ["read", "write"],
		"bearer_methods_supported": ["header"]
	}`
	tmpFile, err := os.CreateTemp("", "prm-*.json")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmpFile.Name())
	if err := os.WriteFile(tmpFile.Name(), []byte(prmContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Setup Logging and Instrumentation (Using Discard to act as Noop)
	testLogger, err := log.NewStdLogger(io.Discard, io.Discard, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	// Configure the server with the Override Flag
	addr, port := "127.0.0.1", 5004
	cfg := server.ServerConfig{
		Version:      "0.0.0",
		Address:      addr,
		Port:         port,
		McpPrmFile:   tmpFile.Name(),
		AllowedHosts: []string{"*"},
	}

	// Initialize and Start the Server
	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("unable to initialize server: %v", err)
	}

	if err := s.Listen(ctx, "", ""); err != nil {
		t.Fatalf("unable to start listener: %v", err)
	}

	go func() {
		if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
			fmt.Printf("Server serve error: %v\n", err)
		}
	}()
	defer func() {
		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("failed to cleanly shutdown server: %v", err)
		}
	}()

	// Perform the request to the well-known endpoint
	url := fmt.Sprintf("http://%s:%d/.well-known/oauth-protected-resource", addr, port)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("error when sending request: %s", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("error reading body: %s", err)
	}

	// Verification
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("invalid json response: %s", err)
	}

	if got["resource"] != "https://override.example.com" {
		t.Errorf("expected resource 'https://override.example.com', got '%v'", got["resource"])
	}
}

// TestLegacyAPIGone verifies that requests to legacy /api/* endpoints return 410 Gone.
func TestLegacyAPIGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup Logging and Instrumentation (Using Discard to act as Noop)
	testLogger, err := log.NewStdLogger(io.Discard, io.Discard, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	// Configure the server (EnableAPI defaults to false)
	addr, port := "127.0.0.1", 5005
	cfg := server.ServerConfig{
		Version:      "0.0.0",
		Address:      addr,
		Port:         port,
		AllowedHosts: []string{"*"},
	}

	// Initialize and Start the Server
	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("unable to initialize server: %v", err)
	}

	if err := s.Listen(ctx, "", ""); err != nil {
		t.Fatalf("unable to start listener: %v", err)
	}

	go func() {
		if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
			fmt.Printf("Server serve error: %v\n", err)
		}
	}()
	defer func() {
		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("failed to cleanly shutdown server: %v", err)
		}
	}()

	// Perform the request to a legacy endpoint
	url := fmt.Sprintf("http://%s:%d/api/tool/list", addr, port)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("error when sending request: %s", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusGone {
		t.Fatalf("expected status 410 (Gone), got %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("error reading body: %s", err)
	}

	want := "/api native endpoints are disabled by default. Please use the standard /mcp JSON-RPC endpoint"
	if !strings.Contains(string(body), want) {
		t.Errorf("expected response body to contain %q, got %q", want, string(body))
	}
}

func TestMCPAuthMiddleware(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup telemetry and logging
	otelShutdown, err := telemetry.SetupOTel(ctx, "0.0.0", "", false, "", "toolbox")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	defer func() {
		if err := otelShutdown(ctx); err != nil {
			t.Fatalf("unexpected error shutting down otel: %s", err)
		}
	}()

	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	// Setup mock introspection server
	var mockResponse map[string]any
	var mockStatus int
	var mockRawResponse string

	mockOIDC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"issuer": "http://%s", "jwks_uri": "http://%s/jwks", "introspection_endpoint": "http://%s/introspect"}`, r.Host, r.Host, r.Host)
			return
		}
		if r.URL.Path == "/jwks" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"keys": []}`)
			return
		}
		if r.URL.Path == "/introspect" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(mockStatus)
			if mockRawResponse != "" {
				_, _ = w.Write([]byte(mockRawResponse))
			} else {
				respCopy := make(map[string]any)
				for k, v := range mockResponse {
					respCopy[k] = v
				}
				if _, hasIss := respCopy["iss"]; !hasIss {
					respCopy["iss"] = "http://" + r.Host
				}
				_ = json.NewEncoder(w).Encode(respCopy)
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockOIDC.Close()

	// Configure the server
	addr, port := "127.0.0.1", 5004
	cfg := server.ServerConfig{
		Version:      "0.0.0",
		Address:      addr,
		Port:         port,
		ToolboxUrl:   "https://my-toolbox.example.com",
		AllowedHosts: []string{"*"},
		AuthServiceConfigs: map[string]auth.AuthServiceConfig{
			"generic1": generic.Config{
				Name:                "generic1",
				Type:                generic.AuthServiceType,
				McpEnabled:          true,
				AuthorizationServer: mockOIDC.URL,
				ScopesRequired:      []string{"mcp"},
			},
		},
	}

	// Initialize and start the server
	s, err := server.NewServer(ctx, cfg)
	if err != nil {
		t.Fatalf("unable to initialize server: %v", err)
	}

	if err := s.Listen(ctx, "", ""); err != nil {
		t.Fatalf("unable to start server: %v", err)
	}

	errCh := make(chan error)
	go func() {
		defer close(errCh)
		if err := s.Serve(ctx); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	defer func() {
		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("failed to cleanly shutdown server: %v", err)
		}
	}()

	tests := []struct {
		name           string
		token          string
		setupMock      func()
		wantStatusCode int
	}{
		{
			name:  "valid opaque token",
			token: "valid-token",
			setupMock: func() {
				mockStatus = http.StatusOK
				mockResponse = map[string]any{
					"active": true,
					"scope":  "mcp",
					"aud":    "test-audience",
					"exp":    time.Now().Add(time.Hour).Unix(),
				}
				mockRawResponse = ""
			},
			wantStatusCode: http.StatusOK,
		},
		{
			name:  "insufficient scope",
			token: "bad-scope-token",
			setupMock: func() {
				mockStatus = http.StatusOK
				mockResponse = map[string]any{
					"active": true,
					"scope":  "wrong-scope",
					"aud":    "test-audience",
					"exp":    time.Now().Add(time.Hour).Unix(),
				}
				mockRawResponse = ""
			},
			wantStatusCode: http.StatusForbidden,
		},
		{
			name:  "malformed introspection",
			token: "any-token",
			setupMock: func() {
				mockStatus = http.StatusOK
				mockRawResponse = "{invalid json}"
			},
			wantStatusCode: http.StatusInternalServerError,
		},
		{
			name:  "unreachable introspection",
			token: "any-token",
			setupMock: func() {
				mockOIDC.Close()
			},
			wantStatusCode: http.StatusInternalServerError,
		},
	}

	url := fmt.Sprintf("http://%s:%d/mcp", addr, port)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setupMock()

			reqBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
			req, _ := http.NewRequest("POST", url, bytes.NewBuffer(reqBody))
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("Content-Type", "application/json")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatusCode {
				t.Errorf("expected status %d, got %d", tc.wantStatusCode, resp.StatusCode)
			}

			contentType := resp.Header.Get("Content-Type")
			if !strings.Contains(contentType, "application/json") {
				t.Errorf("expected Content-Type to contain application/json, got %q", contentType)
			}

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("failed to read body: %v", err)
			}

			var jsonResp map[string]any
			if err := json.Unmarshal(body, &jsonResp); err != nil {
				t.Errorf("response body is not valid JSON: %v\nBody: %s", err, string(body))
			}

			if tc.wantStatusCode != http.StatusOK {
				if _, ok := jsonResp["error"]; !ok {
					t.Errorf("expected error field in response, got: %s", string(body))
				}
				if jsonResp["jsonrpc"] != "2.0" {
					t.Errorf("expected jsonrpc 2.0, got: %v", jsonResp["jsonrpc"])
				}
			} else {
				if _, ok := jsonResp["result"]; !ok {
					t.Errorf("expected result field in response, got: %s", string(body))
				}
			}
		})
	}
}

func TestDuplicateResourceConfig(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		yaml string
	}{
		{
			name: "duplicate source",
			yaml: `
kind: source
name: my_source
type: alloydb-postgres
project: my-project
region: us-central1
cluster: my-cluster
instance: my-instance
database: my-db
---
kind: source
name: my_source
type: alloydb-postgres
project: my-project
region: us-central1
cluster: my-cluster
instance: my-instance
database: my-db
`,
		},
		{
			name: "duplicate authService",
			yaml: `
kind: authService
name: my_auth
type: generic
audience: my-audience
authorizationServer: https://example.com
---
kind: authService
name: my_auth
type: generic
audience: my-audience
authorizationServer: https://example.com
`,
		},
		{
			name: "duplicate tool",
			yaml: `
kind: tool
name: my_tool
type: http
source: my_source
path: /a
method: GET
---
kind: tool
name: my_tool
type: http
source: my_source
path: /b
method: GET
`,
		},
		{
			name: "duplicate toolset",
			yaml: `
kind: toolset
name: my_toolset
tools:
  - tool_a
---
kind: toolset
name: my_toolset
tools:
  - tool_b
`,
		},
		{
			name: "duplicate embeddingModel",
			yaml: `
kind: embeddingModel
name: my_model
type: gemini
model: text-embedding-005
---
kind: embeddingModel
name: my_model
type: gemini
model: text-embedding-005
`,
		},
		{
			name: "duplicate prompt",
			yaml: `
kind: prompt
name: my_prompt
messages:
  - role: user
    content: hello
---
kind: prompt
name: my_prompt
messages:
  - role: user
    content: world
`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, []byte(tc.yaml))
			if err == nil {
				t.Fatalf("UnmarshalPrimitiveConfig() expected a duplicate error, got nil")
			}
			if !strings.Contains(err.Error(), "declared more than once") {
				t.Fatalf("UnmarshalPrimitiveConfig() error = %v, want it to mention 'declared more than once'", err)
			}
		})
	}
}

func TestInitializeConfigs(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)
	t.Run("valid initialization", func(t *testing.T) {
		sourceConfig1 := testutils.MockSourceConfig{Name: "my-source", Type: "mock-source"}
		source1, _ := sourceConfig1.Initialize(ctx, nil)
		tools1 := testutils.NewMockTool("my-tool", "mock tool for offline config", "my-source", nil, false, false)
		validCfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"my-source": testutils.MockSourceConfig{Name: "my-source", Type: "mock-source"},
			},
			ToolConfigs: server.ToolConfigs{
				"my-tool": tools1.ToConfig(),
			},
		}
		sourcesMap, _, _, toolsMap, _, _, _, _, err := server.InitializeConfigs(ctx, validCfg)
		if err != nil {
			t.Fatalf("unexpected error during config initialization: %s", err)
		}
		wantSourcesMap := map[string]sources.Source{"my-source": source1}
		wantToolsMap := map[string]tools.Tool{"my-tool": tools1}
		if !reflect.DeepEqual(sourcesMap, wantSourcesMap) {
			t.Fatalf("sources map mismatch: want %s, got %s", wantSourcesMap, sourcesMap)
		}
		if !reflect.DeepEqual(toolsMap, wantToolsMap) {
			t.Fatalf("tools map mismatch: want %s, got %s", wantToolsMap, toolsMap)
		}
	})
	t.Run("invalid initialization", func(t *testing.T) {
		invalidCfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"my-source": testutils.MockSourceConfig{Name: "my-source", Type: "invalid-type"},
			},
			ToolConfigs: server.ToolConfigs{
				"my-invalid-tool": testutils.NewMockTool("my-tool", "mock tool for offline config", "my-source", nil, false, false).ToConfig(),
			},
		}
		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, invalidCfg)
		if err == nil {
			t.Fatalf("expected error but got nil")
		}
		wantErr := `invalid source for "mock-tool" tool: source "my-source" is not a compatible type`
		if err.Error() != wantErr {
			t.Fatalf("unexpected error: want %s, got %s", wantErr, err.Error())
		}
	})
	t.Run("succeeds when UI resource is present globally", func(t *testing.T) {
		cfg := server.ServerConfig{
			ToolConfigs: map[string]tools.ToolConfig{
				"tool-with-ui": testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{
						Name: "tool-with-ui",
						UI: &tools.ToolUIMetadata{
							Resource: "valid-resource",
						},
					},
				},
			},
			ResourceConfigs: map[string]resources.ResourceConfig{
				"valid-resource": &testutils.MockResourceConfig{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{
							Name: "valid-resource",
							UI:   true,
						},
					},
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err != nil {
			t.Fatalf("expected InitializeConfigs to succeed, got: %v", err)
		}
	})

	t.Run("succeeds when tool references an unverified UI resource", func(t *testing.T) {
		cfg := server.ServerConfig{
			ToolConfigs: map[string]tools.ToolConfig{
				"tool-with-ui": testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{
						Name: "tool-with-ui",
						UI: &tools.ToolUIMetadata{
							Resource: "unverified-resource",
						},
					},
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err != nil {
			t.Fatalf("expected InitializeConfigs to succeed without checking UI resource, got: %v", err)
		}
	})

	t.Run("fails when group directly includes a UI resource", func(t *testing.T) {
		cfg := server.ServerConfig{
			ResourceConfigs: map[string]resources.ResourceConfig{
				"ui-resource": &testutils.MockResourceConfig{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{
							Name: "ui-resource",
							UI:   true,
						},
					},
				},
			},
			GroupConfigs: map[string]group.GroupConfig{
				"mygroup": {
					Name:          "mygroup",
					ResourceNames: []string{"ui-resource"},
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err == nil {
			t.Fatal("expected InitializeConfigs to fail")
		}
		if !strings.Contains(err.Error(), "UI resource \"ui-resource\" cannot be included in group \"mygroup\"") {
			t.Fatalf("expected UI resource cannot be included in group error, got: %v", err)
		}
	})

	t.Run("succeeds when UI resource is present globally in offline mode", func(t *testing.T) {
		cfg := server.ServerConfig{
			ToolConfigs: map[string]tools.ToolConfig{
				"tool-with-ui": testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{
						Name: "tool-with-ui",
						UI: &tools.ToolUIMetadata{
							Resource: "valid-resource",
						},
					},
				},
			},
			ResourceConfigs: map[string]resources.ResourceConfig{
				"valid-resource": &testutils.MockResourceConfig{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{
							Name: "valid-resource",
							UI:   true,
						},
					},
				},
			},
		}

		_, _, err := server.InitializeOfflineConfigs(ctx, cfg)
		if err != nil {
			t.Fatalf("expected InitializeOfflineConfigs to succeed, got: %v", err)
		}
	})

	t.Run("fails to start when a skill is invalid", func(t *testing.T) {
		cfg := server.ServerConfig{
			ResourceConfigs: map[string]resources.ResourceConfig{
				"guide": &text.Config{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{Name: "guide", Type: "text", MimeType: "text/markdown"},
						URI:        "skill://analytics-guide/SKILL.md",
					},
					// The text has no frontmatter. Validate rejects it.
					Text: "# Just a heading\n",
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err == nil {
			t.Fatal("expected InitializeConfigs to fail on an invalid skill")
		}
		if !strings.Contains(err.Error(), "frontmatter") {
			t.Errorf("error = %v, want it to name the frontmatter problem", err)
		}
	})

	// The test above passes even if validation rejects every skill. This test
	// checks the opposite case. A correct skill must reach the server.
	t.Run("starts when a skill is valid", func(t *testing.T) {
		cfg := server.ServerConfig{
			ResourceConfigs: map[string]resources.ResourceConfig{
				"guide": &text.Config{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{Name: "guide", Type: "text", MimeType: "text/markdown"},
						URI:        "skill://analytics-guide/SKILL.md",
					},
					Text: "---\nname: analytics-guide\ndescription: Query the warehouse\n---\n\n# Guide\n",
				},
				"queries": &text.Config{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{Name: "queries", Type: "text", MimeType: "text/markdown"},
						URI:        "skill://analytics-guide/references/queries.md",
					},
					Text: "# Common queries\n",
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, resourcesMap, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err != nil {
			t.Fatalf("InitializeConfigs() = %v, want nil", err)
		}
		for _, name := range []string{"guide", "queries"} {
			if _, ok := resourcesMap[name]; !ok {
				t.Errorf("resource %q missing from the map", name)
			}
		}
	})

	// A SKILL.md configured as "guide" must be listed to clients under the
	// skill name from its frontmatter, not under "guide".
	t.Run("lists a SKILL.md under its frontmatter name", func(t *testing.T) {
		const (
			skillMD   = "---\nname: analytics-guide\ndescription: Query the warehouse\n---\n\n# Guide\n"
			queriesMD = "# Common queries\n"
		)
		cfg := server.ServerConfig{
			ResourceConfigs: map[string]resources.ResourceConfig{
				"guide": &text.Config{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{Name: "guide", Type: "text", MimeType: "text/plain"},
						URI:        "skill://analytics-guide/SKILL.md",
					},
					Text: skillMD,
				},
				"queries": &text.Config{
					ResourceConfigBase: resources.ResourceConfigBase{
						ConfigBase: resources.ConfigBase{Name: "queries", Type: "text", MimeType: "text/markdown"},
						URI:        "skill://analytics-guide/references/queries.md",
					},
					Text: queriesMD,
				},
			},
			SkipSourceValidation: true,
		}

		_, _, _, _, _, resourcesMap, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err != nil {
			t.Fatalf("InitializeConfigs() = %v, want nil", err)
		}

		doc := resourcesMap["guide"]
		if doc == nil {
			t.Fatal("the SKILL.md resource is missing from the map")
		}
		if got := doc.GetName(); got != "analytics-guide" {
			t.Errorf("GetName() = %q, want the frontmatter name", got)
		}
		if got := doc.GetDescription(); got != "Query the warehouse" {
			t.Errorf("GetDescription() = %q, want the frontmatter description", got)
		}
		// The config says text/plain, so text/markdown here proves the
		// SKILL.md override is applied.
		if got := doc.GetMimeType(); got != "text/markdown" {
			t.Errorf("GetMimeType() = %q, want text/markdown", got)
		}

		// Other files in the skill keep their config name.
		if got := resourcesMap["queries"].GetName(); got != "queries" {
			t.Errorf("supporting file GetName() = %q, want queries", got)
		}

		// Check the resources/list result too, since that is what a client
		// actually sees.
		g := group.NewGroup(group.GroupConfig{ResourceNames: []string{"guide", "queries"}})
		pMgr := primitives.NewPrimitiveManager(nil, nil, nil, nil, nil, resourcesMap, nil,
			map[string]group.Group{g.Name: g})
		listed, err := v20260728.GenerateListResourcesResult(pMgr, g)
		if err != nil {
			t.Fatalf("GenerateListResourcesResult() = %v, want nil", err)
		}
		skillSize, queriesSize := int64(len(skillMD)), int64(len(queriesMD))
		want := []v20260728.Resource{
			{
				BaseMetadata: v20260728.BaseMetadata{Name: "analytics-guide"},
				Uri:          "skill://analytics-guide/SKILL.md",
				Description:  "Query the warehouse",
				MimeType:     "text/markdown",
				Size:         &skillSize,
			},
			{
				BaseMetadata: v20260728.BaseMetadata{Name: "queries"},
				Uri:          "skill://analytics-guide/references/queries.md",
				MimeType:     "text/markdown",
				Size:         &queriesSize,
			},
		}
		if diff := cmp.Diff(want, listed.Resources); diff != "" {
			t.Errorf("resources/list mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestInitializeOfflineConfigs(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	cfg := server.ServerConfig{
		Version: "0.0.0",
		SourceConfigs: server.SourceConfigs{
			"my-source": testutils.MockSourceConfig{Name: "my-source"},
		},
		ToolConfigs: server.ToolConfigs{
			"my-tool": testutils.NewMockTool("my-tool", "mock tool for offline config", "non-existance-source", nil, false, false).ToConfig(),
		},
	}

	toolsMap, groupsMap, err := server.InitializeOfflineConfigs(ctx, cfg)
	if err != nil {
		t.Fatalf("InitializeOfflineConfigs returned error: %s", err)
	}
	if _, ok := toolsMap["my-tool"]; !ok {
		t.Errorf("expected tool %q in toolsMap, got %v", "my-tool", toolsMap)
	}
	// The implicit default ("") group should always be present.
	if _, ok := groupsMap[""]; !ok {
		t.Error("expected default group to be present")
	}
}

type mockClashAuthConfig struct{}

var _ auth.AuthServiceConfig = mockClashAuthConfig{}
var _ auth.MCPAuthService = mockClashAuthService{}

func (c mockClashAuthConfig) AuthServiceConfigType() string { return "mock-clash" }
func (c mockClashAuthConfig) IsMCPEnabled() bool            { return true }
func (c mockClashAuthConfig) Initialize() (auth.AuthService, error) {
	return mockClashAuthService{}, nil
}

type mockClashAuthService struct{}

func (s mockClashAuthService) AuthServiceType() string { return "mock-clash" }
func (s mockClashAuthService) GetName() string         { return "mock-clash" }
func (s mockClashAuthService) GetClaimsFromHeader(ctx context.Context, h http.Header) (map[string]any, error) {
	return nil, nil
}
func (s mockClashAuthService) ToConfig() auth.AuthServiceConfig { return mockClashAuthConfig{} }
func (s mockClashAuthService) IsMCPEnabled() bool               { return true }
func (s mockClashAuthService) GetScopesRequired() []string      { return nil }
func (s mockClashAuthService) GetAuthorizationServer() string   { return "mock-auth-server" }
func (s mockClashAuthService) ValidateMCPAuth(ctx context.Context, h http.Header) (map[string]any, auth.MCPAuthTokenType, error) {
	return nil, auth.MCPAuthTokenTypeAccessToken, nil
}

func TestMCPAuthEnableAPIClash(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	cfg := server.ServerConfig{
		Version:   "0.0.0",
		EnableAPI: true,
		AuthServiceConfigs: map[string]auth.AuthServiceConfig{
			"mock-clash": mockClashAuthConfig{},
		},
	}

	_, err = server.NewServer(ctx, cfg)
	if err == nil {
		t.Fatal("expected error when starting server with MCP Auth and EnableAPI both enabled, got nil")
	}
	if !strings.Contains(err.Error(), "MCP Auth cannot be enabled together with the legacy HTTP API") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestDefaultToolsetIsAlphabeticallySorted(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	cfg := server.ServerConfig{
		Version: "0.0.0",
		ToolConfigs: server.ToolConfigs{
			"zoo":    testutils.NewMockTool("zoo", "", "", nil, false, false).ToConfig(),
			"apple":  testutils.NewMockTool("apple", "", "", nil, false, false).ToConfig(),
			"banana": testutils.NewMockTool("banana", "", "", nil, false, false).ToConfig(),
		},
	}

	_, toolsetsMap, err := server.InitializeOfflineConfigs(ctx, cfg)
	if err != nil {
		t.Fatalf("InitializeOfflineConfigs returned error: %s", err)
	}

	defaultToolset, ok := toolsetsMap[""]
	if !ok {
		t.Fatal("expected default toolset to be present")
	}

	expectedOrder := []string{"apple", "banana", "zoo"}
	if diff := cmp.Diff(expectedOrder, defaultToolset.ToolNames); diff != "" {
		t.Errorf("default toolset ToolNames mismatch (-want +got):\n%s", diff)
	}
}

func TestNewServer_Extensions(t *testing.T) {
	orig := v20260728.SupportedExtensions
	t.Cleanup(func() {
		v20260728.SupportedExtensions = orig
	})
	v20260728.SupportedExtensions = map[string]any{"com.google.cloud/toolbox.v1": map[string]any{}, "io.modelcontextprotocol/tasks": map[string]any{}}

	ctx := context.Background()
	testLogger, err := log.NewStdLogger(os.Stdout, os.Stderr, "info")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	tests := []struct {
		name       string
		disableExt []string
		want       []string
	}{
		{
			name:       "default enables all supported extensions",
			disableExt: nil,
			want:       []string{"com.google.cloud/toolbox.v1", "io.modelcontextprotocol/tasks"},
		},
		{
			name:       "disable one extension",
			disableExt: []string{"io.modelcontextprotocol/tasks"},
			want:       []string{"com.google.cloud/toolbox.v1"},
		},
		{
			name:       "disable all supported extensions",
			disableExt: []string{"com.google.cloud/toolbox.v1", "io.modelcontextprotocol/tasks"},
			want:       nil,
		},
		{
			name:       "empty strings or unknown extensions in disableExt ignored",
			disableExt: []string{"", "com.example/unknown"},
			want:       []string{"com.google.cloud/toolbox.v1", "io.modelcontextprotocol/tasks"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := server.ServerConfig{
				DisableExt: tt.disableExt,
			}
			_, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var got []string
			for k := range v20260728.ServerExtensions {
				got = append(got, k)
			}
			slices.Sort(got)
			slices.Sort(tt.want)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("v20260728.ServerExtensions keys = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldSuppressTool(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}

	readOnlySource := &testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Name: "readonly-db", ReadOnly: true}}
	readWriteSource := &testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Name: "readwrite-db", ReadOnly: false}}

	initTool := func(cfg testutils.MockToolConfig) tools.Tool {
		t, err := cfg.Initialize(ctx)
		if err != nil {
			panic(err)
		}
		return t
	}

	testCases := []struct {
		desc   string
		source sources.Source
		tool   tools.Tool
		want   bool
	}{
		{
			desc:   "nil source -> not suppressed",
			source: nil,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "some-tool"}, Source: "readonly-db"}),
			want:   false,
		},
		{
			desc:   "nil tool -> not suppressed",
			source: readOnlySource,
			tool:   nil,
			want:   false,
		},
		{
			desc:   "write tool on read-write source (readOnlyHint: false) -> not suppressed",
			source: readWriteSource,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "write-tool", Annotations: tools.NewWriteAnnotations()}, Source: "readwrite-db"}),
			want:   false,
		},
		{
			desc:   "write tool on read-only source (readOnlyHint: false) -> suppressed",
			source: readOnlySource,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "write-tool", Annotations: tools.NewWriteAnnotations()}, Source: "readonly-db"}),
			want:   true,
		},
		{
			desc:   "read-only tool on read-only source (readOnlyHint: true) -> not suppressed",
			source: readOnlySource,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "readonly-tool", Annotations: tools.NewReadOnlyAnnotations()}, Source: "readonly-db"}),
			want:   false,
		},
		{
			desc:   "unannotated tool on read-only source -> not suppressed",
			source: readOnlySource,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "unannotated-tool", Annotations: nil}, Source: "readonly-db"}),
			want:   false,
		},
		{
			desc:   "tool with non-nil annotations but nil readOnlyHint on read-only source -> not suppressed",
			source: readOnlySource,
			tool:   initTool(testutils.MockToolConfig{ConfigBase: tools.ConfigBase{Name: "nil-hint-tool", Annotations: &tools.ToolAnnotations{ReadOnlyHint: nil}}, Source: "readonly-db"}),
			want:   false,
		},
		{
			desc:   "mysql-execute-sql on read-only source -> not suppressed (dynamically reports readOnlyHint: true)",
			source: readOnlySource,
			tool: func() tools.Tool {
				t, err := mysqlexecutesql.Config{
					ConfigBase: tools.ConfigBase{Name: "mysql-execute-sql", Description: "execute sql query"},
					Type:       "mysql-execute-sql",
					Source:     "readonly-db",
				}.Initialize(ctx)
				if err != nil {
					panic(err)
				}
				return t
			}(),
			want: false,
		},
		{
			desc:   "postgres-execute-sql on read-only source -> not suppressed (dynamically reports readOnlyHint: true)",
			source: readOnlySource,
			tool: func() tools.Tool {
				t, err := postgresexecutesql.Config{
					ConfigBase: tools.ConfigBase{Name: "postgres-execute-sql", Description: "execute sql query"},
					Type:       "postgres-execute-sql",
					Source:     "readonly-db",
				}.Initialize(ctx)
				if err != nil {
					panic(err)
				}
				return t
			}(),
			want: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			got := tools.ShouldSuppress(ctx, tc.tool, tc.source)
			if got != tc.want {
				t.Errorf("ShouldSuppress(ctx) = %v, want %v", got, tc.want)
			}
			gotNilLogger := tools.ShouldSuppress(context.Background(), tc.tool, tc.source)
			if gotNilLogger != tc.want {
				t.Errorf("ShouldSuppress(nil logger) = %v, want %v", gotNilLogger, tc.want)
			}
		})
	}
}

func TestInitializeGroups(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("error setting up logger: %s", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	t.Run("suppressed tool is pruned from group", func(t *testing.T) {
		cfg := server.ServerConfig{
			SourceConfigs: server.SourceConfigs{
				"readonly-db": &testutils.MockSourceConfig{Name: "readonly-db", ReadOnly: true},
			},
			ToolConfigs: server.ToolConfigs{
				"allowed_read_tool": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "allowed_read_tool", Annotations: tools.NewReadOnlyAnnotations()},
					Source:     "readonly-db",
				},
				"suppressed_write_tool": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "suppressed_write_tool", Annotations: tools.NewWriteAnnotations()},
					Source:     "readonly-db",
				},
			},
			GroupConfigs: server.GroupConfigs{
				"my-custom-group": group.GroupConfig{
					Name:      "my-custom-group",
					ToolNames: []string{"allowed_read_tool", "suppressed_write_tool"},
				},
			},
		}

		s, err := server.NewServer(ctx, cfg)
		if err != nil {
			t.Fatalf("failed to create server: %v", err)
		}

		grp, ok := s.PrimitiveMgr.GetGroup("my-custom-group")
		if !ok {
			t.Fatalf("expected group 'my-custom-group' to be registered, but not found")
		}

		// Verify allowed tool is present in group
		if !grp.ContainsTool("allowed_read_tool") {
			t.Errorf("expected group to contain 'allowed_read_tool'")
		}

		// Verify suppressed tool was pruned from group
		if grp.ContainsTool("suppressed_write_tool") {
			t.Errorf("expected group to NOT contain suppressed tool 'suppressed_write_tool'")
		}

		// Verify group ToolNames slice only contains allowed_read_tool
		wantTools := []string{"allowed_read_tool"}
		if diff := cmp.Diff(wantTools, grp.ToolNames); diff != "" {
			t.Errorf("group ToolNames mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("group with all tools suppressed remains registered with empty tools", func(t *testing.T) {
		cfg := server.ServerConfig{
			SourceConfigs: server.SourceConfigs{
				"readonly-db": &testutils.MockSourceConfig{Name: "readonly-db", ReadOnly: true},
			},
			ToolConfigs: server.ToolConfigs{
				"write_tool_1": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "write_tool_1", Annotations: tools.NewWriteAnnotations()},
					Source:     "readonly-db",
				},
				"write_tool_2": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "write_tool_2", Annotations: tools.NewWriteAnnotations()},
					Source:     "readonly-db",
				},
			},
			GroupConfigs: server.GroupConfigs{
				"admin-group": group.GroupConfig{
					Name:      "admin-group",
					ToolNames: []string{"write_tool_1", "write_tool_2"},
				},
			},
		}

		s, err := server.NewServer(ctx, cfg)
		if err != nil {
			t.Fatalf("failed to create server: %v", err)
		}

		grp, ok := s.PrimitiveMgr.GetGroup("admin-group")
		if !ok {
			t.Fatalf("expected group 'admin-group' to be registered even when empty, but not found")
		}

		if len(grp.ToolNames) != 0 {
			t.Errorf("expected group ToolNames to be empty, got: %v", grp.ToolNames)
		}
	})

	t.Run("group with no tools suppressed initializes normally", func(t *testing.T) {
		cfg := server.ServerConfig{
			SourceConfigs: server.SourceConfigs{
				"readwrite-db": &testutils.MockSourceConfig{Name: "readwrite-db", ReadOnly: false},
			},
			ToolConfigs: server.ToolConfigs{
				"tool_1": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "tool_1", Annotations: tools.NewWriteAnnotations()},
					Source:     "readwrite-db",
				},
				"tool_2": &testutils.MockToolConfig{
					ConfigBase: tools.ConfigBase{Name: "tool_2", Annotations: tools.NewReadOnlyAnnotations()},
					Source:     "readwrite-db",
				},
			},
			GroupConfigs: server.GroupConfigs{
				"all-tools-group": group.GroupConfig{
					Name:      "all-tools-group",
					ToolNames: []string{"tool_1", "tool_2"},
				},
			},
		}

		s, err := server.NewServer(ctx, cfg)
		if err != nil {
			t.Fatalf("failed to create server: %v", err)
		}

		grp, ok := s.PrimitiveMgr.GetGroup("all-tools-group")
		if !ok {
			t.Fatalf("expected group 'all-tools-group' to be registered, but not found")
		}

		wantTools := []string{"tool_1", "tool_2"}
		if diff := cmp.Diff(wantTools, grp.ToolNames); diff != "" {
			t.Errorf("group ToolNames mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestOpenAIAppsChallenge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	testLogger, err := log.NewLogger("standard", "DEBUG", os.Stdout, os.Stderr)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithLogger(ctx, testLogger)

	instrumentation, err := telemetry.CreateTelemetryInstrumentation("0.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithInstrumentation(ctx, instrumentation)

	tests := []struct {
		name                string
		setupTokenFile      func(t *testing.T) string
		method              string
		expectedStatus      int
		expectedBody        string
		expectedContentType string
	}{
		{
			name: "serves token with OpenAIAppsChallengeFile",
			setupTokenFile: func(t *testing.T) string {
				tmpFile, err := os.CreateTemp(t.TempDir(), "openai-token-*.txt")
				if err != nil {
					t.Fatalf("failed to create temp file: %v", err)
				}
				defer tmpFile.Close()
				if _, err := tmpFile.WriteString("challenge-token-abc123xyz\n"); err != nil {
					t.Fatalf("failed to write token: %v", err)
				}
				return tmpFile.Name()
			},
			method:              http.MethodGet,
			expectedStatus:      http.StatusOK,
			expectedBody:        "challenge-token-abc123xyz", // Verifies trailing newline is trimmed
			expectedContentType: "text/plain; charset=utf-8",
		},
		{
			name:           "returns 404 when flag is not set",
			setupTokenFile: nil, // OpenAIAppsChallengeFile left empty
			method:         http.MethodGet,
			expectedStatus: http.StatusNotFound,
		},
		{
			name: "returns 405 Method Not Allowed for non-GET requests",
			setupTokenFile: func(t *testing.T) string {
				tmpFile, err := os.CreateTemp(t.TempDir(), "openai-token-*.txt")
				if err != nil {
					t.Fatalf("failed to create temp file: %v", err)
				}
				defer tmpFile.Close()
				if _, err := tmpFile.WriteString("challenge-token-test"); err != nil {
					t.Fatalf("failed to write token: %v", err)
				}
				return tmpFile.Name()
			},
			method:         http.MethodPost,
			expectedStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tokenPath := ""
			if tc.setupTokenFile != nil {
				tokenPath = tc.setupTokenFile(t)
			}

			cfg := server.ServerConfig{
				Version:                 "0.0.0",
				Address:                 "127.0.0.1",
				Port:                    0,
				OpenAIAppsChallengeFile: tokenPath,
				AllowedHosts:            []string{"*"},
			}

			s, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("unable to initialize server: %v", err)
			}

			if err := s.Listen(ctx, "", ""); err != nil {
				t.Fatalf("unable to start listener: %v", err)
			}

			go func() {
				_ = s.Serve(ctx)
			}()
			defer func() {
				_ = s.Shutdown(ctx)
			}()

			reqURL := fmt.Sprintf("http://%s/.well-known/openai-apps-challenge", s.Addr())
			var bodyReader io.Reader
			if tc.method == http.MethodPost {
				bodyReader = strings.NewReader("bad")
			}

			req, err := http.NewRequestWithContext(ctx, tc.method, reqURL, bodyReader)
			if err != nil {
				t.Fatalf("failed to construct request: %v", err)
			}
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "text/plain")
			}

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("error when sending request: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.expectedStatus {
				t.Errorf("expected status %d, got %d", tc.expectedStatus, resp.StatusCode)
			}

			if tc.expectedContentType != "" {
				if ct := resp.Header.Get("Content-Type"); ct != tc.expectedContentType {
					t.Errorf("expected Content-Type %q, got %q", tc.expectedContentType, ct)
				}
			}

			if tc.expectedBody != "" {
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatalf("error reading body: %v", err)
				}
				if string(body) != tc.expectedBody {
					t.Errorf("expected body %q, got %q", tc.expectedBody, string(body))
				}
			}
		})
	}

	t.Run("returns error when token file does not exist", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version:                 "0.0.0",
			Address:                 "127.0.0.1",
			Port:                    0,
			OpenAIAppsChallengeFile: "nonexistent-token-file.txt",
			AllowedHosts:            []string{"*"},
		}

		_, err := server.NewServer(ctx, cfg)
		if err == nil {
			t.Fatal("expected error when token file does not exist, got nil")
		}

		expectedSubstr := "failed to read openai token file at startup"
		if !strings.Contains(err.Error(), expectedSubstr) {
			t.Errorf("expected error containing %q, got %q", expectedSubstr, err.Error())
		}
	})
}

type mockClientOAuthSourceConfig struct {
	name           string
	useClientOAuth bool
}

func (c mockClientOAuthSourceConfig) SourceConfigType() string { return "mock-source" }
func (c mockClientOAuthSourceConfig) Initialize(context.Context, trace.Tracer) (sources.Source, error) {
	return mockClientOAuthSource{
		MockSource:     testutils.MockSource{MockSourceConfig: testutils.MockSourceConfig{Name: c.name, Type: "mock-source"}},
		useClientOAuth: c.useClientOAuth,
	}, nil
}

type mockClientOAuthSource struct {
	testutils.MockSource
	useClientOAuth bool
}

func (s mockClientOAuthSource) UseClientAuthorization() bool {
	return s.useClientOAuth
}

type mockClientAuthInvokeToolConfig struct {
	tools.ConfigBase
	source          string
	authTokenHeader string
	forceClientAuth bool
	invoked         *bool
	gotToken        *string
}

func (c mockClientAuthInvokeToolConfig) ToolConfigType() string { return "mock-client-auth-tool" }
func (c mockClientAuthInvokeToolConfig) GetSourceName() string  { return c.source }
func (c mockClientAuthInvokeToolConfig) Initialize(context.Context) (tools.Tool, error) {
	return mockClientAuthInvokeTool{
		BaseTool: tools.NewBaseTool(
			c, nil,
			tools.Manifest{Description: c.Description, AuthRequired: c.AuthRequired},
			nil,
		),
		authTokenHeader: c.authTokenHeader,
		forceClientAuth: c.forceClientAuth,
		invoked:         c.invoked,
		gotToken:        c.gotToken,
	}, nil
}

type mockClientAuthInvokeTool struct {
	tools.BaseTool[mockClientAuthInvokeToolConfig]
	authTokenHeader string
	forceClientAuth bool
	invoked         *bool
	gotToken        *string
}

func (t mockClientAuthInvokeTool) ToConfig() tools.ToolConfig { return t.Cfg }
func (t mockClientAuthInvokeTool) ValidateSource(s sources.Source) error {
	if s == nil {
		return fmt.Errorf("missing source")
	}
	return nil
}
func (t mockClientAuthInvokeTool) RequiresClientAuthorization(s sources.Source) (bool, error) {
	if t.forceClientAuth {
		return true, nil
	}
	if cs, ok := s.(interface{ UseClientAuthorization() bool }); ok {
		return cs.UseClientAuthorization(), nil
	}
	return false, nil
}
func (t mockClientAuthInvokeTool) GetAuthTokenHeaderName(_ sources.Source) (string, error) {
	if t.authTokenHeader != "" {
		return t.authTokenHeader, nil
	}
	return "Authorization", nil
}
func (t mockClientAuthInvokeTool) Invoke(_ context.Context, _ sources.Source, _ parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	if t.invoked != nil {
		*t.invoked = true
	}
	if t.gotToken != nil {
		*t.gotToken = string(accessToken)
	}
	return "ok", nil
}

type mockTypedMCPAuthConfig struct {
	name      string
	tokenType auth.MCPAuthTokenType
}

func (c mockTypedMCPAuthConfig) AuthServiceConfigType() string { return "mock-typed-mcp" }
func (c mockTypedMCPAuthConfig) IsMCPEnabled() bool            { return true }
func (c mockTypedMCPAuthConfig) Initialize() (auth.AuthService, error) {
	return mockTypedMCPAuthService(c), nil
}

type mockTypedMCPAuthService struct {
	name      string
	tokenType auth.MCPAuthTokenType
}

var _ auth.MCPAuthService = mockTypedMCPAuthService{}

func (s mockTypedMCPAuthService) AuthServiceType() string { return "mock-typed-mcp" }
func (s mockTypedMCPAuthService) GetName() string         { return s.name }
func (s mockTypedMCPAuthService) GetClaimsFromHeader(context.Context, http.Header) (map[string]any, error) {
	return nil, nil
}
func (s mockTypedMCPAuthService) ToConfig() auth.AuthServiceConfig {
	return mockTypedMCPAuthConfig(s)
}
func (s mockTypedMCPAuthService) IsMCPEnabled() bool          { return true }
func (s mockTypedMCPAuthService) GetScopesRequired() []string { return nil }
func (s mockTypedMCPAuthService) GetAuthorizationServer() string {
	return "https://accounts.google.com"
}
func (s mockTypedMCPAuthService) ValidateMCPAuth(_ context.Context, h http.Header) (map[string]any, auth.MCPAuthTokenType, error) {
	if h.Get("Authorization") == "" {
		return nil, auth.MCPAuthTokenTypeUnknown, &auth.MCPAuthError{Code: http.StatusUnauthorized, Message: "missing access token"}
	}
	return map[string]any{"sub": "test-user"}, s.tokenType, nil
}

func TestInitializeConfigs_AuthRequiredAndUseClientOAuth(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)

	t.Run("rejects tool with authRequired bound to cloudgda source with useClientOAuth", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"gda-oauth": cloudgda.Config{
					Name:           "gda-oauth",
					Type:           cloudgda.SourceType,
					ProjectID:      "test-project",
					UseClientOAuth: true,
				},
			},
			ToolConfigs: server.ToolConfigs{
				"gda-query": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "gda-query",
						Description:  "Query data",
						AuthRequired: []string{"my-google-auth"},
					},
					Type:     cloudgdatool.Config{}.ToolConfigType(),
					Source:   "gda-oauth",
					Location: "us-central1",
				},
			},
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err == nil {
			t.Fatal("expected error when combining authRequired with useClientOAuth source, got nil")
		}
		if !strings.Contains(err.Error(), "`authRequired` and `useClientOAuth` are mutually exclusive") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("rejects tool with authRequired bound to mock source with UseClientAuthorization true", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"oauth-src": mockClientOAuthSourceConfig{name: "oauth-src", useClientOAuth: true},
			},
			ToolConfigs: server.ToolConfigs{
				"oauth-tool": testutils.NewMockTool("oauth-tool", "desc", "oauth-src", nil, true, false).ToConfig(),
			},
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err == nil {
			t.Fatal("expected error when combining authRequired with useClientOAuth source, got nil")
		}
		if !strings.Contains(err.Error(), "`authRequired` and `useClientOAuth` are mutually exclusive") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("rejects tool with authRequired when RequiresClientAuthorization returns true", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"plain-src": testutils.MockSourceConfig{Name: "plain-src", Type: "mock-source"},
			},
			ToolConfigs: server.ToolConfigs{
				"client-auth-tool": mockClientAuthInvokeToolConfig{
					ConfigBase: tools.ConfigBase{
						Name:         "client-auth-tool",
						Description:  "desc",
						AuthRequired: []string{"my-auth"},
					},
					source:          "plain-src",
					forceClientAuth: true,
				},
			},
		}

		_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
		if err == nil {
			t.Fatal("expected error when tool requires client auth and sets authRequired, got nil")
		}
		if !strings.Contains(err.Error(), "`authRequired` and `useClientOAuth` are mutually exclusive") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("allows tool without authRequired bound to useClientOAuth source", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"gda-oauth": cloudgda.Config{
					Name:           "gda-oauth",
					Type:           cloudgda.SourceType,
					ProjectID:      "test-project",
					UseClientOAuth: true,
				},
			},
			ToolConfigs: server.ToolConfigs{
				"gda-query": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "gda-query",
						Description:  "Query data",
						AuthRequired: []string{},
					},
					Type:     cloudgdatool.Config{}.ToolConfigType(),
					Source:   "gda-oauth",
					Location: "us-central1",
				},
			},
		}

		if _, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg); err != nil {
			t.Fatalf("expected InitializeConfigs to succeed, got: %v", err)
		}
	})

	t.Run("allows tool with authRequired bound to source with useClientOAuth false", func(t *testing.T) {
		cfg := server.ServerConfig{
			Version: "0.0.0",
			SourceConfigs: server.SourceConfigs{
				"non-oauth-src": mockClientOAuthSourceConfig{name: "non-oauth-src", useClientOAuth: false},
			},
			ToolConfigs: server.ToolConfigs{
				"auth-tool": testutils.NewMockTool("auth-tool", "desc", "non-oauth-src", nil, true, false).ToConfig(),
			},
		}

		if _, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg); err != nil {
			t.Fatalf("expected InitializeConfigs to succeed, got: %v", err)
		}
	})
}

func TestInitializeConfigs_MultipleMCPEnabledAuthServices(t *testing.T) {
	ctx := testutils.ContextWithLoggerAndInstrumentation(t)

	cfg := server.ServerConfig{
		Version: "0.0.0",
		AuthServiceConfigs: server.AuthServiceConfigs{
			"auth-b": mockTypedMCPAuthConfig{name: "auth-b", tokenType: auth.MCPAuthTokenTypeAccessToken},
			"auth-a": mockTypedMCPAuthConfig{name: "auth-a", tokenType: auth.MCPAuthTokenTypeIDToken},
		},
	}

	_, _, _, _, _, _, _, _, err := server.InitializeConfigs(ctx, cfg)
	if err == nil {
		t.Fatal("expected error for multiple mcpEnabled auth services, got nil")
	}
	want := "multiple authServices with mcpEnabled=true detected: auth-a, auth-b. Only one MCP authorization server is currently supported"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

// newMCPToolsCallRequest builds an MCP tools/call request for toolName with the
// transport headers, and for 2026-07-28 the _meta fields, that select protoVer.
func newMCPToolsCallRequest(ctx context.Context, addr, protoVer, toolName string) (*http.Request, error) {
	payload := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, toolName)
	if protoVer == "2026-07-28" {
		payload = fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"TestClient","version":"1.0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`, toolName)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://%s/mcp", addr), strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	switch protoVer {
	case "2024-11-05":
		// Requests without a session ID or protocol version header use
		// 2024-11-05.
	case "2025-03-26":
		req.Header.Set("Mcp-Session-Id", "test-session")
	default:
		req.Header.Set("MCP-Protocol-Version", protoVer)
	}
	if protoVer == "2026-07-28" {
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", toolName)
	}
	return req, nil
}

func TestMCPAuthMiddleware_ClientOAuthTokenTypeSeparation(t *testing.T) {
	baseCtx := testutils.ContextWithLoggerAndInstrumentation(t)

	protocolVersions := []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"}

	tests := []struct {
		name            string
		tokenType       auth.MCPAuthTokenType
		authTokenHeader string
		extraHeaders    map[string]string
		wantStatus      int
		wantInvoked     bool
		wantToken       string
	}{
		{
			name:        "blocks OIDC ID token from forwarding on Authorization header",
			tokenType:   auth.MCPAuthTokenTypeIDToken,
			wantStatus:  http.StatusUnauthorized,
			wantInvoked: false,
		},
		{
			name:        "allows OAuth access token on Authorization header",
			tokenType:   auth.MCPAuthTokenTypeAccessToken,
			wantStatus:  http.StatusOK,
			wantInvoked: true,
			wantToken:   "Bearer test-access-token",
		},
		{
			name:            "allows OIDC ID token when client OAuth uses separate header",
			tokenType:       auth.MCPAuthTokenTypeIDToken,
			authTokenHeader: "X-Custom-Auth",
			extraHeaders:    map[string]string{"X-Custom-Auth": "Bearer custom-header-token"},
			wantStatus:      http.StatusOK,
			wantInvoked:     true,
			wantToken:       "Bearer custom-header-token",
		},
	}

	for _, tc := range tests {
		for _, protoVer := range protocolVersions {
			t.Run(tc.name+"/"+protoVer, func(t *testing.T) {
				// Cancel the server context when the subtest ends so that
				// background routines started by NewServer do not leak.
				ctx, cancel := context.WithCancel(baseCtx)
				defer cancel()

				var invoked bool
				var gotToken string

				cfg := server.ServerConfig{
					Version:      "0.0.0",
					Address:      "127.0.0.1",
					Port:         0,
					ToolboxUrl:   "http://127.0.0.1",
					AllowedHosts: []string{"*"},
					AuthServiceConfigs: server.AuthServiceConfigs{
						"google-mcp": mockTypedMCPAuthConfig{name: "google-mcp", tokenType: tc.tokenType},
					},
					SourceConfigs: server.SourceConfigs{
						"oauth-src": mockClientOAuthSourceConfig{name: "oauth-src", useClientOAuth: true},
					},
					ToolConfigs: server.ToolConfigs{
						"oauth-tool": mockClientAuthInvokeToolConfig{
							ConfigBase: tools.ConfigBase{
								Name:        "oauth-tool",
								Description: "Client OAuth test tool",
							},
							source:          "oauth-src",
							authTokenHeader: tc.authTokenHeader,
							invoked:         &invoked,
							gotToken:        &gotToken,
						},
					},
				}

				s, err := server.NewServer(ctx, cfg)
				if err != nil {
					t.Fatalf("unable to initialize server: %v", err)
				}
				if err := s.Listen(ctx, "", ""); err != nil {
					t.Fatalf("unable to start listener: %v", err)
				}
				go func() { _ = s.Serve(ctx) }()
				defer func() { _ = s.Shutdown(ctx) }()

				req, err := newMCPToolsCallRequest(ctx, s.Addr(), protoVer, "oauth-tool")
				if err != nil {
					t.Fatalf("failed to create request: %v", err)
				}
				if tc.tokenType == auth.MCPAuthTokenTypeIDToken {
					req.Header.Set("Authorization", "Bearer test-id-token")
				} else {
					req.Header.Set("Authorization", "Bearer test-access-token")
				}
				for k, v := range tc.extraHeaders {
					req.Header.Set(k, v)
				}

				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("request failed: %v", err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatalf("failed to read response body: %v", err)
				}

				if resp.StatusCode != tc.wantStatus {
					t.Fatalf("status = %d, want %d; body = %s", resp.StatusCode, tc.wantStatus, string(body))
				}
				if invoked != tc.wantInvoked {
					t.Errorf("tool invoked = %v, want %v", invoked, tc.wantInvoked)
				}
				if tc.wantInvoked && gotToken != tc.wantToken {
					t.Errorf("forwarded token = %q, want %q", gotToken, tc.wantToken)
				}
				if !tc.wantInvoked && !strings.Contains(string(body), "cannot forward MCP OIDC ID token") {
					t.Errorf("expected OIDC ID token error in body, got: %s", string(body))
				}
			})
		}
	}

	t.Run("fails closed when multiple mcpEnabled auth services exist at runtime", func(t *testing.T) {
		ctx, cancel := context.WithCancel(baseCtx)
		defer cancel()

		cfg := server.ServerConfig{
			Version:      "0.0.0",
			Address:      "127.0.0.1",
			Port:         0,
			ToolboxUrl:   "http://127.0.0.1",
			AllowedHosts: []string{"*"},
			AuthServiceConfigs: server.AuthServiceConfigs{
				"auth-a": mockTypedMCPAuthConfig{name: "auth-a", tokenType: auth.MCPAuthTokenTypeAccessToken},
			},
		}

		s, err := server.NewServer(ctx, cfg)
		if err != nil {
			t.Fatalf("unable to initialize server: %v", err)
		}
		// Simulate a second MCP-enabled auth service injected into PrimitiveMgr.
		s.PrimitiveMgr.SetPrimitives(
			nil,
			map[string]auth.AuthService{
				"auth-a": mockTypedMCPAuthService{name: "auth-a", tokenType: auth.MCPAuthTokenTypeAccessToken},
				"auth-b": mockTypedMCPAuthService{name: "auth-b", tokenType: auth.MCPAuthTokenTypeIDToken},
			},
			nil, nil, nil, nil, nil, nil,
		)

		if err := s.Listen(ctx, "", ""); err != nil {
			t.Fatalf("unable to start listener: %v", err)
		}
		go func() { _ = s.Serve(ctx) }()
		defer func() { _ = s.Shutdown(ctx) }()

		mcpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://%s/mcp", s.Addr()), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		if err != nil {
			t.Fatalf("failed to create MCP request: %v", err)
		}
		mcpReq.Header.Set("Content-Type", "application/json")
		mcpReq.Header.Set("Authorization", "Bearer test-access-token")

		prmReq, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s/.well-known/oauth-protected-resource", s.Addr()), nil)
		if err != nil {
			t.Fatalf("failed to create PRM request: %v", err)
		}

		for name, req := range map[string]*http.Request{"MCP endpoint": mcpReq, "PRM endpoint": prmReq} {
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("%s request failed: %v", name, err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatalf("%s: failed to read response body: %v", name, err)
			}
			if resp.StatusCode != http.StatusInternalServerError {
				t.Errorf("%s status = %d, want %d; body = %s", name, resp.StatusCode, http.StatusInternalServerError, string(body))
			}
		}
	})

	t.Run("fails closed when the MCP auth service does not report a token type", func(t *testing.T) {
		ctx, cancel := context.WithCancel(baseCtx)
		defer cancel()

		var invoked bool
		cfg := server.ServerConfig{
			Version:      "0.0.0",
			Address:      "127.0.0.1",
			Port:         0,
			ToolboxUrl:   "http://127.0.0.1",
			AllowedHosts: []string{"*"},
			AuthServiceConfigs: server.AuthServiceConfigs{
				"untyped-mcp": mockTypedMCPAuthConfig{name: "untyped-mcp", tokenType: auth.MCPAuthTokenTypeUnknown},
			},
			SourceConfigs: server.SourceConfigs{
				"oauth-src": mockClientOAuthSourceConfig{name: "oauth-src", useClientOAuth: true},
			},
			ToolConfigs: server.ToolConfigs{
				"oauth-tool": mockClientAuthInvokeToolConfig{
					ConfigBase: tools.ConfigBase{
						Name:        "oauth-tool",
						Description: "Client OAuth test tool",
					},
					source:  "oauth-src",
					invoked: &invoked,
				},
			},
		}

		s, err := server.NewServer(ctx, cfg)
		if err != nil {
			t.Fatalf("unable to initialize server: %v", err)
		}
		if err := s.Listen(ctx, "", ""); err != nil {
			t.Fatalf("unable to start listener: %v", err)
		}
		go func() { _ = s.Serve(ctx) }()
		defer func() { _ = s.Shutdown(ctx) }()

		req, err := newMCPToolsCallRequest(ctx, s.Addr(), "2025-06-18", "oauth-tool")
		if err != nil {
			t.Fatalf("failed to create request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer test-token")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("failed to read response body: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d; body = %s", resp.StatusCode, http.StatusInternalServerError, string(body))
		}
		if invoked {
			t.Error("tool was invoked even though the token type is unknown")
		}
	})
}

// newGenericOIDCServer starts an OIDC provider that advertises issuer and
// serves the public key of key under keyID.
func newGenericOIDCServer(t *testing.T, issuer string, key *rsa.PrivateKey, keyID string) *httptest.Server {
	t.Helper()
	jwks, err := json.Marshal(map[string]any{
		"keys": []map[string]string{{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": keyID,
			"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}},
	})
	if err != nil {
		t.Fatalf("failed to marshal JWKS: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":   issuer,
				"jwks_uri": "http://" + r.Host + "/jwks",
			})
		case "/jwks":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jwks)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestMCPAuthMiddleware_GenericAuthClientOAuthTokenTypes verifies that the
// generic MCP auth service classifies JWTs, so OIDC ID tokens are not forwarded
// to client-OAuth sources in the Authorization header.
func TestMCPAuthMiddleware_GenericAuthClientOAuthTokenTypes(t *testing.T) {
	baseCtx := testutils.ContextWithLoggerAndInstrumentation(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate RSA key: %v", err)
	}
	const keyID = "test-key"

	tests := []struct {
		name        string
		issuer      string
		typ         string
		extraClaims jwt.MapClaims
		wantStatus  int
		wantInvoked bool
	}{
		{
			name:       "rejects Google OIDC ID token",
			issuer:     "https://accounts.google.com",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "rejects OIDC ID token with nonce claim",
			issuer:      "https://idp.example.com",
			extraClaims: jwt.MapClaims{"nonce": "n-0S6_WzA2Mj"},
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name:        "forwards RFC 9068 access token",
			issuer:      "https://idp.example.com",
			typ:         "at+jwt",
			wantStatus:  http.StatusOK,
			wantInvoked: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(baseCtx)
			defer cancel()

			oidc := newGenericOIDCServer(t, tc.issuer, key, keyID)

			var invoked bool
			var gotToken string
			cfg := server.ServerConfig{
				Version:      "0.0.0",
				Address:      "127.0.0.1",
				Port:         0,
				ToolboxUrl:   "http://127.0.0.1",
				AllowedHosts: []string{"*"},
				AuthServiceConfigs: server.AuthServiceConfigs{
					"generic-mcp": generic.Config{
						Name:                "generic-mcp",
						Type:                generic.AuthServiceType,
						Audience:            "toolbox-audience",
						AuthorizationServer: oidc.URL,
						McpEnabled:          true,
					},
				},
				SourceConfigs: server.SourceConfigs{
					"oauth-src": mockClientOAuthSourceConfig{name: "oauth-src", useClientOAuth: true},
				},
				ToolConfigs: server.ToolConfigs{
					"oauth-tool": mockClientAuthInvokeToolConfig{
						ConfigBase: tools.ConfigBase{
							Name:        "oauth-tool",
							Description: "Client OAuth test tool",
						},
						source:   "oauth-src",
						invoked:  &invoked,
						gotToken: &gotToken,
					},
				},
			}

			s, err := server.NewServer(ctx, cfg)
			if err != nil {
				t.Fatalf("unable to initialize server: %v", err)
			}
			if err := s.Listen(ctx, "", ""); err != nil {
				t.Fatalf("unable to start listener: %v", err)
			}
			go func() { _ = s.Serve(ctx) }()
			defer func() { _ = s.Shutdown(ctx) }()

			claims := jwt.MapClaims{
				"iss": tc.issuer,
				"aud": "toolbox-audience",
				"sub": "user-1",
				"exp": time.Now().Add(time.Hour).Unix(),
			}
			for k, v := range tc.extraClaims {
				claims[k] = v
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = keyID
			if tc.typ != "" {
				token.Header["typ"] = tc.typ
			}
			signed, err := token.SignedString(key)
			if err != nil {
				t.Fatalf("failed to sign token: %v", err)
			}

			req, err := newMCPToolsCallRequest(ctx, s.Addr(), "2025-06-18", "oauth-tool")
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			req.Header.Set("Authorization", "Bearer "+signed)

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("failed to read response body: %v", err)
			}

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", resp.StatusCode, tc.wantStatus, string(body))
			}
			if invoked != tc.wantInvoked {
				t.Errorf("tool invoked = %v, want %v", invoked, tc.wantInvoked)
			}
			if tc.wantInvoked && gotToken != "Bearer "+signed {
				t.Errorf("forwarded token = %q, want the MCP access token", gotToken)
			}
			if !tc.wantInvoked && !strings.Contains(string(body), "cannot forward MCP OIDC ID token") {
				t.Errorf("expected OIDC ID token error in body, got: %s", string(body))
			}
		})
	}
}
