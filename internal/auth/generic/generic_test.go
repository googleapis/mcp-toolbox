// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package generic

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MicahParks/jwkset"
	"github.com/golang-jwt/jwt/v5"
	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

func generateRSAPrivateKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to create RSA private key: %v", err)
	}
	return key
}

func setupJWKSMockServer(t *testing.T, key *rsa.PrivateKey, keyID string) *httptest.Server {
	t.Helper()
	return setupJWKSMockServerWithIssuer(t, key, keyID, "https://example.com")
}

// setupJWKSMockServerWithIssuer serves an OIDC discovery document that
// advertises the given issuer, and a JWKS containing the public key of key.
func setupJWKSMockServerWithIssuer(t *testing.T, key *rsa.PrivateKey, keyID, issuer string) *httptest.Server {
	t.Helper()

	jwksHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"issuer":   issuer,
				"jwks_uri": "http://" + r.Host + "/jwks",
			})
			return
		}

		if r.URL.Path == "/jwks" {
			options := jwkset.JWKOptions{
				Metadata: jwkset.JWKMetadataOptions{
					KID: keyID,
				},
			}
			jwk, err := jwkset.NewJWKFromKey(key.Public(), options)
			if err != nil {
				t.Fatalf("failed to create JWK: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"keys": []jwkset.JWKMarshal{jwk.Marshal()},
			})
			return
		}

		http.NotFound(w, r)
	})

	return httptest.NewServer(jwksHandler)
}

func generateValidToken(t *testing.T, key *rsa.PrivateKey, keyID string, claims jwt.MapClaims) string {
	t.Helper()
	return generateTypedToken(t, key, keyID, "", claims)
}

// generateTypedToken returns an RS256-signed JWT. If typ is not empty, it
// overrides the default "JWT" value of the "typ" header.
func generateTypedToken(t *testing.T, key *rsa.PrivateKey, keyID, typ string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = keyID
	if typ != "" {
		token.Header["typ"] = typ
	}
	signedString, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}
	return signedString
}

func TestInitialize_Validation(t *testing.T) {
	key := generateRSAPrivateKey(t)
	mockOIDC := setupJWKSMockServer(t, key, "my-key-id")
	defer mockOIDC.Close()

	tests := []struct {
		name      string
		config    Config
		wantError bool
		errString string
	}{
		{
			name: "valid mcpEnabled true",
			config: Config{
				Name:                "generic-auth",
				Type:                "generic",
				Audience:            "my-audience",
				AuthorizationServer: mockOIDC.URL,
				McpEnabled:          true,
				ScopesRequired:      []string{"email"},
			},
			wantError: false,
		},
		{
			name: "valid mcpEnabled false",
			config: Config{
				Name:                "generic-auth",
				Type:                "generic",
				Audience:            "my-audience",
				AuthorizationServer: mockOIDC.URL,
				McpEnabled:          false,
			},
			wantError: false,
		},
		{
			name: "introspectionEndpoint disallowed with mcpEnabled false",
			config: Config{
				Name:                  "generic-auth",
				Type:                  "generic",
				Audience:              "my-audience",
				AuthorizationServer:   mockOIDC.URL,
				McpEnabled:            false,
				IntrospectionEndpoint: "http://example.com/introspect",
			},
			wantError: true,
			errString: "`introspectionEndpoint` is not allowed when `mcpEnabled` is false",
		},
		{
			name: "introspectionMethod disallowed with mcpEnabled false",
			config: Config{
				Name:                "generic-auth",
				Type:                "generic",
				Audience:            "my-audience",
				AuthorizationServer: mockOIDC.URL,
				McpEnabled:          false,
				IntrospectionMethod: "POST",
			},
			wantError: true,
			errString: "`introspectionMethod` is not allowed when `mcpEnabled` is false",
		},
		{
			name: "introspectionParamName disallowed with mcpEnabled false",
			config: Config{
				Name:                   "generic-auth",
				Type:                   "generic",
				Audience:               "my-audience",
				AuthorizationServer:    mockOIDC.URL,
				McpEnabled:             false,
				IntrospectionParamName: "token",
			},
			wantError: true,
			errString: "`introspectionParamName` is not allowed when `mcpEnabled` is false",
		},
		{
			name: "scopesRequired disallowed with mcpEnabled false",
			config: Config{
				Name:                "generic-auth",
				Type:                "generic",
				Audience:            "my-audience",
				AuthorizationServer: mockOIDC.URL,
				McpEnabled:          false,
				ScopesRequired:      []string{"email"},
			},
			wantError: true,
			errString: "`scopesRequired` is not allowed when `mcpEnabled` is false",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc, err := tc.config.Initialize()
			if closer, ok := svc.(interface{ Close() }); ok {
				defer closer.Close()
			}
			if (err != nil) != tc.wantError {
				t.Fatalf("Initialize() returned error: %v, wantError: %v", err, tc.wantError)
			}
			if tc.wantError && err != nil && !strings.Contains(err.Error(), tc.errString) {
				t.Errorf("expected error containing %q, got %v", tc.errString, err)
			}
		})
	}
}

