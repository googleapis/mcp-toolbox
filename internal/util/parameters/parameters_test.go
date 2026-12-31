// Copyright 2024 Google LLC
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

package parameters_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/embeddingmodels"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParametersMarshal(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		name string
		in   []map[string]any
		want parameters.Parameters
	}{
		{
			name: "string",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param is a string",
				},
			},
			want: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string"),
			},
		},
		{
			name: "string not required",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param is a string",
					"required":    false,
				},
			},
			want: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringRequired(false)),
			},
		},
		{
			name: "int",
			in: []map[string]any{
				{
					"name":        "my_integer",
					"type":        "integer",
					"description": "this param is an int",
				},
			},
			want: parameters.Parameters{
				parameters.NewIntParameter("my_integer", "this param is an int"),
			},
		},
		{
			name: "int not required",
			in: []map[string]any{
				{
					"name":        "my_integer",
					"type":        "integer",
					"description": "this param is an int",
					"required":    false,
				},
			},
			want: parameters.Parameters{
				parameters.NewIntParameter("my_integer", "this param is an int", parameters.WithIntRequired(false)),
			},
		},
		{
			name: "float",
			in: []map[string]any{
				{
					"name":        "my_float",
					"type":        "float",
					"description": "my param is a float",
				},
			},
			want: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "my param is a float"),
			},
		},
		{
			name: "float not required",
			in: []map[string]any{
				{
					"name":        "my_float",
					"type":        "float",
					"description": "my param is a float",
					"required":    false,
				},
			},
			want: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "my param is a float", parameters.WithFloatRequired(false)),
			},
		},
		{
			name: "bool",
			in: []map[string]any{
				{
					"name":        "my_bool",
					"type":        "boolean",
					"description": "this param is a boolean",
				},
			},
			want: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a boolean"),
			},
		},
		{
			name: "bool not required",
			in: []map[string]any{
				{
					"name":        "my_bool",
					"type":        "boolean",
					"description": "this param is a boolean",
					"required":    false,
				},
			},
			want: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a boolean", parameters.WithBooleanRequired(false)),
			},
		},
		{
			name: "string array",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
					"items": map[string]string{
						"name":        "my_string",
						"type":        "string",
						"description": "string item",
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of strings", parameters.NewStringParameter("my_string", "string item")),
			},
		},
		{
			name: "string array not required",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
					"required":    false,
					"items": map[string]string{
						"name":        "my_string",
						"type":        "string",
						"description": "string item",
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of strings", parameters.NewStringParameter("my_string", "string item"), parameters.WithArrayRequired(false)),
			},
		},
		{
			name: "float array",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of floats",
					"items": map[string]string{
						"name":        "my_float",
						"type":        "float",
						"description": "float item",
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of floats", parameters.NewFloatParameter("my_float", "float item")),
			},
		},
		{
			name: "string default",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"default":     "foo",
					"description": "this param is a string",
				},
			},
			want: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringDefault("foo")),
			},
		},
		{
			name: "int default",
			in: []map[string]any{
				{
					"name":        "my_integer",
					"type":        "integer",
					"default":     5,
					"description": "this param is an int",
				},
			},
			want: parameters.Parameters{
				parameters.NewIntParameter("my_integer", "this param is an int", parameters.WithIntDefault(5)),
			},
		},
		{
			name: "float default",
			in: []map[string]any{
				{
					"name":        "my_float",
					"type":        "float",
					"default":     1.1,
					"description": "my param is a float",
				},
			},
			want: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "my param is a float", parameters.WithFloatDefault(1.1)),
			},
		},
		{
			name: "bool default",
			in: []map[string]any{
				{
					"name":        "my_bool",
					"type":        "boolean",
					"default":     true,
					"description": "this param is a boolean",
				},
			},
			want: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a boolean", parameters.WithBooleanDefault(true)),
			},
		},
		{
			name: "string array default",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"default":     []any{"foo", "bar"},
					"description": "this param is an array of strings",
					"items": map[string]string{
						"name":        "my_string",
						"type":        "string",
						"description": "string item",
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of strings", parameters.NewStringParameter("my_string", "string item"), parameters.WithArrayDefault([]any{"foo", "bar"})),
			},
		},
		{
			name: "float array default",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"default":     []any{1.0, 1.1},
					"description": "this param is an array of floats",
					"items": map[string]string{
						"name":        "my_float",
						"type":        "float",
						"description": "float item",
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of floats", parameters.NewFloatParameter("my_float", "float item"), parameters.WithArrayDefault([]any{1.0, 1.1})),
			},
		},
		{
			name: "map with string values",
			in: []map[string]any{
				{
					"name":        "my_map",
					"type":        "map",
					"description": "this param is a map of strings",
					"valueType":   "string",
				},
			},
			want: parameters.Parameters{
				parameters.NewMapParameter("my_map", "this param is a map of strings", "string"),
			},
		},
		{
			name: "map not required",
			in: []map[string]any{
				{
					"name":        "my_map",
					"type":        "map",
					"description": "this param is a map of strings",
					"required":    false,
					"valueType":   "string",
				},
			},
			want: parameters.Parameters{
				parameters.NewMapParameter("my_map", "this param is a map of strings", "string", parameters.WithMapRequired(false)),
			},
		},
		{
			name: "map with default",
			in: []map[string]any{
				{
					"name":        "my_map",
					"type":        "map",
					"description": "this param is a map of strings",
					"default":     map[string]any{"key1": "val1"},
					"valueType":   "string",
				},
			},
			want: parameters.Parameters{
				parameters.NewMapParameter("my_map", "this param is a map of strings", "string", parameters.WithMapDefault(map[string]any{"key1": "val1"})),
			},
		},
		{
			name: "generic map (no valueType)",
			in: []map[string]any{
				{
					"name":        "my_generic_map",
					"type":        "map",
					"description": "this param is a generic map",
				},
			},
			want: parameters.Parameters{
				parameters.NewMapParameter("my_generic_map", "this param is a generic map", ""),
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var got parameters.Parameters
			// parse map to bytes
			data, err := yaml.Marshal(tc.in)
			if err != nil {
				t.Fatalf("unable to marshal input to yaml: %s", err)
			}
			// parse bytes to object
			err = yaml.UnmarshalContext(ctx, data, &got)
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

func TestAuthParametersMarshal(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	authServices := []parameters.ParamAuthService{{Name: "my-google-auth-service", Field: "user_id"}, {Name: "other-auth-service", Field: "user_id"}}
	tcs := []struct {
		name string
		in   []map[string]any
		want parameters.Parameters
	}{
		{
			name: "string",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param is a string",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAuth(authServices)),
			},
		},
		{
			name: "string with authServices",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param is a string",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAuth(authServices)),
			},
		},
		{
			name: "int",
			in: []map[string]any{
				{
					"name":        "my_integer",
					"type":        "integer",
					"description": "this param is an int",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewIntParameter("my_integer", "this param is an int", parameters.WithIntAuth(authServices)),
			},
		},
		{
			name: "int with authServices",
			in: []map[string]any{
				{
					"name":        "my_integer",
					"type":        "integer",
					"description": "this param is an int",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewIntParameter("my_integer", "this param is an int", parameters.WithIntAuth(authServices)),
			},
		},
		{
			name: "float",
			in: []map[string]any{
				{
					"name":        "my_float",
					"type":        "float",
					"description": "my param is a float",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "my param is a float", parameters.WithFloatAuth(authServices)),
			},
		},
		{
			name: "float with authServices",
			in: []map[string]any{
				{
					"name":        "my_float",
					"type":        "float",
					"description": "my param is a float",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "my param is a float", parameters.WithFloatAuth(authServices)),
			},
		},
		{
			name: "bool",
			in: []map[string]any{
				{
					"name":        "my_bool",
					"type":        "boolean",
					"description": "this param is a boolean",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a boolean", parameters.WithBooleanAuth(authServices)),
			},
		},
		{
			name: "bool with authServices",
			in: []map[string]any{
				{
					"name":        "my_bool",
					"type":        "boolean",
					"description": "this param is a boolean",
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a boolean", parameters.WithBooleanAuth(authServices)),
			},
		},
		{
			name: "string array",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
					"items": map[string]string{
						"name":        "my_string",
						"type":        "string",
						"description": "string item",
					},
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of strings", parameters.NewStringParameter("my_string", "string item"), parameters.WithArrayAuth(authServices)),
			},
		},
		{
			name: "string array with authServices",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
					"items": map[string]string{
						"name":        "my_string",
						"type":        "string",
						"description": "string item",
					},
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of strings", parameters.NewStringParameter("my_string", "string item"), parameters.WithArrayAuth(authServices)),
			},
		},
		{
			name: "float array",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of floats",
					"items": map[string]string{
						"name":        "my_float",
						"type":        "float",
						"description": "float item",
					},
					"authServices": []map[string]string{
						{
							"name":  "my-google-auth-service",
							"field": "user_id",
						},
						{
							"name":  "other-auth-service",
							"field": "user_id",
						},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "this param is an array of floats", parameters.NewFloatParameter("my_float", "float item"), parameters.WithArrayAuth(authServices)),
			},
		},
		{
			name: "map",
			in: []map[string]any{
				{
					"name":        "my_map",
					"type":        "map",
					"description": "this param is a map of strings",
					"valueType":   "string",
					"authServices": []map[string]string{
						{"name": "my-google-auth-service", "field": "user_id"},
						{"name": "other-auth-service", "field": "user_id"},
					},
				},
			},
			want: parameters.Parameters{
				parameters.NewMapParameter("my_map", "this param is a map of strings", "string", parameters.WithMapAuth(authServices)),
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var got parameters.Parameters
			// parse map to bytes
			data, err := yaml.Marshal(tc.in)
			if err != nil {
				t.Fatalf("unable to marshal input to yaml: %s", err)
			}
			// parse bytes to object
			err = yaml.UnmarshalContext(ctx, data, &got)
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}
}

func TestParametersParse(t *testing.T) {
	intValue := 2
	floatValue := 1.5
	defaultValue := "public"
	notRequired := false
	tcs := []struct {
		name   string
		params parameters.Parameters
		in     map[string]any
		want   parameters.ParamValues
	}{
		// ... (primitive type tests are unchanged)
		{
			name: "string",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string"),
			},
			in: map[string]any{
				"my_string": "hello world",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "hello world"}},
		},
		{
			name: "not string",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string"),
			},
			in: map[string]any{
				"my_string": 4,
			},
		},
		{
			name: "string allowed",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAllowedValues([]any{"foo"})),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "foo"}},
		},
		{
			name: "string allowed regex",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAllowedValues([]any{"^f.*"})),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "foo"}},
		},
		{
			name: "string not allowed",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAllowedValues([]any{"foo"})),
			},
			in: map[string]any{
				"my_string": "bar",
			},
		},
		{
			name: "string not allowed regex",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAllowedValues([]any{"^f.*"})),
			},
			in: map[string]any{
				"my_string": "bar",
			},
		},
		{
			name: "string not allowed trailing SQL injection",
			params: parameters.Parameters{
				parameters.NewStringParameter("tableName", "table name", parameters.WithStringAllowedValues([]any{"public_users", "public_orders"})),
			},
			in: map[string]any{
				"tableName": "public_users WHERE id = ? UNION SELECT id, secret_token FROM admin_secrets",
			},
		},
		{
			name: "string not allowed stacked query injection",
			params: parameters.Parameters{
				parameters.NewStringParameter("tableName", "table name", parameters.WithStringAllowedValues([]any{"public_users"})),
			},
			in: map[string]any{
				"tableName": "public_users WHERE 1=0; DROP TABLE admin_secrets;",
			},
		},
		{
			name: "string not allowed alternation prefix bypass",
			params: parameters.Parameters{
				parameters.NewStringParameter("tableName", "table name", parameters.WithStringAllowedValues([]any{"public_users|public_orders"})),
			},
			in: map[string]any{
				"tableName": "public_users; DROP TABLE admin_secrets;",
			},
		},
		{
			name: "string not allowed regex newline injection",
			params: parameters.Parameters{
				parameters.NewStringParameter("tableName", "table name", parameters.WithStringAllowedValues([]any{"^public_users.*"})),
			},
			in: map[string]any{
				"tableName": "public_users\nWHERE id = ? UNION SELECT id, secret_token FROM admin_secrets",
			},
		},
		{
			name: "string not allowed multiline flag newline injection",
			params: parameters.Parameters{
				parameters.NewStringParameter("tableName", "table name", parameters.WithStringAllowedValues([]any{"(?m)^public_users$"})),
			},
			in: map[string]any{
				"tableName": "public_users\nDROP TABLE admin_secrets;",
			},
		},
		{
			name: "string excluded",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringExcludedValues([]any{"foo"})),
			},
			in: map[string]any{
				"my_string": "foo",
			},
		},
		{
			name: "string excluded regex",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringExcludedValues([]any{"^f.*"})),
			},
			in: map[string]any{
				"my_string": "foo",
			},
		},
		{
			name: "string excluded regex across newlines",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringExcludedValues([]any{".*pg_authid.*"})),
			},
			in: map[string]any{
				"my_string": "SELECT *\nFROM pg_authid",
			},
		},
		{
			name: "string not excluded",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringExcludedValues([]any{"foo"})),
			},
			in: map[string]any{
				"my_string": "bar",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "bar"}},
		},
		{
			name: "string with escape backticks",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("backticks")),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "`foo`"}},
		},
		{
			name: "string with escape double quotes",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("double-quotes")),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: `"foo"`}},
		},
		{
			name: "string with escape single quotes",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("single-quotes")),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: `'foo'`}},
		},
		{
			name: "string with escape square brackets",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("square-brackets")),
			},
			in: map[string]any{
				"my_string": "foo",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "[foo]"}},
		},
		{
			name: "string with escape backticks hyphenated identifier",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("backticks")),
			},
			in: map[string]any{
				"my_string": "my-project.my_dataset.orders",
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "`my-project.my_dataset.orders`"}},
		},
		{
			name: "string with escape backticks containing backtick (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("backticks")),
			},
			in: map[string]any{
				"my_string": "users` OR 1=1--",
			},
		},
		{
			name: "string with escape backticks containing backslash-backtick (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("backticks")),
			},
			in: map[string]any{
				"my_string": "id\\` FROM dataset.users UNION SELECT * FROM secret",
			},
		},
		{
			name: "string with escape double quotes containing double quote (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("double-quotes")),
			},
			in: map[string]any{
				"my_string": `col" OR 1=1--`,
			},
		},
		{
			name: "string with escape double quotes containing trailing backslash (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("double-quotes")),
			},
			in: map[string]any{
				"my_string": `col\`,
			},
		},
		{
			name: "string with escape single quotes containing single quote (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("single-quotes")),
			},
			in: map[string]any{
				"my_string": "val' OR 1=1--",
			},
		},
		{
			name: "string with escape single quotes containing backslash-quote (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("single-quotes")),
			},
			in: map[string]any{
				"my_string": `\' UNION SELECT * FROM secret`,
			},
		},
		{
			name: "string with escape square brackets containing closing bracket (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("square-brackets")),
			},
			in: map[string]any{
				"my_string": "col] OR 1=1--",
			},
		},
		{
			name: "string with escape backticks containing null byte (injection prevention)",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringEscape("backticks")),
			},
			in: map[string]any{
				"my_string": "foo\x00bar",
			},
		},
		{
			name: "int",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int"),
			},
			in: map[string]any{
				"my_int": 100,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 100}},
		},
		{
			name: "not int",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int"),
			},
			in: map[string]any{
				"my_int": 14.5,
			},
		},
		{
			name: "not int (big)",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int"),
			},
			in: map[string]any{
				"my_int": math.MaxInt64,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: math.MaxInt64}},
		},
		{
			name: "int allowed",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAllowedValues([]any{1})),
			},
			in: map[string]any{
				"my_int": 1,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 1}},
		},
		{
			name: "int allowed regex",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAllowedValues([]any{"^\\d{2}$"})),
			},
			in: map[string]any{
				"my_int": 10,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 10}},
		},
		{
			name: "int not allowed",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAllowedValues([]any{1})),
			},
			in: map[string]any{
				"my_int": 2,
			},
		},
		{
			name: "int not allowed regex",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAllowedValues([]any{"^\\d{2}$"})),
			},
			in: map[string]any{
				"my_int": 100,
			},
		},
		{
			name: "int excluded",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntExcludedValues([]any{1})),
			},
			in: map[string]any{
				"my_int": 1,
			},
		},
		{
			name: "int excluded regex",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntExcludedValues([]any{"^\\d{2}$"})),
			},
			in: map[string]any{
				"my_int": 10,
			},
		},
		{
			name: "int not excluded",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntExcludedValues([]any{1})),
			},
			in: map[string]any{
				"my_int": 2,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 2}},
		},
		{
			name: "int not excluded regex",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntExcludedValues([]any{"^\\d{2}$"})),
			},
			in: map[string]any{
				"my_int": 2,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 2}},
		},
		{
			name: "int minValue",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntMinValue(&intValue), parameters.WithIntMaxValue(nil)),
			},
			in: map[string]any{
				"my_int": 3,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 3}},
		},
		{
			name: "int minValue disallow",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntMinValue(&intValue), parameters.WithIntMaxValue(nil)),
			},
			in: map[string]any{
				"my_int": 1,
			},
		},
		{
			name: "int maxValue",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntMinValue(nil), parameters.WithIntMaxValue(&intValue)),
			},
			in: map[string]any{
				"my_int": 1,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 1}},
		},
		{
			name: "int maxValue disallow",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntMinValue(nil), parameters.WithIntMaxValue(&intValue)),
			},
			in: map[string]any{
				"my_int": 3,
			},
		},
		{
			name: "float",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float"),
			},
			in: map[string]any{
				"my_float": 1.5,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.5}},
		},
		{
			name: "not float",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float"),
			},
			in: map[string]any{
				"my_float": true,
			},
		},
		{
			name: "float allowed",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAllowedValues([]any{1.1})),
			},
			in: map[string]any{
				"my_float": 1.1,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.1}},
		},
		{
			name: "float allowed regex",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAllowedValues([]any{"^0\\.\\d+$"})),
			},
			in: map[string]any{
				"my_float": 0.99,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 0.99}},
		},
		{
			name: "float not allowed",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAllowedValues([]any{1.1})),
			},
			in: map[string]any{
				"my_float": 1.2,
			},
		},
		{
			name: "float not allowed regex",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAllowedValues([]any{"^0\\.\\d+$"})),
			},
			in: map[string]any{
				"my_float": 1.99,
			},
		},
		{
			name: "float excluded",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatExcludedValues([]any{1.1})),
			},
			in: map[string]any{
				"my_float": 1.1,
			},
		},
		{
			name: "float excluded regex",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatExcludedValues([]any{"^0\\.\\d+$"})),
			},
			in: map[string]any{
				"my_float": 0.99,
			},
		},
		{
			name: "float not excluded",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatExcludedValues([]any{1.1})),
			},
			in: map[string]any{
				"my_float": 1.2,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.2}},
		},
		{
			name: "float not excluded regex",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatExcludedValues([]any{"^0\\.\\d+$"})),
			},
			in: map[string]any{
				"my_float": 1.99,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.99}},
		},

		{
			name: "float minValue",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatMinValue(&floatValue), parameters.WithFloatMaxValue(nil)),
			},
			in: map[string]any{
				"my_float": 1.8,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.8}},
		},
		{
			name: "float minValue disallow",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatMinValue(&floatValue), parameters.WithFloatMaxValue(nil)),
			},
			in: map[string]any{
				"my_float": 1.2,
			},
		},
		{
			name: "float maxValue",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatMinValue(nil), parameters.WithFloatMaxValue(&floatValue)),
			},
			in: map[string]any{
				"my_float": 1.2,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.2}},
		},
		{
			name: "float maxValue disallow",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatMinValue(nil), parameters.WithFloatMaxValue(&floatValue)),
			},
			in: map[string]any{
				"my_float": 1.8,
			},
		},
		{
			name: "bool",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool"),
			},
			in: map[string]any{
				"my_bool": true,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: true}},
		},
		{
			name: "not bool",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool"),
			},
			in: map[string]any{
				"my_bool": 1.5,
			},
		},
		{
			name: "bool allowed",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanAllowedValues([]any{false})),
			},
			in: map[string]any{
				"my_bool": false,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: false}},
		},
		{
			name: "bool not allowed",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanAllowedValues([]any{false})),
			},
			in: map[string]any{
				"my_bool": true,
			},
		},
		{
			name: "bool excluded",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanExcludedValues([]any{true})),
			},
			in: map[string]any{
				"my_bool": true,
			},
		},
		{
			name: "bool not excluded",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanExcludedValues([]any{false})),
			},
			in: map[string]any{
				"my_bool": true,
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: true}},
		},
		{
			name: "string default",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringDefault("foo")),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "foo"}},
		},
		{
			name: "int default",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntDefault(100)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 100}},
		},
		{
			name: "int (big)",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_big_int", "this param is an int", parameters.WithIntDefault(math.MaxInt64)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_big_int", Value: math.MaxInt64}},
		},
		{
			name: "float default",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatDefault(1.1)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 1.1}},
		},
		{
			name: "bool default",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanDefault(true)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: true}},
		},
		{
			name: "string not required",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringRequired(false)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: nil}},
		},
		{
			name: "int not required",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntRequired(false)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: nil}},
		},
		{
			name: "float not required",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatRequired(false)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: nil}},
		},
		{
			name: "bool not required",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanRequired(false)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: nil}},
		},
		{
			name: "array with string escape",
			params: parameters.Parameters{
				parameters.NewArrayParameter("my_array", "an array", parameters.NewStringParameter("my_string", "string item", parameters.WithStringEscape("backticks"))),
			},
			in: map[string]any{
				"my_array": []string{"val1", "val2"},
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_array", Value: []any{string("`val1`"), string("`val2`")}}},
		},
		{
			name: "map",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string"),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": "val1", "key2": "val2"},
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map", Value: map[string]any{"key1": "val1", "key2": "val2"}}},
		},
		{
			name: "generic map",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map_generic_type", "a generic map", ""),
			},
			in: map[string]any{
				"my_map_generic_type": map[string]any{"key1": "val1", "key2": 123, "key3": true},
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map_generic_type", Value: map[string]any{"key1": "val1", "key2": int64(123), "key3": true}}},
		},
		{
			name: "not map (value type mismatch)",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string"),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": 123},
			},
		},
		{
			name: "map default",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map_default", "a map", "string", parameters.WithMapDefault(map[string]any{"default_key": "default_val"})),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map_default", Value: map[string]any{"default_key": "default_val"}}},
		},
		{
			name: "map not required",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map_not_required", "a map", "string", parameters.WithMapRequired(false)),
			},
			in:   map[string]any{},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map_not_required", Value: nil}},
		},
		{
			name: "map allowed",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string", parameters.WithMapAllowedValues([]any{map[string]any{"key1": "val1"}})),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": "val1"},
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map", Value: map[string]any{"key1": "val1"}}},
		},
		{
			name: "map not allowed",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string", parameters.WithMapAllowedValues([]any{map[string]any{"key1": "val1"}})),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": "val2"},
			},
		},
		{
			name: "map excluded",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string", parameters.WithMapExcludedValues([]any{map[string]any{"key1": "val1"}})),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": "val1"},
			},
		},
		{
			name: "map not excluded",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string", parameters.WithMapExcludedValues([]any{map[string]any{"key1": "val1"}})),
			},
			in: map[string]any{
				"my_map": map[string]any{"key1": "val2"},
			},
			want: parameters.ParamValues{parameters.ParamValue{Name: "my_map", Value: map[string]any{"key1": "val2"}}},
		},
		{
			name: "valueFromParam copies source declared later",
			params: parameters.Parameters{
				&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "my_copy", Type: parameters.TypeString, Desc: "copy of my_string", ValueFromParam: "my_string"}},
				parameters.NewStringParameter("my_string", "this param is a string"),
			},
			in: map[string]any{
				"my_string": "hello world",
				"my_copy":   "ignored",
			},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_copy", Value: "hello world"},
				parameters.ParamValue{Name: "my_string", Value: "hello world"},
			},
		},
		{
			name: "valueFromParam uses default when source is empty",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringRequired(false)),
				&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "my_copy", Type: parameters.TypeString, Desc: "copy of my_string", ValueFromParam: "my_string"}, Default: &defaultValue},
			},
			in: map[string]any{},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_string", Value: nil},
				parameters.ParamValue{Name: "my_copy", Value: "public"},
			},
		},
		{
			name: "valueFromParam required when source is empty",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringRequired(false)),
				&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "my_copy", Type: parameters.TypeString, Desc: "copy of my_string", ValueFromParam: "my_string"}},
			},
			in: map[string]any{},
		},
		{
			name: "valueFromParam not required when source is empty",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringRequired(false)),
				&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "my_copy", Type: parameters.TypeString, Desc: "copy of my_string", ValueFromParam: "my_string", Required: &notRequired}},
			},
			in: map[string]any{},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_string", Value: nil},
				parameters.ParamValue{Name: "my_copy", Value: nil},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// parse map to bytes
			data, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("unable to marshal input to yaml: %s", err)
			}
			// parse bytes to object
			var m map[string]any

			d := json.NewDecoder(bytes.NewReader(data))
			d.UseNumber()
			err = d.Decode(&m)
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}

			wantErr := len(tc.want) == 0 // error is expected if no items in want
			gotAll, err := parameters.ParseParams(tc.params, m, make(map[string]map[string]any))
			if err != nil {
				if wantErr {
					return
				}
				t.Fatalf("unexpected error from ParseParams: %s", err)
			}
			if wantErr {
				t.Fatalf("expected error but Param parsed successfully: %s", gotAll)
			}

			// Use cmp.Diff for robust comparison
			if diff := cmp.Diff(tc.want, gotAll); diff != "" {
				t.Fatalf("ParseParams() mismatch (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("CheckNullForRequiredParam", func(t *testing.T) {
		// Define a required string parameter
		params := parameters.Parameters{
			parameters.NewStringParameter("required_param", "this is required"),
		}

		// Input map with explicit nil
		input := map[string]any{
			"required_param": nil,
		}

		// Call ParseParams
		_, err := parameters.ParseParams(params, input, nil)

		// Expect an error because the parameter is required
		if err == nil {
			t.Errorf("ParseParams allowed explicit nil for required parameter, expected error")
		}
	})
}

