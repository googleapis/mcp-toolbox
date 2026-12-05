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

package qdrantquery

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlQdrantQuery(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	in := `
	kind: tool
	name: search_docs
	type: qdrant-query
	source: my-qdrant
	description: Search the docs.
	collection: docs
	vectorParameter: query
	using: dense
	limit: 5
	filter: '{"must": [{"key": "lang", "match": {"value": {{json .lang}}}}]}'
	parameters:
	  - name: query
	    type: string
	    description: The text to search for.
	    embeddedBy: gemini
	  - name: lang
	    type: string
	    description: The language code.
	`
	query := parameters.NewStringParameter("query", "The text to search for.")
	query.EmbeddedBy = "gemini"
	want := server.ToolConfigs{
		"search_docs": Config{
			ConfigBase:      tools.ConfigBase{Name: "search_docs", Description: "Search the docs.", AuthRequired: []string{}},
			Type:            resourceType,
			Source:          "my-qdrant",
			Collection:      "docs",
			VectorParameter: "query",
			Using:           "dense",
			Limit:           5,
			Filter:          `{"must": [{"key": "lang", "match": {"value": {{json .lang}}}}]}`,
			Parameters:      parameters.Parameters{query, parameters.NewStringParameter("lang", "The language code.")},
		},
	}
	_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(in))
	if err != nil {
		t.Fatalf("unable to unmarshal: %s", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("incorrect parse (-want +got):\n%s", diff)
	}
}

type fakeSource struct {
	sources.Source
	request map[string]any
}

func (f *fakeSource) QueryPoints(_ context.Context, _ string, request map[string]any) ([]any, error) {
	f.request = request
	return []any{}, nil
}

func TestInvokeBuildsRequest(t *testing.T) {
	vector := parameters.NewArrayParameter("vector", "v", parameters.NewFloatParameter("f", "f"))
	tool, err := Config{
		ConfigBase:      tools.ConfigBase{Name: "t", Description: "d"},
		Collection:      "docs",
		VectorParameter: "vector",
		Using:           "dense",
		Limit:           3,
		Filter:          `{"must": [{"key": "lang", "match": {"value": {{json .lang}}}}]}`,
		Parameters:      parameters.Parameters{vector, parameters.NewStringParameter("lang", "l")},
	}.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}

	src := &fakeSource{}
	params := parameters.ParamValues{{Name: "vector", Value: []any{0.5, 1.0}}, {Name: "lang", Value: `e"n`}}
	if _, tbErr := tool.Invoke(context.Background(), src, params, ""); tbErr != nil {
		t.Fatalf("unexpected error: %s", tbErr)
	}

	got, err := json.Marshal(src.request)
	if err != nil {
		t.Fatalf("unable to marshal request: %s", err)
	}
	want := `{"filter":{"must":[{"key":"lang","match":{"value":"e\"n"}}]},"limit":3,"query":[0.5,1],"using":"dense","with_payload":true}`
	if string(got) != want {
		t.Fatalf("got request %s, want %s", got, want)
	}
}

func TestInitializeErrors(t *testing.T) {
	vector := parameters.NewArrayParameter("vector", "v", parameters.NewFloatParameter("f", "f"))
	tcs := []struct {
		desc string
		cfg  Config
		err  string
	}{
		{desc: "negative limit", cfg: Config{Limit: -1}, err: "limit must not be negative"},
		{desc: "filter syntax", cfg: Config{Filter: `{"must": {{json .x}`}, err: "invalid filter"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			tc.cfg.ConfigBase = tools.ConfigBase{Name: "t", Description: "d"}
			tc.cfg.VectorParameter = "vector"
			tc.cfg.Parameters = parameters.Parameters{vector}
			_, err := tc.cfg.Initialize(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("got error %v, want it to contain %q", err, tc.err)
			}
		})
	}
}

func TestInvokeRejectsBadInput(t *testing.T) {
	tool, err := Config{
		ConfigBase:      tools.ConfigBase{Name: "t", Description: "d"},
		VectorParameter: "vector",
		Filter:          `{"must": [{"key": "lang", "match": {"value": {{.lang}}}}]}`,
		Parameters: parameters.Parameters{
			parameters.NewArrayParameter("vector", "v", parameters.NewFloatParameter("f", "f")),
			parameters.NewStringParameter("lang", "l"),
		},
	}.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}
	tcs := []struct {
		desc   string
		params parameters.ParamValues
		err    string
	}{
		{desc: "vector outside float32", params: parameters.ParamValues{{Name: "vector", Value: []any{1e39}}, {Name: "lang", Value: "en"}}, err: "float32"},
		{desc: "filter is not JSON", params: parameters.ParamValues{{Name: "vector", Value: []any{1.0}}, {Name: "lang", Value: "en"}}, err: "filter is not valid JSON"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, tbErr := tool.Invoke(context.Background(), &fakeSource{}, tc.params, "")
			if tbErr == nil || !strings.Contains(tbErr.Error(), tc.err) {
				t.Fatalf("got error %v, want it to contain %q", tbErr, tc.err)
			}
		})
	}
}
