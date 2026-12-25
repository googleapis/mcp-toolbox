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
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

type Config struct {
	Sources           server.SourceConfigs           `yaml:"sources"`
	AuthServices      server.AuthServiceConfigs      `yaml:"authServices"`
	EmbeddingModels   server.EmbeddingModelConfigs   `yaml:"embeddingModels"`
	Tools             server.ToolConfigs             `yaml:"tools"`
	Prompts           server.PromptConfigs           `yaml:"prompts"`
	Resources         server.ResourceConfigs         `yaml:"resources"`
	ResourceTemplates server.ResourceTemplateConfigs `yaml:"resourceTemplates"`
	Groups            server.GroupConfigs            `yaml:"groups"`
}

type ConfigParser struct {
	EnvVars         map[string]string
	OptionalEnvVars []string
	requiredEnvVars []string

	// AllowMissingEnvVars, when true, substitutes the variable name for an unset
	// required ${VAR} placeholder instead of erroring. Used by offline flows like
	// skills-generate, where source env vars are needed only to satisfy config
	// parsing/validation, never to connect. A non-empty placeholder is used (not
	// "") so required string fields still pass validation. The served path leaves
	// this false so missing config still fails fast.
	AllowMissingEnvVars bool

	// secretClientFactory overrides the Secret Manager client factory in tests.
	// When nil, the real client is used.
	secretClientFactory secretManagerClientFactory
}

// parseEnv replaces environment variables ${ENV_NAME} with their values.
// A set-but-empty value ("") is treated the same as unset: ${ENV_NAME} errors,
// ${ENV_NAME:default_value} falls back to default_value, and ${ENV_NAME:}
// resolves to "".
func (p *ConfigParser) parseEnv(input string) (string, error) {
	re := regexp.MustCompile(`\$\{(\w+)(:([^}]*))?\}`)

	if p.EnvVars == nil {
		p.EnvVars = make(map[string]string)
	}

	// Normalize CRLF to LF since goccy/go-yaml lexer counts \r inconsistently across OSes
	input = strings.ReplaceAll(input, "\r\n", "\n")
	input = strings.ReplaceAll(input, "\r", "\n")

	// Pre-index comments: map[line]firstCommentStartColumn
	// YAML comments are line-scoped, so everything from '#' to the end of that line is comment text.
	commentColByLine := make(map[int]int)
	for _, t := range lexer.Tokenize(input) {
		if t.Type == token.CommentType && t.Position != nil {
			if existingCol, exists := commentColByLine[t.Position.Line]; !exists || t.Position.Column < existingCol {
				commentColByLine[t.Position.Line] = t.Position.Column
			}
		}
	}

	var missing []string
	seenMissing := make(map[string]bool)
	matches := re.FindAllStringSubmatchIndex(input, -1)
	var output strings.Builder
	lastIndex := 0
	line, column := 1, 1
	scannedBytes := 0

	for _, match := range matches {
		start, end := match[0], match[1]
		// Scan only from last scanned position since regex matches are in order
		for _, r := range input[scannedBytes:start] {
			if r == '\n' {
				line++
				column = 1
			} else {
				column++
			}
		}
		scannedBytes = start

		// checks if the placeholder is on or after the '#' on this line
		if commentCol, ok := commentColByLine[line]; ok && column >= commentCol {
			output.WriteString(input[lastIndex:end])
			lastIndex = end
			continue
		}

		output.WriteString(input[lastIndex:start])

		variableName := input[match[2]:match[3]]
		defaultValue := ""
		defaultProvided := match[4] != -1 && match[5] != -1
		if defaultProvided {
			defaultValue = input[match[6]:match[7]]
		}

		if defaultProvided {
			p.OptionalEnvVars = append(p.OptionalEnvVars, variableName)
		} else {
			p.requiredEnvVars = append(p.requiredEnvVars, variableName)
		}

		value, found := os.LookupEnv(variableName)
		// Treat set-but-empty env vars the same as unset: fall back to the default
		// if provided (${VAR:default} or ${VAR:}), otherwise error for required ${VAR}.
		if found && value != "" {
			p.EnvVars[variableName] = value
			output.WriteString(value)
		} else if defaultProvided {
			p.EnvVars[variableName] = defaultValue
			output.WriteString(defaultValue)
		} else {
			if p.AllowMissingEnvVars {
				p.EnvVars[variableName] = variableName
				output.WriteString(variableName)
			} else if !seenMissing[variableName] {
				seenMissing[variableName] = true
				if found {
					missing = append(missing, fmt.Sprintf("%q (set but empty, line %d, column %d)", variableName, line, column))
				} else {
					missing = append(missing, fmt.Sprintf("%q (line %d, column %d)", variableName, line, column))
				}
			}
		}

		lastIndex = end
	}
	output.WriteString(input[lastIndex:])

	// Filter out OptionalEnvVars that were also found as required
	var finalOptional []string
	for _, v := range p.OptionalEnvVars {
		if !slices.Contains(p.requiredEnvVars, v) && !slices.Contains(finalOptional, v) {
			finalOptional = append(finalOptional, v)
		}
	}
	p.OptionalEnvVars = finalOptional

	var err error
	if len(missing) > 0 {
		if len(missing) == 1 {
			err = fmt.Errorf("environment variable not found: %s", missing[0])
		} else {
			err = fmt.Errorf("environment variables not found:\n  - %s", strings.Join(missing, "\n  - "))
		}
	}

	return output.String(), err
}