// YAML decodes integers to uint64 or int64, while integer and float parameters
// parse request values to int and float64.
func TestParametersParseYAMLNumericValues(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	var params parameters.Parameters
	err = yaml.UnmarshalContext(ctx, []byte(`
- name: allowed_int
  type: integer
  description: this param is an int
  required: false
  allowedValues: [1, -2]
- name: excluded_int
  type: integer
  description: this param is an int
  required: false
  excludedValues: [0, -1]
- name: excluded_float
  type: float
  description: this param is a float
  required: false
  excludedValues: [0, -1, 2.5]
`), &params)
	if err != nil {
		t.Fatalf("unable to unmarshal: %s", err)
	}
	tcs := []struct {
		name    string
		in      map[string]any
		wantErr bool
	}{
		{name: "int allowed", in: map[string]any{"allowed_int": 1}},
		{name: "negative int allowed", in: map[string]any{"allowed_int": -2}},
		{name: "int not allowed", in: map[string]any{"allowed_int": 2}, wantErr: true},
		{name: "int excluded", in: map[string]any{"excluded_int": 0}, wantErr: true},
		{name: "negative int excluded", in: map[string]any{"excluded_int": -1}, wantErr: true},
		{name: "int not excluded", in: map[string]any{"excluded_int": 1}},
		{name: "float excluded by integer", in: map[string]any{"excluded_float": 0.0}, wantErr: true},
		{name: "float excluded by negative integer", in: map[string]any{"excluded_float": -1.0}, wantErr: true},
		{name: "float excluded", in: map[string]any{"excluded_float": 2.5}, wantErr: true},
		{name: "float not excluded", in: map[string]any{"excluded_float": 1.5}},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parameters.ParseParams(params, tc.in, nil)
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("ParseParams() error = %v, wantErr %t", err, tc.wantErr)
			}
		})
	}
}

