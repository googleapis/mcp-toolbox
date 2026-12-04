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

package util

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

type mockAuthService struct {
	name       string
	mcpEnabled bool
	claims     map[string]any
	headerErr  error
}

func (aS mockAuthService) AuthServiceType() string {
	return "mock"
}

func (aS mockAuthService) GetName() string {
	return aS.name
}

func (aS mockAuthService) GetClaimsFromHeader(_ context.Context, h http.Header) (map[string]any, error) {
	if aS.headerErr != nil {
		return nil, aS.headerErr
	}
	if aS.claims != nil && h.Get(aS.name+"_token") == "valid-token" {
		return aS.claims, nil
	}
	return nil, nil
}

type mockAuthServiceConfig struct {
	name string
}

func (c mockAuthServiceConfig) AuthServiceConfigType() string {
	return "mock"
}

func (c mockAuthServiceConfig) IsMCPEnabled() bool {
	return false
}

func (c mockAuthServiceConfig) Initialize() (auth.AuthService, error) {
	return nil, nil
}

func (aS mockAuthService) ToConfig() auth.AuthServiceConfig {
	return mockAuthServiceConfig{
		name: aS.name,
	}
}

func (aS mockAuthService) IsMCPEnabled() bool {
	return aS.mcpEnabled
}

func (aS mockAuthService) GetScopesRequired() []string {
	return nil
}

func (aS mockAuthService) GetAuthorizationServer() string {
	return ""
}

func (aS mockAuthService) ValidateMCPAuth(context.Context, http.Header) (map[string]any, error) {
	return nil, nil
}

func TestValidateScopes(t *testing.T) {
	tests := []struct {
		name         string
		toolScopes   []string
		authServices map[string]auth.AuthService
		setupCtx     func(context.Context) context.Context
		wantErr      bool
		errMessage   string
	}{
		{
			name:       "no required scopes",
			toolScopes: nil,
			authServices: map[string]auth.AuthService{
				"svc1": mockAuthService{name: "svc1", mcpEnabled: true},
			},
			setupCtx: func(ctx context.Context) context.Context {
				return ctx
			},
			wantErr: false,
		},
		{
			name:       "mcp auth service not enabled",
			toolScopes: []string{"read:files"},
			authServices: map[string]auth.AuthService{
				"svc1": mockAuthService{name: "svc1", mcpEnabled: false},
			},
			setupCtx: func(ctx context.Context) context.Context {
				return ctx
			},
			wantErr: false,
		},
		{
			name:       "missing claims in context",
			toolScopes: []string{"read:files"},
			authServices: map[string]auth.AuthService{
				"svc1": mockAuthService{name: "svc1", mcpEnabled: true},
			},
			setupCtx: func(ctx context.Context) context.Context {
				return ctx
			},
			wantErr:    true,
			errMessage: "missing claims for MCP authorization",
		},
		{
			name:       "insufficient scopes",
			toolScopes: []string{"read:files", "write:files"},
			authServices: map[string]auth.AuthService{
				"svc1": mockAuthService{name: "svc1", mcpEnabled: true},
			},
			setupCtx: func(ctx context.Context) context.Context {
				claims := map[string]any{
					"scope": "read:files",
				}
				return util.WithAuthTokenClaims(ctx, claims)
			},
			wantErr:    true,
			errMessage: "insufficient scopes for this tool",
		},
		{
			name:       "sufficient scopes",
			toolScopes: []string{"read:files", "write:files"},
			authServices: map[string]auth.AuthService{
				"svc1": mockAuthService{name: "svc1", mcpEnabled: true},
			},
			setupCtx: func(ctx context.Context) context.Context {
				claims := map[string]any{
					"scope": "read:files write:files other:scope",
				}
				return util.WithAuthTokenClaims(ctx, claims)
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.setupCtx(context.Background())
			err := ValidateScopes(ctx, tc.toolScopes, tc.authServices)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				var authErr *auth.MCPAuthError
				if !errors.As(err, &authErr) {
					t.Fatalf("expected auth.MCPAuthError, got: %T", err)
				}
				if authErr.Code != http.StatusForbidden {
					t.Errorf("expected Code StatusForbidden (403), got: %d", authErr.Code)
				}
				if authErr.Message != tc.errMessage {
					t.Errorf("expected error message %q, got %q", tc.errMessage, authErr.Message)
				}
			} else {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
			}
		})
	}
}

