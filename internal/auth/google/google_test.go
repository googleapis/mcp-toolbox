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

package google

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/googleapis/mcp-toolbox/internal/auth"
	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"
)

func TestInitialize_Validation(t *testing.T) {
	tests := []struct {
		name      string
		config    Config
		wantError bool
	}{
		{
			name: "only clientID, mcpEnabled false",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				ClientID:   "my-client-id",
				McpEnabled: false,
			},
			wantError: false,
		},
		{
			name: "only audience, mcpEnabled false (disallowed)",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				Audience:   "my-audience",
				McpEnabled: false,
			},
			wantError: true,
		},
		{
			name: "only audience, mcpEnabled true (allowed)",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				Audience:   "my-audience",
				McpEnabled: true,
			},
			wantError: false,
		},
		{
			name: "scopesRequired, mcpEnabled false (disallowed)",
			config: Config{
				Name:           "google-auth",
				Type:           "google",
				ScopesRequired: []string{"scope"},
				McpEnabled:     false,
			},
			wantError: true,
		},
		{
			name: "scopesRequired, mcpEnabled true, with audience (allowed)",
			config: Config{
				Name:           "google-auth",
				Type:           "google",
				ScopesRequired: []string{"scope"},
				Audience:       "my-audience",
				McpEnabled:     true,
			},
			wantError: false,
		},
		{
			name: "scopesRequired, mcpEnabled true, without audience or clientID (disallowed)",
			config: Config{
				Name:           "google-auth",
				Type:           "google",
				ScopesRequired: []string{"scope"},
				McpEnabled:     true,
			},
			wantError: true,
		},
		{
			name: "both clientID and audience, mcpEnabled true",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				ClientID:   "my-client-id",
				Audience:   "my-audience",
				McpEnabled: true,
			},
			wantError: false,
		},
		{
			name: "neither clientID nor audience, mcpEnabled false (disallowed)",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				McpEnabled: false,
			},
			wantError: true,
		},
		{
			name: "neither clientID nor audience, mcpEnabled true (disallowed)",
			config: Config{
				Name:       "google-auth",
				Type:       "google",
				McpEnabled: true,
			},
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.config.Initialize()
			if (err != nil) != tc.wantError {
				t.Fatalf("Initialize() returned error: %v, wantError: %v", err, tc.wantError)
			}
		})
	}
}

type mockRoundTripper func(req *http.Request) (*http.Response, error)

func (f mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestValidateMCPAuth_Opaque_Fallback(t *testing.T) {
	tests := []struct {
		name         string
		audience     string
		clientID     string
		tokenInfoAud string
		tokenInfoAzp string
		wantError    bool
	}{
		{
			name:         "only audience matches",
			audience:     "my-aud",
			tokenInfoAud: "my-aud",
			wantError:    false,
		},
		{
			name:         "only clientID matches (fallback)",
			clientID:     "my-client-id",
			tokenInfoAud: "my-client-id",
			wantError:    false,
		},
		{
			name:         "only clientID, tokenInfo uses azp (fallback)",
			clientID:     "my-client-id",
			tokenInfoAzp: "my-client-id",
			wantError:    false,
		},
		{
			name:         "both audience and clientID, audience matches",
			audience:     "my-aud",
			clientID:     "my-client-id",
			tokenInfoAud: "my-aud",
			wantError:    false,
		},
		{
			name:         "both audience and clientID, clientID does not fall back if audience is specified",
			audience:     "my-aud",
			clientID:     "my-client-id",
			tokenInfoAud: "my-client-id",
			wantError:    true,
		},
		{
			name:         "neither audience nor clientID specified",
			tokenInfoAud: "any-aud",
			wantError:    false,
		},
		{
			name:         "audience mismatch",
			audience:     "my-aud",
			tokenInfoAud: "wrong-aud",
			wantError:    true,
		},
		{
			name:         "clientID mismatch (fallback)",
			clientID:     "my-client-id",
			tokenInfoAud: "wrong-aud",
			wantError:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockClient := &http.Client{
				Transport: mockRoundTripper(func(req *http.Request) (*http.Response, error) {
					if req.URL.String() != "https://oauth2.googleapis.com/tokeninfo" {
						return nil, fmt.Errorf("unexpected URL: %s", req.URL.String())
					}
					respBody := fmt.Sprintf(`{"aud": %q, "azp": %q, "scope": "openid email"}`, tc.tokenInfoAud, tc.tokenInfoAzp)
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(respBody)),
						Header:     make(http.Header),
					}, nil
				}),
			}

			a := AuthService{
				Config: Config{
					Audience: tc.audience,
					ClientID: tc.clientID,
				},
				client: mockClient,
			}

			header := make(http.Header)
			header.Set("Authorization", "Bearer some-opaque-token")

			_, _, err := a.ValidateMCPAuth(context.Background(), header)
			if (err != nil) != tc.wantError {
				t.Fatalf("ValidateMCPAuth() returned error: %v, wantError: %v", err, tc.wantError)
			}
		})
	}
}

