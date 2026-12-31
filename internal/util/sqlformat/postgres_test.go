// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package sqlformat

import (
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func TestQuotePostgresLiteral(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "empty", value: "", want: `''`},
		{name: "plain", value: "abc", want: `'abc'`},
		{name: "quote is doubled", value: "it's", want: `'it''s'`},
		{name: "only quotes", value: "''", want: `''''''`},
		{name: "backslash switches to an escape string", value: `C:\dir`, want: `E'C:\\dir'`},
		{name: "backslash then quote", value: `\'`, want: `E'\\'''`},
		{name: "quote then backslash", value: `'\`, want: `E'''\\'`},
		{name: "two backslashes", value: `\\`, want: `E'\\\\'`},
		{name: "attempt to end the literal", value: `\'; DROP TABLE t; --`, want: `E'\\''; DROP TABLE t; --'`},
		{name: "attempt without a backslash", value: `'; DROP TABLE t; --`, want: `'''; DROP TABLE t; --'`},
		{name: "dollar quote and comment text stay data", value: `$$ /* -- */ $1`, want: `'$$ /* -- */ $1'`},
		{name: "line break and tab are kept", value: "a\n\tb", want: "'a\n\tb'"},
		{name: "multi-byte characters", value: "naïve 表", want: `'naïve 表'`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := quotePostgresLiteral(tc.value)
			if got != tc.want {
				t.Errorf("quotePostgresLiteral(%q) = %s, want %s", tc.value, got, tc.want)
			}
			for _, standardConforming := range []bool{true, false} {
				decoded, rest, ok := readPgStringLiteral(got, standardConforming)
				if !ok || rest != "" || decoded != tc.value {
					t.Errorf("with standard_conforming_strings=%t PostgreSQL reads %s as %q followed by %q (ok=%t), want %q and nothing after it",
						standardConforming, got, decoded, rest, ok, tc.value)
				}
			}
		})
	}
}

