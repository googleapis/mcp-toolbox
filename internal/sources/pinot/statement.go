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

package pinot

import "strings"

// readOnlyKeywords are the statement types a read-only source accepts.
var readOnlyKeywords = map[string]bool{
	"SELECT":  true,
	"WITH":    true,
	"EXPLAIN": true,
}

// IsReadOnlyStatement reports whether statement is a query: zero or more SET
// options followed by a single SELECT, WITH or EXPLAIN statement.
//
// The check matters because the broker's SQL endpoint is not read-only:
// besides queries, it accepts "INSERT INTO ... FROM FILE", which schedules an
// ingestion task on the cluster. Anything this function cannot recognize as a
// query is rejected.
func IsReadOnlyStatement(statement string) bool {
	i := 0
	for {
		i = skipSpaceAndComments(statement, i)
		start := i
		for i < len(statement) && isWordByte(statement[i]) {
			i++
		}
		keyword := strings.ToUpper(statement[start:i])
		if keyword == "SET" {
			// A SET option ends at the next semicolon; the statement it
			// applies to follows.
			end, ok := statementEnd(statement, i)
			if !ok {
				return false
			}
			i = end + 1
			continue
		}
		if !readOnlyKeywords[keyword] {
			return false
		}
		// Only one statement may follow the SET options.
		end, ok := statementEnd(statement, i)
		if !ok {
			return true
		}
		return skipSpaceAndComments(statement, end+1) == len(statement)
	}
}

func isWordByte(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// skipSpaceAndComments returns the index of the first byte at or after i that
// is not whitespace, an opening parenthesis or part of a comment. Parentheses
// are skipped so that "(SELECT ...)" is read as a query.
func skipSpaceAndComments(s string, i int) int {
	for i < len(s) {
		switch {
		case s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '(':
			i++
		case strings.HasPrefix(s[i:], "--"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return len(s)
			}
			i += end + 1
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return len(s)
			}
			i += end + 4
		default:
			return i
		}
	}
	return i
}

// statementEnd returns the index of the semicolon that ends the statement
// containing position i, skipping semicolons inside string literals, quoted
// identifiers and comments. It reports false when there is none, or when a
// literal, identifier or comment is left open.
func statementEnd(s string, i int) (int, bool) {
	for i < len(s) {
		switch c := s[i]; {
		case c == ';':
			return i, true
		case c == '\'' || c == '"' || c == '`':
			// A doubled quote inside a literal or identifier is an escaped
			// quote, which the loop handles by closing and reopening it.
			end := strings.IndexByte(s[i+1:], c)
			if end < 0 {
				return 0, false
			}
			i += end + 2
		case strings.HasPrefix(s[i:], "--"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return 0, false
			}
			i += end + 1
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return 0, false
			}
			i += end + 4
		default:
			i++
		}
	}
	return 0, false
}
