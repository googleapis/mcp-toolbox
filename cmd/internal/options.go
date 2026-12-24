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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/prebuiltconfigs"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/telemetry"
	"github.com/googleapis/mcp-toolbox/internal/util"

	"golang.org/x/mod/semver"
)

type IOStreams struct {
	In     io.Reader
	Out    io.Writer
	ErrOut io.Writer
}

// ToolboxOptions holds dependencies shared by all commands.
type ToolboxOptions struct {
	IOStreams       IOStreams
	Logger          log.Logger
	Cfg             server.ServerConfig
	Config          string
	Configs         []string
	ConfigFolder    string
	PrebuiltConfigs []string
	AllowlistFile   string
	VersionNum      string
}

// Option defines a function that modifies the ToolboxOptions struct.
type Option func(*ToolboxOptions)

// githubReleasesURL is the endpoint used to check for latest Toolbox release on startup.
var githubReleasesURL = "https://api.github.com/repos/googleapis/mcp-toolbox/releases/latest"

const (
	// allowedSourcesEnvVar holds a comma-separated allowlist of source types.
	// When it is unset or empty, every source type is allowed.
	allowedSourcesEnvVar = "TOOLBOX_ALLOWED_SOURCES"
	// disallowedToolsEnvVar holds a comma-separated denylist of tool types.
	// When it is unset or empty, every tool type is allowed.
	disallowedToolsEnvVar = "TOOLBOX_DISALLOWED_TOOLS"
)

// NewToolboxOptions creates a new instance with defaults, then applies any
// provided options.
func NewToolboxOptions(opts ...Option) *ToolboxOptions {
	o := &ToolboxOptions{
		IOStreams: IOStreams{
			In:     os.Stdin,
			Out:    os.Stdout,
			ErrOut: os.Stderr,
		},
	}

	for _, opt := range opts {
		opt(o)
	}
	return o
}

// Apply allows you to update an EXISTING ToolboxOptions instance.
// This is useful for "late binding".
func (o *ToolboxOptions) Apply(opts ...Option) {
	for _, opt := range opts {
		opt(o)
	}
}

// WithIOStreams updates the IO streams.
func WithIOStreams(out, err io.Writer) Option {
	return func(o *ToolboxOptions) {
		o.IOStreams.Out = out
		o.IOStreams.ErrOut = err
	}
}

// Setup create logger and telemetry instrumentations.
func (opts *ToolboxOptions) Setup(ctx context.Context) (context.Context, func(context.Context) error, error) {
	// If stdio, set logger's out stream (usually DEBUG and INFO logs) to
	// errStream
	loggerOut := opts.IOStreams.Out
	if opts.Cfg.Stdio {
		loggerOut = opts.IOStreams.ErrOut
	}

	// Handle logger separately from config
	logger, err := log.NewLogger(opts.Cfg.LoggingFormat.String(), opts.Cfg.LogLevel.String(), loggerOut, opts.IOStreams.ErrOut)
	if err != nil {
		return ctx, nil, fmt.Errorf("unable to initialize logger: %w", err)
	}

	ctx = util.WithLogger(ctx, logger)
	opts.Logger = logger

	// Set the user agent before LoadConfig, so that Secret Manager calls made
	// while parsing the config also send the Toolbox user agent.
	userAgent := opts.Cfg.Version
	if len(opts.Cfg.UserAgentMetadata) > 0 {
		userAgent += "+" + strings.Join(opts.Cfg.UserAgentMetadata, "+")
	}
	ctx = util.WithUserAgent(ctx, userAgent)

	ctx = util.WithIgnoreUnknownTools(ctx, opts.Cfg.IgnoreUnknownTools)

	opts.loadRestrictionsFromEnv()

	logger.InfoContext(ctx, fmt.Sprintf("Starting MCP Toolbox for Databases version %s", opts.Cfg.Version))

	go opts.checkVersion(context.WithoutCancel(ctx))

	// Set up OpenTelemetry
	otelShutdown, err := telemetry.SetupOTel(ctx, opts.Cfg.Version, opts.Cfg.TelemetryOTLP, opts.Cfg.TelemetryGCP, opts.Cfg.TelemetryGCPProject, opts.Cfg.TelemetryServiceName)
	if err != nil {
		errMsg := fmt.Errorf("error setting up OpenTelemetry: %w", err)
		logger.ErrorContext(ctx, errMsg.Error())
		return ctx, nil, errMsg
	}

	shutdownFunc := func(ctx context.Context) error {
		err := otelShutdown(ctx)
		if err != nil {
			errMsg := fmt.Errorf("error shutting down OpenTelemetry: %w", err)
			logger.ErrorContext(ctx, errMsg.Error())
			return err
		}
		return nil
	}

	instrumentation, err := telemetry.CreateTelemetryInstrumentation(opts.Cfg.Version)
	if err != nil {
		errMsg := fmt.Errorf("unable to create telemetry instrumentation: %w", err)
		logger.ErrorContext(ctx, errMsg.Error())
		return ctx, shutdownFunc, errMsg
	}

	ctx = util.WithInstrumentation(ctx, instrumentation)

	return ctx, shutdownFunc, nil
}

