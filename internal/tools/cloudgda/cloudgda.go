// Copyright 2025 Google LLC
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

package cloudgda

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const resourceType string = "cloud-gemini-data-analytics-query"

// Guidance is the tool guidance string.
const Guidance = `Tool guidance:
  Inputs:
    1. query: A natural language formulation of a database query.
  Outputs: (all optional)
    1. disambiguation_question: Clarification questions or comments where the tool needs the users' input.
    2. generated_query: The generated query for the user query.
    3. intent_explanation: An explanation for why the tool produced ` + "`generated_query`" + `.
    4. query_result: The result of executing ` + "`generated_query`" + `.
    5. natural_language_answer: The natural language answer that summarizes the ` + "`query`" + ` and ` + "`query_result`" + `.

Usage guidance:
  1. If ` + "`disambiguation_question`" + ` is produced, then solicit the needed inputs from the user and try the tool with a new ` + "`query`" + ` that has the needed clarification.
  2. If ` + "`natural_language_answer`" + ` is produced, use ` + "`intent_explanation`" + ` and ` + "`generated_query`" + ` to see if you need to clarify any assumptions for the user.`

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
	GetProjectID() string
	UseClientAuthorization() bool
	RunQuery(context.Context, string, *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error)
}

// QueryDataContext wraps geminidataanalyticspb.QueryDataContext to support YAML decoding via protojson.
type QueryDataContext struct {
	*geminidataanalyticspb.QueryDataContext
}

func (q *QueryDataContext) UnmarshalYAML(b []byte) error {
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("failed to unmarshal context from yaml: %w", err)
	}
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("failed to marshal context map: %w", err)
	}
	q.QueryDataContext = &geminidataanalyticspb.QueryDataContext{}
	if err := protojson.Unmarshal(jsonBytes, q.QueryDataContext); err != nil {
		return fmt.Errorf("failed to unmarshal context to proto: %w", err)
	}
	stripEmptyAgentContextReference(q.QueryDataContext)
	return nil
}

// GenerationOptions wraps geminidataanalyticspb.GenerationOptions to support YAML decoding via protojson.
type GenerationOptions struct {
	*geminidataanalyticspb.GenerationOptions
}

func (g *GenerationOptions) UnmarshalYAML(b []byte) error {
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("failed to unmarshal generation options from yaml: %w", err)
	}
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("failed to marshal generation options map: %w", err)
	}
	g.GenerationOptions = &geminidataanalyticspb.GenerationOptions{}
	if err := protojson.Unmarshal(jsonBytes, g.GenerationOptions); err != nil {
		return fmt.Errorf("failed to unmarshal generation options to proto: %w", err)
	}
	return nil
}

type Config struct {
	tools.ConfigBase  `yaml:",inline"`
	Type              string                `yaml:"type" validate:"required"`
	Source            string                `yaml:"source" validate:"required"`
	Location          string                `yaml:"location" validate:"required"`
	Context           *QueryDataContext     `yaml:"context" validate:"required"`
	GenerationOptions *GenerationOptions    `yaml:"generationOptions,omitempty"`
	MaxResults        int                   `yaml:"maxResults,omitempty" validate:"gte=0"`
	PSVParameters     parameters.Parameters `yaml:"psvParameters,omitempty"`
}

// validate interface
var _ tools.ToolConfig = Config{}

func (cfg Config) ToolConfigType() string {
	return resourceType
}

func (cfg Config) GetSourceName() string {
	return cfg.Source
}