func (p *ConfigParser) ParseConfig(ctx context.Context, raw []byte) (Config, error) {
	var config Config
	// Replace environment variables if found
	output, err := p.parseEnv(string(raw))
	if err != nil {
		return config, fmt.Errorf("error parsing environment variables: %s", err)
	}
	raw = []byte(output)

	raw, err = ConvertConfig(ctx, raw)
	if err != nil {
		return config, fmt.Errorf("error converting config file: %s", err)
	}

	// Parse and validate the config before fetching any secrets, so that
	// config errors (which can quote YAML lines) never contain secret values.
	config.Sources, config.AuthServices, config.EmbeddingModels, config.Tools, config.Prompts, config.Resources, config.ResourceTemplates, config.Groups, err = server.UnmarshalPrimitiveConfig(ctx, raw)
	if err != nil {
		return config, err
	}

	resolved, err := p.resolveSecretRefsInYAML(ctx, raw)
	if err != nil {
		return config, fmt.Errorf("error resolving secret references: %w", err)
	}
	if resolved == nil {
		return config, nil
	}

	config.Sources, config.AuthServices, config.EmbeddingModels, config.Tools, config.Prompts, config.Resources, config.ResourceTemplates, config.Groups, err = server.UnmarshalPrimitiveConfig(ctx, resolved)
	if err != nil {
		// Do not include err: it can quote YAML lines that contain secret values.
		return Config{}, fmt.Errorf("error parsing config after resolving secret references")
	}
	return config, nil
}

// ConvertConfig converts configuration file to flat format and rewrites toolsets
// to the group kind.
func ConvertConfig(ctx context.Context, raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	// Manually copy top-level comments and empty lines from the source
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		// If the line is a comment or whitespace, preserve it
		if strings.HasPrefix(trimmed, "#") || trimmed == "" {
			buf.WriteString(line + "\n")
		} else {
			// Stop at the first line of actual data
			break
		}
	}

	// convert configuration file to flat format
	var input yaml.MapSlice
	decoder := yaml.NewDecoder(bytes.NewReader(blankEmptyDocSeparators(raw)), yaml.UseOrderedMap())
	encoder := yaml.NewEncoder(&buf, yaml.UseLiteralStyleIfMultiline(true))

	nestedFormatKey := []string{"sources", "authServices", "embeddingModels", "tools", "toolsets", "prompts", "resources", "resourceTemplates", "groups"}
	docIndex := 0
	for {
		if err := decoder.Decode(&input); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		docIndex++
		for _, item := range input {
			key, ok := item.Key.(string)
			if !ok {
				return nil, fmt.Errorf("doc %d: unexpected non-string key in input: %v", docIndex, item.Key)
			}
			if hasKindField(input) {
				// this doc is already in flat format, encode to buf
				if err := encoder.Encode(migrateToolsetKind(ctx, input)); err != nil {
					return nil, err
				}
				break
			}
			// check if value conversion to yaml.MapSlice successfully
			if slice, ok := item.Value.(yaml.MapSlice); slices.Contains(nestedFormatKey, key) && ok {
				// srcKey is kept for error messages, which should name the key the
				// user actually wrote rather than the flat kind it maps to.
				srcKey := key
				switch key {
				case "authServices":
					key = "authService"
				case "sources":
					key = "source"
				case "embeddingModels":
					key = "embeddingModel"
				case "tools":
					key = "tool"
				case "toolsets":
					key = "toolset"
				case "prompts":
					key = "prompt"
				case "resources":
					key = "resource"
				case "resourceTemplates":
					key = "resourceTemplate"
				case "groups":
					key = "group"
				}
				transformed, err := transformDocs(key, slice)
				if err != nil {
					return nil, fmt.Errorf("doc %d: invalid config format at key %q: %w", docIndex, srcKey, err)
				}
				// encode per-doc
				for _, doc := range transformed {
					if err := encoder.Encode(migrateToolsetKind(ctx, doc)); err != nil {
						return nil, err
					}
				}
			} else {
				return nil, fmt.Errorf("doc %d: invalid config format at key %q: expected nested format keys and type map", docIndex, key)
			}
		}
	}
	return buf.Bytes(), nil
}

