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

package http

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

func TestParseFromYamlHttp(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want server.SourceConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: source
			name: my-http-instance
			type: http
			baseUrl: http://test_server/
			`,
			want: map[string]sources.SourceConfig{
				"my-http-instance": Config{
					Name:                   "my-http-instance",
					Type:                   SourceType,
					BaseURL:                "http://test_server/",
					Timeout:                "30s",
					DisableSslVerification: false,
				},
			},
		},
		{
			desc: "advanced example",
			in: `
			kind: source
			name: my-http-instance
			type: http
			baseUrl: http://test_server/
			timeout: 10s
			headers:
				Authorization: test_header
				Custom-Header: custom
			queryParams:
				api-key: test_api_key
				param: param-value
			returnFullError: true
			disableSslVerification: true
			`,
			want: map[string]sources.SourceConfig{
				"my-http-instance": Config{
					Name:                   "my-http-instance",
					Type:                   SourceType,
					BaseURL:                "http://test_server/",
					Timeout:                "10s",
					DefaultHeaders:         map[string]string{"Authorization": "test_header", "Custom-Header": "custom"},
					QueryParams:            map[string]string{"api-key": "test_api_key", "param": "param-value"},
					ReturnFullError:        true,
					DisableSslVerification: true,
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
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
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
			name: my-http-instance
			type: http
			baseUrl: http://test_server/
			timeout: 10s
			headers:
				Authorization: test_header
			queryParams:
				api-key: test_api_key
			project: test-project
			`,
			err: "error unmarshaling source: unable to parse source \"my-http-instance\" as \"http\": [5:1] unknown field \"project\"\n   2 | headers:\n   3 |   Authorization: test_header\n   4 | name: my-http-instance\n>  5 | project: test-project\n       ^\n   6 | queryParams:\n   7 |   api-key: test_api_key\n   8 | timeout: 10s\n   9 | ",
		},
		{
			desc: "missing required field",
			in: `
			kind: source
			name: my-http-instance
			baseUrl: http://test_server/
			`,
			err: "error unmarshaling source: missing 'type' field or it is not a string",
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

func TestRunRequestSanitizesErrorBodyByDefault(t *testing.T) {
	server := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		w.WriteHeader(nethttp.StatusBadRequest)
		_, _ = w.Write([]byte("sensitive details"))
	}))
	defer server.Close()

	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)

	sourceConfig := Config{
		Name:                 "test-http",
		Type:                 SourceType,
		BaseURL:              server.URL,
		Timeout:              "30s",
		AllowPrivateNetworks: true,
	}
	initialized, err := sourceConfig.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}
	source := initialized.(*Source)

	req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}

	_, err = source.RunRequest(ctx, req)
	if err == nil {
		t.Fatalf("expected error for non-2xx response")
	}
	if strings.Contains(err.Error(), "sensitive details") {
		t.Fatalf("expected sanitized error message, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "unexpected status code: 400") {
		t.Fatalf("expected status code in error message, got %q", err.Error())
	}
}

func TestRunRequestIncludesErrorBodyWhenEnabled(t *testing.T) {
	server := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		w.WriteHeader(nethttp.StatusInternalServerError)
		_, _ = w.Write([]byte("sensitive details"))
	}))
	defer server.Close()

	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)

	sourceConfig := Config{
		Name:                 "test-http",
		Type:                 SourceType,
		BaseURL:              server.URL,
		Timeout:              "30s",
		ReturnFullError:      true,
		AllowPrivateNetworks: true,
	}
	initialized, err := sourceConfig.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}
	source := initialized.(*Source)

	req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}

	_, err = source.RunRequest(ctx, req)
	if err == nil {
		t.Fatalf("expected error for non-2xx response")
	}
	if !strings.Contains(err.Error(), "response body: sensitive details") {
		t.Fatalf("expected response body in error message, got %q", err.Error())
	}
}

