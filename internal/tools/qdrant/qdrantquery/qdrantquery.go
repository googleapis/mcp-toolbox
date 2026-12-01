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

package qdrantquery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"text/template"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/qdrant/qdrantcommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

const resourceType string = "qdrant-query"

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
	QueryPoints(context.Context, string, map[string]any) ([]any, error)
}

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string                `yaml:"type" validate:"required"`
	Source           string                `yaml:"source" validate:"required"`
	Collection       string                `yaml:"collection" validate:"required"`
	VectorParameter  string                `yaml:"vectorParameter" validate:"required"`
	Using            string                `yaml:"using"`
	Filter           string                `yaml:"filter"`
	Limit            int                   `yaml:"limit"`
	Parameters       parameters.Parameters `yaml:"parameters"`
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
	if err := qdrantcommon.ValidateVectorParameter(cfg.Parameters, cfg.VectorParameter); err != nil {
		return nil, err
	}
	if cfg.Limit < 0 {
		return nil, fmt.Errorf("limit must not be negative, got %d", cfg.Limit)
	}
	if _, err := template.New("filter").Funcs(template.FuncMap{"json": json.Marshal}).Parse(cfg.Filter); err != nil {
		return nil, fmt.Errorf("invalid filter: %w", err)
	}
	allParameters, paramManifest, err := parameters.ProcessParameters(nil, cfg.Parameters)
	if err != nil {
		return nil, err
	}
	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewReadOnlyAnnotations),
			tools.Manifest{Description: cfg.Description, Parameters: paramManifest, AuthRequired: cfg.AuthRequired},
			allParameters,
		),
	}, nil
}

var _ tools.Tool = Tool{}

type Tool struct {
	tools.BaseTool[Config]
}

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	paramsMap := params.AsMap()
	vector := paramsMap[t.Cfg.VectorParameter]
	if err := qdrantcommon.CheckVector(vector); err != nil {
		return nil, util.NewAgentError("invalid vector", err)
	}

	request := map[string]any{
		"query":        vector,
		"with_payload": true,
	}
	if t.Cfg.Using != "" {
		request["using"] = t.Cfg.Using
	}
	if t.Cfg.Limit > 0 {
		request["limit"] = t.Cfg.Limit
	}
	if t.Cfg.Filter != "" {
		filter, err := parameters.PopulateTemplateWithJSON("QdrantQueryFilter", t.Cfg.Filter, paramsMap)
		if err != nil {
			return nil, util.NewAgentError("unable to populate filter", err)
		}
		if !json.Valid([]byte(filter)) {
			return nil, util.NewAgentError(fmt.Sprintf("filter is not valid JSON after inserting parameters: %s", filter), nil)
		}
		request["filter"] = json.RawMessage(filter)
	}

	resp, err := source.QueryPoints(ctx, t.Cfg.Collection, request)
	if err != nil {
		return nil, util.ProcessGeneralError(err)
	}
	return resp, nil
}

func (t Tool) ToConfig() tools.ToolConfig {
	return t.Cfg
}

func (t Tool) ValidateSource(source sources.Source) error {
	if _, ok := source.(compatibleSource); !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return nil
}
