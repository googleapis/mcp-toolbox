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

package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"golang.org/x/oauth2"
)

func TestGoogleAccessTokenPreservesToolMetadata(t *testing.T) {
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing-credentials.json"))
	for _, tc := range []struct {
		name    string
		option  string
		enabled bool
	}{
		{name: "default"},
		{name: "enabled", option: "sendGoogleAccessToken: true\n", enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder := yaml.NewDecoder(strings.NewReader(tc.option + `type: http
source: my-http-source
method: GET
path: /search
description: Call a Google API.
authRequired: [my-auth-service]
scopesRequired: [read]
annotations:
  readOnlyHint: true
`))
			cfg, err := newConfig(context.Background(), "google-api", decoder)
			if err != nil {
				t.Fatal(err)
			}
			tool, err := cfg.Initialize(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			annotations := tool.GetAnnotations(nil)
			if annotations == nil || annotations.ReadOnlyHint == nil || !*annotations.ReadOnlyHint {
				t.Fatal("explicit read-only annotation was lost")
			}
			authRequired := tool.GetAuthRequired()
			if len(authRequired) != 1 || authRequired[0] != "my-auth-service" {
				t.Fatalf("authRequired = %v, want [my-auth-service]", authRequired)
			}
			if tools.IsAuthorized(authRequired, nil) || !tools.IsAuthorized(authRequired, []string{"my-auth-service"}) {
				t.Fatal("configured authorization requirement was not preserved")
			}
			if got := tool.GetScopesRequired(); len(got) != 1 || got[0] != "read" {
				t.Fatalf("scopes = %v, want [read]", got)
			}
			if got := tool.ToConfig().(Config).SendGoogleAccessToken; got != tc.enabled {
				t.Fatalf("sendGoogleAccessToken = %v, want %v", got, tc.enabled)
			}
			if got := tool.(Tool).googleAccessTokenProvider != nil; got != tc.enabled {
				t.Fatalf("ADC provider configured = %v, want %v", got, tc.enabled)
			}
		})
	}
}

func TestInitializeGoogleAccessTokenIsLazy(t *testing.T) {
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing-credentials.json"))

	initialized, err := (Config{
		ConfigBase:            tools.ConfigBase{Name: "google-api", Description: "Call a Google API."},
		Type:                  "http",
		Source:                "my-http-source",
		Path:                  "/resource",
		Method:                tools.HTTPMethod(http.MethodGet),
		SendGoogleAccessToken: true,
	}).Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize returned an error before the tool was invoked: %s", err)
	}
	httpTool, ok := initialized.(Tool)
	if !ok {
		t.Fatalf("Initialize returned %T, want Tool", initialized)
	}
	if httpTool.googleAccessTokenProvider == nil {
		t.Fatal("Google access token provider was not configured")
	}
	if httpTool.googleAccessTokenProvider.token != nil {
		t.Fatal("Google ADC was resolved during tool initialization")
	}
}

func TestSetGoogleAccessToken(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatalf("unable to create request: %s", err)
	}
	req.Header.Set("Authorization", "Bearer configured-token")

	err = setGoogleAccessToken(
		context.Background(),
		req,
		&adcTokenProvider{
			token: &oauth2.Token{AccessToken: "adc-token"},
		},
	)
	if err != nil {
		t.Fatalf("setGoogleAccessToken returned an error: %s", err)
	}
	if got, want := req.Header.Get("Authorization"), "Bearer adc-token"; got != want {
		t.Fatalf("unexpected Authorization header: got %q, want %q", got, want)
	}
}