func TestInitialize_JWKSUsesSecureHTTPClient(t *testing.T) {
	privateKey := generateRSAPrivateKey(t)
	keyID := "redirect-key-id"

	var targetHits atomic.Int32
	targetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		options := jwkset.JWKOptions{
			Metadata: jwkset.JWKMetadataOptions{
				KID: keyID,
			},
		}
		jwk, err := jwkset.NewJWKFromKey(privateKey.Public(), options)
		if err != nil {
			t.Fatalf("failed to create JWK: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []jwkset.JWKMarshal{jwk.Marshal()},
		})
	}))
	defer targetServer.Close()

	oidcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":   "https://example.com",
				"jwks_uri": "http://" + r.Host + "/jwks",
			})
			return
		}
		if r.URL.Path == "/jwks" {
			http.Redirect(w, r, targetServer.URL+"/jwks", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer oidcServer.Close()

	cfg := Config{
		Name:                "test-generic-auth",
		Type:                "generic",
		Audience:            "my-audience",
		McpEnabled:          true,
		AuthorizationServer: oidcServer.URL,
	}

	svc, err := cfg.Initialize()
	if err != nil {
		t.Fatalf("Initialize() unexpected error: %v", err)
	}
	genericAuth, ok := svc.(*AuthService)
	if !ok {
		t.Fatalf("expected *AuthService, got %T", svc)
	}
	defer genericAuth.Close()

	if genericAuth.client == nil || genericAuth.client.Timeout != 10*time.Second {
		t.Fatalf("expected secure HTTP client with 10s timeout, got %+v", genericAuth.client)
	}
	if hits := targetHits.Load(); hits != 0 {
		t.Fatalf("expected JWKS client not to follow HTTP redirect, but target received %d request(s)", hits)
	}

	token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
		"iss":   "https://example.com",
		"aud":   "my-audience",
		"sub":   "user-1",
		"scope": "read:files",
		"exp":   time.Now().Add(time.Hour).Unix(),
	})

	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)

	if _, _, err := genericAuth.ValidateMCPAuth(ctx, header); err == nil {
		t.Fatalf("expected token verification to fail when JWKS endpoint redirected, got nil")
	}
	if hits := targetHits.Load(); hits != 0 {
		t.Fatalf("expected unknown-KID refresh not to follow HTTP redirect, but target received %d request(s)", hits)
	}
}