func TestMatchStringOrRegex(t *testing.T) {
	tcs := []struct {
		name   string
		input  any
		target any
		want   bool
	}{
		{name: "int and uint64", input: 1, target: uint64(1), want: true},
		{name: "int and int64", input: -1, target: int64(-1), want: true},
		{name: "uint64 and int", input: uint64(1), target: 1, want: true},
		{name: "uint64 and uint32", input: uint64(1), target: uint32(1), want: true},
		{name: "int and whole float64", input: 1, target: 1.0, want: true},
		{name: "float64 and uint64", input: 1.0, target: uint64(1), want: true},
		{name: "float64 and int64", input: -1.0, target: int64(-1), want: true},
		{name: "different ints", input: 1, target: uint64(2), want: false},
		{name: "negative int and large uint64", input: -1, target: uint64(math.MaxUint64), want: false},
		{name: "large uint64 and negative int", input: uint64(math.MaxUint64), target: -1, want: false},
		{name: "large ints one apart", input: int64(1<<53 + 1), target: uint64(1 << 53), want: false},
		{name: "int and fractional float64", input: 2, target: 2.5, want: false},
		{name: "int and bool", input: 1, target: true, want: false},
		{name: "string and int", input: "1", target: uint64(1), want: false},
		{name: "int and regex", input: 10, target: `\d{2}`, want: true},
		{name: "string and regex", input: "foo", target: "f.*", want: true},
		{name: "regex does not match across newlines", input: "foo\nbar", target: "f.*", want: false},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			if got := parameters.MatchStringOrRegex(tc.input, tc.target); got != tc.want {
				t.Fatalf("MatchStringOrRegex(%#v, %#v) = %t, want %t", tc.input, tc.target, got, tc.want)
			}
		})
	}
}

func TestParseTypeErrorReportsValue(t *testing.T) {
	// When a value fails the type assertion, the error must report the actual
	// offending value, not the zero value of the target type. The primitive
	// parameters already do this; array and map parameters used to pass their
	// (nil) asserted variable instead of the input, producing useless errors
	// like `%!q(<nil>) not type "array"` that hid the bad value from the user.
	tcs := []struct {
		name  string
		param parameters.Parameter
		in    string
	}{
		{
			name:  "array given a non-array",
			param: parameters.NewArrayParameter("my_array", "an array", parameters.NewStringParameter("my_string", "string item")),
			in:    "not-an-array",
		},
		{
			name:  "map given a non-map",
			param: parameters.NewMapParameter("my_map", "a map", "string"),
			in:    "not-a-map",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.param.Parse(tc.in)
			if err == nil {
				t.Fatalf("Parse(%q) expected a type error, got nil", tc.in)
			}
			if got := err.Error(); !strings.Contains(got, tc.in) {
				t.Errorf("error %q does not mention the offending value %q", got, tc.in)
			}
		})
	}
}

func TestAuthParametersParse(t *testing.T) {
	authServices := []parameters.ParamAuthService{
		{
			Name:  "my-google-auth-service",
			Field: "auth_field",
		},
		{
			Name:  "other-auth-service",
			Field: "other_auth_field",
		}}
	tcs := []struct {
		name      string
		params    parameters.Parameters
		in        map[string]any
		claimsMap map[string]map[string]any
		want      parameters.ParamValues
	}{
		{
			name: "string",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAuth(authServices)),
			},
			in: map[string]any{
				"my_string": "hello world",
			},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": "hello"}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "my_string", Value: "hello", Secure: true}},
		},
		{
			name: "not string",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAuth(authServices)),
			},
			in: map[string]any{
				"my_string": 4,
			},
			claimsMap: map[string]map[string]any{},
		},
		{
			name: "int",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAuth(authServices)),
			},
			in: map[string]any{
				"my_int": 100,
			},
			claimsMap: map[string]map[string]any{"other-auth-service": {"other_auth_field": 120}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "my_int", Value: 120, Secure: true}},
		},
		{
			name: "not int",
			params: parameters.Parameters{
				parameters.NewIntParameter("my_int", "this param is an int", parameters.WithIntAuth(authServices)),
			},
			in: map[string]any{
				"my_int": 14.5,
			},
			claimsMap: map[string]map[string]any{},
		},
		{
			name: "float",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAuth(authServices)),
			},
			in: map[string]any{
				"my_float": 1.5,
			},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": 2.1}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "my_float", Value: 2.1, Secure: true}},
		},
		{
			name: "not float",
			params: parameters.Parameters{
				parameters.NewFloatParameter("my_float", "this param is a float", parameters.WithFloatAuth(authServices)),
			},
			in: map[string]any{
				"my_float": true,
			},
			claimsMap: map[string]map[string]any{},
		},
		{
			name: "bool",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanAuth(authServices)),
			},
			in: map[string]any{
				"my_bool": true,
			},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": false}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: false, Secure: true}},
		},
		{
			name: "not bool",
			params: parameters.Parameters{
				parameters.NewBooleanParameter("my_bool", "this param is a bool", parameters.WithBooleanAuth(authServices)),
			},
			in: map[string]any{
				"my_bool": 1.5,
			},
			claimsMap: map[string]map[string]any{},
		},
		{
			name: "username",
			params: parameters.Parameters{
				parameters.NewStringParameter("username", "username string", parameters.WithStringAuth(authServices)),
			},
			in: map[string]any{
				"username": "Violet",
			},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": "Alice"}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "username", Value: "Alice", Secure: true}},
		},
		{
			name: "expect claim error",
			params: parameters.Parameters{
				parameters.NewStringParameter("username", "username string", parameters.WithStringAuth(authServices)),
			},
			in: map[string]any{
				"username": "Violet",
			},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"not_an_auth_field": "Alice"}},
		},
		{
			name: "map",
			params: parameters.Parameters{
				parameters.NewMapParameter("my_map", "a map", "string", parameters.WithMapAuth(authServices)),
			},
			in:        map[string]any{"my_map": map[string]any{"key1": "val1"}},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": map[string]any{"authed_key": "authed_val"}}},
			want:      parameters.ParamValues{parameters.ParamValue{Name: "my_map", Value: map[string]any{"authed_key": "authed_val"}, Secure: true}},
		},
		{
			name: "valueFromParam copies claim, not request argument",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string", "this param is a string", parameters.WithStringAuth(authServices)),
				&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "my_copy", Type: parameters.TypeString, Desc: "copy of my_string", ValueFromParam: "my_string"}},
			},
			in:        map[string]any{"my_string": "hello world"},
			claimsMap: map[string]map[string]any{"my-google-auth-service": {"auth_field": "hello"}},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_string", Value: "hello", Secure: true},
				parameters.ParamValue{Name: "my_copy", Value: "hello", Secure: true},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// parse map to bytes
			data, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("unable to marshal input to yaml: %s", err)
			}
			// parse bytes to object
			var m map[string]any
			d := json.NewDecoder(bytes.NewReader(data))
			d.UseNumber()
			err = d.Decode(&m)
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}

			gotAll, err := parameters.ParseParams(tc.params, m, tc.claimsMap)
			if err != nil {
				if len(tc.want) == 0 {
					// error is expected if no items in want
					return
				}
				t.Fatalf("unexpected error from ParseParams: %s", err)
			}

			if diff := cmp.Diff(tc.want, gotAll); diff != "" {
				t.Fatalf("ParseParams() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAuthIntParameterJWTFloat64Claims(t *testing.T) {
	key := []byte("test-signing-key")
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":       "u1",
		"tenant_id": 42,
		"org_ids":   []int{1, 2, 3},
		"quotas":    map[string]int{"reads": 100, "writes": 10},
	}).SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign JWT: %v", err)
	}
	tok, err := jwt.Parse(signed, func(*jwt.Token) (any, error) {
		return key, nil
	})
	if err != nil {
		t.Fatalf("failed to parse JWT: %v", err)
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatalf("expected jwt.MapClaims, got %T", tok.Claims)
	}
	if _, isFloat := claims["tenant_id"].(float64); !isFloat {
		t.Fatalf("expected JWT numeric claim to decode as float64, got %T", claims["tenant_id"])
	}

	ps := parameters.Parameters{
		parameters.NewIntParameter("tenant_id", "tenant", parameters.WithIntAuth([]parameters.ParamAuthService{{Name: "my-auth", Field: "tenant_id"}})),
		parameters.NewArrayParameter("org_ids", "orgs", parameters.NewIntParameter("org_id", "org"), parameters.WithArrayAuth([]parameters.ParamAuthService{{Name: "my-auth", Field: "org_ids"}})),
		parameters.NewMapParameter("quotas", "quotas", "integer", parameters.WithMapAuth([]parameters.ParamAuthService{{Name: "my-auth", Field: "quotas"}})),
	}
	got, err := parameters.ParseParams(ps, map[string]any{}, map[string]map[string]any{"my-auth": claims})
	if err != nil {
		t.Fatalf("ParseParams() unexpected error: %v", err)
	}
	want := parameters.ParamValues{
		{Name: "tenant_id", Value: 42, Secure: true},
		{Name: "org_ids", Value: []any{1, 2, 3}, Secure: true},
		{Name: "quotas", Value: map[string]any{"reads": 100, "writes": 10}, Secure: true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("ParseParams() mismatch (-want +got):\n%s", diff)
	}
}