func TestSanitizeURL(t *testing.T) {
	tcs := []struct {
		desc string
		in   string
		want string
	}{
		{
			desc: "strips query parameters",
			in:   "https://api.example.com/v1/items?api_key=super-secret&limit=10",
			want: "https://api.example.com/v1/items",
		},
		{
			desc: "strips userinfo, query parameters, and fragment",
			in:   "https://admin:top-secret@api.example.com:8443/v1/items?api_key=super-secret#frag-secret",
			want: "https://api.example.com:8443/v1/items",
		},
		{
			desc: "strips username-only userinfo and trailing question mark",
			in:   "https://token-user@api.example.com/v1?",
			want: "https://api.example.com/v1",
		},
		{
			desc: "preserves clean URL",
			in:   "https://api.example.com/v1/items",
			want: "https://api.example.com/v1/items",
		},
		{
			desc: "fails closed on unparseable URL",
			in:   "http://admin:top-secret@example.com\x7f/v1?api_key=super-secret",
			want: "<redacted>",
		},
		{
			desc: "fails closed on opaque URL with embedded credentials",
			in:   "http:admin:top-secret@example.com?api_key=super-secret",
			want: "<redacted>",
		},
		{
			desc: "fails closed on schemeless credential string parsed as opaque",
			in:   "admin:top-secret@example.com/v1?api_key=super-secret",
			want: "<redacted>",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := sanitizeURL(tc.in)
			if got != tc.want {
				t.Fatalf("sanitizeURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSanitizeRequestError(t *testing.T) {
	t.Run("nil error returns nil", func(t *testing.T) {
		if got := sanitizeRequestError(nil); got != nil {
			t.Fatalf("expected nil, got %v", got)
		}
	})

	t.Run("non-url error returned unchanged", func(t *testing.T) {
		orig := errors.New("plain error")
		if got := sanitizeRequestError(orig); !errors.Is(got, orig) {
			t.Fatalf("expected original error, got %v", got)
		}
	})

	t.Run("redacts direct url.Error and preserves wrapped sentinel", func(t *testing.T) {
		orig := &url.Error{
			Op:  "Get",
			URL: "https://admin:top-secret@api.example.com/v1/data?api_key=super-secret#frag",
			Err: context.DeadlineExceeded,
		}
		got := sanitizeRequestError(orig)
		if !errors.Is(got, context.DeadlineExceeded) {
			t.Fatalf("expected errors.Is(DeadlineExceeded) to be true, got %v", got)
		}
		var urlErr *url.Error
		if !errors.As(got, &urlErr) {
			t.Fatalf("expected errors.As(*url.Error) to be true, got %T", got)
		}
		if urlErr.URL != "https://api.example.com/v1/data" {
			t.Fatalf("expected sanitized urlErr.URL, got %q", urlErr.URL)
		}
		for _, secret := range []string{"admin", "top-secret", "api_key", "super-secret", "frag"} {
			if strings.Contains(got.Error(), secret) {
				t.Fatalf("expected %q to be redacted from %q", secret, got.Error())
			}
		}
	})

	t.Run("redacts wrapped and nested url.Error", func(t *testing.T) {
		inner := &url.Error{
			Op:  "Get",
			URL: "https://proxyuser:proxypass@proxy.example.com/hop?token=inner-secret",
			Err: errors.New("connection refused"),
		}
		outer := fmt.Errorf("request failed: %w", &url.Error{
			Op:  "Post",
			URL: "https://user:outerpass@api.example.com/v1/run?api_key=outer-secret",
			Err: inner,
		})

		got := sanitizeRequestError(outer)
		gotStr := got.Error()
		for _, secret := range []string{"proxyuser", "proxypass", "inner-secret", "user", "outerpass", "outer-secret"} {
			if strings.Contains(gotStr, secret) {
				t.Fatalf("expected %q to be redacted from %q", secret, gotStr)
			}
		}
		if !strings.Contains(gotStr, "https://api.example.com/v1/run") || !strings.Contains(gotStr, "https://proxy.example.com/hop") {
			t.Fatalf("expected sanitized URLs to be preserved in %q", gotStr)
		}
	})
}

func TestRunRequestRedactsTransportErrorURL(t *testing.T) {
	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)

	for _, returnFullError := range []bool{false, true} {
		t.Run(fmt.Sprintf("connection refused returnFullError=%t", returnFullError), func(t *testing.T) {
			// Reserve an ephemeral port and close it immediately so dialing fails reliably.
			closedServer := httptest.NewServer(nethttp.NewServeMux())
			closedAddr := closedServer.Listener.Addr().String()
			closedServer.Close()

			sourceConfig := Config{
				Name:                 "test-http",
				Type:                 SourceType,
				BaseURL:              "http://" + closedAddr,
				Timeout:              "5s",
				ReturnFullError:      returnFullError,
				AllowPrivateNetworks: true,
			}
			initialized, err := sourceConfig.Initialize(ctx, nil)
			if err != nil {
				t.Fatalf("failed to initialize source: %v", err)
			}
			source := initialized.(*Source)

			rawURL := fmt.Sprintf("http://admin:top-secret-pass@%s/v1/data?api_key=super-secret-api-key&foo=bar#secret-frag", closedAddr)
			req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, rawURL, nil)
			if err != nil {
				t.Fatalf("failed to build request: %v", err)
			}

			_, err = source.RunRequest(ctx, req)
			if err == nil {
				t.Fatalf("expected transport error against closed listener")
			}

			errStr := err.Error()
			for _, secret := range []string{"admin", "top-secret-pass", "api_key", "super-secret-api-key", "foo=bar", "secret-frag"} {
				if strings.Contains(errStr, secret) {
					t.Fatalf("expected %q to be redacted from error %q", secret, errStr)
				}
			}
			wantSanitized := fmt.Sprintf("http://%s/v1/data", closedAddr)
			if !strings.Contains(errStr, wantSanitized) {
				t.Fatalf("expected sanitized URL %q in error %q", wantSanitized, errStr)
			}

			var urlErr *url.Error
			if !errors.As(err, &urlErr) {
				t.Fatalf("expected wrapped *url.Error, got %T", err)
			}
			if urlErr.URL != wantSanitized {
				t.Fatalf("expected sanitized urlErr.URL %q, got %q", wantSanitized, urlErr.URL)
			}
		})
	}

	t.Run("timeout redacts query params and preserves DeadlineExceeded", func(t *testing.T) {
		slowServer := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		}))
		defer slowServer.Close()

		sourceConfig := Config{
			Name:                 "test-http-timeout",
			Type:                 SourceType,
			BaseURL:              slowServer.URL,
			Timeout:              "50ms",
			AllowPrivateNetworks: true,
		}
		initialized, err := sourceConfig.Initialize(ctx, nil)
		if err != nil {
			t.Fatalf("failed to initialize source: %v", err)
		}
		source := initialized.(*Source)

		req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, slowServer.URL+"/slow?api_key=timeout-secret-key", nil)
		if err != nil {
			t.Fatalf("failed to build request: %v", err)
		}

		_, err = source.RunRequest(ctx, req)
		if err == nil {
			t.Fatalf("expected timeout error")
		}
		if strings.Contains(err.Error(), "timeout-secret-key") || strings.Contains(err.Error(), "api_key") {
			t.Fatalf("expected query params to be redacted from timeout error, got %q", err.Error())
		}
		if !strings.Contains(err.Error(), slowServer.URL+"/slow") {
			t.Fatalf("expected sanitized URL in timeout error, got %q", err.Error())
		}
		var urlErr *url.Error
		if !errors.As(err, &urlErr) || !urlErr.Timeout() {
			t.Fatalf("expected timeout *url.Error, got %v", err)
		}
	})

	t.Run("ssrf redirect block redacts redirect target credentials and query params", func(t *testing.T) {
		redirectServer := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			nethttp.Redirect(w, r, "http://redir-user:redir-pass@10.0.0.1/internal?token=redir-secret#frag", nethttp.StatusFound)
		}))
		defer redirectServer.Close()

		sourceConfig := Config{
			Name:                 "test-http-redirect",
			Type:                 SourceType,
			BaseURL:              redirectServer.URL,
			Timeout:              "5s",
			AllowPrivateNetworks: false,
			AllowedIPRanges:      []string{"127.0.0.1", "::1"},
		}
		initialized, err := sourceConfig.Initialize(ctx, nil)
		if err != nil {
			t.Fatalf("failed to initialize source: %v", err)
		}
		source := initialized.(*Source)

		req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, redirectServer.URL+"/start?api_key=init-secret", nil)
		if err != nil {
			t.Fatalf("failed to build request: %v", err)
		}

		_, err = source.RunRequest(ctx, req)
		if err == nil {
			t.Fatalf("expected SSRF redirect block error")
		}
		errStr := err.Error()
		for _, secret := range []string{"init-secret", "redir-user", "redir-pass", "redir-secret", "token=", "frag"} {
			if strings.Contains(errStr, secret) {
				t.Fatalf("expected %q to be redacted from redirect error %q", secret, errStr)
			}
		}
		if !strings.Contains(errStr, "http://10.0.0.1/internal") || !strings.Contains(errStr, "redirect to blocked IP") {
			t.Fatalf("expected sanitized redirect target and SSRF reason in error %q", errStr)
		}
	})
}