// blankEmptyDocSeparators blanks the `---` that ends an empty document, such as
// a tool commented out between two separators. goccy/go-yaml stops at an empty
// document and drops every document after it without an error
// (https://github.com/goccy/go-yaml/issues/870). The `---` is replaced with
// three spaces, which keeps the line breaks and byte offsets of the file.
func blankEmptyDocSeparators(raw []byte) []byte {
	// A file with a bare CR is left as it is, because ConvertConfig copies the
	// top-level comments up to an LF and could then write a document twice.
	if bytes.Count(raw, []byte("\r")) != bytes.Count(raw, []byte("\r\n")) {
		return raw
	}
	var out bytes.Buffer
	emptyDoc := false
	for line := range bytes.Lines(raw) {
		content := bytes.Trim(line, " \t\r\n")
		if after, ok := bytes.CutPrefix(line, []byte("---")); ok && (len(after) == 0 || bytes.ContainsAny(after[:1], " \t\r\n")) {
			if emptyDoc {
				line = slices.Concat([]byte("   "), after)
			}
			content = bytes.Trim(after, " \t\r\n")
			emptyDoc = true
		} else if after, ok := bytes.CutPrefix(line, []byte("...")); ok && (len(after) == 0 || bytes.ContainsAny(after[:1], " \t\r\n")) {
			// The `...` that ends a document is not content.
			content = bytes.Trim(after, " \t\r\n")
		}
		if len(content) > 0 && content[0] != '#' {
			emptyDoc = false
		}
		out.Write(line)
	}
	return out.Bytes()
}

// hasKindField is a helper function to check if an input is in flat format
func hasKindField(input yaml.MapSlice) bool {
	for _, item := range input {
		if key, ok := item.Key.(string); ok && key == "kind" {
			return true
		}
	}
	return false
}

// migrateToolsetKind rewrites `kind: toolset` to `kind: group`, preserving field
// order, and returns other kinds unchanged. Every flat doc passes through here,
// so nested and already-flat toolsets cannot diverge.
//
// A description on a toolset is dropped with a warning rather than promoted: a
// toolset has none of its own, so publishing it would give the collection a
// description it never declared.
func migrateToolsetKind(ctx context.Context, input yaml.MapSlice) yaml.MapSlice {
	kindIndex, descIndex, nameIndex := -1, -1, -1
	for i, item := range input {
		switch item.Key {
		case "kind":
			kindIndex = i
		case "description":
			descIndex = i
		case "name":
			nameIndex = i
		}
	}
	if kindIndex < 0 {
		return input
	}
	if val, ok := input[kindIndex].Value.(string); !ok || val != "toolset" {
		return input
	}

	// Copy before rewriting: ConvertConfig hands us the slice it is still
	// ranging over, so editing input in place would shift elements out from
	// under that loop.
	migrated := slices.Clone(input)
	migrated[kindIndex].Value = "group"
	if descIndex >= 0 {
		migrated = slices.Delete(migrated, descIndex, descIndex+1)

		var name string
		if nameIndex >= 0 {
			name, _ = input[nameIndex].Value.(string)
		}
		// Warning is best effort: a caller without a logger in context still
		// gets the conversion.
		if logger, err := util.LoggerFromContext(ctx); err == nil {
			logger.WarnContext(ctx, fmt.Sprintf("toolset %q: dropping description, which a toolset does not support; declare the collection as `kind: group` to keep it", name))
		}
	}
	return migrated
}