// GetCustomConfigFiles retrieves the list of custom config file paths
func (opts *ToolboxOptions) GetCustomConfigFiles(ctx context.Context) ([]string, bool, error) {
	// Determine if Custom Files should be loaded
	// Check for explicit custom flags
	isCustomConfigured := opts.Config != "" || len(opts.Configs) > 0 || opts.ConfigFolder != ""

	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return nil, isCustomConfigured, err
	}

	// Load Custom Configurations
	if isCustomConfigured {
		if len(opts.Configs) > 0 {
			// Use tools-files
			logger.InfoContext(ctx, fmt.Sprintf("retrieving %d tool configuration files", len(opts.Configs)))
			return opts.Configs, isCustomConfigured, nil
		} else if opts.ConfigFolder != "" {
			// Use tools-folder
			allFiles, err := GetPathsFromConfigFolder(ctx, opts.ConfigFolder)
			return allFiles, isCustomConfigured, err
		} else {
			// use tools-file
			return []string{opts.Config}, isCustomConfigured, nil
		}
	}

	// Determine if default 'tools.yaml' should be used (No prebuilt AND No custom flags)
	useDefaultConfig := len(opts.PrebuiltConfigs) == 0
	if useDefaultConfig {
		// else we will add the default path regardless
		return []string{"tools.yaml"}, true, nil
	}

	// no custom config files are found
	// server are likely using prebuilt configs
	return []string{}, false, nil
}

