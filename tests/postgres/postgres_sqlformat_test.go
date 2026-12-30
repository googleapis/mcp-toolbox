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

package postgres

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/util/sqlformat"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestSQLFormatMatchesBoundParameters runs statements twice on a real server:
// once with bound parameters, and once as the text sqlformat.Postgres produces
// with the values written into it. Both must return the same rows, with
// standard_conforming_strings on and off.
func TestSQLFormatMatchesBoundParameters(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	host, port, containerCleanup := setupPostgresTestContainer(ctx, t)
	t.Cleanup(containerCleanup)

	pool, err := initPostgresConnectionPool(host, port, PostgresUser, PostgresPass, PostgresDatabase)
	if err != nil {
		t.Fatalf("unable to create postgres connection pool: %s", err)
	}
	t.Cleanup(pool.Close)

	checkSQLFormatMatchesBoundParameters(ctx, t, pool)
}

type sqlFormatCase struct {
	name      string
	statement string
	params    []any
	// invalidWhenOff marks a statement that the server itself rejects when
	// standard_conforming_strings is off, however it is run.
	invalidWhenOff bool
}

// sqlFormatCases returns statements that each give one text column, so that
// the two ways of running them can be compared as text.
func sqlFormatCases() []sqlFormatCase {
	hostile := []string{
		"", "plain", "it's", "''", `\`, `\\`, `\'`, `'\`, `\''`, `C:\dir\file`,
		`\'; SELECT 'INJECTED`, `'; SELECT 'INJECTED'; --`, `\'; SELECT $$INJECTED$$ --`,
		"line\nbreak", "tab\there", `\n`, `\x41`, `\101`, `\u0041`, "$1", "$$", "$q$", "/* c */", "-- c",
		"E'x'", "naïve", "表", "ソ", "😀", `é\'`, " ", "NULL", `"quoted"`, "a;b", "%_",
	}
	// Values built from the characters that matter to the lexer. The seed is
	// fixed so that a failure can be reproduced.
	random := rand.New(rand.NewSource(1))
	alphabet := []string{"'", `\`, "$", "q", "a", " ", "\n", "-", "/", "*", ";", "E", "é", "表", `"`, "x"}
	for range 200 {
		value := ""
		for range 1 + random.Intn(12) {
			value += alphabet[random.Intn(len(alphabet))]
		}
		hostile = append(hostile, value)
	}

	cases := []sqlFormatCase{
		{name: "integer", statement: "SELECT ($1::int + 1)::text", params: []any{41}},
		{name: "negative integer after a minus", statement: "SELECT (1-$1::int)::text", params: []any{-1}},
		{name: "float", statement: "SELECT ($1::float8)::text", params: []any{1.5}},
		{name: "large float", statement: "SELECT ($1::float8)::text", params: []any{1e21}},
		{name: "not a number", statement: "SELECT ($1::float8)::text", params: []any{math.NaN()}},
		{name: "infinity", statement: "SELECT ($1::float8)::text", params: []any{math.Inf(1)}},
		{name: "true", statement: "SELECT ($1::bool)::text", params: []any{true}},
		{name: "false", statement: "SELECT ($1::bool)::text", params: []any{false}},
		{name: "null", statement: "SELECT coalesce($1::text, 'was null')", params: []any{nil}},
		{name: "integer array", statement: "SELECT array_to_string($1::int[], '|')", params: []any{[]any{1, 2, 3}}},
		{name: "empty array", statement: "SELECT coalesce(array_length($1::int[], 1), 0)::text", params: []any{[]any{}}},
		{name: "float array", statement: "SELECT array_to_string($1::float8[], '|')", params: []any{[]any{1.5, 2.5}}},
		{name: "boolean array", statement: "SELECT array_to_string($1::bool[], '|')", params: []any{[]any{true, false}}},
		{name: "string array", statement: "SELECT array_to_string($1::text[], '|', '<null>')", params: []any{[]any{"a,b", `q"uo\te`, "", "NULL", "it's", `{}`, `\'`}}},
		{name: "map as jsonb", statement: "SELECT $1::jsonb ->> 'k'", params: []any{map[string]any{"k": `it's a \ "test"`, "n": 1}}},
		{name: "array of maps as jsonb array", statement: "SELECT elem ->> 'k' FROM unnest($1::jsonb[]) AS elem", params: []any{[]any{map[string]any{"k": "it's"}, map[string]any{"k": `a\b`}}}},
		{name: "bytes", statement: "SELECT encode($1::bytea, 'hex')", params: []any{[]byte{0x00, 0x27, 0x5c, 0xff}}},
		{name: "time", statement: "SELECT ($1::timestamptz AT TIME ZONE 'UTC')::text", params: []any{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}},
		{name: "placeholder reused", statement: "SELECT $1::text || $2::text || $1::text", params: []any{"a'", `\b`}},
		{name: "named arguments", statement: "SELECT @first::text || @second::text || @first::text", params: []any{pgx.NamedArgs{"first": `\'`, "second": "it's"}}},
		{name: "placeholder text in comments and dollar quotes", statement: "SELECT /* $2 ' */ $1::text || $q$ $2 ' $q$ -- $2 '\n", params: []any{"x"}},
		{name: "dollar sign in an identifier", statement: `SELECT a$b.x FROM (SELECT $1::text AS x) a$b`, params: []any{"x"}},
		{name: "backslashes in the statement's own literals", statement: `SELECT $1::text || '\d' || E'\\x' || '\\'`, params: []any{"x"}},
		{name: "escaped quote in an escape string before the placeholder", statement: `SELECT E'it\'s' || $1::text`, params: []any{`\'`}},
		{name: "escaped quote in a multiline escape string continuation", statement: "SELECT E'a'\n'b\\'' || $1::text", params: []any{`\'`}},
		{name: "ambiguous literal after the last placeholder", statement: `SELECT ('a%b' LIKE $1 ESCAPE '\')::text`, params: []any{`a\%b`}, invalidWhenOff: true},
		{name: "uncast where equality on integer", statement: "SELECT name FROM (VALUES (1, 'a'), (2, 'b')) AS t(id, name) WHERE id = $1", params: []any{2}},
		{name: "uncast where equality on text", statement: "SELECT name FROM (VALUES ('a', 'first'), ('b', 'second')) AS t(k, name) WHERE k = $1", params: []any{"b"}},
		{name: "uncast ANY on integer array", statement: "SELECT name FROM (VALUES (1, 'a'), (2, 'b'), (3, 'c')) AS t(id, name) WHERE id = ANY($1) ORDER BY id", params: []any{[]any{1, 3}}},
		{name: "uncast ANY on text array", statement: "SELECT name FROM (VALUES ('x', 'one'), ('y', 'two'), ('z', 'three')) AS t(k, name) WHERE k = ANY($1) ORDER BY k", params: []any{[]any{"x", "y"}}},
		{name: "uncast LIMIT", statement: "SELECT name FROM (VALUES (1, 'a'), (2, 'b'), (3, 'c')) AS t(id, name) ORDER BY id LIMIT $1", params: []any{2}},
		{name: "uncast COALESCE with value", statement: "SELECT COALESCE($1, name) FROM (VALUES ('fallback')) AS t(name)", params: []any{"given"}},
		{name: "uncast COALESCE with null", statement: "SELECT COALESCE($1, name) FROM (VALUES ('fallback')) AS t(name)", params: []any{nil}},
		{name: "uncast jsonb contains", statement: `SELECT name FROM (VALUES ('{"k":"v","n":1}'::jsonb, 'match'), ('{"k":"other"}'::jsonb, 'miss')) AS t(doc, name) WHERE doc @> $1`, params: []any{map[string]any{"k": "v"}}},
		{name: "uncast named args with jsonb contains and omitted optional key", statement: `SELECT COALESCE(@opt, name) FROM (VALUES ('{"k":"v"}'::jsonb, 'ok'), ('{"k":"other"}'::jsonb, 'miss')) AS t(doc, name) WHERE doc @> @filter`, params: []any{pgx.NamedArgs{"filter": map[string]any{"k": "v"}}}},
	}
	for i, value := range hostile {
		cases = append(cases,
			sqlFormatCase{name: fmt.Sprintf("string %d", i), statement: "SELECT encode(convert_to($1::text, 'UTF8'), 'hex')", params: []any{value}},
			sqlFormatCase{name: fmt.Sprintf("string %d in an array", i), statement: "SELECT encode(convert_to(array_to_string($1::text[], '|'), 'UTF8'), 'hex')", params: []any{[]any{value, "x"}}},
		)
	}
	return cases
}

func checkSQLFormatMatchesBoundParameters(ctx context.Context, t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("unable to acquire a connection: %s", err)
	}
	defer conn.Release()

	for _, setting := range []string{"on", "off"} {
		t.Run("standard_conforming_strings="+setting, func(t *testing.T) {
			if _, err := conn.Exec(ctx, "SET standard_conforming_strings = "+setting); err != nil {
				// PostgreSQL 19 and later cannot turn the setting off. On any
				// other server this half of the test must run.
				var version int
				if versionErr := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); versionErr != nil {
					t.Fatalf("unable to read the server version: %s", versionErr)
				}
				if setting == "off" && version >= 190000 {
					t.Skipf("server version %d cannot turn standard_conforming_strings off: %s", version, err)
				}
				t.Fatalf("unable to set standard_conforming_strings to %s: %s", setting, err)
			}
			t.Cleanup(func() {
				if _, err := conn.Exec(context.Background(), "RESET standard_conforming_strings"); err != nil {
					t.Errorf("unable to reset standard_conforming_strings: %s", err)
				}
			})
			for _, tc := range sqlFormatCases() {
				t.Run(tc.name, func(t *testing.T) {
					want, wantErr := queryBound(ctx, conn.Conn(), tc.statement, tc.params)
					if wantInvalid := tc.invalidWhenOff && setting == "off"; (wantErr != nil) != wantInvalid {
						t.Fatalf("bound parameters gave error %v, want an error: %t", wantErr, wantInvalid)
					}

					encoded, err := sqlformat.Postgres(tc.statement, tc.params)
					if err != nil {
						t.Fatalf("sqlformat.Postgres() returned error: %s", err)
					}
					got, gotErr := queryText(ctx, conn.Conn(), encoded)

					if (wantErr != nil) != (gotErr != nil) {
						t.Fatalf("bound parameters gave error %v, encoded statement gave error %v\nencoded: %s", wantErr, gotErr, encoded)
					}
					if wantErr != nil {
						return // the server rejects the statement both ways
					}
					if !slices.Equal(got, want) {
						t.Errorf("encoded statement returned %q, bound parameters returned %q\nencoded: %s", got, want, encoded)
					}
				})
			}
		})
	}
}

