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

package qdrantupsert

import (
	"context"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func embeddedParam() *parameters.StringParameter {
	p := parameters.NewStringParameter("text_vector", "The vector of the text.")
	p.EmbeddedBy = "gemini"
	p.ValueFromParam = "text"
	return p
}

func TestParseFromYamlQdrantUpsert(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	in := `
	kind: tool
	name: store_doc
	type: qdrant-upsert
	source: my-qdrant
	description: Store a document.
	collection: docs
	vectorParameter: text_vector
	using: dense
	parameters:
	  - name: text
	    type: string
	    description: The text to store.
	  - name: text_vector
	    type: string
	    description: The vector of the text.
	    embeddedBy: gemini
	    valueFromParam: text
	`
	want := server.ToolConfigs{
		"store_doc": Config{
			ConfigBase:      tools.ConfigBase{Name: "store_doc", Description: "Store a document.", AuthRequired: []string{}},
			Type:            resourceType,
			Source:          "my-qdrant",
			Collection:      "docs",
			VectorParameter: "text_vector",
			Using:           "dense",
			Parameters:      parameters.Parameters{parameters.NewStringParameter("text", "The text to store."), embeddedParam()},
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
	point map[string]any
}

func (f *fakeSource) UpsertPoint(_ context.Context, _ string, point map[string]any) error {
	f.point = point
	return nil
}

func TestInvokeBuildsPoint(t *testing.T) {
	tool, err := Config{
		ConfigBase:      tools.ConfigBase{Name: "t", Description: "d"},
		Collection:      "docs",
		VectorParameter: "text_vector",
		Using:           "dense",
		Parameters:      parameters.Parameters{parameters.NewStringParameter("text", "t"), embeddedParam()},
	}.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}

	src := &fakeSource{}
	params := parameters.ParamValues{{Name: "text", Value: "hello"}, {Name: "text_vector", Value: []float32{0.5}}}
	got, tbErr := tool.Invoke(context.Background(), src, params, "")
	if tbErr != nil {
		t.Fatalf("unexpected error: %s", tbErr)
	}

	want := map[string]any{
		"id":      got.(map[string]any)["id"],
		"vector":  map[string]any{"dense": []float32{0.5}},
		"payload": map[string]any{"text": "hello"},
	}
	if diff := cmp.Diff(want, src.point); diff != "" {
		t.Fatalf("unexpected point (-want +got):\n%s", diff)
	}
}

func TestInvokeRejectsVectorOutsideFloat32(t *testing.T) {
	tool, err := Config{
		ConfigBase:      tools.ConfigBase{Name: "t", Description: "d"},
		VectorParameter: "vector",
		Parameters:      parameters.Parameters{parameters.NewArrayParameter("vector", "v", parameters.NewFloatParameter("f", "f"))},
	}.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unable to initialize tool: %s", err)
	}
	src := &fakeSource{}
	_, tbErr := tool.Invoke(context.Background(), src, parameters.ParamValues{{Name: "vector", Value: []any{1e39}}}, "")
	if tbErr == nil || !strings.Contains(tbErr.Error(), "float32") {
		t.Fatalf("got error %v, want a float32 range error", tbErr)
	}
	if src.point != nil {
		t.Fatalf("point was sent to Qdrant: %v", src.point)
	}
}
