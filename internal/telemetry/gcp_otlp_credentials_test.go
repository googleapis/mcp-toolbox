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

package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/sdk/metric"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

// authReceiver records the authorization header of every metrics export.
type authReceiver struct {
	collector.UnimplementedMetricsServiceServer
	mu   sync.Mutex
	auth []string
}

func (r *authReceiver) Export(ctx context.Context, _ *collector.ExportMetricsServiceRequest) (*collector.ExportMetricsServiceResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.auth = append(r.auth, md.Get("authorization")...)
	return &collector.ExportMetricsServiceResponse{}, nil
}

func (r *authReceiver) received() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.auth)
}

// startADCTokenServer points Application Default Credentials at a local
// token endpoint that hands out token-1, token-2, ... Each token expires in
// one second, which is inside oauth2's expiry margin, so every later use
// has to refresh.
func startADCTokenServer(t *testing.T) *atomic.Int32 {
	t.Helper()
	var fetches atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "refresh_token" {
			http.Error(w, "unexpected token request", http.StatusBadRequest)
			return
		}
		n := fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("token-%d", n),
			"token_type":   "Bearer",
			"expires_in":   1,
		})
	}))
	t.Cleanup(tokenServer.Close)

	adc, err := json.Marshal(map[string]string{
		"type":          "authorized_user",
		"client_id":     "client-id",
		"client_secret": "client-secret",
		"refresh_token": "refresh-token",
		"token_uri":     tokenServer.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	credsFile := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(credsFile, adc, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", credsFile)
	return &fetches
}

// startTLSMetricReceiver serves OTLP metrics over TLS, which the OAuth
// per-RPC credentials require, and returns its address and a client TLS
// config that trusts it.
func startTLSMetricReceiver(t *testing.T) (string, *tls.Config, *authReceiver) {
	t.Helper()
	// Borrow httptest's certificate for 127.0.0.1.
	certSrc := httptest.NewUnstartedServer(nil)
	certSrc.StartTLS()
	t.Cleanup(certSrc.Close)
	roots := x509.NewCertPool()
	roots.AddCert(certSrc.Certificate())

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: certSrc.TLS.Certificates})))
	receiver := &authReceiver{}
	collector.RegisterMetricsServiceServer(server, receiver)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)
	return lis.Addr().String(), &tls.Config{RootCAs: roots}, receiver
}

// TestGCPOTLPFlushAfterApplicationContextCanceled follows the shutdown
// path: Toolbox cancels the application context on SIGTERM and then flushes
// telemetry with a fresh, bounded context. The flush has to get a token,
// whether it is the first one or a refresh.
func TestGCPOTLPFlushAfterApplicationContextCanceled(t *testing.T) {
	for _, tc := range []struct {
		name string
		// exportBeforeCancel exports once while the application runs, so
		// the flush has to refresh the token instead of fetching the first.
		exportBeforeCancel bool
		wantAuth           []string
	}{
		{"first_token_fetch", false, []string{"Bearer token-1"}},
		{"token_refresh", true, []string{"Bearer token-1", "Bearer token-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fetches := startADCTokenServer(t)
			addr, clientTLS, receiver := startTLSMetricReceiver(t)

			appCtx, cancelApp := context.WithCancel(context.Background())
			defer cancelApp()
			credOpt, err := gcpOTLPCredentials(appCtx)
			if err != nil {
				t.Fatalf("gcpOTLPCredentials() error: %v", err)
			}
			opts := append(gcpOTLPMetricOptions(credOpt, "my-project"),
				otlpmetricgrpc.WithEndpoint(addr),
				otlpmetricgrpc.WithTLSCredentials(credentials.NewTLS(clientTLS)),
				otlpmetricgrpc.WithRetry(otlpmetricgrpc.RetryConfig{Enabled: false}),
			)
			exp, err := otlpmetricgrpc.New(appCtx, opts...)
			if err != nil {
				t.Fatal(err)
			}
			mp := metric.NewMeterProvider(metric.WithReader(newGCPOTLPMetricReader(exp, metric.WithInterval(time.Hour))))
			counter, err := mp.Meter("test").Int64Counter("toolbox.test")
			if err != nil {
				t.Fatal(err)
			}

			counter.Add(appCtx, 1)
			if tc.exportBeforeCancel {
				if err := mp.ForceFlush(appCtx); err != nil {
					t.Fatalf("ForceFlush() while running: %v", err)
				}
				counter.Add(appCtx, 1)
			}

			// SIGTERM: the application context goes first, then the flush.
			cancelApp()
			flushCtx, cancelFlush := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancelFlush()
			if err := mp.Shutdown(flushCtx); err != nil {
				t.Fatalf("Shutdown() after the application context was canceled: %v", err)
			}

			if got := receiver.received(); !slices.Equal(got, tc.wantAuth) {
				t.Errorf("authorization headers = %q, want %q", got, tc.wantAuth)
			}
			if got := int(fetches.Load()); got != len(tc.wantAuth) {
				t.Errorf("token endpoint called %d times, want %d", got, len(tc.wantAuth))
			}
		})
	}
}
