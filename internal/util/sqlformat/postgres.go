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

// Package sqlformat writes parameter values into SQL text, for sources whose
// transport accepts one SQL string and has no bind parameters.
//
// Sources that can bind parameters must keep doing so. This package exists
// only for transports that cannot.
package sqlformat

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Postgres returns statement with each parameter placeholder replaced by a
// quoted literal, so that the result can be sent to PostgreSQL as plain text.
//
// Placeholders are positional ($1, $2, ...). When params holds a single
// pgx.NamedArgs they are named (@name) instead, with the rules pgx applies: a
// name missing from the map becomes NULL and unused names are ignored. With no
// params the statement is returned unchanged and unchecked.
//
// A nil value is written as NULL. Every other value is written as a quoted
// string literal, which PostgreSQL types from its context the way it types a
// parameter. This is what pgx does in its simple protocol mode.
//
// The result is read the same way whether the session's
// standard_conforming_strings is on or off, because that setting cannot be
// checked from here:
//
//   - A value is quoted as '...' when it has no backslash and as E'...' with
//     doubled backslashes when it has one, as libpq's PQescapeLiteral does.
//   - A placeholder is rejected when it follows a string literal without the
//     E prefix in which a quote comes directly after an odd number of
//     backslashes, such as '\'. Where such a literal ends depends on the
//     setting, so a value written after it could be read as SQL. Writing the
//     literal as E'\\' avoids this.
//
// Two more things are rejected because of what PostgreSQL would make of the
// result. PostgreSQL 15 and later accept neither with bound parameters:
//
//   - A placeholder with a string literal or another placeholder directly
//     before or after it. PostgreSQL joins string literals that only white
//     space with a line break separates, so the value would become part of
//     its neighbor.
//   - A '$' directly after a number, as in 1e5$a$. Versions of PostgreSQL
//     disagree on whether that starts a dollar-quoted string.
//
// With params, the statement and all values must be valid UTF-8 without NUL
// bytes. The session that receives the result must use the UTF8 client
// encoding.
//
// Errors never contain a parameter value, and nothing of the statement other
// than the name of a placeholder.
func Postgres(statement string, params []any) (string, error) {
	if len(params) == 0 {
		return statement, nil
	}
	if !utf8.ValidString(statement) {
		return "", errors.New("statement is not valid UTF-8")
	}
	if strings.IndexByte(statement, 0) >= 0 {
		return "", errors.New("statement contains a NUL byte")
	}

	e := &pgEncoder{src: statement, positional: params, used: make([]bool, len(params))}
	if len(params) == 1 {
		if named, ok := params[0].(pgx.NamedArgs); ok {
			e.named, e.isNamed, e.positional, e.used = named, true, nil, nil
		}
	}
	e.types = pgTypeMaps.Get().(*pgtype.Map)
	defer pgTypeMaps.Put(e.types)
	e.out.Grow(len(statement) + 16*len(params))

	if err := e.run(); err != nil {
		return "", err
	}
	for i, used := range e.used {
		if !used {
			return "", fmt.Errorf("parameter $%d is not used by the statement", i+1)
		}
	}
	return e.out.String(), nil
}

// pgTypeMaps holds pgtype maps for reuse. A map caches encode plans as it
// goes, so one map must not be used by two goroutines at once.
var pgTypeMaps = sync.Pool{New: func() any { return pgtype.NewMap() }}

// pgEncoder scans a statement with PostgreSQL's lexical rules and copies it
// to out, replacing the placeholders found outside string literals, quoted
// identifiers and comments.
type pgEncoder struct {
	src string
	out strings.Builder

	positional []any
	used       []bool
	named      pgx.NamedArgs
	isNamed    bool

	types *pgtype.Map

	// ambiguous is set once a string literal has been seen whose end depends
	// on standard_conforming_strings. From then on this scan and the server
	// may disagree about what is inside a literal, so no value is written.
	ambiguous bool
}

// The kinds of token that run tells apart.
const (
	pgOther  = iota // anything not listed below
	pgBlank         // white space or a comment
	pgString        // a string literal in quotes
	pgValue         // a placeholder, which a value has replaced
)

