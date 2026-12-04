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
	"net/http"
	"slices"
	"strings"

	"github.com/googleapis/mcp-toolbox/internal/auth"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

// VerifyAuthServices extracts claims from configured auth services using either
// MCP token claims in ctx or HTTP request headers, and returns the per-service
// claims map along with the list of verified auth service names.
func VerifyAuthServices(ctx context.Context, authServices map[string]auth.AuthService, header http.Header, logger log.Logger) (map[string]map[string]any, []string) {
	claimsFromAuth := make(map[string]map[string]any)
	// If using stdio, header will be nil and auth will not be supported.
	if header != nil {
		for _, aS := range authServices {
			var claims map[string]any
			var err error

			if mSvc, ok := aS.(auth.MCPAuthService); ok && mSvc.IsMCPEnabled() {
				claims = util.AuthTokenClaimsFromContext(ctx)
			} else {
				claims, err = aS.GetClaimsFromHeader(ctx, header)
				if err != nil {
					if logger != nil {
						logger.DebugContext(ctx, err.Error())
					}
					continue
				}
			}

			if claims == nil {
				// authService not present in header
				continue
			}
			claimsFromAuth[aS.GetName()] = claims
		}
	}

	verifiedAuthServices := make([]string, 0, len(claimsFromAuth))
	for k := range claimsFromAuth {
		verifiedAuthServices = append(verifiedAuthServices, k)
	}
	return claimsFromAuth, verifiedAuthServices
}

// AuthorizeResourceRead verifies that the caller satisfies any authRequired
// services configured on the resolved resource or resource template and returns
// a context annotated with the verified auth services.
func AuthorizeResourceRead(ctx context.Context, primitiveMgr *primitives.PrimitiveManager, res resources.Resource, resTmpl resources.ResourceTemplate, header http.Header, logger log.Logger) (context.Context, error) {
	var authRequired []string
	if authRes, ok := res.(resources.AuthRequiredResource); ok {
		authRequired = authRes.GetAuthRequired()
	} else if authTmpl, ok := resTmpl.(resources.AuthRequiredResource); ok {
		authRequired = authTmpl.GetAuthRequired()
	}
	if len(authRequired) == 0 {
		return ctx, nil
	}

	_, verifiedAuthServices := VerifyAuthServices(ctx, primitiveMgr.AuthServices(), header, logger)
	if !tools.IsAuthorized(authRequired, verifiedAuthServices) {
		return ctx, util.NewClientServerError(
			"unauthorized resource read: Please make sure you specify correct auth headers",
			http.StatusUnauthorized,
			nil,
		)
	}
	return util.WithVerifiedAuthServices(ctx, verifiedAuthServices), nil
}

// ValidateScopes validates if the claims contain all required scopes for a tool call.
func ValidateScopes(ctx context.Context, toolScopes []string, authServices map[string]auth.AuthService) error {
	// Find MCP enabled auth service
	var mcpEnabled bool
	for _, aS := range authServices {
		if mSvc, ok := aS.(auth.MCPAuthService); ok && mSvc.IsMCPEnabled() {
			mcpEnabled = true
			break
		}
	}

	if mcpEnabled && len(toolScopes) > 0 {
		claims := util.AuthTokenClaimsFromContext(ctx)
		if claims == nil {
			return &auth.MCPAuthError{
				Code:           http.StatusForbidden,
				Message:        "missing claims for MCP authorization",
				ScopesRequired: toolScopes,
			}
		}

		scopeClaim, _ := claims["scope"].(string)
		tokenScopes := strings.Fields(scopeClaim)

		// Check if all required scopes are present in the token
		for _, ts := range toolScopes {
			if !slices.Contains(tokenScopes, ts) {
				return &auth.MCPAuthError{
					Code:           http.StatusForbidden,
					Message:        "insufficient scopes for this tool",
					ScopesRequired: toolScopes,
				}
			}
		}
	}

	return nil
}
