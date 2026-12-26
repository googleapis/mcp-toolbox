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

package qdrantcommon

import (
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestValidateVectorParameter(t *testing.T) {
	embedded := parameters.NewStringParameter("text", "t")
	embedded.EmbeddedBy = "model"
	vector := parameters.NewArrayParameter("vec", "v", parameters.NewFloatParameter("f", "f"))
	strArray := parameters.NewArrayParameter("strs", "s", parameters.NewStringParameter("s", "s"))
	ps := parameters.Parameters{embedded, vector, strArray, parameters.NewStringParameter("plain", "p")}

	tcs := []struct {
		name string
		err  string
	}{
		{name: "text"},
		{name: "vec"},
		{name: "strs", err: "array of floats"},
		{name: "plain", err: "must set embeddedBy"},
		{name: "missing", err: "is not in parameters"},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateVectorParameter(ps, tc.name)
			if tc.err == "" && err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("got error %v, want it to contain %q", err, tc.err)
			}
		})
	}
}

func TestCheckVector(t *testing.T) {
	tcs := []struct {
		desc string
		in   any
		err  bool
	}{
		{desc: "embedding", in: []float32{1, 2}},
		{desc: "float32 limits", in: []any{3.4e38, -3.4e38}},
		{desc: "too large", in: []any{0.0, 1e39}, err: true},
		{desc: "too small", in: []any{-1e39}, err: true},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			if err := CheckVector(tc.in); (err != nil) != tc.err {
				t.Fatalf("got error %v, want error: %t", err, tc.err)
			}
		})
	}
}
