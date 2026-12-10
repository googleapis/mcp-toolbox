// Copyright 2025 Google LLC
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

package bigtable

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cloud.google.com/go/bigtable"
	"github.com/cenkalti/backoff/v7"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const SourceType string = "bigtable"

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
	Name     string `yaml:"name" validate:"required"`
	Type     string `yaml:"type" validate:"required"`
	Project  string `yaml:"project" validate:"required"`
	Instance string `yaml:"instance" validate:"required"`
}

func (r Config) SourceConfigType() string {
	return SourceType
}

func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	client, err := initBigtableClient(ctx, tracer, r.Name, r.Project, r.Instance)
	if err != nil {
		return nil, fmt.Errorf("unable to create client: %w", err)
	}

	instanceAdminClient, err := initBigtableInstanceAdminClient(ctx, tracer, r.Name, r.Project)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("unable to create instance admin client: %w", err)
	}

	adminClient, err := initBigtableAdminClient(ctx, tracer, r.Name, r.Project, r.Instance)
	if err != nil {
		client.Close()
		instanceAdminClient.Close()
		return nil, fmt.Errorf("unable to create admin client: %w", err)
	}

	s := &Source{
		Config:        r,
		Client:        client,
		InstanceAdmin: instanceAdminClient,
		Admin:         adminClient,
	}
	return s, nil
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	Client        *bigtable.Client
	InstanceAdmin *bigtable.InstanceAdminClient
	Admin         *bigtable.AdminClient
}

func (s *Source) IsReadOnly() bool {
	return false
}

func (s *Source) SourceType() string {
	return SourceType
}

func (s *Source) ToConfig() sources.SourceConfig {
	return s.Config
}

func (s *Source) BigtableClient() *bigtable.Client {
	return s.Client
}

func (s *Source) BigtableInstanceAdminClient() *bigtable.InstanceAdminClient {
	return s.InstanceAdmin
}

func (s *Source) BigtableAdminClient() *bigtable.AdminClient {
	return s.Admin
}

func (s *Source) ProjectID() string {
	return s.Project
}

func (s *Source) InstanceID() string {
	return s.Instance
}

func getBigtableType(paramType string) (bigtable.SQLType, error) {
	switch paramType {
	case "boolean":
		return bigtable.BoolSQLType{}, nil
	case "string":
		return bigtable.StringSQLType{}, nil
	case "integer":
		return bigtable.Int64SQLType{}, nil
	case "float":
		return bigtable.Float64SQLType{}, nil
	case "array":
		return bigtable.ArraySQLType{}, nil
	default:
		return nil, fmt.Errorf("unknow param type %s", paramType)
	}
}

func getMapParamsType(tparams parameters.Parameters) (map[string]bigtable.SQLType, error) {
	btParamTypes := make(map[string]bigtable.SQLType)
	for _, p := range tparams {
		if p.GetType() == "array" {
			itemType, err := getBigtableType(p.Manifest().Items.Type)
			if err != nil {
				return nil, err
			}
			btParamTypes[p.GetName()] = bigtable.ArraySQLType{
				ElemType: itemType,
			}
			continue
		}
		paramType, err := getBigtableType(p.GetType())
		if err != nil {
			return nil, err
		}
		btParamTypes[p.GetName()] = paramType
	}
	return btParamTypes, nil
}

func (s *Source) RunSQL(ctx context.Context, statement string, configParam parameters.Parameters, params parameters.ParamValues) (any, error) {
	mapParamsType, err := getMapParamsType(configParam)
	if err != nil {
		return nil, fmt.Errorf("fail to get map params: %w", err)
	}

	ps, err := s.BigtableClient().PrepareStatement(
		ctx,
		statement,
		mapParamsType,
	)
	if err != nil {
		return nil, fmt.Errorf("unable to prepare statement: %w", err)
	}

	bs, err := ps.Bind(params.AsMap())
	if err != nil {
		return nil, fmt.Errorf("unable to bind: %w", err)
	}

	out := []any{}
	var rowErr error
	err = bs.Execute(ctx, func(resultRow bigtable.ResultRow) bool {
		vMap := make(map[string]any)
		cols := resultRow.Metadata.Columns

		for _, c := range cols {
			var columValue any
			if err = resultRow.GetByName(c.Name, &columValue); err != nil {
				rowErr = err
				return false
			}
			vMap[c.Name] = columValue
		}

		out = append(out, vMap)

		return true
	})
	if err != nil {
		return nil, fmt.Errorf("unable to execute client: %w", err)
	}
	if rowErr != nil {
		return nil, fmt.Errorf("error processing row: %w", rowErr)
	}

	return out, nil
}

