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

package lookergetlook_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/looker"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	lkr "github.com/googleapis/mcp-toolbox/internal/tools/looker/lookergetlook"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
	v4 "github.com/looker-open-source/sdk-codegen/go/sdk/v4"
)

type incompatibleSource struct{}

func (incompatibleSource) SourceType() string             { return "incompatible" }
func (incompatibleSource) ToConfig() sources.SourceConfig { return nil }
func (incompatibleSource) IsReadOnly() bool               { return false }

func TestParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
            kind: tool
            name: test_tool
            type: looker-get-look
            source: my-instance
            description: some description
                                `,
			want: server.ToolConfigs{
				"test_tool": lkr.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "test_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "looker-get-look",
					Source: "my-instance",
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

func TestFailParseFromYaml(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "Invalid method",
			in: `
            kind: tool
            name: test_tool
            type: looker-get-look
            source: my-instance
            method: GOT
            description: some description
                        `,
			err: "unknown field \"method\"",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if !strings.Contains(errStr, tc.err) {
				t.Fatalf("unexpected error string: got %q, want substring %q", errStr, tc.err)
			}
		})
	}
}

func TestInitializeMissingDescription(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name: "test_tool",
		},
		Type:   "looker-get-look",
		Source: "my-instance",
	}

	_, err := cfg.Initialize(context.Background())
	if err == nil {
		t.Fatal("expected error when description is empty, got nil")
	}
	if !strings.Contains(err.Error(), "description is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestManifest(t *testing.T) {
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
		},
		Type:   "looker-get-look",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	manifest, err := tool.Manifest(nil)
	if err != nil {
		t.Fatalf("Manifest() returned unexpected error: %v", err)
	}
	if manifest.Description != cfg.Description {
		t.Errorf("manifest description mismatch: got %q, want %q", manifest.Description, cfg.Description)
	}

	if len(manifest.Parameters) != 1 {
		t.Fatalf("expected 1 parameter in manifest, got %d", len(manifest.Parameters))
	}
	p := manifest.Parameters[0]
	if p.Name != "look_id" || p.Type != "string" || !p.Required {
		t.Errorf("unexpected parameter manifest: %+v", p)
	}
}

func TestAnnotations(t *testing.T) {
	readOnlyTrue := true
	cfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "test_tool",
			Description: "test description",
			Annotations: &tools.ToolAnnotations{
				ReadOnlyHint: &readOnlyTrue,
			},
		},
		Type:   "looker-get-look",
		Source: "my-instance",
	}

	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	annotations := tool.GetAnnotations(nil)
	if annotations == nil {
		t.Fatal("mcp manifest annotations is nil")
	}
	if annotations.ReadOnlyHint == nil || !*annotations.ReadOnlyHint {
		t.Errorf("ReadOnlyHint should be true, got %v", annotations.ReadOnlyHint)
	}
	if annotations.DestructiveHint == nil || *annotations.DestructiveHint {
		t.Errorf("DestructiveHint should be false, got %v", annotations.DestructiveHint)
	}
	if annotations.OpenWorldHint == nil || *annotations.OpenWorldHint {
		t.Errorf("OpenWorldHint should be false, got %v", annotations.OpenWorldHint)
	}
}

func TestSourceValidationAndAuth(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	srcCfg := looker.Config{
		Name:            "test-looker",
		Type:            "looker",
		BaseURL:         "https://example.looker.com",
		UseClientOAuth:  "true",
		Timeout:         "5s",
		SslVerification: false,
	}
	src, err := srcCfg.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}

	toolCfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_look",
			Description: "test description",
		},
		Type:   "looker-get-look",
		Source: "test-looker",
	}
	tool, err := toolCfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	if diff := cmp.Diff(toolCfg, tool.ToConfig()); diff != "" {
		t.Errorf("ToConfig mismatch: %s", diff)
	}
	if err := tool.ValidateSource(src); err != nil {
		t.Errorf("ValidateSource failed for compatible source: %v", err)
	}
	if err := tool.ValidateSource(incompatibleSource{}); err == nil {
		t.Error("expected ValidateSource to fail for incompatible source")
	}

	reqAuth, err := tool.RequiresClientAuthorization(src)
	if err != nil || !reqAuth {
		t.Errorf("expected RequiresClientAuthorization=true, got %v (err=%v)", reqAuth, err)
	}
	if _, err := tool.RequiresClientAuthorization(incompatibleSource{}); err == nil {
		t.Error("expected RequiresClientAuthorization to fail for incompatible source")
	}

	headerName, err := tool.GetAuthTokenHeaderName(src)
	if err != nil || headerName == "" {
		t.Errorf("expected non-empty auth token header name, got %q (err=%v)", headerName, err)
	}
	if _, err := tool.GetAuthTokenHeaderName(incompatibleSource{}); err == nil {
		t.Error("expected GetAuthTokenHeaderName to fail for incompatible source")
	}
}

func TestInvokeLookerGetLook(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	var requestedMethod string
	var requestedFields string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/4.0/looks/123") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		requestedMethod = r.Method
		requestedFields = r.URL.Query().Get("fields")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"id": "123",
			"title": "Monthly Revenue Look",
			"description": "Certified revenue breakdown",
			"folder": {
				"id": "42",
				"name": "Finance"
			},
			"model": {
				"id": "ecommerce",
				"label": "E-Commerce"
			},
			"query_id": "9876",
			"view_count": 58,
			"created_at": "2026-01-10T08:00:00Z",
			"updated_at": "2026-09-15T10:00:00Z",
			"certification_metadata": {
				"certification_status": "certified",
				"user_name": "Data Steward",
				"notes": "Certified for executive reporting",
				"updated_at": "2026-09-15T10:00:00Z"
			},
			"query": {
				"id": "9876",
				"slug": "abc123xyz",
				"model": "ecommerce",
				"view": "order_items",
				"fields": ["orders.created_month", "order_items.total_sale_price", "custom_margin"],
				"pivots": ["products.category"],
				"fill_fields": ["orders.created_month"],
				"filters": {
					"orders.created_date": "90 days"
				},
				"filter_expression": "${orders.status} = \"complete\" OR ${orders.status} = \"shipped\"",
				"sorts": ["orders.created_month desc"],
				"limit": "500",
				"column_limit": "50",
				"total": true,
				"row_total": "right",
				"subtotals": ["products.category"],
				"vis_config": {
					"type": "looker_column"
				},
				"dynamic_fields": "[{\"measure\":\"custom_margin\",\"based_on\":\"order_items.sale_price\",\"type\":\"sum\"}]",
				"query_timezone": "America/Los_Angeles"
			}
		}`))
	}))
	defer ts.Close()

	srcCfg := looker.Config{
		Name:            "test-looker",
		Type:            "looker",
		BaseURL:         ts.URL,
		UseClientOAuth:  "true",
		Timeout:         "5s",
		SslVerification: false,
	}
	src, err := srcCfg.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}

	toolCfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_look",
			Description: "test description",
		},
		Type:   "looker-get-look",
		Source: "test-looker",
	}
	tool, err := toolCfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	params := parameters.ParamValues{
		{Name: "look_id", Value: "123"},
	}

	got, toolboxErr := tool.Invoke(ctx, src, params, "mock-token")
	if toolboxErr != nil {
		t.Fatalf("unexpected invoke error: %v", toolboxErr)
	}

	if requestedMethod != http.MethodGet {
		t.Errorf("expected GET request, got %s", requestedMethod)
	}

	for _, expectedField := range []string{
		"id",
		"title",
		"description",
		"folder(id,name)",
		"model",
		"query_id",
		"certification_metadata",
		"view_count",
		"created_at",
		"updated_at",
		"query(id,slug,model,view,fields,pivots,fill_fields,filters,filter_expression,sorts,limit,column_limit,total,row_total,subtotals,vis_config,dynamic_fields,query_timezone)",
	} {
		if !strings.Contains(requestedFields, expectedField) {
			t.Errorf("expected requested fields to include %q, got %q", expectedField, requestedFields)
		}
	}

	look, ok := got.(v4.LookWithQuery)
	if !ok {
		t.Fatalf("expected v4.LookWithQuery, got %T", got)
	}
	if look.Id == nil || *look.Id != "123" {
		t.Errorf("expected id '123', got %v", look.Id)
	}
	if look.Title == nil || *look.Title != "Monthly Revenue Look" {
		t.Errorf("expected title 'Monthly Revenue Look', got %v", look.Title)
	}
	if look.Description == nil || *look.Description != "Certified revenue breakdown" {
		t.Errorf("expected description 'Certified revenue breakdown', got %v", look.Description)
	}
	if look.Folder == nil || look.Folder.Id == nil || *look.Folder.Id != "42" || look.Folder.Name != "Finance" {
		t.Errorf("unexpected folder: %+v", look.Folder)
	}
	if look.Model == nil || look.Model.Id == nil || *look.Model.Id != "ecommerce" {
		t.Errorf("unexpected model: %+v", look.Model)
	}
	if look.QueryId == nil || *look.QueryId != "9876" {
		t.Errorf("expected query_id '9876', got %v", look.QueryId)
	}
	if look.ViewCount == nil || *look.ViewCount != 58 {
		t.Errorf("expected view_count 58, got %v", look.ViewCount)
	}
	if look.CertificationMetadata == nil {
		t.Fatalf("expected CertificationMetadata to be populated, got nil")
	}
	if look.CertificationMetadata.CertificationStatus == nil || *look.CertificationMetadata.CertificationStatus != v4.CertificationStatus_Certified {
		t.Errorf("expected certification_status 'certified', got %v", look.CertificationMetadata.CertificationStatus)
	}
	wantTime, _ := time.Parse(time.RFC3339, "2026-09-15T10:00:00Z")
	if look.UpdatedAt == nil || !look.UpdatedAt.Equal(wantTime) {
		t.Errorf("expected updated_at %v, got %v", wantTime, look.UpdatedAt)
	}

	if look.Query == nil {
		t.Fatalf("expected Query to be populated, got nil")
	}
	q := look.Query
	if q.Id == nil || *q.Id != "9876" {
		t.Errorf("expected query.id '9876', got %v", q.Id)
	}
	if q.Slug == nil || *q.Slug != "abc123xyz" {
		t.Errorf("expected query.slug 'abc123xyz', got %v", q.Slug)
	}
	if q.Model != "ecommerce" || q.View != "order_items" {
		t.Errorf("unexpected query model/view: %q / %q", q.Model, q.View)
	}
	if q.Fields == nil || len(*q.Fields) != 3 {
		t.Errorf("unexpected query fields: %v", q.Fields)
	}
	if q.Filters == nil || (*q.Filters)["orders.created_date"] != "90 days" {
		t.Errorf("unexpected query filters: %v", q.Filters)
	}
	if q.FilterExpression == nil || !strings.Contains(*q.FilterExpression, "${orders.status}") {
		t.Errorf("unexpected query filter_expression: %v", q.FilterExpression)
	}
	if q.DynamicFields == nil || !strings.Contains(*q.DynamicFields, "custom_margin") {
		t.Errorf("unexpected query dynamic_fields: %v", q.DynamicFields)
	}
	if q.VisConfig == nil || (*q.VisConfig)["type"] != "looker_column" {
		t.Errorf("unexpected query vis_config: %v", q.VisConfig)
	}
	if q.QueryTimezone == nil || *q.QueryTimezone != "America/Los_Angeles" {
		t.Errorf("unexpected query_timezone: %v", q.QueryTimezone)
	}
}