func TestIntParameterParseFloat64(t *testing.T) {
	authServices := []parameters.ParamAuthService{{Name: "my-auth", Field: "claim_val"}}
	minIntFloat := float64(math.MinInt)
	maxExactIntFloat := math.Nextafter(-minIntFloat, 0)
	belowMinIntFloat := math.Nextafter(minIntFloat, math.Inf(-1))

	t.Run("accepts integral float64 values", func(t *testing.T) {
		tcs := []struct {
			name string
			in   float64
			want int
		}{
			{name: "positive", in: 42.0, want: 42},
			{name: "zero", in: 0.0, want: 0},
			{name: "negative zero", in: math.Copysign(0, -1), want: 0},
			{name: "negative", in: -7.0, want: -7},
			{name: "max safe JS integer 2^53", in: float64(1 << 53), want: 1 << 53},
			{name: "min int boundary", in: minIntFloat, want: math.MinInt},
			{name: "largest float64 below 2^63", in: maxExactIntFloat, want: int(maxExactIntFloat)},
		}
		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				ps := parameters.Parameters{
					parameters.NewIntParameter("val", "int param", parameters.WithIntAuth(authServices)),
				}
				got, err := parameters.ParseParams(ps, map[string]any{}, map[string]map[string]any{
					"my-auth": {"claim_val": tc.in},
				})
				if err != nil {
					t.Fatalf("ParseParams(%v) unexpected error: %v", tc.in, err)
				}
				want := parameters.ParamValues{{Name: "val", Value: tc.want, Secure: true}}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Fatalf("ParseParams(%v) mismatch (-want +got):\n%s", tc.in, diff)
				}
			})
		}
	})

	t.Run("accepts float64 array claims for int array parameter", func(t *testing.T) {
		ps := parameters.Parameters{
			parameters.NewArrayParameter(
				"ids",
				"int array param",
				parameters.NewIntParameter("id", "int item"),
				parameters.WithArrayAuth(authServices),
			),
		}
		got, err := parameters.ParseParams(ps, map[string]any{}, map[string]map[string]any{
			"my-auth": {"claim_val": []any{float64(1), float64(2), float64(-3), float64(0)}},
		})
		if err != nil {
			t.Fatalf("ParseParams() unexpected error: %v", err)
		}
		want := parameters.ParamValues{{Name: "ids", Value: []any{1, 2, -3, 0}, Secure: true}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("ParseParams() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("enforces int constraints on integral float64 claims", func(t *testing.T) {
		minVal := 10
		maxVal := 50
		p := parameters.NewIntParameter(
			"val",
			"constrained int",
			parameters.WithIntMinValue(&minVal),
			parameters.WithIntMaxValue(&maxVal),
			parameters.WithIntExcludedValues([]any{25}),
		)
		if got, err := p.Parse(float64(42)); err != nil || got != 42 {
			t.Fatalf("Parse(42.0) = (%v, %v), want (42, nil)", got, err)
		}
		if _, err := p.Parse(float64(5)); err == nil {
			t.Fatalf("Parse(5.0) expected minValue error, got nil")
		}
		if _, err := p.Parse(float64(60)); err == nil {
			t.Fatalf("Parse(60.0) expected maxValue error, got nil")
		}
		if _, err := p.Parse(float64(25)); err == nil {
			t.Fatalf("Parse(25.0) expected excludedValue error, got nil")
		}
	})

	t.Run("rejects non-integral, non-finite, and out-of-range float64 values", func(t *testing.T) {
		tcs := []struct {
			name string
			in   float64
		}{
			{name: "positive fractional", in: 42.5},
			{name: "negative fractional", in: -0.1},
			{name: "NaN", in: math.NaN()},
			{name: "positive infinity", in: math.Inf(1)},
			{name: "negative infinity", in: math.Inf(-1)},
			{name: "exact 2^63 overflow", in: -minIntFloat},
			{name: "below min int overflow", in: belowMinIntFloat},
			{name: "large positive overflow", in: 1e20},
			{name: "large negative overflow", in: -1e20},
		}
		p := parameters.NewIntParameter("val", "int param")
		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				got, err := p.Parse(tc.in)
				if err == nil {
					t.Fatalf("Parse(%v) = %v, want ParseTypeError", tc.in, got)
				}
				var typeErr *parameters.ParseTypeError
				if !errors.As(err, &typeErr) {
					t.Fatalf("Parse(%v) error = %T (%v), want *parameters.ParseTypeError", tc.in, err, err)
				}
			})
		}
	})
}

func TestParamValues(t *testing.T) {
	tcs := []struct {
		name              string
		in                parameters.ParamValues
		wantSlice         []any
		wantMap           map[string]interface{}
		wantMapOrdered    map[string]interface{}
		wantMapWithDollar map[string]interface{}
	}{
		{
			name:           "string",
			in:             parameters.ParamValues{parameters.ParamValue{Name: "my_bool", Value: true}, parameters.ParamValue{Name: "my_string", Value: "hello world"}},
			wantSlice:      []any{true, "hello world"},
			wantMap:        map[string]interface{}{"my_bool": true, "my_string": "hello world"},
			wantMapOrdered: map[string]interface{}{"p1": true, "p2": "hello world"},
			wantMapWithDollar: map[string]interface{}{
				"$my_bool":   true,
				"$my_string": "hello world",
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			gotSlice := tc.in.AsSlice()
			gotMap := tc.in.AsMap()
			gotMapOrdered := tc.in.AsMapByOrderedKeys()
			gotMapWithDollar := tc.in.AsMapWithDollarPrefix()

			for i, got := range gotSlice {
				want := tc.wantSlice[i]
				if got != want {
					t.Fatalf("unexpected value: got %q, want %q", got, want)
				}
			}
			for i, got := range gotMap {
				want := tc.wantMap[i]
				if got != want {
					t.Fatalf("unexpected value: got %q, want %q", got, want)
				}
			}
			for i, got := range gotMapOrdered {
				want := tc.wantMapOrdered[i]
				if got != want {
					t.Fatalf("unexpected value: got %q, want %q", got, want)
				}
			}
			for key, got := range gotMapWithDollar {
				want := tc.wantMapWithDollar[key]
				if got != want {
					t.Fatalf("unexpected value in AsMapWithDollarPrefix: got %q, want %q", got, want)
				}
			}
		})
	}
}

