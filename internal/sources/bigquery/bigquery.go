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

package bigquery

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	bigqueryapi "cloud.google.com/go/bigquery"
	dataplexapi "cloud.google.com/go/dataplex/apiv1"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/dataplex/searchcatalog"
	"github.com/googleapis/mcp-toolbox/internal/sources/sqlcommenter"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	bigqueryrestapi "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/impersonate"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

const SourceType string = "bigquery"

// CloudPlatformScope is a broad scope for Google Cloud Platform services.
const CloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

const (
	// No write operations are allowed.
	WriteModeBlocked string = "blocked"
	// Only protected write operations are allowed in a BigQuery session.
	WriteModeProtected string = "protected"
	// All write operations are allowed.
	WriteModeAllowed string = "allowed"
)

// validate interface
var _ sources.SourceConfig = Config{}

type BigqueryClientCreator func(tokenString string, wantRestService bool) (*bigqueryapi.Client, *bigqueryrestapi.Service, error)

type BigQuerySessionProvider func(ctx context.Context) (*Session, error)

type DataplexClientCreator func(tokenString string) (*dataplexapi.CatalogClient, error)

func init() {
	if !sources.Register(SourceType, newConfig) {
		panic(fmt.Sprintf("source type %q already registered", SourceType))
	}
}

func newConfig(ctx context.Context, name string, decoder *yaml.Decoder) (sources.SourceConfig, error) {
	actual := Config{Name: name, MaxQueryResultRows: 50}
	if err := decoder.DecodeContext(ctx, &actual); err != nil {
		return nil, err
	}
	if actual.WriteMode == "" {
		actual.WriteMode = WriteModeAllowed
		if actual.ReadOnly != nil && *actual.ReadOnly {
			actual.WriteMode = WriteModeBlocked
		}
	}
	return actual, nil
}

type Config struct {
	// BigQuery configs
	Name                      string              `yaml:"name" validate:"required"`
	Type                      string              `yaml:"type" validate:"required"`
	Project                   string              `yaml:"project" validate:"required"`
	Location                  string              `yaml:"location"`
	ReadOnly                  *bool               `yaml:"readOnly,omitempty"`
	WriteMode                 string              `yaml:"writeMode" validate:"omitempty,oneof=blocked protected allowed"`
	AllowedDatasets           StringOrStringSlice `yaml:"allowedDatasets"`
	UseClientOAuth            string              `yaml:"useClientOAuth"`
	QuotaProject              string              `yaml:"quotaProject"`
	ImpersonateServiceAccount string              `yaml:"impersonateServiceAccount"`
	Scopes                    StringOrStringSlice `yaml:"scopes"`
	MaxQueryResultRows        int                 `yaml:"maxQueryResultRows"`
	MaximumBytesBilled        int64               `yaml:"maximumBytesBilled" validate:"gte=0"`
	APIEndpoint               string              `yaml:"apiEndpoint"`
	SQLCommenter              *bool               `yaml:"sqlCommenter"`
}

// StringOrStringSlice is a custom type that can unmarshal both a single string
// (which it splits by comma) and a sequence of strings into a string slice.
type StringOrStringSlice []string

// UnmarshalYAML implements the yaml.Unmarshaler interface.
func (s *StringOrStringSlice) UnmarshalYAML(unmarshal func(any) error) error {
	var v any
	if err := unmarshal(&v); err != nil {
		return err
	}
	switch val := v.(type) {
	case string:
		*s = strings.Split(val, ",")
		return nil
	case []any:
		for _, item := range val {
			if str, ok := item.(string); ok {
				*s = append(*s, str)
			} else {
				return fmt.Errorf("element in sequence is not a string: %v", item)
			}
		}
		return nil
	}
	return fmt.Errorf("cannot unmarshal %T into StringOrStringSlice", v)
}

func (r Config) SourceConfigType() string {
	// Returns BigQuery source type
	return SourceType
}