func TestAuthorizeResourceRead(t *testing.T) {
	authServices := map[string]auth.AuthService{
		"header-auth": mockAuthService{
			name:   "header-auth",
			claims: map[string]any{"sub": "user-1"},
		},
		"mcp-auth": mockAuthService{
			name:       "mcp-auth",
			mcpEnabled: true,
		},
		"err-auth": mockAuthService{
			name:      "err-auth",
			headerErr: errors.New("invalid token"),
		},
	}
	pm := primitives.NewPrimitiveManager(nil, authServices, nil, nil, nil, nil, nil, nil)

	unprotected := resources.NewDynamicUIResource("public", "ui://public", "public", nil, nil, nil)
	headerProtected := resources.NewDynamicUIResource("priv", "ui://priv", "priv", nil, nil, nil)
	headerProtected.SetAuthRequired([]string{"header-auth"})
	mcpProtected := resources.NewDynamicUIResource("mcp", "ui://mcp", "mcp", nil, nil, nil)
	mcpProtected.SetAuthRequired([]string{"mcp-auth"})

	tests := []struct {
		name     string
		res      resources.Resource
		header   http.Header
		setupCtx func(context.Context) context.Context
		wantErr  bool
		wantAuth []string
	}{
		{
			name:     "unprotected resource succeeds without headers",
			res:      unprotected,
			header:   nil,
			setupCtx: func(ctx context.Context) context.Context { return ctx },
			wantErr:  false,
		},
		{
			name:     "protected resource fails over stdio (nil header)",
			res:      headerProtected,
			header:   nil,
			setupCtx: func(ctx context.Context) context.Context { return ctx },
			wantErr:  true,
		},
		{
			name:     "protected resource fails without matching auth header",
			res:      headerProtected,
			header:   http.Header{"Header-Auth_token": {"wrong-token"}},
			setupCtx: func(ctx context.Context) context.Context { return ctx },
			wantErr:  true,
		},
		{
			name:     "protected resource succeeds with valid auth header",
			res:      headerProtected,
			header:   http.Header{"Header-Auth_token": {"valid-token"}},
			setupCtx: func(ctx context.Context) context.Context { return ctx },
			wantErr:  false,
			wantAuth: []string{"header-auth"},
		},
		{
			name:   "mcp-auth protected resource fails without context claims",
			res:    mcpProtected,
			header: http.Header{},
			setupCtx: func(ctx context.Context) context.Context {
				return ctx
			},
			wantErr: true,
		},
		{
			name:   "mcp-auth protected resource succeeds with context claims",
			res:    mcpProtected,
			header: http.Header{},
			setupCtx: func(ctx context.Context) context.Context {
				return util.WithAuthTokenClaims(ctx, map[string]any{"sub": "mcp-user"})
			},
			wantErr:  false,
			wantAuth: []string{"mcp-auth"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.setupCtx(context.Background())
			newCtx, err := AuthorizeResourceRead(ctx, pm, tc.res, nil, tc.header, nil)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected unauthorized error, got nil")
				}
				var csErr *util.ClientServerError
				if !errors.As(err, &csErr) || csErr.Code != http.StatusUnauthorized {
					t.Fatalf("expected 401 ClientServerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(tc.wantAuth) > 0 {
				gotAuth := util.VerifiedAuthServicesFromContext(newCtx)
				if diff := cmp.Diff(tc.wantAuth, gotAuth); diff != "" {
					t.Fatalf("VerifiedAuthServices mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}
