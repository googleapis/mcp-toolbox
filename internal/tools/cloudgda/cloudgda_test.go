// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cloudgda_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"cloud.google.com/go/geminidataanalytics/apiv1beta/geminidataanalyticspb"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	cloudgdatool "github.com/googleapis/mcp-toolbox/internal/tools/cloudgda"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	t.Parallel()
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: tool
			name: my-gda-query-tool
			type: cloud-gemini-data-analytics-query
			source: gda-api-source
			description: Test Description
			location: us-central1
			context:
				datasourceReferences:
					spannerReference:
						databaseReference:
							projectId:  "cloud-db-nl2sql"
							instanceId: "evalbench"
							databaseId: "financial"
							engine:     "GOOGLE_SQL"
						agentContextReference:
							contextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates"
			generationOptions:
				generateQueryResult: true
			`,
			want: map[string]tools.ToolConfig{
				"my-gda-query-tool": cloudgdatool.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "my-gda-query-tool",
						Description:  "Test Description",
						AuthRequired: []string{},
					},
					Type:     "cloud-gemini-data-analytics-query",
					Source:   "gda-api-source",
					Location: "us-central1",
					Context: &cloudgdatool.QueryDataContext{
						QueryDataContext: &geminidataanalyticspb.QueryDataContext{
							DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
								References: &geminidataanalyticspb.DatasourceReferences_SpannerReference{
									SpannerReference: &geminidataanalyticspb.SpannerReference{
										DatabaseReference: &geminidataanalyticspb.SpannerDatabaseReference{
											ProjectId:  "cloud-db-nl2sql",
											InstanceId: "evalbench",
											DatabaseId: "financial",
											Engine:     geminidataanalyticspb.SpannerDatabaseReference_GOOGLE_SQL,
										},
										AgentContextReference: &geminidataanalyticspb.AgentContextReference{
											ContextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates",
										},
									},
								},
							},
						},
					},
					GenerationOptions: &cloudgdatool.GenerationOptions{
						GenerationOptions: &geminidataanalyticspb.GenerationOptions{
							GenerateQueryResult: true,
						},
					},
				},
			},
		},
	}
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if !cmp.Equal(tc.want, got, cmpopts.IgnoreUnexported(geminidataanalyticspb.QueryDataContext{}, geminidataanalyticspb.DatasourceReferences{}, geminidataanalyticspb.SpannerReference{}, geminidataanalyticspb.SpannerDatabaseReference{}, geminidataanalyticspb.AgentContextReference{}, geminidataanalyticspb.GenerationOptions{}, geminidataanalyticspb.DatasourceReferences_SpannerReference{})) {
				t.Fatalf("incorrect parse: want %v, got %v", tc.want, got)
			}
		})
	}
}

// fakeSource implements the compatibleSource interface for testing.
type fakeSource struct {
	projectID      string
	useClientOAuth bool
	expectedQuery  string
	expectedParent string
	response       *geminidataanalyticspb.QueryDataResponse
}

func (f *fakeSource) GetProjectID() string {
	return f.projectID
}

func (f *fakeSource) UseClientAuthorization() bool {
	return f.useClientOAuth
}

func (f *fakeSource) IsReadOnly() bool {
	return false
}

func (f *fakeSource) SourceType() string {
	return "cloud-gemini-data-analytics"
}

func (f *fakeSource) ToConfig() sources.SourceConfig {
	return nil
}

func (f *fakeSource) Initialize(ctx context.Context, tracer interface{}) (sources.Source, error) {
	return f, nil
}

func (f *fakeSource) RunQuery(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	if req.Prompt != f.expectedQuery {
		return nil, fmt.Errorf("unexpected query: got %q, want %q", req.Prompt, f.expectedQuery)
	}
	if req.Parent != f.expectedParent {
		return nil, fmt.Errorf("unexpected parent: got %q, want %q", req.Parent, f.expectedParent)
	}
	// Basic validation of context/options could be added here if needed,
	// but the test case mainly checks if they are passed correctly via successful invocation.

	return f.response, nil
}

type capturingSource struct {
	projectID      string
	useClientOAuth bool
	runQueryFn     func(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error)
}

func (c *capturingSource) GetProjectID() string           { return c.projectID }
func (c *capturingSource) UseClientAuthorization() bool   { return c.useClientOAuth }
func (c *capturingSource) IsReadOnly() bool               { return false }
func (c *capturingSource) SourceType() string             { return "cloud-gemini-data-analytics" }
func (c *capturingSource) ToConfig() sources.SourceConfig { return nil }
func (c *capturingSource) RunQuery(ctx context.Context, token string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
	return c.runQueryFn(ctx, token, req)
}

func TestInitialize(t *testing.T) {
	t.Parallel()

	tcs := []struct {
		desc string
		cfg  cloudgdatool.Config
	}{
		{
			desc: "successful initialization",
			cfg: cloudgdatool.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "my-gda-query-tool",
					Description: "Test Description",
				},
				Type:     "cloud-gemini-data-analytics-query",
				Source:   "gda-api-source",
				Location: "us-central1",
			},
		},
	}

	// No incompatible source for testing needed with fakeSource
	for _, tc := range tcs {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			tool, err := tc.cfg.Initialize(context.Background())
			if err != nil {
				t.Fatalf("did not expect an error but got: %v", err)
			}
			// Basic sanity check on the returned tool
			_ = tool // Avoid unused variable error
		})
	}
}

func TestInvoke(t *testing.T) {
	t.Parallel()

	projectID := "test-project"
	location := "us-central1"
	query := "How many accounts who have region in Prague are eligible for loans?"
	expectedParent := fmt.Sprintf("projects/%s/locations/%s", projectID, location)

	// Prepare expected response
	expectedResp := &geminidataanalyticspb.QueryDataResponse{
		GeneratedQuery:        "SELECT count(*) FROM accounts WHERE region = 'Prague' AND eligible_for_loans = true;",
		NaturalLanguageAnswer: "There are 5 accounts in Prague eligible for loans.",
	}

	fake := &fakeSource{
		projectID:      projectID,
		expectedQuery:  query,
		expectedParent: expectedParent,
		response:       expectedResp,
	}

	// Initialize the tool config with context
	toolCfg := cloudgdatool.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "query-data-tool",
			Description: "Query Gemini Data Analytics",
		},
		Type:     "cloud-gemini-data-analytics-query",
		Source:   "mock-gda-source",
		Location: location,
		Context: &cloudgdatool.QueryDataContext{
			QueryDataContext: &geminidataanalyticspb.QueryDataContext{
				DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
					References: &geminidataanalyticspb.DatasourceReferences_SpannerReference{
						SpannerReference: &geminidataanalyticspb.SpannerReference{
							DatabaseReference: &geminidataanalyticspb.SpannerDatabaseReference{
								ProjectId:  "cloud-db-nl2sql",
								InstanceId: "evalbench",
								DatabaseId: "financial",
								Engine:     geminidataanalyticspb.SpannerDatabaseReference_GOOGLE_SQL,
							},
							AgentContextReference: &geminidataanalyticspb.AgentContextReference{
								ContextSetId: "projects/cloud-db-nl2sql/locations/us-east1/contextSets/bdf_gsql_gemini_all_templates",
							},
						},
					},
				},
			},
		},
		GenerationOptions: &cloudgdatool.GenerationOptions{
			GenerationOptions: &geminidataanalyticspb.GenerationOptions{
				GenerateQueryResult: true,
			},
		},
	}

	tool, err := toolCfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	// Prepare parameters for invocation - ONLY query
	params := parameters.ParamValues{
		{Name: "query", Value: query},
	}

	ctx := testutils.ContextWithUserAgent(context.Background(), "test-user-agent")

	// Invoke the tool
	result, err := tool.Invoke(ctx, fake, params, "")
	if err != nil {
		t.Fatalf("tool invocation failed: %v", err)
	}

	gotResp, ok := result.(*geminidataanalyticspb.QueryDataResponse)
	if !ok {
		t.Fatalf("expected result type *geminidataanalyticspb.QueryDataResponse, got %T", result)
	}

	if diff := cmp.Diff(expectedResp, gotResp, cmpopts.IgnoreUnexported(geminidataanalyticspb.QueryDataResponse{})); diff != "" {
		t.Errorf("unexpected result mismatch (-want +got):\n%s", diff)
	}
}

func TestParseAllDatasourcesAndPSVYaml(t *testing.T) {
	t.Parallel()
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	validCases := []struct {
		desc        string
		yamlIn      string
		checkParsed func(t *testing.T, cfg cloudgdatool.Config)
	}{
		{
			desc: "alloydb with static list PSV and dynamic authServices PSV",
			yamlIn: `
			kind: tool
			name: query_user_invoices
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query user invoices
			context:
				datasourceReferences:
					alloydb:
						databaseReference:
							projectId: my-proj
							region: us-central1
							clusterId: my-cluster
							instanceId: my-instance
							databaseId: app_db
							tableIds:
								- billing.v_user_invoices
				parameterizedSecureViewParameters:
					parameters:
						- key: app_env
						  value: prod
			psvParameters:
				- name: app_user_id
				  type: string
				  description: Verified user ID
				  authServices:
					- name: test_oidc_auth
					  field: sub
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				if cfg.Context.GetDatasourceReferences().GetAlloydb().GetDatabaseReference().GetClusterId() != "my-cluster" {
					t.Fatalf("alloydb clusterId not parsed")
				}
				if len(cfg.Context.GetParameterizedSecureViewParameters().GetParameters()) != 1 {
					t.Fatalf("expected 1 static PSV param")
				}
				if len(cfg.PSVParameters) != 1 || cfg.PSVParameters[0].GetName() != "app_user_id" {
					t.Fatalf("expected 1 dynamic psvParameter")
				}
				tool, err := cfg.Initialize(context.Background())
				if err != nil {
					t.Fatalf("Initialize failed: %v", err)
				}
				if tool.HasSecureParams() {
					t.Fatalf("expected tool.HasSecureParams() == false for authServices-only PSV")
				}
				m, err := tool.Manifest(&fakeSource{})
				if err != nil {
					t.Fatalf("Manifest failed: %v", err)
				}
				sm := tool.StaticManifest()
				if len(m.Parameters) != 2 || len(sm.Parameters) != 2 {
					t.Fatalf("expected 2 manifest parameters (query + app_user_id), got manifest=%d static=%d", len(m.Parameters), len(sm.Parameters))
				}
				if m.Parameters[0].Name != "query" || m.Parameters[1].Name != "app_user_id" || len(m.Parameters[1].AuthServices) != 1 {
					t.Fatalf("unexpected manifest parameters: %+v", m.Parameters)
				}
			},
		},
		{
			desc: "cloud sql postgresql with secure true psvParameter",
			yamlIn: `
			kind: tool
			name: query_csql_pg
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Cloud SQL PG
			context:
				datasourceReferences:
					cloudSqlReference:
						databaseReference:
							projectId: my-proj
							region: us-central1
							instanceId: pg-inst
							databaseId: sales
							engine: POSTGRESQL
			psvParameters:
				- name: app_tenant_id
				  type: integer
				  description: Secure tenant ID
				  secure: true
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				ref := cfg.Context.GetDatasourceReferences().GetCloudSqlReference().GetDatabaseReference()
				if ref.GetEngine() != geminidataanalyticspb.CloudSqlDatabaseReference_POSTGRESQL {
					t.Fatalf("unexpected engine: %v", ref.GetEngine())
				}
				tool, err := cfg.Initialize(context.Background())
				if err != nil {
					t.Fatalf("Initialize failed: %v", err)
				}
				if !tool.HasSecureParams() {
					t.Fatalf("expected tool.HasSecureParams() == true")
				}
			},
		},
		{
			desc: "cloud sql mysql",
			yamlIn: `
			kind: tool
			name: query_csql_mysql
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Cloud SQL MySQL
			context:
				datasourceReferences:
					cloudSqlReference:
						databaseReference:
							projectId: my-proj
							region: us-central1
							instanceId: mysql-inst
							databaseId: shop
							engine: MYSQL
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				ref := cfg.Context.GetDatasourceReferences().GetCloudSqlReference().GetDatabaseReference()
				if ref.GetEngine() != geminidataanalyticspb.CloudSqlDatabaseReference_MYSQL {
					t.Fatalf("unexpected engine: %v", ref.GetEngine())
				}
			},
		},
		{
			desc: "spanner postgresql with graphIds",
			yamlIn: `
			kind: tool
			name: query_spanner_graph
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Spanner Graph
			context:
				datasourceReferences:
					spannerReference:
						databaseReference:
							projectId: my-proj
							instanceId: sp-inst
							databaseId: fin_graph
							engine: POSTGRESQL
							graphIds:
								- FinGraph
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				ref := cfg.Context.GetDatasourceReferences().GetSpannerReference().GetDatabaseReference()
				if len(ref.GetGraphIds()) != 1 || ref.GetGraphIds()[0] != "FinGraph" {
					t.Fatalf("graphIds not parsed: %v", ref.GetGraphIds())
				}
			},
		},
		{
			desc: "bigtable reference",
			yamlIn: `
			kind: tool
			name: query_bigtable
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Bigtable
			context:
				datasourceReferences:
					bigtableReference:
						databaseReference:
							projectId: my-proj
							instanceId: bt-inst
							tableIds:
								- metrics
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				ref := cfg.Context.GetDatasourceReferences().GetBigtableReference().GetDatabaseReference()
				if ref.GetInstanceId() != "bt-inst" {
					t.Fatalf("bigtable instanceId not parsed")
				}
			},
		},
		{
			desc: "firestore reference with collectionIds",
			yamlIn: `
			kind: tool
			name: query_firestore
			type: cloud-gemini-data-analytics-query
			source: my-gda
			location: us-central1
			description: Query Firestore
			context:
				datasourceReferences:
					firestoreReference:
						databaseReference:
							projectId: my-proj
							databaseId: "(default)"
							collectionIds:
								- orders
			`,
			checkParsed: func(t *testing.T, cfg cloudgdatool.Config) {
				ref := cfg.Context.GetDatasourceReferences().GetFirestoreReference().GetDatabaseReference()
				if len(ref.GetCollectionIds()) != 1 || ref.GetCollectionIds()[0] != "orders" {
					t.Fatalf("firestore collectionIds not parsed: %v", ref.GetCollectionIds())
				}
			},
		},
	}

	for _, tc := range validCases {
		tc := tc
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.yamlIn))
			if err != nil {
				t.Fatalf("unable to unmarshal: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("expected 1 parsed tool config, got %d", len(got))
			}
			for _, toolCfg := range got {
				cfg, ok := toolCfg.(cloudgdatool.Config)
				if !ok {
					t.Fatalf("unexpected type %T", toolCfg)
				}
				if _, err := cfg.Initialize(context.Background()); err != nil {
					t.Fatalf("Initialize failed: %v", err)
				}
				tc.checkParsed(t, cfg)
			}
		})
	}

	t.Run("broken map PSV syntax returns clear parse error", func(t *testing.T) {
		t.Parallel()
		brokenYAML := `
		kind: tool
		name: broken_psv
		type: cloud-gemini-data-analytics-query
		source: my-gda
		location: us-central1
		description: Broken PSV
		context:
			datasourceReferences:
				alloydb:
					databaseReference:
						projectId: my-proj
						region: us-central1
						clusterId: c
						instanceId: i
						databaseId: d
			parameterizedSecureViewParameters:
				parameters:
					app_end_userid: "303"
		`
		_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(brokenYAML))
		if err == nil {
			t.Fatal("expected parse error for map-shaped parameterizedSecureViewParameters.parameters, got nil")
		}
	})
}