func (r Config) Initialize(ctx context.Context, tracer trace.Tracer) (sources.Source, error) {
	if r.WriteMode == "" {
		r.WriteMode = WriteModeAllowed
		if r.ReadOnly != nil && *r.ReadOnly {
			r.WriteMode = WriteModeBlocked
		}
	}

	if r.WriteMode != WriteModeAllowed && r.WriteMode != WriteModeBlocked && r.WriteMode != WriteModeProtected {
		return nil, fmt.Errorf("invalid writeMode %q: must be one of %q, %q, or %q", r.WriteMode, WriteModeAllowed, WriteModeProtected, WriteModeBlocked)
	}

	if r.ReadOnly != nil {
		// A writeMode is considered a read-only mode if it is Blocked or Protected.
		isReadOnlyMode := (r.WriteMode == WriteModeBlocked || r.WriteMode == WriteModeProtected)

		// The declared readOnly boolean must match the writeMode's behavior.
		if *r.ReadOnly != isReadOnlyMode {
			return nil, fmt.Errorf("conflicting source configuration: readOnly is %v, but writeMode is %q", *r.ReadOnly, r.WriteMode)
		}
	}

	if r.MaxQueryResultRows == 0 {
		r.MaxQueryResultRows = 50
	}

	if r.WriteMode == WriteModeProtected && strings.ToLower(r.UseClientOAuth) != "false" && r.UseClientOAuth != "" {
		// The protected mode only allows write operations to the session's temporary datasets.
		// when using client OAuth, a new session is created every
		// time a BigQuery tool is invoked. Therefore, no session data can
		// be preserved as needed by the protected mode.
		return nil, fmt.Errorf("writeMode 'protected' cannot be used with useClientOAuth enabled")
	}

	if strings.ToLower(r.UseClientOAuth) != "false" && r.UseClientOAuth != "" && r.ImpersonateServiceAccount != "" {
		return nil, fmt.Errorf("useClientOAuth cannot be used with impersonateServiceAccount")
	}

	endpoint := NormalizeEndpoint(r.APIEndpoint)

	var client *bigqueryapi.Client
	var restService *bigqueryrestapi.Service
	var tokenSource oauth2.TokenSource
	var clientCreator BigqueryClientCreator
	var err error

	s := &Source{
		Config:              r,
		Client:              client,
		RestService:         restService,
		TokenSource:         tokenSource,
		ClientCreator:       clientCreator,
		AuthTokenHeaderName: "Authorization",
	}

	if strings.ToLower(r.UseClientOAuth) == "false" || r.UseClientOAuth == "" {
		// Initializes a BigQuery Google SQL source
		client, restService, tokenSource, err = initBigQueryConnection(ctx, tracer, r.Name, r.Project, r.Location, r.QuotaProject, r.ImpersonateServiceAccount, r.Scopes, endpoint)
		if err != nil {
			return nil, fmt.Errorf("error creating client from ADC: %w", err)
		}
		s.Client = client
		s.RestService = restService
		s.TokenSource = tokenSource

		if r.WriteMode == WriteModeProtected {
			// session-based connections
			s.SessionProvider = s.newBigQuerySessionProvider()
			if logger, logErr := util.LoggerFromContext(ctx); logErr == nil {
				logger.WarnContext(ctx, fmt.Sprintf("BigQuery source %q uses writeMode %q: all callers of this source share a single BigQuery session, so temporary tables and session state are visible to every caller. Do not use this mode for a source shared by multiple users.", r.Name, WriteModeProtected))
			}
		}
	} else {
		if strings.ToLower(r.UseClientOAuth) != "true" {
			s.AuthTokenHeaderName = r.UseClientOAuth
		}
		// use client OAuth
		baseClientCreator, err := newBigQueryClientCreator(ctx, tracer, r.Project, r.Location, r.QuotaProject, r.Name, endpoint)
		if err != nil {
			return nil, fmt.Errorf("error constructing client creator: %w", err)
		}
		setupClientCaching(s, baseClientCreator)
	}

	allowedDatasets := make(map[string]struct{})
	// Get full id of allowed datasets and verify they exist.
	if len(r.AllowedDatasets) > 0 {
		for _, allowed := range r.AllowedDatasets {
			var projectID, datasetID, allowedFullID string
			if strings.Contains(allowed, ".") {
				parts := strings.Split(allowed, ".")
				if len(parts) != 2 {
					return nil, fmt.Errorf("invalid allowedDataset format: %q, expected 'project.dataset' or 'dataset'", allowed)
				}
				projectID = parts[0]
				datasetID = parts[1]
				allowedFullID = allowed
			} else {
				projectID = r.Project
				datasetID = allowed
				allowedFullID = fmt.Sprintf("%s.%s", projectID, datasetID)
			}

			if s.Client != nil {
				dataset := s.Client.DatasetInProject(projectID, datasetID)
				_, err := dataset.Metadata(ctx)
				if err != nil {
					s.Client.Close()
					if gerr, ok := err.(*googleapi.Error); ok && gerr.Code == http.StatusNotFound {
						return nil, fmt.Errorf("allowedDataset '%s' not found in project '%s'", datasetID, projectID)
					}
					return nil, fmt.Errorf("failed to verify allowedDataset '%s' in project '%s': %w", datasetID, projectID, err)
				}
			}
			allowedDatasets[allowedFullID] = struct{}{}
		}
	}

	s.AllowedDatasets = allowedDatasets
	s.SessionProvider = s.newBigQuerySessionProvider()
	s.makeDataplexCatalogClient = s.lazyInitDataplexClient(ctx, tracer)
	return s, nil
}

// setupClientCaching initializes caches and wraps the base client creator with caching logic.
func setupClientCaching(s *Source, baseCreator BigqueryClientCreator) {
	// Define eviction handlers
	onBqEvict := func(key string, value interface{}) {
		if client, ok := value.(*bigqueryapi.Client); ok && client != nil {
			client.Close()
		}
	}
	onDataplexEvict := func(key string, value interface{}) {
		if client, ok := value.(*dataplexapi.CatalogClient); ok && client != nil {
			client.Close()
		}
	}

	// Initialize caches
	s.bqClientCache = sources.NewCache(onBqEvict)
	s.bqRestCache = sources.NewCache(nil)
	s.dataplexCache = sources.NewCache(onDataplexEvict)

	// Create the caching wrapper for the client creator
	s.ClientCreator = func(tokenString string, wantRestService bool) (*bigqueryapi.Client, *bigqueryrestapi.Service, error) {
		// Check cache
		bqClientVal, bqFound := s.bqClientCache.Get(tokenString)

		if wantRestService {
			restServiceVal, restFound := s.bqRestCache.Get(tokenString)
			if bqFound && restFound {
				// Cache hit for both
				return bqClientVal.(*bigqueryapi.Client), restServiceVal.(*bigqueryrestapi.Service), nil
			}
		} else {
			if bqFound {
				return bqClientVal.(*bigqueryapi.Client), nil, nil
			}
		}

		// Cache miss - call the client creator
		client, restService, err := baseCreator(tokenString, wantRestService)
		if err != nil {
			return nil, nil, err
		}

		// Set in cache
		s.bqClientCache.Set(tokenString, client)
		if wantRestService && restService != nil {
			s.bqRestCache.Set(tokenString, restService)
		}

		return client, restService, nil
	}
}

var _ sources.Source = &Source{}

