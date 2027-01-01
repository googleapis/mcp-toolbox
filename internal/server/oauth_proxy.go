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

package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/sources"
)

// defaultOAuthResponseTypesSupported, defaultOAuthGrantTypesSupported, and
// defaultOAuthCodeChallengeMethodsSupported are the OAuth capabilities
// advertised for a source implementing sources.OAuthProxySource that does
// not also implement sources.OAuthProxyCapabilities.
var (
	defaultOAuthResponseTypesSupported        = []string{"code"}
	defaultOAuthGrantTypesSupported           = []string{"authorization_code", "refresh_token"}
	defaultOAuthCodeChallengeMethodsSupported = []string{"S256"}
)

// oauthAuthorizationServerMetadata is a minimal RFC 8414 OAuth 2.0
// Authorization Server Metadata document. Only the fields a standard
// Authorization Code + PKCE client needs are populated.
type oauthAuthorizationServerMetadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	ResponseTypesSupported        []string `json:"response_types_supported"`
	GrantTypesSupported           []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
}

// collectOAuthProxySources returns every configured source that implements
// sources.OAuthProxySource and has client-side OAuth enabled, keyed by
// source name.
func collectOAuthProxySources(sourcesMap map[string]sources.Source) map[string]sources.OAuthProxySource {
	matches := make(map[string]sources.OAuthProxySource)
	for name, src := range sourcesMap {
		proxySrc, ok := src.(sources.OAuthProxySource)
		if !ok || !proxySrc.ClientOAuthEnabled() {
			continue
		}
		matches[name] = proxySrc
	}
	return matches
}

// resolveOAuthProxyBaseURL validates and normalizes an explicit --toolbox-url
// for OAuth discovery metadata. Only the scheme and host are kept because OAuth
// proxy routes are always mounted at the server root (/oauth-proxy/...), even
// when --toolbox-url includes an MCP resource path such as /mcp. Relative paths
// accepted by PRM parsing fall back to validated request headers at request time.
func resolveOAuthProxyBaseURL(toolboxURL string) (string, error) {
	if toolboxURL == "" {
		return "", nil
	}
	u, err := url.Parse(toolboxURL)
	if err != nil {
		return "", fmt.Errorf("oauth proxy: invalid toolbox-url %q: %w", toolboxURL, err)
	}
	if u.Scheme == "" && u.Host == "" {
		return "", nil
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("oauth proxy: invalid toolbox-url %q: must use http or https scheme with host", toolboxURL)
	}
	return u.Scheme + "://" + u.Host, nil
}

// mountOAuthProxyRoutes registers OAuth discovery and token proxy endpoints
// (see sources.OAuthProxySource) on r for every configured source that
// needs them, namespaced by source name so any number of such sources can
// coexist on the same toolbox instance:
//
//	GET  /.well-known/oauth-authorization-server/oauth-proxy/{sourceName}
//	POST /oauth-proxy/{sourceName}/token
//
// The discovery route follows RFC 8414 section 3.1: because the issuer
// identifier ("<toolbox>/oauth-proxy/{sourceName}") contains a path
// component, the well-known segment is inserted between the host and that
// path, not appended after it.
//
// It is a no-op — zero added routes, zero behavior change — when no
// configured source needs it.
func mountOAuthProxyRoutes(ctx context.Context, r chi.Router, sourcesMap map[string]sources.Source, caCertFile, toolboxURL string, logger log.Logger) error {
	matches := collectOAuthProxySources(sourcesMap)
	if len(matches) == 0 {
		return nil
	}

	fixedBaseURL, err := resolveOAuthProxyBaseURL(toolboxURL)
	if err != nil {
		return err
	}
	if fixedBaseURL == "" {
		logger.WarnContext(ctx, "OAuth proxy is enabled without an absolute --toolbox-url; discovery metadata will derive base URLs from validated request Host and TLS headers.")
	}

	httpClient, err := newOAuthProxyHTTPClient(caCertFile)
	if err != nil {
		return fmt.Errorf("failed to configure HTTP client for OAuth proxy: %w", err)
	}

	// Sort names so route registration (and log output) is deterministic.
	names := make([]string, 0, len(matches))
	for name := range matches {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		src := matches[name]

		authEndpoint := src.OAuthAuthorizationEndpoint()
		tokenEndpoint := src.OAuthTokenEndpoint()
		if authEndpoint == "" || tokenEndpoint == "" {
			return fmt.Errorf("oauth proxy: source %q has client-side OAuth enabled but returned an empty authorization or token endpoint", name)
		}

		capabilities := oauthCapabilitiesFor(src)
		base := "/oauth-proxy/" + name

		logger.InfoContext(ctx, fmt.Sprintf(
			"OAuth discovery/token proxy enabled for source %q at %s: proxying authorization endpoint %s "+
				"and token endpoint %s so browser-based MCP clients can complete OAuth without hitting CORS.",
			name, base, authEndpoint, tokenEndpoint))

		r.Get("/.well-known/oauth-authorization-server"+base, func(w http.ResponseWriter, req *http.Request) {
			oauthDiscoveryHandler(w, req, base, authEndpoint, fixedBaseURL, capabilities)
		})

		r.Post(base+"/token", func(w http.ResponseWriter, req *http.Request) {
			oauthTokenProxyHandler(w, req, tokenEndpoint, httpClient, logger)
		})
	}

	return nil
}

