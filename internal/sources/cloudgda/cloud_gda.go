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
	"fmt"
	"strings"

	geminidataanalytics "cloud.google.com/go/geminidataanalytics/apiv1beta"
	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const SourceType string = "cloud-gemini-data-analytics"
const CloudPlatformScope string = "https://www.googleapis.com/auth/cloud-platform"

// NewDataChatClient can be overridden for testing.
var NewDataChatClient = geminidataanalytics.NewDataChatClient

// validate interface
var _ sources.SourceConfig = Config{}

func init() {
	if !sources.Register(SourceType, newConfig) {
		panic(fmt.Sprintf("source type %q already registered", SourceType))
	}
}

func newConfig(ctx context.Context, name string, decoder *yaml.Decoder) (sources.SourceConfig, error) {
	actual := Config{Name: name}
	if err := decoder.DecodeContext(ctx, &actual); err != nil {
		return nil, err
	}
	return actual, nil
}

type Config struct {
	Name           string `yaml:"name" validate:"required"`
	Type           string `yaml:"type" validate:"required"`
	ProjectID      string `yaml:"projectId" validate:"required"`
	UseClientOAuth bool   `yaml:"useClientOAuth"`
	ReadOnly       bool   `yaml:"readOnly"`
}

func (r Config) SourceConfigType() string {
	return SourceType
}

type bearerTokenContextKey struct{}

func withBearerToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, bearerTokenContextKey{}, token)
}

// contextBearerCreds attaches per-request OAuth Bearer tokens to a shared TLS
// gRPC channel without re-dialing on every RPC.
type contextBearerCreds struct{}

var _ credentials.PerRPCCredentials = contextBearerCreds{}

func (contextBearerCreds) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	tok, _ := ctx.Value(bearerTokenContextKey{}).(string)
	if strings.TrimSpace(tok) == "" {
		return nil, fmt.Errorf("client-side OAuth is enabled but no access token was provided")
	}
	return map[string]string{
		"authorization": "Bearer " + tok,
	}, nil
}

func (contextBearerCreds) RequireTransportSecurity() bool {
	return true
}

// Initialize initializes a Gemini Data Analytics Source instance.
func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	ua, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("error in User Agent retrieval: %s", err)
	}

	opts := []option.ClientOption{option.WithUserAgent(ua)}
	if r.UseClientOAuth {
		opts = append(opts,
			option.WithoutAuthentication(),
			option.WithGRPCDialOption(grpc.WithPerRPCCredentials(contextBearerCreds{})),
		)
	}

	client, err := NewDataChatClient(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create DataChatClient: %w", err)
	}

	return &Source{
		Config: r,
		Client: client,
	}, nil
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	Client *geminidataanalytics.DataChatClient
}

func (s *Source) IsReadOnly() bool {
	return s.ReadOnly
}

func (s *Source) SourceType() string {
	return SourceType
}

func (s *Source) ToConfig() sources.SourceConfig {
	return s.Config
}

func (s *Source) GetProjectID() string {
	return s.ProjectID
}

func (s *Source) GoogleCloudTokenSourceWithScope(ctx context.Context, scope string) (oauth2.TokenSource, error) {
	if scope == "" {
		scope = CloudPlatformScope
	}

	creds, err := google.FindDefaultCredentials(ctx, scope)
	if err != nil {
		return nil, fmt.Errorf("failed to find default credentials: %w", err)
	}
	return creds.TokenSource, nil
}

func (s *Source) UseClientAuthorization() bool {
	return s.UseClientOAuth
}

// Close closes the underlying gRPC DataChatClient connection held by the Source.
func (s *Source) Close() error {
	if s.Client == nil {
		return nil
	}
	return s.Client.Close()
}

func (s *Source) RunQuery(ctx context.Context, tokenStr string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("cloud-gemini-data-analytics source %q client is not initialized", s.Name)
	}
	if s.UseClientOAuth {
		if strings.TrimSpace(tokenStr) == "" {
			return nil, fmt.Errorf("client-side OAuth is enabled but no access token was provided")
		}
		ctx = withBearerToken(ctx, tokenStr)
	}
	return s.Client.QueryData(ctx, req)
}