type Source struct {
	Config
	Client                    *bigqueryapi.Client
	RestService               *bigqueryrestapi.Service
	TokenSource               oauth2.TokenSource
	AuthTokenHeaderName       string
	ClientCreator             BigqueryClientCreator
	AllowedDatasets           map[string]struct{}
	sessionMutex              sync.Mutex
	makeDataplexCatalogClient func() (*dataplexapi.CatalogClient, DataplexClientCreator, error)
	SessionProvider           BigQuerySessionProvider
	Session                   *Session

	// Caches for OAuth clients
	bqClientCache *sources.Cache
	bqRestCache   *sources.Cache
	dataplexCache *sources.Cache
}

type Session struct {
	ID           string
	ProjectID    string
	DatasetID    string
	CreationTime time.Time
	LastUsed     time.Time
}

func (s *Source) IsReadOnly() bool {
	return s.WriteMode == WriteModeBlocked || s.WriteMode == WriteModeProtected
}

func (s *Source) SourceType() string {
	// Returns BigQuery Google SQL source type
	return SourceType
}

func (s *Source) ToConfig() sources.SourceConfig {
	cfg := s.Config
	readOnly := s.IsReadOnly()
	cfg.ReadOnly = &readOnly
	return cfg
}

func (s *Source) BigQueryClient() *bigqueryapi.Client {
	return s.Client
}

func (s *Source) BigQueryRestService() *bigqueryrestapi.Service {
	return s.RestService
}

func (s *Source) BigQueryWriteMode() string {
	return s.WriteMode
}

func (s *Source) BigQuerySession() BigQuerySessionProvider {
	return s.SessionProvider
}

func (s *Source) newBigQuerySessionProvider() BigQuerySessionProvider {
	return func(ctx context.Context) (*Session, error) {
		if s.WriteMode != WriteModeProtected {
			return nil, nil
		}

		s.sessionMutex.Lock()
		defer s.sessionMutex.Unlock()

		logger, err := util.LoggerFromContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to get logger from context: %w", err)
		}

		if s.Session != nil {
			// Absolute 7-day lifetime check.
			const sessionMaxLifetime = 7 * 24 * time.Hour
			// This assumes a single task will not exceed 30 minutes, preventing it from failing mid-execution.
			const refreshThreshold = 30 * time.Minute
			if time.Since(s.Session.CreationTime) > (sessionMaxLifetime - refreshThreshold) {
				logger.DebugContext(ctx, "Session is approaching its 7-day maximum lifetime. Creating a new one.")
			} else {
				job := &bigqueryrestapi.Job{
					Configuration: &bigqueryrestapi.JobConfiguration{
						DryRun: true,
						Query: &bigqueryrestapi.JobConfigurationQuery{
							Query:                "SELECT 1",
							UseLegacySql:         new(bool),
							ConnectionProperties: []*bigqueryrestapi.ConnectionProperty{{Key: "session_id", Value: s.Session.ID}},
						},
					},
				}
				_, err := s.RestService.Jobs.Insert(s.Project, job).Do()
				if err == nil {
					s.Session.LastUsed = time.Now()
					return s.Session, nil
				}
				logger.DebugContext(ctx, "Session validation failed (likely expired), creating a new one.", "error", err)
			}
		}

		// Create a new session if one doesn't exist, it has passed its 7-day lifetime,
		// or it failed the validation dry run.

		creationTime := time.Now()
		job := &bigqueryrestapi.Job{
			JobReference: &bigqueryrestapi.JobReference{
				ProjectId: s.Project,
				Location:  s.Location,
			},
			Configuration: &bigqueryrestapi.JobConfiguration{
				DryRun: true,
				Query: &bigqueryrestapi.JobConfigurationQuery{
					Query:         "SELECT 1",
					UseLegacySql:  new(bool),
					CreateSession: true,
				},
			},
		}

		createdJob, err := s.RestService.Jobs.Insert(s.Project, job).Do()
		if err != nil {
			return nil, fmt.Errorf("failed to create new session: %w", err)
		}

		var sessionID, sessionDatasetID, projectID string
		if createdJob.Status != nil && createdJob.Statistics.SessionInfo != nil {
			sessionID = createdJob.Statistics.SessionInfo.SessionId
		} else {
			return nil, fmt.Errorf("failed to get session ID from new session job")
		}

		if createdJob.Configuration != nil && createdJob.Configuration.Query != nil && createdJob.Configuration.Query.DestinationTable != nil {
			sessionDatasetID = createdJob.Configuration.Query.DestinationTable.DatasetId
			projectID = createdJob.Configuration.Query.DestinationTable.ProjectId
		} else {
			return nil, fmt.Errorf("failed to get session dataset ID from new session job")
		}

		s.Session = &Session{
			ID:           sessionID,
			ProjectID:    projectID,
			DatasetID:    sessionDatasetID,
			CreationTime: creationTime,
			LastUsed:     creationTime,
		}
		return s.Session, nil
	}
}

func (s *Source) UseClientAuthorization() bool {
	return strings.ToLower(s.UseClientOAuth) != "false" && s.UseClientOAuth != ""
}

func (s *Source) GetAuthTokenHeaderName() string {
	return s.AuthTokenHeaderName
}

func (s *Source) BigQueryProject() string {
	return s.Project
}

func (s *Source) BigQueryLocation() string {
	return s.Location
}

func (s *Source) BigQueryQuotaProject() string {
	return s.QuotaProject
}

func (s *Source) BigQueryTokenSource() oauth2.TokenSource {
	return s.TokenSource
}

