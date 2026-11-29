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

// Package pinot is a source for Apache Pinot. Queries go to the broker's SQL
// endpoint and table metadata comes from the controller, both over Pinot's
// HTTP/JSON API.
package pinot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"go.opentelemetry.io/otel/trace"
)

const SourceType string = "pinot"

// defaultDatabase is the database Pinot uses when none is named. Requests for
// it carry no database header, so they also work on clusters older than 1.1,
// which predate logical databases.
const defaultDatabase = "default"

// maxErrorBody caps how much of an unexpected response body is quoted in an
// error message.
const maxErrorBody = 512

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
	Name          string `yaml:"name" validate:"required"`
	Type          string `yaml:"type" validate:"required"`
	BrokerURL     string `yaml:"brokerUrl" validate:"required"`
	ControllerURL string `yaml:"controllerUrl"`
	Database      string `yaml:"database"`
	User          string `yaml:"user"`
	Password      string `yaml:"password"`
	AuthToken     string `yaml:"authToken"`
	QueryTimeout  string `yaml:"queryTimeout"`
	// UseMultistageEngine is a pointer so that an unset value can default to
	// true: the multi-stage engine runs joins and does not apply the
	// single-stage engine's implicit LIMIT 10.
	UseMultistageEngine *bool `yaml:"useMultistageEngine"`
	ReadOnly            bool  `yaml:"readOnly"`
}

func (r Config) SourceConfigType() string {
	return SourceType
}

func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	//nolint:all // Reassigned ctx
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, r.Name)
	defer span.End()

	s, err := newSource(r)
	if err != nil {
		return nil, err
	}
	if err := s.ping(ctx); err != nil {
		return nil, fmt.Errorf("unable to connect successfully: %w", err)
	}
	return s, nil
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	brokerURL     *url.URL
	controllerURL *url.URL
	queryTimeout  time.Duration
	authHeader    string
	client        *http.Client
}

// newSource validates the config and builds the source without contacting the
// cluster.
func newSource(r Config) (*Source, error) {
	broker, err := parseServiceURL("brokerUrl", r.BrokerURL)
	if err != nil {
		return nil, err
	}
	var controller *url.URL
	if r.ControllerURL != "" {
		controller, err = parseServiceURL("controllerUrl", r.ControllerURL)
		if err != nil {
			return nil, err
		}
	}

	var timeout time.Duration
	if r.QueryTimeout != "" {
		timeout, err = time.ParseDuration(r.QueryTimeout)
		if err != nil {
			return nil, fmt.Errorf("invalid queryTimeout %q: %w", r.QueryTimeout, err)
		}
		if timeout <= 0 {
			return nil, fmt.Errorf("invalid queryTimeout %q: must be positive", r.QueryTimeout)
		}
	}

	authHeader, err := buildAuthHeader(r.User, r.Password, r.AuthToken)
	if err != nil {
		return nil, err
	}

	client := &http.Client{}
	if timeout > 0 {
		// Leave the broker time to report its own timeout, which says more
		// than a client-side one.
		client.Timeout = timeout + 5*time.Second
	}

	return &Source{
		Config:        r,
		brokerURL:     broker,
		controllerURL: controller,
		queryTimeout:  timeout,
		authHeader:    authHeader,
		client:        client,
	}, nil
}

func parseServiceURL(field, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %w", field, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid %s %q: scheme must be http or https", field, raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid %s %q: missing host", field, raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("invalid %s: set credentials with user and password, not in the URL", field)
	}
	return u, nil
}

// buildAuthHeader returns the Authorization header value for the configured
// credentials. An authToken is sent as a bearer token unless it already names
// its scheme, as a Pinot-generated "Basic ..." token does.
func buildAuthHeader(user, password, token string) (string, error) {
	if token != "" && (user != "" || password != "") {
		return "", fmt.Errorf("set either authToken or user and password, not both")
	}
	if token != "" {
		if strings.HasPrefix(token, "Basic ") || strings.HasPrefix(token, "Bearer ") {
			return token, nil
		}
		return "Bearer " + token, nil
	}
	if password != "" && user == "" {
		return "", fmt.Errorf("password is set without user")
	}
	if user != "" {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password)), nil
	}
	return "", nil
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

// HasController reports whether a controller URL is configured, which the
// metadata tools need.
func (s *Source) HasController() bool {
	return s.controllerURL != nil
}

func (s *Source) useMultistageEngine() bool {
	return s.UseMultistageEngine == nil || *s.UseMultistageEngine
}

func (s *Source) database() string {
	if s.Database == "" {
		return defaultDatabase
	}
	return s.Database
}

// QueryError is an error Pinot reported for a statement, such as a syntax
// error or an unknown column.
type QueryError struct {
	Code    int
	Message string
	// Partial is set when the broker returned a partial result because some
	// servers did not respond, without an error code of its own.
	Partial bool
}

func (e *QueryError) Error() string {
	return fmt.Sprintf("pinot query error %d: %s", e.Code, e.Message)
}