func TestInitializeRedactsBaseURLSecrets(t *testing.T) {
	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)

	t.Run("blocked internal IP redacts credentials and query params", func(t *testing.T) {
		cfg := Config{
			Name:                 "blocked-source",
			Type:                 SourceType,
			BaseURL:              "http://admin:top-secret@127.0.0.1:8080/api?api_key=init-secret",
			Timeout:              "5s",
			AllowPrivateNetworks: false,
		}
		_, err := cfg.Initialize(ctx, nil)
		if err == nil {
			t.Fatalf("expected blocked internal IP error")
		}
		errStr := err.Error()
		for _, secret := range []string{"admin", "top-secret", "init-secret", "api_key"} {
			if strings.Contains(errStr, secret) {
				t.Fatalf("expected %q to be redacted from %q", secret, errStr)
			}
		}
		if !strings.Contains(errStr, "http://127.0.0.1:8080/api") {
			t.Fatalf("expected sanitized BaseURL in %q", errStr)
		}
	})

	t.Run("invalid BaseURL fails closed without leaking credentials", func(t *testing.T) {
		cfg := Config{
			Name:    "invalid-source",
			Type:    SourceType,
			BaseURL: "http://admin:top-secret@example.com\x7f/api?api_key=init-secret",
			Timeout: "5s",
		}
		_, err := cfg.Initialize(ctx, nil)
		if err == nil {
			t.Fatalf("expected BaseURL parse error")
		}
		errStr := err.Error()
		for _, secret := range []string{"admin", "top-secret", "init-secret", "api_key"} {
			if strings.Contains(errStr, secret) {
				t.Fatalf("expected %q to be redacted from %q", secret, errStr)
			}
		}
		if !strings.Contains(errStr, "<redacted>") {
			t.Fatalf("expected fail-closed <redacted> placeholder in %q", errStr)
		}
	})
}