// transformDocs transforms the configuration file from nested to flat format
// yaml.MapSlice will preserve the order in a map
func transformDocs(kind string, input yaml.MapSlice) ([]yaml.MapSlice, error) {
	var transformed []yaml.MapSlice
	for _, entry := range input {
		entryName, ok := entry.Key.(string)
		if !ok {
			return nil, fmt.Errorf("unexpected non-string key for entry in '%s': %v", kind, entry.Key)
		}
		entryBody := processValue(entry.Value, kind == "toolset")

		currentTransformed := yaml.MapSlice{
			{Key: "kind", Value: kind},
			{Key: "name", Value: entryName},
		}

		// Merge the transformed body into our result
		if bodySlice, ok := entryBody.(yaml.MapSlice); ok {
			currentTransformed = append(currentTransformed, bodySlice...)
		} else {
			return nil, fmt.Errorf("unable to convert entryBody to MapSlice")
		}
		transformed = append(transformed, currentTransformed)
	}
	return transformed, nil
}

// processValue recursively looks for MapSlices to rename 'kind' -> 'type'
func processValue(v any, isToolset bool) any {
	switch val := v.(type) {
	case yaml.MapSlice:
		// creating a new MapSlice is safer for recursive transformation
		newVal := make(yaml.MapSlice, len(val))
		for i, item := range val {
			// Perform renaming
			if item.Key == "kind" {
				item.Key = "type"
			}
			// Recursive call for nested values (e.g., nested objects or lists)
			item.Value = processValue(item.Value, false)
			newVal[i] = item
		}
		return newVal
	case []any:
		// Process lists: If it's a toolset top-level list, wrap it.
		if isToolset {
			return yaml.MapSlice{{Key: "tools", Value: val}}
		}
		// Otherwise, recurse into list items (to catch nested objects)
		newVal := make([]any, len(val))
		for i := range val {
			newVal[i] = processValue(val[i], false)
		}
		return newVal
	default:
		return val
	}
}

// mergeConfigs merges multiple Config structs into one.
// Detects and raises errors for resource conflicts in sources, authServices, tools, and groups.
// All resource names (sources, authServices, tools, groups) must be unique across all files.
func mergeConfigs(files ...Config) (Config, error) {
	merged := Config{
		Sources:           make(server.SourceConfigs),
		AuthServices:      make(server.AuthServiceConfigs),
		EmbeddingModels:   make(server.EmbeddingModelConfigs),
		Tools:             make(server.ToolConfigs),
		Prompts:           make(server.PromptConfigs),
		Resources:         make(server.ResourceConfigs),
		ResourceTemplates: make(server.ResourceTemplateConfigs),
		Groups:            make(server.GroupConfigs),
	}

	var conflicts []string
	seenResourceURIs := make(map[string]string)

	for fileIndex, file := range files {
		// Check for conflicts and merge sources
		for name, source := range file.Sources {
			if mergedSource, exists := merged.Sources[name]; exists {
				if !cmp.Equal(mergedSource, source) {
					conflicts = append(conflicts, fmt.Sprintf("source '%s' (file #%d)", name, fileIndex+1))
				}
			} else {
				merged.Sources[name] = source
			}
		}

		// Check for conflicts and merge authServices
		for name, authService := range file.AuthServices {
			if _, exists := merged.AuthServices[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("authService '%s' (file #%d)", name, fileIndex+1))
			} else {
				merged.AuthServices[name] = authService
			}
		}

		// Check for conflicts and merge embeddingModels
		for name, em := range file.EmbeddingModels {
			if _, exists := merged.EmbeddingModels[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("embedding model '%s' (file #%d)", name, fileIndex+1))
			} else {
				merged.EmbeddingModels[name] = em
			}
		}

		// Check for conflicts and merge tools
		for name, tool := range file.Tools {
			if _, exists := merged.Tools[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("tool '%s' (file #%d)", name, fileIndex+1))
			} else {
				merged.Tools[name] = tool
			}
		}

		// Check for conflicts and merge prompts
		for name, prompt := range file.Prompts {
			if _, exists := merged.Prompts[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("prompt '%s' (file #%d)", name, fileIndex+1))
			} else {
				merged.Prompts[name] = prompt
			}
		}

		// Check for conflicts and merge resources (by Name AND URI)
		for name, resource := range file.Resources {
			// Check for Name collision
			if _, exists := merged.Resources[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("resource '%s' (file #%d)", name, fileIndex+1))
				continue
			}

			// Check for URI collision
			if resource.GetURI() != "" {
				if existingName, exists := seenResourceURIs[resource.GetURI()]; exists {
					conflicts = append(conflicts, fmt.Sprintf("resource URI '%s' used by '%s' and '%s' (file #%d)", resource.GetURI(), existingName, name, fileIndex+1))
					continue
				}
				seenResourceURIs[resource.GetURI()] = name
			}

			merged.Resources[name] = resource
		}

		// Check for conflicts and merge resource templates
		for name, rt := range file.ResourceTemplates {
			if _, exists := merged.ResourceTemplates[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("resourceTemplate '%s' (file #%d)", name, fileIndex+1))
			} else {
				// Check for URI collisions with static resources
				uriStr := rt.GetURITemplate()
				if existingName, exists := seenResourceURIs[uriStr]; exists {
					conflicts = append(conflicts, fmt.Sprintf("resourceTemplate URI '%s' used by '%s' and '%s' (file #%d)", rt.GetURITemplate(), existingName, name, fileIndex+1))
				} else {
					seenResourceURIs[uriStr] = name
					merged.ResourceTemplates[name] = rt
				}
			}
		}

		// Check for conflicts and merge groups
		for name, grp := range file.Groups {
			if _, exists := merged.Groups[name]; exists {
				conflicts = append(conflicts, fmt.Sprintf("group '%s' (file #%d)", name, fileIndex+1))
			} else {
				merged.Groups[name] = grp
			}
		}
	}

	// If conflicts were detected, return an error
	if len(conflicts) > 0 {
		return Config{}, fmt.Errorf("resource conflicts detected:\n  - %s\n\nPlease ensure each source, authService, tool, prompt, resource, resourceTemplate and group has a unique name across all files", strings.Join(conflicts, "\n  - "))
	}

	// Ensure only one authService has mcpEnabled = true
	var mcpEnabledAuthServers []string
	for name, authService := range merged.AuthServices {
		if authService.IsMCPEnabled() {
			mcpEnabledAuthServers = append(mcpEnabledAuthServers, name)
		}
	}
	slices.Sort(mcpEnabledAuthServers)
	if len(mcpEnabledAuthServers) > 1 {
		return Config{}, fmt.Errorf("multiple authServices with mcpEnabled=true detected: %s. Only one MCP authorization server is currently supported", strings.Join(mcpEnabledAuthServers, ", "))
	}

	return merged, nil
}