func (s *Source) BigQueryTokenSourceWithScope(ctx context.Context, scopes []string) (oauth2.TokenSource, error) {
	if len(scopes) == 0 {
		scopes = s.Scopes
		if len(scopes) == 0 {
			scopes = []string{CloudPlatformScope}
		}
	}

	if s.ImpersonateServiceAccount != "" {
		// Create impersonated credentials token source with the requested scopes
		ts, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
			TargetPrincipal: s.ImpersonateServiceAccount,
			Scopes:          scopes,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to create impersonated credentials for %q with scopes %v: %w", s.ImpersonateServiceAccount, scopes, err)
		}
		return ts, nil
	}
	return google.DefaultTokenSource(ctx, scopes...)
}

func (s *Source) GetMaxQueryResultRows() int {
	return s.MaxQueryResultRows
}

func (s *Source) GetMaximumBytesBilled() int64 {
	return s.MaximumBytesBilled
}

func (s *Source) BigQueryClientCreator() BigqueryClientCreator {
	return s.ClientCreator
}

func (s *Source) BigQueryAllowedDatasets() []string {
	if len(s.AllowedDatasets) == 0 {
		return nil
	}
	datasets := make([]string, 0, len(s.AllowedDatasets))
	for d := range s.AllowedDatasets {
		datasets = append(datasets, d)
	}
	sort.Strings(datasets)
	return datasets
}

// IsDatasetAllowed checks if a given dataset is accessible based on the source's configuration.
func (s *Source) IsDatasetAllowed(projectID, datasetID string) bool {
	// If the normalized map is empty, it means no restrictions were configured.
	if len(s.AllowedDatasets) == 0 {
		return true
	}

	targetDataset := fmt.Sprintf("%s.%s", projectID, datasetID)
	_, ok := s.AllowedDatasets[targetDataset]
	return ok
}

func (s *Source) MakeDataplexCatalogClient() func() (*dataplexapi.CatalogClient, DataplexClientCreator, error) {
	return s.makeDataplexCatalogClient
}

func (s *Source) lazyInitDataplexClient(ctx context.Context, tracer trace.Tracer) func() (*dataplexapi.CatalogClient, DataplexClientCreator, error) {
	var once sync.Once
	var client *dataplexapi.CatalogClient
	var clientCreator DataplexClientCreator
	var err error

	return func() (*dataplexapi.CatalogClient, DataplexClientCreator, error) {
		once.Do(func() {
			c, cc, e := initDataplexConnection(ctx, tracer, s.Name, s.Project, s.UseClientAuthorization(), s.ImpersonateServiceAccount, s.Scopes)
			if e != nil {
				err = fmt.Errorf("failed to initialize dataplex client: %w", e)
				return
			}
			client = c

			// If using OAuth, wrap the provided client creator (cc) with caching logic
			if s.UseClientAuthorization() && cc != nil {
				clientCreator = func(tokenString string) (*dataplexapi.CatalogClient, error) {
					// Check cache
					if val, found := s.dataplexCache.Get(tokenString); found {
						return val.(*dataplexapi.CatalogClient), nil
					}

					// Cache miss - call client creator
					dpClient, err := cc(tokenString)
					if err != nil {
						return nil, err
					}

					// Set in cache
					s.dataplexCache.Set(tokenString, dpClient)
					return dpClient, nil
				}
			} else {
				// Not using OAuth or no creator was returned
				clientCreator = cc
			}
		})
		return client, clientCreator, err
	}
}

func (s *Source) RetrieveClientAndService(accessToken tools.AccessToken) (*bigqueryapi.Client, *bigqueryrestapi.Service, error) {
	bqClient := s.BigQueryClient()
	restService := s.BigQueryRestService()

	// Initialize new client if using user OAuth token
	if s.UseClientAuthorization() {
		tokenStr, err := accessToken.ParseBearerToken()
		if err != nil {
			return nil, nil, fmt.Errorf("error parsing access token: %w", err)
		}
		bqClient, restService, err = s.BigQueryClientCreator()(tokenStr, true)
		if err != nil {
			return nil, nil, fmt.Errorf("error creating client from OAuth access token: %w", err)
		}
	}
	return bqClient, restService, nil
}

// AppendJobLabels merges the SQLCommenter attributes into the given job
// labels, honoring the source's sqlCommenter override. RunSQL applies it to
// every query it executes; tools that build query jobs directly (e.g. the
// model-creation statement in bigquery-analyze-contribution) call it to give
// those jobs the same labels.
func (s *Source) AppendJobLabels(ctx context.Context, labels map[string]string) map[string]string {
	return sqlcommenter.AppendLabels(ctx, labels, SourceType, s.SQLCommenter)
}

func (s *Source) RunSQL(ctx context.Context, bqClient *bigqueryapi.Client, statement, statementType string, params []bigqueryapi.QueryParameter, connProps []*bigqueryapi.ConnectionProperty, labels map[string]string) (any, error) {
	query := bqClient.Query(statement)
	query.Location = bqClient.Location
	if params != nil {
		query.Parameters = params
	}
	if connProps != nil {
		query.ConnectionProperties = connProps
	}
	// BigQuery attaches SQLCommenter attributes as native job labels rather
	// than SQL-text comments, so they surface in INFORMATION_SCHEMA.JOBS and
	// billing exports without query text parsing.
	labels = s.AppendJobLabels(ctx, labels)
	if labels != nil {
		query.Labels = labels
	}
	if s.MaximumBytesBilled > 0 {
		query.MaxBytesBilled = s.MaximumBytesBilled
	}

	// This block handles SELECT statements, which return a row set.
	// We iterate through the results, convert each row into a map of
	// column names to values, and return the collection of rows.
	job, err := query.Run(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to execute query: %w", err)
	}
	it, err := job.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to read query results: %w", err)
	}

	out := []any{}
	for s.MaxQueryResultRows <= 0 || len(out) < s.MaxQueryResultRows {
		var val []bigqueryapi.Value
		err = it.Next(&val)
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("unable to iterate through query results: %w", err)
		}
		schema := it.Schema
		row := orderedmap.Row{}
		for i, field := range schema {
			row.Add(field.Name, NormalizeFieldValue(field, val[i]))
		}
		out = append(out, row)
	}
	// If the query returned any rows, return them directly.
	if len(out) > 0 {
		return out, nil
	}

	// This handles the standard case for a SELECT query that successfully
	// executes but returns zero rows.
	if statementType == "SELECT" {
		return "The query returned 0 rows.", nil
	}
	// This is the fallback for a successful query that doesn't return content.
	// In most cases, this will be for DML/DDL statements like INSERT, UPDATE, CREATE, etc.
	// However, it is also possible that this was a query that was expected to return rows
	// but returned none, a case that we cannot distinguish here.
	return "Query executed successfully and returned no content.", nil
}