const (
	bigtablePrimeRetryInitialInterval = 500 * time.Millisecond
	bigtablePrimeRetryMaxInterval     = 3 * time.Second
	bigtablePrimeRetryMaxElapsed      = 30 * time.Second
	bigtableTableCreatingDesc         = "Table currently being created"
)

// isTransientBigtablePrimeErr reports whether err is the transient Bigtable
// channel-priming error returned when PingAndWarm races with concurrent table
// creation on the target instance.
func isTransientBigtablePrimeErr(err error) bool {
	return status.Code(err) == codes.FailedPrecondition && strings.Contains(err.Error(), bigtableTableCreatingDesc)
}

// NewClientWithRetry creates a Bigtable data client, retrying with bounded
// exponential backoff if connection priming fails with the transient
// FailedPrecondition ("Table currently being created") race from PingAndWarm.
func NewClientWithRetry(ctx context.Context, project, instance string, opts ...option.ClientOption) (*bigtable.Client, error) {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = bigtablePrimeRetryInitialInterval
	bo.Multiplier = 2
	bo.MaxInterval = bigtablePrimeRetryMaxInterval

	return newClientWithRetry(ctx, func(ctx context.Context) (*bigtable.Client, error) {
		return bigtable.NewClient(ctx, project, instance, opts...)
	}, bo, bigtablePrimeRetryMaxElapsed)
}

func newClientWithRetry(
	ctx context.Context,
	dial func(context.Context) (*bigtable.Client, error),
	bo backoff.BackOff,
	maxElapsed time.Duration,
) (*bigtable.Client, error) {
	op := func() (*bigtable.Client, error) {
		client, err := dial(ctx)
		if err != nil {
			if isTransientBigtablePrimeErr(err) {
				return nil, err
			}
			return nil, backoff.Permanent(err)
		}
		return client, nil
	}

	notify := func(err error, delay time.Duration) {
		if logger, logErr := util.LoggerFromContext(ctx); logErr == nil {
			logger.WarnContext(ctx, fmt.Sprintf("Bigtable client priming hit transient table-creation precondition; retrying in %s: %v", delay.Round(time.Millisecond), err))
		}
	}

	client, err := backoff.Retry(
		ctx,
		op,
		backoff.WithBackOff(bo),
		backoff.WithMaxElapsedTime(maxElapsed),
		backoff.WithNotify(notify),
	)
	if err != nil {
		if retryErr := backoff.AsRetryError(err); retryErr != nil && errors.Is(err, backoff.ErrPermanent) {
			return nil, retryErr.LastErr
		}
		return nil, err
	}
	return client, nil
}

func initBigtableClient(ctx context.Context, tracer trace.Tracer, name, project, instance string) (*bigtable.Client, error) {
	//nolint:all // Reassigned ctx
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	// Set up Bigtable data operations client.
	poolSize := 10
	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}

	client, err := NewClientWithRetry(ctx, project, instance, option.WithUserAgent(userAgent), option.WithGRPCConnectionPool(poolSize))
	if err != nil {
		return nil, fmt.Errorf("unable to create bigtable.NewClient: %w", err)
	}

	return client, nil
}

func initBigtableInstanceAdminClient(ctx context.Context, tracer trace.Tracer, name, project string) (*bigtable.InstanceAdminClient, error) {
	//nolint:all // Reassigned ctx
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}

	client, err := bigtable.NewInstanceAdminClient(ctx, project, option.WithUserAgent(userAgent))
	if err != nil {
		return nil, fmt.Errorf("unable to create bigtable.NewInstanceAdminClient: %w", err)
	}

	return client, nil
}

func initBigtableAdminClient(ctx context.Context, tracer trace.Tracer, name, project, instance string) (*bigtable.AdminClient, error) {
	//nolint:all // Reassigned ctx
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}

	client, err := bigtable.NewAdminClient(ctx, project, instance, option.WithUserAgent(userAgent))
	if err != nil {
		return nil, fmt.Errorf("unable to create bigtable.NewAdminClient: %w", err)
	}

	return client, nil
}