// LoadAndMergeConfigs loads multiple YAML files and merges them
func (p *ConfigParser) LoadAndMergeConfigs(ctx context.Context, filePaths []string) (Config, error) {
	var configs []Config

	for _, filePath := range filePaths {
		buf, err := os.ReadFile(filePath)
		if err != nil {
			return Config{}, fmt.Errorf("unable to read config file at %q: %w", filePath, err)
		}

		absPath, err := filepath.Abs(filePath)
		if err != nil {
			absPath = filePath
		}
		fileCtx := context.WithValue(ctx, resources.BaseDirKey, filepath.Dir(absPath))

		config, err := p.ParseConfig(fileCtx, buf)
		if err != nil {
			return Config{}, fmt.Errorf("unable to parse config file at %q: %w", filePath, err)
		}

		configs = append(configs, config)
	}
	if len(configs) == 0 {
		return Config{}, fmt.Errorf("no YAML files found")
	}
	mergedFile, err := mergeConfigs(configs...)
	if err != nil {
		return Config{}, fmt.Errorf("unable to merge config files: %w", err)
	}
	return mergedFile, nil
}

// GetPathsFromConfigFolder loads all YAML files from a directory and merges them
func GetPathsFromConfigFolder(ctx context.Context, folderPath string) ([]string, error) {
	// Check if directory exists
	info, err := os.Stat(folderPath)
	if err != nil {
		return nil, fmt.Errorf("unable to access config folder at %q: %w", folderPath, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("path %q is not a directory", folderPath)
	}

	// Find all YAML files in the directory
	pattern := filepath.Join(folderPath, "*.yaml")
	yamlFiles, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("error finding YAML files in %q: %w", folderPath, err)
	}

	// Also find .yml files
	ymlPattern := filepath.Join(folderPath, "*.yml")
	ymlFiles, err := filepath.Glob(ymlPattern)
	if err != nil {
		return nil, fmt.Errorf("error finding YML files in %q: %w", folderPath, err)
	}

	// Combine both file lists
	allFiles := append(yamlFiles, ymlFiles...)
	return allFiles, nil
}