// NormalizeValue converts BigQuery specific types to standard JSON-compatible types.
// Specifically, it handles *big.Rat (used for NUMERIC/BIGNUMERIC) by converting
// them to decimal strings with up to 38 digits of precision, trimming trailing zeros.
// It recursively handles slices (arrays) and maps (structs) using reflection.
func NormalizeValue(v any) any {
	if v == nil {
		return nil
	}

	// Handle INTERVAL. Return BigQuery's canonical string format
	// (e.g. "1-2 3 4:5:6.789") instead of encoding the client's struct
	// field by field.
	if iv, ok := v.(*bigqueryapi.IntervalValue); ok {
		if iv == nil {
			return nil
		}
		return formatInterval(iv)
	}

	// Handle RANGE. Return BigQuery's range literal (e.g.
	// "[2024-01-01, UNBOUNDED)") instead of encoding the client's struct as
	// {"start": ..., "end": ...}, which hides that the end is exclusive and
	// shows an unbounded side as null.
	if rv, ok := v.(*bigqueryapi.RangeValue); ok {
		if rv == nil {
			return nil
		}
		return "[" + rangeBound(rv.Start) + ", " + rangeBound(rv.End) + ")"
	}

	// FLOAT64 NaN and ±Infinity have no JSON number form, so encoding/json
	// fails on them. Return the strings BigQuery itself uses for these values
	// in JSON ("NaN", "Infinity", "-Infinity"). Finite values are unchanged.
	if f, ok := v.(float64); ok {
		switch {
		case math.IsNaN(f):
			return "NaN"
		case math.IsInf(f, 1):
			return "Infinity"
		case math.IsInf(f, -1):
			return "-Infinity"
		}
		return v
	}

	// Handle *big.Rat specifically.
	if rat, ok := v.(*big.Rat); ok {
		// Convert big.Rat to a decimal string.
		// Use a precision of 38 digits (enough for BIGNUMERIC and NUMERIC)
		// and trim trailing zeros to match BigQuery's behavior.
		s := rat.FloatString(38)
		if strings.Contains(s, ".") {
			s = strings.TrimRight(s, "0")
			s = strings.TrimRight(s, ".")
		}
		return s
	}

	// Use reflection for slices and maps to handle various underlying types.
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		// Preserve []byte as is, so json.Marshal encodes it as Base64 string (BigQuery BYTES behavior).
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		newSlice := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			newSlice[i] = NormalizeValue(rv.Index(i).Interface())
		}
		return newSlice
	case reflect.Map:
		// Ensure keys are strings to produce a JSON-compatible map.
		if rv.Type().Key().Kind() != reflect.String {
			return v
		}
		newMap := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			newMap[iter.Key().String()] = NormalizeValue(iter.Value().Interface())
		}
		return newMap
	}

	return v
}

// rangeBound formats one side of a RANGE. A missing side is unbounded.
// TIMESTAMP bounds use RFC 3339, matching how TIMESTAMP columns are returned;
// DATE and DATETIME bounds use their canonical string form.
func rangeBound(v bigqueryapi.Value) string {
	switch b := v.(type) {
	case nil:
		return "UNBOUNDED"
	case time.Time:
		return b.Format(time.RFC3339Nano)
	case fmt.Stringer:
		return b.String()
	default:
		return fmt.Sprint(b)
	}
}

// formatInterval returns an INTERVAL in BigQuery's canonical string format.
// IntervalValue.String trims trailing zeros from fractional seconds
// ("0-0 0 0:0:0.5"), but BigQuery prints the fraction with exactly 3 digits
// when it fits in milliseconds and 6 digits otherwise ("0-0 0 0:0:0.500",
// "0-0 0 0:0:0.123456"). This pads the fraction back to that width.
func formatInterval(iv *bigqueryapi.IntervalValue) string {
	s := iv.String()
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return s
	}
	frac := len(s) - i - 1
	width := 6
	if frac <= 3 {
		width = 3
	}
	if pad := width - frac; pad > 0 {
		s += strings.Repeat("0", pad)
	}
	return s
}

// NormalizeFieldValue converts a BigQuery value using its schema field, so that
// STRUCT (RECORD) values keep their field names. When a row is read into
// []bigqueryapi.Value, the BigQuery client returns each RECORD as a positional
// []bigqueryapi.Value and keeps the field names only in the schema. This walks
// field.Schema to rebuild the names in schema order, recursing into nested and
// repeated records. Every other value goes through NormalizeValue unchanged.
//
// A field counts as a record when it has a nested schema, the same check the
// BigQuery client uses when it loads rows into a map. This covers both type
// names the API uses for records, "RECORD" and its alias "STRUCT".
func NormalizeFieldValue(field *bigqueryapi.FieldSchema, v any) any {
	if v == nil || field == nil || len(field.Schema) == 0 {
		return NormalizeValue(v)
	}
	if field.Repeated {
		elems, ok := v.([]bigqueryapi.Value)
		if !ok {
			return NormalizeValue(v)
		}
		out := make([]any, len(elems))
		for i, elem := range elems {
			out[i] = recordToRow(field.Schema, elem)
		}
		return out
	}
	return recordToRow(field.Schema, v)
}

