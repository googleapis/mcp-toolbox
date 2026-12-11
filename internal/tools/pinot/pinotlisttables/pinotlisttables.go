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

package pinotlisttables

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/pinot/pinoterrors"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

const resourceType string = "pinot-list-tables"

const (
	tableNamesKey   string = "table_names"
	outputFormatKey string = "output_format"
)

func init() {
	if !tools.Register(resourceType, newConfig) {
		panic(fmt.Sprintf("tool type %q already registered", resourceType))
	}
}

func newConfig(ctx context.Context, name string, decoder *yaml.Decoder) (tools.ToolConfig, error) {
	actual := Config{ConfigBase: tools.ConfigBase{Name: name}}
	if err := decoder.DecodeContext(ctx, &actual); err != nil {
		return nil, err
	}
	return actual, nil
}

type compatibleSource interface {
	HasController() bool
	ListTables(ctx context.Context, tableNames []string, namesOnly bool) ([]any, error)
}

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`
}

var _ tools.ToolConfig = Config{}

func (cfg Config) ToolConfigType() string {
	return resourceType
}

func (cfg Config) GetSourceName() string {
	return cfg.Source
}

func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}

	params := parameters.Parameters{
		parameters.NewStringParameter(tableNamesKey, "Optional: A comma-separated list of table names. If empty, all tables in the database are listed.", parameters.WithStringDefault("")),
		parameters.NewStringParameter(outputFormatKey, "Optional: Use 'simple' for table names only or 'detailed' for each table's columns and primary key.", parameters.WithStringDefault("detailed"), parameters.WithStringAllowedValues([]any{"simple", "detailed"})),
	}

	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewReadOnlyAnnotations),
			tools.Manifest{Description: cfg.Description, Parameters: params.Manifest(), AuthRequired: cfg.AuthRequired},
			params,
		),
	}, nil
}

var _ tools.Tool = Tool{}

type Tool struct {
	tools.BaseTool[Config]
}

func (t Tool) ToConfig() tools.ToolConfig {
	return t.Cfg
}

// ValidateSource rejects a source without a controller URL when the tool is
// loaded, rather than on every call.
func (t Tool) ValidateSource(source sources.Source) error {
	s, ok := source.(compatibleSource)
	if !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	if !s.HasController() {
		return fmt.Errorf("invalid source for %q tool: source %q has no controllerUrl, which listing tables requires", t.Cfg.Type, t.Cfg.Source)
	}
	return nil
}

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	paramsMap := params.AsMap()
	raw, ok := paramsMap[tableNamesKey].(string)
	if !ok {
		return nil, util.NewAgentError(fmt.Sprintf("invalid '%s' parameter; expected a string", tableNamesKey), nil)
	}
	outputFormat, ok := paramsMap[outputFormatKey].(string)
	if !ok || (outputFormat != "simple" && outputFormat != "detailed") {
		return nil, util.NewAgentError(fmt.Sprintf("invalid '%s' parameter %v; expected 'simple' or 'detailed'", outputFormatKey, paramsMap[outputFormatKey]), nil)
	}

	resp, err := source.ListTables(ctx, splitTableNames(raw), outputFormat == "simple")
	if err != nil {
		return nil, pinoterrors.ToToolboxError(err)
	}
	return resp, nil
}

// splitTableNames splits a comma-separated list, dropping empty entries.
func splitTableNames(raw string) []string {
	var names []string
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}
