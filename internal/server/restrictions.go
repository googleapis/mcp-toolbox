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
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/sources"
)

// sourcePresets maps preset names accepted in TOOLBOX_ALLOWED_SOURCES to the
// source types they expand to.
var sourcePresets = map[string][]string{
	"gcp-sources": {
		"alloydb-admin",
		"alloydb-postgres",
		"bigquery",
		"bigtable",
		"cloud-gemini-data-analytics",
		"cloud-healthcare",
		"cloud-logging-admin",
		"cloud-monitoring",
		"cloud-sql-admin",
		"cloud-sql-mssql",
		"cloud-sql-mysql",
		"cloud-sql-postgres",
		"cloud-storage",
		"databaseinsights",
		"datalineage",
		"dataplex",
		"dataproc",
		"firestore",
		"looker",
		"serverless-spark",
		"spanner",
	},
}

// checkRestrictions validates cfg against AllowedSources, DisallowedTools and
// DisableClientOAuth before any source opens a connection.
func checkRestrictions(ctx context.Context, cfg ServerConfig, l log.Logger) error {
	// rejectedSources maps each rejected source name to its type.
	rejectedSources := make(map[string]string)
	allowed := make(map[string]struct{}, len(cfg.AllowedSources))
	for _, s := range cfg.AllowedSources {
		s = strings.ToLower(strings.TrimSpace(s))
		if preset, ok := sourcePresets[s]; ok {
			for _, st := range preset {
				allowed[st] = struct{}{}
			}
		} else if s != "" {
			allowed[s] = struct{}{}
		}
	}
	if len(allowed) > 0 {
		l.InfoContext(ctx, fmt.Sprintf("Restricting source types to: %s", strings.Join(slices.Sorted(maps.Keys(allowed)), ", ")))

		for name, sc := range cfg.SourceConfigs {
			if _, ok := allowed[strings.ToLower(sc.SourceConfigType())]; !ok {
				rejectedSources[name] = sc.SourceConfigType()
			}
		}
	}

	// clientOAuthSources maps each source configured for client OAuth to its
	// type.
	clientOAuthSources := make(map[string]string)
	if cfg.DisableClientOAuth {
		l.InfoContext(ctx, "Disallowing client OAuth sources and tools")

		for name, sc := range cfg.SourceConfigs {
			if c, ok := sc.(sources.ClientOAuthConfig); ok && c.UseClientAuthorization() {
				clientOAuthSources[name] = sc.SourceConfigType()
			}
		}
	}

	disallowed := make(map[string]struct{}, len(cfg.DisallowedTools))
	for _, t := range cfg.DisallowedTools {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			disallowed[t] = struct{}{}
		}
	}
	if len(disallowed) > 0 {
		l.InfoContext(ctx, fmt.Sprintf("Disallowing tool types: %s", strings.Join(slices.Sorted(maps.Keys(disallowed)), ", ")))
	}

	var toolViolations []string
	usedBy := make(map[string][]string) // rejected source name -> tool names
	if len(disallowed) > 0 || len(rejectedSources) > 0 || len(clientOAuthSources) > 0 {
		for _, name := range slices.Sorted(maps.Keys(cfg.ToolConfigs)) {
			tc := cfg.ToolConfigs[name]
			toolType := tc.ToolConfigType()
			if _, ok := disallowed[strings.ToLower(toolType)]; ok {
				toolViolations = append(toolViolations, fmt.Sprintf("%s (type: %s)", name, toolType))
				continue
			}
			src := tc.GetSourceName()
			if src == "" {
				continue
			}
			_, notAllowed := rejectedSources[src]
			_, clientOAuth := clientOAuthSources[src]
			if notAllowed || clientOAuth {
				usedBy[src] = append(usedBy[src], name)
			}
		}
	}

	if len(rejectedSources) == 0 && len(clientOAuthSources) == 0 && len(toolViolations) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("config contains disallowed sources or tools:")
	writeSources := func(header string, rejected map[string]string) {
		if len(rejected) == 0 {
			return
		}
		b.WriteString(header)
		for _, name := range slices.Sorted(maps.Keys(rejected)) {
			fmt.Fprintf(&b, "\n    - %s (type: %s)", name, rejected[name])
			if toolNames := usedBy[name]; len(toolNames) > 0 {
				fmt.Fprintf(&b, ", used by tools: %s", strings.Join(toolNames, ", "))
			}
		}
	}
	writeSources("\n  sources not allowed by TOOLBOX_ALLOWED_SOURCES:", rejectedSources)
	writeSources("\n  sources using client OAuth, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:", clientOAuthSources)
	if len(toolViolations) > 0 {
		b.WriteString("\n  tools disallowed by TOOLBOX_DISALLOWED_TOOLS:")
		for _, v := range toolViolations {
			fmt.Fprintf(&b, "\n    - %s", v)
		}
	}
	return errors.New(b.String())
}

// clientAuthSource is implemented by an initialized source that can
// authenticate with the caller's OAuth token.
type clientAuthSource interface {
	UseClientAuthorization() bool
}

// sourceUsesClientOAuth reports whether an initialized source expects the
// caller's OAuth token.
func sourceUsesClientOAuth(src sources.Source) bool {
	if ca, ok := src.(clientAuthSource); ok && ca.UseClientAuthorization() {
		return true
	}
	if proxy, ok := src.(sources.OAuthProxySource); ok && proxy.ClientOAuthEnabled() {
		return true
	}
	return false
}

// checkClientOAuthSources rejects any initialized source that expects the
// caller's OAuth token when DisableClientOAuth is enabled.
//
// checkRestrictions already rejects every source whose config implements
// sources.ClientOAuthConfig and reports client OAuth, before it is
// initialized. This second check catches a source that reports client OAuth
// only once initialized, so a source type that does not implement that
// interface is still rejected.
func checkClientOAuthSources(cfg ServerConfig, sourcesMap map[string]sources.Source) error {
	if !cfg.DisableClientOAuth {
		return nil
	}

	var rejected []string
	for _, name := range slices.Sorted(maps.Keys(sourcesMap)) {
		src := sourcesMap[name]
		if sourceUsesClientOAuth(src) {
			rejected = append(rejected, fmt.Sprintf("%s (type: %s)", name, src.SourceType()))
		}
	}
	return clientOAuthError("sources using client OAuth", rejected)
}

// clientOAuthError reports the sources or tools that still use client OAuth
// after initialization. It returns nil when violations is empty. The caller
// sorts violations.
func clientOAuthError(kind string, violations []string) error {
	if len(violations) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "config contains %s, disallowed by TOOLBOX_DISABLE_CLIENT_OAUTH:", kind)
	for _, v := range violations {
		fmt.Fprintf(&b, "\n  - %s", v)
	}
	return errors.New(b.String())
}