type mockResolver struct {
	lookupFunc func(ctx context.Context, host string) ([]string, error)
}

func (m *mockResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	return m.lookupFunc(ctx, host)
}

func mustParseCIDRs(t *testing.T, list []string) []*net.IPNet {
	t.Helper()
	nets, err := parseCIDRs(list)
	if err != nil {
		t.Fatalf("failed to parse CIDRs: %v", err)
	}
	return nets
}

func TestParseCIDRs(t *testing.T) {
	input := []string{
		"127.0.0.1",
		"10.0.0.0/8",
		"  ",
		"192.168.1.1",
	}
	nets, err := parseCIDRs(input)
	if err != nil {
		t.Fatalf("unexpected error parsing valid CIDRs: %v", err)
	}
	// Test invalid CIDR error reporting
	_, err = parseCIDRs([]string{"invalid-ip"})
	if err == nil {
		t.Error("expected error for invalid CIDR entry, got nil")
	}

	if len(nets) != 3 {
		t.Fatalf("expected 3 parsed networks, got %d", len(nets))
	}
	// Verify parsing contains correct ranges
	if !nets[0].Contains(net.ParseIP("127.0.0.1")) {
		t.Error("expected nets[0] to contain 127.0.0.1")
	}
	if !nets[1].Contains(net.ParseIP("10.1.2.3")) {
		t.Error("expected nets[1] to contain 10.1.2.3")
	}
	if !nets[2].Contains(net.ParseIP("192.168.1.1")) {
		t.Error("expected nets[2] to contain 192.168.1.1")
	}
}