// oauthCapabilities holds the OAuth capabilities to advertise for one
// source's proxied discovery document.
type oauthCapabilities struct {
	responseTypesSupported        []string
	grantTypesSupported           []string
	codeChallengeMethodsSupported []string
}

// oauthCapabilitiesFor returns src's advertised OAuth capabilities: the
// defaults, unless src also implements sources.OAuthProxyCapabilities, in
// which case its values are used instead.
func oauthCapabilitiesFor(src sources.OAuthProxySource) oauthCapabilities {
	caps := oauthCapabilities{
		responseTypesSupported:        defaultOAuthResponseTypesSupported,
		grantTypesSupported:           defaultOAuthGrantTypesSupported,
		codeChallengeMethodsSupported: defaultOAuthCodeChallengeMethodsSupported,
	}
	if custom, ok := src.(sources.OAuthProxyCapabilities); ok {
		caps.responseTypesSupported = custom.OAuthResponseTypesSupported()
		caps.grantTypesSupported = custom.OAuthGrantTypesSupported()
		caps.codeChallengeMethodsSupported = custom.OAuthCodeChallengeMethodsSupported()
	}
	return caps
}

// requestBaseURL reconstructs the scheme+host the client used to reach this
// toolbox instance when --toolbox-url is unset. Only "http" and "https"
// values in X-Forwarded-Proto are accepted (never downgrading active TLS
// connections), and req.Host is validated against authority/path injection.
func requestBaseURL(req *http.Request) (string, error) {
	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	if rawProto := req.Header.Get("X-Forwarded-Proto"); rawProto != "" {
		proto, _, _ := strings.Cut(rawProto, ",")
		proto = strings.TrimSpace(proto)
		if strings.EqualFold(proto, "https") {
			scheme = "https"
		} else if strings.EqualFold(proto, "http") && req.TLS == nil {
			scheme = "http"
		}
	}
	if req.Host == "" || strings.ContainsAny(req.Host, " \t\r\n/?#@\\") {
		return "", errors.New("invalid Host header")
	}
	parsed, err := url.Parse("http://" + req.Host)
	if err != nil || parsed.Host != req.Host || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("invalid Host header")
	}
	return fmt.Sprintf("%s://%s", scheme, req.Host), nil
}

// oauthDiscoveryHandler serves an OAuth Authorization Server Metadata
// document for one source's proxy, mounted at routeBase (e.g.
// "/oauth-proxy/looker"). authorizationEndpoint points directly at the
// authorization server, since the initial redirect there happens via
// top-level browser navigation and is not subject to CORS. token_endpoint
// deliberately points back at THIS toolbox instance's own proxy under
// routeBase (not at the authorization server's real token endpoint
// directly), so that any standard OAuth or MCP client that reads this
// document and then POSTs its token exchange to the advertised
// token_endpoint is routed through the CORS-safe proxy automatically,
// rather than hitting the authorization server's CORS-less token endpoint
// directly and failing.
func oauthDiscoveryHandler(w http.ResponseWriter, req *http.Request, routeBase, authorizationEndpoint, fixedBaseURL string, capabilities oauthCapabilities) {
	toolboxBaseURL := fixedBaseURL
	if toolboxBaseURL == "" {
		var err error
		toolboxBaseURL, err = requestBaseURL(req)
		if err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid Host header")
			return
		}
	}
	metadata := oauthAuthorizationServerMetadata{
		Issuer:                        toolboxBaseURL + routeBase,
		AuthorizationEndpoint:         authorizationEndpoint,
		TokenEndpoint:                 toolboxBaseURL + routeBase + "/token",
		ResponseTypesSupported:        capabilities.responseTypesSupported,
		GrantTypesSupported:           capabilities.grantTypesSupported,
		CodeChallengeMethodsSupported: capabilities.codeChallengeMethodsSupported,
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(metadata)
}

const (
	// maxTokenRequestBodySize bounds the token request body read from the
	// (unauthenticated) caller. Token requests are a few hundred bytes.
	maxTokenRequestBodySize = 64 << 10
	// maxTokenResponseBodySize bounds the response relayed back from the
	// authorization server.
	maxTokenResponseBodySize = 1 << 20
)

// setTokenResponseHeaders sets the headers RFC 6749 section 5.1 requires on
// every token endpoint response so no intermediary caches tokens, and hardens
// browser rendering against MIME sniffing and active HTML/script execution.
func setTokenResponseHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func hasMediaType(raw string, allowed ...string) bool {
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return false
	}
	for _, want := range allowed {
		if strings.EqualFold(mediaType, want) {
			return true
		}
	}
	return false
}

