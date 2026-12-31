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

package skills

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/googleapis/mcp-toolbox/cmd/internal"
	"github.com/googleapis/mcp-toolbox/internal/group"
	fileresource "github.com/googleapis/mcp-toolbox/internal/resources/file"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/server/primitives"
	"github.com/googleapis/mcp-toolbox/internal/tools"

	"github.com/spf13/cobra"
)

// skillContent holds the tools and description for a single generated skill.
type skillContent struct {
	tools       map[string]tools.Tool
	description string
}

// skillsCmd is the command for generating skills.
type skillsCmd struct {
	*cobra.Command
	name            string
	description     string
	toolset         string
	group           string
	outputDir       string
	licenseHeader   string
	additionalNotes string
	invocationMode  string
	toolboxVersion  string
}

// NewCommand creates a new Command.
func NewCommand(opts *internal.ToolboxOptions) *cobra.Command {
	cmd := &skillsCmd{}
	cmd.Command = &cobra.Command{
		Use:   "skills-generate",
		Short: "Generate skills from tool configurations",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return run(cmd, opts)
		},
	}

	flags := cmd.Flags()
	internal.ConfigFileFlags(cmd.Command, flags, opts)
	flags.StringVar(&cmd.name, "name", "", "Name of the generated skill.")
	flags.StringVar(&cmd.description, "description", "", "Description of the generated skill. Used as a fallback when a group does not define its own description.")
	flags.StringVar(&cmd.toolset, "toolset", "", "Name of the toolset to convert into a skill. If not provided, all tools will be included.")
	flags.StringVar(&cmd.group, "group", "", "Name of the group to convert into a single skill. Uses the group's description, falling back to --description.")
	flags.StringVar(&cmd.outputDir, "output-dir", "skills", "Directory to output generated skills")
	flags.StringVar(&cmd.licenseHeader, "license-header", "", "Optional license header to prepend to generated node scripts.")
	flags.StringVar(&cmd.additionalNotes, "additional-notes", "", "Additional notes to add under the Usage section of the generated SKILL.md")
	flags.StringVar(&cmd.invocationMode, "invocation-mode", "npx", "Invocation mode for the generated scripts: 'binary' or 'npx'")
	flags.StringVar(&cmd.toolboxVersion, "toolbox-version", opts.VersionNum, "Version of @toolbox-sdk/server to use for npx approach")
	cmd.MarkFlagsMutuallyExclusive("group", "toolset")
	return cmd.Command
}

