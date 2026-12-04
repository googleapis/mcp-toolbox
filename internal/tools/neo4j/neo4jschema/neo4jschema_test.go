// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package neo4jschema

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

func TestParseFromYamlNeo4j(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	exp := 30

	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example with default cache expiration",
			in: `
            kind: tool
            name: example_tool
            type: neo4j-schema
            source: my-neo4j-instance
            description: some tool description
            authRequired:
                - my-google-auth-service
                - other-auth-service
			`,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some tool description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:               "neo4j-schema",
					Source:             "my-neo4j-instance",
					CacheExpireMinutes: nil,
				},
			},
		},
		{
			desc: "cache expire minutes set explicitly",
			in: `
            kind: tool
            name: example_tool
            type: neo4j-schema
            source: my-neo4j-instance
            description: some tool description
            cacheExpireMinutes: 30
			`,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some tool description",
						AuthRequired: []string{}, // Expect an empty slice, not nil.
					},
					Type:               "neo4j-schema",
					Source:             "my-neo4j-instance",
					CacheExpireMinutes: &exp,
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

type recordedRun struct {
	cypher string
	params map[string]any
}

type fakeDriver struct {
	neo4j.Driver
	mu             sync.Mutex
	sessionConfigs []neo4j.SessionConfig
	runs           []recordedRun
	runHandler     func(cypher string, params map[string]any) (neo4j.Result, error)
}

func (d *fakeDriver) NewSession(_ context.Context, config neo4j.SessionConfig) neo4j.Session {
	d.mu.Lock()
	d.sessionConfigs = append(d.sessionConfigs, config)
	d.mu.Unlock()
	return &fakeSession{driver: d}
}

func (d *fakeDriver) recordRun(cypher string, params map[string]any) {
	d.mu.Lock()
	d.runs = append(d.runs, recordedRun{
		cypher: cypher,
		params: maps.Clone(params),
	})
	d.mu.Unlock()
}

func (d *fakeDriver) recordedSessionConfigs() []neo4j.SessionConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]neo4j.SessionConfig, len(d.sessionConfigs))
	copy(out, d.sessionConfigs)
	return out
}

func (d *fakeDriver) recordedRuns() []recordedRun {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]recordedRun, len(d.runs))
	copy(out, d.runs)
	return out
}

type fakeSession struct {
	neo4j.Session
	driver *fakeDriver
}

func (s *fakeSession) Run(_ context.Context, cypher string, params map[string]any, _ ...func(*neo4j.TransactionConfig)) (neo4j.Result, error) {
	s.driver.recordRun(cypher, params)
	if s.driver.runHandler != nil {
		return s.driver.runHandler(cypher, params)
	}
	return &fakeResult{}, nil
}

func (s *fakeSession) Close(context.Context) error {
	return nil
}

type fakeResult struct {
	neo4j.Result
	records []*neo4j.Record
	idx     int
	err     error
}

func (r *fakeResult) Next(context.Context) bool {
	if r.err != nil || r.idx >= len(r.records) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeResult) Record() *neo4j.Record {
	if r.idx == 0 || r.idx > len(r.records) {
		return nil
	}
	return r.records[r.idx-1]
}

func (r *fakeResult) Single(context.Context) (*neo4j.Record, error) {
	if r.err != nil {
		return nil, r.err
	}
	if len(r.records) != 1 {
		return nil, fmt.Errorf("expected 1 record, got %d", len(r.records))
	}
	return r.records[0], nil
}

func (r *fakeResult) Err() error {
	return r.err
}

type fakeSource struct {
	driver   neo4j.Driver
	database string
}

func (s fakeSource) Neo4jDriver() neo4j.Driver {
	return s.driver
}

func (s fakeSource) Neo4jDatabase() string {
	return s.database
}

var _ compatibleSource = fakeSource{}