// writeOAuthError writes an RFC 6749 section 5.2 style JSON error. It does
// not use http.Error, which would overwrite Content-Type with text/plain.
func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	setTokenResponseHeaders(w)
	w.WriteHeader(status)
	body := map[string]string{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	_ = json.NewEncoder(w).Encode(body)
}

// oauthTokenProxyHandler relays a token request to tokenEndpoint (the
// authorization server's real token endpoint) server-side, where CORS does
// not apply, and relays JSON responses back to the caller.
//
// Only application/x-www-form-urlencoded (RFC 6749 section 4.1.3) and
// application/json request bodies are accepted, and non-JSON upstream
// responses are rejected to avoid relaying active HTML or SVG payloads.
// Request and response sizes are bounded, and redirects from the upstream
// are not followed.
func oauthTokenProxyHandler(w http.ResponseWriter, req *http.Request, tokenEndpoint string, httpClient *http.Client, logger log.Logger) {
	contentType := req.Header.Get("Content-Type")
	if contentType == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "missing Content-Type header")
		return
	}
	if !hasMediaType(contentType, "application/x-www-form-urlencoded", "application/json") {
		writeOAuthError(w, http.StatusUnsupportedMediaType, "invalid_request", "Content-Type must be application/x-www-form-urlencoded or application/json")
		return
	}

	req.Body = http.MaxBytesReader(w, req.Body, maxTokenRequestBodySize)
	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeOAuthError(w, http.StatusRequestEntityTooLarge, "invalid_request", "request body too large")
			return
		}
		logger.ErrorContext(req.Context(), fmt.Sprintf("oauth proxy: failed to read token request body: %v", err))
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "failed to read request body")
		return
	}

	logger.DebugContext(req.Context(), fmt.Sprintf(
		"oauth proxy: forwarding token request to %s, content-type=%q, body_len=%d",
		tokenEndpoint, contentType, len(bodyBytes)))

	proxyReq, err := http.NewRequestWithContext(req.Context(), http.MethodPost, tokenEndpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		logger.ErrorContext(req.Context(), fmt.Sprintf("oauth proxy: failed to build proxy request: %v", err))
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	proxyReq.Header.Set("Content-Type", contentType)
	proxyReq.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(proxyReq)
	if err != nil {
		logger.ErrorContext(req.Context(), fmt.Sprintf("oauth proxy: token request to authorization server failed: %v", err))
		writeOAuthError(w, http.StatusBadGateway, "server_error", "failed to contact authorization server token endpoint")
		return
	}
	defer resp.Body.Close()

	ct := resp.Header.Get("Content-Type")
	isRedirect := resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest
	if !isRedirect && ct != "" && !hasMediaType(ct, "application/json") {
		logger.WarnContext(req.Context(), fmt.Sprintf("oauth proxy: rejected non-JSON token response content-type %q", ct))
		writeOAuthError(w, http.StatusBadGateway, "server_error", "authorization server returned non-JSON response")
		return
	}

	setTokenResponseHeaders(w)
	w.WriteHeader(resp.StatusCode)
	if isRedirect && !hasMediaType(ct, "application/json") {
		return
	}
	if _, err := io.Copy(w, io.LimitReader(resp.Body, maxTokenResponseBodySize)); err != nil {
		logger.ErrorContext(req.Context(), fmt.Sprintf("oauth proxy: failed to copy token response: %v", err))
	}
}

// newOAuthProxyHTTPClient constructs the HTTP client used to reach the
// authorization server's token endpoint from oauthTokenProxyHandler. It is
// shared across all sources' proxies on this toolbox instance.
//
// TLS verification is ALWAYS on. If caCertFile is empty, this returns a
// client using the system's default CA trust store. It only deviates from
// default verification when the operator explicitly opts in with
// --oauth-proxy-ca-cert-file, in which case that CA is *added* to the trust
// pool (never used to skip verification), for deployments where the
// authorization server's certificate is signed by a private/internal CA.
func newOAuthProxyHTTPClient(caCertFile string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	if caCertFile != "" {
		caCert, err := os.ReadFile(caCertFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read oauth-proxy-ca-cert-file %q: %w", caCertFile, err)
		}

		certPool, err := x509.SystemCertPool()
		if err != nil || certPool == nil {
			certPool = x509.NewCertPool()
		}
		if ok := certPool.AppendCertsFromPEM(caCert); !ok {
			return nil, fmt.Errorf("failed to parse PEM certificate(s) from oauth-proxy-ca-cert-file %q", caCertFile)
		}

		transport.TLSClientConfig = &tls.Config{
			RootCAs: certPool,
		}
	}

	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		// Never follow redirects: the token endpoint is a fixed, operator
		// configured URL, and following a redirect would forward the
		// request body (including the authorization code and client
		// secret) to a location the operator did not configure.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}