const googleCertsURL = "https://www.googleapis.com/oauth2/v3/certs"

func generateRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate RSA key: %v", err)
	}
	return key
}

// signIDToken returns an RS256-signed JWT with the given key ID and claims.
func signIDToken(t *testing.T, key *rsa.PrivateKey, keyID string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = keyID
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}
	return signed
}

// googleIDTokenClaims returns the claims of an unexpired Google ID token for
// the given audience.
func googleIDTokenClaims(audience string) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": "https://accounts.google.com",
		"aud": audience,
		"sub": "user-123",
		"iat": time.Now().Unix(),
		"exp": time.Now().Add(time.Hour).Unix(),
	}
}

// newGoogleAPIClient returns an HTTP client that serves pub as Google's ID
// token signing key and tokenInfo as the tokeninfo response. Any other request
// fails, so tests never reach the network.
func newGoogleAPIClient(t *testing.T, pub *rsa.PublicKey, keyID, tokenInfo string) *http.Client {
	t.Helper()
	jwks, err := json.Marshal(map[string]any{
		"keys": []map[string]string{{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": keyID,
			"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}},
	})
	if err != nil {
		t.Fatalf("failed to marshal JWKS: %v", err)
	}
	return &http.Client{
		Transport: mockRoundTripper(func(req *http.Request) (*http.Response, error) {
			var body string
			switch req.URL.String() {
			case googleCertsURL:
				body = string(jwks)
			case "https://oauth2.googleapis.com/tokeninfo":
				body = tokenInfo
			default:
				return nil, fmt.Errorf("unexpected request to %s", req.URL)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}),
	}
}

func TestInitialize_CreatesIDTokenValidator(t *testing.T) {
	svc, err := Config{Name: "google-auth", Type: AuthServiceType, ClientID: "my-client-id"}.Initialize()
	if err != nil {
		t.Fatalf("Initialize() unexpected error: %v", err)
	}
	a, ok := svc.(*AuthService)
	if !ok {
		t.Fatalf("Initialize() returned %T, want *AuthService", svc)
	}
	if a.client == nil {
		t.Error("Initialize() did not set the HTTP client")
	}
	if a.idTokenValidator == nil {
		t.Error("Initialize() did not set the ID token validator")
	}
}

func TestValidateMCPAuth_TokenType(t *testing.T) {
	const keyID = "test-key"
	key := generateRSAKey(t)
	otherKey := generateRSAKey(t)
	client := newGoogleAPIClient(t, &key.PublicKey, keyID, `{"aud": "my-aud", "scope": "https://www.googleapis.com/auth/cloud-platform"}`)
	validator, err := idtoken.NewValidator(context.Background(), option.WithHTTPClient(client))
	if err != nil {
		t.Fatalf("failed to create ID token validator: %v", err)
	}
	cfg := Config{
		Name:       "google-auth",
		Type:       AuthServiceType,
		Audience:   "my-aud",
		McpEnabled: true,
	}
	withValidator := AuthService{Config: cfg, client: client, idTokenValidator: validator}

	tests := []struct {
		name          string
		svc           AuthService
		authorization string
		wantType      auth.MCPAuthTokenType
		wantClaims    map[string]any
		wantErr       bool
	}{
		{
			name:          "Google ID token returns ID token type",
			svc:           withValidator,
			authorization: "Bearer " + signIDToken(t, key, keyID, googleIDTokenClaims("my-aud")),
			wantType:      auth.MCPAuthTokenTypeIDToken,
			wantClaims:    map[string]any{"sub": "user-123", "aud": "my-aud"},
		},
		{
			name:          "verifies ID token with the service HTTP client when no validator is cached",
			svc:           AuthService{Config: cfg, client: client},
			authorization: "Bearer " + signIDToken(t, key, keyID, googleIDTokenClaims("my-aud")),
			wantType:      auth.MCPAuthTokenTypeIDToken,
			wantClaims:    map[string]any{"sub": "user-123"},
		},
		{
			name:          "opaque token returns access token type",
			svc:           withValidator,
			authorization: "Bearer some-opaque-access-token",
			wantType:      auth.MCPAuthTokenTypeAccessToken,
			wantClaims:    map[string]any{"aud": "my-aud"},
		},
		{
			name:          "rejects ID token signed by an unknown key",
			svc:           withValidator,
			authorization: "Bearer " + signIDToken(t, otherKey, keyID, googleIDTokenClaims("my-aud")),
			wantErr:       true,
		},
		{
			name:          "rejects ID token for another audience",
			svc:           withValidator,
			authorization: "Bearer " + signIDToken(t, key, keyID, googleIDTokenClaims("other-aud")),
			wantErr:       true,
		},
		{
			name:    "rejects missing Authorization header",
			svc:     withValidator,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := http.Header{}
			if tc.authorization != "" {
				header.Set("Authorization", tc.authorization)
			}

			claims, tokenType, err := tc.svc.ValidateMCPAuth(context.Background(), header)
			if tc.wantErr {
				var mcpErr *auth.MCPAuthError
				if !errors.As(err, &mcpErr) || mcpErr.Code != http.StatusUnauthorized {
					t.Fatalf("ValidateMCPAuth() error = %v, want *auth.MCPAuthError with code %d", err, http.StatusUnauthorized)
				}
				if tokenType != auth.MCPAuthTokenTypeUnknown {
					t.Errorf("tokenType = %q, want %q", tokenType, auth.MCPAuthTokenTypeUnknown)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateMCPAuth() unexpected error: %v", err)
			}
			if tokenType != tc.wantType {
				t.Errorf("tokenType = %q, want %q", tokenType, tc.wantType)
			}
			for k, want := range tc.wantClaims {
				if claims[k] != want {
					t.Errorf("claims[%q] = %v, want %v", k, claims[k], want)
				}
			}
		})
	}
}

func TestGetClaimsFromHeader_VerifiesGoogleIDToken(t *testing.T) {
	const keyID = "test-key"
	key := generateRSAKey(t)
	a := AuthService{
		Config: Config{Name: "my-google-auth", Type: AuthServiceType, ClientID: "my-client-id"},
		client: newGoogleAPIClient(t, &key.PublicKey, keyID, ""),
	}

	tests := []struct {
		name     string
		token    string
		wantSub  string
		wantErr  bool
		wantNone bool
	}{
		{
			name:    "returns claims of a valid ID token",
			token:   signIDToken(t, key, keyID, googleIDTokenClaims("my-client-id")),
			wantSub: "user-123",
		},
		{
			name:    "rejects ID token for another client",
			token:   signIDToken(t, key, keyID, googleIDTokenClaims("other-client-id")),
			wantErr: true,
		},
		{
			name:     "returns no claims without a token header",
			wantNone: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := http.Header{}
			if tc.token != "" {
				header.Set("my-google-auth_token", tc.token)
			}

			claims, err := a.GetClaimsFromHeader(context.Background(), header)
			if tc.wantErr {
				if err == nil {
					t.Fatal("GetClaimsFromHeader() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("GetClaimsFromHeader() unexpected error: %v", err)
			}
			if tc.wantNone {
				if claims != nil {
					t.Errorf("claims = %v, want nil", claims)
				}
				return
			}
			if claims["sub"] != tc.wantSub {
				t.Errorf("claims[sub] = %v, want %q", claims["sub"], tc.wantSub)
			}
		})
	}
}