func TestParseCIDRsSingleAndMappedIPs(t *testing.T) {
	tcs := []struct {
		desc         string
		entry        string
		wantCIDR     string
		wantMaskOnes int
		wantMaskBits int
		contains     []string
		excludes     []string
	}{
		{
			desc:         "IPv4 single address",
			entry:        "203.0.113.10",
			wantCIDR:     "203.0.113.10/32",
			wantMaskOnes: 32,
			wantMaskBits: 32,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10"},
			excludes:     []string{"203.0.113.11", "127.0.0.1", "::1", "::"},
		},
		{
			desc:         "IPv6 single address",
			entry:        "2001:db8::1",
			wantCIDR:     "2001:db8::1/128",
			wantMaskOnes: 128,
			wantMaskBits: 128,
			contains:     []string{"2001:db8::1"},
			excludes:     []string{"2001:db8::2", "::1", "127.0.0.1"},
		},
		{
			desc:         "IPv6 loopback single address",
			entry:        "::1",
			wantCIDR:     "::1/128",
			wantMaskOnes: 128,
			wantMaskBits: 128,
			contains:     []string{"::1"},
			excludes:     []string{"::", "::2", "127.0.0.1"},
		},
		{
			desc:         "IPv4-mapped IPv6 dotted single address",
			entry:        "::ffff:203.0.113.10",
			wantCIDR:     "203.0.113.10/32",
			wantMaskOnes: 32,
			wantMaskBits: 32,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10", "::ffff:cb00:710a"},
			excludes:     []string{"203.0.113.11", "127.0.0.1", "::ffff:127.0.0.1", "::1", "::", "::203.0.113.10"},
		},
		{
			desc:         "IPv4-mapped IPv6 hex single address",
			entry:        "::ffff:cb00:710a",
			wantCIDR:     "203.0.113.10/32",
			wantMaskOnes: 32,
			wantMaskBits: 32,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10"},
			excludes:     []string{"203.0.113.11", "127.0.0.1", "::1"},
		},
		{
			desc:         "IPv4-mapped IPv6 expanded single address",
			entry:        "0:0:0:0:0:FFFF:203.0.113.10",
			wantCIDR:     "203.0.113.10/32",
			wantMaskOnes: 32,
			wantMaskBits: 32,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10"},
			excludes:     []string{"203.0.113.11", "127.0.0.1", "::1"},
		},
		{
			desc:         "IPv4-mapped IPv6 explicit CIDR",
			entry:        "::ffff:203.0.113.0/120",
			wantCIDR:     "203.0.113.0/24",
			wantMaskOnes: 120,
			wantMaskBits: 128,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10", "203.0.113.255"},
			excludes:     []string{"203.0.114.1", "127.0.0.1", "::ffff:127.0.0.1", "::1", "::"},
		},
		{
			desc:         "IPv4-compatible IPv6 single address",
			entry:        "::203.0.113.10",
			wantCIDR:     "::cb00:710a/128",
			wantMaskOnes: 128,
			wantMaskBits: 128,
			contains:     []string{"::203.0.113.10"},
			excludes:     []string{"203.0.113.10", "::ffff:203.0.113.10", "::1", "127.0.0.1"},
		},
		{
			desc:         "IPv4-mapped IPv6 with surrounding whitespace",
			entry:        "  ::ffff:203.0.113.10  ",
			wantCIDR:     "203.0.113.10/32",
			wantMaskOnes: 32,
			wantMaskBits: 32,
			contains:     []string{"203.0.113.10", "::ffff:203.0.113.10"},
			excludes:     []string{"127.0.0.1", "::1"},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			nets, err := parseCIDRs([]string{tc.entry})
			if err != nil {
				t.Fatalf("parseCIDRs(%q) unexpected error: %v", tc.entry, err)
			}
			if len(nets) != 1 {
				t.Fatalf("parseCIDRs(%q) returned %d networks, want 1", tc.entry, len(nets))
			}
			got := nets[0]
			if got.String() != tc.wantCIDR {
				t.Errorf("parseCIDRs(%q) = %q, want %q", tc.entry, got.String(), tc.wantCIDR)
			}
			ones, bits := got.Mask.Size()
			if ones != tc.wantMaskOnes || bits != tc.wantMaskBits {
				t.Errorf("parseCIDRs(%q) mask size = %d/%d, want %d/%d", tc.entry, ones, bits, tc.wantMaskOnes, tc.wantMaskBits)
			}
			for _, addr := range tc.contains {
				ip := net.ParseIP(addr)
				if ip == nil {
					t.Fatalf("net.ParseIP(%q) returned nil", addr)
				}
				if !got.Contains(ip) {
					t.Errorf("expected %s (from %q) to contain %s", got, tc.entry, addr)
				}
			}
			for _, addr := range tc.excludes {
				ip := net.ParseIP(addr)
				if ip == nil {
					t.Fatalf("net.ParseIP(%q) returned nil", addr)
				}
				if got.Contains(ip) {
					t.Errorf("expected %s (from %q) not to contain %s", got, tc.entry, addr)
				}
			}
		})
	}
}