// LoadConfig checks and merge files that should be loaded into the server
func (opts *ToolboxOptions) LoadConfig(ctx context.Context, parser *ConfigParser) (bool, error) {
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return false, err
	}

	if opts.AllowlistFile != "" && len(opts.PrebuiltConfigs) == 0 {
		err := errors.New("--allowlist-file can only be used with --prebuilt")
		logger.ErrorContext(ctx, err.Error())
		return false, err
	}

	// get all the file paths for custom config file
	filesPaths, isCustomConfigured, err := opts.GetCustomConfigFiles(ctx)
	if err != nil {
		return isCustomConfigured, err
	}

	var allConfigs []Config

	// Load Prebuilt Configuration
	if len(opts.PrebuiltConfigs) > 0 {
		slices.Sort(opts.PrebuiltConfigs)
		sourcesList := strings.Join(opts.PrebuiltConfigs, ", ")
		logMsg := fmt.Sprintf("Using prebuilt tool configurations for: %s", sourcesList)
		logger.InfoContext(ctx, logMsg)
		logger.WarnContext(ctx, "These prebuilt configs are intended for 'build-time' use cases, where agents are helping trusted developers build things. They are not secure enough for 'run time' use cases, where the agent will be talking to potentially untrusted developers.")

		// Group the requested toolsets by prebuilt config, so that several
		// toolsets of one prebuilt config (e.g. "mysql/data,mysql/monitor") are
		// loaded as one config instead of as separate configs whose shared
		// tools would collide when merged.
		var prebuiltOrder, seenConfigNames []string
		requestedToolsets := make(map[string][]string)
		loadWholeConfig := make(map[string]bool)
		for _, configName := range opts.PrebuiltConfigs {
			if !strings.Contains(configName, "/") {
				for _, sep := range []string{".", ":", "@"} {
					if strings.Contains(configName, sep) {
						parts := strings.SplitN(configName, sep, 2)
						if slices.Contains(prebuiltconfigs.GetPrebuiltSources(), parts[0]) {
							errMsg := fmt.Errorf("invalid prebuilt config format '%s'. Did you mean '%s/%s'? Use '/' to specify a toolset", configName, parts[0], parts[1])
							logger.ErrorContext(ctx, errMsg.Error())
							return isCustomConfigured, errMsg
						}
					}
				}
			}

			if slices.Contains(seenConfigNames, configName) {
				errMsg := fmt.Errorf("resource conflicts detected: prebuilt configuration '%s' is specified more than once", configName)
				logger.ErrorContext(ctx, errMsg.Error())
				return isCustomConfigured, errMsg
			}
			seenConfigNames = append(seenConfigNames, configName)

			sourceName, toolsetName, _ := strings.Cut(configName, "/")
			if _, seen := requestedToolsets[sourceName]; !seen && !loadWholeConfig[sourceName] {
				prebuiltOrder = append(prebuiltOrder, sourceName)
			}
			if toolsetName == "" {
				loadWholeConfig[sourceName] = true
			} else {
				requestedToolsets[sourceName] = append(requestedToolsets[sourceName], toolsetName)
			}
		}

		for _, sourceName := range prebuiltOrder {
			buf, err := prebuiltconfigs.Get(sourceName)
			if err != nil {
				logger.ErrorContext(ctx, err.Error())
				return isCustomConfigured, err
			}

			// Parse into Config struct
			parsed, err := parser.ParseConfig(ctx, buf)
			if err != nil {
				errMsg := fmt.Errorf("unable to parse prebuilt tool configuration for '%s': %w", sourceName, err)
				logger.ErrorContext(ctx, errMsg.Error())
				return isCustomConfigured, errMsg
			}

			// Every requested toolset must exist, even when the whole config is
			// also requested and no filtering is needed.
			if toolsetNames := requestedToolsets[sourceName]; len(toolsetNames) > 0 {
				filteredTools := make(server.ToolConfigs)
				filteredGroups := make(server.GroupConfigs)
				for _, toolsetName := range toolsetNames {
					// Legacy toolsets are folded into groups at unmarshal, so the
					// named toolset resolves as a group.
					targetGroup, exists := parsed.Groups[toolsetName]
					if !exists {
						var available []string
						for k := range parsed.Groups {
							if k == "" {
								continue
							}
							available = append(available, k)
						}
						slices.Sort(available)
						errMsg := fmt.Errorf("toolset '%s' not found in prebuilt configuration '%s'. Available toolsets: %s", toolsetName, sourceName, strings.Join(available, ", "))
						logger.ErrorContext(ctx, errMsg.Error())
						return isCustomConfigured, errMsg
					}

					// Keep only the tools of the requested toolsets
					for _, tName := range targetGroup.ToolNames {
						if tCfg, tExists := parsed.Tools[tName]; tExists {
							filteredTools[tName] = tCfg
						}
					}
					filteredGroups[toolsetName] = targetGroup
				}
				// Loading the whole config already includes every toolset of it.
				if !loadWholeConfig[sourceName] {
					parsed.Tools = filteredTools
					parsed.Groups = filteredGroups
				}
			}

			allConfigs = append(allConfigs, parsed)
		}
	}

	// Load Custom Configurations
	if isCustomConfigured {
		customTools, err := parser.LoadAndMergeConfigs(ctx, filesPaths)
		if err != nil {
			logger.ErrorContext(ctx, err.Error())
			return isCustomConfigured, err
		}
		allConfigs = append(allConfigs, customTools)
	}

	// Modify version string based on loaded configurations
	if len(opts.PrebuiltConfigs) > 0 {
		tag := "prebuilt"
		if isCustomConfigured {
			tag = "custom"
		}
		// prebuiltConfigs is already sorted above
		for _, configName := range opts.PrebuiltConfigs {
			sanitizedConfigName := strings.ReplaceAll(configName, "/", ".")
			opts.Cfg.Version += fmt.Sprintf("+%s.%s", tag, sanitizedConfigName)
		}
	}

	// Merge Everything
	// This will error if custom tools collide with prebuilt tools
	finalConfig, err := mergeConfigs(allConfigs...)
	if err != nil {
		logger.ErrorContext(ctx, err.Error())
		return isCustomConfigured, err
	}

	// Apply the allowlist after merging the prebuilt configs.
	if opts.AllowlistFile != "" {
		allowlist, err := LoadAllowlist(opts.AllowlistFile)
		if err != nil {
			logger.ErrorContext(ctx, err.Error())
			return isCustomConfigured, err
		}
		logger.InfoContext(ctx, fmt.Sprintf("Applying allowlist from %q", opts.AllowlistFile))
		finalConfig = applyAllowlist(ctx, logger, finalConfig, allowlist)
	}

	opts.Cfg.SourceConfigs = finalConfig.Sources
	opts.Cfg.AuthServiceConfigs = finalConfig.AuthServices
	opts.Cfg.EmbeddingModelConfigs = finalConfig.EmbeddingModels
	opts.Cfg.ToolConfigs = finalConfig.Tools
	opts.Cfg.PromptConfigs = finalConfig.Prompts
	opts.Cfg.ResourceConfigs = finalConfig.Resources
	opts.Cfg.ResourceTemplateConfigs = finalConfig.ResourceTemplates
	opts.Cfg.GroupConfigs = finalConfig.Groups

	return isCustomConfigured, nil
}