func TestPSVStartupSecurityValidation(t *testing.T) {
	t.Parallel()
	reqFalse := false
	reqTrue := true
	authSvc := []parameters.ParamAuthService{{Name: "oidc", Field: "sub"}}

	baseCfg := func() cloudgdatool.Config {
		return cloudgdatool.Config{
			ConfigBase: tools.ConfigBase{
				Name:        "secure_tool",
				Description: "Query user invoices",
			},
			Type:     "cloud-gemini-data-analytics-query",
			Source:   "gda",
			Location: "us-central1",
			Context: &cloudgdatool.QueryDataContext{
				QueryDataContext: &geminidataanalyticspb.QueryDataContext{
					ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
						Parameters: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
							{Key: "static_env", Value: "prod"},
						},
					},
				},
			},
		}
	}

	tcs := []struct {
		name        string
		mutate      func(c *cloudgdatool.Config)
		wantErrPart string
	}{
		{
			name: "reject secure true combined with authServices via ProcessParameters",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					&parameters.StringParameter{
						CommonParameter: parameters.CommonParameter{
							Name:         "app_user_id",
							Type:         parameters.TypeString,
							Desc:         "mutually exclusive",
							Required:     &reqTrue,
							Secure:       true,
							AuthServices: authSvc,
						},
					},
				}
			},
			wantErrPart: "cannot have both 'secure' set to true and 'authServices' specified",
		},
		{
			name: "reject embeddedBy on psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					&parameters.StringParameter{
						CommonParameter: parameters.CommonParameter{
							Name:         "app_user_id",
							Type:         parameters.TypeString,
							Desc:         "embedded secret",
							Required:     &reqTrue,
							AuthServices: authSvc,
							EmbeddedBy:   "gemini-embed",
						},
					},
				}
			},
			wantErrPart: "cannot use embeddedBy",
		},
		{
			name: "reject plain LLM psvParameter without authServices or secure",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "user id"),
				}
			},
			wantErrPart: "LLM-supplied PSV parameters are prohibited",
		},
		{
			name: "reject psvParameter with default value",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc), parameters.WithStringDefault("1")),
				}
			},
			wantErrPart: "must be required with no default value",
		},
		{
			name: "reject psvParameter with required false",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc), parameters.WithStringRequired(reqFalse)),
				}
			},
			wantErrPart: "must be required with no default value",
		},
		{
			name: "reject reserved name query",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("query", "bad name", parameters.WithStringAuth(authSvc)),
				}
			},
			wantErrPart: "is reserved",
		},
		{
			name: "reject empty name",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("", "empty name", parameters.WithStringAuth(authSvc)),
				}
			},
			wantErrPart: "name must not be empty",
		},
		{
			name: "reject whitespace-only name",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("   ", "whitespace name", parameters.WithStringAuth(authSvc)),
				}
			},
			wantErrPart: "name must not be empty",
		},
		{
			name: "reject empty static PSV key",
			mutate: func(c *cloudgdatool.Config) {
				c.Context.ParameterizedSecureViewParameters.Parameters = append(
					c.Context.ParameterizedSecureViewParameters.Parameters,
					&geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{Key: "   ", Value: "v"},
				)
			},
			wantErrPart: "static parameterizedSecureViewParameters key must not be empty",
		},
		{
			name: "reject empty static PSV value",
			mutate: func(c *cloudgdatool.Config) {
				c.Context.ParameterizedSecureViewParameters.Parameters = append(
					c.Context.ParameterizedSecureViewParameters.Parameters,
					&geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{Key: "region", Value: "   "},
				)
			},
			wantErrPart: "static parameterizedSecureViewParameters value for key \"region\" must not be empty",
		},
		{
			name: "reject authServices entry with empty name",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "bad auth", parameters.WithStringAuth([]parameters.ParamAuthService{{Name: "  ", Field: "sub"}})),
				}
			},
			wantErrPart: "authServices entry with empty name or field",
		},
		{
			name: "reject authServices entry with empty field",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "bad auth", parameters.WithStringAuth([]parameters.ParamAuthService{{Name: "oidc", Field: ""}})),
				}
			},
			wantErrPart: "authServices entry with empty name or field",
		},
		{
			name: "reject malformed array parameter with nil items without panicking",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					&parameters.ArrayParameter{
						CommonParameter: parameters.CommonParameter{
							Name:         "app_roles",
							Type:         parameters.TypeArray,
							Desc:         "malformed array",
							Required:     &reqTrue,
							AuthServices: authSvc,
						},
						Items: nil,
					},
				}
			},
			wantErrPart: "only scalar types",
		},
		{
			name: "reject malformed map parameter with bad valueType without panicking",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					&parameters.MapParameter{
						CommonParameter: parameters.CommonParameter{
							Name:         "app_meta",
							Type:         parameters.TypeMap,
							Desc:         "malformed map",
							Required:     &reqTrue,
							AuthServices: authSvc,
						},
						ValueType: "bad",
					},
				}
			},
			wantErrPart: "only scalar types",
		},
		{
			name: "reject nil psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{nil}
			},
			wantErrPart: "nil parameter",
		},
		{
			name: "reject duplicate dynamic psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("app_user_id", "first", parameters.WithStringAuth(authSvc)),
					parameters.NewStringParameter("app_user_id", "second", parameters.WithStringAuth(authSvc)),
				}
			},
			wantErrPart: "parameter name must be unique",
		},
		{
			name: "reject collision with static PSV key",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewStringParameter("static_env", "collides", parameters.WithStringAuth(authSvc)),
				}
			},
			wantErrPart: "collides with static parameterizedSecureViewParameters",
		},
		{
			name: "reject duplicate static PSV keys",
			mutate: func(c *cloudgdatool.Config) {
				c.Context.ParameterizedSecureViewParameters.Parameters = append(
					c.Context.ParameterizedSecureViewParameters.Parameters,
					&geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{Key: "static_env", Value: "staging"},
				)
			},
			wantErrPart: "duplicate static parameterizedSecureViewParameters key",
		},
		{
			name: "reject array type psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewArrayParameter("app_roles", "roles", parameters.NewStringParameter("item", "role"), parameters.WithArrayAuth(authSvc)),
				}
			},
			wantErrPart: "only scalar types",
		},
		{
			name: "reject map type psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					parameters.NewMapParameter("app_meta", "meta", "string", parameters.WithMapAuth(authSvc)),
				}
			},
			wantErrPart: "only scalar types",
		},
		{
			name: "reject valueFromParam on psvParameter",
			mutate: func(c *cloudgdatool.Config) {
				c.PSVParameters = parameters.Parameters{
					&parameters.StringParameter{
						CommonParameter: parameters.CommonParameter{
							Name:           "app_user_id",
							Type:           parameters.TypeString,
							Desc:           "indirected",
							Required:       &reqTrue,
							Secure:         true,
							ValueFromParam: "query",
						},
					},
				}
			},
			wantErrPart: "cannot use valueFromParam",
		},
	}

	for _, tc := range tcs {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := baseCfg()
			tc.mutate(&cfg)
			_, err := cfg.Initialize(context.Background())
			if err == nil {
				t.Fatalf("expected Initialize error containing %q, got nil", tc.wantErrPart)
			}
			if !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrPart)
			}
		})
	}
}

