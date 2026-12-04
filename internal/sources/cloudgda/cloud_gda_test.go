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
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

			if gdaSrc.Client == nil && !tc.wantClientOAuth {
				t.Fatal("expected non-nil DataChatClient for ADC, got nil")
			}
			if gdaSrc.Client != nil && tc.wantClientOAuth {
				t.Fatal("expected nil eager DataChatClient for client OAuth config, got non-nil")
			}
			if gdaSrc.UseClientAuthorization() != tc.wantClientOAuth {
				t.Errorf("UseClientAuthorization mismatch: want %t, got %t", tc.wantClientOAuth, gdaSrc.UseClientAuthorization())
			}

			if tc.wantClientOAuth {
				_, err = gdaSrc.RunQuery(ctx, "", &geminidataanalyticspb.QueryDataRequest{})
				if err == nil || err.Error() != "client-side OAuth is enabled but no access token was provided" {
					t.Errorf("expected 'client-side OAuth is enabled but no access token was provided' error, got: %v", err)
				}
			}
			if err := gdaSrc.Close(); err != nil {
				t.Errorf("Close failed: %v", err)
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

func TestOAuthChannelReuseAndTransientErrorRecovery(t *testing.T) {
	addr, certPool := startLocalTLSDataChatServer(t)

	origFactory := cloudgda.NewDataChatClient
	t.Cleanup(func() {
		cloudgda.NewDataChatClient = origFactory
	})

	var dialCalls atomic.Int32
	var failFirst atomic.Bool
	failFirst.Store(true)

	cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
		n := dialCalls.Add(1)
		if _, hasDeadline := ctx.Deadline(); hasDeadline {
			return nil, fmt.Errorf("NewDataChatClient received request context with deadline")
		}
		if n == 1 && failFirst.Load() {
			return nil, errors.New("transient dial error")
		}
		tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
		testOpts := append([]option.ClientOption{}, opts...)
		testOpts = append(testOpts, option.WithEndpoint(addr), option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)))
		return origFactory(ctx, testOpts...)
	}

	initCtx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")
	tracer := noop.NewTracerProvider().Tracer("test")
	srcAny, err := (cloudgda.Config{
		Name:           "oauth-pooled",
		Type:           cloudgda.SourceType,
		ProjectID:      "test-proj",
		UseClientOAuth: true,
	}).Initialize(initCtx, tracer)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	gdaSrc := srcAny.(*cloudgda.Source)
	defer func() {
		if err := gdaSrc.Close(); err != nil {
			t.Errorf("Close failed: %v", err)
		}
	}()

	if gdaSrc.Client != nil {
		t.Fatal("expected gdaSrc.Client == nil when UseClientOAuth is true")
	}

	// 1. Transient error on first call must NOT be cached permanently.
	reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = gdaSrc.RunQuery(reqCtx, "token-initial", &geminidataanalyticspb.QueryDataRequest{Prompt: "first"})
	if err == nil || !strings.Contains(err.Error(), "transient dial error") {
		t.Fatalf("expected transient dial error on first call, got: %v", err)
	}

	// 2. Subsequent 10 concurrent calls with distinct tokens must dial ONCE total
	// (so total dialCalls == 2 including the transient failure) and carry exact per-RPC Bearer tokens.
	const workers = 10
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok := fmt.Sprintf("user-token-%d", i)
			prompt := fmt.Sprintf("question-%d", i)
			callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer callCancel()
			resp, rErr := gdaSrc.RunQuery(callCtx, tok, &geminidataanalyticspb.QueryDataRequest{Prompt: prompt})
			if rErr != nil {
				errCh <- fmt.Errorf("worker %d failed: %w", i, rErr)
				return
			}
			wantAuth := "Bearer " + tok
			if resp.GetGeneratedQuery() != wantAuth {
				errCh <- fmt.Errorf("worker %d token bleed: got %q, want %q", i, resp.GetGeneratedQuery(), wantAuth)
				return
			}
			if resp.GetNaturalLanguageAnswer() != prompt {
				errCh <- fmt.Errorf("worker %d prompt mismatch: got %q, want %q", i, resp.GetNaturalLanguageAnswer(), prompt)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}

	if got := dialCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 NewDataChatClient calls (1 failed + 1 pooled across %d RPCs), got %d", workers, got)
	}

	// 3. Empty token fails closed.
	if _, err := gdaSrc.RunQuery(context.Background(), "", &geminidataanalyticspb.QueryDataRequest{}); err == nil {
		t.Fatal("expected empty token to fail closed")
	}
}

