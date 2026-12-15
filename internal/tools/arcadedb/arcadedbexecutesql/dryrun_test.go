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

package arcadedbexecutesql

import (
	"context"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

type fakeArcadeDBSource struct {
	called   bool
	sql      string
	readOnly bool
}

var (
	_ sources.Source   = (*fakeArcadeDBSource)(nil)
	_ compatibleSource = (*fakeArcadeDBSource)(nil)
)

func (f *fakeArcadeDBSource) SourceType() string {
	return "arcadedb"
}

func (f *fakeArcadeDBSource) ToConfig() sources.SourceConfig {
	return nil
}

func (f *fakeArcadeDBSource) IsReadOnly() bool {
	return false
}

func (f *fakeArcadeDBSource) ArcadeDBDatabase() string {
	return "testdb"
}

func (f *fakeArcadeDBSource) RunSQL(_ context.Context, sql string, _ map[string]any, readOnly bool) (any, error) {
	f.called = true
	f.sql = sql
	f.readOnly = readOnly
	return []map[string]any{}, nil
}

func TestInvokeDryRunUsesReadOnlyEndpoint(t *testing.T) {
	const inputSQL = "DELETE FROM Person"

	tests := []struct {
		name         string
		cfgReadOnly  bool
		dryRun       bool
		wantReadOnly bool
		wantSQL      string
	}{
		{
			name:         "readOnly false and dry_run false",
			cfgReadOnly:  false,
			dryRun:       false,
			wantReadOnly: false,
			wantSQL:      inputSQL,
		},
		{
			name:         "readOnly false and dry_run true",
			cfgReadOnly:  false,
			dryRun:       true,
			wantReadOnly: true,
			wantSQL:      "EXPLAIN " + inputSQL,
		},
		{
			name:         "readOnly true and dry_run false",
			cfgReadOnly:  true,
			dryRun:       false,
			wantReadOnly: true,
			wantSQL:      inputSQL,
		},
		{
			name:         "readOnly true and dry_run true",
			cfgReadOnly:  true,
			dryRun:       true,
			wantReadOnly: true,
			wantSQL:      "EXPLAIN " + inputSQL,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := Config{
				ConfigBase: tools.ConfigBase{
					Name:        "test-execute-sql",
					Description: "Execute SQL against ArcadeDB.",
				},
				Type:     resourceType,
				Source:   "my-arcadedb",
				ReadOnly: tc.cfgReadOnly,
			}

			tool, err := cfg.Initialize(ctx)
			if err != nil {
				t.Fatalf("Config.Initialize returned unexpected error: %v", err)
			}

			src := &fakeArcadeDBSource{}
			paramValues := parameters.ParamValues{
				{Name: "sql", Value: inputSQL},
				{Name: "params", Value: map[string]any{}},
				{Name: "dry_run", Value: tc.dryRun},
			}

			if _, invokeErr := tool.Invoke(ctx, src, paramValues, ""); invokeErr != nil {
				t.Fatalf("Tool.Invoke returned unexpected error: %v", invokeErr)
			}

			if !src.called {
				t.Fatal("expected RunSQL to be called, but it was not")
			}
			if src.readOnly != tc.wantReadOnly {
				t.Errorf("RunSQL readOnly = %v, want %v", src.readOnly, tc.wantReadOnly)
			}
			if src.sql != tc.wantSQL {
				t.Errorf("RunSQL sql = %q, want %q", src.sql, tc.wantSQL)
			}
		})
	}
}
