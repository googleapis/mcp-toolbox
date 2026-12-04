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
	"net"
	"net/url"
	"strconv"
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
	Endpoint       string `yaml:"endpoint,omitempty"`
	UseClientOAuth bool   `yaml:"useClientOAuth"`
	ReadOnly       bool   `yaml:"readOnly"`
}

func (r Config) SourceConfigType() string {
	return SourceType
}

// validateAndNormalizeEndpoint validates an optional custom or regional (DRZ REP)
// endpoint and returns the normalized host:port target suitable for TLS gRPC dialing.
// Only https:// or bare host[:port] targets are accepted; plaintext http:// is rejected.
func validateAndNormalizeEndpoint(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	for _, ch := range raw {
		if ch <= 0x20 || ch == 0x7f {
			return "", fmt.Errorf("invalid endpoint %q: must not contain whitespace or control characters", raw)
		}
	}
	if strings.ContainsAny(raw, "?#") {
		return "", fmt.Errorf("invalid endpoint %q: must not contain query or fragment", raw)
	}

	var u *url.URL
	var err error
	if strings.Contains(raw, "://") {
		u, err = url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("invalid endpoint %q: %w", raw, err)
		}
		if u.Scheme != "https" {
			return "", fmt.Errorf("invalid endpoint %q: unsupported scheme %q (expected https or host:port)", raw, u.Scheme)
		}
	} else {
		if strings.Contains(raw, "/") {
			return "", fmt.Errorf("invalid endpoint %q: must not contain a path", raw)
		}
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return "", fmt.Errorf("invalid endpoint %q: %w", raw, err)
		}
	}

	if u.User != nil {
		return "", fmt.Errorf("invalid endpoint %q: must not contain userinfo", u.Redacted())
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("invalid endpoint %q: must not contain a path", raw)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("invalid endpoint %q: missing host", raw)
	}
	port := u.Port()
	if port != "" {
		p, pErr := strconv.Atoi(port)
		if pErr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("invalid endpoint %q: invalid port %q", raw, port)
		}
		return net.JoinHostPort(host, strconv.Itoa(p)), nil
	}
	return net.JoinHostPort(host, "443"), nil
}

// Initialize initializes a Gemini Data Analytics Source instance.
func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	ua, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("error in User Agent retrieval: %s", err)
	}

	grpcEndpoint, err := validateAndNormalizeEndpoint(r.Endpoint)
	if err != nil {
		return nil, err
	}

	s := &Source{
		Config:       r,
		userAgent:    ua,
		grpcEndpoint: grpcEndpoint,
	}

	if !r.UseClientOAuth {
		opts := []option.ClientOption{option.WithUserAgent(ua)}
		if grpcEndpoint != "" {
			opts = append(opts, option.WithEndpoint(grpcEndpoint))
		}
		client, err := NewDataChatClient(ctx, opts...)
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
	Client       *geminidataanalytics.DataChatClient
	userAgent    string
	grpcEndpoint string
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

// GetEndpoint returns the configured custom or regional endpoint normalized to
// host:port, or empty string for the default global endpoint.
func (s *Source) GetEndpoint() string {
	if s.grpcEndpoint != "" {
		return s.grpcEndpoint
	}
	return s.Endpoint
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

func (s *Source) GetClient(ctx context.Context, tokenStr string) (*geminidataanalytics.DataChatClient, func(), error) {
	if s.UseClientOAuth {
		if tokenStr == "" {
			return nil, nil, fmt.Errorf("client-side OAuth is enabled but no access token was provided")
		}
		token := &oauth2.Token{AccessToken: tokenStr}
		opts := []option.ClientOption{
			option.WithUserAgent(s.userAgent),
			option.WithTokenSource(oauth2.StaticTokenSource(token)),
		}
		if ep := s.GetEndpoint(); ep != "" {
			opts = append(opts, option.WithEndpoint(ep))
		}

		client, err := NewDataChatClient(ctx, opts...)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create per-request DataChatClient: %w", err)
		}
		return client, func() { client.Close() }, nil
	}
	return s.Client, func() {}, nil
}

func (s *Source) RunQuery(ctx context.Context, tokenStr string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	client, cleanup, err := s.GetClient(ctx, tokenStr)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	return client.QueryData(ctx, req)
}