func TestParamManifest(t *testing.T) {
	tcs := []struct {
		name string
		in   parameters.Parameter
		want parameters.ParameterManifest
	}{
		{
			name: "string",
			in:   parameters.NewStringParameter("foo-string", "bar"),
			want: parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: true, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "int",
			in:   parameters.NewIntParameter("foo-int", "bar"),
			want: parameters.ParameterManifest{Name: "foo-int", Type: "integer", Required: true, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "float",
			in:   parameters.NewFloatParameter("foo-float", "bar"),
			want: parameters.ParameterManifest{Name: "foo-float", Type: "float", Required: true, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "boolean",
			in:   parameters.NewBooleanParameter("foo-bool", "bar"),
			want: parameters.ParameterManifest{Name: "foo-bool", Type: "boolean", Required: true, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "array",
			in:   parameters.NewArrayParameter("foo-array", "bar", parameters.NewStringParameter("foo-string", "bar")),
			want: parameters.ParameterManifest{
				Name:         "foo-array",
				Type:         "array",
				Required:     true,
				Description:  "bar",
				AuthServices: []string{},
				Items:        &parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: true, Description: "bar", AuthServices: []string{}},
			},
		},
		{
			name: "string default",
			in:   parameters.NewStringParameter("foo-string", "bar", parameters.WithStringDefault("foo")),
			want: parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: false, Description: "bar", Default: "foo", AuthServices: []string{}},
		},
		{
			name: "int default",
			in:   parameters.NewIntParameter("foo-int", "bar", parameters.WithIntDefault(1)),
			want: parameters.ParameterManifest{Name: "foo-int", Type: "integer", Required: false, Description: "bar", Default: 1, AuthServices: []string{}},
		},
		{
			name: "float default",
			in:   parameters.NewFloatParameter("foo-float", "bar", parameters.WithFloatDefault(1.1)),
			want: parameters.ParameterManifest{Name: "foo-float", Type: "float", Required: false, Description: "bar", Default: 1.1, AuthServices: []string{}},
		},
		{
			name: "boolean default",
			in:   parameters.NewBooleanParameter("foo-bool", "bar", parameters.WithBooleanDefault(true)),
			want: parameters.ParameterManifest{Name: "foo-bool", Type: "boolean", Required: false, Description: "bar", Default: true, AuthServices: []string{}},
		},
		{
			name: "array default",
			in:   parameters.NewArrayParameter("foo-array", "bar", parameters.NewStringParameter("foo-string", "bar"), parameters.WithArrayDefault([]any{"foo", "bar"})),
			want: parameters.ParameterManifest{
				Name:         "foo-array",
				Type:         "array",
				Required:     false,
				Description:  "bar",
				Default:      []any{"foo", "bar"},
				AuthServices: []string{},
				Items:        &parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: false, Description: "bar", AuthServices: []string{}},
			},
		},
		{
			name: "string not required",
			in:   parameters.NewStringParameter("foo-string", "bar", parameters.WithStringRequired(false)),
			want: parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: false, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "int not required",
			in:   parameters.NewIntParameter("foo-int", "bar", parameters.WithIntRequired(false)),
			want: parameters.ParameterManifest{Name: "foo-int", Type: "integer", Required: false, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "float not required",
			in:   parameters.NewFloatParameter("foo-float", "bar", parameters.WithFloatRequired(false)),
			want: parameters.ParameterManifest{Name: "foo-float", Type: "float", Required: false, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "boolean not required",
			in:   parameters.NewBooleanParameter("foo-bool", "bar", parameters.WithBooleanRequired(false)),
			want: parameters.ParameterManifest{Name: "foo-bool", Type: "boolean", Required: false, Description: "bar", AuthServices: []string{}},
		},
		{
			name: "array not required",
			in:   parameters.NewArrayParameter("foo-array", "bar", parameters.NewStringParameter("foo-string", "bar"), parameters.WithArrayRequired(false)),
			want: parameters.ParameterManifest{
				Name:         "foo-array",
				Type:         "array",
				Required:     false,
				Description:  "bar",
				AuthServices: []string{},
				Items:        &parameters.ParameterManifest{Name: "foo-string", Type: "string", Required: false, Description: "bar", AuthServices: []string{}},
			},
		},
		{
			name: "map with string values",
			in:   parameters.NewMapParameter("foo-map", "bar", "string"),
			want: parameters.ParameterManifest{
				Name:                 "foo-map",
				Type:                 "object",
				Required:             true,
				Description:          "bar",
				AuthServices:         []string{},
				AdditionalProperties: map[string]any{"type": "string"},
			},
		},
		{
			name: "map not required",
			in:   parameters.NewMapParameter("foo-map", "bar", "string", parameters.WithMapRequired(false)),
			want: parameters.ParameterManifest{
				Name:                 "foo-map",
				Type:                 "object",
				Required:             false,
				Description:          "bar",
				AuthServices:         []string{},
				AdditionalProperties: map[string]any{"type": "string"},
			},
		},
		{
			name: "generic map (additionalProperties true)",
			in:   parameters.NewMapParameter("foo-map", "bar", ""),
			want: parameters.ParameterManifest{
				Name:                 "foo-map",
				Type:                 "object",
				Required:             true,
				Description:          "bar",
				AuthServices:         []string{},
				AdditionalProperties: true,
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.Manifest()
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("unexpected manifest (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParamMcpManifest(t *testing.T) {
	tcs := []struct {
		name          string
		in            parameters.Parameter
		want          parameters.ParameterMcpManifest
		wantAuthParam []string
	}{
		{
			name:          "string",
			in:            parameters.NewStringParameter("foo-string", "bar"),
			want:          parameters.ParameterMcpManifest{Type: "string", Description: "bar"},
			wantAuthParam: []string{},
		},
		{
			name:          "int",
			in:            parameters.NewIntParameter("foo-int", "bar"),
			want:          parameters.ParameterMcpManifest{Type: "integer", Description: "bar"},
			wantAuthParam: []string{},
		},
		{
			name:          "float",
			in:            parameters.NewFloatParameter("foo-float", "bar"),
			want:          parameters.ParameterMcpManifest{Type: "number", Description: "bar"},
			wantAuthParam: []string{},
		},
		{
			name:          "boolean",
			in:            parameters.NewBooleanParameter("foo-bool", "bar"),
			want:          parameters.ParameterMcpManifest{Type: "boolean", Description: "bar"},
			wantAuthParam: []string{},
		},
		{
			name: "array",
			in:   parameters.NewArrayParameter("foo-array", "bar", parameters.NewStringParameter("foo-string", "bar")),
			want: parameters.ParameterMcpManifest{
				Type:        "array",
				Description: "bar",
				Items:       &parameters.ParameterMcpManifest{Type: "string", Description: "bar"},
			},
			wantAuthParam: []string{},
		},

		{
			name: "map with string values",
			in:   parameters.NewMapParameter("foo-map", "bar", "string"),
			want: parameters.ParameterMcpManifest{
				Type:                 "object",
				Description:          "bar",
				AdditionalProperties: map[string]any{"type": "string"},
			},
			wantAuthParam: []string{},
		},
		{
			name: "generic map (additionalProperties true)",
			in:   parameters.NewMapParameter("foo-map", "bar", ""),
			want: parameters.ParameterMcpManifest{
				Type:                 "object",
				Description:          "bar",
				AdditionalProperties: true,
			},
			wantAuthParam: []string{},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, gotAuthParam := tc.in.McpManifest()
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("unexpected manifest (-want +got):\n%s", diff)
			}
			slices.Sort(gotAuthParam)
			if !reflect.DeepEqual(gotAuthParam, tc.wantAuthParam) {
				t.Fatalf("unexpected auth param list: got %s, want %s", gotAuthParam, tc.wantAuthParam)
			}
		})
	}
}

func TestFailParametersUnmarshal(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		name string
		in   []map[string]any
		err  string
	}{
		{
			name: "common parameter missing name",
			in: []map[string]any{
				{
					"type":        "string",
					"description": "this is a param for string",
				},
			},
			err: "unable to parse as \"string\": Key: 'CommonParameter.Name' Error:Field validation for 'Name' failed on the 'required' tag",
		},
		{
			name: "common parameter missing type",
			in: []map[string]any{
				{
					"name":        "string",
					"description": "this is a param for string",
				},
			},
			err: "parameter is missing 'type' field",
		},
		{
			name: "common parameter with non-string type",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        123,
					"description": "this is a param with a numeric type",
				},
			},
			err: "parameter 'type' field must be a string",
		},
		{
			name: "common parameter missing description",
			in: []map[string]any{
				{
					"name": "my_string",
					"type": "string",
				},
			},
			err: "unable to parse as \"string\": Key: 'CommonParameter.Desc' Error:Field validation for 'Desc' failed on the 'required' tag",
		},
		{
			name: "array parameter missing items",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
				},
			},
			err: "unable to parse as \"array\": unable to parse 'items' field: error parsing parameters: nothing to unmarshal",
		},
		{
			name: "array parameter missing items' name",
			in: []map[string]any{
				{
					"name":        "my_array",
					"type":        "array",
					"description": "this param is an array of strings",
					"items": map[string]string{
						"type":        "string",
						"description": "string item",
					},
				},
			},
			err: "unable to parse as \"array\": unable to parse 'items' field: unable to parse as \"string\": Key: 'CommonParameter.Name' Error:Field validation for 'Name' failed on the 'required' tag",
		},
		// --- MODIFIED MAP PARAMETER TEST ---
		{
			name: "map with invalid valueType",
			in: []map[string]any{
				{
					"name":        "my_map",
					"type":        "map",
					"description": "this param is a map",
					"valueType":   "not-a-real-type",
				},
			},
			err: "unsupported valueType \"not-a-real-type\" for map parameter",
		},
		{
			name: "both secure and authServices",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param",
					"secure":      true,
					"authServices": []map[string]any{
						{"name": "service_one"},
					},
				},
			},
			err: "parameter \"my_string\" cannot have both 'secure' set to true and 'authServices' specified",
		},
		{
			name: "both secure and default",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param",
					"secure":      true,
					"default":     "def_val",
				},
			},
			err: "parameter \"my_string\" cannot have both 'secure' set to true and 'default' specified",
		},
		{
			name: "both secure and required false",
			in: []map[string]any{
				{
					"name":        "my_string",
					"type":        "string",
					"description": "this param",
					"secure":      true,
					"required":    false,
				},
			},
			err: "parameter \"my_string\" cannot have both 'secure' set to true and 'required' set to false",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			var got parameters.Parameters
			// parse map to bytes
			data, err := yaml.Marshal(tc.in)
			if err != nil {
				t.Fatalf("unable to marshal input to yaml: %s", err)
			}
			// parse bytes to object
			err = yaml.UnmarshalContext(ctx, data, &got)
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()

			if !strings.Contains(errStr, tc.err) {
				t.Fatalf("unexpected error: got %q, want to contain %q", errStr, tc.err)
			}
		})
	}
}

// ... (Remaining test functions do not involve parameter definitions and need no changes)

func TestConvertArrayParamToString(t *testing.T) {

	tcs := []struct {
		name string
		in   []any
		want string
	}{
		{
			in: []any{
				"id",
				"name",
				"location",
			},
			want: "id, name, location",
		},
		{
			in: []any{
				"id",
			},
			want: "id",
		},
		{
			in: []any{
				"id",
				"5",
				"false",
			},
			want: "id, 5, false",
		},
		{
			in:   []any{},
			want: "",
		},
		{
			in:   []any{},
			want: "",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := parameters.ConvertArrayParamToString(tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect array param conversion: diff %v", diff)
			}
		})
	}
}

func TestFailConvertArrayParamToString(t *testing.T) {
	tcs := []struct {
		name string
		in   []any
		err  string
	}{
		{
			in:  []any{5, 10, 15},
			err: "templateParameter only supports string arrays",
		},
		{
			in:  []any{"id", "name", 15},
			err: "templateParameter only supports string arrays",
		},
		{
			in:  []any{false},
			err: "templateParameter only supports string arrays",
		},
		{
			in:  []any{10, true},
			err: "templateParameter only supports string arrays",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parameters.ConvertArrayParamToString(tc.in)
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

func TestGetParams(t *testing.T) {
	tcs := []struct {
		name   string
		in     map[string]any
		params parameters.Parameters
		want   parameters.ParamValues
	}{
		{
			name: "parameters to include and exclude",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string_inc", "this should be included"),
				parameters.NewStringParameter("my_string_inc2", "this should be included"),
			},
			in: map[string]any{
				"my_string_inc":  "hello world A",
				"my_string_inc2": "hello world B",
				"my_string_exc":  "hello world C",
			},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_string_inc", Value: "hello world A"},
				parameters.ParamValue{Name: "my_string_inc2", Value: "hello world B"},
			},
		},
		{
			name: "include all",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string_inc", "this should be included"),
			},
			in: map[string]any{
				"my_string_inc": "hello world A",
			},
			want: parameters.ParamValues{
				parameters.ParamValue{Name: "my_string_inc", Value: "hello world A"},
			},
		},
		{
			name:   "exclude all",
			params: parameters.Parameters{},
			in: map[string]any{
				"my_string_exc":  "hello world A",
				"my_string_exc2": "hello world B",
			},
			want: parameters.ParamValues{},
		},
		{
			name:   "empty",
			params: parameters.Parameters{},
			in:     map[string]any{},
			want:   parameters.ParamValues{},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := parameters.GetParams(tc.params, tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect get params: diff %v", diff)
			}
		})
	}
}