func TestSSRFGuard(t *testing.T) {
	guard := &SSRFGuard{
		AllowedRanges:        mustParseCIDRs(t, []string{"10.0.0.1"}),
		CustomBlocked:        mustParseCIDRs(t, []string{"192.168.1.1"}),
		AllowPrivateNetworks: false,
	}

	tcs := []struct {
		desc string
		ip   net.IP
		want bool // true if blocked
	}{
		{
			desc: "Public IP allowed",
			ip:   net.ParseIP("8.8.8.8"),
			want: false,
		},
		{
			desc: "Loopback IP blocked",
			ip:   net.ParseIP("127.0.0.1"),
			want: true,
		},
		{
			desc: "Private IP blocked",
			ip:   net.ParseIP("10.0.0.2"),
			want: true,
		},
		{
			desc: "Custom blocked IP blocked",
			ip:   net.ParseIP("192.168.1.1"),
			want: true,
		},
		{
			desc: "Custom allowed IP override allowed",
			ip:   net.ParseIP("10.0.0.1"),
			want: false,
		},
		{
			desc: "CGNAT shared address space blocked",
			ip:   net.ParseIP("100.64.0.1"),
			want: true,
		},
		{
			desc: "CGNAT shared address space upper bound blocked",
			ip:   net.ParseIP("100.127.255.255"),
			want: true,
		},
		{
			desc: "IP just below CGNAT range allowed",
			ip:   net.ParseIP("100.63.255.255"),
			want: false,
		},
		{
			desc: "IP just above CGNAT range allowed",
			ip:   net.ParseIP("100.128.0.0"),
			want: false,
		},
		{
			desc: "IETF protocol assignment range blocked",
			ip:   net.ParseIP("192.0.0.1"),
			want: true,
		},
		{
			desc: "IETF protocol assignment range upper bound blocked",
			ip:   net.ParseIP("192.0.0.255"),
			want: true,
		},
		{
			desc: "IP just below IETF protocol assignment range allowed",
			ip:   net.ParseIP("191.255.255.255"),
			want: false,
		},
		{
			desc: "IP just above IETF protocol assignment range allowed",
			ip:   net.ParseIP("192.0.1.0"),
			want: false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := guard.IsIPBlocked(tc.ip)
			if got != tc.want {
				t.Errorf("IsIPBlocked(%s) = %v, want %v", tc.ip, got, tc.want)
			}
		})
	}

	// Test with AllowPrivateNetworks = true
	guardPrivate := &SSRFGuard{
		AllowedRanges:        mustParseCIDRs(t, []string{"10.0.0.1"}),
		CustomBlocked:        mustParseCIDRs(t, []string{"192.168.1.1"}),
		AllowPrivateNetworks: true,
	}
	if guardPrivate.IsIPBlocked(net.ParseIP("127.0.0.1")) {
		t.Error("expected loopback to be allowed when AllowPrivateNetworks is true")
	}
	if guardPrivate.IsIPBlocked(net.ParseIP("10.0.0.2")) {
		t.Error("expected private IP to be allowed when AllowPrivateNetworks is true")
	}
	if !guardPrivate.IsIPBlocked(net.ParseIP("192.168.1.1")) {
		t.Error("expected custom blocked IP to remain blocked when AllowPrivateNetworks is true")
	}
	if guardPrivate.IsIPBlocked(net.ParseIP("100.64.0.1")) {
		t.Error("expected CGNAT IP to be allowed when AllowPrivateNetworks is true")
	}
	if guardPrivate.IsIPBlocked(net.ParseIP("192.0.0.1")) {
		t.Error("expected IETF protocol assignment IP to be allowed when AllowPrivateNetworks is true")
	}

	// Test that an explicit allowedIpRanges override lets a CGNAT IP through,
	// preserving the whitelist precedence over the default CGNAT block.
	guardAllowCGNAT := &SSRFGuard{
		AllowedRanges:        mustParseCIDRs(t, []string{"100.64.0.0/10"}),
		AllowPrivateNetworks: false,
	}
	if guardAllowCGNAT.IsIPBlocked(net.ParseIP("100.64.0.1")) {
		t.Error("expected CGNAT IP to be allowed when explicitly whitelisted via AllowedRanges")
	}

	// Test that an explicit allowedIpRanges override lets an IETF protocol
	// assignment IP through, preserving the whitelist precedence over the
	// default block.
	guardAllowIPA := &SSRFGuard{
		AllowedRanges:        mustParseCIDRs(t, []string{"192.0.0.0/24"}),
		AllowPrivateNetworks: false,
	}
	if guardAllowIPA.IsIPBlocked(net.ParseIP("192.0.0.1")) {
		t.Error("expected IETF protocol assignment IP to be allowed when explicitly whitelisted via AllowedRanges")
	}
}

