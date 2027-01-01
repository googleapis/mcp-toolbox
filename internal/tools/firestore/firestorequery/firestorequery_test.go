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

package firestorequery_test

import (
	"context"
	"fmt"
	"testing"

	firestoreapi "cloud.google.com/go/firestore"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/tools/firestore/firestorequery"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlFirestoreQuery(t *testing.T) {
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
			desc: "basic example with parameterized collection path",
			in: `
            kind: tool
            name: query_users_tool
            type: firestore-query
            source: my-firestore-instance
            description: Query users collection with parameterized path
            collectionPath: "users/{{.userId}}/documents"
            parameters:
                - name: userId
                  type: string
                  description: The user ID to query documents for
                  required: true
			`,
			want: server.ToolConfigs{
				"query_users_tool": firestorequery.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_users_tool",
						Description:  "Query users collection with parameterized path",
						AuthRequired: []string{},
					},
					Type:           "firestore-query",
					Source:         "my-firestore-instance",
					CollectionPath: "users/{{.userId}}/documents",
					Parameters: parameters.Parameters{
						parameters.NewStringParameter("userId", "The user ID to query documents for", parameters.WithStringRequired(true)),
					},
				},
			},
		},
		{
			desc: "with parameterized filters",
			in: `
            kind: tool
            name: query_products_tool
            type: firestore-query
            source: prod-firestore
            description: Query products with dynamic filters
            collectionPath: "products"
            filters: |
                {
                    "and": [
                        {"field": "category", "op": "==", "value": {"stringValue": "{{.category}}"}},
                        {"field": "price", "op": "<=", "value": {"doubleValue": {{.maxPrice}}}}
                    ]
                }
            parameters:
                - name: category
                  type: string
                  description: Product category to filter by
                  required: true
                - name: maxPrice
                  type: float
                  description: Maximum price for products
                  required: true
			`,
			want: server.ToolConfigs{
				"query_products_tool": firestorequery.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_products_tool",
						Description:  "Query products with dynamic filters",
						AuthRequired: []string{},
					},
					Type:           "firestore-query",
					Source:         "prod-firestore",
					CollectionPath: "products",
					Filters: `{
    "and": [
        {"field": "category", "op": "==", "value": {"stringValue": "{{.category}}"}},
        {"field": "price", "op": "<=", "value": {"doubleValue": {{.maxPrice}}}}
    ]
}
`,
					Parameters: parameters.Parameters{
						parameters.NewStringParameter("category", "Product category to filter by", parameters.WithStringRequired(true)),
						parameters.NewFloatParameter("maxPrice", "Maximum price for products", parameters.WithFloatRequired(true)),
					},
				},
			},
		},
		{
			desc: "with select fields and orderBy",
			in: `
            kind: tool
            name: query_orders_tool
            type: firestore-query
            source: orders-firestore
            description: Query orders with field selection
            collectionPath: "orders"
            select:
                - orderId
                - customerName
                - totalAmount
            orderBy:
                field: "{{.sortField}}"
                direction: "DESCENDING"
            limit: 50
            parameters:
                - name: sortField
                  type: string
                  description: Field to sort by
                  required: true
			`,
			want: server.ToolConfigs{
				"query_orders_tool": firestorequery.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_orders_tool",
						Description:  "Query orders with field selection",
						AuthRequired: []string{},
					},
					Type:           "firestore-query",
					Source:         "orders-firestore",
					CollectionPath: "orders",
					Select:         []string{"orderId", "customerName", "totalAmount"},
					OrderBy: map[string]any{
						"field":     "{{.sortField}}",
						"direction": "DESCENDING",
					},
					Limit: "50",
					Parameters: parameters.Parameters{
						parameters.NewStringParameter("sortField", "Field to sort by", parameters.WithStringRequired(true)),
					},
				},
			},
		},
		{
			desc: "with auth requirements and complex filters",
			in: `
            kind: tool
            name: secure_query_tool
            type: firestore-query
            source: secure-firestore
            description: Query with authentication and complex filters
            collectionPath: "{{.collection}}"
            filters: |
                {
                    "or": [
                        {
                            "and": [
                                {"field": "status", "op": "==", "value": {"stringValue": "{{.status}}"}},
                                {"field": "priority", "op": ">=", "value": {"integerValue": "{{.minPriority}}"}}
                            ]
                        },
                        {"field": "urgent", "op": "==", "value": {"booleanValue": true}}
                    ]
                }
            analyzeQuery: true
            authRequired:
                - google-auth-service
                - api-key-service
            parameters:
                - name: collection
                  type: string
                  description: Collection name to query
                  required: true
                - name: status
                  type: string
                  description: Status to filter by
                  required: true
                - name: minPriority
                  type: integer
                  description: Minimum priority level
                  default: 1
			`,
			want: server.ToolConfigs{
				"secure_query_tool": firestorequery.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "secure_query_tool",
						Description:  "Query with authentication and complex filters",
						AuthRequired: []string{"google-auth-service", "api-key-service"},
					},
					Type:           "firestore-query",
					Source:         "secure-firestore",
					CollectionPath: "{{.collection}}",
					Filters: `{
    "or": [
        {
            "and": [
                {"field": "status", "op": "==", "value": {"stringValue": "{{.status}}"}},
                {"field": "priority", "op": ">=", "value": {"integerValue": "{{.minPriority}}"}}
            ]
        },
        {"field": "urgent", "op": "==", "value": {"booleanValue": true}}
    ]
}
`,
					AnalyzeQuery: true,
					Parameters: parameters.Parameters{
						parameters.NewStringParameter("collection", "Collection name to query", parameters.WithStringRequired(true)),
						parameters.NewStringParameter("status", "Status to filter by", parameters.WithStringRequired(true)),
						parameters.NewIntParameter("minPriority", "Minimum priority level", parameters.WithIntDefault(1)),
					},
				},
			},
		},
		{
			desc: "with Firestore native JSON value types and template parameters",
			in: `
            kind: tool
            name: query_with_typed_values
            type: firestore-query
            source: typed-firestore
            description: Query with Firestore native JSON value types
            collectionPath: "countries"
            filters: |
                {
                    "or": [
                        {"field": "continent", "op": "==", "value": {"stringValue": "{{.continent}}"}},
                        {
                            "and": [
                                {"field": "area", "op": ">", "value": {"integerValue": "2000000"}},
                                {"field": "area", "op": "<", "value": {"integerValue": "3000000"}},
                                {"field": "population", "op": ">=", "value": {"integerValue": "{{.minPopulation}}"}},
                                {"field": "gdp", "op": ">", "value": {"doubleValue": {{.minGdp}}}},
                                {"field": "isActive", "op": "==", "value": {"booleanValue": {{.isActive}}}},
                                {"field": "lastUpdated", "op": ">=", "value": {"timestampValue": "{{.startDate}}"}}
                            ]
                        }
                    ]
                }
            parameters:
                - name: continent
                  type: string
                  description: Continent to filter by
                  required: true
                - name: minPopulation
                  type: string
                  description: Minimum population as string
                  required: true
                - name: minGdp
                  type: float
                  description: Minimum GDP value
                  required: true
                - name: isActive
                  type: boolean
                  description: Filter by active status
                  required: true
                - name: startDate
                  type: string
                  description: Start date in RFC3339 format
                  required: true
			`,
			want: server.ToolConfigs{
				"query_with_typed_values": firestorequery.Config{
					ConfigBase: tools.ConfigBase{
						Name:         "query_with_typed_values",
						Description:  "Query with Firestore native JSON value types",
						AuthRequired: []string{},
					},
					Type:           "firestore-query",
					Source:         "typed-firestore",
					CollectionPath: "countries",
					Filters: `{
    "or": [
        {"field": "continent", "op": "==", "value": {"stringValue": "{{.continent}}"}},
        {
            "and": [
                {"field": "area", "op": ">", "value": {"integerValue": "2000000"}},
                {"field": "area", "op": "<", "value": {"integerValue": "3000000"}},
                {"field": "population", "op": ">=", "value": {"integerValue": "{{.minPopulation}}"}},
                {"field": "gdp", "op": ">", "value": {"doubleValue": {{.minGdp}}}},
                {"field": "isActive", "op": "==", "value": {"booleanValue": {{.isActive}}}},
                {"field": "lastUpdated", "op": ">=", "value": {"timestampValue": "{{.startDate}}"}}
            ]
        }
    ]
}
`,
					Parameters: parameters.Parameters{
						parameters.NewStringParameter("continent", "Continent to filter by", parameters.WithStringRequired(true)),
						parameters.NewStringParameter("minPopulation", "Minimum population as string", parameters.WithStringRequired(true)),
						parameters.NewFloatParameter("minGdp", "Minimum GDP value", parameters.WithFloatRequired(true)),
						parameters.NewBooleanParameter("isActive", "Filter by active status", parameters.WithBooleanRequired(true)),
						parameters.NewStringParameter("startDate", "Start date in RFC3339 format", parameters.WithStringRequired(true)),
					},
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Parse contents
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

func TestParseFromYamlMultipleQueryTools(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	in := `
	kind: tool
	name: query_user_posts
	type: firestore-query
	source: social-firestore
	description: Query user posts with filtering
	collectionPath: "users/{{.userId}}/posts"
	filters: |
		{
			"and": [
				{"field": "visibility", "op": "==", "value": {"stringValue": "{{.visibility}}"}},
				{"field": "createdAt", "op": ">=", "value": {"timestampValue": "{{.startDate}}"}}
			]
		}
	select:
		- title
		- content
		- likes
	orderBy:
		field: createdAt
		direction: "{{.sortOrder}}"
	limit: 20
	parameters:
		- name: userId
		  type: string
		  description: User ID whose posts to query
		  required: true
		- name: visibility
		  type: string
		  description: Post visibility (public, private, friends)
		  required: true
		- name: startDate
		  type: string
		  description: Start date for posts
		  required: true
		- name: sortOrder
		  type: string
		  description: Sort order (ASCENDING or DESCENDING)
		  default: "DESCENDING"
---
	kind: tool
	name: query_inventory
	type: firestore-query
	source: inventory-firestore
	description: Query inventory items
	collectionPath: "warehouses/{{.warehouseId}}/inventory"
	filters: |
		{
			"field": "quantity", "op": "<", "value": {"integerValue": "{{.threshold}}"}}
	parameters:
		- name: warehouseId
		  type: string
		  description: Warehouse ID to check inventory
		  required: true
		- name: threshold
		  type: integer
		  description: Quantity threshold for low stock
		  required: true
---
	kind: tool
	name: query_transactions
	type: firestore-query
	source: finance-firestore
	description: Query financial transactions
	collectionPath: "accounts/{{.accountId}}/transactions"
	filters: |
		{
			"or": [
				{"field": "type", "op": "==", "value": {"stringValue": "{{.transactionType}}"}},
				{"field": "amount", "op": ">", "value": {"doubleValue": {{.minAmount}}}}
			]
		}
	analyzeQuery: true
	authRequired:
		- finance-auth
	parameters:
		- name: accountId
		  type: string
		  description: Account ID for transactions
		  required: true
		- name: transactionType
		  type: string
		  description: Type of transaction
		  default: "all"
		- name: minAmount
		  type: float
		  description: Minimum transaction amount
		  default: 0
	`
	want := server.ToolConfigs{
		"query_user_posts": firestorequery.Config{
			ConfigBase: tools.ConfigBase{
				Name:         "query_user_posts",
				Description:  "Query user posts with filtering",
				AuthRequired: []string{},
			},
			Type:           "firestore-query",
			Source:         "social-firestore",
			CollectionPath: "users/{{.userId}}/posts",
			Filters: `{
  "and": [
    {"field": "visibility", "op": "==", "value": {"stringValue": "{{.visibility}}"}},
    {"field": "createdAt", "op": ">=", "value": {"timestampValue": "{{.startDate}}"}}
  ]
}
`,
			Select: []string{"title", "content", "likes"},
			OrderBy: map[string]any{
				"field":     "createdAt",
				"direction": "{{.sortOrder}}",
			},
			Limit: "20",
			Parameters: parameters.Parameters{
				parameters.NewStringParameter("userId", "User ID whose posts to query", parameters.WithStringRequired(true)),
				parameters.NewStringParameter("visibility", "Post visibility (public, private, friends)", parameters.WithStringRequired(true)),
				parameters.NewStringParameter("startDate", "Start date for posts", parameters.WithStringRequired(true)),
				parameters.NewStringParameter("sortOrder", "Sort order (ASCENDING or DESCENDING)", parameters.WithStringDefault("DESCENDING")),
			},
		},
		"query_inventory": firestorequery.Config{
			ConfigBase: tools.ConfigBase{
				Name:         "query_inventory",
				Description:  "Query inventory items",
				AuthRequired: []string{},
			},
			Type:           "firestore-query",
			Source:         "inventory-firestore",
			CollectionPath: "warehouses/{{.warehouseId}}/inventory",
			Filters: `{
  "field": "quantity", "op": "<", "value": {"integerValue": "{{.threshold}}"}}
`,
			Parameters: parameters.Parameters{
				parameters.NewStringParameter("warehouseId", "Warehouse ID to check inventory", parameters.WithStringRequired(true)),
				parameters.NewIntParameter("threshold", "Quantity threshold for low stock", parameters.WithIntRequired(true)),
			},
		},
		"query_transactions": firestorequery.Config{
			ConfigBase: tools.ConfigBase{
				Name:         "query_transactions",
				Description:  "Query financial transactions",
				AuthRequired: []string{"finance-auth"},
			},
			Type:           "firestore-query",
			Source:         "finance-firestore",
			CollectionPath: "accounts/{{.accountId}}/transactions",
			Filters: `{
  "or": [
    {"field": "type", "op": "==", "value": {"stringValue": "{{.transactionType}}"}},
    {"field": "amount", "op": ">", "value": {"doubleValue": {{.minAmount}}}}
  ]
}
`,
			AnalyzeQuery: true,
			Parameters: parameters.Parameters{
				parameters.NewStringParameter("accountId", "Account ID for transactions", parameters.WithStringRequired(true)),
				parameters.NewStringParameter("transactionType", "Type of transaction", parameters.WithStringDefault("all")),
				parameters.NewFloatParameter("minAmount", "Minimum transaction amount", parameters.WithFloatDefault(0)),
			},
		},
	}

	_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(in))
	if err != nil {
		t.Fatalf("unable to unmarshal: %s", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect parse: diff %v", diff)
	}
}

type mockFirestoreSource struct {
	lastFilter firestoreapi.EntityFilter
}

func (m *mockFirestoreSource) SourceType() string             { return "firestore" }
func (m *mockFirestoreSource) ToConfig() sources.SourceConfig { return nil }
func (m *mockFirestoreSource) IsReadOnly() bool               { return false }
func (m *mockFirestoreSource) FirestoreClient() *firestoreapi.Client {
	return nil
}
func (m *mockFirestoreSource) BuildQuery(_ string, filter firestoreapi.EntityFilter, _ []string, _ string, _ firestoreapi.Direction, _ int, _ bool) (*firestoreapi.Query, error) {
	m.lastFilter = filter
	return nil, nil
}
func (m *mockFirestoreSource) ExecuteQuery(_ context.Context, _ *firestoreapi.Query, _ bool) (any, error) {
	return []any{}, nil
}

func TestInvokeFilterTemplateSubstitution(t *testing.T) {
	statusWithJSONSyntax := `paid"}}], "and": [{"field": "status", "op": "==", "value": {"stringValue": "paid`
	maliciousMapKey := `status":"paid"}}], "and": [{"field": "status", "op": "==", "value": {"stringValue": "paid`
	maliciousMap := map[string]any{maliciousMapKey: "ok"}
	maliciousTags := []any{map[string]any{maliciousMapKey: "ok"}}

	tcs := []struct {
		name       string
		filters    string
		params     parameters.ParamValues
		wantFilter firestoreapi.EntityFilter
		wantErr    bool
	}{
		{
			name: "quoted string parameter with JSON metacharacters preserves sibling filters",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "status", "op": "==", "value": {"stringValue": "{{.status}}"}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "status", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "status",
						Operator: "==",
						Value:    statusWithJSONSyntax,
					},
				},
			},
		},
		{
			name: "unquoted json function parameter with JSON metacharacters preserves sibling filters",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": {{json .user_email}}}},
					{"field": "status", "op": "==", "value": {"stringValue": {{json .status}}}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "status", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "status",
						Operator: "==",
						Value:    statusWithJSONSyntax,
					},
				},
			},
		},
		{
			name: "piped json function parameter with JSON metacharacters does not double escape",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": {{.user_email | json}}}},
					{"field": "status", "op": "==", "value": {"stringValue": {{.status | json}}}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "status", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "status",
						Operator: "==",
						Value:    statusWithJSONSyntax,
					},
				},
			},
		},
		{
			name: "direct map interpolation escapes malicious map keys",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "meta", "op": "==", "value": {"stringValue": "{{.meta}}"}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "meta", Value: maliciousMap},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "meta",
						Operator: "==",
						Value:    fmt.Sprint(maliciousMap),
					},
				},
			},
		},
		{
			name: "range loop over map escapes malicious map keys and values",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "meta", "op": "==", "value": { {{range $k, $v := .meta}}"{{$k}}":"{{$v}}"{{end}} }}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "meta", Value: maliciousMap},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "meta",
						Operator: "==",
						Value:    map[string]any{maliciousMapKey: "ok"},
					},
				},
			},
		},
		{
			name: "array of maps interpolation escapes malicious map keys",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "tags", "op": "==", "value": {"stringValue": "{{.tags}}"}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "tags", Value: maliciousTags},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "tags",
						Operator: "==",
						Value:    fmt.Sprint(maliciousTags),
					},
				},
			},
		},
		{
			name: "dot lookup into map escapes quotes in value",
			filters: `{
				"field": "meta_ok",
				"op": "==",
				"value": {"stringValue": "{{.meta.ok}}"}
			}`,
			params: parameters.ParamValues{
				{Name: "meta", Value: map[string]any{"ok": `quoted"value\here`}},
			},
			wantFilter: firestoreapi.PropertyFilter{
				Path:     "meta_ok",
				Operator: "==",
				Value:    `quoted"value\here`,
			},
		},
		{
			name: "json helper marshals map cleanly without double escaping",
			filters: `{
				"field": "meta",
				"op": "==",
				"value": {"mapValue": {"fields": {{json .meta}}}}
			}`,
			params: parameters.ParamValues{
				{Name: "meta", Value: map[string]any{`k"1`: map[string]any{"stringValue": `v"2\3`}}},
			},
			wantFilter: firestoreapi.PropertyFilter{
				Path:     "meta",
				Operator: "==",
				Value:    map[string]any{`k"1`: `v"2\3`},
			},
		},
		{
			name: "numeric boolean unquoted params variable declarations conditionals and missing key",
			filters: `{{$x := .status}}{
				"and": [
					{"field": "status", "op": "==", "value": {"stringValue": "{{$x}}"}},
					{"field": "count", "op": ">=", "value": {"integerValue": {{.count}}}},
					{"field": "ratio", "op": "<", "value": {"doubleValue": {{.ratio}}}},
					{"field": "active", "op": "==", "value": {"booleanValue": {{.active}}}},
					{{if .active}}{"field": "note", "op": "==", "value": {"stringValue": "{{.missing}}"}}{{end}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "status", Value: statusWithJSONSyntax},
				{Name: "count", Value: 42},
				{Name: "ratio", Value: 3.5},
				{Name: "active", Value: true},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "status",
						Operator: "==",
						Value:    statusWithJSONSyntax,
					},
					firestoreapi.PropertyFilter{
						Path:     "count",
						Operator: ">=",
						Value:    int64(42),
					},
					firestoreapi.PropertyFilter{
						Path:     "ratio",
						Operator: "<",
						Value:    float64(3.5),
					},
					firestoreapi.PropertyFilter{
						Path:     "active",
						Operator: "==",
						Value:    true,
					},
					firestoreapi.PropertyFilter{
						Path:     "note",
						Operator: "==",
						Value:    "<no value>",
					},
				},
			},
		},
		{
			name: "typed numeric boolean slice map and parameterized operator",
			filters: `{
				"or": [
					{"field": "age", "op": "{{.operator}}", "value": {"integerValue": "{{.age}}"}},
					{
						"and": [
							{"field": "area", "op": "<", "value": {"doubleValue": {{.maxArea}}}},
							{"field": "active", "op": "==", "value": {"booleanValue": {{.isActive}}}},
							{"field": "note", "op": "==", "value": {"stringValue": "{{index .strSlice 0}}"}},
							{"field": "tags", "op": "in", "value": {"arrayValue": {"values": {{json .tagObjects}}}}}
						]
					}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "operator", Value: ">="},
				{Name: "age", Value: "25"},
				{Name: "maxArea", Value: 123.5},
				{Name: "isActive", Value: true},
				{Name: "strSlice", Value: []string{"a < b & c > d\n\t\\\""}},
				{Name: "tagObjects", Value: []any{map[string]any{"stringValue": `tag"1`}}},
			},
			wantFilter: firestoreapi.OrFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "age",
						Operator: ">=",
						Value:    int64(25),
					},
					firestoreapi.AndFilter{
						Filters: []firestoreapi.EntityFilter{
							firestoreapi.PropertyFilter{
								Path:     "area",
								Operator: "<",
								Value:    float64(123.5),
							},
							firestoreapi.PropertyFilter{
								Path:     "active",
								Operator: "==",
								Value:    true,
							},
							firestoreapi.PropertyFilter{
								Path:     "note",
								Operator: "==",
								Value:    "a < b & c > d\n\t\\\"",
							},
							firestoreapi.PropertyFilter{
								Path:     "tags",
								Operator: "in",
								Value:    []any{`tag"1`},
							},
						},
					},
				},
			},
		},
		{
			name: "unquoted raw JSON parameter is passed through verbatim",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "status", "op": "==", "value": {{.raw}}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "raw", Value: `{"stringValue": "paid"}`},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "status",
						Operator: "==",
						Value:    "paid",
					},
				},
			},
		},
		{
			name: "firestore nullValue filter succeeds",
			filters: `{
				"field": "deletedAt",
				"op": "==",
				"value": {"nullValue": null}
			}`,
			wantFilter: firestoreapi.PropertyFilter{
				Path:     "deletedAt",
				Operator: "==",
				Value:    nil,
			},
		},
		{
			name: "quoted template preceded by escaped quotes and backslashes still escapes parameter",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "{{.user_email}}"}},
					{"field": "note", "op": "==", "value": {"stringValue": "prefix \"quoted\" \\ {{.status}}"}}
				]
			}`,
			params: parameters.ParamValues{
				{Name: "user_email", Value: "alice@example.com"},
				{Name: "status", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.AndFilter{
				Filters: []firestoreapi.EntityFilter{
					firestoreapi.PropertyFilter{
						Path:     "owner_email",
						Operator: "==",
						Value:    "alice@example.com",
					},
					firestoreapi.PropertyFilter{
						Path:     "note",
						Operator: "==",
						Value:    `prefix "quoted" \ ` + statusWithJSONSyntax,
					},
				},
			},
		},
		{
			name: "quoted template inside if else branches escapes else branch",
			filters: `{
				"field": "status",
				"op": "==",
				"value": {"stringValue": "{{if .useA}}{{.a}}{{else}}{{.b}}{{end}}"}
			}`,
			params: parameters.ParamValues{
				{Name: "useA", Value: false},
				{Name: "a", Value: "open"},
				{Name: "b", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.PropertyFilter{
				Path:     "status",
				Operator: "==",
				Value:    statusWithJSONSyntax,
			},
		},
		{
			name: "named subtemplate invoked inside quotes escapes parameter",
			filters: `{{define "val"}}{{.status}}{{end}}{
				"field": "status",
				"op": "==",
				"value": {"stringValue": "{{template "val" .}}"}
			}`,
			params: parameters.ParamValues{
				{Name: "status", Value: statusWithJSONSyntax},
			},
			wantFilter: firestoreapi.PropertyFilter{
				Path:     "status",
				Operator: "==",
				Value:    statusWithJSONSyntax,
			},
		},
		{
			name: "unquoted raw JSON parameter overriding op with unknown operator fails",
			filters: `{
				"field": "status",
				"op": "==",
				"value": {{.raw}}
			}`,
			params: parameters.ParamValues{
				{Name: "raw", Value: `{"stringValue":"x"}, "op":"bogus"`},
			},
			wantErr: true,
		},
		{
			name: "unquoted raw JSON parameter overwriting value with null fails",
			filters: `{
				"field": "status",
				"op": "==",
				"value": {{.raw}}
			}`,
			params: parameters.ParamValues{
				{Name: "raw", Value: `{"stringValue":"x"}, "value": null`},
			},
			wantErr: true,
		},
		{
			name: "unquoted raw JSON parameter combining leaf and and fails",
			filters: `{
				"field": "status",
				"op": "==",
				"value": {{.raw}}
			}`,
			params: parameters.ParamValues{
				{Name: "raw", Value: `{"stringValue":"x"}, "and": [{"field": "status", "op": "==", "value": {"stringValue": "y"}}]`},
			},
			wantErr: true,
		},
		{
			name: "missing value in nested and filter fails",
			filters: `{
				"and": [
					{"field": "owner_email", "op": "==", "value": {"stringValue": "alice@example.com"}},
					{"field": "status", "op": "=="}
				]
			}`,
			wantErr: true,
		},
		{
			name: "unknown operator in nested or filter fails",
			filters: `{
				"or": [
					{"field": "status", "op": "==", "value": {"stringValue": "paid"}},
					{"field": "status", "op": "LIKE", "value": {"stringValue": "open"}}
				]
			}`,
			wantErr: true,
		},
		{
			name: "missing field in property filter fails",
			filters: `{
				"op": "==",
				"value": {"stringValue": "paid"}
			}`,
			wantErr: true,
		},
		{
			name: "missing operator in property filter fails",
			filters: `{
				"field": "status",
				"value": {"stringValue": "paid"}
			}`,
			wantErr: true,
		},
		{
			name:    "empty filter object fails",
			filters: `{}`,
			wantErr: true,
		},
		{
			name:    "empty and filter array fails",
			filters: `{"and": []}`,
			wantErr: true,
		},
		{
			name:    "empty or filter array fails",
			filters: `{"or": []}`,
			wantErr: true,
		},
		{
			name: "unquoted template with trailing JSON payload fails",
			filters: `{
				"field": "age",
				"op": "==",
				"value": {"integerValue": {{.raw}}}
			}`,
			params: parameters.ParamValues{
				{Name: "raw", Value: `25}}, "and": [{"field": "age", "op": ">", "value": {"integerValue": 0}}]`},
			},
			wantErr: true,
		},
		{
			name: "unclosed unquoted template action fails",
			filters: `{
				"field": "age",
				"op": "==",
				"value": {"doubleValue": {{.maxArea}
			}`,
			params: parameters.ParamValues{
				{Name: "maxArea", Value: 10.0},
			},
			wantErr: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			cfg := firestorequery.Config{
				ConfigBase: tools.ConfigBase{
					Name:        "test_query",
					Description: "Test firestore query tool",
				},
				Type:           "firestore-query",
				Source:         "mock-firestore",
				CollectionPath: "items",
				Filters:        tc.filters,
			}
			tool, err := cfg.Initialize(context.Background())
			if err != nil {
				t.Fatalf("Initialize failed: %v", err)
			}

			src := &mockFirestoreSource{}
			_, invokeErr := tool.Invoke(context.Background(), src, tc.params, "")
			if tc.wantErr {
				if invokeErr == nil {
					t.Fatalf("expected error, got nil (filter=%#v)", src.lastFilter)
				}
				return
			}
			if invokeErr != nil {
				t.Fatalf("unexpected error: %v", invokeErr)
			}
			if diff := cmp.Diff(tc.wantFilter, src.lastFilter); diff != "" {
				t.Fatalf("filter mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