// serverErrorCodes are the Pinot error codes that mean the cluster could not
// serve the query, as opposed to the query being wrong: a broker or server
// that could not be reached or did not respond, segments or servers that were
// unavailable, and similar.
var serverErrorCodes = map[int]bool{
	210: true,
	211: true,
	305: true,
	420: true,
	425: true,
	427: true,
	510: true,
}

// IsServerError reports whether the error is a cluster-side failure that a
// caller cannot fix by changing the statement.
func (e *QueryError) IsServerError() bool {
	return e.Partial || serverErrorCodes[e.Code]
}

// HTTPError is a response from Pinot with an unexpected HTTP status.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("pinot returned HTTP status %d: %s", e.StatusCode, e.Body)
}

// ErrNotReadOnly is returned when a read-only source is given a statement
// that is not a query.
var ErrNotReadOnly = errors.New("the source is read-only: only SELECT, WITH and EXPLAIN statements, optionally preceded by SET options, are allowed")

// ErrNoController is returned by metadata calls when no controllerUrl is set.
var ErrNoController = errors.New("the source has no controllerUrl configured")

type brokerResponse struct {
	ResultTable *struct {
		DataSchema struct {
			ColumnNames []string `json:"columnNames"`
		} `json:"dataSchema"`
		Rows [][]any `json:"rows"`
	} `json:"resultTable"`
	Exceptions []struct {
		ErrorCode int    `json:"errorCode"`
		Message   string `json:"message"`
	} `json:"exceptions"`
	PartialResult bool `json:"partialResult"`
}

// RunSQL runs a statement on the broker and returns its rows as a list of
// column-name-to-value maps. Numbers are returned as json.Number, so LONG
// values keep their full precision.
func (s *Source) RunSQL(ctx context.Context, statement string) (any, error) {
	if s.ReadOnly && !IsReadOnlyStatement(statement) {
		return nil, ErrNotReadOnly
	}

	body, err := json.Marshal(map[string]string{
		"sql":          statement,
		"queryOptions": s.queryOptions(),
	})
	if err != nil {
		return nil, fmt.Errorf("unable to encode query: %w", err)
	}

	var resp brokerResponse
	if err := s.do(ctx, http.MethodPost, s.brokerURL, "/query/sql", bytes.NewReader(body), &resp); err != nil {
		return nil, err
	}

	// The broker can answer HTTP 200 and still report a failure, or a
	// partial result when some servers did not respond, so both are checked
	// rather than returning incomplete rows.
	if len(resp.Exceptions) > 0 {
		e := resp.Exceptions[0]
		return nil, &QueryError{Code: e.ErrorCode, Message: strings.TrimSpace(e.Message)}
	}
	if resp.PartialResult {
		return nil, &QueryError{Partial: true, Message: "the broker returned a partial result because some servers did not respond"}
	}

	out := []any{}
	if resp.ResultTable == nil {
		return out, nil
	}
	cols := resp.ResultTable.DataSchema.ColumnNames
	for _, row := range resp.ResultTable.Rows {
		vMap := make(map[string]any, len(cols))
		for i, name := range cols {
			if i < len(row) {
				vMap[name] = row[i]
			} else {
				vMap[name] = nil
			}
		}
		out = append(out, vMap)
	}
	return out, nil
}

func (s *Source) queryOptions() string {
	options := []string{"useMultistageEngine=" + strconv.FormatBool(s.useMultistageEngine())}
	if s.queryTimeout > 0 {
		options = append(options, "timeoutMs="+strconv.FormatInt(s.queryTimeout.Milliseconds(), 10))
	}
	return strings.Join(options, ";")
}

type pinotFieldSpec struct {
	Name             string `json:"name"`
	DataType         string `json:"dataType"`
	SingleValueField *bool  `json:"singleValueField"`
}

type pinotSchema struct {
	DimensionFieldSpecs []pinotFieldSpec `json:"dimensionFieldSpecs"`
	MetricFieldSpecs    []pinotFieldSpec `json:"metricFieldSpecs"`
	DateTimeFieldSpecs  []pinotFieldSpec `json:"dateTimeFieldSpecs"`
	ComplexFieldSpecs   []pinotFieldSpec `json:"complexFieldSpecs"`
	// TimeFieldSpec is the legacy single time column, which older schemas
	// still use instead of dateTimeFieldSpecs.
	TimeFieldSpec *struct {
		IncomingGranularitySpec *pinotFieldSpec `json:"incomingGranularitySpec"`
		OutgoingGranularitySpec *pinotFieldSpec `json:"outgoingGranularitySpec"`
	} `json:"timeFieldSpec"`
	PrimaryKeyColumns []string `json:"primaryKeyColumns"`
}