func TestSSRFGuardIPv4MappedIPv6(t *testing.T) {
	type ipCheck struct {
		addr        string
		wantBlocked bool
	}

	tcs := []struct {
		desc                 string
		allowed              []string
		customBlocked        []string
		allowPrivateNetworks bool
		checks               []ipCheck
	}{
		{
			desc:          "single IPv4-mapped IPv6 in allowedIpRanges only matches target host",
			allowed:       []string{"::ffff:203.0.113.10"},
			customBlocked: []string{"203.0.113.0/24", "::1"},
			checks: []ipCheck{
				{addr: "203.0.113.10", wantBlocked: false},
				{addr: "::ffff:203.0.113.10", wantBlocked: false},
				{addr: "203.0.113.11", wantBlocked: true},
				{addr: "::ffff:203.0.113.11", wantBlocked: true},
				{addr: "::1", wantBlocked: true},
				{addr: "::", wantBlocked: true},
				{addr: "127.0.0.1", wantBlocked: true},
				{addr: "::ffff:127.0.0.1", wantBlocked: true},
			},
		},
		{
			desc:    "private IPv4-mapped IPv6 in allowedIpRanges keeps loopbacks and neighbors blocked",
			allowed: []string{"::ffff:10.0.0.5"},
			checks: []ipCheck{
				{addr: "10.0.0.5", wantBlocked: false},
				{addr: "::ffff:10.0.0.5", wantBlocked: false},
				{addr: "10.0.0.6", wantBlocked: true},
				{addr: "::1", wantBlocked: true},
				{addr: "127.0.0.1", wantBlocked: true},
			},
		},
		{
			desc:          "single IPv4-mapped IPv6 in customBlockedIpRanges blocks IPv4 and mapped form",
			customBlocked: []string{"::ffff:203.0.113.10"},
			checks: []ipCheck{
				{addr: "203.0.113.10", wantBlocked: true},
				{addr: "::ffff:203.0.113.10", wantBlocked: true},
				{addr: "203.0.113.11", wantBlocked: false},
				{addr: "::1", wantBlocked: true},
				{addr: "127.0.0.1", wantBlocked: true},
			},
		},
		{
			desc:                 "single IPv4-mapped IPv6 in customBlockedIpRanges does not block ::1 when private networks allowed",
			customBlocked:        []string{"::ffff:203.0.113.10"},
			allowPrivateNetworks: true,
			checks: []ipCheck{
				{addr: "203.0.113.10", wantBlocked: true},
				{addr: "::ffff:203.0.113.10", wantBlocked: true},
				{addr: "::1", wantBlocked: false},
				{addr: "127.0.0.1", wantBlocked: false},
			},
		},
		{
			desc:          "explicit IPv4-mapped IPv6 CIDR in allowedIpRanges matches subnet only",
			allowed:       []string{"::ffff:203.0.113.0/120"},
			customBlocked: []string{"203.0.113.0/24", "::1"},
			checks: []ipCheck{
				{addr: "203.0.113.10", wantBlocked: false},
				{addr: "::ffff:203.0.113.10", wantBlocked: false},
				{addr: "::1", wantBlocked: true},
				{addr: "127.0.0.1", wantBlocked: true},
			},
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			guard := &SSRFGuard{
				AllowedRanges:        mustParseCIDRs(t, tc.allowed),
				CustomBlocked:        mustParseCIDRs(t, tc.customBlocked),
				AllowPrivateNetworks: tc.allowPrivateNetworks,
			}
			for _, check := range tc.checks {
				ip := net.ParseIP(check.addr)
				if ip == nil {
					t.Fatalf("net.ParseIP(%q) returned nil", check.addr)
				}
				if got := guard.IsIPBlocked(ip); got != check.wantBlocked {
					t.Errorf("IsIPBlocked(%q) = %v, want %v", check.addr, got, check.wantBlocked)
				}
			}
		})
	}
}