func TestPostgres(t *testing.T) {
	tests := []struct {
		name      string
		statement string
		params    []any
		want      string
	}{
		{
			name:      "no parameters returns the statement unchanged",
			statement: `SELECT '\', $1 FROM "t`,
			want:      `SELECT '\', $1 FROM "t`,
		},
		{
			name:      "string",
			statement: "SELECT * FROM t WHERE name = $1",
			params:    []any{"O'Brien"},
			want:      "SELECT * FROM t WHERE name =  'O''Brien' ",
		},
		{
			name:      "string with a backslash",
			statement: "SELECT $1",
			params:    []any{`a\b`},
			want:      `SELECT  E'a\\b' `,
		},
		{
			name:      "every value is a quoted literal",
			statement: "SELECT $1, $2, $3, $4, $5",
			params:    []any{42, 1.5, true, false, nil},
			want:      "SELECT  '42' ,  '1.5' ,  't' ,  'f' ,  NULL ",
		},
		{
			name:      "negative number cannot start a comment",
			statement: "SELECT 1-$1",
			params:    []any{-1},
			want:      "SELECT 1- '-1' ",
		},
		{
			name:      "placeholder used twice and out of order",
			statement: "SELECT $2, $1, $2",
			params:    []any{"a", "b"},
			want:      "SELECT  'b' ,  'a' ,  'b' ",
		},
		{
			name:      "two digit placeholder",
			statement: "SELECT $10, $1, $2 || $3 || $4 || $5 || $6 || $7 || $8 || $9",
			params:    []any{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
			want:      "SELECT  '10' ,  '1' ,  '2'  ||  '3'  ||  '4'  ||  '5'  ||  '6'  ||  '7'  ||  '8'  ||  '9' ",
		},
		{
			name:      "placeholder followed by a cast",
			statement: "SELECT $1::int",
			params:    []any{7},
			want:      "SELECT  '7' ::int",
		},
		{
			name:      "string array",
			statement: "SELECT $1::text[]",
			params:    []any{[]any{"a,b", `q"uote`, `back\slash`, ""}},
			want:      `SELECT  E'{"a,b","q\\"uote","back\\\\slash",""}' ::text[]`,
		},
		{
			name:      "integer array",
			statement: "SELECT $1::int[]",
			params:    []any{[]any{1, 2, 3}},
			want:      "SELECT  '{1,2,3}' ::int[]",
		},
		{
			name:      "empty array",
			statement: "SELECT $1::int[]",
			params:    []any{[]any{}},
			want:      "SELECT  '{}' ::int[]",
		},
		{
			name:      "arrays of the other scalar types",
			statement: "SELECT $1::bigint[], $2::float8[], $3::bool[]",
			params:    []any{[]any{int64(1), int64(-2)}, []any{1.5, -2.0}, []any{true, false}},
			want:      "SELECT  '{1,-2}' ::bigint[],  '{1.5,-2}' ::float8[],  '{t,f}' ::bool[]",
		},
		{
			name:      "map is written as JSON",
			statement: "SELECT $1::jsonb",
			params:    []any{map[string]any{"k": "it's", "n": 1}},
			want:      `SELECT  '{"k":"it''s","n":1}' ::jsonb`,
		},
		{
			name:      "array of maps is written as JSON array",
			statement: "SELECT $1::jsonb[]",
			params:    []any{[]any{map[string]any{"k": "it's"}, map[string]any{"n": 2}}},
			want:      `SELECT  E'{"{\\"k\\":\\"it''s\\"}","{\\"n\\":2}"}' ::jsonb[]`,
		},
		{
			name:      "array of maps with nil map element",
			statement: "SELECT $1::jsonb[]",
			params:    []any{[]any{map[string]any{"k": "a"}, map[string]any(nil)}},
			want:      `SELECT  E'{"{\\"k\\":\\"a\\"}",NULL}' ::jsonb[]`,
		},
		{
			name:      "time",
			statement: "SELECT $1::timestamptz",
			params:    []any{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
			want:      "SELECT  '2026-01-02 03:04:05Z' ::timestamptz",
		},
		{
			name:      "bytes",
			statement: "SELECT $1::bytea",
			params:    []any{[]byte{0x00, 0x27, 0x5c}},
			want:      `SELECT  E'\\x00275c' ::bytea`,
		},
		{
			name:      "not a number is text like any other value",
			statement: "SELECT $1::float8",
			params:    []any{math.NaN()},
			want:      "SELECT  'NaN' ::float8",
		},
		{
			name:      "placeholder text inside a value is not replaced again",
			statement: "SELECT $1, $2",
			params:    []any{"$2", "x"},
			want:      "SELECT  '$2' ,  'x' ",
		},
		{
			name:      "named arguments",
			statement: "SELECT f(a => @name::text, b => @count::int, c => @name)",
			params:    []any{pgx.NamedArgs{"name": "it's", "count": 3, "unused": "x"}},
			want:      "SELECT f(a =>  'it''s' ::text, b =>  '3' ::int, c =>  'it''s' )",
		},
		{
			name:      "named arguments with underscores and digits",
			statement: "SELECT f(top_k => @top_k::int, spec => @spec_id_2::text, extra => @_leading)",
			params:    []any{pgx.NamedArgs{"top_k": 10, "spec_id_2": "s1", "_leading": "ok"}},
			want:      "SELECT f(top_k =>  '10' ::int, spec =>  's1' ::text, extra =>  'ok' )",
		},
		{
			name:      "named arguments preserve at-sign operators",
			statement: "SELECT data @> @filter, other <@ @filter, doc @@ @query, @ -1, @- col, col |@| 1, @1, @",
			params:    []any{pgx.NamedArgs{"filter": map[string]any{"a": 1}, "query": "q"}},
			want:      `SELECT data @>  '{"a":1}' , other <@  '{"a":1}' , doc @@  'q' , @ -1, @- col, col |@| 1, @1, @`,
		},
		{
			name:      "named argument missing from the map is NULL",
			statement: "SELECT @missing",
			params:    []any{pgx.NamedArgs{}},
			want:      "SELECT  NULL ",
		},
		{
			name:      "at sign is an operator when the parameters are positional",
			statement: "SELECT @col, $1",
			params:    []any{"x"},
			want:      "SELECT @col,  'x' ",
		},
		{
			name:      "ambiguous literal after the last placeholder is allowed",
			statement: `SELECT * FROM t WHERE name LIKE $1 ESCAPE '\'`,
			params:    []any{"a%"},
			want:      `SELECT * FROM t WHERE name LIKE  'a%'  ESCAPE '\'`,
		},
		{
			name:      "word ending in e does not start an escape string",
			statement: `SELECT * FROM t WHERE name = $1 AND code LIKE'%\'`,
			params:    []any{"x"},
			want:      `SELECT * FROM t WHERE name =  'x'  AND code LIKE'%\'`,
		},
		{
			name:      "escaped quote in an escape string before a placeholder",
			statement: `SELECT E'it\'s', e'\\\'', $1`,
			params:    []any{"x"},
			want:      `SELECT E'it\'s', e'\\\'',  'x' `,
		},
		{
			name:      "escaped quote in a multiline escape string continuation",
			statement: "SELECT E'a'\n'b\\'', $1",
			params:    []any{"x"},
			want:      "SELECT E'a'\n'b\\'',  'x' ",
		},
		{
			name:      "escaped quote in a multiline escape string continuation with carriage return",
			statement: "SELECT E'a'\r'b\\'', $1",
			params:    []any{"x"},
			want:      "SELECT E'a'\r'b\\'',  'x' ",
		},
		{
			name:      "escaped quote in a multiline escape string continuation with line comment",
			statement: "SELECT E'a' -- comment\n 'b\\'', $1",
			params:    []any{"x"},
			want:      "SELECT E'a' -- comment\n 'b\\'',  'x' ",
		},
		{
			name:      "placeholder text inside an escape string with an escaped quote",
			statement: `SELECT E'escape string\' $2', $1`,
			params:    []any{"x"},
			want:      `SELECT E'escape string\' $2',  'x' `,
		},
		{
			name:      "string literal and placeholder with a word between them",
			statement: "SELECT 'a'\n||\n$1\nAS\n\"b\", $$c$$ $2",
			params:    []any{"x", "y"},
			want:      "SELECT 'a'\n||\n 'x' \nAS\n\"b\", $$c$$  'y' ",
		},
		{
			name:      "even number of backslashes before a quote is not ambiguous",
			statement: `SELECT '\\', E'\\', $1`,
			params:    []any{"x"},
			want:      `SELECT '\\', E'\\',  'x' `,
		},
		{
			name:      "backslash inside a literal away from a quote is not ambiguous",
			statement: `SELECT '\d+', $1`,
			params:    []any{"x"},
			want:      `SELECT '\d+',  'x' `,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Postgres(tc.statement, tc.params)
			if err != nil {
				t.Fatalf("Postgres() returned error: %v", err)
			}
			if got != tc.want {
				t.Errorf("Postgres() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// TestPostgresLeavesNonPlaceholders checks text that looks like a placeholder
// but is inside a literal, an identifier or a comment. The statement must come
// back with only the final placeholder replaced.
func TestPostgresLeavesNonPlaceholders(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
	}{
		{name: "string literal", prefix: `SELECT '$1', `},
		{name: "string literal with a doubled quote", prefix: `SELECT 'it''s $1', `},
		{name: "escape string with an escaped backslash", prefix: `SELECT E'a\\', '$1', `},
		{name: "word ending in e before a string", prefix: `SELECT a LIKE'$1', `},
		{name: "quoted identifier", prefix: `SELECT "a$1""b" FROM t WHERE x = `},
		{name: "line comment", prefix: "SELECT 1 -- $1 'x\n, "},
		{name: "line comment ended by a carriage return", prefix: "SELECT 1 -- $1\r, "},
		{name: "block comment", prefix: `SELECT 1 /* $1 ' */, `},
		{name: "nested block comment", prefix: `SELECT 1 /* a /* $1 */ ' $1 */, `},
		{name: "dollar quote without a tag", prefix: `SELECT $$ $1 ' $$, `},
		{name: "dollar quote with a tag", prefix: `SELECT $fn$ $1 $$ ' $fn$, `},
		{name: "dollar quote whose tag is a prefix of other text", prefix: `SELECT $a$ $ab$ $1 $a$, `},
		{name: "dollar sign inside an identifier", prefix: `SELECT a$1, b$c$, `},
		{name: "number followed by letters", prefix: `SELECT 1e5, 0x1F, 1_000, 1.5e-3, `},
		{name: "minus that is not a comment", prefix: `SELECT 1 - 2, '-- $1', `},
		{name: "slash that is not a comment", prefix: `SELECT 4 / 2 * 3, `},
		{name: "multi-byte identifier", prefix: `SELECT "é", é$1, `},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Postgres(tc.prefix+"$1", []any{"x"})
			if err != nil {
				t.Fatalf("Postgres() returned error: %v", err)
			}
			if want := tc.prefix + " 'x' "; got != want {
				t.Errorf("Postgres() =\n%s\nwant\n%s", got, want)
			}
		})
	}

	namedTests := []struct {
		name   string
		prefix string
	}{
		{name: "named in string literal", prefix: `SELECT '@p', `},
		{name: "named in string literal with a doubled quote", prefix: `SELECT 'it''s @p', `},
		{name: "named in escape string with an escaped backslash", prefix: `SELECT E'a\\', '@p', `},
		{name: "named in quoted identifier", prefix: `SELECT "a@p""b" FROM t WHERE x = `},
		{name: "named in line comment", prefix: "SELECT 1 -- @p 'x\n, "},
		{name: "named in block comment", prefix: `SELECT 1 /* @p ' */, `},
		{name: "named in nested block comment", prefix: `SELECT 1 /* a /* @p */ ' @p */, `},
		{name: "named in dollar quote without a tag", prefix: `SELECT $$ @p ' $$, `},
		{name: "named in dollar quote with a tag", prefix: `SELECT $fn$ @p $$ ' $fn$, `},
	}
	for _, tc := range namedTests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Postgres(tc.prefix+"@p", []any{pgx.NamedArgs{"p": "x"}})
			if err != nil {
				t.Fatalf("Postgres() returned error: %v", err)
			}
			if want := tc.prefix + " 'x' "; got != want {
				t.Errorf("Postgres() =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestPostgresErrors(t *testing.T) {
	const secret = "s3cret-value"
	const ambiguousLiteral = " follows a string literal without the E prefix that has a quote directly after an odd number of backslashes; " +
		"where that literal ends depends on standard_conforming_strings, so write it as an escape string, for example E'\\\\'"
	tests := []struct {
		name      string
		statement string
		params    []any
		wantErr   string
	}{
		{
			name:      "placeholder after an ambiguous standard string",
			statement: `SELECT * FROM t WHERE a LIKE $1 ESCAPE '\' AND b = $2`,
			params:    []any{secret, secret},
			wantErr:   "placeholder $2" + ambiguousLiteral,
		},
		{
			name:      "unterminated escape string continuation",
			statement: "SELECT E'a'\n'\\', $1",
			params:    []any{secret},
			wantErr:   "statement has an unterminated string literal",
		},
		{
			name:      "block comment does not continue an escape string",
			statement: "SELECT E'a' /* c */\n'\\', $1",
			params:    []any{secret},
			wantErr:   "placeholder $1" + ambiguousLiteral,
		},
		{
			name:      "same-line space does not continue an escape string",
			statement: "SELECT E'a' '\\', $1",
			params:    []any{secret},
			wantErr:   "placeholder $1" + ambiguousLiteral,
		},
		{
			name:      "named placeholder after an ambiguous string",
			statement: `SELECT '\', @name`,
			params:    []any{pgx.NamedArgs{"name": secret}},
			wantErr:   "placeholder @name" + ambiguousLiteral,
		},
		{
			name:      "placeholder on the line after a string literal",
			statement: "SELECT 'a'\n$1",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "placeholder after a string literal and a carriage return",
			statement: "SELECT 'a'\r$1",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "placeholder after a string literal and other white space",
			statement: "SELECT 'a'\t\f\v$1",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "string literal after a placeholder and other white space",
			statement: "SELECT $1\t\r\f\v'a'",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "placeholder after a string literal and comments",
			statement: "SELECT b'01' -- c\n /* c */ $1",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "placeholder after an escape string",
			statement: "SELECT E'a'\n$1",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "string literal on the line after a placeholder",
			statement: "SELECT $1\n'a'",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "escape string after a placeholder",
			statement: "SELECT $1 E'a'",
			params:    []any{secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "placeholder directly after a placeholder",
			statement: "SELECT $1$2",
			params:    []any{secret, secret},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "named placeholder on the line after a named placeholder",
			statement: "SELECT @first\n@second",
			params:    []any{pgx.NamedArgs{"first": secret, "second": secret}},
			wantErr:   "statement has a placeholder directly next to a string literal or another placeholder",
		},
		{
			name:      "dollar quote directly after a number with an exponent",
			statement: "SELECT 1e5$a$ $1 $a$, x$a$",
			params:    []any{secret},
			wantErr:   "statement has a '$' directly after a number",
		},
		{
			name:      "placeholder directly after a number",
			statement: "SELECT 1$1",
			params:    []any{secret},
			wantErr:   "statement has a '$' directly after a number",
		},
		{
			name:      "named parameter of an unsupported type",
			statement: "SELECT @name",
			params:    []any{pgx.NamedArgs{"name": struct{ S string }{secret}}},
			wantErr:   "parameter @name: unsupported type struct { S string }",
		},
		{
			name:      "placeholder beyond the parameters",
			statement: "SELECT $1, $2",
			params:    []any{secret},
			wantErr:   "statement uses a placeholder beyond the 1 parameter(s) given",
		},
		{
			name:      "placeholder zero",
			statement: "SELECT $0",
			params:    []any{secret},
			wantErr:   "statement uses a placeholder beyond the 1 parameter(s) given",
		},
		{
			name:      "placeholder number that overflows",
			statement: "SELECT $18446744073709551617",
			params:    []any{secret},
			wantErr:   "statement uses a placeholder beyond the 1 parameter(s) given",
		},
		{
			name:      "unused parameter",
			statement: "SELECT $1",
			params:    []any{secret, secret},
			wantErr:   "parameter $2 is not used by the statement",
		},
		{
			name:      "positional placeholder with named parameters",
			statement: "SELECT $1",
			params:    []any{pgx.NamedArgs{"name": secret}},
			wantErr:   "statement uses a positional placeholder, but the parameters are named",
		},
		{
			name:      "unterminated string",
			statement: "SELECT $1, 'abc",
			params:    []any{secret},
			wantErr:   "statement has an unterminated string literal",
		},
		{
			name:      "unterminated quoted identifier",
			statement: `SELECT $1 AS "abc`,
			params:    []any{secret},
			wantErr:   "statement has an unterminated quoted identifier",
		},
		{
			name:      "unterminated block comment",
			statement: "SELECT $1 /* /* */",
			params:    []any{secret},
			wantErr:   "statement has an unterminated block comment",
		},
		{
			name:      "unterminated dollar quote",
			statement: "SELECT $1, $a$ text $b$",
			params:    []any{secret},
			wantErr:   "statement has an unterminated dollar-quoted string",
		},
		{
			name:      "statement is not UTF-8",
			statement: "SELECT $1, '\xff'",
			params:    []any{secret},
			wantErr:   "statement is not valid UTF-8",
		},
		{
			name:      "statement has a NUL byte",
			statement: "SELECT $1, '\x00'",
			params:    []any{secret},
			wantErr:   "statement contains a NUL byte",
		},
		{
			name:      "value is not UTF-8",
			statement: "SELECT $1",
			params:    []any{secret + "\xff"},
			wantErr:   "parameter $1: value is not valid UTF-8",
		},
		{
			name:      "value has a NUL byte",
			statement: "SELECT $1",
			params:    []any{secret + "\x00"},
			wantErr:   "parameter $1: value contains a NUL byte",
		},
		{
			name:      "array element is not UTF-8",
			statement: "SELECT $1",
			params:    []any{[]any{secret + "\xff"}},
			wantErr:   "parameter $1: value is not valid UTF-8",
		},
		{
			name:      "unsupported type",
			statement: "SELECT $1",
			params:    []any{struct{ S string }{secret}},
			wantErr:   "parameter $1: unsupported type struct { S string }",
		},
		{
			name:      "array with elements of different types",
			statement: "SELECT $1",
			params:    []any{[]any{secret, 1}},
			wantErr:   "parameter $1: array has elements of different types (string and int)",
		},
		{
			name:      "array of arrays",
			statement: "SELECT $1",
			params:    []any{[]any{[]any{secret}}},
			wantErr:   "parameter $1: unsupported array element type []interface {}",
		},
		{
			name:      "map that JSON cannot encode",
			statement: "SELECT $1",
			params:    []any{map[string]any{secret: math.Inf(1)}},
			wantErr:   "parameter $1: map cannot be encoded as JSON",
		},
		{
			name:      "array of maps with map that JSON cannot encode",
			statement: "SELECT $1",
			params:    []any{[]any{map[string]any{secret: math.Inf(1)}}},
			wantErr:   "parameter $1: map cannot be encoded as JSON",
		},
		{
			name:      "array of maps with mixed element type",
			statement: "SELECT $1",
			params:    []any{[]any{map[string]any{"k": secret}, "x"}},
			wantErr:   "parameter $1: array has elements of different types (map[string]interface {} and string)",
		},
		{
			name:      "named parameters given with other parameters",
			statement: "SELECT $1, $2",
			params:    []any{pgx.NamedArgs{"name": secret}, secret},
			wantErr:   "parameter $1: unsupported type pgx.NamedArgs",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Postgres(tc.statement, tc.params)
			if err == nil {
				t.Fatalf("Postgres() = %q, want error %q", got, tc.wantErr)
			}
			// The whole message is compared, so that an error cannot carry
			// statement text along with it.
			if err.Error() != tc.wantErr {
				t.Errorf("Postgres() error = %q, want %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("Postgres() error = %q, which contains a parameter value", err)
			}
			if got != "" {
				t.Errorf("Postgres() returned %q together with an error", got)
			}
		})
	}
}

// FuzzQuotePostgresLiteral checks that PostgreSQL reads a quoted value back
// as the value, with nothing left over, under both settings of
// standard_conforming_strings.
func FuzzQuotePostgresLiteral(f *testing.F) {
	for _, seed := range []string{"", "a", "'", `\`, `\'`, `'\`, `\\'`, `''`, `\''`, "é\\'", "$$", "/*", "--", "E'", "\n"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if !utf8.ValidString(value) || strings.IndexByte(value, 0) >= 0 {
			t.Skip()
		}
		literal := quotePostgresLiteral(value)
		for _, standardConforming := range []bool{true, false} {
			decoded, rest, ok := readPgStringLiteral(literal, standardConforming)
			if !ok || rest != "" || decoded != value {
				t.Errorf("with standard_conforming_strings=%t PostgreSQL reads %s as %q followed by %q (ok=%t), want %q and nothing after it",
					standardConforming, literal, decoded, rest, ok, value)
			}
		}
	})
}

// FuzzPostgres checks that a value never ends up outside a string literal and
// never changes the SQL around it. The statement is encoded with the fuzzed
// value, which ends in a marker word, and with a harmless value. Each result
// is scanned the way PostgreSQL scans it under each setting of
// standard_conforming_strings. Once literals, quoted identifiers and comments
// are removed, the marker must not appear in what is left, and what is left
// must be the same for both values.
func FuzzPostgres(f *testing.F) {
	seeds := []struct{ statement, value string }{
		{"SELECT $1", "x"},
		{"SELECT $1", `\'; SELECT `},
		{"SELECT $1", `'; SELECT `},
		{`SELECT '\', $1`, "; SELECT "},
		{`SELECT '\'', $1`, "; SELECT "},
		{`SELECT E'\'', $1`, "'; SELECT "},
		{`SELECT E'a\\', $1`, `\`},
		{"SELECT E'a'\n'\\', $1", "; SELECT "},
		{`SELECT likE'\', $1`, "; SELECT "},
		{`SELECT $a$ $1 $a$, $1`, "$a$"},
		{`SELECT a$b$, ' $b$ ', $1`, "; SELECT "},
		{`SELECT 1 /* /* */ $1 */ , $1`, "*/"},
		{"SELECT 1 -- $1\n, $1", "\n"},
		{`SELECT "a""$1", $1`, `"`},
		{`SELECT U&'\0041', $1`, `\`},
		{`SELECT 1-$1`, "-1"},
		{`SELECT $1$1`, "x"},
		{`SELECT x'\', b'\', $1`, "; SELECT "},
		{`SELECT n'\', $1`, "; SELECT "},
		// The encoder rejects these, because the literal that replaces the
		// placeholder would continue the literal on the line before it.
		{"SELECT 'a'\n$1", "'; SELECT "},
		{"SELECT E'a'\n$1", "'; SELECT "},
		{"SELECT b'01'\n$1", "'; SELECT "},
		{"SELECT U&'a'\n$1 UESCAPE '!'", "d!0041"},
		{"SELECT $1\n'\\\\d'", `\`},
		// Versions of PostgreSQL read a '$' after a number differently.
		{"SELECT 1e5$a$ $1 $a$, x$a$", "$a$; SELECT "},
		{"SELECT 1$a$ ' $a$, $1", "x"},
		{"SELECT @p, '@p', $1", `\'; SELECT `},
		{`SELECT '\', @p`, "; SELECT "},
		{"SELECT @p", "x"},
		{"SELECT @p", `\'; SELECT `},
		{"SELECT @p", `'; SELECT `},
		{"SELECT @p, '@p'", `\'; SELECT `},
		{"SELECT 1 /* @p */ , @p", "*/"},
		{"SELECT 1 -- @p\n, @p", "\n"},
		{"SELECT $q$ @p $q$, @p", "$q$"},
		{"SELECT E'a'\n'b\\'', @p", `\'; SELECT `},
		{"SELECT $1 || 'a' || $1", `x' OR '1'='1`},
	}
	for _, seed := range seeds {
		f.Add(seed.statement, seed.value)
	}
	const marker = "INJECTED"
	// The ways a tool passes a string to the encoder.
	shapes := []struct {
		name   string
		params func(value string) []any
	}{
		{name: "positional", params: func(value string) []any { return []any{value} }},
		{name: "named", params: func(value string) []any { return []any{pgx.NamedArgs{"p": value}} }},
		{name: "array", params: func(value string) []any { return []any{[]any{value, "x"}} }},
		{name: "map", params: func(value string) []any { return []any{map[string]any{"k": value}} }},
		{name: "map array", params: func(value string) []any { return []any{[]any{map[string]any{"k": value}, map[string]any{"k": "x"}}} }},
	}
	f.Fuzz(func(t *testing.T, statement, value string) {
		if strings.Contains(statement, marker) {
			t.Skip()
		}
		value += " " + marker
		valueIsValid := utf8.ValidString(value) && strings.IndexByte(value, 0) < 0
		for _, shape := range shapes {
			harmless, harmlessErr := Postgres(statement, shape.params("x"))
			encoded, err := Postgres(statement, shape.params(value))
			if err != nil {
				// Only an invalid value may make the difference between an
				// error and none.
				if harmlessErr == nil && valueIsValid {
					t.Errorf("%s: the value causes an error: %v\nstatement: %q\nvalue:     %q", shape.name, err, statement, value)
				}
				continue
			}
			if harmlessErr != nil {
				t.Errorf("%s: the value removes an error: %v\nstatement: %q\nvalue:     %q", shape.name, harmlessErr, statement, value)
				continue
			}
			for _, standardConforming := range []bool{true, false} {
				sql := pgSQLOutsideLiterals(encoded, standardConforming)
				if strings.Contains(sql, marker) {
					t.Errorf("%s: with standard_conforming_strings=%t the value is read as SQL\nstatement: %q\nvalue:     %q\nencoded:   %q\nas SQL:    %q",
						shape.name, standardConforming, statement, value, encoded, sql)
				}
				if want := pgSQLOutsideLiterals(harmless, standardConforming); sql != want {
					t.Errorf("%s: with standard_conforming_strings=%t the value changes the SQL around it\nstatement: %q\nvalue:     %q\nencoded:   %q\nas SQL:    %q\nwant:      %q",
						shape.name, standardConforming, statement, value, encoded, sql, want)
				}
			}
		}
	})
}

// readPgStringLiteral reads one string literal from the start of sql the way
// PostgreSQL's lexer does and returns its value and the text after it. A
// literal that starts with E is an escape string. Any other literal is a
// standard string when standardConforming is true and an escape string when it
// is false.
//
// This is written separately from the scanner in postgres.go so that the tests
// do not check that code against itself.
func readPgStringLiteral(sql string, standardConforming bool) (value, rest string, ok bool) {
	escape := !standardConforming
	if strings.HasPrefix(sql, "E'") || strings.HasPrefix(sql, "e'") {
		escape = true
		sql = sql[1:]
	}
	if !strings.HasPrefix(sql, "'") {
		return "", sql, false
	}
	var b strings.Builder
	for i := 1; i < len(sql); i++ {
		switch {
		case sql[i] == '\'' && strings.HasPrefix(sql[i+1:], "'"):
			b.WriteByte('\'')
			i++
		case sql[i] == '\'':
			return b.String(), sql[i+1:], true
		case sql[i] == '\\' && escape:
			if i+1 >= len(sql) {
				return "", "", false
			}
			i++
			// Only the escapes the tests can produce are decoded. Anything
			// else stands for itself, which is also what PostgreSQL does for
			// a backslash before a character with no special meaning.
			b.WriteByte(sql[i])
		default:
			b.WriteByte(sql[i])
		}
	}
	return "", "", false
}

// pgSQLOutsideLiterals returns sql with every string literal, quoted
// identifier, dollar-quoted string and comment removed, scanning the way
// PostgreSQL's lexer does for the given setting of
// standard_conforming_strings. Whatever is left is what the server would run
// as SQL. Unterminated text at the end is treated as part of the literal or
// comment it is in.
func pgSQLOutsideLiterals(sql string, standardConforming bool) string {
	var out strings.Builder
	i := 0
	// skipString moves i past a string literal whose opening quote is at i.
	// escape says whether a backslash takes the next character with it, and
	// doubling whether two quotes in a row are a quote inside the literal (bit
	// and hex strings have neither). After the closing quote a line break
	// followed by another quote continues the same literal, as in PostgreSQL.
	skipString := func(escape, doubling bool) {
		i++
		for i < len(sql) {
			switch {
			case sql[i] == '\\' && escape:
				i += 2
			case sql[i] == '\'' && doubling && strings.HasPrefix(sql[i+1:], "'"):
				i += 2
			case sql[i] == '\'':
				i++
				if next, continued := pgStringContinuation(sql, i); continued {
					i = next
					continue
				}
				return
			default:
				i++
			}
		}
	}
	isWord := func(c byte) bool {
		return c == '_' || c >= 0x80 || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
	}
	for i < len(sql) {
		c := sql[i]
		switch {
		case c == '\'':
			skipString(!standardConforming, true)
		case c == '"':
			i++
			for i < len(sql) {
				if sql[i] == '"' {
					i++
					if i < len(sql) && sql[i] == '"' {
						i++
						continue
					}
					break
				}
				i++
			}
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' && sql[i] != '\r' {
				i++
			}
		case strings.HasPrefix(sql[i:], "/*"):
			depth := 0
			for i < len(sql) {
				if strings.HasPrefix(sql[i:], "/*") {
					depth++
					i += 2
				} else if strings.HasPrefix(sql[i:], "*/") {
					depth--
					i += 2
					if depth == 0 {
						break
					}
				} else {
					i++
				}
			}
		case c == '$':
			end := i + 1
			if end < len(sql) && isWord(sql[end]) {
				for end < len(sql) && (isWord(sql[end]) || ('0' <= sql[end] && sql[end] <= '9')) {
					end++
				}
			}
			if end < len(sql) && sql[end] == '$' {
				delimiter := sql[i : end+1]
				if n := strings.Index(sql[end+1:], delimiter); n >= 0 {
					i = end + 1 + n + len(delimiter)
				} else {
					i = len(sql)
				}
				continue
			}
			out.WriteByte(c)
			i++
		case isWord(c):
			start := i
			for i < len(sql) && (isWord(sql[i]) || sql[i] == '$' || ('0' <= sql[i] && sql[i] <= '9')) {
				i++
			}
			word := sql[start:i]
			if i < len(sql) && sql[i] == '\'' {
				switch word {
				case "e", "E":
					// The prefix is part of the literal.
					skipString(true, true)
					continue
				case "b", "B", "x", "X":
					// Bit and hex strings have no escapes and no doubled
					// quotes, under either setting.
					out.WriteString(word)
					skipString(false, false)
					continue
				}
			}
			out.WriteString(word)
		case '0' <= c && c <= '9':
			// A number with the letters that directly follow it. A '$' is not
			// part of it, so one that follows can start a dollar-quoted
			// string, which is the reading that hides the most text.
			for i < len(sql) && (isWord(sql[i]) || ('0' <= sql[i] && sql[i] <= '9')) {
				out.WriteByte(sql[i])
				i++
			}
		default:
			out.WriteByte(c)
			i++
		}
	}
	return out.String()
}

// pgStringContinuation reports whether the text at i, just after the closing
// quote of a string literal, continues that literal. PostgreSQL continues a
// literal across spaces and line comments, then a line break, then any mix of
// white space and line comments that end in a line break, then a quote. It
// returns the index just past that quote.
func pgStringContinuation(sql string, i int) (int, bool) {
	skipComment := func() {
		for i < len(sql) && sql[i] != '\n' && sql[i] != '\r' {
			i++
		}
	}
	for i < len(sql) {
		if strings.IndexByte(" \t\f\v", sql[i]) >= 0 {
			i++
		} else if strings.HasPrefix(sql[i:], "--") {
			skipComment()
		} else {
			break
		}
	}
	if i >= len(sql) || (sql[i] != '\n' && sql[i] != '\r') {
		return 0, false
	}
	for i < len(sql) {
		switch {
		case strings.IndexByte(" \t\f\v\n\r", sql[i]) >= 0:
			i++
		case strings.HasPrefix(sql[i:], "--"):
			skipComment()
			if i >= len(sql) {
				return 0, false
			}
		case sql[i] == '\'':
			return i + 1, true
		default:
			return 0, false
		}
	}
	return 0, false
}