func TestNeo4jSchemaSessionsUseReadAccessMode(t *testing.T) {
	const dbName = "test-neo4j-db"

	defaultHandler := func(cypher string, _ map[string]any) (neo4j.Result, error) {
		switch {
		case strings.Contains(cypher, "SHOW PROCEDURES"):
			return &fakeResult{
				records: []*neo4j.Record{
					{
						Keys:   []string{"procCount"},
						Values: []any{int64(2)},
					},
				},
			}, nil
		case strings.Contains(cypher, "apoc.meta.schema"):
			return &fakeResult{
				records: []*neo4j.Record{
					{
						Keys: []string{"value"},
						Values: []any{
							map[string]any{
								"Person": map[string]any{
									"type":  "node",
									"count": int64(1),
									"properties": map[string]any{
										"name": map[string]any{"type": "STRING"},
									},
								},
							},
						},
					},
				},
			}, nil
		case strings.Contains(cypher, "apoc.meta.cypher.types"):
			return &fakeResult{
				records: []*neo4j.Record{
					{
						Keys:   []string{"relType", "startNode", "endNode", "relProperties", "count"},
						Values: []any{"ACTED_IN", "Person", "Movie", map[string]any{"role": "STRING"}, int64(1)},
					},
				},
			}, nil
		case strings.Contains(cypher, "UNWIND labels(n) AS label"):
			return &fakeResult{
				records: []*neo4j.Record{
					{Values: []any{"Person", int64(1)}},
				},
			}, nil
		case strings.Contains(cypher, "WHERE $label IN labels(n)"):
			return &fakeResult{
				records: []*neo4j.Record{
					{Values: []any{"name", []any{"STRING"}}},
				},
			}, nil
		case strings.Contains(cypher, "MATCH (start)-[r]->(end)"):
			return &fakeResult{
				records: []*neo4j.Record{
					{Values: []any{"ACTED_IN", "Person", "Movie", int64(1)}},
				},
			}, nil
		case strings.Contains(cypher, "WHERE type(r) = $relType"):
			return &fakeResult{
				records: []*neo4j.Record{
					{Values: []any{"role", []any{"STRING"}}},
				},
			}, nil
		case strings.Contains(cypher, "CALL dbms.components()"):
			return &fakeResult{
				records: []*neo4j.Record{
					{Values: []any{"Neo4j Kernel", []any{"5.26.0"}, "enterprise"}},
				},
			}, nil
		case cypher == "SHOW CONSTRAINTS":
			return &fakeResult{
				records: []*neo4j.Record{
					{
						Keys:   []string{"name", "type", "entityType", "labelsOrTypes", "properties"},
						Values: []any{"PersonNameUnique", "UNIQUENESS", "NODE", []any{"Person"}, []any{"name"}},
					},
				},
			}, nil
		case cypher == "SHOW INDEXES":
			return &fakeResult{
				records: []*neo4j.Record{
					{
						Keys:   []string{"name", "state", "type", "entityType", "labelsOrTypes", "properties"},
						Values: []any{"MovieTitleIndex", "ONLINE", "RANGE", "NODE", []any{"Movie"}, []any{"title"}},
					},
				},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected cypher query: %s", cypher)
		}
	}

	tcs := []struct {
		name             string
		wantSessionCount int
		call             func(ctx context.Context, tool Tool, src compatibleSource) error
	}{
		{
			name:             "checkAPOCProcedures",
			wantSessionCount: 1,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				hasAPOC, err := tool.checkAPOCProcedures(ctx, src)
				if err != nil {
					return err
				}
				if !hasAPOC {
					return fmt.Errorf("expected hasAPOC to be true")
				}
				return nil
			},
		},
		{
			name:             "GetAPOCSchema",
			wantSessionCount: 2,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				_, _, _, err := tool.GetAPOCSchema(ctx, src)
				return err
			},
		},
		{
			name:             "GetSchemaWithoutAPOC",
			wantSessionCount: 2,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				_, _, _, err := tool.GetSchemaWithoutAPOC(ctx, src, 100)
				return err
			},
		},
		{
			name:             "extractDatabaseInfo",
			wantSessionCount: 1,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				info, err := tool.extractDatabaseInfo(ctx, src)
				if err != nil {
					return err
				}
				if info.Name != "Neo4j Kernel" || info.Version != "5.26.0" {
					return fmt.Errorf("unexpected database info: %+v", info)
				}
				return nil
			},
		},
		{
			name:             "extractConstraints",
			wantSessionCount: 1,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				constraints, err := tool.extractConstraints(ctx, src)
				if err != nil {
					return err
				}
				if len(constraints) != 1 || constraints[0].Name != "PersonNameUnique" {
					return fmt.Errorf("unexpected constraints: %+v", constraints)
				}
				return nil
			},
		},
		{
			name:             "extractIndexes",
			wantSessionCount: 1,
			call: func(ctx context.Context, tool Tool, src compatibleSource) error {
				indexes, err := tool.extractIndexes(ctx, src)
				if err != nil {
					return err
				}
				if len(indexes) != 1 || indexes[0].Name != "MovieTitleIndex" {
					return fmt.Errorf("unexpected indexes: %+v", indexes)
				}
				return nil
			},
		},
	}

	tool := Tool{}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			driver := &fakeDriver{runHandler: defaultHandler}
			src := fakeSource{driver: driver, database: dbName}

			if err := tc.call(context.Background(), tool, src); err != nil {
				t.Fatalf("%s failed: %v", tc.name, err)
			}

			configs := driver.recordedSessionConfigs()
			if len(configs) != tc.wantSessionCount {
				t.Fatalf("got %d NewSession calls, want %d", len(configs), tc.wantSessionCount)
			}
			for i, cfg := range configs {
				if cfg.AccessMode != neo4j.AccessModeRead {
					t.Errorf("session[%d].AccessMode = %v, want %v", i, cfg.AccessMode, neo4j.AccessModeRead)
				}
				if cfg.DatabaseName != dbName {
					t.Errorf("session[%d].DatabaseName = %q, want %q", i, cfg.DatabaseName, dbName)
				}
			}
		})
	}
}

