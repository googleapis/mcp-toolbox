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

package cloudgda_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	geminidataanalytics "cloud.google.com/go/geminidataanalytics/apiv1beta"
	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

func TestParseFromYamlCloudGDA(t *testing.T) {
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-gda-instance
			type: cloud-gemini-data-analytics
			projectId: test-project-id
			`,
			want: map[string]sources.SourceConfig{
				"my-gda-instance": cloudgda.Config{
					Name:           "my-gda-instance",
					Type:           cloudgda.SourceType,
					ProjectID:      "test-project-id",
					UseClientOAuth: false,
				},
			},
		},
		{
			desc: "use client auth example",
			in: `
			kind: source
			name: my-gda-instance
			type: cloud-gemini-data-analytics
			projectId: another-project
			useClientOAuth: true
			`,
			want: map[string]sources.SourceConfig{
				"my-gda-instance": cloudgda.Config{
					Name:           "my-gda-instance",
					Type:           cloudgda.SourceType,
					ProjectID:      "another-project",
					UseClientOAuth: true,
				},
			},
		},
		{
			desc: "read only example",
			in: `
			kind: source
			name: my-gda-instance
			type: cloud-gemini-data-analytics
			projectId: test-project-id
			readOnly: true
			`,
			want: map[string]sources.SourceConfig{
				"my-gda-instance": cloudgda.Config{
					Name:      "my-gda-instance",
					Type:      cloudgda.SourceType,
					ProjectID: "test-project-id",
					ReadOnly:  true,
				},
			},
		},
		{
			desc: "regional DRZ endpoint example",
			in: `
			kind: source
			name: my-gda-eu
			type: cloud-gemini-data-analytics
			projectId: test-project-id
			endpoint: geminidataanalytics.eu.rep.googleapis.com:443
			`,
			want: map[string]sources.SourceConfig{
				"my-gda-eu": cloudgda.Config{
					Name:      "my-gda-eu",
					Type:      cloudgda.SourceType,
					ProjectID: "test-project-id",
					Endpoint:  "geminidataanalytics.eu.rep.googleapis.com:443",
				},
			},
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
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
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "missing projectId",
			in: `
			kind: source
			name: my-gda-instance
			type: cloud-gemini-data-analytics
			`,
			err: "error unmarshaling source: unable to parse source \"my-gda-instance\" as \"cloud-gemini-data-analytics\": Key: 'Config.ProjectID' Error:Field validation for 'ProjectID' failed on the 'required' tag",
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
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

func TestIsReadOnly(t *testing.T) {
	t.Parallel()
	for _, readOnly := range []bool{false, true} {
		src := &cloudgda.Source{Config: cloudgda.Config{Name: "test-gda", Type: cloudgda.SourceType, ProjectID: "test-proj", ReadOnly: readOnly}}
		if got := src.IsReadOnly(); got != readOnly {
			t.Errorf("IsReadOnly() = %t, want %t", got, readOnly)
		}
	}
}

func TestInitialize(t *testing.T) {
	credFile := filepath.Join(t.TempDir(), "application_default_credentials.json")
	dummyCreds := `{
		"client_id": "foo",
		"client_secret": "bar",
		"refresh_token": "baz",
		"type": "authorized_user"
	}`
	if err := os.WriteFile(credFile, []byte(dummyCreds), 0644); err != nil {
		t.Fatalf("failed to write dummy credentials file: %v", err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", credFile)

	ctx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")
	tracer := noop.NewTracerProvider().Tracer("test")

	tcs := []struct {
		desc            string
		cfg             cloudgda.Config
		wantClientOAuth bool
	}{
		{
			desc:            "initialize with ADC",
			cfg:             cloudgda.Config{Name: "test-gda", Type: cloudgda.SourceType, ProjectID: "test-proj"},
			wantClientOAuth: false,
		},
		{
			desc:            "initialize with client OAuth",
			cfg:             cloudgda.Config{Name: "test-gda-oauth", Type: cloudgda.SourceType, ProjectID: "test-proj", UseClientOAuth: true},
			wantClientOAuth: true,
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			src, err := tc.cfg.Initialize(ctx, tracer)
			if err != nil {
				t.Fatalf("failed to initialize source: %v", err)
			}

			gdaSrc, ok := src.(*cloudgda.Source)
			if !ok {
				t.Fatalf("expected *cloudgda.Source, got %T", src)
			}

			if gdaSrc.Client == nil {
				t.Fatal("expected non-nil DataChatClient, got nil")
			}
			if gdaSrc.UseClientAuthorization() != tc.wantClientOAuth {
				t.Errorf("UseClientAuthorization mismatch: want %t, got %t", tc.wantClientOAuth, gdaSrc.UseClientAuthorization())
			}

			if tc.wantClientOAuth {
				for _, badTok := range []string{"", "   "} {
					_, err = gdaSrc.RunQuery(ctx, badTok, &geminidataanalyticspb.QueryDataRequest{})
					if err == nil || err.Error() != "client-side OAuth is enabled but no access token was provided" {
						t.Errorf("RunQuery(%q): expected missing access token error, got: %v", badTok, err)
					}
				}
			}
			if err := gdaSrc.Close(); err != nil {
				t.Errorf("Close failed: %v", err)
			}
		})
	}
}

func TestUninitializedSource(t *testing.T) {
	t.Parallel()
	uninit := &cloudgda.Source{Config: cloudgda.Config{Name: "uninit"}}
	if _, err := uninit.RunQuery(context.Background(), "", &geminidataanalyticspb.QueryDataRequest{}); err == nil || !strings.Contains(err.Error(), "not initialized") {
		t.Fatalf("expected not initialized error, got: %v", err)
	}
	if err := uninit.Close(); err != nil {
		t.Fatalf("expected nil Close() error on uninitialized source, got: %v", err)
	}
}

func TestEndpointValidation(t *testing.T) {
	t.Parallel()
	ctx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")
	tracer := noop.NewTracerProvider().Tracer("test")

	valid := []struct {
		in   string
		want string
	}{
		{in: "", want: ""},
		{in: "geminidataanalytics.us.rep.googleapis.com:443", want: "geminidataanalytics.us.rep.googleapis.com:443"},
		{in: "https://geminidataanalytics.eu.rep.googleapis.com:443", want: "geminidataanalytics.eu.rep.googleapis.com:443"},
		{in: "https://geminidataanalytics.eu.rep.googleapis.com", want: "geminidataanalytics.eu.rep.googleapis.com:443"},
		{in: "https://geminidataanalytics.eu.rep.googleapis.com/", want: "geminidataanalytics.eu.rep.googleapis.com:443"},
		{in: "https://geminidataanalytics.eu.rep.googleapis.com:0443", want: "geminidataanalytics.eu.rep.googleapis.com:443"},
		{in: "geminidataanalytics.us.rep.googleapis.com", want: "geminidataanalytics.us.rep.googleapis.com:443"},
		{in: "localhost:50051", want: "localhost:50051"},
	}
	for _, tc := range valid {
		tc := tc
		t.Run("valid_"+tc.in, func(t *testing.T) {
			t.Parallel()
			cfg := cloudgda.Config{
				Name:           "gda-ep",
				Type:           cloudgda.SourceType,
				ProjectID:      "p",
				Endpoint:       tc.in,
				UseClientOAuth: true,
			}
			src, err := cfg.Initialize(ctx, tracer)
			if err != nil {
				t.Fatalf("expected valid endpoint %q, got err: %v", tc.in, err)
			}
			gdaSrc := src.(*cloudgda.Source)
			defer func() { _ = gdaSrc.Close() }()
			if got := gdaSrc.GetEndpoint(); got != tc.want {
				t.Fatalf("GetEndpoint() = %q, want %q", got, tc.want)
			}
		})
	}

	invalid := []string{
		"http://127.0.0.1:50051",
		"http://localhost:50051",
		"http://evil.example.com:443",
		"ftp://geminidataanalytics.googleapis.com:443",
		"geminidataanalytics.us.rep.googleapis.com:443/v1beta",
		"https://geminidataanalytics.us.rep.googleapis.com:443/extra",
		"geminidataanalytics.googleapis.com:443?foo=bar",
		"geminidataanalytics.googleapis.com:443#frag",
		"geminidataanalytics .googleapis.com:443",
		"geminidataanalytics.googleapis.com:99999",
		"user:secretpass@geminidataanalytics.googleapis.com:443",
		"https://user:secretpass@geminidataanalytics.googleapis.com:443",
	}
	for _, ep := range invalid {
		ep := ep
		t.Run("invalid_"+ep, func(t *testing.T) {
			t.Parallel()
			cfg := cloudgda.Config{
				Name:           "gda-bad-ep",
				Type:           cloudgda.SourceType,
				ProjectID:      "p",
				Endpoint:       ep,
				UseClientOAuth: true,
			}
			_, err := cfg.Initialize(ctx, tracer)
			if err == nil {
				t.Fatalf("expected endpoint %q to fail validation, got nil", ep)
			}
			if strings.Contains(err.Error(), "secretpass") {
				t.Fatalf("endpoint validation error leaked userinfo password: %v", err)
			}
		})
	}
}

type mockDataChatServer struct {
	geminidataanalyticspb.UnimplementedDataChatServiceServer
}

func (m *mockDataChatServer) QueryData(ctx context.Context, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil, fmt.Errorf("missing incoming metadata")
	}
	authVals := md.Get("authorization")
	if len(authVals) != 1 {
		return nil, fmt.Errorf("expected 1 authorization header, got %v", authVals)
	}
	return &geminidataanalyticspb.QueryDataResponse{
		GeneratedQuery:        authVals[0],
		NaturalLanguageAnswer: req.GetPrompt(),
	}, nil
}

func startLocalTLSDataChatServer(t *testing.T) (string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	parsedCert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsedCert)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&cert)))
	geminidataanalyticspb.RegisterDataChatServiceServer(srv, &mockDataChatServer{})
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	return lis.Addr().String(), pool
}

func TestInitializeForwardsCustomEndpoint(t *testing.T) {
	addr, certPool := startLocalTLSDataChatServer(t)

	for _, useOAuth := range []bool{false, true} {
		name := "ADC"
		if useOAuth {
			name = "ClientOAuth"
		}
		t.Run(name, func(t *testing.T) {
			origFactory := cloudgda.NewDataChatClient
			t.Cleanup(func() {
				cloudgda.NewDataChatClient = origFactory
			})

			var sawEndpointOption bool
			cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
				for _, o := range opts {
					if strings.Contains(fmt.Sprintf("%v", o), addr) {
						sawEndpointOption = true
					}
				}
				tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
				testOpts := append([]option.ClientOption{}, opts...)
				if !useOAuth {
					testOpts = append(testOpts, option.WithoutAuthentication())
				}
				testOpts = append(testOpts, option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)))
				return origFactory(ctx, testOpts...)
			}

			initCtx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")
			tracer := noop.NewTracerProvider().Tracer("test")
			srcAny, err := (cloudgda.Config{
				Name:           "custom-ep-" + name,
				Type:           cloudgda.SourceType,
				ProjectID:      "test-proj",
				Endpoint:       "https://" + addr + "/",
				UseClientOAuth: useOAuth,
			}).Initialize(initCtx, tracer)
			if err != nil {
				t.Fatalf("Initialize failed: %v", err)
			}
			gdaSrc := srcAny.(*cloudgda.Source)
			defer func() { _ = gdaSrc.Close() }()

			if !sawEndpointOption {
				t.Fatalf("expected Initialize to forward custom endpoint %q to NewDataChatClient", addr)
			}
			if got := gdaSrc.GetEndpoint(); got != addr {
				t.Fatalf("GetEndpoint() = %q, want %q", got, addr)
			}
		})
	}
}

func TestGetEndpointUninitializedReturnsEmpty(t *testing.T) {
	// Direct struct construction without Initialize() must not expose an
	// unvalidated or unnormalized raw Endpoint string.
	src := &cloudgda.Source{
		Config: cloudgda.Config{
			Endpoint: "https://geminidataanalytics.us.rep.googleapis.com:443/bad",
		},
	}
	if got := src.GetEndpoint(); got != "" {
		t.Fatalf("GetEndpoint() on uninitialized Source = %q, want empty string", got)
	}
}