// checkVersion checks the current version of the Toolbox against the latest release on GitHub
// and logs a warning if a newer version is available.
func (opts *ToolboxOptions) checkVersion(ctx context.Context) {

	if opts.Cfg.DisableVersionCheck {
		opts.Logger.DebugContext(ctx, "Skipping version check (disabled)")
		return
	}

	if opts.VersionNum == "" {
		opts.Logger.DebugContext(ctx, "Unable to determine current Toolbox version (skipping version check)")
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, time.Second*3)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, "GET", githubReleasesURL, nil)
	if err != nil {
		opts.Logger.DebugContext(ctx, fmt.Sprintf("Unable to query latest Toolbox version: %v (skipping version check)", err))
		return
	}

	req.Header.Set("User-Agent", "mcp-toolbox")
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		opts.Logger.DebugContext(ctx, fmt.Sprintf("Unable to query latest Toolbox version: %v (skipping version check)", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		opts.Logger.DebugContext(ctx, fmt.Sprintf("Unable to query latest Toolbox version: received status code %d (skipping version check)", resp.StatusCode))
		return
	}

	var rel struct {
		TagName string `json:"tag_name"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		opts.Logger.DebugContext(ctx, fmt.Sprintf("Unable to query latest Toolbox version: %v (skipping version check)", err))
		return
	}
	latest := rel.TagName
	current := "v" + opts.VersionNum

	if semver.Compare(latest, current) > 0 {
		opts.Logger.InfoContext(ctx, fmt.Sprintf("A newer version of MCP Toolbox is available: (%s -> %s). Visit https://github.com/googleapis/mcp-toolbox/releases to view the latest release.", current, latest))
	}
}

// loadRestrictionsFromEnv reads the source and tool type restrictions from
// TOOLBOX_ALLOWED_SOURCES and TOOLBOX_DISALLOWED_TOOLS into opts.Cfg.
func (opts *ToolboxOptions) loadRestrictionsFromEnv() {
	if items := parseCommaSeparatedList(os.Getenv(allowedSourcesEnvVar)); len(items) > 0 {
		opts.Cfg.AllowedSources = items
	}
	if items := parseCommaSeparatedList(os.Getenv(disallowedToolsEnvVar)); len(items) > 0 {
		opts.Cfg.DisallowedTools = items
	}
}

// parseCommaSeparatedList splits a comma-separated string, trims surrounding
// whitespace from each entry, and drops empty entries.
func parseCommaSeparatedList(v string) []string {
	var items []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			items = append(items, s)
		}
	}
	return items
}