func TestSecureDialContextAndCheckRedirect(t *testing.T) {
	// Setup mock resolver that points:
	// safe.example.com -> 8.8.8.8
	// unsafe.example.com -> 127.0.0.1
	// rebind.example.com -> 127.0.0.1, 8.8.8.8
	mockRes := &mockResolver{
		lookupFunc: func(ctx context.Context, host string) ([]string, error) {
			switch host {
			case "safe.example.com":
				return []string{"8.8.8.8"}, nil
			case "unsafe.example.com":
				return []string{"127.0.0.1"}, nil
			case "rebind.example.com":
				return []string{"127.0.0.1", "8.8.8.8"}, nil
			default:
				return []string{"127.0.0.1"}, nil
			}
		},
	}

	config := Config{
		CustomBlockedIPRanges: []string{"192.168.1.1"},
		AllowedIPRanges:       []string{"10.0.0.1"},
		AllowPrivateNetworks:  false,
	}

	guard := &SSRFGuard{
		AllowPrivateNetworks: config.AllowPrivateNetworks,
		AllowedRanges:        mustParseCIDRs(t, config.AllowedIPRanges),
		CustomBlocked:        mustParseCIDRs(t, config.CustomBlockedIPRanges),
		Resolver:             mockRes,
	}

	// 1. Unsafe host should fail early in CheckRedirect
	tr := &nethttp.Transport{}
	client, err := createHTTPClient(5*time.Second, tr, guard, mockRes)
	if err != nil {
		t.Fatalf("failed to create secure HTTP client: %v", err)
	}

	req, _ := nethttp.NewRequest("GET", "http://unsafe.example.com/some-path", nil)
	viaReq, _ := nethttp.NewRequest("GET", "http://safe.example.com/original-path", nil)
	err = client.CheckRedirect(req, []*nethttp.Request{viaReq})
	if err == nil {
		t.Error("expected CheckRedirect to fail for unsafe.example.com")
	} else if !strings.Contains(err.Error(), "redirect host unsafe.example.com resolves to blocked IP") {
		t.Errorf("unexpected error message: %v", err)
	}

	// 2. Safe host should pass CheckRedirect
	reqSafe, _ := nethttp.NewRequest("GET", "http://safe.example.com/some-path", nil)
	err = client.CheckRedirect(reqSafe, []*nethttp.Request{viaReq})
	if err != nil {
		t.Errorf("expected CheckRedirect to pass for safe.example.com, got: %v", err)
	}

	// 3. Rebinding host check (with multiple IPs)
	// It has one unsafe IP (127.0.0.1) and one safe IP (8.8.8.8).
	// Under secure design, if any IP is unsafe, it must be denied.
	reqRebind, _ := nethttp.NewRequest("GET", "http://rebind.example.com/some-path", nil)
	err = client.CheckRedirect(reqRebind, []*nethttp.Request{viaReq})
	if err == nil {
		t.Error("expected CheckRedirect to fail for rebind.example.com (since 127.0.0.1 is blocked)")
	}

	// 4. Test DialContext on dialer via raw IP connection
	dialFn := tr.DialContext
	if dialFn == nil {
		t.Fatal("expected DialContext to be configured on Transport")
	}

	// Dialing unsafe loopback IP directly should fail at TCP connection hook layer
	ctx := context.Background()
	_, err = dialFn(ctx, "tcp", "127.0.0.1:80")
	if err == nil {
		t.Error("expected dial to fail for loopback IP 127.0.0.1")
	} else if !strings.Contains(err.Error(), "denied") && !strings.Contains(err.Error(), "blocked") {
		t.Errorf("unexpected dial error: %v", err)
	}
}

func TestRedirectLoopbackIntegration(t *testing.T) {
	// Create a redirect server that redirects to a private IP (10.0.0.1)
	redirectServer := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		nethttp.Redirect(w, r, "http://10.0.0.1/", nethttp.StatusMovedPermanently)
	}))
	defer redirectServer.Close()

	// 1. With SSRF protection enabled (default), redirecting to private IP must fail.
	// We allow 127.0.0.1 and ::1 in AllowedIPRanges so the initial connection to the local redirect server succeeds.
	guardDefault := &SSRFGuard{
		AllowPrivateNetworks: false,
		AllowedRanges:        mustParseCIDRs(t, []string{"127.0.0.1", "::1"}),
	}
	trDefault := &nethttp.Transport{}
	clientDefault, err := createHTTPClient(5*time.Second, trDefault, guardDefault, nil)
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	_, err = clientDefault.Get(redirectServer.URL)
	if err == nil {
		t.Error("expected request to fail due to redirect SSRF protection")
	} else if !strings.Contains(err.Error(), "redirect to blocked IP") {
		t.Errorf("expected SSRF blocked message, got error: %v", err)
	}

	// 2. With SSRF protection bypass (AllowPrivateNetworks = true), it should follow the redirect
	// (it will fail to connect to 10.0.0.1, but the redirect itself should be followed).
	guardBypass := &SSRFGuard{
		AllowPrivateNetworks: true,
		AllowedRanges:        mustParseCIDRs(t, []string{"127.0.0.1", "::1"}),
	}
	trBypass := &nethttp.Transport{}
	clientBypass, err := createHTTPClient(5*time.Second, trBypass, guardBypass, nil)
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}

	_, err = clientBypass.Get(redirectServer.URL)
	if err == nil {
		t.Fatal("expected request to fail connecting to 10.0.0.1")
	}
	// The error should be a connection/dial error to 10.0.0.1, not a redirect blocked error!
	if strings.Contains(err.Error(), "SSRF mitigation: redirect") {
		t.Errorf("unexpected redirect block error: %v", err)
	}
}
