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
	"errors"
	"fmt"
	"strings"
	"sync"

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
	if tok == "" {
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

	s := &Source{
		Config:    r,
		userAgent: ua,
	}

	if !r.UseClientOAuth {
		client, err := NewDataChatClient(ctx, option.WithUserAgent(ua))
		if err != nil {
			return nil, fmt.Errorf("failed to create DataChatClient: %w", err)
		}
		s.Client = client
	}

	return s, nil
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	Client    *geminidataanalytics.DataChatClient
	userAgent string

	mu          sync.Mutex
	closed      bool
	oauthClient *geminidataanalytics.DataChatClient
	dialDone    chan struct{}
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

// getOAuthClient lazily creates and caches a shared TLS gRPC client for
// useClientOAuth using context.Background(). Dialing runs without holding s.mu
// so Close() is never blocked by network I/O, while dialDone deduplicates
// concurrent cold-start dials. Transient dial errors are never cached so
// subsequent calls can recover.
func (s *Source) getOAuthClient(ctx context.Context) (*geminidataanalytics.DataChatClient, error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, fmt.Errorf("cloud-gemini-data-analytics source %q is closed", s.Name)
		}
		if s.oauthClient != nil {
			client := s.oauthClient
			s.mu.Unlock()
			return client, nil
		}
		if s.dialDone != nil {
			wait := s.dialDone
			s.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		s.dialDone = done
		s.mu.Unlock()

		opts := []option.ClientOption{
			option.WithUserAgent(s.userAgent),
			option.WithoutAuthentication(),
			option.WithGRPCDialOption(grpc.WithPerRPCCredentials(contextBearerCreds{})),
		}

		var (
			client *geminidataanalytics.DataChatClient
			err    error
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					s.mu.Lock()
					s.dialDone = nil
					close(done)
					s.mu.Unlock()
					panic(r)
				}
			}()
			client, err = NewDataChatClient(context.Background(), opts...)
		}()

		s.mu.Lock()
		s.dialDone = nil
		close(done)
		if err != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("failed to create OAuth DataChatClient: %w", err)
		}
		if s.closed {
			s.mu.Unlock()
			_ = client.Close()
			return nil, fmt.Errorf("cloud-gemini-data-analytics source %q is closed", s.Name)
		}
		s.oauthClient = client
		s.mu.Unlock()
		return client, nil
	}
}

// Close closes any underlying gRPC DataChatClient connections held by the Source
// and prevents subsequent RunQuery calls from using or re-dialing clients.
func (s *Source) Close() error {
	s.mu.Lock()
	s.closed = true
	adcClient := s.Client
	s.Client = nil
	oauthClient := s.oauthClient
	s.oauthClient = nil
	s.mu.Unlock()

	var errs []error
	if adcClient != nil {
		if err := adcClient.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if oauthClient != nil {
		if err := oauthClient.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Source) getClient(ctx context.Context, tokenStr string) (context.Context, *geminidataanalytics.DataChatClient, error) {
	if s.UseClientOAuth {
		if strings.TrimSpace(tokenStr) == "" {
			return ctx, nil, fmt.Errorf("client-side OAuth is enabled but no access token was provided")
		}
		client, err := s.getOAuthClient(ctx)
		if err != nil {
			return ctx, nil, err
		}
		return withBearerToken(ctx, tokenStr), client, nil
	}

	s.mu.Lock()
	closed := s.closed
	client := s.Client
	s.mu.Unlock()

	if closed {
		return ctx, nil, fmt.Errorf("cloud-gemini-data-analytics source %q is closed", s.Name)
	}
	if client == nil {
		return ctx, nil, fmt.Errorf("cloud-gemini-data-analytics source %q client is not initialized", s.Name)
	}
	return ctx, client, nil
}

func (s *Source) RunQuery(ctx context.Context, tokenStr string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	ctx, client, err := s.getClient(ctx, tokenStr)
	if err != nil {
		return nil, err
	}
	return client.QueryData(ctx, req)
}