func TestGetClaimsFromHeader(t *testing.T) {
	privateKey := generateRSAPrivateKey(t)
	keyID := "test-key-id"
	server := setupJWKSMockServer(t, privateKey, keyID)
	defer server.Close()

	cfg := Config{
		Name:                "test-generic-auth",
		Type:                "generic",
		Audience:            "my-audience",
		McpEnabled:          false,
		AuthorizationServer: server.URL,
	}

	authService, err := cfg.Initialize()
	if err != nil {
		t.Fatalf("failed to initialize auth service: %v", err)
	}

	genericAuth, ok := authService.(*AuthService)
	if !ok {
		t.Fatalf("expected *AuthService, got %T", authService)
	}
	defer genericAuth.Close()

	ctx := context.Background()

	tests := []struct {
		name        string
		setupHeader func() http.Header
		wantError   bool
		errContains string
		validate    func(claims map[string]any)
	}{
		{
			name: "valid token",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"iss":   "https://example.com",
					"aud":   "my-audience",
					"scope": "read:files write:files",
					"sub":   "test-user",
					"exp":   time.Now().Add(time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError: false,
			validate: func(claims map[string]any) {
				if sub, ok := claims["sub"].(string); !ok || sub != "test-user" {
					t.Errorf("expected sub=test-user, got %v", claims["sub"])
				}
			},
		},
		{
			name: "no header",
			setupHeader: func() http.Header {
				return http.Header{}
			},
			wantError: false,
			validate: func(claims map[string]any) {
				if claims != nil {
					t.Errorf("expected nil claims on missing header, got %v", claims)
				}
			},
		},
		{
			name: "wrong audience",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"iss":   "https://example.com",
					"aud":   "wrong-audience",
					"scope": "read:files",
					"exp":   time.Now().Add(time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError:   true,
			errContains: "audience validation failed",
		},
		{
			name: "missing issuer",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"aud":   "my-audience",
					"scope": "read:files",
					"exp":   time.Now().Add(time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError:   true,
			errContains: "missing issuer claim in token",
		},
		{
			name: "wrong issuer",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"iss":   "https://wrong-issuer.com",
					"aud":   "my-audience",
					"scope": "read:files",
					"exp":   time.Now().Add(time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError:   true,
			errContains: "issuer validation failed",
		},
		{
			name: "invalid issuer format (non-string)",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"iss":   123,
					"aud":   "my-audience",
					"scope": "read:files",
					"exp":   time.Now().Add(time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError:   true,
			errContains: "could not parse issuer from token",
		},
		{
			name: "expired token",
			setupHeader: func() http.Header {
				token := generateValidToken(t, privateKey, keyID, jwt.MapClaims{
					"iss":   "https://example.com",
					"aud":   "my-audience",
					"scope": "read:files",
					"exp":   time.Now().Add(-1 * time.Hour).Unix(),
				})
				header := http.Header{}
				header.Set("test-generic-auth_token", token)
				return header
			},
			wantError:   true,
			errContains: "token has invalid claims: token is expired", // Custom JWT err string
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := tc.setupHeader()
			claims, err := genericAuth.GetClaimsFromHeader(ctx, header)

			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("expected error containing %q, got: %v", tc.errContains, err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.validate != nil {
					tc.validate(claims)
				}
			}
		})
	}
}

func TestValidateMCPAuth_Opaque(t *testing.T) {
	tests := []struct {
		name           string
		token          string
		scopesRequired []string
		audience       string
		mockOidcConfig map[string]any
		mockResponse   map[string]any
		mockStatus     int
		wantError      bool
		errContains    string
	}{
		{
			name:           "valid opaque token",
			token:          "opaque-valid",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files write:files",
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with string exp",
			token:          "opaque-valid-string-exp",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files write:files",
				"aud":    "my-audience",
				"exp":    "2000000000",
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with custom introspection endpoint",
			token:          "opaque-valid-custom",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockOidcConfig: map[string]any{
				"introspection_endpoint": "http://SERVER_HOST/custom-introspect",
			},
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with array aud",
			token:          "opaque-valid-array-aud",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"aud":    []string{"other-audience", "my-audience"},
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "inactive opaque token",
			token:          "opaque-inactive",
			scopesRequired: []string{"read:files"},
			mockResponse: map[string]any{
				"active": false,
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token is not active",
		},
		{
			name:           "missing active claim",
			token:          "opaque-missing-active",
			scopesRequired: []string{"read:files"},
			mockResponse: map[string]any{
				"scope": "read:files",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token is not active",
		},
		{
			name:           "insufficient scopes",
			token:          "opaque-bad-scope",
			scopesRequired: []string{"read:files", "write:files"},
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "insufficient scopes",
		},
		{
			name:     "audience mismatch",
			token:    "opaque-bad-aud",
			audience: "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"aud":    "wrong-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "audience validation failed",
		},
		{
			name:  "expired token",
			token: "opaque-expired",
			mockResponse: map[string]any{
				"active": true,
				"exp":    time.Now().Add(-1 * time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token has expired",
		},
		{
			name:  "missing issuer in opaque token response",
			token: "opaque-missing-iss",
			mockResponse: map[string]any{
				"active": true,
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "missing issuer in token validation",
		},
		{
			name:  "introspection error status",
			token: "opaque-error",
			mockResponse: map[string]any{
				"error": "server_error",
			},
			mockStatus:  http.StatusInternalServerError,
			wantError:   true,
			errContains: "introspection failed with status: 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/openid-configuration" {
					w.Header().Set("Content-Type", "application/json")
					config := map[string]interface{}{
						"issuer":   "https://example.com",
						"jwks_uri": "http://" + r.Host + "/jwks",
					}
					if tc.mockOidcConfig != nil {
						for k, v := range tc.mockOidcConfig {
							valStr, ok := v.(string)
							if ok && strings.Contains(valStr, "SERVER_HOST") {
								config[k] = strings.Replace(valStr, "SERVER_HOST", r.Host, 1)
							} else {
								config[k] = v
							}
						}
					}
					_ = json.NewEncoder(w).Encode(config)
					return
				}
				if r.URL.Path == "/jwks" {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"keys": []any{},
					})
					return
				}
				if r.URL.Path == "/introspect" || r.URL.Path == "/custom-introspect" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.mockStatus)
					_ = json.NewEncoder(w).Encode(tc.mockResponse)
					return
				}
				http.NotFound(w, r)
			})
			server := httptest.NewServer(handler)
			defer server.Close()

			cfg := Config{
				Name:                "test-generic-auth",
				Type:                "generic",
				Audience:            tc.audience,
				AuthorizationServer: server.URL,
				McpEnabled:          true,
				ScopesRequired:      tc.scopesRequired,
			}

			authService, err := cfg.Initialize()
			if err != nil {
				t.Fatalf("failed to initialize auth service: %v", err)
			}

			genericAuth, ok := authService.(*AuthService)
			if !ok {
				t.Fatalf("expected *AuthService, got %T", authService)
			}
			defer genericAuth.Close()

			logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}
			ctx := util.WithLogger(context.Background(), logger)

			header := http.Header{}
			header.Set("Authorization", "Bearer "+tc.token)

			_, _, err = genericAuth.ValidateMCPAuth(ctx, header)

			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("expected error containing %q, got: %v", tc.errContains, err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestValidateJwtToken(t *testing.T) {
	privateKey := generateRSAPrivateKey(t)
	keyID := "test-key-id"
	server := setupJWKSMockServer(t, privateKey, keyID)
	defer server.Close()

	cfg := Config{
		Name:                "test-generic-auth",
		Type:                "generic",
		Audience:            "my-audience",
		AuthorizationServer: server.URL,
		McpEnabled:          true,
		ScopesRequired:      []string{"read:files"},
	}

	authService, err := cfg.Initialize()
	if err != nil {
		t.Fatalf("failed to initialize auth service: %v", err)
	}

	genericAuth, ok := authService.(*AuthService)
	if !ok {
		t.Fatalf("expected *AuthService, got %T", authService)
	}
	defer genericAuth.Close()

	tests := []struct {
		name        string
		token       string
		wantError   bool
		errContains string
	}{
		{
			name: "valid jwt",
			token: generateValidToken(t, privateKey, keyID, jwt.MapClaims{
				"iss":   "https://example.com",
				"aud":   "my-audience",
				"scope": "read:files",
				"exp":   time.Now().Add(time.Hour).Unix(),
			}),
			wantError: false,
		},
		{
			name:        "invalid token (wrong signature)",
			token:       "header.payload.signature",
			wantError:   true,
			errContains: "invalid or expired token",
		},
		{
			name: "audience mismatch",
			token: generateValidToken(t, privateKey, keyID, jwt.MapClaims{
				"iss":   "https://example.com",
				"aud":   "wrong-audience",
				"scope": "read:files",
				"exp":   time.Now().Add(time.Hour).Unix(),
			}),
			wantError:   true,
			errContains: "audience validation failed",
		},
		{
			name: "insufficient scopes",
			token: generateValidToken(t, privateKey, keyID, jwt.MapClaims{
				"iss":   "https://example.com",
				"aud":   "my-audience",
				"scope": "wrong:scope",
				"exp":   time.Now().Add(time.Hour).Unix(),
			}),
			wantError:   true,
			errContains: "insufficient scopes",
		},
		{
			name: "missing issuer",
			token: generateValidToken(t, privateKey, keyID, jwt.MapClaims{
				"aud":   "my-audience",
				"scope": "read:files",
				"exp":   time.Now().Add(time.Hour).Unix(),
			}),
			wantError:   true,
			errContains: "missing issuer claim in token",
		},
		{
			name: "issuer mismatch",
			token: generateValidToken(t, privateKey, keyID, jwt.MapClaims{
				"iss":   "https://wrong-issuer.com",
				"aud":   "my-audience",
				"scope": "read:files",
				"exp":   time.Now().Add(time.Hour).Unix(),
			}),
			wantError:   true,
			errContains: "issuer validation failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}
			ctx := util.WithLogger(context.Background(), logger)
			_, _, err = genericAuth.validateJwtToken(ctx, tc.token)
			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("expected error containing %q, got: %v", tc.errContains, err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestValidateOpaqueToken(t *testing.T) {
	tests := []struct {
		name           string
		token          string
		scopesRequired []string
		audience       string
		mockOidcConfig map[string]any
		mockResponse   map[string]any
		mockStatus     int
		wantError      bool
		errContains    string
	}{
		{
			name:           "valid opaque token",
			token:          "opaque-valid",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files write:files",
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with string exp",
			token:          "opaque-valid-string-exp",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files write:files",
				"aud":    "my-audience",
				"exp":    "2000000000",
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with custom introspection endpoint",
			token:          "opaque-valid-custom",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockOidcConfig: map[string]any{
				"introspection_endpoint": "http://SERVER_HOST/custom-introspect",
			},
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "valid opaque token with array aud",
			token:          "opaque-valid-array-aud",
			scopesRequired: []string{"read:files"},
			audience:       "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"aud":    []string{"other-audience", "my-audience"},
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus: http.StatusOK,
			wantError:  false,
		},
		{
			name:           "inactive opaque token",
			token:          "opaque-inactive",
			scopesRequired: []string{"read:files"},
			mockResponse: map[string]any{
				"active": false,
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token is not active",
		},
		{
			name:           "missing active claim",
			token:          "opaque-missing-active",
			scopesRequired: []string{"read:files"},
			mockResponse: map[string]any{
				"scope": "read:files",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token is not active",
		},
		{
			name:           "insufficient scopes",
			token:          "opaque-bad-scope",
			scopesRequired: []string{"read:files", "write:files"},
			mockResponse: map[string]any{
				"active": true,
				"scope":  "read:files",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "insufficient scopes",
		},
		{
			name:     "audience mismatch",
			token:    "opaque-bad-aud",
			audience: "my-audience",
			mockResponse: map[string]any{
				"active": true,
				"aud":    "wrong-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "audience validation failed",
		},
		{
			name:  "expired token",
			token: "opaque-expired",
			mockResponse: map[string]any{
				"active": true,
				"exp":    time.Now().Add(-1 * time.Hour).Unix(),
				"iss":    "https://example.com",
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "token has expired",
		},
		{
			name:  "missing issuer in opaque token response",
			token: "opaque-missing-iss",
			mockResponse: map[string]any{
				"active": true,
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
			},
			mockStatus:  http.StatusOK,
			wantError:   true,
			errContains: "missing issuer in token validation",
		},
		{
			name:  "introspection error status",
			token: "opaque-error",
			mockResponse: map[string]any{
				"error": "server_error",
			},
			mockStatus:  http.StatusInternalServerError,
			wantError:   true,
			errContains: "introspection failed with status: 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/introspect" || r.URL.Path == "/custom-introspect" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.mockStatus)
					_ = json.NewEncoder(w).Encode(tc.mockResponse)
					return
				}
				http.NotFound(w, r)
			})
			server := httptest.NewServer(handler)
			defer server.Close()

			genericAuth := &AuthService{
				Config: Config{
					Audience:            tc.audience,
					AuthorizationServer: server.URL,
					ScopesRequired:      tc.scopesRequired,
				},
				client: newSecureHTTPClient(),
				issuer: "https://example.com",
			}

			logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}
			ctx := util.WithLogger(context.Background(), logger)

			_, err = genericAuth.validateOpaqueToken(ctx, tc.token)

			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Errorf("expected error containing %q, got: %v", tc.errContains, err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
}

func TestIsJWTFormat(t *testing.T) {
	tests := []struct {
		name  string
		token string
		want  bool
	}{
		{
			name:  "valid JWT format with alg",
			token: "eyJhbGciOiJSUzI1NiJ9.payload.signature",
			want:  true,
		},
		{
			name:  "invalid base64 in header",
			token: "invalid_base64!@#.payload.signature",
			want:  false,
		},
		{
			name:  "valid base64 but invalid JSON",
			token: "aGVsbG8.payload.signature",
			want:  false,
		},
		{
			name:  "valid JSON but missing alg parameter",
			token: "eyJmb28iOiJiYXIifQ.payload.signature",
			want:  false,
		},
		{
			name:  "opaque token without dots",
			token: "opaque-token",
			want:  false,
		},
		{
			name:  "too many dots",
			token: "a.b.c.d",
			want:  false,
		},
		{
			name:  "too few dots",
			token: "a.b",
			want:  false,
		},
		{
			name:  "empty string",
			token: "",
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isJWTFormat(tc.token)
			if got != tc.want {
				t.Errorf("isJWTFormat(%q) = %v; want %v", tc.token, got, tc.want)
			}
		})
	}
}

func TestValidateMCPAuth_TokenType(t *testing.T) {
	privateKey := generateRSAPrivateKey(t)
	otherKey := generateRSAPrivateKey(t)
	keyID := "test-key-id"

	logger, err := log.NewLogger("standard", log.Debug, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	ctx := util.WithLogger(context.Background(), logger)

	newService := func(t *testing.T, issuer string) *AuthService {
		t.Helper()
		server := setupJWKSMockServerWithIssuer(t, privateKey, keyID, issuer)
		t.Cleanup(server.Close)
		svc, err := Config{
			Name:                "test-generic-auth",
			Type:                AuthServiceType,
			Audience:            "my-audience",
			AuthorizationServer: server.URL,
			McpEnabled:          true,
		}.Initialize()
		if err != nil {
			t.Fatalf("failed to initialize auth service: %v", err)
		}
		genericAuth, ok := svc.(*AuthService)
		if !ok {
			t.Fatalf("expected *AuthService, got %T", svc)
		}
		t.Cleanup(genericAuth.Close)
		return genericAuth
	}
	idpAuth := newService(t, "https://example.com")
	googleAuth := newService(t, "https://accounts.google.com")

	claims := func(iss string, extra jwt.MapClaims) jwt.MapClaims {
		c := jwt.MapClaims{
			"iss": iss,
			"aud": "my-audience",
			"sub": "user-1",
			"exp": time.Now().Add(time.Hour).Unix(),
		}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}

	tests := []struct {
		name   string
		svc    *AuthService
		typ    string
		claims jwt.MapClaims
		want   auth.MCPAuthTokenType
	}{
		{
			name:   "JWT without access token type or ID token claims is an access token",
			svc:    idpAuth,
			claims: claims("https://example.com", nil),
			want:   auth.MCPAuthTokenTypeAccessToken,
		},
		{
			name:   "RFC 9068 at+jwt is an access token",
			svc:    idpAuth,
			typ:    "at+jwt",
			claims: claims("https://example.com", nil),
			want:   auth.MCPAuthTokenTypeAccessToken,
		},
		{
			name:   "RFC 9068 application/at+jwt is an access token",
			svc:    idpAuth,
			typ:    "application/at+jwt",
			claims: claims("https://example.com", nil),
			want:   auth.MCPAuthTokenTypeAccessToken,
		},
		{
			name:   "access token type is case-insensitive",
			svc:    idpAuth,
			typ:    "AT+JWT",
			claims: claims("https://example.com", nil),
			want:   auth.MCPAuthTokenTypeAccessToken,
		},
		{
			name:   "at+jwt takes precedence over ID token claims",
			svc:    idpAuth,
			typ:    "at+jwt",
			claims: claims("https://example.com", jwt.MapClaims{"nonce": "n-0S6_WzA2Mj"}),
			want:   auth.MCPAuthTokenTypeAccessToken,
		},
		{
			name:   "JWT from a Google issuer is an ID token",
			svc:    googleAuth,
			claims: claims("https://accounts.google.com", nil),
			want:   auth.MCPAuthTokenTypeIDToken,
		},
		{
			name:   "JWT with nonce claim is an ID token",
			svc:    idpAuth,
			claims: claims("https://example.com", jwt.MapClaims{"nonce": "n-0S6_WzA2Mj"}),
			want:   auth.MCPAuthTokenTypeIDToken,
		},
		{
			name:   "JWT with at_hash claim is an ID token",
			svc:    idpAuth,
			claims: claims("https://example.com", jwt.MapClaims{"at_hash": "77QmUPtjPfzWtF2AnpK9RQ"}),
			want:   auth.MCPAuthTokenTypeIDToken,
		},
		{
			name:   "JWT with c_hash claim is an ID token",
			svc:    idpAuth,
			claims: claims("https://example.com", jwt.MapClaims{"c_hash": "LDktKdoQak3Pk0cnXxCltA"}),
			want:   auth.MCPAuthTokenTypeIDToken,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := http.Header{}
			header.Set("Authorization", "Bearer "+generateTypedToken(t, privateKey, keyID, tc.typ, tc.claims))

			gotClaims, got, err := tc.svc.ValidateMCPAuth(ctx, header)
			if err != nil {
				t.Fatalf("ValidateMCPAuth() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("token type = %q, want %q", got, tc.want)
			}
			if gotClaims["sub"] != "user-1" {
				t.Errorf("claims[sub] = %v, want %q", gotClaims["sub"], "user-1")
			}
		})
	}

	t.Run("opaque token validated by introspection is an access token", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/introspect" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"active": true,
				"iss":    "https://example.com",
				"aud":    "my-audience",
				"exp":    time.Now().Add(time.Hour).Unix(),
			})
		}))
		defer server.Close()
		svc := &AuthService{
			Config: Config{
				Audience:            "my-audience",
				AuthorizationServer: server.URL,
			},
			client: newSecureHTTPClient(),
			issuer: "https://example.com",
		}
		header := http.Header{}
		header.Set("Authorization", "Bearer opaque-token")

		_, got, err := svc.ValidateMCPAuth(ctx, header)
		if err != nil {
			t.Fatalf("ValidateMCPAuth() unexpected error: %v", err)
		}
		if got != auth.MCPAuthTokenTypeAccessToken {
			t.Errorf("token type = %q, want %q", got, auth.MCPAuthTokenTypeAccessToken)
		}
	})

	t.Run("invalid token returns unknown token type", func(t *testing.T) {
		header := http.Header{}
		header.Set("Authorization", "Bearer "+generateTypedToken(t, otherKey, keyID, "", claims("https://example.com", nil)))

		_, got, err := idpAuth.ValidateMCPAuth(ctx, header)
		if err == nil {
			t.Fatal("ValidateMCPAuth() expected error for token signed by an unknown key, got nil")
		}
		if got != auth.MCPAuthTokenTypeUnknown {
			t.Errorf("token type = %q, want %q", got, auth.MCPAuthTokenTypeUnknown)
		}
	})
}