func run(cmd *skillsCmd, opts *internal.ToolboxOptions) error {
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()

	ctx, shutdown, err := opts.Setup(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = shutdown(ctx)
	}()

	// skills-generate runs offline: source env vars are needed only to make the
	// config YAML parse, never to connect, so unset placeholders resolve to "".
	parser := internal.ConfigParser{AllowMissingEnvVars: true}
	_, err = opts.LoadConfig(ctx, &parser)
	if err != nil {
		return err
	}

	name, err := resolveSkillName(cmd.name, cmd.group, cmd.toolset, opts.PrebuiltConfigs)
	if err != nil {
		opts.Logger.ErrorContext(ctx, err.Error())
		return err
	}
	if err := validatePathSegment("skill name", name); err != nil {
		opts.Logger.ErrorContext(ctx, err.Error())
		return err
	}
	cmd.name = name

	opts.Logger.InfoContext(ctx, "Generating skillagent skills...")

	// Collect the tools and description for each skill to generate.
	skillsToContents, err := cmd.collectContents(ctx, opts)
	if err != nil {
		errMsg := fmt.Errorf("error collecting skill contents: %w", err)
		opts.Logger.ErrorContext(ctx, errMsg.Error())
		return errMsg
	}

	if len(skillsToContents) == 0 {
		opts.Logger.InfoContext(ctx, "No tools found to generate.")
		return nil
	}

	// Iterate over keys to ensure deterministic order
	var skillNames []string
	for name := range skillsToContents {
		skillNames = append(skillNames, name)
	}
	sort.Strings(skillNames)

	// Validate all generated path segments and asset basenames before creating directories.
	if err := validateSkillOutputs(skillNames, skillsToContents, opts); err != nil {
		opts.Logger.ErrorContext(ctx, err.Error())
		return err
	}

	relativeFileAssets, err := collectRelativeFileAssets(ctx, opts)
	if err != nil {
		opts.Logger.ErrorContext(ctx, err.Error())
		return err
	}

	if err := os.MkdirAll(cmd.outputDir, 0755); err != nil {
		errMsg := fmt.Errorf("error creating output directory: %w", err)
		opts.Logger.ErrorContext(ctx, errMsg.Error())
		return errMsg
	}

	for _, skillName := range skillNames {
		content := skillsToContents[skillName]
		allTools := content.tools
		if len(allTools) == 0 {
			opts.Logger.InfoContext(ctx, fmt.Sprintf("No tools found for skill '%s', skipping.", skillName))
			continue
		}

		// Generate the combined skill directory
		skillPath, err := safeJoinWithin(cmd.outputDir, skillName)
		if err != nil {
			errMsg := fmt.Errorf("invalid skill path: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}
		if err := os.MkdirAll(skillPath, 0755); err != nil {
			errMsg := fmt.Errorf("error creating skill directory: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}

		// Generate assets directory
		assetsPath, err := safeJoinWithin(skillPath, "assets")
		if err != nil {
			errMsg := fmt.Errorf("invalid assets path: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}
		if err := os.MkdirAll(assetsPath, 0755); err != nil {
			errMsg := fmt.Errorf("error creating assets dir: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}

		// Generate scripts directory
		scriptsPath, err := safeJoinWithin(skillPath, "scripts")
		if err != nil {
			errMsg := fmt.Errorf("invalid scripts path: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}
		if err := os.MkdirAll(scriptsPath, 0755); err != nil {
			errMsg := fmt.Errorf("error creating scripts dir: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}

		var jsConfigArgs []string
		if len(opts.PrebuiltConfigs) > 0 {
			for _, pc := range opts.PrebuiltConfigs {
				jsConfigArgs = append(jsConfigArgs, `"--prebuilt"`, fmt.Sprintf("%q", pc))
			}
		}

		if opts.ConfigFolder != "" {
			folderName, err := configFolderBaseName(opts.ConfigFolder)
			if err != nil {
				return err
			}
			destFolder, err := safeJoinWithin(assetsPath, folderName)
			if err != nil {
				return err
			}
			if err := copyConfigFolder(ctx, opts.ConfigFolder, destFolder); err != nil {
				return err
			}
			if err := copyRelativeFileAssets(destFolder, relativeFileAssets); err != nil {
				return err
			}
			jsConfigArgs = append(jsConfigArgs, `"--config-folder"`, fmt.Sprintf(`path.join(__dirname, "..", "assets", %q)`, folderName))
		} else if len(opts.Configs) > 0 {
			for _, f := range opts.Configs {
				baseName := filepath.Base(f)
				destPath, err := safeJoinWithin(assetsPath, baseName)
				if err != nil {
					return err
				}
				if err := copyFile(f, destPath); err != nil {
					return err
				}
				jsConfigArgs = append(jsConfigArgs, `"--configs"`, fmt.Sprintf(`path.join(__dirname, "..", "assets", %q)`, baseName))
			}
			if err := copyRelativeFileAssets(assetsPath, relativeFileAssets); err != nil {
				return err
			}
		} else if opts.Config != "" {
			baseName := filepath.Base(opts.Config)
			destPath, err := safeJoinWithin(assetsPath, baseName)
			if err != nil {
				return err
			}
			if err := copyFile(opts.Config, destPath); err != nil {
				return err
			}
			if err := copyRelativeFileAssets(assetsPath, relativeFileAssets); err != nil {
				return err
			}
			jsConfigArgs = append(jsConfigArgs, `"--config"`, fmt.Sprintf(`path.join(__dirname, "..", "assets", %q)`, baseName))
		} else if len(opts.PrebuiltConfigs) == 0 {
			// No config flag was set, so the default tools.yaml in the current
			// directory was loaded. Bundle it like an explicit --config so the
			// generated scripts do not depend on the directory they are run from.
			const defaultConfig = "tools.yaml"
			destPath, err := safeJoinWithin(assetsPath, defaultConfig)
			if err != nil {
				return err
			}
			if err := copyFile(defaultConfig, destPath); err != nil {
				return err
			}
			if err := copyRelativeFileAssets(assetsPath, relativeFileAssets); err != nil {
				return err
			}
			jsConfigArgs = append(jsConfigArgs, `"--config"`, fmt.Sprintf(`path.join(__dirname, "..", "assets", %q)`, defaultConfig))
		}

		configArgsStr := strings.Join(jsConfigArgs, ", ")

		// Iterate over keys to ensure deterministic order
		var toolNames []string
		for name := range allTools {
			toolNames = append(toolNames, name)
		}
		sort.Strings(toolNames)

		for _, toolName := range toolNames {
			// Generate wrapper script in scripts directory
			scriptContent, err := generateScriptContent(toolName, configArgsStr, cmd.licenseHeader, cmd.invocationMode, cmd.toolboxVersion, parser.OptionalEnvVars)
			if err != nil {
				errMsg := fmt.Errorf("error generating script content for %s: %w", toolName, err)
				opts.Logger.ErrorContext(ctx, errMsg.Error())
				return errMsg
			}

			scriptFilename, err := safeJoinWithin(scriptsPath, fmt.Sprintf("%s.js", toolName))
			if err != nil {
				errMsg := fmt.Errorf("invalid script path for %s: %w", toolName, err)
				opts.Logger.ErrorContext(ctx, errMsg.Error())
				return errMsg
			}
			if err := os.WriteFile(scriptFilename, []byte(scriptContent), 0755); err != nil {
				errMsg := fmt.Errorf("error writing script %s: %w", scriptFilename, err)
				opts.Logger.ErrorContext(ctx, errMsg.Error())
				return errMsg
			}
		}

		// Generate SKILL.md
		skillContent, err := generateSkillMarkdown(skillName, content.description, cmd.additionalNotes, allTools, parser.EnvVars)
		if err != nil {
			errMsg := fmt.Errorf("error generating SKILL.md content: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}
		skillMdPath, err := safeJoinWithin(skillPath, "SKILL.md")
		if err != nil {
			errMsg := fmt.Errorf("invalid SKILL.md path: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}
		if err := os.WriteFile(skillMdPath, []byte(skillContent), 0644); err != nil {
			errMsg := fmt.Errorf("error writing SKILL.md: %w", err)
			opts.Logger.ErrorContext(ctx, errMsg.Error())
			return errMsg
		}

		opts.Logger.InfoContext(ctx, fmt.Sprintf("Successfully generated skill '%s' with %d tools.", skillName, len(allTools)))
	}

	return nil
}

// resolveSkillName returns the explicit --name when set. Otherwise, in the
// single-skill modes it defaults to the --group or --toolset name, and for
// prebuilt generation it defaults to the config name when exactly one
// --prebuilt config is given. Any other case requires --name.
func resolveSkillName(name, group, toolset string, prebuiltConfigs []string) (string, error) {
	if name != "" {
		return name, nil
	}
	if group != "" {
		return group, nil
	}
	if toolset != "" {
		return toolset, nil
	}
	if len(prebuiltConfigs) == 1 {
		return strings.ReplaceAll(prebuiltConfigs[0], "/", "-"), nil
	}
	return "", fmt.Errorf("--name is required unless --group or --toolset is set, or exactly one --prebuilt config is provided")
}

func (c *skillsCmd) collectContents(ctx context.Context, opts *internal.ToolboxOptions) (map[string]skillContent, error) {
	// Initialize tools and groups only; skills generation does not need live
	// sources, auth services, or embedding models.
	toolsMap, groupsMap, err := server.InitializeOfflineConfigs(ctx, opts.Cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize resources: %w", err)
	}

	return c.buildSkillContents(toolsMap, groupsMap)
}

// buildSkillContents maps each skill name to the tools and description it should
// be generated with. In group mode, a group's own description takes precedence
// over the --description flag, which acts as a fallback.
func (c *skillsCmd) buildSkillContents(toolsMap map[string]tools.Tool, groupsMap map[string]group.Group) (map[string]skillContent, error) {
	primitiveMgr := primitives.NewPrimitiveManager(nil, nil, nil, toolsMap, nil, nil, nil, groupsMap)

	skillsToContents := make(map[string]skillContent)

	getToolsFromGroup := func(g group.Group) map[string]tools.Tool {
		groupTools := make(map[string]tools.Tool)
		for _, name := range g.ToolNames {
			if tool, ok := toolsMap[name]; ok {
				groupTools[name] = tool
			}
		}
		return groupTools
	}

	if c.group != "" {
		g, ok := primitiveMgr.GetGroup(c.group)
		if !ok {
			return nil, fmt.Errorf("group %q not found", c.group)
		}

		skillsToContents[c.name] = skillContent{tools: getToolsFromGroup(g), description: c.descriptionFor(g)}
		return skillsToContents, nil
	}

	if c.toolset != "" {
		g, ok := primitiveMgr.GetGroup(c.toolset)
		if !ok {
			return nil, fmt.Errorf("toolset %q not found", c.toolset)
		}

		skillsToContents[c.name] = skillContent{tools: getToolsFromGroup(g), description: c.description}
		return skillsToContents, nil
	}

	if len(groupsMap) <= 1 {
		// Default to all tools if no named group found. The default nameless
		// group's description (if any) takes precedence over the flag.
		skillsToContents[c.name] = skillContent{tools: toolsMap, description: c.descriptionFor(groupsMap[""])}
		return skillsToContents, nil
	}

	// One skill per group
	for gName, g := range groupsMap {
		if gName == "" {
			continue
		}
		skillName := fmt.Sprintf("%s-%s", c.name, gName)
		skillsToContents[skillName] = skillContent{tools: getToolsFromGroup(g), description: c.descriptionFor(g)}
	}

	return skillsToContents, nil
}

// descriptionFor returns the group's own description when set, falling back to
// the --description flag otherwise.
func (c *skillsCmd) descriptionFor(g group.Group) string {
	if g.Description != "" {
		return g.Description
	}
	return c.description
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0644)
}

// copyConfigFolder copies only the files that --config-folder loads (see
// internal.GetPathsFromConfigFolder), so other files in the folder are not
// bundled into the skill assets.
func copyConfigFolder(ctx context.Context, src, dst string) error {
	paths, err := internal.GetPathsFromConfigFolder(ctx, src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			continue
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		destPath, err := safeJoinWithin(dst, rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}
		if err := copyFile(p, destPath); err != nil {
			return err
		}
	}
	return nil
}

// relativeFileAsset represents a relative `type: file` resource file to bundle
// alongside its owning configuration file inside the skill's assets directory.
type relativeFileAsset struct {
	srcPath string
	relPath string
}

// collectRelativeFileAssets resolves and validates local files referenced by
// relative `type: file` resources in the bundled configuration files.
func collectRelativeFileAssets(ctx context.Context, opts *internal.ToolboxOptions) ([]relativeFileAsset, error) {
	if len(opts.Cfg.ResourceConfigs) == 0 {
		return nil, nil
	}

	allowedBaseDirs := make(map[string]struct{})
	seenTargets := make(map[string]string)

	switch {
	case opts.ConfigFolder != "":
		absFolder, err := filepath.Abs(opts.ConfigFolder)
		if err != nil {
			return nil, fmt.Errorf("resolving config folder %q: %w", opts.ConfigFolder, err)
		}
		allowedBaseDirs[filepath.Clean(absFolder)] = struct{}{}

		cfgPaths, err := internal.GetPathsFromConfigFolder(ctx, opts.ConfigFolder)
		if err != nil {
			return nil, err
		}
		for _, p := range cfgPaths {
			info, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if info.IsDir() {
				continue
			}
			rel, err := filepath.Rel(opts.ConfigFolder, p)
			if err != nil {
				return nil, err
			}
			absP, err := filepath.Abs(p)
			if err != nil {
				return nil, err
			}
			seenTargets[assetTargetKey(rel)] = absP
		}
	case len(opts.Configs) > 0:
		for _, f := range opts.Configs {
			absF, err := filepath.Abs(f)
			if err != nil {
				return nil, fmt.Errorf("resolving config file %q: %w", f, err)
			}
			allowedBaseDirs[filepath.Clean(filepath.Dir(absF))] = struct{}{}
			seenTargets[assetTargetKey(filepath.Base(f))] = absF
		}
	case opts.Config != "":
		absF, err := filepath.Abs(opts.Config)
		if err != nil {
			return nil, fmt.Errorf("resolving config file %q: %w", opts.Config, err)
		}
		allowedBaseDirs[filepath.Clean(filepath.Dir(absF))] = struct{}{}
		seenTargets[assetTargetKey(filepath.Base(opts.Config))] = absF
	case len(opts.PrebuiltConfigs) == 0:
		absF, err := filepath.Abs("tools.yaml")
		if err != nil {
			return nil, fmt.Errorf("resolving default tools.yaml: %w", err)
		}
		allowedBaseDirs[filepath.Clean(filepath.Dir(absF))] = struct{}{}
		seenTargets[assetTargetKey("tools.yaml")] = absF
	default:
		// Prebuilt-only mode does not bundle local config files.
		return nil, nil
	}

	resourceNames := make([]string, 0, len(opts.Cfg.ResourceConfigs))
	for name := range opts.Cfg.ResourceConfigs {
		resourceNames = append(resourceNames, name)
	}
	sort.Strings(resourceNames)

	var assets []relativeFileAsset
	for _, name := range resourceNames {
		fc, ok := opts.Cfg.ResourceConfigs[name].(*fileresource.Config)
		if !ok || fc == nil || fc.Path == "" || filepath.IsAbs(fc.Path) {
			continue
		}
		if fc.BaseDir() == "" {
			continue
		}
		absBaseDir, err := filepath.Abs(fc.BaseDir())
		if err != nil {
			return nil, fmt.Errorf("resolving base directory for file resource %q: %w", name, err)
		}
		absBaseDir = filepath.Clean(absBaseDir)
		if _, allowed := allowedBaseDirs[absBaseDir]; !allowed {
			continue
		}

		cleanRel := filepath.Clean(fc.Path)
		if !filepath.IsLocal(fc.Path) || !filepath.IsLocal(cleanRel) || cleanRel == "." {
			return nil, fmt.Errorf("file resource %q has unsafe relative path %q", name, fc.Path)
		}

		srcPath := filepath.Join(absBaseDir, cleanRel)
		resolvedBaseDir := absBaseDir
		if evalBase, err := filepath.EvalSymlinks(absBaseDir); err == nil {
			resolvedBaseDir = evalBase
		}

		resolvedSrc, err := filepath.EvalSymlinks(srcPath)
		if err != nil {
			return nil, fmt.Errorf("resolving file resource %q (%q): %w", name, fc.Path, err)
		}

		relResolved, err := filepath.Rel(resolvedBaseDir, resolvedSrc)
		if err != nil || !filepath.IsLocal(relResolved) || relResolved == "." {
			return nil, fmt.Errorf("file resource %q path %q escapes config directory %q", name, fc.Path, absBaseDir)
		}

		if err := fileresource.ValidateExtension(srcPath); err != nil {
			return nil, fmt.Errorf("file resource %q (%q): %w", name, fc.Path, err)
		}
		if err := fileresource.ValidateExtension(resolvedSrc); err != nil {
			return nil, fmt.Errorf("file resource %q (%q): %w", name, fc.Path, err)
		}

		info, err := os.Stat(resolvedSrc)
		if err != nil {
			return nil, fmt.Errorf("stat file resource %q (%q): %w", name, fc.Path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("file resource %q path %q is not a regular file", name, fc.Path)
		}

		key := assetTargetKey(cleanRel)
		// Copy the same file again if it is listed twice: the names may differ in
		// case, and case-sensitive file systems need both.
		if prevSrc, exists := seenTargets[key]; exists && !sameFile(prevSrc, resolvedSrc) {
			return nil, fmt.Errorf("file resource %q path %q conflicts with bundled asset from %q", name, cleanRel, prevSrc)
		}
		seenTargets[key] = resolvedSrc
		assets = append(assets, relativeFileAsset{
			srcPath: resolvedSrc,
			relPath: cleanRel,
		})
	}

	return assets, nil
}

func copyRelativeFileAssets(destDir string, assets []relativeFileAsset) error {
	for _, asset := range assets {
		destPath, err := safeJoinWithin(destDir, asset.relPath)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}
		if err := copyFile(asset.srcPath, destPath); err != nil {
			return err
		}
	}
	return nil
}

func assetTargetKey(relPath string) string {
	return strings.ToLower(filepath.ToSlash(filepath.Clean(relPath)))
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return false
	}
	return os.SameFile(infoA, infoB)
}

func validateSkillOutputs(skillNames []string, skillsToContents map[string]skillContent, opts *internal.ToolboxOptions) error {
	for _, skillName := range skillNames {
		if err := validatePathSegment("skill name", skillName); err != nil {
			return err
		}
		for toolName := range skillsToContents[skillName].tools {
			if err := validatePathSegment("tool name", toolName); err != nil {
				return err
			}
		}
	}
	if opts.ConfigFolder != "" {
		if _, err := configFolderBaseName(opts.ConfigFolder); err != nil {
			return err
		}
		return nil
	}
	seenConfigBases := make(map[string]string, len(opts.Configs))
	for _, f := range opts.Configs {
		baseName := filepath.Base(f)
		if err := validatePathSegment("config file", baseName); err != nil {
			return err
		}
		key := strings.ToLower(baseName)
		if prev, exists := seenConfigBases[key]; exists {
			return fmt.Errorf("duplicate config file base name %q from %q and %q", baseName, prev, f)
		}
		seenConfigBases[key] = f
	}
	if opts.Config != "" {
		return validatePathSegment("config file", filepath.Base(opts.Config))
	}
	return nil
}

func configFolderBaseName(configFolder string) (string, error) {
	absFolder, err := filepath.Abs(configFolder)
	if err != nil {
		return "", fmt.Errorf("resolving config folder %q: %w", configFolder, err)
	}
	baseName := filepath.Base(absFolder)
	if err := validatePathSegment("config folder", baseName); err != nil {
		return "", err
	}
	return baseName, nil
}

func validatePathSegment(kind, name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid %s %q: must be a non-empty path segment", kind, name)
	}
	if strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) != -1 {
		return fmt.Errorf("invalid %s %q: must not contain path separators or control characters", kind, name)
	}
	if !filepath.IsLocal(name) {
		return fmt.Errorf("invalid %s %q: must be a local path segment", kind, name)
	}
	return nil
}

func safeJoinWithin(baseDir string, elem ...string) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolving base directory %q: %w", baseDir, err)
	}
	joined := filepath.Join(append([]string{absBase}, elem...)...)
	absTarget, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("resolving target path %q: %w", joined, err)
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", fmt.Errorf("checking containment for %q: %w", absTarget, err)
	}
	if rel == "." || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("path %q escapes base directory %q", filepath.Join(elem...), baseDir)
	}
	return absTarget, nil
}