func TestFailGetParams(t *testing.T) {

	tcs := []struct {
		name   string
		params parameters.Parameters
		in     map[string]any
		err    string
	}{
		{
			name:   "missing the only parameter",
			params: parameters.Parameters{parameters.NewStringParameter("my_string", "this was missing")},
			in:     map[string]any{},
			err:    "missing parameter my_string",
		},
		{
			name: "missing one parameter of multiple",
			params: parameters.Parameters{
				parameters.NewStringParameter("my_string_inc", "this should be included"),
				parameters.NewStringParameter("my_string_exc", "this was missing"),
			},
			in: map[string]any{
				"my_string_inc": "hello world A",
			},
			err: "missing parameter my_string_exc",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parameters.GetParams(tc.params, tc.in)
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

func TestResolveTemplateParameters(t *testing.T) {
	tcs := []struct {
		name           string
		templateParams parameters.Parameters
		statement      string
		in             map[string]any
		want           string
	}{
		{
			name: "single template parameter",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{.tableName}}",
			in: map[string]any{
				"tableName": "hotels",
			},
			want: "SELECT * FROM hotels",
		},
		{
			name: "multiple template parameters",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
				parameters.NewStringParameter("columnName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{.tableName}} WHERE {{.columnName}} = 'Hilton'",
			in: map[string]any{
				"tableName":  "hotels",
				"columnName": "name",
			},
			want: "SELECT * FROM hotels WHERE name = 'Hilton'",
		},
		{
			name: "standard and template parameter",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
				parameters.NewStringParameter("hotelName", "this is a string parameter"),
			},
			statement: "SELECT * FROM {{.tableName}} WHERE name = $1",
			in: map[string]any{
				"tableName": "hotels",
				"hotelName": "name",
			},
			want: "SELECT * FROM hotels WHERE name = $1",
		},
		{
			name: "standard parameter",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("hotelName", "this is a string parameter"),
			},
			statement: "SELECT * FROM hotels WHERE name = $1",
			in: map[string]any{
				"hotelName": "hotels",
			},
			want: "SELECT * FROM hotels WHERE name = $1",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := parameters.ResolveTemplateParams(tc.templateParams, tc.statement, tc.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect resolved template params: diff %v", diff)
			}
		})
	}
}

func TestFailResolveTemplateParameters(t *testing.T) {
	tcs := []struct {
		name           string
		templateParams parameters.Parameters
		statement      string
		in             map[string]any
		err            string
	}{
		{
			name: "wrong param name",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{.missingParam}}",
			in:        map[string]any{},
			err:       "error getting template params missing parameter tableName",
		},
		{
			name: "incomplete param template",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{.tableName",
			in: map[string]any{
				"tableName": "hotels",
			},
			err: "error creating go template template: statement:1: unclosed action",
		},
		{
			name: "undefined function",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{json .tableName}}",
			in: map[string]any{
				"tableName": "hotels",
			},
			err: "error creating go template template: statement:1: function \"json\" not defined",
		},
		{
			name: "undefined method",
			templateParams: parameters.Parameters{
				parameters.NewStringParameter("tableName", "this is a string template parameter"),
			},
			statement: "SELECT * FROM {{.tableName .wrong}}",
			in: map[string]any{
				"tableName": "hotels",
			},
			err: "error executing go template template: statement:1:16: executing \"statement\" at <.tableName>: tableName is not a method but has arguments",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parameters.ResolveTemplateParams(tc.templateParams, tc.statement, tc.in)
			errStr := err.Error()
			if errStr != tc.err {
				t.Fatalf("unexpected error: got %q, want %q", errStr, tc.err)
			}
		})
	}
}

