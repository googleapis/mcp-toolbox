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

package resources

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	yaml "github.com/goccy/go-yaml"
)

// CSPConfig defines allowed external origins for the UI Resource.
type CSPConfig struct {
	ConnectDomains  []string `yaml:"connectDomains,omitempty" json:"connectDomains,omitempty"`
	ResourceDomains []string `yaml:"resourceDomains,omitempty" json:"resourceDomains,omitempty"`
	FrameDomains    []string `yaml:"frameDomains,omitempty" json:"frameDomains,omitempty"`
	BaseUriDomains  []string `yaml:"baseUriDomains,omitempty" json:"baseUriDomains,omitempty"`
}

// Clone returns a deep copy of the CSPConfig so callers can safely read or
// modify domain slices without concurrent data races.
func (c *CSPConfig) Clone() *CSPConfig {
	if c == nil {
		return nil
	}
	cloneSlice := func(s []string) []string {
		if s == nil {
			return nil
		}
		out := make([]string, len(s))
		copy(out, s)
		return out
	}
	return &CSPConfig{
		ConnectDomains:  cloneSlice(c.ConnectDomains),
		ResourceDomains: cloneSlice(c.ResourceDomains),
		FrameDomains:    cloneSlice(c.FrameDomains),
		BaseUriDomains:  cloneSlice(c.BaseUriDomains),
	}
}

// validateHTTPOrigin checks that a string is a strict http or https origin without
// userinfo, paths, queries, fragments, whitespace, control characters, or CSP delimiters.
func validateHTTPOrigin(raw string) error {
	if raw == "" {
		return fmt.Errorf("must be a valid absolute URI with scheme and host")
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("origin must not contain whitespace or control characters")
		}
	}
	if strings.ContainsAny(raw, ";,'\"<>\\?#") {
		return fmt.Errorf("origin contains disallowed characters")
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return fmt.Errorf("must be a valid absolute URI with scheme and host")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme must be http or https")
	}
	if u.User != nil {
		return fmt.Errorf("origin must not contain userinfo")
	}
	if u.Path != "" || u.RawPath != "" {
		return fmt.Errorf("origin must not contain a path")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return fmt.Errorf("origin must not contain a query")
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return fmt.Errorf("origin must not contain a fragment")
	}
	hostname := u.Hostname()
	if hostname == "" || strings.ContainsAny(u.Host, ";,'\"<>\\/@%") {
		return fmt.Errorf("must have a valid host")
	}
	if strings.Contains(hostname, "*") {
		suffix, ok := strings.CutPrefix(hostname, "*.")
		if !ok || suffix == "" || strings.HasPrefix(suffix, ".") || strings.HasSuffix(suffix, ".") || strings.Contains(suffix, "*") || !strings.Contains(suffix, ".") {
			return fmt.Errorf("invalid wildcard host %q", hostname)
		}
	}
	if strings.Contains(u.Host, ":") {
		if !strings.HasPrefix(u.Host, "[") || !strings.HasSuffix(u.Host, "]") {
			host, port, splitErr := net.SplitHostPort(u.Host)
			if splitErr != nil || host == "" || port == "" {
				return fmt.Errorf("must have a valid host and port")
			}
			for i := 0; i < len(port); i++ {
				if port[i] < '0' || port[i] > '9' {
					return fmt.Errorf("invalid port %q", port)
				}
			}
			p, convErr := strconv.Atoi(port)
			if convErr != nil || p < 1 || p > 65535 {
				return fmt.Errorf("invalid port %q: must be between 1 and 65535", port)
			}
		}
	}
	return nil
}

// Validate validates that every configured domain is a valid origin with a supported scheme.
func (c *CSPConfig) Validate() error {
	if c == nil {
		return nil
	}
	validateList := func(list []string, field string) error {
		for _, d := range list {
			trimmed := strings.TrimSpace(d)
			if trimmed == "" {
				return fmt.Errorf("csp %s cannot contain empty domain", field)
			}
			if err := validateHTTPOrigin(trimmed); err != nil {
				return fmt.Errorf("invalid csp %s origin %q: %w", field, d, err)
			}
		}
		return nil
	}
	if err := validateList(c.ConnectDomains, "connectDomains"); err != nil {
		return err
	}
	if err := validateList(c.ResourceDomains, "resourceDomains"); err != nil {
		return err
	}
	if err := validateList(c.FrameDomains, "frameDomains"); err != nil {
		return err
	}
	if err := validateList(c.BaseUriDomains, "baseUriDomains"); err != nil {
		return err
	}
	return nil
}

// PermissionsConfig defines browser device permissions requested by the UI Resource.
type PermissionsConfig struct {
	Camera         *bool `yaml:"camera,omitempty"`
	Microphone     *bool `yaml:"microphone,omitempty"`
	Geolocation    *bool `yaml:"geolocation,omitempty"`
	ClipboardWrite *bool `yaml:"clipboardWrite,omitempty"`
}

// UnmarshalYAML parses a list of permission names: [camera, microphone, geolocation, clipboardWrite]
// and maps each entry to true on the PermissionsConfig struct.
func (p *PermissionsConfig) UnmarshalYAML(b []byte) error {
	var list []string
	if err := yaml.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("permissions must be a list of permission names (e.g. [camera, microphone]): %w", err)
	}
	seen := make(map[string]bool)
	for _, name := range list {
		if seen[name] {
			return fmt.Errorf("duplicate permission %q is not allowed", name)
		}
		seen[name] = true
		t := true
		switch name {
		case "camera":
			p.Camera = &t
		case "microphone":
			p.Microphone = &t
		case "geolocation":
			p.Geolocation = &t
		case "clipboardWrite":
			p.ClipboardWrite = &t
		default:
			return fmt.Errorf("unknown permission %q: supported permissions are camera, microphone, geolocation, clipboardWrite", name)
		}
	}
	return nil
}

// ToUIMetadata converts PermissionsConfig to _meta.ui.permissions format.
func (p *PermissionsConfig) ToUIMetadata() map[string]any {
	if p == nil {
		return nil
	}
	meta := make(map[string]any)
	add := func(key string, enabled *bool) {
		if enabled != nil && *enabled {
			meta[key] = map[string]any{}
		}
	}
	add("camera", p.Camera)
	add("microphone", p.Microphone)
	add("geolocation", p.Geolocation)
	add("clipboardWrite", p.ClipboardWrite)
	if len(meta) == 0 {
		return nil
	}
	return meta
}

// ResourceUIMetadata represents the metadata for a UI Resource.
type ResourceUIMetadata struct {
	CSP           *CSPConfig     `yaml:"csp,omitempty" json:"csp,omitempty"`
	Permissions   map[string]any `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Domain        string         `yaml:"domain,omitempty" json:"domain,omitempty"`
	PrefersBorder *bool          `yaml:"prefersBorder,omitempty" json:"prefersBorder,omitempty"`
}
