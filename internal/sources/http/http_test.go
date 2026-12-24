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
		{
			desc: "Unspecified 0.0.0.0 blocked",
			ip:   net.ParseIP("0.0.0.0"),
			want: true,
		},
		{
			desc: "This-network 0.0.0.1 blocked",
			ip:   net.ParseIP("0.0.0.1"),
			want: true,
		},
		{
			desc: "This-network upper bound 0.255.255.255 blocked",
			ip:   net.ParseIP("0.255.255.255"),
			want: true,
		},
		{
			desc: "TEST-NET-1 192.0.2.1 blocked",
			ip:   net.ParseIP("192.0.2.1"),
			want: true,
		},
		{
			desc: "Benchmarking 198.18.0.1 blocked",
			ip:   net.ParseIP("198.18.0.1"),
			want: true,
		},
		{
			desc: "Benchmarking upper bound 198.19.255.255 blocked",
			ip:   net.ParseIP("198.19.255.255"),
			want: true,
		},
		{
			desc: "IP just below benchmarking range allowed",
			ip:   net.ParseIP("198.17.255.255"),
			want: false,
		},
		{
			desc: "IP just above benchmarking range allowed",
			ip:   net.ParseIP("198.20.0.0"),
			want: false,
		},
		{
			desc: "TEST-NET-2 198.51.100.1 blocked",
			ip:   net.ParseIP("198.51.100.1"),
			want: true,
		},
		{
			desc: "TEST-NET-3 203.0.113.1 blocked",
			ip:   net.ParseIP("203.0.113.1"),
			want: true,
		},
		{
			desc: "Reserved 240.0.0.1 blocked",
			ip:   net.ParseIP("240.0.0.1"),
			want: true,
		},
		{
			desc: "Limited broadcast 255.255.255.255 blocked",
			ip:   net.ParseIP("255.255.255.255"),
			want: true,
		},
		{
			desc: "IPv4-mapped IPv6 loopback blocked",
			ip:   net.ParseIP("::ffff:127.0.0.1"),
			want: true,
		},
		{
			desc: "IPv4-mapped IPv6 metadata blocked",
			ip:   net.ParseIP("::ffff:169.254.169.254"),
			want: true,
		},
		{
			desc: "IPv4-mapped IPv6 this-network blocked",
			ip:   net.ParseIP("::ffff:0.0.0.1"),
			want: true,
		},
		{
			desc: "IPv4-mapped IPv6 public allowed",
			ip:   net.ParseIP("::ffff:8.8.8.8"),
			want: false,
		},
		{
			desc: "IPv4-mapped IPv6 whitelisted via AllowedRanges allowed",
			ip:   net.ParseIP("::ffff:10.0.0.1"),
			want: false,
		},
		{
			desc: "IPv4-mapped IPv6 custom blocked",
			ip:   net.ParseIP("::ffff:192.168.1.1"),
			want: true,
		},
		{
			desc: "IPv4-compatible IPv6 metadata blocked",
			ip:   net.ParseIP("::169.254.169.254"),
			want: true,
		},
		{
			desc: "NAT64 well-known prefix metadata blocked",
			ip:   net.ParseIP("64:ff9b::a9fe:a9fe"),
			want: true,
		},
		{
			desc: "NAT64 local-use prefix metadata blocked",
			ip:   net.ParseIP("64:ff9b:1::a9fe:a9fe"),
			want: true,
		},
		{
			desc: "IPv6 discard prefix blocked",
			ip:   net.ParseIP("100::1"),
			want: true,
		},
		{
			desc: "Teredo prefix blocked",
			ip:   net.ParseIP("2001:0000:4136:e378:8000:63bf:3fff:fdd2"),
			want: true,
		},
		{
			desc: "IPv6 IETF protocol assignments 2001:2::1 blocked",
			ip:   net.ParseIP("2001:2::1"),
			want: true,
		},
		{
			desc: "IPv6 documentation prefix blocked",
			ip:   net.ParseIP("2001:db8::1"),
			want: true,
		},
		{
			desc: "6to4 metadata prefix blocked",
			ip:   net.ParseIP("2002:a9fe:a9fe::1"),
			want: true,
		},
		{
			desc: "IPv6 deprecated site-local blocked",
			ip:   net.ParseIP("fec0::1"),
			want: true,
		},
		{
			desc: "Public IPv6 global unicast allowed",
			ip:   net.ParseIP("2001:4860:4860::8888"),
			want: false,
		},
		{
			desc: "Nil IP blocked",
			ip:   nil,
			want: true,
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

	// Test that an explicit allowedIpRanges override lets a NAT64 prefix through.
	guardAllowNAT64 := &SSRFGuard{
		AllowedRanges:        mustParseCIDRs(t, []string{"64:ff9b::/96"}),
		AllowPrivateNetworks: false,
	}
	if guardAllowNAT64.IsIPBlocked(net.ParseIP("64:ff9b::a9fe:a9fe")) {
		t.Error("expected NAT64 IP to be allowed when explicitly whitelisted via AllowedRanges")
	}

	// Test zoned IPv6 parsing in parseIP blocks link-local addresses.
	if zonedIP := parseIP("fe80::1%eth0"); zonedIP == nil || !guard.IsIPBlocked(zonedIP) {
		t.Errorf("expected zoned link-local IPv6 fe80::1%%eth0 to parse and be blocked, got %v", zonedIP)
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

func TestCheckRedirectCrossOriginHeaderStripping(t *testing.T) {
	captureHeaders := func(ch chan<- nethttp.Header) nethttp.HandlerFunc {
		return func(w nethttp.ResponseWriter, r *nethttp.Request) {
			ch <- r.Header.Clone()
			w.WriteHeader(nethttp.StatusOK)
		}
	}

	t.Run("same-origin redirect preserves sensitive and custom headers", func(t *testing.T) {
		gotHeaders := make(chan nethttp.Header, 1)
		var serverURL string
		srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			if r.URL.Path == "/start" {
				nethttp.Redirect(w, r, serverURL+"/target", nethttp.StatusFound)
				return
			}
			captureHeaders(gotHeaders)(w, r)
		}))
		defer srv.Close()
		serverURL = srv.URL

		guard := &SSRFGuard{
			AllowedRanges: mustParseCIDRs(t, []string{"127.0.0.1", "::1"}),
		}
		client, err := createHTTPClient(5*time.Second, &nethttp.Transport{}, guard, nil)
		if err != nil {
			t.Fatalf("failed to create client: %v", err)
		}

		req, _ := nethttp.NewRequest(nethttp.MethodGet, srv.URL+"/start", nil)
		req.Header.Set("X-Api-Key", "secret-api-key")
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Cookie", "session=secret")
		req.Header.Set("X-Custom-Header", "custom-val")
		req.Header.Set("User-Agent", "mcp-toolbox-test/1.0")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Accept-Language", "en-US")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		resp.Body.Close()

		h := <-gotHeaders
		for k, want := range map[string]string{
			"X-Api-Key":       "secret-api-key",
			"Authorization":   "Bearer secret-token",
			"Cookie":          "session=secret",
			"X-Custom-Header": "custom-val",
			"User-Agent":      "mcp-toolbox-test/1.0",
			"Accept":          "application/json",
			"Accept-Encoding": "gzip",
			"Accept-Language": "en-US",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("header %s = %q, want %q", k, got, want)
			}
		}
	})

	t.Run("cross-origin redirect strips custom and auth headers while keeping safe negotiation headers", func(t *testing.T) {
		gotHeaders := make(chan nethttp.Header, 1)
		serverB := httptest.NewServer(captureHeaders(gotHeaders))
		defer serverB.Close()

		serverA := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			nethttp.Redirect(w, r, serverB.URL+"/target", nethttp.StatusFound)
		}))
		defer serverA.Close()

		guard := &SSRFGuard{
			AllowedRanges: mustParseCIDRs(t, []string{"127.0.0.1", "::1"}),
		}
		client, err := createHTTPClient(5*time.Second, &nethttp.Transport{}, guard, nil)
		if err != nil {
			t.Fatalf("failed to create client: %v", err)
		}

		req, _ := nethttp.NewRequest(nethttp.MethodGet, serverA.URL+"/start", nil)
		req.Header.Set("X-Api-Key", "secret-api-key")
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Cookie", "session=secret")
		req.Header.Set("X-Custom-Header", "custom-val")
		req.Header.Set("User-Agent", "mcp-toolbox-test/1.0")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Accept-Language", "en-US")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		resp.Body.Close()

		h := <-gotHeaders
		for _, stripped := range []string{"X-Api-Key", "Authorization", "Cookie", "X-Custom-Header"} {
			if got := h.Get(stripped); got != "" {
				t.Errorf("expected cross-origin header %s to be stripped, got %q", stripped, got)
			}
		}
		for k, want := range map[string]string{
			"User-Agent":      "mcp-toolbox-test/1.0",
			"Accept":          "application/json",
			"Accept-Encoding": "gzip",
			"Accept-Language": "en-US",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("expected negotiation header %s = %q, got %q", k, got, want)
			}
		}
	})

	t.Run("bounce redirect A -> B -> A does not re-attach stripped headers", func(t *testing.T) {
		gotHeaders := make(chan nethttp.Header, 1)
		var serverAURL string
		var serverBURL string

		serverB := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			nethttp.Redirect(w, r, serverAURL+"/final", nethttp.StatusFound)
		}))
		defer serverB.Close()
		serverBURL = serverB.URL

		serverA := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			if r.URL.Path == "/start" {
				nethttp.Redirect(w, r, serverBURL+"/hop", nethttp.StatusFound)
				return
			}
			captureHeaders(gotHeaders)(w, r)
		}))
		defer serverA.Close()
		serverAURL = serverA.URL

		guard := &SSRFGuard{
			AllowedRanges: mustParseCIDRs(t, []string{"127.0.0.1", "::1"}),
		}
		client, err := createHTTPClient(5*time.Second, &nethttp.Transport{}, guard, nil)
		if err != nil {
			t.Fatalf("failed to create client: %v", err)
		}

		req, _ := nethttp.NewRequest(nethttp.MethodGet, serverA.URL+"/start", nil)
		req.Header.Set("X-Api-Key", "secret-api-key")
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Cookie", "session=secret")
		req.Header.Set("User-Agent", "mcp-toolbox-test/1.0")

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		resp.Body.Close()

		h := <-gotHeaders
		for _, stripped := range []string{"X-Api-Key", "Authorization", "Cookie"} {
			if got := h.Get(stripped); got != "" {
				t.Errorf("expected bounced header %s to remain stripped, got %q", stripped, got)
			}
		}
		if got := h.Get("User-Agent"); got != "mcp-toolbox-test/1.0" {
			t.Errorf("expected User-Agent to be preserved, got %q", got)
		}
	})

	t.Run("CheckRedirect origin edge cases (default ports, scheme change, subdomain, IPv6)", func(t *testing.T) {
		mockRes := &mockResolver{
			lookupFunc: func(ctx context.Context, host string) ([]string, error) {
				return []string{"8.8.8.8"}, nil
			},
		}
		guard := &SSRFGuard{Resolver: mockRes}
		client, err := createHTTPClient(5*time.Second, &nethttp.Transport{}, guard, mockRes)
		if err != nil {
			t.Fatalf("failed to create client: %v", err)
		}

		newReqWithCreds := func(rawURL string) *nethttp.Request {
			r, _ := nethttp.NewRequest(nethttp.MethodGet, rawURL, nil)
			r.Header.Set("X-Api-Key", "secret")
			r.Header.Set("Authorization", "Bearer tok")
			r.Header.Set("Cookie", "c=1")
			r.Header.Set("User-Agent", "ua")
			return r
		}

		cases := []struct {
			name      string
			viaURLs   []string
			targetURL string
			wantStrip bool
		}{
			{
				name:      "implicit and explicit http default port 80 are same-origin",
				viaURLs:   []string{"http://safe.example.com/a"},
				targetURL: "http://safe.example.com:80/b",
				wantStrip: false,
			},
			{
				name:      "implicit and explicit https default port 443 are same-origin",
				viaURLs:   []string{"https://safe.example.com:443/a"},
				targetURL: "https://safe.example.com/b",
				wantStrip: false,
			},
			{
				name:      "case-insensitive host and scheme are same-origin",
				viaURLs:   []string{"HTTPS://Safe.Example.COM/a"},
				targetURL: "https://safe.example.com/b",
				wantStrip: false,
			},
			{
				name:      "scheme downgrade https to http is cross-origin",
				viaURLs:   []string{"https://safe.example.com/a"},
				targetURL: "http://safe.example.com/b",
				wantStrip: true,
			},
			{
				name:      "subdomain redirect is cross-origin",
				viaURLs:   []string{"http://safe.example.com/a"},
				targetURL: "http://sub.safe.example.com/b",
				wantStrip: true,
			},
			{
				name:      "IPv6 literal same port is same-origin",
				viaURLs:   []string{"http://[2001:4860:4860::8888]/a"},
				targetURL: "http://[2001:4860:4860::8888]:80/b",
				wantStrip: false,
			},
			{
				name:      "IPv6 literal port change is cross-origin",
				viaURLs:   []string{"http://[2001:4860:4860::8888]:80/a"},
				targetURL: "http://[2001:4860:4860::8888]:8080/b",
				wantStrip: true,
			},
			{
				name:      "multi-hop A -> B -> A -> A stays cross-origin tainted",
				viaURLs:   []string{"http://a.example.com/1", "http://b.example.com/2", "http://a.example.com/3"},
				targetURL: "http://a.example.com/4",
				wantStrip: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var via []*nethttp.Request
				for _, u := range tc.viaURLs {
					via = append(via, newReqWithCreds(u))
				}
				target := newReqWithCreds(tc.targetURL)
				if err := client.CheckRedirect(target, via); err != nil {
					t.Fatalf("unexpected CheckRedirect error: %v", err)
				}
				for _, k := range []string{"X-Api-Key", "Authorization", "Cookie"} {
					got := target.Header.Get(k)
					if tc.wantStrip && got != "" {
						t.Errorf("expected %s to be stripped, got %q", k, got)
					}
					if !tc.wantStrip && got == "" {
						t.Errorf("expected %s to be preserved, got empty", k)
					}
				}
				if got := target.Header.Get("User-Agent"); got != "ua" {
					t.Errorf("expected User-Agent to always be preserved, got %q", got)
				}
			})
		}
	})
}