func (e *pgEncoder) run() error {
	src := e.src
	copied := 0 // src[:copied] has been written to out
	// previous is the kind of the last token that was not blank.
	previous := pgOther
	i := 0
	for i < len(src) {
		var err error
		kind := pgOther
		c := src[i]
		switch {
		case c == '\'':
			kind = pgString
			i, err = e.scanString(i+1, false)
		case c == '"':
			i, err = scanPgQuotedIdentifier(src, i+1)
		case c == '-' && strings.HasPrefix(src[i:], "--"):
			kind = pgBlank
			i = scanPgLineComment(src, i+2)
		case c == '/' && strings.HasPrefix(src[i:], "/*"):
			kind = pgBlank
			i, err = scanPgBlockComment(src, i+2)
		case c == '$' && i+1 < len(src) && isDigit(src[i+1]):
			kind = pgValue
			end, number := scanPgParamNumber(src, i+1)
			var literal string
			if literal, err = e.positionalLiteral(number); err == nil {
				e.replace(src[copied:i], literal)
				copied, i = end, end
			}
		case c == '$':
			i, err = scanPgDollarQuote(src, i)
		case c == '@' && e.isNamed && i+1 < len(src) && isNameStart(src[i+1]):
			kind = pgValue
			end := i + 2
			for end < len(src) && isNameContinue(src[end]) {
				end++
			}
			var literal string
			if literal, err = e.namedLiteral(src[i+1 : end]); err == nil {
				e.replace(src[copied:i], literal)
				copied, i = end, end
			}
		case isIdentStart(c):
			// Take the whole word, so that a '$' or an 'E' inside an
			// identifier does not look like a placeholder, a dollar quote or
			// the prefix of an escape string.
			end := i + 1
			for end < len(src) && isIdentContinue(src[end]) {
				end++
			}
			word := src[i:end]
			i = end
			if (word == "e" || word == "E") && strings.HasPrefix(src[i:], "'") {
				kind = pgString
				i, err = e.scanString(i+1, true)
			}
		case isDigit(c):
			// A number, with any letters that directly follow it (1e10, 0x1F).
			i++
			for i < len(src) && (isDigit(src[i]) || isIdentStart(src[i])) {
				i++
			}
			// PostgreSQL 15 and later reject 1e5$a$ as a malformed number.
			// Earlier versions read a number and the start of a dollar-quoted
			// string, or a number and a word that ends in '$', depending on
			// the letters. Rejecting every '$' here avoids telling them
			// apart, and 15 and later accept none of these forms.
			if i < len(src) && src[i] == '$' {
				err = errors.New("statement has a '$' directly after a number")
			}
		case isPgSpace(c):
			kind = pgBlank
			i++
		default:
			i++
		}
		if err != nil {
			return err
		}
		if kind == pgBlank {
			continue
		}
		// PostgreSQL joins two string literals into one when only white space
		// with a line break is between them. A value is written as a string
		// literal, so next to a literal or another value it would be joined
		// too. Comments and white space without a line break are treated the
		// same way here, to stay clear of that rule.
		if (kind == pgValue && previous != pgOther) || (kind == pgString && previous == pgValue) {
			return errors.New("statement has a placeholder directly next to a string literal or another placeholder")
		}
		previous = kind
	}
	e.out.WriteString(src[copied:])
	return nil
}

// replace writes the statement text that precedes a placeholder, then the
// literal that takes the placeholder's place. The spaces keep the literal from
// joining the text around it into another token.
func (e *pgEncoder) replace(before, literal string) {
	e.out.WriteString(before)
	e.out.WriteByte(' ')
	e.out.WriteString(literal)
	e.out.WriteByte(' ')
}

func (e *pgEncoder) positionalLiteral(number int) (string, error) {
	if e.isNamed {
		return "", errors.New("statement uses a positional placeholder, but the parameters are named")
	}
	if number < 1 || number > len(e.positional) {
		return "", fmt.Errorf("statement uses a placeholder beyond the %d parameter(s) given", len(e.positional))
	}
	if e.ambiguous {
		return "", errAmbiguousLiteral(fmt.Sprintf("$%d", number))
	}
	literal, err := pgLiteral(e.types, e.positional[number-1])
	if err != nil {
		return "", fmt.Errorf("parameter $%d: %w", number, err)
	}
	e.used[number-1] = true
	return literal, nil
}

func (e *pgEncoder) namedLiteral(name string) (string, error) {
	if e.ambiguous {
		return "", errAmbiguousLiteral("@" + name)
	}
	// As with pgx.NamedArgs, a name that is not in the map is NULL.
	literal, err := pgLiteral(e.types, e.named[name])
	if err != nil {
		return "", fmt.Errorf("parameter @%s: %w", name, err)
	}
	return literal, nil
}

func errAmbiguousLiteral(placeholder string) error {
	return fmt.Errorf("placeholder %s follows a string literal without the E prefix that has a quote directly after an odd number of backslashes; "+
		"where that literal ends depends on standard_conforming_strings, so write it as an escape string, for example E'\\\\'", placeholder)
}

