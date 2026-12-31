// Copyright 2024 Google LLC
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

package auth

import (
	"context"
	"net/http"
)

// AuthServiceConfig is the interface for configuring authentication services.
type AuthServiceConfig interface {
	AuthServiceConfigType() string
	Initialize() (AuthService, error)
	IsMCPEnabled() bool
}

// AuthService is the interface for authentication services.
type AuthService interface {
	AuthServiceType() string
	GetName() string
	GetClaimsFromHeader(context.Context, http.Header) (map[string]any, error)
	ToConfig() AuthServiceConfig
}

// MCPAuthError represents an error during MCP authentication validation.
type MCPAuthError struct {
	Code           int
	Message        string
	ScopesRequired []string
}

func (e *MCPAuthError) Error() string { return e.Message }

// MCPAuthTokenType identifies the kind of bearer token validated by MCP auth.
type MCPAuthTokenType string

const (
	// MCPAuthTokenTypeUnknown is the zero value, used when no token was validated.
	MCPAuthTokenTypeUnknown MCPAuthTokenType = ""
	// MCPAuthTokenTypeIDToken is an OpenID Connect ID token.
	MCPAuthTokenTypeIDToken MCPAuthTokenType = "id_token"
	// MCPAuthTokenTypeAccessToken is an OAuth 2.0 access token.
	MCPAuthTokenTypeAccessToken MCPAuthTokenType = "access_token"
)

type mcpAuthTokenTypeKey struct{}

// WithMCPAuthTokenType stores the validated MCP auth token type in the context.
func WithMCPAuthTokenType(ctx context.Context, tokenType MCPAuthTokenType) context.Context {
	return context.WithValue(ctx, mcpAuthTokenTypeKey{}, tokenType)
}

// MCPAuthTokenTypeFromContext returns the validated MCP auth token type stored
// in the context, or MCPAuthTokenTypeUnknown if none is set.
func MCPAuthTokenTypeFromContext(ctx context.Context) MCPAuthTokenType {
	if tokenType, ok := ctx.Value(mcpAuthTokenTypeKey{}).(MCPAuthTokenType); ok {
		return tokenType
	}
	return MCPAuthTokenTypeUnknown
}

// MCPAuthService is the interface for authentication services that support MCP auth.
type MCPAuthService interface {
	AuthService
	IsMCPEnabled() bool
	GetScopesRequired() []string
	GetAuthorizationServer() string
	// ValidateMCPAuth validates the bearer token in the Authorization header and
	// returns its claims and whether it is an OIDC ID token or an OAuth access
	// token. On success, the returned token type must not be
	// MCPAuthTokenTypeUnknown.
	ValidateMCPAuth(context.Context, http.Header) (map[string]any, MCPAuthTokenType, error)
}