func TestInvokeLookerGetLookErrors(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	ctx = util.WithUserAgent(ctx, "test-agent")

	var apiCalled bool
	var statusCode int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalled = true
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(`{"message": "error from looker"}`))
	}))
	defer ts.Close()

	srcCfg := looker.Config{
		Name:            "test-looker",
		Type:            "looker",
		BaseURL:         ts.URL,
		UseClientOAuth:  "true",
		Timeout:         "5s",
		SslVerification: false,
	}
	src, err := srcCfg.Initialize(ctx, nil)
	if err != nil {
		t.Fatalf("failed to initialize source: %v", err)
	}

	toolCfg := lkr.Config{
		ConfigBase: tools.ConfigBase{
			Name:        "get_look",
			Description: "test description",
		},
		Type:   "looker-get-look",
		Source: "test-looker",
	}
	tool, err := toolCfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("failed to initialize tool: %v", err)
	}

	t.Run("incompatible source", func(t *testing.T) {
		_, toolboxErr := tool.Invoke(ctx, incompatibleSource{}, parameters.ParamValues{{Name: "look_id", Value: "123"}}, "mock-token")
		if toolboxErr == nil {
			t.Fatal("expected error for incompatible source")
		}
		var csErr *util.ClientServerError
		if !errors.As(toolboxErr, &csErr) || csErr.Code != http.StatusInternalServerError {
			t.Errorf("expected 500 ClientServerError, got %T (%v)", toolboxErr, toolboxErr)
		}
	})

	t.Run("missing look_id", func(t *testing.T) {
		apiCalled = false
		_, toolboxErr := tool.Invoke(ctx, src, parameters.ParamValues{}, "mock-token")
		if toolboxErr == nil {
			t.Fatal("expected error for missing look_id")
		}
		if toolboxErr.Category() != util.CategoryAgent {
			t.Errorf("expected AgentError, got %v", toolboxErr.Category())
		}
		if apiCalled {
			t.Error("expected API not to be called when look_id is missing")
		}
	})

	t.Run("blank look_id", func(t *testing.T) {
		apiCalled = false
		_, toolboxErr := tool.Invoke(ctx, src, parameters.ParamValues{{Name: "look_id", Value: "   "}}, "mock-token")
		if toolboxErr == nil {
			t.Fatal("expected error for blank look_id")
		}
		if toolboxErr.Category() != util.CategoryAgent {
			t.Errorf("expected AgentError, got %v", toolboxErr.Category())
		}
		if apiCalled {
			t.Error("expected API not to be called when look_id is blank")
		}
	})

	t.Run("unauthorized 401", func(t *testing.T) {
		apiCalled = false
		statusCode = http.StatusUnauthorized
		_, toolboxErr := tool.Invoke(ctx, src, parameters.ParamValues{{Name: "look_id", Value: "123"}}, "mock-token")
		if toolboxErr == nil {
			t.Fatal("expected error for 401 response")
		}
		var csErr *util.ClientServerError
		if !errors.As(toolboxErr, &csErr) || csErr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 ClientServerError, got %T (%v)", toolboxErr, toolboxErr)
		}
	})

	t.Run("not found 404", func(t *testing.T) {
		apiCalled = false
		statusCode = http.StatusNotFound
		_, toolboxErr := tool.Invoke(ctx, src, parameters.ParamValues{{Name: "look_id", Value: "999"}}, "mock-token")
		if toolboxErr == nil {
			t.Fatal("expected error for 404 response")
		}
		if !apiCalled {
			t.Error("expected API to be called for non-empty look_id")
		}
	})
}