func TestCloseLifecycleAndConcurrency(t *testing.T) {
	addr, certPool := startLocalTLSDataChatServer(t)

	origFactory := cloudgda.NewDataChatClient
	t.Cleanup(func() {
		cloudgda.NewDataChatClient = origFactory
	})

	var dialCalls atomic.Int32
	cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
		dialCalls.Add(1)
		tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
		testOpts := append([]option.ClientOption{}, opts...)
		testOpts = append(testOpts, option.WithEndpoint(addr), option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)))
		return origFactory(ctx, testOpts...)
	}

	initCtx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")
	tracer := noop.NewTracerProvider().Tracer("test")

	t.Run("uninitialized ADC source fails cleanly without panic", func(t *testing.T) {
		uninit := &cloudgda.Source{Config: cloudgda.Config{Name: "uninit"}}
		_, err := uninit.RunQuery(context.Background(), "", &geminidataanalyticspb.QueryDataRequest{})
		if err == nil || !strings.Contains(err.Error(), "not initialized") {
			t.Fatalf("expected not initialized error, got: %v", err)
		}
	})

	t.Run("OAuth Close before RunQuery rejects and never dials", func(t *testing.T) {
		before := dialCalls.Load()
		srcAny, err := (cloudgda.Config{
			Name:           "oauth-closed",
			Type:           cloudgda.SourceType,
			ProjectID:      "p",
			UseClientOAuth: true,
		}).Initialize(initCtx, tracer)
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		gdaSrc := srcAny.(*cloudgda.Source)
		if err := gdaSrc.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		_, err = gdaSrc.RunQuery(context.Background(), "tok", &geminidataanalyticspb.QueryDataRequest{Prompt: "hi"})
		if err == nil || !strings.Contains(err.Error(), "closed") {
			t.Fatalf("expected closed error after Close(), got: %v", err)
		}
		if dialCalls.Load() != before {
			t.Fatalf("expected 0 dials after Close(), got %d", dialCalls.Load()-before)
		}
	})

	t.Run("ADC Close before and concurrent with RunQuery has zero race", func(t *testing.T) {
		cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
			tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
			testOpts := append([]option.ClientOption{}, opts...)
			testOpts = append(testOpts,
				option.WithEndpoint(addr),
				option.WithoutAuthentication(),
				option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)),
			)
			return origFactory(ctx, testOpts...)
		}
		srcAny, err := (cloudgda.Config{
			Name:           "adc-race",
			Type:           cloudgda.SourceType,
			ProjectID:      "p",
			UseClientOAuth: false,
		}).Initialize(initCtx, tracer)
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		gdaSrc := srcAny.(*cloudgda.Source)

		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				callCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, _ = gdaSrc.RunQuery(callCtx, "", &geminidataanalyticspb.QueryDataRequest{Prompt: "concurrent"})
			}()
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = gdaSrc.Close()
		}()
		go func() {
			defer wg.Done()
			_ = gdaSrc.Close()
		}()
		wg.Wait()

		_, err = gdaSrc.RunQuery(context.Background(), "", &geminidataanalyticspb.QueryDataRequest{Prompt: "after-close"})
		if err == nil || !strings.Contains(err.Error(), "closed") {
			t.Fatalf("expected closed error after ADC Close(), got: %v", err)
		}
	})

	t.Run("OAuth Close concurrent with RunQuery has zero race", func(t *testing.T) {
		cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
			tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
			testOpts := append([]option.ClientOption{}, opts...)
			testOpts = append(testOpts, option.WithEndpoint(addr), option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)))
			return origFactory(ctx, testOpts...)
		}
		srcAny, err := (cloudgda.Config{
			Name:           "oauth-race",
			Type:           cloudgda.SourceType,
			ProjectID:      "p",
			UseClientOAuth: true,
		}).Initialize(initCtx, tracer)
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		gdaSrc := srcAny.(*cloudgda.Source)

		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				callCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, _ = gdaSrc.RunQuery(callCtx, fmt.Sprintf("tok-%d", i), &geminidataanalyticspb.QueryDataRequest{Prompt: "concurrent"})
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = gdaSrc.Close()
		}()
		wg.Wait()

		_, err = gdaSrc.RunQuery(context.Background(), "tok-after", &geminidataanalyticspb.QueryDataRequest{Prompt: "after-close"})
		if err == nil || !strings.Contains(err.Error(), "closed") {
			t.Fatalf("expected closed error after OAuth Close(), got: %v", err)
		}
	})

	t.Run("OAuth Close does not block on slow in-flight dial and closes discarded client", func(t *testing.T) {
		dialStarted := make(chan struct{})
		releaseDial := make(chan struct{})
		cloudgda.NewDataChatClient = func(ctx context.Context, opts ...option.ClientOption) (*geminidataanalytics.DataChatClient, error) {
			close(dialStarted)
			<-releaseDial
			tlsCreds := credentials.NewTLS(&tls.Config{RootCAs: certPool, ServerName: "127.0.0.1"})
			testOpts := append([]option.ClientOption{}, opts...)
			testOpts = append(testOpts, option.WithEndpoint(addr), option.WithGRPCDialOption(grpc.WithTransportCredentials(tlsCreds)))
			return origFactory(ctx, testOpts...)
		}

		srcAny, err := (cloudgda.Config{
			Name:           "oauth-slow-dial",
			Type:           cloudgda.SourceType,
			ProjectID:      "p",
			UseClientOAuth: true,
		}).Initialize(initCtx, tracer)
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		gdaSrc := srcAny.(*cloudgda.Source)

		runErrCh := make(chan error, 1)
		go func() {
			_, rErr := gdaSrc.RunQuery(context.Background(), "tok-slow", &geminidataanalyticspb.QueryDataRequest{Prompt: "slow"})
			runErrCh <- rErr
		}()

		<-dialStarted

		// Close() must return immediately without waiting for NewDataChatClient to finish.
		closeDone := make(chan error, 1)
		go func() {
			closeDone <- gdaSrc.Close()
		}()
		select {
		case cErr := <-closeDone:
			if cErr != nil {
				t.Fatalf("Close failed: %v", cErr)
			}
		case <-time.After(time.Second):
			close(releaseDial)
			t.Fatal("Close() blocked while OAuth NewDataChatClient dial was in flight")
		}

		// Release the dial; RunQuery must observe closed source and discard the newly dialed client.
		close(releaseDial)
		select {
		case rErr := <-runErrCh:
			if rErr == nil || !strings.Contains(rErr.Error(), "closed") {
				t.Fatalf("expected closed error after concurrent Close(), got: %v", rErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("RunQuery did not complete after releasing dial")
		}
	})
}