func TestPSVRuntimeInjectionFailClosedAndRaceIsolation(t *testing.T) {
	t.Parallel()
	authSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "sub"}}
	intAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "org_id"}}
	floatAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "rate"}}
	boolAuthSvc := []parameters.ParamAuthService{{Name: "test_oidc_auth", Field: "is_admin"}}

	cfg := cloudgdatool.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "query_user_invoices",
			Description: "Query user invoices",
		},
		Type:     "cloud-gemini-data-analytics-query",
		Source:   "gda",
		Location: "us-central1",
		Context: &cloudgdatool.QueryDataContext{
			QueryDataContext: &geminidataanalyticspb.QueryDataContext{
				DatasourceReferences: &geminidataanalyticspb.DatasourceReferences{
					References: &geminidataanalyticspb.DatasourceReferences_Alloydb{
						Alloydb: &geminidataanalyticspb.AlloyDbReference{
							DatabaseReference: &geminidataanalyticspb.AlloyDbDatabaseReference{
								ProjectId:  "p",
								Region:     "us-central1",
								ClusterId:  "c",
								InstanceId: "i",
								DatabaseId: "d",
							},
						},
					},
				},
				ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
					Parameters: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
						{Key: "app_env", Value: "prod"},
					},
				},
			},
		},
		PSVParameters: parameters.Parameters{
			parameters.NewStringParameter("app_user_id", "user id", parameters.WithStringAuth(authSvc)),
			parameters.NewIntParameter("app_org_id", "org id", parameters.WithIntAuth(intAuthSvc)),
			parameters.NewFloatParameter("app_rate", "rate", parameters.WithFloatAuth(floatAuthSvc)),
			parameters.NewBooleanParameter("app_admin", "is admin", parameters.WithBooleanAuth(boolAuthSvc)),
		},
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	t.Run("static plus dynamic merge, ignores LLM spoof via ParseParams", func(t *testing.T) {
		var gotReq *geminidataanalyticspb.QueryDataRequest
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				gotReq = req
				return &geminidataanalyticspb.QueryDataResponse{GeneratedQuery: "SELECT 1"}, nil
			},
		}

		toolParams, err := tool.GetParameters(src)
		if err != nil {
			t.Fatalf("GetParameters: %v", err)
		}
		parsed, err := parameters.ParseParams(
			toolParams,
			map[string]any{"query": "my invoices", "app_user_id": "3", "app_org_id": 999, "app_rate": 0.99, "app_admin": true},
			map[string]map[string]any{"test_oidc_auth": {"sub": "1", "org_id": 42, "rate": 1.25, "is_admin": false}},
		)
		if err != nil {
			t.Fatalf("ParseParams failed: %v", err)
		}

		if _, invokeErr := tool.Invoke(context.Background(), src, parsed, ""); invokeErr != nil {
			t.Fatalf("Invoke failed: %v", invokeErr)
		}
		if gotReq == nil {
			t.Fatal("RunQuery was not called")
		}
		psvs := gotReq.GetContext().GetParameterizedSecureViewParameters().GetParameters()
		want := map[string]string{
			"app_env":     "prod",
			"app_user_id": "1",
			"app_org_id":  "42",
			"app_rate":    "1.25",
			"app_admin":   "false",
		}
		if len(psvs) != len(want) {
			t.Fatalf("got %d PSV params (%v), want %d", len(psvs), psvs, len(want))
		}
		for _, kv := range psvs {
			if want[kv.GetKey()] != kv.GetValue() {
				t.Fatalf("PSV %q = %q, want %q", kv.GetKey(), kv.GetValue(), want[kv.GetKey()])
			}
		}
		if len(cfg.Context.GetParameterizedSecureViewParameters().GetParameters()) != 1 {
			t.Fatalf("shared Config.Context PSV slice was mutated")
		}
	})

	t.Run("missing, empty, or non-finite PSV value fails closed with 400 and never calls RunQuery", func(t *testing.T) {
		var called atomic.Int32
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, _ *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				called.Add(1)
				return &geminidataanalyticspb.QueryDataResponse{}, nil
			},
		}

		badInputs := []parameters.ParamValues{
			{{Name: "query", Value: "hi"}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: nil}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: 1.0}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: ""}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: 1.0}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: "   "}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: 1.0}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: "u1"}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: math.NaN()}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: "u1"}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: math.Inf(1)}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: "u1"}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: math.Inf(-1)}, {Name: "app_admin", Value: false}},
			{{Name: "query", Value: "hi"}, {Name: "app_user_id", Value: []string{"bad"}}, {Name: "app_org_id", Value: 7}, {Name: "app_rate", Value: 1.0}, {Name: "app_admin", Value: false}},
		}
		for i, pv := range badInputs {
			_, invokeErr := tool.Invoke(context.Background(), src, pv, "")
			if invokeErr == nil {
				t.Fatalf("case %d: expected fail-closed error, got nil", i)
			}
			var csErr *util.ClientServerError
			if !errors.As(invokeErr, &csErr) || csErr.Code != http.StatusBadRequest {
				t.Fatalf("case %d: expected ClientServerError(400), got %T (%v)", i, invokeErr, invokeErr)
			}
		}
		if called.Load() != 0 {
			t.Fatalf("RunQuery was called %d times on fail-closed inputs, want 0", called.Load())
		}
	})

	t.Run("dynamic PSV with nil Context and secure true Invoke", func(t *testing.T) {
		reqTrue := true
		secureCfg := cloudgdatool.Config{
			ConfigBase: tools.ConfigBase{
				Name:        "secure_psv_only",
				Description: "Dynamic-only secure PSV tool",
			},
			Type:     "cloud-gemini-data-analytics-query",
			Source:   "gda",
			Location: "us-central1",
			Context:  nil,
			PSVParameters: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:     "app_tenant_id",
						Type:     parameters.TypeString,
						Desc:     "Tenant ID",
						Required: &reqTrue,
						Secure:   true,
					},
				},
			},
		}
		secureTool, err := secureCfg.Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize failed: %v", err)
		}
		if !secureTool.HasSecureParams() {
			t.Fatalf("expected HasSecureParams() == true")
		}
		var gotReq *geminidataanalyticspb.QueryDataRequest
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				gotReq = req
				return &geminidataanalyticspb.QueryDataResponse{GeneratedQuery: "SELECT 1"}, nil
			},
		}
		pv := parameters.ParamValues{
			{Name: "query", Value: "count rows"},
			{Name: "app_tenant_id", Value: "tenant-99"},
		}
		if _, invokeErr := secureTool.Invoke(context.Background(), src, pv, ""); invokeErr != nil {
			t.Fatalf("Invoke failed: %v", invokeErr)
		}
		psvs := gotReq.GetContext().GetParameterizedSecureViewParameters().GetParameters()
		if len(psvs) != 1 || psvs[0].GetKey() != "app_tenant_id" || psvs[0].GetValue() != "tenant-99" {
			t.Fatalf("unexpected PSV params: %v", psvs)
		}
	})

	t.Run("unconditional context cloning when no PSVParameters configured", func(t *testing.T) {
		noPSVCfg := cloudgdatool.Config{
			ConfigBase: tools.ConfigBase{Name: "no_psv", Description: "No PSV"},
			Type:       "cloud-gemini-data-analytics-query",
			Source:     "gda",
			Location:   "us-central1",
			Context: &cloudgdatool.QueryDataContext{
				QueryDataContext: &geminidataanalyticspb.QueryDataContext{
					ParameterizedSecureViewParameters: &geminidataanalyticspb.ParameterizedSecureViewParameters{
						Parameters: []*geminidataanalyticspb.ParameterizedSecureViewParameters_Parameter{
							{Key: "env", Value: "prod"},
						},
					},
				},
			},
		}
		noPSVTool, err := noPSVCfg.Initialize(context.Background())
		if err != nil {
			t.Fatalf("Initialize failed: %v", err)
		}
		calls := 0
		src := &capturingSource{
			projectID: "p",
			runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
				calls++
				if calls == 1 {
					req.Context.ParameterizedSecureViewParameters.Parameters[0].Value = "mutated"
				} else if got := req.Context.ParameterizedSecureViewParameters.Parameters[0].GetValue(); got != "prod" {
					return nil, fmt.Errorf("preparedContext was mutated across calls: got %q, want %q", got, "prod")
				}
				return &geminidataanalyticspb.QueryDataResponse{}, nil
			},
		}
		for i := 0; i < 2; i++ {
			if _, invokeErr := noPSVTool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "query", Value: "hi"}}, ""); invokeErr != nil {
				t.Fatalf("call %d failed: %v", i+1, invokeErr)
			}
		}
	})

	t.Run("50 concurrent goroutines have zero race or cross-tenant bleed", func(t *testing.T) {
		const workers = 50
		var wg sync.WaitGroup
		errCh := make(chan error, workers)

		for i := 0; i < workers; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				wantUser := fmt.Sprintf("user-%d", i)
				wantOrg := fmt.Sprintf("%d", 1000+i)
				src := &capturingSource{
					projectID: "p",
					runQueryFn: func(_ context.Context, _ string, req *geminidataanalyticspb.QueryDataRequest) (*geminidataanalyticspb.QueryDataResponse, error) {
						psvMap := make(map[string]string)
						for _, kv := range req.GetContext().GetParameterizedSecureViewParameters().GetParameters() {
							psvMap[kv.GetKey()] = kv.GetValue()
						}
						if psvMap["app_env"] != "prod" || psvMap["app_user_id"] != wantUser || psvMap["app_org_id"] != wantOrg || len(psvMap) != 5 {
							return nil, fmt.Errorf("tenant bleed: got %v, want user=%s org=%s", psvMap, wantUser, wantOrg)
						}
						return &geminidataanalyticspb.QueryDataResponse{GeneratedQuery: "SELECT 1"}, nil
					},
				}
				pv := parameters.ParamValues{
					{Name: "query", Value: fmt.Sprintf("invoices for %s", wantUser)},
					{Name: "app_user_id", Value: wantUser},
					{Name: "app_org_id", Value: 1000 + i},
					{Name: "app_rate", Value: 1.5},
					{Name: "app_admin", Value: false},
				}
				if _, invokeErr := tool.Invoke(context.Background(), src, pv, ""); invokeErr != nil {
					errCh <- invokeErr
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent invocation error: %v", err)
		}
		if got := len(cfg.Context.GetParameterizedSecureViewParameters().GetParameters()); got != 1 {
			t.Fatalf("shared Config.Context mutated after concurrency test: len=%d, want 1", got)
		}
	})
}