func validatePSVParameters(cfg Config) error {
	staticPSVKeys := make(map[string]struct{})
	if cfg.Context != nil {
		for _, p := range cfg.Context.GetParameterizedSecureViewParameters().GetParameters() {
			k := p.GetKey()
			if strings.TrimSpace(k) == "" {
				return fmt.Errorf("static parameterizedSecureViewParameters key must not be empty for tool %q", cfg.Name)
			}
			if strings.TrimSpace(p.GetValue()) == "" {
				return fmt.Errorf("static parameterizedSecureViewParameters value for key %q must not be empty for tool %q", k, cfg.Name)
			}
			if _, dup := staticPSVKeys[k]; dup {
				return fmt.Errorf("duplicate static parameterizedSecureViewParameters key %q for tool %q", k, cfg.Name)
			}
			staticPSVKeys[k] = struct{}{}
		}
	}

	for _, p := range cfg.PSVParameters {
		if p == nil {
			return fmt.Errorf("psvParameters contains a nil parameter for tool %q", cfg.Name)
		}
		name := p.GetName()
		if _, collides := staticPSVKeys[name]; collides {
			return fmt.Errorf("psvParameter %q collides with static parameterizedSecureViewParameters key for tool %q", name, cfg.Name)
		}
		if p.GetEmbeddedBy() != "" {
			return fmt.Errorf("psvParameter %q cannot use embeddedBy for tool %q", name, cfg.Name)
		}
		if p.GetValueFromParam() != "" {
			return fmt.Errorf("psvParameter %q cannot use valueFromParam for tool %q", name, cfg.Name)
		}
		authServices := p.GetAuthServices()
		if len(authServices) == 0 && !p.GetSecure() {
			return fmt.Errorf("psvParameter %q must bind to authServices or set secure: true (LLM-supplied PSV parameters are prohibited) for tool %q", name, cfg.Name)
		}
		for _, a := range authServices {
			if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Field) == "" {
				return fmt.Errorf("psvParameter %q has authServices entry with empty name or field for tool %q", name, cfg.Name)
			}
		}
		if !parameters.CheckParamRequired(p.GetRequired(), p.GetDefault()) {
			return fmt.Errorf("psvParameter %q must be required with no default value for tool %q", name, cfg.Name)
		}
		switch p.GetType() {
		case parameters.TypeString, parameters.TypeInt, parameters.TypeFloat, parameters.TypeBool:
		default:
			return fmt.Errorf("psvParameter %q has unsupported type %q; only scalar types (string, integer, float, boolean) are supported for tool %q", name, p.GetType(), cfg.Name)
		}
	}
	return nil
}

func clearEmptyAgentContextRef(ref **geminidataanalyticspb.AgentContextReference) {
	if ref != nil && *ref != nil && strings.TrimSpace((*ref).ContextSetId) == "" {
		*ref = nil
	}
}

func stripEmptyAgentContextReference(qdc *geminidataanalyticspb.QueryDataContext) {
	if qdc == nil || qdc.DatasourceReferences == nil {
		return
	}
	switch ref := qdc.DatasourceReferences.References.(type) {
	case *geminidataanalyticspb.DatasourceReferences_Alloydb:
		if ref.Alloydb != nil {
			clearEmptyAgentContextRef(&ref.Alloydb.AgentContextReference)
		}
	case *geminidataanalyticspb.DatasourceReferences_CloudSqlReference:
		if ref.CloudSqlReference != nil {
			clearEmptyAgentContextRef(&ref.CloudSqlReference.AgentContextReference)
		}
	case *geminidataanalyticspb.DatasourceReferences_SpannerReference:
		if ref.SpannerReference != nil {
			clearEmptyAgentContextRef(&ref.SpannerReference.AgentContextReference)
		}
	case *geminidataanalyticspb.DatasourceReferences_BigtableReference:
		if ref.BigtableReference != nil {
			clearEmptyAgentContextRef(&ref.BigtableReference.AgentContextReference)
		}
	case *geminidataanalyticspb.DatasourceReferences_FirestoreReference:
		if ref.FirestoreReference != nil {
			clearEmptyAgentContextRef(&ref.FirestoreReference.AgentContextReference)
		}
	case *geminidataanalyticspb.DatasourceReferences_Bq:
		if ref.Bq != nil {
			clearEmptyAgentContextRef(&ref.Bq.AgentContextReference)
		}
	}
}