// scanString returns the index just past the string literal whose content
// starts at start. escape says whether it is an escape string (E'...'), in
// which a backslash takes the next character with it.
//
// A quote directly after an odd number of backslashes ends a standard string
// and is an escaped quote in an escape string. PostgreSQL reads a literal
// without the E prefix as one or the other depending on
// standard_conforming_strings, so such a quote in such a literal marks the
// rest of the statement as ambiguous. Without one, a literal ends at the same
// place under either reading.
func (e *pgEncoder) scanString(start int, escape bool) (int, error) {
	src := e.src
	backslashes := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '\\':
			backslashes++
			continue
		case '\'':
			if backslashes%2 == 1 {
				if escape {
					break // an escaped quote
				}
				e.ambiguous = true
			}
			if i+1 < len(src) && src[i+1] == '\'' {
				i++ // a doubled quote
				break
			}
			if next, ok := scanPgStringContinuation(src, i+1); ok {
				i = next - 1
				break
			}
			return i + 1, nil
		}
		backslashes = 0
	}
	return 0, errors.New("statement has an unterminated string literal")
}

// scanPgStringContinuation reports whether src[start:], right after the
// closing quote of a string literal, continues that literal per PostgreSQL's
// scan.l {quotecontinue} rule (whitespace and '--' line comments containing at
// least one line break, followed by '\''). If so, it returns the index just
// past that opening quote.
func scanPgStringContinuation(src string, start int) (int, bool) {
	i := start
	seenNewline := false
	for i < len(src) {
		c := src[i]
		switch {
		case c == '\n' || c == '\r':
			seenNewline = true
			i++
		case isPgSpace(c):
			i++
		case c == '-' && strings.HasPrefix(src[i:], "--"):
			i = scanPgLineComment(src, i+2)
		case c == '\'' && seenNewline:
			return i + 1, true
		default:
			return 0, false
		}
	}
	return 0, false
}

// scanPgQuotedIdentifier returns the index just past the quoted identifier
// whose content starts at start.
func scanPgQuotedIdentifier(src string, start int) (int, error) {
	for i := start; i < len(src); i++ {
		if src[i] != '"' {
			continue
		}
		if i+1 < len(src) && src[i+1] == '"' {
			i++ // a doubled quote
			continue
		}
		return i + 1, nil
	}
	return 0, errors.New("statement has an unterminated quoted identifier")
}

// scanPgLineComment returns the index of the line break that ends the comment
// whose text starts at start, or the end of src.
func scanPgLineComment(src string, start int) int {
	if n := strings.IndexAny(src[start:], "\n\r"); n >= 0 {
		return start + n
	}
	return len(src)
}

// scanPgBlockComment returns the index just past the block comment whose text
// starts at start. Block comments nest in PostgreSQL.
func scanPgBlockComment(src string, start int) (int, error) {
	depth := 1
	for i := start; i+1 < len(src); i++ {
		switch src[i : i+2] {
		case "/*":
			depth++
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				return i + 1, nil
			}
		}
	}
	return 0, errors.New("statement has an unterminated block comment")
}

// scanPgParamNumber reads the digits of a positional placeholder starting at
// start and returns the index just past them and the number. A number too
// large to be a real parameter is returned as math.MaxInt32.
func scanPgParamNumber(src string, start int) (end, number int) {
	end = start
	for end < len(src) && isDigit(src[end]) {
		if number > (math.MaxInt32-9)/10 {
			number = math.MaxInt32
		} else {
			number = number*10 + int(src[end]-'0')
		}
		end++
	}
	return end, number
}

