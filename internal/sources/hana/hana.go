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

package hana

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"

	_ "github.com/SAP/go-hdb/driver"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"go.opentelemetry.io/otel/trace"
)

// SourceType is the identifier used in YAML configuration files.
const SourceType string = "hana"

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

// Config defines the YAML schema for a SAP HANA source.
//
// The go-hdb driver automatically negotiates TLS when required (e.g. HANA
// Cloud). All fields except QueryTimeout are required.
type Config struct {
	Name         string `yaml:"name" validate:"required"`
	Type         string `yaml:"type" validate:"required"`
	Host         string `yaml:"host" validate:"required"`
	Port         string `yaml:"port" validate:"required"`
	User         string `yaml:"user" validate:"required"`
	Password     string `yaml:"password" validate:"required"`
	Database     string `yaml:"database" validate:"required"`
	QueryTimeout string `yaml:"queryTimeout"`
}

func (c Config) SourceConfigType() string {
	return SourceType
}

func (c Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	db, err := initHanaConnection(ctx, tracer, c.Name, c.Host, c.Port, c.User, c.Password, c.Database, c.QueryTimeout)
	if err != nil {
		return nil, fmt.Errorf("unable to create SAP HANA connection: %w", err)
	}

	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("unable to connect successfully: %w", err)
	}

	return &Source{
		Config: c,
		Db:     db,
	}, nil
}

var _ sources.Source = &Source{}

// Source wraps a *sql.DB backed by the go-hdb driver.
type Source struct {
	Config
	Db *sql.DB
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

// HanaDB exposes the underlying *sql.DB so that tools can reuse a shared pool.
func (s *Source) HanaDB() *sql.DB {
	return s.Db
}

func (s *Source) RunSQL(ctx context.Context, statement string, params []any) (any, error) {
	rows, err := s.Db.QueryContext(ctx, statement, params...)
	if err != nil {
		return nil, fmt.Errorf("unable to execute query: %w", err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("unable to get columns: %w", err)
	}

	out := []any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		valPtrs := make([]any, len(cols))
		for i := range vals {
			valPtrs[i] = &vals[i]
		}

		if err := rows.Scan(valPtrs...); err != nil {
			return nil, fmt.Errorf("unable to parse row: %w", err)
		}

		rowMap := make(map[string]any, len(cols))
		for i, col := range cols {
			if b, ok := vals[i].([]byte); ok {
				rowMap[col] = string(b)
			} else {
				rowMap[col] = vals[i]
			}
		}
		out = append(out, rowMap)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("errors encountered during row iteration: %w", err)
	}

	return out, nil
}

// initHanaConnection creates a connection pool using the go-hdb driver.
func initHanaConnection(ctx context.Context, tracer trace.Tracer, name, host, port, user, pass, dbname, queryTimeout string) (*sql.DB, error) {
	_, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	// Construct DSN: hdb://user:pass@host:port?databaseName=<dbname>&timeout=<dur>
	dsnURL := &url.URL{
		Scheme: "hdb",
		User:   url.UserPassword(user, pass),
		Host:   net.JoinHostPort(host, port),
	}

	qs := url.Values{}
	if dbname != "" {
		qs.Add("databaseName", dbname)
	}
	if queryTimeout != "" {
		qs.Add("timeout", queryTimeout)
	}
	if len(qs) > 0 {
		dsnURL.RawQuery = qs.Encode()
	}

	db, err := sql.Open("hdb", dsnURL.String())
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	return db, nil
}