func TestSetGoogleAccessTokenError(t *testing.T) {
	useLocalADC(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"credentials unavailable"}`))
	})
	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatalf("unable to create request: %s", err)
	}

	err = setGoogleAccessToken(
		context.Background(),
		req,
		&adcTokenProvider{},
	)
	if err == nil {
		t.Fatal("expected setGoogleAccessToken to return an error")
	}
	var providerErr *oauth2.RetrieveError
	if !errors.As(err, &providerErr) || providerErr.ErrorDescription != "credentials unavailable" {
		t.Fatal("expected the original OAuth error in the error chain")
	}
	if strings.Contains(err.Error(), "credentials unavailable") {
		t.Error("ADC error exposed the provider description")
	}
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("Authorization header was set after token retrieval failed: %q", got)
	}
}

func TestGoogleAccessTokenUsesInvocationContext(t *testing.T) {
	useLocalADC(t, func(w http.ResponseWriter, _ *http.Request) { writeLocalToken(w) })

	initializationCtx, cancelInitialization := context.WithCancel(context.Background())
	initialized, err := (Config{
		ConfigBase:            tools.ConfigBase{Name: "google-api", Description: "Call a Google API."},
		Type:                  "http",
		Source:                "my-http-source",
		Path:                  "/resource",
		Method:                tools.HTTPMethod(http.MethodGet),
		SendGoogleAccessToken: true,
	}).Initialize(initializationCtx)
	if err != nil {
		t.Fatalf("Initialize returned an error: %s", err)
	}
	cancelInitialization()

	httpTool, ok := initialized.(Tool)
	if !ok {
		t.Fatalf("Initialize returned %T, want Tool", initialized)
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatalf("unable to create request: %s", err)
	}
	if err := setGoogleAccessToken(context.Background(), req, httpTool.googleAccessTokenProvider); err != nil {
		t.Fatalf("setGoogleAccessToken returned an error after initialization context cancellation: %s", err)
	}
	if got, want := req.Header.Get("Authorization"), "Bearer local-token"; got != want {
		t.Fatalf("unexpected Authorization header: got %q, want %q", got, want)
	}
}

func useLocalADC(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	credentials, err := json.Marshal(map[string]string{
		"type": "authorized_user", "client_id": "test-client", "client_secret": "test-secret",
		"refresh_token": "test-refresh", "token_uri": server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(path, credentials, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

func writeLocalToken(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"access_token":"local-token","token_type":"Bearer","expires_in":3600}`)
}

type tokenRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f tokenRoundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestGoogleAccessTokenReleasesRefreshAfterPanic(t *testing.T) {
	useLocalADC(t, func(w http.ResponseWriter, _ *http.Request) { writeLocalToken(w) })
	provider := &adcTokenProvider{}
	panicValue := errors.New("test transport panicked")
	var done <-chan struct{}
	client := &http.Client{Transport: tokenRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		provider.mu.Lock()
		done = provider.refreshing
		provider.mu.Unlock()
		panic(panicValue)
	})}
	ctx := context.WithValue(t.Context(), oauth2.HTTPClient, client)
	recovered := func() (value any) {
		defer func() { value = recover() }()
		_, _ = provider.Token(ctx)
		return nil
	}()
	if recovered != panicValue {
		t.Fatalf("recovered %v, want original panic", recovered)
	}
	select {
	case <-done:
	default:
		t.Fatal("panicked refresh left the completion channel open")
	}
	retry, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	token, err := provider.Token(retry)
	if err != nil || !token.Valid() {
		t.Fatalf("refresh after panic returned an invalid token or error: %v", err)
	}
}

func TestGoogleAccessTokenRejectsExpiredTokenBeforeCaching(t *testing.T) {
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"expired-test-token","expires_in":-60}`)
			return
		}
		writeLocalToken(w)
	})
	provider := &adcTokenProvider{}
	token, err := provider.Token(t.Context())
	if err == nil || token != nil || provider.token != nil {
		t.Fatalf("expired response was returned or cached, error: %v", err)
	}
	token, err = provider.Token(t.Context())
	if err != nil || !token.Valid() || requests.Load() != 2 {
		t.Fatalf("refresh after invalid token did not succeed: requests=%d, error=%v", requests.Load(), err)
	}
}

func TestGoogleAccessTokenRefreshesExpiredCache(t *testing.T) {
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":"local-token-%d","expires_in":3600}`, requests.Add(1))
	})
	provider := &adcTokenProvider{}
	ctx, cancel := context.WithCancel(t.Context())
	first, err := provider.Token(ctx)
	cancel()
	if err != nil || !first.Valid() {
		t.Fatalf("initial fetch returned an invalid token or error: %v", err)
	}
	provider.mu.Lock()
	provider.token = &oauth2.Token{AccessToken: first.AccessToken, Expiry: time.Unix(1, 0)}
	provider.mu.Unlock()
	next, err := provider.Token(t.Context())
	if err != nil || !next.Valid() || next.AccessToken == first.AccessToken || requests.Load() != 2 {
		t.Fatalf("expired cache did not refresh with the new context: requests=%d, error=%v", requests.Load(), err)
	}
}

type googleAccessTokenTestSource struct {
	headers map[string]string
	request *http.Request
}

func (*googleAccessTokenTestSource) SourceType() string                      { return resourceType }
func (*googleAccessTokenTestSource) ToConfig() sources.SourceConfig          { return nil }
func (*googleAccessTokenTestSource) IsReadOnly() bool                        { return false }
func (*googleAccessTokenTestSource) HttpBaseURL() string                     { return "http://example.invalid/" }
func (*googleAccessTokenTestSource) HttpQueryParams() map[string]string      { return nil }
func (s *googleAccessTokenTestSource) HttpDefaultHeaders() map[string]string { return s.headers }
func (s *googleAccessTokenTestSource) RunRequest(_ context.Context, r *http.Request) (any, error) {
	s.request = r
	return "ok", nil
}