// queryBound runs statement with bound parameters and returns its single
// column as text. A NULL is returned as "<NULL>".
//
// The statement is parsed by the server on every call instead of being taken
// from pgx's statement cache. A cached statement keeps the reading of its
// literals from the time it was prepared, which here would be under the other
// setting of standard_conforming_strings.
func queryBound(ctx context.Context, conn *pgx.Conn, statement string, params []any) ([]string, error) {
	args := append([]any{pgx.QueryExecModeDescribeExec}, params...)
	rows, err := conn.Query(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	values, err := pgx.CollectRows(rows, pgx.RowTo[*string])
	if err != nil {
		return nil, err
	}
	return textValues(values), nil
}

// queryText sends sql as plain text in one simple query message, which is how
// a transport without bind parameters delivers it, and returns its single
// column as text. More than one result means more than one statement ran.
func queryText(ctx context.Context, conn *pgx.Conn, sql string) ([]string, error) {
	results, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(results) != 1 {
		return nil, fmt.Errorf("statement produced %d results, want 1", len(results))
	}
	var values []*string
	for _, row := range results[0].Rows {
		if len(row) != 1 {
			return nil, fmt.Errorf("row has %d columns, want 1", len(row))
		}
		if row[0] == nil {
			values = append(values, nil)
			continue
		}
		text := string(row[0])
		values = append(values, &text)
	}
	return textValues(values), nil
}

func textValues(values []*string) []string {
	text := make([]string, len(values))
	for i, value := range values {
		if value == nil {
			text[i] = "<NULL>"
			continue
		}
		text[i] = *value
	}
	return text
}
