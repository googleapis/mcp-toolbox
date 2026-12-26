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

package qdrant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"go.opentelemetry.io/otel/trace"
)

const SourceType string = "qdrant"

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
	Name   string `yaml:"name" validate:"required"`
	Type   string `yaml:"type" validate:"required"`
	URL    string `yaml:"url" validate:"required"`
	APIKey string `yaml:"apiKey"`
}

func (r Config) SourceConfigType() string {
	return SourceType
}

func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, r.Name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}
	s := &Source{
		Config:    r,
		baseURL:   strings.TrimRight(r.URL, "/"),
		userAgent: userAgent,
		client:    &http.Client{Timeout: 60 * time.Second},
	}

	// GET / does not check the API key, so list the collections instead.
	if err := s.do(ctx, http.MethodGet, "/collections", nil, nil); err != nil {
		return nil, fmt.Errorf("unable to connect successfully: %w", err)
	}
	return s, nil
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	baseURL   string
	userAgent string
	client    *http.Client
}

func (s *Source) SourceType() string {
	return SourceType
}

func (s *Source) ToConfig() sources.SourceConfig {
	return s.Config
}

func (s *Source) IsReadOnly() bool {
	return false
}

func (s *Source) QueryPoints(ctx context.Context, collection string, request map[string]any) ([]any, error) {
	var result struct {
		Points []any `json:"points"`
	}
	path := "/collections/" + url.PathEscape(collection) + "/points/query"
	if err := s.do(ctx, http.MethodPost, path, request, &result); err != nil {
		return nil, err
	}
	return result.Points, nil
}

func (s *Source) UpsertPoint(ctx context.Context, collection string, point map[string]any) error {
	path := "/collections/" + url.PathEscape(collection) + "/points?wait=true"
	return s.do(ctx, http.MethodPut, path, map[string]any{"points": []any{point}}, nil)
}

func (s *Source) do(ctx context.Context, method, path string, body any, out any) error {
	var reqBody io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	if s.APIKey != "" {
		req.Header.Set("api-key", s.APIKey)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("qdrant request failed: status %d: %s", resp.StatusCode, respBody)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(respBody, &struct {
		Result any `json:"result"`
	}{Result: out})
}