func TestInvokeGoogleAccessToken(t *testing.T) {
	for _, tc := range []struct {
		name       string
		enabled    bool
		credential bool
		want       string
	}{
		{name: "enabled", enabled: true, credential: true, want: "Bearer local-token"},
		{name: "disabled", want: "Bearer parameter-token"},
		{name: "token acquisition fails", enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			if tc.credential {
				useLocalADC(t, func(w http.ResponseWriter, _ *http.Request) {
					requests.Add(1)
					writeLocalToken(w)
				})
			} else {
				t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing.json"))
			}
			cfg := Config{
				ConfigBase:            tools.ConfigBase{Name: "test-http", Description: "Test HTTP tool"},
				Type:                  resourceType,
				Source:                "test-source",
				Method:                http.MethodGet,
				Path:                  "/search",
				Headers:               map[string]string{"AUTHORIZATION": "Bearer tool-token", "X-Optional": "configured"},
				HeaderParams:          parameters.Parameters{parameters.NewStringParameter("authorization", "Header"), parameters.NewStringParameter("x-optional", "Optional header")},
				SendGoogleAccessToken: tc.enabled,
			}
			tool, err := cfg.Initialize(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			source := &googleAccessTokenTestSource{headers: map[string]string{"Authorization": "Bearer source-token"}}
			params := parameters.ParamValues{{Name: "authorization", Value: "Bearer parameter-token"}, {Name: "x-optional", Value: nil}}
			_, invocationErr := tool.Invoke(t.Context(), source, params, "")
			if tc.want == "" {
				if invocationErr == nil ||
					!strings.Contains(invocationErr.Error(), "unable to initialize Google ADC") ||
					strings.Contains(invocationErr.Error(), "missing.json") ||
					source.request != nil {
					t.Fatalf("failed token acquisition must stop dispatch: error=%v, dispatched=%v", invocationErr, source.request != nil)
				}
				return
			}
			if invocationErr != nil || source.request == nil {
				t.Fatalf("expected dispatch: %v", invocationErr)
			}
			values := source.request.Header.Values("Authorization")
			if len(values) != 1 || values[0] != tc.want {
				t.Fatal("unexpected Authorization header")
			}
			if source.request.Header.Get("X-Optional") != "configured" {
				t.Fatal("omitted optional parameter replaced the configured header")
			}
			if tc.credential && requests.Load() != 1 {
				t.Fatalf("got %d ADC requests, want 1", requests.Load())
			}
		})
	}
}

func TestGoogleAccessTokenRejectsCanceledContextWithCachedToken(t *testing.T) {
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeLocalToken(w)
	})
	p := &adcTokenProvider{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := p.Token(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := p.Token(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled invocation returned %v, want context.Canceled", err)
	}
	if token, err := p.Token(context.Background()); err != nil || token.AccessToken != "local-token" {
		t.Fatalf("healthy invocation after cancellation: token=%v, error=%v", token, err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}

func TestGoogleAccessTokenCancelsRefreshAndRetries(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if requests.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
				close(cancelled)
			case <-release:
			}
			return
		}
		writeLocalToken(w)
	})
	t.Cleanup(func() { close(release) })
	p := &adcTokenProvider{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := p.Token(ctx); result <- err }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("refresh did not reach endpoint: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled refresh did not return")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("OAuth request was not cancelled")
	}
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer retryCancel()
	if token, err := p.Token(retryCtx); err != nil || token.AccessToken != "local-token" {
		t.Fatalf("retry: token=%v, error=%v", token, err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("token requests = %d, want 2", got)
	}
}

func TestGoogleAccessTokenConcurrentWaiterCanCancel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		<-release
		writeLocalToken(w)
	})
	t.Cleanup(unblock)
	p := &adcTokenProvider{}
	leader := make(chan error, 1)
	go func() { _, err := p.Token(context.Background()); leader <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	waiter := make(chan error, 1)
	go func() { _, err := p.Token(ctx); waiter <- err }()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want deadline", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter ignored its deadline")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
	unblock()
	select {
	case err := <-leader:
		if err != nil {
			t.Fatalf("waiter cancellation affected the active refresh: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("active refresh did not finish after release")
	}
}

func TestGoogleAccessTokenConcurrentCallsReuseToken(t *testing.T) {
	var requests atomic.Int32
	useLocalADC(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeLocalToken(w)
	})
	p := &adcTokenProvider{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const callers = 12
	results := make(chan error, callers)
	for range callers {
		go func() {
			token, err := p.Token(ctx)
			if err == nil && token.AccessToken != "local-token" {
				err = errors.New("unexpected token")
			}
			results <- err
		}()
	}
	for range callers {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent calls did not finish")
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}
