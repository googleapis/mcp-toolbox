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

package tools_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
)

func sampleOrderedRows() []any {
	r1 := orderedmap.Row{}
	r1.Add("id", 1)
	r1.Add("name", "Alice, Jr.")
	r1.Add("active", true)
	r1.Add("notes", nil)

	r2 := orderedmap.Row{}
	r2.Add("id", 2)
	r2.Add("name", "Bob | Ops\nTeam")
	r2.Add("active", false)
	r2.Add("notes", "line1")

	return []any{r1, r2}
}

func TestFormatTabular(t *testing.T) {
	ts := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	tsRow := orderedmap.Row{}
	tsRow.Add("created_at", ts)
	tsRow.Add("tags", []string{"a", "b"})

	tcs := []struct {
		name    string
		results any
		format  tools.OutputFormat
		want    string
		wantOK  bool
		wantErr bool
	}{
		{
			name:    "default empty format uses json fallback",
			results: sampleOrderedRows(),
			format:  "",
			wantOK:  false,
		},
		{
			name:    "explicit json format uses json fallback",
			results: sampleOrderedRows(),
			format:  tools.OutputFormatJSON,
			wantOK:  false,
		},
		{
			name:    "unsupported format returns error",
			results: sampleOrderedRows(),
			format:  tools.OutputFormat("xml"),
			wantErr: true,
		},
		{
			name:    "csv preserves orderedmap column order and quotes special chars",
			results: sampleOrderedRows(),
			format:  tools.OutputFormatCSV,
			want:    "id,name,active,notes\n1,\"Alice, Jr.\",true,\n2,\"Bob | Ops\nTeam\",false,line1",
			wantOK:  true,
		},
		{
			name:    "markdown preserves orderedmap column order and escapes pipes and newlines",
			results: sampleOrderedRows(),
			format:  tools.OutputFormatMarkdown,
			want:    "| id | name | active | notes |\n| --- | --- | --- | --- |\n| 1 | Alice, Jr. | true |  |\n| 2 | Bob \\| Ops<br>Team | false | line1 |",
			wantOK:  true,
		},
		{
			name: "csv with map rows sorts headers deterministically",
			results: []any{
				map[string]any{"b": "two", "a": 1},
				map[string]any{"a": 2, "c": "three"},
			},
			format: tools.OutputFormatCSV,
			want:   "a,b,c\n1,two,\n2,,three",
			wantOK: true,
		},
		{
			name: "markdown with typed []map[string]any",
			results: []map[string]any{
				{"route": "SFO-JFK", "id": 1},
			},
			format: tools.OutputFormatMarkdown,
			want:   "| id | route |\n| --- | --- |\n| 1 | SFO-JFK |",
			wantOK: true,
		},
		{
			name:    "csv formats time.Time and nested slices",
			results: []orderedmap.Row{tsRow},
			format:  tools.OutputFormatCSV,
			want:    "created_at,tags\n2026-12-02T10:00:00Z,\"[\"\"a\"\",\"\"b\"\"]\"",
			wantOK:  true,
		},
		{
			name:    "empty slice returns empty string with ok=true",
			results: []any{},
			format:  tools.OutputFormatCSV,
			want:    "",
			wantOK:  true,
		},
		{
			name:    "non-tabular scalar slice falls back to json",
			results: []any{"a", "b"},
			format:  tools.OutputFormatCSV,
			wantOK:  false,
		},
		{
			name:    "single map falls back to json",
			results: map[string]any{"error": "bad input"},
			format:  tools.OutputFormatMarkdown,
			wantOK:  false,
		},
		{
			name:    "nil slice element falls back to json",
			results: []any{(*orderedmap.Row)(nil)},
			format:  tools.OutputFormatCSV,
			wantOK:  false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := tools.FormatTabular(tc.results, tc.format)
			if (err != nil) != tc.wantErr {
				t.Fatalf("FormatTabular() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if ok != tc.wantOK {
				t.Fatalf("FormatTabular() ok = %v, want %v", ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("FormatTabular() mismatch (-want +got):\n%s", cmp.Diff(tc.want, got))
			}
		})
	}
}

func TestFormatMCPTexts(t *testing.T) {
	t.Run("json returns one entry per row", func(t *testing.T) {
		got := tools.FormatMCPTexts(sampleOrderedRows(), tools.OutputFormatJSON)
		want := []string{
			`{"id":1,"name":"Alice, Jr.","active":true,"notes":null}`,
			`{"id":2,"name":"Bob | Ops\nTeam","active":false,"notes":"line1"}`,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("FormatMCPTexts(json) mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("csv returns single combined text entry", func(t *testing.T) {
		got := tools.FormatMCPTexts(sampleOrderedRows(), tools.OutputFormatCSV)
		want := []string{
			"id,name,active,notes\n1,\"Alice, Jr.\",true,\n2,\"Bob | Ops\nTeam\",false,line1",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("FormatMCPTexts(csv) mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("empty slice returns empty slice for csv", func(t *testing.T) {
		got := tools.FormatMCPTexts([]any{}, tools.OutputFormatCSV)
		if len(got) != 0 {
			t.Errorf("FormatMCPTexts(empty, csv) = %v, want empty", got)
		}
	})

	t.Run("non-tabular falls back to json", func(t *testing.T) {
		got := tools.FormatMCPTexts("plain-text", tools.OutputFormatMarkdown)
		want := []string{`"plain-text"`}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("FormatMCPTexts(non-tabular) mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestFormatAPIResult(t *testing.T) {
	got, err := tools.FormatAPIResult(sampleOrderedRows(), tools.OutputFormatMarkdown)
	if err != nil {
		t.Fatalf("FormatAPIResult() error = %v", err)
	}
	want := "| id | name | active | notes |\n| --- | --- | --- | --- |\n| 1 | Alice, Jr. | true |  |\n| 2 | Bob \\| Ops<br>Team | false | line1 |"
	if got != want {
		t.Errorf("FormatAPIResult() mismatch (-want +got):\n%s", cmp.Diff(want, got))
	}

	gotFallback, err := tools.FormatAPIResult(map[string]string{"error": "boom"}, tools.OutputFormatCSV)
	if err != nil {
		t.Fatalf("FormatAPIResult(fallback) error = %v", err)
	}
	if gotFallback != `{"error":"boom"}` {
		t.Errorf("FormatAPIResult(fallback) = %q, want %q", gotFallback, `{"error":"boom"}`)
	}
}