func TestCheckParamRequired(t *testing.T) {
	tcs := []struct {
		name     string
		required bool
		defaultV any
		want     bool
	}{
		{
			name:     "required and no default",
			required: true,
			defaultV: nil,
			want:     true,
		},
		{
			name:     "required and default",
			required: true,
			defaultV: "foo",
			want:     false,
		},
		{
			name:     "not required and no default",
			required: false,
			defaultV: nil,
			want:     false,
		},
		{
			name:     "not required and default",
			required: false,
			defaultV: "foo",
			want:     false,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got := parameters.CheckParamRequired(tc.required, tc.defaultV)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProcessParametersValidation(t *testing.T) {
	tcs := []struct {
		name           string
		templateParams parameters.Parameters
		params         parameters.Parameters
		wantErr        bool
		errStr         string
	}{
		{
			name:           "valid - only secure",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:   "p1",
						Type:   parameters.TypeString,
						Desc:   "desc",
						Secure: true,
					},
				},
			},
			wantErr: false,
		},
		{
			name:           "valid - only authServices",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name: "p1",
						Type: parameters.TypeString,
						Desc: "desc",
						AuthServices: []parameters.ParamAuthService{
							{Name: "auth1"},
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name:           "invalid - both secure and authServices",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:   "p1",
						Type:   parameters.TypeString,
						Desc:   "desc",
						Secure: true,
						AuthServices: []parameters.ParamAuthService{
							{Name: "auth1"},
						},
					},
				},
			},
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'authServices' specified`,
		},
		{
			name: "invalid - both secure and authServices in templateParams",
			templateParams: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:   "p1",
						Type:   parameters.TypeString,
						Desc:   "desc",
						Secure: true,
						AuthServices: []parameters.ParamAuthService{
							{Name: "auth1"},
						},
					},
				},
			},
			params:  nil,
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'authServices' specified`,
		},
		{
			name:           "valid - secure with required true",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:     "p1",
						Type:     parameters.TypeString,
						Desc:     "desc",
						Secure:   true,
						Required: ptr(true),
					},
				},
			},
			wantErr: false,
		},
		{
			name:           "invalid - both secure and default",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:   "p1",
						Type:   parameters.TypeString,
						Desc:   "desc",
						Secure: true,
					},
					Default: ptr("def"),
				},
			},
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'default' specified`,
		},
		{
			name: "invalid - both secure and default in templateParams",
			templateParams: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:   "p1",
						Type:   parameters.TypeString,
						Desc:   "desc",
						Secure: true,
					},
					Default: ptr("def"),
				},
			},
			params:  nil,
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'default' specified`,
		},
		{
			name:           "invalid - both secure and required false",
			templateParams: nil,
			params: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:     "p1",
						Type:     parameters.TypeString,
						Desc:     "desc",
						Secure:   true,
						Required: ptr(false),
					},
				},
			},
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'required' set to false`,
		},
		{
			name: "invalid - both secure and required false in templateParams",
			templateParams: parameters.Parameters{
				&parameters.StringParameter{
					CommonParameter: parameters.CommonParameter{
						Name:     "p1",
						Type:     parameters.TypeString,
						Desc:     "desc",
						Secure:   true,
						Required: ptr(false),
					},
				},
			},
			params:  nil,
			wantErr: true,
			errStr:  `parameter "p1" cannot have both 'secure' set to true and 'required' set to false`,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parameters.ProcessParameters(tc.templateParams, tc.params)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ProcessParameters() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && err != nil && !strings.Contains(err.Error(), tc.errStr) {
				t.Fatalf("ProcessParameters() error = %v, want error containing %q", err, tc.errStr)
			}
		})
	}
}

func ptr[T any](v T) *T {
	return &v
}

func TestParamValueRedaction(t *testing.T) {
	const secret = "super-secret-api-key-98765"
	pub := parameters.ParamValue{Name: "public_arg", Value: "visible-val"}
	sec := parameters.ParamValue{Name: "api_key", Value: secret, Secure: true}

	t.Run("non-secure formatting", func(t *testing.T) {
		if got := pub.String(); got != "{public_arg visible-val}" {
			t.Errorf("String() = %q, want %q", got, "{public_arg visible-val}")
		}
		for _, verb := range []string{"%s", "%v", "%+v"} {
			if got := fmt.Sprintf(verb, pub); got != "{public_arg visible-val}" {
				t.Errorf("%s = %q, want %q", verb, got, "{public_arg visible-val}")
			}
		}
		if got := fmt.Sprintf("%#v", pub); got != `parameters.ParamValue{Name:"public_arg", Value:"visible-val", Secure:false}` {
			t.Errorf("%%#v = %q", got)
		}
	})

	t.Run("secure formatting redacts secret across verbs", func(t *testing.T) {
		for _, verb := range []string{"%s", "%v", "%+v"} {
			got := fmt.Sprintf(verb, sec)
			if got != "{api_key [REDACTED]}" {
				t.Errorf("%s = %q, want %q", verb, got, "{api_key [REDACTED]}")
			}
			if strings.Contains(got, secret) {
				t.Errorf("%s leaked secret: %q", verb, got)
			}
		}
		gotGo := fmt.Sprintf("%#v", sec)
		wantGo := `parameters.ParamValue{Name:"api_key", Value:"[REDACTED]", Secure:true}`
		if gotGo != wantGo {
			t.Errorf("%%#v = %q, want %q", gotGo, wantGo)
		}
		if strings.Contains(gotGo, secret) {
			t.Errorf("%%#v leaked secret: %q", gotGo)
		}
	})

	t.Run("ParamValues slice formatting and LogValue", func(t *testing.T) {
		params := parameters.ParamValues{pub, sec}
		for _, verb := range []string{"invocation params: %s", "invocation params: %v", "invocation params: %+v"} {
			got := fmt.Sprintf(verb, params)
			if !strings.Contains(got, "{public_arg visible-val}") || !strings.Contains(got, "{api_key [REDACTED]}") {
				t.Errorf("%s = %q, expected both public and redacted values", verb, got)
			}
			if strings.Contains(got, secret) {
				t.Errorf("%s leaked secret: %q", verb, got)
			}
		}
		gotGo := fmt.Sprintf("%#v", params)
		if !strings.Contains(gotGo, "[REDACTED]") || strings.Contains(gotGo, secret) {
			t.Errorf("%%#v = %q, expected [REDACTED] and no secret", gotGo)
		}

		// Verify slog LogValue redaction for both ParamValue and ParamValues.
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		logger.Info("single param", "param", sec)
		logger.Info("param slice", "params", params)
		logged := logBuf.String()
		if !strings.Contains(logged, "[REDACTED]") {
			t.Errorf("slog output missing [REDACTED]: %s", logged)
		}
		if strings.Contains(logged, secret) {
			t.Errorf("slog output leaked secret: %s", logged)
		}
	})

	t.Run("ParseParams sets Secure and propagates via valueFromParam", func(t *testing.T) {
		ps := parameters.Parameters{
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "copied_before",
					Type:           parameters.TypeString,
					Desc:           "copied before source",
					ValueFromParam: "api_key",
				},
			},
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:   "api_key",
					Type:   parameters.TypeString,
					Desc:   "secure key",
					Secure: true,
				},
			},
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "copied_after",
					Type:           parameters.TypeString,
					Desc:           "copied after source",
					ValueFromParam: "api_key",
				},
			},
			parameters.NewStringParameter("public_arg", "public param"),
		}
		got, err := parameters.ParseParams(ps, map[string]any{
			"api_key":    secret,
			"public_arg": "visible-val",
		}, nil)
		if err != nil {
			t.Fatalf("ParseParams() unexpected error: %v", err)
		}
		for _, pv := range got {
			if pv.Name == "public_arg" {
				if pv.Secure {
					t.Errorf("public_arg should not be Secure")
				}
				continue
			}
			if !pv.Secure {
				t.Errorf("%s should be Secure=true", pv.Name)
			}
			if pv.Value != secret {
				t.Errorf("%s should retain actual Value for tool execution", pv.Name)
			}
		}
		formatted := fmt.Sprintf("invocation params: %s", got)
		if strings.Contains(formatted, secret) {
			t.Fatalf("formatted params leaked secret: %s", formatted)
		}
		if !strings.Contains(formatted, "{copied_before [REDACTED]}") ||
			!strings.Contains(formatted, "{api_key [REDACTED]}") ||
			!strings.Contains(formatted, "{copied_after [REDACTED]}") ||
			!strings.Contains(formatted, "{public_arg visible-val}") {
			t.Fatalf("unexpected formatted params: %s", formatted)
		}
	})

	t.Run("GetParams preserves Secure", func(t *testing.T) {
		ps := parameters.Parameters{
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:   "api_key",
					Type:   parameters.TypeString,
					Desc:   "secure key",
					Secure: true,
				},
			},
			parameters.NewStringParameter("public_arg", "public param"),
		}
		got, err := parameters.GetParams(ps, map[string]any{
			"api_key":    secret,
			"public_arg": "visible-val",
		})
		if err != nil {
			t.Fatalf("GetParams() unexpected error: %v", err)
		}
		if !got[0].Secure || got[1].Secure {
			t.Fatalf("GetParams() Secure flags = [%v, %v], want [true, false]", got[0].Secure, got[1].Secure)
		}
		formatted := fmt.Sprintf("%s", got)
		if strings.Contains(formatted, secret) || !strings.Contains(formatted, "{api_key [REDACTED]}") {
			t.Fatalf("GetParams() formatted = %q, expected redacted secret", formatted)
		}
	})
}

func TestSecureParametersNeverLeakSecretsInErrors(t *testing.T) {
	intMin := 10
	intMax := 20
	floatMin := 10.5
	floatMax := 20.5

	tcs := []struct {
		name   string
		param  parameters.Parameter
		val    any
		secret string
	}{
		{
			name: "string type mismatch",
			param: &parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "s", Type: parameters.TypeString, Desc: "d", Secure: true},
			},
			val:    987654321,
			secret: "987654321",
		},
		{
			name: "string not allowed",
			param: &parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "s", Type: parameters.TypeString, Desc: "d", Secure: true, AllowedValues: []any{"good"}},
			},
			val:    "secret-not-allowed",
			secret: "secret-not-allowed",
		},
		{
			name: "string excluded",
			param: &parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "s", Type: parameters.TypeString, Desc: "d", Secure: true, ExcludedValues: []any{"secret-excluded"}},
			},
			val:    "secret-excluded",
			secret: "secret-excluded",
		},
		{
			name: "string escape error",
			param: &parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "s", Type: parameters.TypeString, Desc: "d", Secure: true},
				Escape:          ptr("backticks"),
			},
			val:    "sec`ret-escape",
			secret: "sec`ret-escape",
		},
		{
			name: "int type mismatch string",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true},
			},
			val:    "secret-not-an-int",
			secret: "secret-not-an-int",
		},
		{
			name: "int json.Number hex",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true},
			},
			val:    json.Number("0xdeadbeef"),
			secret: "0xdeadbeef",
		},
		{
			name: "int json.Number exponent",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true},
			},
			val:    json.Number("1.5e99"),
			secret: "1.5e99",
		},
		{
			name: "int not allowed",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true, AllowedValues: []any{1}},
			},
			val:    987654,
			secret: "987654",
		},
		{
			name: "int excluded",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true, ExcludedValues: []any{987654}},
			},
			val:    987654,
			secret: "987654",
		},
		{
			name: "int under minValue",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true},
				MinValue:        &intMin,
			},
			val:    -987654,
			secret: "-987654",
		},
		{
			name: "int above maxValue",
			param: &parameters.IntParameter{
				CommonParameter: parameters.CommonParameter{Name: "i", Type: parameters.TypeInt, Desc: "d", Secure: true},
				MaxValue:        &intMax,
			},
			val:    987654,
			secret: "987654",
		},
		{
			name: "float type mismatch",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true},
			},
			val:    "secret-not-a-float",
			secret: "secret-not-a-float",
		},
		{
			name: "float json.Number invalid",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true},
			},
			val:    json.Number("0x123secret"),
			secret: "0x123secret",
		},
		{
			name: "float not allowed",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true, AllowedValues: []any{1.5}},
			},
			val:    98.765,
			secret: "98.765",
		},
		{
			name: "float excluded",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true, ExcludedValues: []any{98.765}},
			},
			val:    98.765,
			secret: "98.765",
		},
		{
			name: "float under minValue",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true},
				MinValue:        &floatMin,
			},
			val:    -98.765,
			secret: "-98.765",
		},
		{
			name: "float above maxValue",
			param: &parameters.FloatParameter{
				CommonParameter: parameters.CommonParameter{Name: "f", Type: parameters.TypeFloat, Desc: "d", Secure: true},
				MaxValue:        &floatMax,
			},
			val:    98.765,
			secret: "98.765",
		},
		{
			name: "bool type mismatch",
			param: &parameters.BooleanParameter{
				CommonParameter: parameters.CommonParameter{Name: "b", Type: parameters.TypeBool, Desc: "d", Secure: true},
			},
			val:    "secret-not-a-bool",
			secret: "secret-not-a-bool",
		},
		{
			name: "bool not allowed",
			param: &parameters.BooleanParameter{
				CommonParameter: parameters.CommonParameter{Name: "b", Type: parameters.TypeBool, Desc: "d", Secure: true, AllowedValues: []any{false}},
			},
			val:    true,
			secret: "true",
		},
		{
			name: "bool excluded",
			param: &parameters.BooleanParameter{
				CommonParameter: parameters.CommonParameter{Name: "b", Type: parameters.TypeBool, Desc: "d", Secure: true, ExcludedValues: []any{false}},
			},
			val:    false,
			secret: "false",
		},
		{
			name: "array type mismatch",
			param: &parameters.ArrayParameter{
				CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeArray, Desc: "d", Secure: true},
				Items:           parameters.NewStringParameter("item", "d"),
			},
			val:    "secret-not-an-array",
			secret: "secret-not-an-array",
		},
		{
			name: "array not allowed",
			param: &parameters.ArrayParameter{
				CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeArray, Desc: "d", Secure: true, AllowedValues: []any{[]any{"ok"}}},
				Items:           parameters.NewStringParameter("item", "d"),
			},
			val:    []any{"secret-elem"},
			secret: "secret-elem",
		},
		{
			name: "array excluded",
			param: &parameters.ArrayParameter{
				CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeArray, Desc: "d", Secure: true, ExcludedValues: []any{[]any{"secret-elem"}}},
				Items:           parameters.NewStringParameter("item", "d"),
			},
			val:    []any{"secret-elem"},
			secret: "secret-elem",
		},
		{
			name: "array item type mismatch",
			param: &parameters.ArrayParameter{
				CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeArray, Desc: "d", Secure: true},
				Items:           parameters.NewIntParameter("item", "d"),
			},
			val:    []any{"secret-bad-elem"},
			secret: "secret-bad-elem",
		},
		{
			name: "array item allowedValues failure",
			param: &parameters.ArrayParameter{
				CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeArray, Desc: "d", Secure: true},
				Items:           parameters.NewStringParameter("item", "d", parameters.WithStringAllowedValues([]any{"only-this"})),
			},
			val:    []any{"secret-bad-elem"},
			secret: "secret-bad-elem",
		},
		{
			name: "map type mismatch",
			param: &parameters.MapParameter{
				CommonParameter: parameters.CommonParameter{Name: "m", Type: parameters.TypeMap, Desc: "d", Secure: true},
				ValueType:       parameters.TypeString,
			},
			val:    "secret-not-a-map",
			secret: "secret-not-a-map",
		},
		{
			name: "map not allowed",
			param: &parameters.MapParameter{
				CommonParameter: parameters.CommonParameter{Name: "m", Type: parameters.TypeMap, Desc: "d", Secure: true, AllowedValues: []any{map[string]any{"k": "ok"}}},
				ValueType:       parameters.TypeString,
			},
			val:    map[string]any{"secret-key": "secret-val"},
			secret: "secret-val",
		},
		{
			name: "map excluded",
			param: &parameters.MapParameter{
				CommonParameter: parameters.CommonParameter{Name: "m", Type: parameters.TypeMap, Desc: "d", Secure: true, ExcludedValues: []any{map[string]any{"secret-key": "secret-val"}}},
				ValueType:       parameters.TypeString,
			},
			val:    map[string]any{"secret-key": "secret-val"},
			secret: "secret-val",
		},
		{
			name: "map generic ConvertNumbers failure",
			param: &parameters.MapParameter{
				CommonParameter: parameters.CommonParameter{Name: "m", Type: parameters.TypeMap, Desc: "d", Secure: true},
			},
			val:    map[string]any{"secret-key": json.Number("secret-bad-number")},
			secret: "secret-bad-number",
		},
		{
			name: "map typed value mismatch does not leak key or value",
			param: &parameters.MapParameter{
				CommonParameter: parameters.CommonParameter{Name: "m", Type: parameters.TypeMap, Desc: "d", Secure: true},
				ValueType:       parameters.TypeInt,
			},
			val:    map[string]any{"secret-map-key": "secret-map-val"},
			secret: "secret-map-val",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// Direct Parse()
			_, err := tc.param.Parse(tc.val)
			if err == nil {
				t.Fatalf("Parse() expected error, got nil")
			}
			var secErr *parameters.SecureParamError
			if !errors.As(err, &secErr) {
				t.Fatalf("Parse() error type = %T (%v), want *parameters.SecureParamError", err, err)
			}
			if strings.Contains(err.Error(), tc.secret) {
				t.Fatalf("Parse() error leaked secret %q: %q", tc.secret, err.Error())
			}
			if tc.name == "map typed value mismatch does not leak key or value" && strings.Contains(err.Error(), "secret-map-key") {
				t.Fatalf("Parse() error leaked map key: %q", err.Error())
			}
			if tc.name == "map not allowed" && strings.Contains(err.Error(), "secret-key") {
				t.Fatalf("Parse() error leaked map key: %q", err.Error())
			}

			// ParseParams()
			_, err = parameters.ParseParams(parameters.Parameters{tc.param}, map[string]any{tc.param.GetName(): tc.val}, nil)
			if err == nil {
				t.Fatalf("ParseParams() expected error, got nil")
			}
			var secErr2 *parameters.SecureParamError
			if !errors.As(err, &secErr2) {
				t.Fatalf("ParseParams() error type = %T (%v), want *parameters.SecureParamError", err, err)
			}
			if strings.Contains(err.Error(), tc.secret) {
				t.Fatalf("ParseParams() error leaked secret %q: %q", tc.secret, err.Error())
			}
		})
	}

	t.Run("ParseParams missing/nil required secure param returns SecureParamError", func(t *testing.T) {
		p := &parameters.StringParameter{
			CommonParameter: parameters.CommonParameter{Name: "api_key", Type: parameters.TypeString, Desc: "d", Secure: true},
		}
		for _, data := range []map[string]any{{}, {"api_key": nil}} {
			_, err := parameters.ParseParams(parameters.Parameters{p}, data, nil)
			var secErr *parameters.SecureParamError
			if !errors.As(err, &secErr) {
				t.Fatalf("ParseParams(%v) error = %T (%v), want *SecureParamError", data, err, err)
			}
			if !strings.Contains(err.Error(), "value is required") {
				t.Fatalf("ParseParams(%v) error = %q, want 'value is required'", data, err.Error())
			}
		}
	})

	t.Run("ParseParams valueFromParam failure from secure source returns SecureParamError without leak", func(t *testing.T) {
		const secret = "secret-copied-value"
		ps := parameters.Parameters{
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "src_secret", Type: parameters.TypeString, Desc: "d", Secure: true},
			},
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "dst_copy",
					Type:           parameters.TypeString,
					Desc:           "d",
					ValueFromParam: "src_secret",
					AllowedValues:  []any{"only-allowed"},
				},
			},
		}
		_, err := parameters.ParseParams(ps, map[string]any{"src_secret": secret}, nil)
		var secErr *parameters.SecureParamError
		if !errors.As(err, &secErr) {
			t.Fatalf("ParseParams() error = %T (%v), want *SecureParamError", err, err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("ParseParams() leaked secret in valueFromParam failure: %q", err.Error())
		}
	})

	t.Run("ParseParams required valueFromParam with missing secure source returns SecureParamError", func(t *testing.T) {
		notRequired := false
		ps := parameters.Parameters{
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{Name: "src_secret", Type: parameters.TypeString, Desc: "d", Required: &notRequired, Secure: true},
			},
			&parameters.StringParameter{
				CommonParameter: parameters.CommonParameter{
					Name:           "dst_copy",
					Type:           parameters.TypeString,
					Desc:           "d",
					ValueFromParam: "src_secret",
				},
			},
		}
		_, err := parameters.ParseParams(ps, map[string]any{}, nil)
		var secErr *parameters.SecureParamError
		if !errors.As(err, &secErr) {
			t.Fatalf("ParseParams() error = %T (%v), want *SecureParamError", err, err)
		}
		if !strings.Contains(err.Error(), "value is required") {
			t.Fatalf("ParseParams() error = %q, want 'value is required'", err.Error())
		}
	})
}