func TestGetSchemaWithoutAPOCParameterizesLabelsAndRelTypes(t *testing.T) {
	const (
		dbName     = "test-neo4j-db"
		sampleSize = 25
	)

	maliciousLabels := []string{
		"Person) CREATE (pwn:Pwned) WITH n AS (n:Person",
		"Evil`Label\\u0060CREATE (x)",
		"Evil`Label\u0060CREATE (x)",
	}
	maliciousRelTypes := []string{
		"KNOWS]->() CREATE (pwn:Pwned) WITH r AS ()-[r:KNOWS",
		"REL`TYPE\\u0060]->() CREATE (x)",
	}

	const (
		wantNodePropQuery = `MATCH (n) WHERE $label IN labels(n) WITH n LIMIT $sampleSize UNWIND keys(n) AS key WITH key, n[key] AS value WHERE value IS NOT NULL RETURN key, COLLECT(DISTINCT valueType(value)) AS types`
		wantRelPropQuery  = `MATCH ()-[r]->() WHERE type(r) = $relType WITH r LIMIT $sampleSize WHERE size(keys(r)) > 0 UNWIND keys(r) AS key WITH key, r[key] AS value WHERE value IS NOT NULL RETURN key, COLLECT(DISTINCT valueType(value)) AS types`
	)

	driver := &fakeDriver{
		runHandler: func(cypher string, params map[string]any) (neo4j.Result, error) {
			switch {
			case strings.Contains(cypher, "UNWIND labels(n) AS label"):
				records := make([]*neo4j.Record, 0, len(maliciousLabels))
				for i, lbl := range maliciousLabels {
					records = append(records, &neo4j.Record{
						Values: []any{lbl, int64(10 - i)},
					})
				}
				return &fakeResult{records: records}, nil
			case cypher == wantNodePropQuery:
				return &fakeResult{
					records: []*neo4j.Record{
						{Values: []any{"name", []any{"STRING"}}},
					},
				}, nil
			case strings.Contains(cypher, "MATCH (start)-[r]->(end)"):
				records := make([]*neo4j.Record, 0, len(maliciousRelTypes))
				for i, rt := range maliciousRelTypes {
					records = append(records, &neo4j.Record{
						Values: []any{rt, maliciousLabels[0], maliciousLabels[1], int64(5 - i)},
					})
				}
				return &fakeResult{records: records}, nil
			case cypher == wantRelPropQuery:
				return &fakeResult{
					records: []*neo4j.Record{
						{Values: []any{"since", []any{"INTEGER"}}},
					},
				}, nil
			default:
				return nil, fmt.Errorf("unexpected cypher query (possible unparameterized query): %s (params=%v)", cypher, params)
			}
		},
	}

	src := fakeSource{driver: driver, database: dbName}
	tool := Tool{}

	nodeLabels, relationships, _, err := tool.GetSchemaWithoutAPOC(context.Background(), src, sampleSize)
	if err != nil {
		t.Fatalf("GetSchemaWithoutAPOC failed: %v", err)
	}
	if len(nodeLabels) != len(maliciousLabels) {
		t.Fatalf("got %d nodeLabels, want %d", len(nodeLabels), len(maliciousLabels))
	}
	if len(relationships) != len(maliciousRelTypes) {
		t.Fatalf("got %d relationships, want %d", len(relationships), len(maliciousRelTypes))
	}

	for i, cfg := range driver.recordedSessionConfigs() {
		if cfg.AccessMode != neo4j.AccessModeRead {
			t.Errorf("session[%d].AccessMode = %v, want %v", i, cfg.AccessMode, neo4j.AccessModeRead)
		}
		if cfg.DatabaseName != dbName {
			t.Errorf("session[%d].DatabaseName = %q, want %q", i, cfg.DatabaseName, dbName)
		}
	}

	runs := driver.recordedRuns()
	seenLabels := make(map[string]bool)
	seenRelTypes := make(map[string]bool)

	for _, run := range runs {
		for _, payload := range append(append([]string{}, maliciousLabels...), maliciousRelTypes...) {
			if strings.Contains(run.cypher, payload) {
				t.Errorf("malicious identifier %q was interpolated into cypher query: %s", payload, run.cypher)
			}
		}
		if strings.Contains(run.cypher, "CREATE") || strings.Contains(run.cypher, "Pwned") {
			t.Errorf("injected Cypher fragment appeared in query string: %s", run.cypher)
		}

		switch run.cypher {
		case wantNodePropQuery:
			lbl, ok := run.params["label"].(string)
			if !ok {
				t.Errorf("node prop query missing string params[\"label\"]: %#v", run.params)
				continue
			}
			seenLabels[lbl] = true
			if gotSample, ok := run.params["sampleSize"].(int); !ok || gotSample != sampleSize {
				t.Errorf("node prop query params[\"sampleSize\"] = %v, want %d", run.params["sampleSize"], sampleSize)
			}
		case wantRelPropQuery:
			rt, ok := run.params["relType"].(string)
			if !ok {
				t.Errorf("rel prop query missing string params[\"relType\"]: %#v", run.params)
				continue
			}
			seenRelTypes[rt] = true
			if gotSample, ok := run.params["sampleSize"].(int); !ok || gotSample != sampleSize {
				t.Errorf("rel prop query params[\"sampleSize\"] = %v, want %d", run.params["sampleSize"], sampleSize)
			}
		}
	}

	for _, lbl := range maliciousLabels {
		if !seenLabels[lbl] {
			t.Errorf("malicious label %q was not passed in params[\"label\"]; seen=%v", lbl, seenLabels)
		}
	}
	for _, rt := range maliciousRelTypes {
		if !seenRelTypes[rt] {
			t.Errorf("malicious relType %q was not passed in params[\"relType\"]; seen=%v", rt, seenRelTypes)
		}
	}
}