// recordToRow turns one positional RECORD value into an ordered row keyed by
// the record's field names. It falls back to NormalizeValue if the value does
// not match the schema.
func recordToRow(schema bigqueryapi.Schema, v any) any {
	vals, ok := v.([]bigqueryapi.Value)
	if !ok || len(vals) != len(schema) {
		return NormalizeValue(v)
	}
	row := orderedmap.Row{}
	for i, f := range schema {
		row.Add(f.Name, NormalizeFieldValue(f, vals[i]))
	}
	return row
}

// NormalizeEndpoint canonicalizes a raw endpoint string for use with option.WithEndpoint.
// Empty or whitespace-only input returns "" (no override). If no scheme is present,
// "https://" is assumed. A default port (:443, or :80 for http) is appended when the
// host carries none. Trailing slashes are stripped.
func NormalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	if u.Port() == "" {
		if u.Scheme == "http" {
			u.Host = u.Hostname() + ":80"
		} else {
			u.Host = u.Hostname() + ":443"
		}
	}
	if u.Path == "/" {
		u.Path = ""
	}
	return u.String()
}

func initBigQueryConnection(
	ctx context.Context,
	tracer trace.Tracer,
	name string,
	project string,
	location string,
	quotaProject string,
	impersonateServiceAccount string,
	scopes []string,
	endpoint string,
) (*bigqueryapi.Client, *bigqueryrestapi.Service, oauth2.TokenSource, error) {
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	var tokenSource oauth2.TokenSource
	var opts []option.ClientOption

	var credScopes []string
	if len(scopes) > 0 {
		credScopes = scopes
	} else if impersonateServiceAccount != "" {
		credScopes = []string{CloudPlatformScope}
	} else {
		credScopes = []string{bigqueryapi.Scope}
	}

	if impersonateServiceAccount != "" {
		baseCred, err := sources.NewReloadingDefaultCredentials(ctx, sources.ADCReloadParams{
			Name:                  name,
			Scopes:                []string{CloudPlatformScope},
			SkipQuotaProjectGuard: true,
		})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to prepare base credentials to impersonate %q: %w", impersonateServiceAccount, err)
		}
		// Create impersonated credentials token source
		// This broader scope is needed for tools like conversational analytics
		cloudPlatformTokenSource, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
			TargetPrincipal: impersonateServiceAccount,
			Scopes:          credScopes,
		}, option.WithCredentials(baseCred))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to create impersonated credentials for %q: %w", impersonateServiceAccount, err)
		}
		tokenSource = cloudPlatformTokenSource
		opts = []option.ClientOption{
			option.WithUserAgent(userAgent),
			option.WithTokenSource(cloudPlatformTokenSource),
		}
	} else {
		// Use default credentials
		cred, err := sources.NewReloadingDefaultCredentials(ctx, sources.ADCReloadParams{
			Name:            name,
			Scopes:          credScopes,
			QuotaProjectPin: quotaProject,
		})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to prepare default credentials for BigQuery source %q: %w", name, err)
		}
		tokenSource = cred.TokenSource
		opts = []option.ClientOption{
			option.WithUserAgent(userAgent),
			option.WithCredentials(cred),
		}
	}

	if endpoint != "" {
		opts = append(opts, option.WithEndpoint(endpoint))
	}
	if quotaProject != "" {
		opts = append(opts, option.WithQuotaProject(quotaProject))
	}

	// Initialize the high-level BigQuery client
	client, err := bigqueryapi.NewClient(ctx, project, opts...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to create BigQuery client for project %q: %w", project, err)
	}
	client.Location = location

	// Initialize the low-level BigQuery REST service using the same credentials
	restService, err := bigqueryrestapi.NewService(ctx, opts...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to create BigQuery v2 service: %w", err)
	}

	return client, restService, tokenSource, nil
}

// initBigQueryConnectionWithOAuthToken initialize a BigQuery client with an
// OAuth access token.
func initBigQueryConnectionWithOAuthToken(
	ctx context.Context,
	tracer trace.Tracer,
	project string,
	location string,
	quotaProject string,
	name string,
	userAgent string,
	tokenString string,
	wantRestService bool,
	endpoint string,
) (*bigqueryapi.Client, *bigqueryrestapi.Service, error) {
	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()
	// Construct token source
	token := &oauth2.Token{
		AccessToken: string(tokenString),
	}
	ts := oauth2.StaticTokenSource(token)

	opts := []option.ClientOption{
		option.WithUserAgent(userAgent),
		option.WithTokenSource(ts),
	}
	if endpoint != "" {
		opts = append(opts, option.WithEndpoint(endpoint))
	}
	if quotaProject != "" {
		opts = append(opts, option.WithQuotaProject(quotaProject))
	}

	// Initialize the BigQuery client with tokenSource
	client, err := bigqueryapi.NewClient(ctx, project, opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create BigQuery client for project %q: %w", project, err)
	}
	client.Location = location

	if wantRestService {
		// Initialize the low-level BigQuery REST service using the same credentials
		restService, err := bigqueryrestapi.NewService(ctx, opts...)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create BigQuery v2 service: %w", err)
		}
		return client, restService, nil
	}

	return client, nil, nil
}

