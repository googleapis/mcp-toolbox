// Copyright 2026 Google LLC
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

package alloydbainl

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeBoolRow struct {
	val bool
	err error
}

func (r fakeBoolRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != 1 {
		return errors.New("expected 1 scan destination")
	}
	out, ok := dest[0].(*bool)
	if !ok {
		return errors.New("expected *bool scan destination")
	}
	*out = r.val
	return nil
}

type fakeQueryCall struct {
	sql  string
	args []any
}

type fakeNLRowQuerier struct {
	rows  []fakeBoolRow
	calls []fakeQueryCall
}

func (f *fakeNLRowQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	idx := len(f.calls)
	f.calls = append(f.calls, fakeQueryCall{sql: sql, args: args})
	if idx >= len(f.rows) {
		return fakeBoolRow{err: errors.New("unexpected query")}
	}
	return f.rows[idx]
}

func TestVerifyNLConfig(t *testing.T) {
	const instanceURI = "projects/p/locations/l/clusters/c/instances/i"

	tcs := []struct {
		name        string
		rows        []fakeBoolRow
		wantCalls   int
		wantErrPart string
	}{
		{
			name:      "extension and config exist",
			rows:      []fakeBoolRow{{val: true}, {val: true}},
			wantCalls: 2,
		},
		{
			name:        "extension missing fails fast before config lookup",
			rows:        []fakeBoolRow{{val: false}},
			wantCalls:   1,
			wantErrPart: `extension "alloydb_ai_nl" is not installed`,
		},
		{
			name:        "extension query error propagated",
			rows:        []fakeBoolRow{{err: errors.New("boom")}},
			wantCalls:   1,
			wantErrPart: "unable to check alloydb_ai_nl extension",
		},
		{
			name:        "config missing reports actionable message",
			rows:        []fakeBoolRow{{val: true}, {val: false}},
			wantCalls:   2,
			wantErrPart: `natural language configuration "my_nl_config" does not exist`,
		},
		{
			name:        "config lookup error propagated",
			rows:        []fakeBoolRow{{val: true}, {err: errors.New("permission denied")}},
			wantCalls:   2,
			wantErrPart: `unable to look up natural language configuration "my_nl_config"`,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			q := &fakeNLRowQuerier{rows: tc.rows}
			err := verifyNLConfig(context.Background(), q, AlloyDBAINLConfig, instanceURI)
			if len(q.calls) != tc.wantCalls {
				t.Fatalf("expected %d query calls, got %d", tc.wantCalls, len(q.calls))
			}
			if tc.wantCalls == 2 {
				if len(q.calls[1].args) != 1 || q.calls[1].args[0] != AlloyDBAINLConfig {
					t.Fatalf("expected bound configID %q, got args %v", AlloyDBAINLConfig, q.calls[1].args)
				}
			}
			if tc.wantErrPart == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrPart) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErrPart, err)
			}
		})
	}
}

func TestNLConfigCheckerOnce(t *testing.T) {
	t.Run("caches success across repeated calls", func(t *testing.T) {
		var checker nlConfigChecker
		calls := 0
		for range 3 {
			if err := checker.check(func() error {
				calls++
				return nil
			}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if calls != 1 {
			t.Fatalf("expected preflight to run once, ran %d times", calls)
		}
	})

	t.Run("caches failure across repeated calls", func(t *testing.T) {
		var checker nlConfigChecker
		wantErr := errors.New("missing config")
		calls := 0
		for range 3 {
			if err := checker.check(func() error {
				calls++
				return wantErr
			}); !errors.Is(err, wantErr) {
				t.Fatalf("expected %v, got %v", wantErr, err)
			}
		}
		if calls != 1 {
			t.Fatalf("expected preflight to run once, ran %d times", calls)
		}
	})
}

func TestBuildNLPreflightConnConfig(t *testing.T) {
	dialCalled := false
	dialFn := func(context.Context, string, string) (net.Conn, error) {
		dialCalled = true
		return nil, errors.New("stub")
	}

	cfg, err := buildNLPreflightConnConfig("db with spaces", "test-user", "secret=value", dialFn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Database != "db with spaces" {
		t.Fatalf("unexpected database: got %q, want %q", cfg.Database, "db with spaces")
	}
	if cfg.User != "test-user" {
		t.Fatalf("unexpected user: got %q, want %q", cfg.User, "test-user")
	}
	if cfg.Password != "secret=value" {
		t.Fatalf("unexpected password: got %q, want %q", cfg.Password, "secret=value")
	}
	if cfg.DialFunc == nil {
		t.Fatalf("expected DialFunc to be configured")
	}
	_, _ = cfg.DialFunc(context.Background(), "tcp", "")
	if !dialCalled {
		t.Fatalf("expected configured DialFunc to invoke provided dialer")
	}
}