// columns returns the schema's columns in declaration order, grouped by
// field type.
func (p pinotSchema) columns() []map[string]any {
	cols := []map[string]any{}
	add := func(fieldType string, specs ...pinotFieldSpec) {
		for _, f := range specs {
			cols = append(cols, map[string]any{
				"name":        f.Name,
				"dataType":    f.DataType,
				"fieldType":   fieldType,
				"singleValue": f.SingleValueField == nil || *f.SingleValueField,
			})
		}
	}
	add("DIMENSION", p.DimensionFieldSpecs...)
	add("METRIC", p.MetricFieldSpecs...)
	if p.TimeFieldSpec != nil {
		// The outgoing spec is the column as stored; the incoming one only
		// describes the source data, so it is used when no outgoing spec is
		// set.
		if spec := p.TimeFieldSpec.OutgoingGranularitySpec; spec != nil {
			add("TIME", *spec)
		} else if spec := p.TimeFieldSpec.IncomingGranularitySpec; spec != nil {
			add("TIME", *spec)
		}
	}
	add("DATE_TIME", p.DateTimeFieldSpecs...)
	add("COMPLEX", p.ComplexFieldSpecs...)
	return cols
}

// ListTables returns the database's tables, read from the controller. When
// tableNames is not empty, only those tables are returned. With namesOnly, each
// table carries only its name and database, which takes a single request;
// otherwise each table's schema is fetched for its columns and primary key.
func (s *Source) ListTables(ctx context.Context, tableNames []string, namesOnly bool) ([]any, error) {
	if s.controllerURL == nil {
		return nil, ErrNoController
	}

	names := tableNames
	if len(names) == 0 {
		var listing struct {
			Tables []string `json:"tables"`
		}
		if err := s.do(ctx, http.MethodGet, s.controllerURL, "/tables", nil, &listing); err != nil {
			return nil, err
		}
		prefix := s.database() + "."
		for _, name := range listing.Tables {
			// Tables in a named database are listed as "<database>.<table>",
			// and tables in the default database by their bare name. The
			// controller already scopes the listing by the database header;
			// names from any other database are dropped in case it does not.
			switch {
			case strings.HasPrefix(name, prefix):
				names = append(names, strings.TrimPrefix(name, prefix))
			case s.database() == defaultDatabase && !strings.Contains(name, "."):
				names = append(names, name)
			}
		}
		sort.Strings(names)
	}

	out := []any{}
	if namesOnly && len(tableNames) == 0 {
		for _, name := range names {
			out = append(out, map[string]any{"name": name, "database": s.database()})
		}
		return out, nil
	}
	for _, name := range names {
		var schema pinotSchema
		err := s.do(ctx, http.MethodGet, s.controllerURL, "/tables/"+url.PathEscape(name)+"/schema", nil, &schema)
		var httpErr *HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			if len(tableNames) > 0 {
				return nil, &QueryError{Code: 190, Message: fmt.Sprintf("table %q does not exist", name)}
			}
			// The table was dropped after it was listed.
			continue
		}
		if err != nil {
			return nil, err
		}
		table := map[string]any{"name": name, "database": s.database()}
		if namesOnly {
			out = append(out, table)
			continue
		}
		table["columns"] = schema.columns()
		if len(schema.PrimaryKeyColumns) > 0 {
			table["primaryKeyColumns"] = schema.PrimaryKeyColumns
		}
		out = append(out, table)
	}
	return out, nil
}

// ping checks that the broker, and the controller when one is configured,
// answer their health checks.
func (s *Source) ping(ctx context.Context) error {
	if err := s.do(ctx, http.MethodGet, s.brokerURL, "/health", nil, nil); err != nil {
		return fmt.Errorf("broker health check failed: %w", err)
	}
	if s.controllerURL != nil {
		if err := s.do(ctx, http.MethodGet, s.controllerURL, "/health", nil, nil); err != nil {
			return fmt.Errorf("controller health check failed: %w", err)
		}
	}
	return nil
}

// do sends a request to a Pinot service and decodes a JSON response into out,
// when out is not nil.
func (s *Source) do(ctx context.Context, method string, base *url.URL, path string, body io.Reader, out any) error {
	// path is already escaped by the caller, so it is appended as is.
	endpoint := *base
	endpoint.RawPath = base.EscapedPath() + path
	unescaped, err := url.PathUnescape(endpoint.RawPath)
	if err != nil {
		return fmt.Errorf("invalid request path %q: %w", path, err)
	}
	endpoint.Path = unescaped

	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return fmt.Errorf("unable to build request: %w", err)
	}
	if out != nil {
		// Only JSON endpoints are asked for JSON: the health checks answer
		// in plain text and reject an Accept header that excludes it.
		req.Header.Set("Accept", "application/json")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.authHeader != "" {
		req.Header.Set("Authorization", s.authHeader)
	}
	if db := s.database(); db != defaultDatabase {
		req.Header.Set("database", db)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("unable to reach pinot at %s: %w", base.Host, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return &HTTPError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	decoder := json.NewDecoder(resp.Body)
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("unable to decode pinot response: %w", err)
	}
	return nil
}