// scanPgDollarQuote is called with src[start] == '$'. If a dollar-quoted
// string ($$...$$ or $tag$...$tag$) starts there it returns the index just
// past it. Otherwise it returns the index after the '$'.
func scanPgDollarQuote(src string, start int) (int, error) {
	tagEnd := start + 1
	if tagEnd < len(src) && isDollarTagStart(src[tagEnd]) {
		tagEnd++
		for tagEnd < len(src) && isDollarTagContinue(src[tagEnd]) {
			tagEnd++
		}
	}
	if tagEnd >= len(src) || src[tagEnd] != '$' {
		return start + 1, nil
	}
	delimiter := src[start : tagEnd+1]
	body := tagEnd + 1
	n := strings.Index(src[body:], delimiter)
	if n < 0 {
		return 0, errors.New("statement has an unterminated dollar-quoted string")
	}
	return body + n + len(delimiter), nil
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// The characters PostgreSQL's lexer treats as white space. '\v' is one only
// from PostgreSQL 17, and is included so that no version sees less white
// space than this does.
func isPgSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isASCIILetter(c byte) bool { return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }

// PostgreSQL identifiers may hold any byte of a multi-byte character, and '$'
// after the first character.
func isIdentStart(c byte) bool    { return isASCIILetter(c) || c == '_' || c >= 0x80 }
func isIdentContinue(c byte) bool { return isIdentStart(c) || isDigit(c) || c == '$' }

// A dollar-quote tag follows the rules of an identifier without '$'.
func isDollarTagStart(c byte) bool    { return isIdentStart(c) }
func isDollarTagContinue(c byte) bool { return isIdentStart(c) || isDigit(c) }

// The characters pgx accepts in the name of a named argument.
func isNameStart(c byte) bool    { return isASCIILetter(c) || c == '_' }
func isNameContinue(c byte) bool { return isNameStart(c) || isDigit(c) }

// pgLiteral returns the SQL literal for one parameter value.
func pgLiteral(types *pgtype.Map, value any) (string, error) {
	text, isNull, err := pgText(types, value)
	if err != nil {
		return "", err
	}
	if isNull {
		return "NULL", nil
	}
	if !utf8.ValidString(text) {
		return "", errors.New("value is not valid UTF-8")
	}
	if strings.IndexByte(text, 0) >= 0 {
		return "", errors.New("value contains a NUL byte")
	}
	return quotePostgresLiteral(text), nil
}

// pgText returns the text PostgreSQL accepts as input for value, the way pgx
// encodes a simple protocol argument whose type the server has not given.
// pgx cannot encode []any or map[string]any without knowing the server type,
// so those are handled here: a []any as an array of its element type, and a
// map as JSON.
func pgText(types *pgtype.Map, value any) (text string, isNull bool, err error) {
	switch v := value.(type) {
	case nil:
		return "", true, nil
	case string:
		return v, false, nil
	case []any:
		if value, err = typedSlice(v); err != nil {
			return "", false, err
		}
	case map[string]any:
		encoded, err := json.Marshal(v)
		if err != nil {
			return "", false, errors.New("map cannot be encoded as JSON")
		}
		return string(encoded), false, nil
	}
	encoded, err := types.Encode(0, pgtype.TextFormatCode, value, nil)
	if err != nil {
		// pgx puts the value in its error text, so that error is not passed on.
		return "", false, fmt.Errorf("unsupported type %T", value)
	}
	if encoded == nil {
		return "", true, nil
	}
	return string(encoded), false, nil
}

// typedSlice converts a []any whose elements all have one of the types a tool
// parameter can have (scalar types or map[string]any) into a typed slice (or
// []json.RawMessage for map[string]any) that pgx encodes as a PostgreSQL array.
func typedSlice(values []any) (any, error) {
	if len(values) == 0 {
		return []string{}, nil
	}
	switch values[0].(type) {
	case string:
		return convertSlice[string](values)
	case int:
		return convertSlice[int](values)
	case int64:
		return convertSlice[int64](values)
	case float64:
		return convertSlice[float64](values)
	case bool:
		return convertSlice[bool](values)
	case map[string]any:
		return convertMapSlice(values)
	}
	return nil, fmt.Errorf("unsupported array element type %T", values[0])
}

func convertMapSlice(values []any) ([]json.RawMessage, error) {
	converted := make([]json.RawMessage, len(values))
	for i, value := range values {
		m, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("array has elements of different types (%T and %T)", values[0], value)
		}
		if m == nil {
			continue
		}
		encoded, err := json.Marshal(m)
		if err != nil {
			return nil, errors.New("map cannot be encoded as JSON")
		}
		converted[i] = encoded
	}
	return converted, nil
}

func convertSlice[T any](values []any) ([]T, error) {
	converted := make([]T, len(values))
	for i, value := range values {
		element, ok := value.(T)
		if !ok {
			return nil, fmt.Errorf("array has elements of different types (%T and %T)", values[0], value)
		}
		converted[i] = element
	}
	return converted, nil
}

var pgEscapeStringReplacer = strings.NewReplacer(`\`, `\\`, `'`, `''`)

// quotePostgresLiteral quotes s as a string literal that PostgreSQL reads as s
// whether standard_conforming_strings is on or off, the way libpq's
// PQescapeLiteral and the server's quote_literal do. A standard string without
// a backslash reads the same under both settings, and an escape string always
// treats a backslash as an escape.
//
// The caller must have checked that s is valid UTF-8 without NUL bytes.
func quotePostgresLiteral(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "E'" + pgEscapeStringReplacer.Replace(s) + "'"
}
