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

package internal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/server"
)

// Allowlist names the tools to load, in the `tools` field of a group, so that
// other primitives can be added later without a format change.
type Allowlist struct {
	Tools []string `yaml:"tools"`
}

// LoadAllowlist reads the allowlist file at path. Unknown fields and multiple
// YAML documents are rejected, so that a typo such as `tool:` or an appended
// document fails instead of silently changing the exposed tools.
func LoadAllowlist(path string) (Allowlist, error) {
	var allowlist Allowlist
	buf, err := os.ReadFile(path)
	if err != nil {
		return allowlist, fmt.Errorf("unable to read allowlist file at %q: %w", path, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(buf), yaml.Strict(), yaml.UseOrderedMap())
	if err := decoder.Decode(&allowlist); err != nil && !errors.Is(err, io.EOF) {
		return allowlist, fmt.Errorf("unable to parse allowlist file at %q: %w", path, err)
	}
	var secondDoc any
	if err := decoder.Decode(&secondDoc); err == nil {
		return allowlist, fmt.Errorf("unable to parse allowlist file at %q: multiple YAML documents are not allowed", path)
	} else if !errors.Is(err, io.EOF) {
		return allowlist, fmt.Errorf("unable to parse allowlist file at %q: %w", path, err)
	}
	if err := checkAllowlist(buf, allowlist); err != nil {
		return allowlist, fmt.Errorf("unable to parse allowlist file at %q: %w", path, err)
	}
	return allowlist, nil
}

// checkAllowlist reports what strict decoding lets through: fields that are not
// strings, such as `true:` or `!!binary`, and empty tool names, such as `null`.
func checkAllowlist(buf []byte, allowlist Allowlist) error {
	var fields yaml.MapSlice
	if err := yaml.Unmarshal(buf, &fields); err != nil {
		return err
	}
	for _, item := range fields {
		if _, ok := item.Key.(string); !ok {
			return fmt.Errorf("unknown field %v", item.Key)
		}
	}
	if slices.ContainsFunc(allowlist.Tools, func(name string) bool { return strings.TrimSpace(name) == "" }) {
		return errors.New("tool names must not be empty")
	}
	return nil
}

// checkAllowlistOutsideFolder fails if the allowlist file is one of the files
// in the config folder, since those are all loaded as configurations.
func checkAllowlistOutsideFolder(allowlistFile, folder string, folderFiles []string) error {
	if allowlistInfo, err := os.Stat(allowlistFile); err == nil {
		for _, f := range folderFiles {
			if info, err := os.Stat(f); err == nil && os.SameFile(allowlistInfo, info) {
				return fmt.Errorf("allowlist file %q must be outside --config-folder %q, since every YAML file in it is loaded as a configuration", allowlistFile, folder)
			}
		}
	}
	// A missing allowlist file is reported when it is loaded.
	return nil
}

// applyAllowlist keeps only the allowlisted tools in cfg, and removes the rest
// from every group. Groups are kept even when empty, so their endpoints stay up
// while the allowlist changes.
func applyAllowlist(ctx context.Context, logger log.Logger, cfg Config, allowlist Allowlist) Config {
	allowed := make(map[string]bool, len(allowlist.Tools))
	var unknown []string
	for _, name := range allowlist.Tools {
		allowed[name] = true
		if _, ok := cfg.Tools[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		logger.WarnContext(ctx, fmt.Sprintf("Skipping allowlisted tools that are not loaded: %s", strings.Join(slices.Compact(unknown), ", ")))
	}

	tools := make(server.ToolConfigs, len(allowed))
	removed := make(map[string]bool)
	for name, tc := range cfg.Tools {
		if allowed[name] {
			tools[name] = tc
		} else {
			removed[name] = true
		}
	}
	cfg.Tools = tools

	groups := make(server.GroupConfigs, len(cfg.Groups))
	for name, g := range cfg.Groups {
		// Tool names that were never loaded stay, so that group validation
		// still reports them.
		g.ToolNames = slices.DeleteFunc(slices.Clone(g.ToolNames), func(n string) bool { return removed[n] })
		groups[name] = g
	}
	cfg.Groups = groups
	return cfg
}
