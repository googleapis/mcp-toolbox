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

package mssql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools/mssql/mssqlcommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
	_ "github.com/microsoft/go-mssqldb"
	_ "github.com/microsoft/go-mssqldb/integratedauth/krb5"
	"go.opentelemetry.io/otel/trace"
)

const SourceType string = "mssql"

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
	if err := actual.Validate(); err != nil {
		return nil, err
	}
	return actual, nil
}

type Config struct {
	// Cloud SQL MSSQL configs
	Name     string `yaml:"name" validate:"required"`
	Type     string `yaml:"type" validate:"required"`
	Host     string `yaml:"host" validate:"required"`
	Port     string `yaml:"port" validate:"required"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Database string `yaml:"database" validate:"required"`
	Encrypt  string `yaml:"encrypt"`
	// Kerberos optionally configures pure-Go Kerberos (krb5) Windows Authentication.
	Kerberos *KerberosConfig `yaml:"kerberos"`
}

func (r Config) SourceConfigType() string {
	// Returns Cloud SQL MSSQL source type
	return SourceType
}

func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	if err := r.Validate(); err != nil {
		return nil, fmt.Errorf("invalid mssql configuration: %w", err)
	}

	krb5ConfPath, keytabPath, tempDir, err := prepareKerberosFiles(r.Kerberos)
	if err != nil {
		return nil, fmt.Errorf("unable to prepare kerberos configuration: %w", redactSecrets(err, r))
	}
	cleanupTemp := func() {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
	}

	// Initializes a MSSQL source
	db, err := initMssqlConnection(ctx, tracer, r, krb5ConfPath, keytabPath)
	if err != nil {
		cleanupTemp()
		return nil, fmt.Errorf("unable to create db connection: %w", redactSecrets(err, r))
	}

	// Verify db connection
	err = db.PingContext(ctx)
	if err != nil {
		db.Close()
		cleanupTemp()
		return nil, fmt.Errorf("unable to connect successfully: %w", redactSecrets(err, r))
	}

	s := &Source{
		Config:  r,
		Db:      db,
		tempDir: tempDir,
	}
	return s, nil
}

var _ sources.Source = &Source{}
var _ io.Closer = &Source{}

type Source struct {
	Config
	Db *sql.DB

	closeMu sync.Mutex
	tempDir string
}

// Close closes the underlying database connection pool and removes any
// temporary Kerberos files generated for this source.
func (s *Source) Close() error {
	s.closeMu.Lock()
	tempDir := s.tempDir
	s.tempDir = ""
	s.closeMu.Unlock()

	var dbErr, rmErr error
	if s.Db != nil {
		dbErr = s.Db.Close()
	}
	if tempDir != "" {
		rmErr = os.RemoveAll(tempDir)
	}
	return errors.Join(dbErr, rmErr)
}

func (s *Source) IsReadOnly() bool {
	return false
}

func (s *Source) SourceType() string {
	// Returns Cloud SQL MSSQL source type
	return SourceType
}

func (s *Source) ToConfig() sources.SourceConfig {
	return s.Config
}

func (s *Source) MSSQLDB() *sql.DB {
	// Returns a Cloud SQL MSSQL database connection pool
	return s.Db
}

// function to lock specific tool to non cloud mssql
func (s *Source) IsNonCloud() bool {
	return true
}

func (s *Source) RunSQL(ctx context.Context, statement string, params []any) (any, error) {
	results, err := s.MSSQLDB().QueryContext(ctx, statement, params...)
	if err != nil {
		return nil, fmt.Errorf("unable to execute query: %w", mssqlcommon.WithServerErrorDetails(err))
	}
	defer results.Close()

	out := []any{}
	for {
		cols, err := results.Columns()
		// If Columns() errors, it might be a DDL/DML without an OUTPUT clause.
		// We proceed, and results.Err() will catch actual query execution errors.
		// 'out' will remain an empty slice if cols is empty or err is not nil here.
		if err == nil && len(cols) > 0 {
			// create an array of values for each column, which can be re-used to scan each row
			rawValues := make([]any, len(cols))
			values := make([]any, len(cols))
			for i := range rawValues {
				values[i] = &rawValues[i]
			}

			for results.Next() {
				scanErr := results.Scan(values...)
				if scanErr != nil {
					return nil, fmt.Errorf("unable to parse row: %w", scanErr)
				}
				row := orderedmap.Row{}
				for i, name := range cols {
					row.Add(name, rawValues[i])
				}
				out = append(out, row)
			}
		}

		if !results.NextResultSet() {
			break
		}
	}

	// Check for errors from iterating over rows or from the query execution itself.
	// results.Close() is handled by defer.
	if err := results.Err(); err != nil {
		return nil, fmt.Errorf("errors encountered during query execution or row processing: %w", mssqlcommon.WithServerErrorDetails(err))
	}

	return out, nil
}

func initMssqlConnection(
	ctx context.Context,
	tracer trace.Tracer,
	cfg Config,
	krb5ConfPath, keytabPath string,
) (
	*sql.DB,
	error,
) {
	//nolint:all // Reassigned ctx
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, cfg.Name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		userAgent = "genai-toolbox"
	}

	connURL := buildConnectionURL(cfg, userAgent, krb5ConfPath, keytabPath)

	// Open database connection
	db, err := sql.Open("sqlserver", connURL.String())
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", redactSecrets(err, cfg))
	}
	return db, nil
}
