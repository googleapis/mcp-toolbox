// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package lookergetexplore

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	yaml "github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"

	"github.com/googleapis/mcp-toolbox/internal/tools/looker/lookercommon"
	"github.com/looker-open-source/sdk-codegen/go/rtl"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

const resourceType string = "looker-get-explore"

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
	UseClientAuthorization() bool
	GetAuthTokenHeaderName() string
	LookerApiSettings() *rtl.ApiSettings
	GetLookerSDK(context.Context, string) (*v4.LookerSDK, error)
	LookerShowHiddenExplores() bool
}

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`
}

// validate interface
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

	modelParameter := parameters.NewStringParameter("model", "The model containing the explore.")
	exploreParameter := parameters.NewStringParameter("explore", "The explore to get metadata for.")
	params := parameters.Parameters{modelParameter, exploreParameter}

	// finish tool setup
	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			lookercommon.ReadOnlyAnnotations(cfg.Annotations),
			tools.Manifest{Description: cfg.Description, Parameters: params.Manifest(), AuthRequired: cfg.AuthRequired},
			params,
		),
	}, nil
}

// validate interface
var _ tools.Tool = Tool{}

type Tool struct {
	tools.BaseTool[Config]
}

func (t Tool) ToConfig() tools.ToolConfig {
	return t.Cfg
}

func (t Tool) ValidateSource(source sources.Source) error {
	_, ok := source.(compatibleSource)
	if !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return nil
}

type lookmlModelExploreResponse struct {
	v4.LookmlModelExplore
	CertificationMetadata *v4.Certification `json:"certification_metadata,omitempty"`
}

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		return nil, util.NewClientServerError("unable to get logger from ctx", http.StatusInternalServerError, err)
	}
	mapParams := params.AsMap()
	model, ok := mapParams["model"].(string)
	if !ok {
		return nil, util.NewAgentError(fmt.Sprintf("'model' must be a string, got %T", mapParams["model"]), nil)
	}
	explore, ok := mapParams["explore"].(string)
	if !ok {
		return nil, util.NewAgentError(fmt.Sprintf("'explore' must be a string, got %T", mapParams["explore"]), nil)
	}

	sdk, err := source.GetLookerSDK(ctx, string(accessToken))
	if err != nil {
		return nil, util.NewClientServerError("error getting sdk", http.StatusInternalServerError, err)
	}
	fieldsStr := "name,description,label,group_label,hidden,tags,always_filter,conditionally_filter,certification_metadata"
	var resp lookmlModelExploreResponse
	err = sdk.AuthSession.Do(
		&resp,
		"GET",
		"/4.0",
		fmt.Sprintf("/lookml_models/%v/explores/%v", url.PathEscape(model), url.PathEscape(explore)),
		map[string]any{"fields": fieldsStr},
		nil,
		source.LookerApiSettings(),
	)
	if err != nil {
		if strings.Contains(err.Error(), "status=401") {
			return nil, util.NewClientServerError("unauthorized error", http.StatusUnauthorized, err)
		}
		return nil, util.ProcessGeneralError(err)
	}

	if !source.LookerShowHiddenExplores() && resp.Hidden != nil && *resp.Hidden {
		return nil, util.NewAgentError(fmt.Sprintf("explore %q is hidden", explore), nil)
	}

	vMap := make(map[string]any)
	if resp.Name != nil {
		vMap["name"] = *resp.Name
	}
	if resp.Description != nil {
		vMap["description"] = *resp.Description
	}
	if resp.Label != nil {
		vMap["label"] = *resp.Label
	}
	if resp.GroupLabel != nil {
		vMap["group_label"] = *resp.GroupLabel
	}
	if resp.Hidden != nil {
		vMap["hidden"] = *resp.Hidden
	}
	if resp.Tags != nil {
		vMap["tags"] = *resp.Tags
	}
	if resp.AlwaysFilter != nil {
		vMap["always_filter"] = *resp.AlwaysFilter
	}
	if resp.ConditionallyFilter != nil {
		vMap["conditionally_filter"] = *resp.ConditionallyFilter
	}
	if resp.CertificationMetadata != nil {
		vMap["certification_metadata"] = resp.CertificationMetadata
	}
	logger.DebugContext(ctx, "got data", "data", vMap)

	return vMap, nil
}

func (t Tool) RequiresClientAuthorization(source sources.Source) (bool, error) {
	s, ok := source.(compatibleSource)
	if !ok {
		return false, fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return s.UseClientAuthorization(), nil
}

func (t Tool) GetAuthTokenHeaderName(source sources.Source) (string, error) {
	s, ok := source.(compatibleSource)
	if !ok {
		return "", fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return s.GetAuthTokenHeaderName(), nil
}