// newBigQueryClientCreator sets the project parameters for the init helper
// function. The returned function takes in an OAuth access token and uses it to
// create a BQ client.
func newBigQueryClientCreator(
	ctx context.Context,
	tracer trace.Tracer,
	project string,
	location string,
	quotaProject string,
	name string,
	endpoint string,
) (func(string, bool) (*bigqueryapi.Client, *bigqueryrestapi.Service, error), error) {
	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, err
	}

	return func(tokenString string, wantRestService bool) (*bigqueryapi.Client, *bigqueryrestapi.Service, error) {
		return initBigQueryConnectionWithOAuthToken(ctx, tracer, project, location, quotaProject, name, userAgent, tokenString, wantRestService, endpoint)
	}, nil
}

func initDataplexConnection(
	ctx context.Context,
	tracer trace.Tracer,
	name string,
	project string,
	useClientOAuth bool,
	impersonateServiceAccount string,
	scopes []string,
) (*dataplexapi.CatalogClient, DataplexClientCreator, error) {
	var client *dataplexapi.CatalogClient
	var clientCreator DataplexClientCreator
	var err error

	ctx, span := sources.InitConnectionSpan(ctx, tracer, SourceType, name)
	defer span.End()

	userAgent, err := util.UserAgentFromContext(ctx)
	if err != nil {
		return nil, nil, err
	}

	if useClientOAuth {
		clientCreator = newDataplexClientCreator(ctx, project, userAgent)
	} else {
		var opts []option.ClientOption

		credScopes := scopes
		if len(credScopes) == 0 {
			credScopes = []string{CloudPlatformScope}
		}

		if impersonateServiceAccount != "" {
			baseCred, err := sources.NewReloadingDefaultCredentials(ctx, sources.ADCReloadParams{
				Name:                  name,
				Scopes:                []string{CloudPlatformScope},
				SkipQuotaProjectGuard: true,
			})
			if err != nil {
				return nil, nil, fmt.Errorf("failed to prepare base credentials to impersonate %q: %w", impersonateServiceAccount, err)
			}
			// Create impersonated credentials token source
			ts, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
				TargetPrincipal: impersonateServiceAccount,
				Scopes:          credScopes,
			}, option.WithCredentials(baseCred))
			if err != nil {
				return nil, nil, fmt.Errorf("failed to create impersonated credentials for %q: %w", impersonateServiceAccount, err)
			}
			opts = []option.ClientOption{
				option.WithUserAgent(userAgent),
				option.WithTokenSource(ts),
			}
		} else {
			// Use default credentials
			cred, err := sources.NewReloadingDefaultCredentials(ctx, sources.ADCReloadParams{
				Name:   name,
				Scopes: credScopes,
			})
			if err != nil {
				return nil, nil, fmt.Errorf("failed to prepare default credentials for the Dataplex client of source %q: %w", name, err)
			}
			opts = []option.ClientOption{
				option.WithUserAgent(userAgent),
				option.WithCredentials(cred),
			}
		}

		client, err = dataplexapi.NewCatalogClient(ctx, opts...)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create Dataplex client for project %q: %w", project, err)
		}
	}

	return client, clientCreator, nil
}

func initDataplexConnectionWithOAuthToken(
	ctx context.Context,
	project string,
	userAgent string,
	tokenString string,
) (*dataplexapi.CatalogClient, error) {
	// Construct token source
	token := &oauth2.Token{
		AccessToken: string(tokenString),
	}
	ts := oauth2.StaticTokenSource(token)

	client, err := dataplexapi.NewCatalogClient(ctx, option.WithUserAgent(userAgent), option.WithTokenSource(ts))
	if err != nil {
		return nil, fmt.Errorf("failed to create Dataplex client for project %q: %w", project, err)
	}
	return client, nil
}

func newDataplexClientCreator(
	ctx context.Context,
	project string,
	userAgent string,
) func(string) (*dataplexapi.CatalogClient, error) {
	return func(tokenString string) (*dataplexapi.CatalogClient, error) {
		return initDataplexConnectionWithOAuthToken(ctx, project, userAgent, tokenString)
	}
}

func searchCatalogParamStrings(params map[string]any, name string) ([]string, error) {
	values, ok := params[name].([]any)
	if !ok {
		return nil, util.NewAgentError(fmt.Sprintf("invalid or missing '%s' parameter; expected an array", name), nil)
	}
	typed, err := parameters.ConvertAnySliceToTyped(values, "string")
	if err != nil {
		return nil, util.NewAgentError(fmt.Sprintf("can't convert %s to an array of strings", name), err)
	}
	return typed.([]string), nil
}

func searchCatalogAnyStrings(values []string) []any {
	result := make([]any, len(values))
	for i, value := range values {
		result[i] = value
	}
	return result
}