func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}
	if cfg.MaxResults < 0 {
		return nil, fmt.Errorf("maxResults must be >= 0 for tool %q, got %d", cfg.Name, cfg.MaxResults)
	}

	if err := validatePSVParameters(cfg); err != nil {
		return nil, err
	}

	// Define the parameters for the Gemini Data Analytics Query API.
	// query is the natural language prompt; psvParameters are bound out-of-band.
	rawParameters := slices.Concat(
		parameters.Parameters{parameters.NewStringParameter("query", "A natural language formulation of a database query.", parameters.WithStringRequired(true))},
		cfg.PSVParameters,
	)

	allParameters, paramManifest, err := parameters.ProcessParameters(nil, rawParameters)
	if err != nil {
		return nil, fmt.Errorf("invalid parameters for tool %q: %w", cfg.Name, err)
	}

	// The input and outputs are for tool guidance, usage guidance is for multi-turn interaction.
	guidance := Guidance
	cfg.Description += "\n\n" + guidance

	return Tool{
		BaseTool: tools.NewBaseTool(
			cfg,
			tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewReadOnlyAnnotations),
			tools.Manifest{Description: cfg.Description, Parameters: paramManifest, AuthRequired: cfg.AuthRequired},
			allParameters,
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

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	paramsMap := params.AsMap()
	query, ok := paramsMap["query"].(string)
	if !ok {
		return nil, util.NewAgentError("query parameter not found or not a string", nil)
	}

	// Parse the access token if provided
	var tokenStr string
	if source.UseClientAuthorization() {
		var err error
		tokenStr, err = accessToken.ParseBearerToken()
		if err != nil {
			return nil, util.NewClientServerError("error parsing access token", http.StatusUnauthorized, err)
		}
	}

	// The parent in the request payload uses the tool's configured location.
	payloadParent := fmt.Sprintf("projects/%s/locations/%s", source.GetProjectID(), t.Cfg.Location)

	req := &geminidataanalyticspb.QueryDataRequest{
		Parent: payloadParent,
		Prompt: query,
	}

	if len(t.Cfg.PSVParameters) > 0 {
		var reqContext *geminidataanalyticspb.QueryDataContext
		if t.Cfg.Context != nil {
			reqContext = proto.CloneOf(t.Cfg.Context.QueryDataContext)
		}
		if reqContext == nil {
			reqContext = &geminidataanalyticspb.QueryDataContext{}
		}
		if reqContext.ParameterizedSecureViewParameters == nil {
			reqContext.ParameterizedSecureViewParameters = &geminidataanalyticspb.ParameterizedSecureViewParameters{}
		}
		for _, p := range t.Cfg.PSVParameters {
			name := p.GetName()
			rawVal, exists := paramsMap[name]
			if !exists || rawVal == nil {
				return nil, util.NewClientServerError(fmt.Sprintf("missing required PSV parameter %q", name), http.StatusBadRequest, nil)
			}
			valStr := fmt.Sprint(rawVal)
			if strings.TrimSpace(valStr) == "" {
				return nil, util.NewClientServerError(fmt.Sprintf("invalid PSV parameter %q", name), http.StatusBadRequest, fmt.Errorf("PSV parameter value must not be empty"))
			}
			reqContext.ParameterizedSecureViewParameters.Parameters = append(
				reqContext.ParameterizedSecureViewParameters.Parameters,
				&geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
					Key:   name,
					Value: valStr,
				},
			)
		}
		req.Context = reqContext
	} else if t.Cfg.Context != nil {
		req.Context = t.Cfg.Context.QueryDataContext
	}

	if t.Cfg.GenerationOptions != nil {
		req.GenerationOptions = t.Cfg.GenerationOptions.GenerationOptions
	}

	resp, err := source.RunQuery(ctx, tokenStr, req)
	if err != nil {
		return nil, util.ProcessGcpError(err)
	}
	return truncateQueryDataResponse(resp, t.Cfg.MaxResults), nil
}

func truncateQueryDataResponse(resp *geminidataanalyticspb.QueryDataResponse, maxResults int) *geminidataanalyticspb.QueryDataResponse {
	if resp == nil || maxResults <= 0 || resp.QueryResult == nil || len(resp.QueryResult.Rows) <= maxResults {
		return resp
	}
	out := proto.CloneOf(resp)
	if out.QueryResult.TotalRowCount == 0 && !out.QueryResult.PartialResult {
		out.QueryResult.TotalRowCount = int64(len(out.QueryResult.Rows))
	}
	out.QueryResult.Rows = out.QueryResult.Rows[:maxResults]
	out.QueryResult.PartialResult = true
	return out
}

func (t Tool) RequiresClientAuthorization(source sources.Source) (bool, error) {
	s, ok := source.(compatibleSource)
	if !ok {
		return false, fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return s.UseClientAuthorization(), nil
}
