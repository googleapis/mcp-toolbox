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

package cloudsqlconnect

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util"
)

func TestParseConnectionName(t *testing.T) {
	tcs := []struct {
		desc        string
		input       string
		wantProject string
		wantRegion  string
		wantInst    string
		wantErr     bool
	}{
		{desc: "valid us", input: "my-project:us-central1:my-instance",
			wantProject: "my-project", wantRegion: "us-central1", wantInst: "my-instance"},
		{desc: "valid eu", input: "project-123:europe-west1:db-prod",
			wantProject: "project-123", wantRegion: "europe-west1", wantInst: "db-prod"},
		{desc: "no separators", input: "invalid-format", wantErr: true},
		{desc: "two parts", input: "only:two", wantErr: true},
		{desc: "all empty parts", input: "::", wantErr: true},
		{desc: "empty project", input: ":region:instance", wantErr: true},
		{desc: "empty region", input: "project::instance", wantErr: true},
		{desc: "empty instance", input: "project:region:", wantErr: true},
		{desc: "four parts", input: "a:b:c:d", wantErr: true},
		{desc: "empty string", input: "", wantErr: true},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			project, region, instance, err := ParseConnectionName(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got none", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if project != tc.wantProject || region != tc.wantRegion || instance != tc.wantInst {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)",
					project, region, instance, tc.wantProject, tc.wantRegion, tc.wantInst)
			}
		})
	}
}

func TestExtractNetworkNameRoundTrip(t *testing.T) {
	tcs := []struct{ in, want string }{
		{"projects/my-project/global/networks/default", "default"},
		{"projects/my-project/regions/us-central1/subnetworks/sn1", "sn1"},
		{"default", "default"},
		{"", ""},
	}
	for _, tc := range tcs {
		if got := ExtractNetworkName(tc.in); got != tc.want {
			t.Errorf("ExtractNetworkName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsSameVPC(t *testing.T) {
	tcs := []struct {
		desc        string
		sqlVPC      string
		vmVPC       string
		wantSameVPC bool
	}{
		{desc: "same name", sqlVPC: "default", vmVPC: "default", wantSameVPC: true},
		{desc: "fully qualified equals short", sqlVPC: "projects/p/global/networks/default", vmVPC: "default", wantSameVPC: true},
		{desc: "different names", sqlVPC: "vpc-a", vmVPC: "vpc-b", wantSameVPC: false},
		{desc: "empty sql", sqlVPC: "", vmVPC: "default", wantSameVPC: false},
		{desc: "empty vm", sqlVPC: "default", vmVPC: "", wantSameVPC: false},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			if got := IsSameVPC(tc.sqlVPC, tc.vmVPC); got != tc.wantSameVPC {
				t.Errorf("IsSameVPC(%q, %q) = %v, want %v", tc.sqlVPC, tc.vmVPC, got, tc.wantSameVPC)
			}
		})
	}
}

func TestGetComputeService_BearerToken(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var called bool

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		called = true
		gotAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"test-vm"}`))
	}))
	defer srv.Close()

	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "nonexistent.json"))
	t.Setenv("GCE_METADATA_HOST", "127.0.0.1:0")
	t.Setenv("GOOGLE_API_USE_CLIENT_CERTIFICATE", "false")
	t.Setenv("GOOGLE_API_CERTIFICATE_CONFIG", "")

	origTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	srvAddr := srv.Listener.Addr().String()
	http.DefaultTransport = &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, fmt.Errorf("blocked non-TLS dial to %s", addr)
		},
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(addr)
			if host == "compute.googleapis.com" || host == "127.0.0.1" {
				d := &tls.Dialer{Config: &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"}}
				return d.DialContext(ctx, "tcp", srvAddr)
			}
			return nil, fmt.Errorf("blocked external TLS dial to %s", addr)
		},
	}

	tcs := []struct {
		desc        string
		accessToken string
		wantAuth    string
		wantErr     bool
	}{
		{
			desc:        "valid Bearer token sends single Bearer prefix",
			accessToken: "Bearer test-oauth-token",
			wantAuth:    "Bearer test-oauth-token",
		},
		{
			desc:        "lowercase bearer prefix sends single Bearer prefix",
			accessToken: "bearer test-oauth-token",
			wantAuth:    "Bearer test-oauth-token",
		},
		{
			desc:        "missing Bearer prefix returns error",
			accessToken: "test-oauth-token",
			wantErr:     true,
		},
		{
			desc:        "wrong auth scheme returns error",
			accessToken: "Basic dXNlcjpwYXNz",
			wantErr:     true,
		},
		{
			desc:        "malformed Bearer header with extra parts returns error",
			accessToken: "Bearer extra parts",
			wantErr:     true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			mu.Lock()
			called = false
			gotAuth = ""
			mu.Unlock()

			ctx := context.Background()
			svc, err := GetComputeService(ctx, tc.accessToken)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.accessToken)
				}
				var csErr *util.ClientServerError
				if !errors.As(err, &csErr) {
					t.Fatalf("expected ClientServerError for %q, got %T (%v)", tc.accessToken, err, err)
				}
				if csErr.Code != http.StatusUnauthorized {
					t.Fatalf("expected status %d for %q, got %d", http.StatusUnauthorized, tc.accessToken, csErr.Code)
				}
				mu.Lock()
				wasCalled := called
				mu.Unlock()
				if wasCalled {
					t.Fatalf("expected no outbound HTTP request on invalid token")
				}
				return
			}
			if err != nil {
				t.Fatalf("GetComputeService(%q) failed: %v", tc.accessToken, err)
			}

			if _, err := svc.Instances.Get("test-project", "us-central1-a", "test-vm").Context(ctx).Do(); err != nil {
				t.Fatalf("Instances.Get failed: %v", err)
			}
			mu.Lock()
			wasCalled := called
			auth := gotAuth
			mu.Unlock()
			if !wasCalled {
				t.Fatal("expected outbound HTTP request, got none")
			}
			if auth != tc.wantAuth {
				t.Errorf("Authorization header = %q, want %q", auth, tc.wantAuth)
			}
		})
	}
}