// searchCatalogParams applies the allowlist before Dataplex truncates the
// search page. Filtering only after ExecuteSearch can discard the entire page
// while allowed matches exist on a later page.
func (s *Source) searchCatalogParams(params map[string]any) (map[string]any, error) {
	if len(s.AllowedDatasets) == 0 {
		return params, nil
	}
	projectIDs, err := searchCatalogParamStrings(params, "projectIds")
	if err != nil {
		return nil, err
	}
	datasetIDs, err := searchCatalogParamStrings(params, "datasetIds")
	if err != nil {
		return nil, err
	}
	scoped := make(map[string]any, len(params))
	for key, value := range params {
		scoped[key] = value
	}

	if len(projectIDs) > 0 && len(datasetIDs) > 0 {
		for _, projectID := range projectIDs {
			for _, datasetID := range datasetIDs {
				if !s.IsDatasetAllowed(projectID, datasetID) {
					return nil, util.NewAgentError(fmt.Sprintf("access denied to dataset '%s' in project '%s' because it is not in the configured allowedDatasets list", datasetID, projectID), nil)
				}
			}
		}
		return scoped, nil
	}

	if len(projectIDs) > 0 {
		allowedNames := make(map[string]struct{})
		for _, projectID := range projectIDs {
			found := false
			for fullID := range s.AllowedDatasets {
				project, dataset, _ := strings.Cut(fullID, ".")
				if project == projectID {
					allowedNames[dataset] = struct{}{}
					found = true
				}
			}
			if !found {
				return nil, util.NewAgentError(fmt.Sprintf("project '%s' has no datasets in the configured allowedDatasets list", projectID), nil)
			}
		}
		names := make([]string, 0, len(allowedNames))
		for name := range allowedNames {
			names = append(names, name)
		}
		sort.Strings(names)
		scoped["datasetIds"] = searchCatalogAnyStrings(names)
		return scoped, nil
	}

	if len(datasetIDs) > 0 {
		allowedProjects := make(map[string]struct{})
		for _, datasetID := range datasetIDs {
			found := false
			for fullID := range s.AllowedDatasets {
				project, dataset, _ := strings.Cut(fullID, ".")
				if dataset == datasetID {
					allowedProjects[project] = struct{}{}
					found = true
				}
			}
			if !found {
				return nil, util.NewAgentError(fmt.Sprintf("dataset '%s' is not in the configured allowedDatasets list", datasetID), nil)
			}
		}
		projects := make([]string, 0, len(allowedProjects))
		for project := range allowedProjects {
			projects = append(projects, project)
		}
		sort.Strings(projects)
		scoped["projectIds"] = searchCatalogAnyStrings(projects)
		return scoped, nil
	}

	allowedProjects := make(map[string]struct{})
	allowedNames := make(map[string]struct{})
	for fullID := range s.AllowedDatasets {
		project, dataset, _ := strings.Cut(fullID, ".")
		allowedProjects[project] = struct{}{}
		allowedNames[dataset] = struct{}{}
	}
	projects := make([]string, 0, len(allowedProjects))
	for project := range allowedProjects {
		projects = append(projects, project)
	}
	names := make([]string, 0, len(allowedNames))
	for name := range allowedNames {
		names = append(names, name)
	}
	sort.Strings(projects)
	sort.Strings(names)
	scoped["projectIds"] = searchCatalogAnyStrings(projects)
	scoped["datasetIds"] = searchCatalogAnyStrings(names)
	return scoped, nil
}

func (s *Source) InvokeSearchCatalog(ctx context.Context, params map[string]any, tokenStr string) ([]searchcatalog.DataplexSearchResponse, error) {
	typeMap := map[string]string{
		"bigquery-connection":  "CONNECTION",
		"bigquery-data-policy": "POLICY",
		"bigquery-dataset":     "DATASET",
		"bigquery-model":       "MODEL",
		"bigquery-routine":     "ROUTINE",
		"bigquery-table":       "TABLE",
		"bigquery-view":        "VIEW",
	}
	scopedParams, err := s.searchCatalogParams(params)
	if err != nil {
		return nil, err
	}
	catalogClient, dataplexClientCreator, err := s.MakeDataplexCatalogClient()()
	if err != nil {
		return nil, fmt.Errorf("failed to get dataplex client: %w", err)
	}
	results, err := searchcatalog.InvokeSearchCatalog(
		ctx,
		scopedParams,
		tokenStr,
		"bigquery",
		"datasetIds",
		typeMap,
		s.BigQueryProject(),
		func(ctx context.Context, token string) (*dataplexapi.CatalogClient, error) {
			if token != "" {
				return dataplexClientCreator(token)
			}
			return catalogClient, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return s.filterSearchCatalogByAllowedDatasets(results), nil
}

// bigQueryDatasetFromResource pulls the project and dataset out of a BigQuery
// resource path returned by Dataplex Catalog, either relative
// ("projects/{project}/datasets/{dataset}/...") or full
// ("//bigquery.googleapis.com/projects/{project}/datasets/{dataset}/...").
// ok is false for resources that aren't dataset-scoped, e.g. a connection or a
// project-level policy.
func bigQueryDatasetFromResource(resource string) (projectID, datasetID string, ok bool) {
	path := resource
	if strings.HasPrefix(path, "//") {
		var found bool
		path, found = strings.CutPrefix(path, "//bigquery.googleapis.com/")
		if !found {
			return "", "", false
		}
	}
	parts := strings.Split(path, "/")
	// The project and dataset segments must both be present and non-empty; a path
	// like `projects//datasets/d` or `projects/p/datasets/` is malformed and must
	// not be treated as a valid dataset for allowlist filtering.
	if len(parts) < 4 || parts[0] != "projects" || parts[2] != "datasets" || parts[1] == "" || parts[3] == "" {
		return "", "", false
	}
	return parts[1], parts[3], true
}

// filterSearchCatalogByAllowedDatasets keeps only the results whose dataset is
// permitted by the source's allowedDatasets. When an allowlist is configured,
// entries that aren't dataset-scoped (connections, project-level policies) are
// dropped too, since the allowlist is meant to confine access to those
// datasets. The other BigQuery tools enforce the allowlist inline; search
// results come back from Dataplex unfiltered, so this filters them on the way
// out. InvokeSearchCatalog also scopes the Dataplex query itself so the first
// page is collected from allowed datasets instead of being filled by other
// datasets and discarded here.
func (s *Source) filterSearchCatalogByAllowedDatasets(results []searchcatalog.DataplexSearchResponse) []searchcatalog.DataplexSearchResponse {
	if len(s.AllowedDatasets) == 0 {
		return results
	}
	filtered := make([]searchcatalog.DataplexSearchResponse, 0, len(results))
	for _, r := range results {
		projectID, datasetID, ok := bigQueryDatasetFromResource(r.Resource)
		if ok && s.IsDatasetAllowed(projectID, datasetID) {
			filtered = append(filtered, r)
		}
	}
	return filtered
}