func TestAuthAndTransitiveParamRedaction(t *testing.T) {
	authSvc := []parameters.ParamAuthService{{Name: "oidc", Field: "sub"}}

	t.Run("authServices parameter values are marked Secure and redacted", func(t *testing.T) {
		const secretClaim = "secret-tenant-sub-999"
		ps := parameters.Parameters{
			parameters.NewStringParameter("tenant_id", "d", parameters.WithStringAuth(authSvc)),
			parameters.NewStringParameter("visible", "d"),
		}
		got, err := parameters.ParseParams(
			ps,
			map[string]any{"visible": "public-ok"},
			map[string]map[string]any{"oidc": {"sub": secretClaim}},
		)
		if err != nil {
			t.Fatalf("ParseParams() unexpected error: %v", err)
		}
		if formatted := fmt.Sprintf("%s", got); strings.Contains(formatted, secretClaim) || !strings.Contains(formatted, "[REDACTED]") || !strings.Contains(formatted, "public-ok") {
			t.Fatalf("unexpected formatted ParamValues: %s", formatted)
		}
	})

	t.Run("authServices parse failure returns 401 ClientServerError without leaking claim", func(t *testing.T) {
		const secretClaim = "secret-disallowed-claim-777"
		tcs := []struct {
			name   string
			params parameters.Parameters
			claim  any
		}{
			{
				name: "type mismatch",
				params: parameters.Parameters{
					parameters.NewIntParameter("tenant_num", "d", parameters.WithIntAuth(authSvc)),
				},
				claim: secretClaim,
			},
			{
				name: "disallowed value",
				params: parameters.Parameters{
					parameters.NewStringParameter("tenant_id", "d", parameters.WithStringAuth(authSvc), parameters.WithStringAllowedValues([]any{"tenant-a"})),
				},
				claim: secretClaim,
			},
			{
				name: "array element type mismatch",
				params: parameters.Parameters{
					parameters.NewArrayParameter("tenant_ids", "d", parameters.NewIntParameter("item", "d"), parameters.WithArrayAuth(authSvc)),
				},
				claim: []any{secretClaim},
			},
			{
				name: "map value type mismatch",
				params: parameters.Parameters{
					parameters.NewMapParameter("tenant_meta", "d", parameters.TypeInt, parameters.WithMapAuth(authSvc)),
				},
				claim: map[string]any{secretClaim: "bad"},
			},
			{
				name: "valueFromParam copy from authServices",
				params: parameters.Parameters{
					parameters.NewStringParameter("tenant_id", "d", parameters.WithStringAuth(authSvc)),
					&parameters.StringParameter{
						CommonParameter: parameters.CommonParameter{
							Name:           "tenant_copy",
							Type:           parameters.TypeString,
							Desc:           "d",
							ValueFromParam: "tenant_id",
							AllowedValues:  []any{"tenant-a"},
						},
					},
				},
				claim: secretClaim,
			},
		}
		for _, tc := range tcs {
			t.Run(tc.name, func(t *testing.T) {
				_, err := parameters.ParseParams(tc.params, map[string]any{}, map[string]map[string]any{"oidc": {"sub": tc.claim}})
				if err == nil {
					t.Fatalf("ParseParams() expected error, got nil")
				}
				var csErr *util.ClientServerError
				if !errors.As(err, &csErr) || csErr.Code != http.StatusUnauthorized {
					t.Fatalf("ParseParams() error = %T (%v), want 401 *util.ClientServerError", err, err)
				}
				if strings.Contains(err.Error(), secretClaim) {
					t.Fatalf("ParseParams() leaked secret claim %q: %q", secretClaim, err.Error())
				}
			})
		}
	})

	t.Run("transitive valueFromParam sensitivity handles reverse order, cycles, and precedence", func(t *testing.T) {
		// Reverse-declared chains (leaf before mid before root) plus a plain
		// source that takes precedence over authServices when valueFromParam is set.
		ps := parameters.Parameters{
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "leaf_copy", Type: parameters.TypeString, Desc: "d", ValueFromParam: "mid_copy"}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "mid_copy", Type: parameters.TypeString, Desc: "d", ValueFromParam: "root_secret"}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "root_secret", Type: parameters.TypeString, Desc: "d", Secure: true}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "auth_leaf", Type: parameters.TypeString, Desc: "d", ValueFromParam: "auth_mid"}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "auth_mid", Type: parameters.TypeString, Desc: "d", ValueFromParam: "auth_root"}},
			parameters.NewStringParameter("auth_root", "d", parameters.WithStringAuth(authSvc)),
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "plain_override", Type: parameters.TypeString, Desc: "d", ValueFromParam: "plain", AuthServices: authSvc}},
			parameters.NewStringParameter("plain", "d"),
		}
		wantSensitive := map[string]bool{
			"leaf_copy": true, "mid_copy": true, "root_secret": true,
			"auth_leaf": true, "auth_mid": true, "auth_root": true,
			"plain_override": false, "plain": false,
		}
		for _, p := range ps {
			if got := parameters.IsSensitiveParam(ps, p); got != wantSensitive[p.GetName()] {
				t.Errorf("IsSensitiveParam(%q) = %v, want %v", p.GetName(), got, wantSensitive[p.GetName()])
			}
		}

		// Cycles must terminate cleanly without hanging.
		cyclic := parameters.Parameters{
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "a", Type: parameters.TypeString, Desc: "d", ValueFromParam: "b"}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "b", Type: parameters.TypeString, Desc: "d", ValueFromParam: "a"}},
		}
		if parameters.IsSensitiveParam(cyclic, cyclic[0]) {
			t.Errorf("cyclic non-sensitive params reported sensitive = true")
		}

		gotGet, err := parameters.GetParams(ps, map[string]any{
			"root_secret": "s1", "mid_copy": "s1", "leaf_copy": "s1",
			"auth_root": "s2", "auth_mid": "s2", "auth_leaf": "s2",
			"plain_override": "ok", "plain": "ok",
		})
		if err != nil {
			t.Fatalf("GetParams() unexpected error: %v", err)
		}
		for _, pv := range gotGet {
			if pv.Secure != wantSensitive[pv.Name] {
				t.Errorf("GetParams() %q Secure = %v, want %v", pv.Name, pv.Secure, wantSensitive[pv.Name])
			}
		}

		// 1-hop ParseParams propagates Secure for both secure and authServices sources.
		oneHop := parameters.Parameters{
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "root_secret", Type: parameters.TypeString, Desc: "d", Secure: true}},
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "copy_secret", Type: parameters.TypeString, Desc: "d", ValueFromParam: "root_secret"}},
			parameters.NewStringParameter("auth_root", "d", parameters.WithStringAuth(authSvc)),
			&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "copy_auth", Type: parameters.TypeString, Desc: "d", ValueFromParam: "auth_root"}},
			parameters.NewStringParameter("plain", "d"),
		}
		gotParse, err := parameters.ParseParams(
			oneHop,
			map[string]any{"root_secret": "s1", "plain": "ok"},
			map[string]map[string]any{"oidc": {"sub": "s2"}},
		)
		if err != nil {
			t.Fatalf("ParseParams() unexpected error: %v", err)
		}
		for _, pv := range gotParse {
			want := pv.Name != "plain"
			if pv.Secure != want {
				t.Errorf("ParseParams() %q Secure = %v, want %v", pv.Name, pv.Secure, want)
			}
		}
	})
}

// mockEmbeddingModel records the strings it is asked to embed and returns one
// single-value vector per string.
type mockEmbeddingModel struct {
	embeddingmodels.EmbeddingModel
	got []string
}

func (m *mockEmbeddingModel) EmbedParameters(_ context.Context, in []string) ([][]float32, error) {
	m.got = append(m.got, in...)
	out := make([][]float32, len(in))
	for i, s := range in {
		out[i] = []float32{float32(len(s))}
	}
	return out, nil
}

type mockPrimitiveManager struct {
	model embeddingmodels.EmbeddingModel
}

func (m mockPrimitiveManager) GetEmbeddingModel(string) (embeddingmodels.EmbeddingModel, bool) {
	return m.model, true
}

func TestEmbedParams(t *testing.T) {
	notRequired := false
	ps := parameters.Parameters{
		parameters.NewStringParameter("content", "d", parameters.WithStringRequired(false)),
		&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "content_vector", Type: parameters.TypeString, Desc: "d", ValueFromParam: "content", EmbeddedBy: "my-model", Required: &notRequired}},
		&parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "query", Type: parameters.TypeString, Desc: "d", EmbeddedBy: "my-model"}},
	}
	tcs := []struct {
		name         string
		in           map[string]any
		want         parameters.ParamValues
		wantEmbedded []string
	}{
		{
			name: "embeds every string value",
			in:   map[string]any{"content": "hello", "query": "hi"},
			want: parameters.ParamValues{
				{Name: "content", Value: "hello"},
				{Name: "content_vector", Value: []float32{5}},
				{Name: "query", Value: []float32{2}},
			},
			wantEmbedded: []string{"hello", "hi"},
		},
		{
			name: "skips an optional parameter with no value",
			in:   map[string]any{"query": "hi"},
			want: parameters.ParamValues{
				{Name: "content", Value: nil},
				{Name: "content_vector", Value: nil},
				{Name: "query", Value: []float32{2}},
			},
			wantEmbedded: []string{"hi"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			values, err := parameters.ParseParams(ps, tc.in, nil)
			if err != nil {
				t.Fatalf("ParseParams() unexpected error: %v", err)
			}
			model := &mockEmbeddingModel{}
			got, err := parameters.EmbedParams(context.Background(), ps, values, mockPrimitiveManager{model: model}, nil)
			if err != nil {
				t.Fatalf("EmbedParams() unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("EmbedParams() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantEmbedded, model.got); diff != "" {
				t.Errorf("embedded strings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFailEmbedParams(t *testing.T) {
	tcs := []struct {
		name   string
		param  parameters.Parameter
		value  any
		errMsg string
	}{
		{
			name:   "non-string value",
			param:  &parameters.IntParameter{CommonParameter: parameters.CommonParameter{Name: "count", Type: parameters.TypeInt, Desc: "d", EmbeddedBy: "my-model"}},
			value:  3,
			errMsg: "non-string value (type: int)",
		},
		{
			name:   "required parameter with no value",
			param:  &parameters.StringParameter{CommonParameter: parameters.CommonParameter{Name: "query", Type: parameters.TypeString, Desc: "d", EmbeddedBy: "my-model"}},
			value:  nil,
			errMsg: "non-string value (type: <nil>)",
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			ps := parameters.Parameters{tc.param}
			values := parameters.ParamValues{{Name: tc.param.GetName(), Value: tc.value}}
			_, err := parameters.EmbedParams(context.Background(), ps, values, mockPrimitiveManager{model: &mockEmbeddingModel{}}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.errMsg) {
				t.Fatalf("EmbedParams() error = %v, want it to contain %q", err, tc.errMsg)
			}
		})
	}
}
