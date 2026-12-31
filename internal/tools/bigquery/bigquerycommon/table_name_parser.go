// Copyright 2025 Google LLC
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

package bigquerycommon

import (
	"fmt"
	"maps"
	"sort"
	"strings"
	"unicode"
)

// parserState defines the state of the SQL parser's state machine.
type parserState int

const (
	stateNormal parserState = iota
	// String states
	stateInSingleQuoteString
	stateInDoubleQuoteString
	stateInTripleSingleQuoteString
	stateInTripleDoubleQuoteString
	stateInRawSingleQuoteString
	stateInRawDoubleQuoteString
	stateInRawTripleSingleQuoteString
	stateInRawTripleDoubleQuoteString
	// Comment states
	stateInSingleLineCommentDash
	stateInSingleLineCommentHash
	stateInMultiLineComment
)

// SQL statement verbs
const (
	verbCreate = "create"
	verbAlter  = "alter"
	verbDrop   = "drop"
	verbUndrop = "undrop"
	verbGrant  = "grant"
	verbRevoke = "revoke"
	verbLoad   = "load"
	verbSelect = "select"
	verbInsert = "insert"
	verbUpdate = "update"
	verbDelete = "delete"
	verbMerge  = "merge"
	verbExport = "export"

	// tokenOther is a non-boundary sentinel for tokens that should not leave
	// lastToken empty (which is reserved for start-of-input, ';', and ':').
	tokenOther = "<other>"
)

var datasetLevelInformationSchemaViews = map[string]bool{
	"tables":                  true,
	"table_options":           true,
	"columns":                 true,
	"column_field_paths":      true,
	"views":                   true,
	"routines":                true,
	"routine_options":         true,
	"parameters":              true,
	"partitions":              true,
	"key_column_usage":        true,
	"table_constraints":       true,
	"check_constraints":       true,
	"referential_constraints": true,
	"search_indexes":          true,
	"vector_indexes":          true,
	"materialized_views":      true,
	"table_snapshots":         true,
}

// stmtBoundaryTokens are the tokens that can immediately precede the first
// keyword of a statement. A CALL in any of these positions is a procedure
// invocation, not a column or table named "call".
var stmtBoundaryTokens = map[string]bool{
	"": true, "begin": true, "then": true, "else": true, "do": true, "loop": true, "repeat": true,
}

// createModifiers are tokens that may appear between CREATE and the object type,
// e.g. CREATE OR REPLACE TEMP TABLE FUNCTION f().
var createModifiers = map[string]bool{
	"or": true, "replace": true, "temp": true, "temporary": true,
	"if": true, "not": true, "exists": true, "table": true,
	"aggregate": true, "external": true, "materialized": true,
}

// tableObjectPrevTokens are DDL/DCL/modifier tokens that legitimately precede
// TABLE, VIEW, or MODEL object names.
var tableObjectPrevTokens = map[string]bool{
	"create": true, "create or": true, "create or replace": true,
	"alter": true, "drop": true, "truncate": true,
	"on": true, "temp": true, "temporary": true, "external": true,
	"snapshot": true, "materialized": true,
}

// builtinTableFunctions are single-part built-in BigQuery table-valued functions
// that take table or subquery arguments inside parentheses.
var builtinTableFunctions = map[string]bool{
	"unnest":                    true,
	"vector_search":             true,
	"gap_fill":                  true,
	"appends":                   true,
	"changes":                   true,
	"graph_table":               true,
	"range_sessionize":          true,
	"external_object_transform": true,
}

var tableFollowsKeywords = map[string]bool{
	"from":   true,
	"join":   true,
	"update": true,
	"delete": true, // DELETE target_table (FROM is optional in GoogleSQL)
	"into":   true, // INSERT INTO, MERGE INTO
	"table":  true, // CREATE TABLE, ALTER TABLE
	"model":  true, // ML.GET_INSIGHTS(MODEL ...)
	"view":   true, // DROP VIEW ...
	"using":  true, // MERGE ... USING
	"insert": true, // INSERT my_table
	"merge":  true, // MERGE my_table
	"clone":  true, // CREATE TABLE ... CLONE source_table
	"copy":   true, // CREATE TABLE ... COPY source_table
}

var tableContextExitKeywords = map[string]bool{
	"where":     true,
	"group":     true, // GROUP BY
	"order":     true, // ORDER BY
	"having":    true,
	"limit":     true,
	"window":    true,
	"qualify":   true,
	"select":    true,
	"union":     true,
	"intersect": true,
	"except":    true,
	"on":        true, // JOIN ... ON
	"set":       true, // UPDATE ... SET
	"when":      true, // MERGE ... WHEN
}

var sqlStatementVerbs = map[string]bool{
	verbCreate: true,
	verbAlter:  true,
	verbDrop:   true,
	verbGrant:  true,
	verbRevoke: true,
	verbLoad:   true,
	verbSelect: true,
	verbInsert: true,
	verbUpdate: true,
	verbDelete: true,
	verbMerge:  true,
	verbExport: true,
}

var schemaOperationVerbs = map[string]bool{
	verbCreate: true,
	verbAlter:  true,
	verbDrop:   true,
	verbUndrop: true,
}

var nonAliasKeywords = map[string]bool{
	// Join keywords & modifiers
	"inner": true, "outer": true, "left": true, "right": true, "full": true, "cross": true, "join": true, "natural": true,
	// Query clauses & operators
	"where": true, "group": true, "order": true, "having": true, "limit": true, "offset": true,
	"window": true, "qualify": true, "union": true, "intersect": true, "except": true,
	"on": true, "using": true, "set": true, "when": true, "then": true, "else": true, "end": true, "case": true,
	"for": true, "system_time": true, "of": true, "tablesample": true, "pivot": true, "unpivot": true,
	"unnest": true, "asc": true, "desc": true, "nulls": true, "first": true, "last": true,
	"all": true, "distinct": true, "by": true, "and": true, "or": true, "not": true, "in": true, "is": true,
	"as": true, "like": true, "between": true, "range": true, "collate": true,
	// Data types
	"int64": true, "int": true, "smallint": true, "integer": true, "bigint": true, "tinyint": true, "byteint": true,
	"numeric": true, "bignumeric": true, "decimal": true, "bigdecimal": true,
	"float64": true, "string": true, "bytes": true, "bool": true, "boolean": true,
	"date": true, "datetime": true, "time": true, "timestamp": true, "interval": true,
	"geography": true, "json": true, "array": true, "struct": true,
}

func isReservedNonTableToken(k string) bool {
	return tableContextExitKeywords[k] || tableFollowsKeywords[k] || nonAliasKeywords[k] || k == "select" || k == "with"
}

const maxParseDepth = 64

// hasPrefix checks if the runes starting at offset match the given prefix.
func hasPrefix(r []rune, offset int, prefix string) bool {
	if offset+len(prefix) > len(r) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if r[offset+i] != rune(prefix[i]) {
			return false
		}
	}
	return true
}

// hasPrefixFold checks if the runes starting at offset match the given prefix, ignoring case (ASCII only).
func hasPrefixFold(r []rune, offset int, prefix string) bool {
	if offset+len(prefix) > len(r) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		rChar := r[offset+i]
		pChar := rune(prefix[i])
		if rChar >= 'A' && rChar <= 'Z' {
			rChar += 32
		}
		if pChar >= 'A' && pChar <= 'Z' {
			pChar += 32
		}
		if rChar != pChar {
			return false
		}
	}
	return true
}

// matchStringLiteralStart checks if runes[i:] begins a GoogleSQL string or bytes
// literal (including raw r/R, bytes b/B, and raw bytes br/rb prefixes) and returns
// the corresponding lexer state and prefix length to consume.
func matchStringLiteralStart(runes []rune, i int) (parserState, int, bool) {
	if i >= len(runes) {
		return stateNormal, 0, false
	}
	// 5-char raw bytes triple-quoted prefixes: br''', rb''', br""", rb"""
	if hasPrefixFold(runes, i, "br'''") || hasPrefixFold(runes, i, "rb'''") {
		return stateInRawTripleSingleQuoteString, 5, true
	}
	if hasPrefixFold(runes, i, `br"""`) || hasPrefixFold(runes, i, `rb"""`) {
		return stateInRawTripleDoubleQuoteString, 5, true
	}
	// 4-char raw string and non-raw bytes triple-quoted prefixes: r''', r""", b''', b"""
	if hasPrefixFold(runes, i, "r'''") {
		return stateInRawTripleSingleQuoteString, 4, true
	}
	if hasPrefixFold(runes, i, `r"""`) {
		return stateInRawTripleDoubleQuoteString, 4, true
	}
	if hasPrefixFold(runes, i, "b'''") {
		return stateInTripleSingleQuoteString, 4, true
	}
	if hasPrefixFold(runes, i, `b"""`) {
		return stateInTripleDoubleQuoteString, 4, true
	}
	// 3-char raw bytes single/double-quoted prefixes: br', rb', br", rb"
	if hasPrefixFold(runes, i, "br'") || hasPrefixFold(runes, i, "rb'") {
		return stateInRawSingleQuoteString, 3, true
	}
	if hasPrefixFold(runes, i, `br"`) || hasPrefixFold(runes, i, `rb"`) {
		return stateInRawDoubleQuoteString, 3, true
	}
	// 2-char raw string and non-raw bytes prefixes: r', r", b', b"
	if hasPrefixFold(runes, i, "r'") {
		return stateInRawSingleQuoteString, 2, true
	}
	if hasPrefixFold(runes, i, `r"`) {
		return stateInRawDoubleQuoteString, 2, true
	}
	if hasPrefixFold(runes, i, "b'") {
		return stateInSingleQuoteString, 2, true
	}
	if hasPrefixFold(runes, i, `b"`) {
		return stateInDoubleQuoteString, 2, true
	}
	// Unprefixed triple, single, and double quotes
	if hasPrefix(runes, i, "'''") {
		return stateInTripleSingleQuoteString, 3, true
	}
	if hasPrefix(runes, i, `"""`) {
		return stateInTripleDoubleQuoteString, 3, true
	}
	if runes[i] == '\'' {
		return stateInSingleQuoteString, 1, true
	}
	if runes[i] == '"' {
		return stateInDoubleQuoteString, 1, true
	}
	return stateNormal, 0, false
}

// ParseResult holds the outcome of a lexical scan of a query.
type ParseResult struct {
	// TableIDs are fully-qualified project.dataset.table references found in the query.
	TableIDs []string
	// DatasetIDs are fully-qualified project.dataset references found in dataset-targeted
	// statements such as GRANT/REVOKE ... ON SCHEMA or CREATE/ALTER/DROP EXTERNAL SCHEMA.
	DatasetIDs []string
	// UnqualifiedRefs are single-part table references (e.g. `FROM my_table`) that are
	// not known CTEs. Their dataset can only be resolved at execution time
	// (via the session's default dataset), so they cannot be statically validated.
	UnqualifiedRefs []string
}

// TableParserDetailed parses a SQL query and returns fully-qualified table IDs,
// dataset IDs, and single-part unqualified table references found in the query.
func TableParserDetailed(sql, defaultProjectID string) (ParseResult, error) {
	tableIDSet := make(map[string]struct{})
	datasetIDSet := make(map[string]struct{})
	unqualifiedCandidates := make(map[string]struct{})
	cteNames := make(map[string]struct{})
	runes := []rune(sql)

	if _, err := parseSQL(runes, defaultProjectID, tableIDSet, datasetIDSet, unqualifiedCandidates, cteNames, false, false, 0); err != nil {
		return ParseResult{}, err
	}

	tableIDs := make([]string, 0, len(tableIDSet))
	for id := range tableIDSet {
		tableIDs = append(tableIDs, id)
	}
	sort.Strings(tableIDs)

	datasetIDs := make([]string, 0, len(datasetIDSet))
	for id := range datasetIDSet {
		datasetIDs = append(datasetIDs, id)
	}
	sort.Strings(datasetIDs)

	unqualifiedRefs := make([]string, 0, len(unqualifiedCandidates))
	for ref := range unqualifiedCandidates {
		unqualifiedRefs = append(unqualifiedRefs, ref)
	}
	sort.Strings(unqualifiedRefs)

	return ParseResult{
		TableIDs:        tableIDs,
		DatasetIDs:      datasetIDs,
		UnqualifiedRefs: unqualifiedRefs,
	}, nil
}

// TableParser parses a SQL query and returns a list of table IDs that it references.
// It is intended as a conservative fallback for when a dry run cannot be performed or analyzed.
func TableParser(sql, defaultProjectID string) ([]string, error) {
	res, err := TableParserDetailed(sql, defaultProjectID)
	if err != nil {
		return nil, err
	}
	return res.TableIDs, nil
}

// parseSQL is the core recursive function that processes SQL strings.
// It uses a state machine to find table names, unqualified references, and check statement safety.
func parseSQL(
	runes []rune,
	defaultProjectID string,
	tableIDSet map[string]struct{},
	datasetIDSet map[string]struct{},
	unqualifiedCandidates map[string]struct{},
	cteNames map[string]struct{},
	inSubquery bool,
	startInFromClause bool,
	depth int,
) (int, error) {
	if depth > maxParseDepth {
		return 0, fmt.Errorf("query nesting is too deep to analyze safely (max %d levels)", maxParseDepth)
	}

	state := stateNormal
	expectingTable, expectingDataset, expectingCTE := startInFromClause, false, false
	inFromClause := startInFromClause
	pendingCreate := false
	justConsumedTVF := false
	caseDepth := 0
	parenDepth := 0
	bracketDepth := 0
	var tvfParenStack []int
	var lastTableKeyword, lastToken, statementVerb string
	if startInFromClause {
		lastTableKeyword = "from"
	}

	for i := 0; i < len(runes); {
		char := runes[i]

		switch state {
		case stateNormal:
			if hasPrefix(runes, i, "--") {
				state = stateInSingleLineCommentDash
				i += 2
				continue
			}
			if char == '#' {
				state = stateInSingleLineCommentHash
				i++
				continue
			}
			if hasPrefix(runes, i, "/*") {
				state = stateInMultiLineComment
				i += 2
				continue
			}
			if hasPrefix(runes, i, "|>") {
				expectingTable = false
				expectingCTE = false
				inFromClause = false
				lastTableKeyword = ""
				lastToken = "|>"
				justConsumedTVF = false
				if statementVerb == "with" && parenDepth == 0 {
					statementVerb = verbSelect
				}
				i += 2
				continue
			}
			if hasPrefix(runes, i, "=>") {
				lastToken = "=>"
				expectingTable = false
				justConsumedTVF = false
				i += 2
				continue
			}
			if char == ',' {
				if parenDepth == 0 && bracketDepth == 0 && inFromClause {
					expectingTable = true
					lastTableKeyword = "from"
				} else {
					expectingTable = false
					if parenDepth == 0 && bracketDepth == 0 && statementVerb == "with" {
						expectingCTE = true
					}
				}
				lastToken = ","
				justConsumedTVF = false
				i++
				continue
			}
			if char == '(' {
				if justConsumedTVF {
					justConsumedTVF = false
					parenDepth++
					tvfParenStack = append(tvfParenStack, parenDepth)
					lastToken = "("
					expectingTable = false
					i++
					continue
				}
				wasTableOrCTE := expectingTable || expectingCTE || lastToken == "as"
				isSubquery := isSubqueryStart(runes, i+1)
				if wasTableOrCTE || isSubquery {
					childStartsFromClause := expectingTable && (lastTableKeyword == "from" || lastTableKeyword == "join") && !isSubquery
					consumed, err := parseSQL(runes[i+1:], defaultProjectID, tableIDSet, datasetIDSet, unqualifiedCandidates, maps.Clone(cteNames), true, childStartsFromClause, depth+1)
					if err != nil {
						return 0, err
					}
					i += consumed + 1
					if wasTableOrCTE {
						expectingTable = false
						expectingCTE = false
					}
					lastToken = tokenOther
					continue
				}
				parenDepth++
				lastToken = "("
				expectingTable = false
				i++
				continue
			}
			if char == ')' {
				if parenDepth > 0 {
					if len(tvfParenStack) > 0 && tvfParenStack[len(tvfParenStack)-1] == parenDepth {
						tvfParenStack = tvfParenStack[:len(tvfParenStack)-1]
					}
					parenDepth--
					lastToken = tokenOther
					expectingTable = false
					justConsumedTVF = false
					i++
					continue
				}
				if inSubquery {
					return i + 1, nil
				}
			}
			if char == '[' {
				bracketDepth++
				lastToken = tokenOther
				expectingTable = false
				justConsumedTVF = false
				i++
				continue
			}
			if char == ']' {
				if bracketDepth > 0 {
					bracketDepth--
				}
				lastToken = tokenOther
				expectingTable = false
				justConsumedTVF = false
				i++
				continue
			}
			if char == ';' {
				statementVerb = ""
				lastToken = ""
				lastTableKeyword = ""
				expectingTable = false
				inFromClause = false
				expectingDataset = false
				expectingCTE = false
				pendingCreate = false
				justConsumedTVF = false
				caseDepth = 0
				parenDepth = 0
				bracketDepth = 0
				tvfParenStack = nil
				clear(cteNames)
				i++
				continue
			}
			if char == ':' && parenDepth == 0 && caseDepth == 0 && bracketDepth == 0 {
				lastToken = ""
				justConsumedTVF = false
				i++
				continue
			}

			// Raw and byte string prefixes must be checked before regular strings.
			if nextState, adv, ok := matchStringLiteralStart(runes, i); ok {
				lastToken = tokenOther
				expectingTable = false
				justConsumedTVF = false
				state = nextState
				i += adv
				continue
			}

			if unicode.IsLetter(char) || char == '`' || char == '_' {
				justConsumedTVF = false
				parts, consumed, err := parseIdentifierSequence(runes[i:])
				if err != nil {
					return 0, err
				}
				if consumed == 0 {
					i++
					continue
				}

				keyword := strings.ToLower(parts[0])
				fullID := strings.ToLower(strings.Join(parts, "."))
				isUnquotedSingle := len(parts) == 1 && runes[i] != '`'

				// Check for EXTERNAL_QUERY
				for _, part := range parts {
					if strings.EqualFold(part, "EXTERNAL_QUERY") {
						return 0, fmt.Errorf("EXTERNAL_QUERY is not allowed when dataset restrictions are in place")
					}
				}

				// Check for INFORMATION_SCHEMA
				infoSchemaIdx := -1
				for idx, part := range parts {
					if strings.EqualFold(part, "INFORMATION_SCHEMA") {
						infoSchemaIdx = idx
						break
					}
				}
				if infoSchemaIdx != -1 {
					viewName := parts[len(parts)-1]
					if !datasetLevelInformationSchemaViews[strings.ToLower(viewName)] {
						return 0, fmt.Errorf("querying non-dataset-level INFORMATION_SCHEMA view %q is not allowed when dataset restrictions are in place", viewName)
					}
					if infoSchemaIdx == 0 {
						return 0, fmt.Errorf("querying INFORMATION_SCHEMA views without a dataset prefix is not allowed when dataset restrictions are in place")
					}
					if infoSchemaIdx > 2 {
						return 0, fmt.Errorf("invalid INFORMATION_SCHEMA query path %q", strings.Join(parts, "."))
					}
					parts = parts[:infoSchemaIdx+1]
					fullID = strings.ToLower(strings.Join(parts, "."))
				}

				// Security check for restricted statements
				if isUnquotedSingle && keyword == "immediate" && lastToken == "execute" {
					return 0, fmt.Errorf("EXECUTE IMMEDIATE is not allowed when dataset restrictions are in place")
				}
				if isUnquotedSingle && keyword == "create" {
					pendingCreate = true
				} else if pendingCreate {
					if isUnquotedSingle && (keyword == "procedure" || keyword == "function") {
						kind := "CREATE " + strings.ToUpper(keyword)
						if keyword == "function" && lastToken == "table" {
							kind = "CREATE TABLE FUNCTION"
						}
						return 0, fmt.Errorf("unanalyzable statements like '%s' are not allowed", kind)
					}
					if !isUnquotedSingle || !createModifiers[keyword] {
						pendingCreate = false
					}
				}

				if isUnquotedSingle {
					if keyword == "case" {
						caseDepth++
					} else if keyword == "end" && caseDepth > 0 {
						caseDepth--
					}
				}

				isBoundary := stmtBoundaryTokens[lastToken]
				if caseDepth > 0 && (lastToken == "then" || lastToken == "else") {
					isBoundary = false
				}
				if isUnquotedSingle && keyword == "call" && isBoundary {
					return 0, fmt.Errorf("CALL is not allowed when dataset restrictions are in place")
				}

				prev := lastToken
				if prev == "create or" || prev == "create or replace" {
					prev = verbCreate
				}
				if isUnquotedSingle && schemaOperationVerbs[prev] && (keyword == "schema" || keyword == "dataset") {
					return 0, fmt.Errorf("dataset-level operations like '%s %s' are not allowed", strings.ToUpper(prev), strings.ToUpper(keyword))
				}

				if isUnquotedSingle && keyword == "set" &&
					statementVerb != verbUpdate && statementVerb != verbAlter && statementVerb != verbMerge {
					nextIdx, err := skipWhitespaceAndComments(runes, i+consumed)
					if err != nil {
						return 0, err
					}
					if hasPrefix(runes, nextIdx, "@@") {
						return 0, fmt.Errorf("session variable assignment ('SET @@') is not allowed when dataset restrictions are in place")
					}
					if nextIdx < len(runes) && runes[nextIdx] == '(' {
						hasSessionVar, err := containsSessionVarInTuple(runes, nextIdx)
						if err != nil {
							return 0, err
						}
						if hasSessionVar {
							return 0, fmt.Errorf("session variable assignment ('SET @@') is not allowed when dataset restrictions are in place")
						}
					}
				}

				// Skip FUNCTION in DROP TABLE FUNCTION [IF EXISTS] <name> so the routine name is parsed as the target.
				if expectingTable && isUnquotedSingle &&
					statementVerb == verbDrop && lastTableKeyword == "table" &&
					lastToken == "table" && keyword == "function" {
					nextIdx, err := skipWhitespaceAndComments(runes, i+consumed)
					if err != nil {
						return 0, err
					}
					if nextIdx < len(runes) && runes[nextIdx] != ';' {
						i += consumed
						continue
					}
				}

				// Skip IF [NOT] EXISTS so the name after CREATE/DROP/ALTER TABLE|VIEW|MODEL is parsed as the table.
				if expectingTable && isUnquotedSingle &&
					(lastTableKeyword == "table" || lastTableKeyword == "view" || lastTableKeyword == "model") &&
					((keyword == "if" && lastToken == lastTableKeyword) ||
						(keyword == "not" && lastToken == "if") ||
						(keyword == "exists" && (lastToken == "if" || lastToken == "not"))) {
					lastToken = keyword
					i += consumed
					continue
				}

				// Skip IF [NOT] EXISTS so the name after EXTERNAL SCHEMA is parsed as the dataset.
				if expectingDataset && isUnquotedSingle &&
					((keyword == "if" && lastToken == "schema") ||
						(keyword == "not" && lastToken == "if") ||
						(keyword == "exists" && (lastToken == "if" || lastToken == "not"))) {
					lastToken = keyword
					i += consumed
					continue
				}

				if expectingDataset {
					datasetID, err := formatDatasetID(parts, defaultProjectID)
					if err != nil {
						return 0, err
					}
					datasetIDSet[datasetID] = struct{}{}
					expectingDataset = false
					lastToken = tokenOther
					i += consumed
					continue
				}

				isKnownCTE := false
				if len(parts) == 1 {
					_, isKnownCTE = cteNames[fullID]
				}

				registeredCTE := false
				if expectingCTE {
					if isUnquotedSingle && keyword == "recursive" && lastToken == "with" {
						nextIdx, err := skipWhitespaceAndComments(runes, i+consumed)
						if err == nil && nextIdx < len(runes) && runes[nextIdx] != '(' && peekNextKeyword(runes, i+consumed) != "as" {
							lastToken = keyword
							i += consumed
							continue
						}
					}
					if len(parts) == 1 {
						cteNames[fullID] = struct{}{}
						isKnownCTE = true
					}
					expectingCTE = false
					registeredCTE = true
				}

				consumedTable := false
				if expectingTable {
					if isKnownCTE && lastTableKeyword != "call" {
						consumedTable = true
					} else if len(parts) >= 2 {
						tableID, err := formatTableID(parts, defaultProjectID)
						if err != nil {
							return 0, err
						}
						if tableID != "" {
							// If it's a system function (AI.FORECAST, etc.), don't treat it as a table.
							isSystem := false
							p := strings.Split(tableID, ".")
							if len(p) == 3 && IsSystemResource(p[1], p[2]) {
								isSystem = true
							}
							if !isSystem {
								tableIDSet[tableID] = struct{}{}
							}
						}
						consumedTable = true
					} else if len(parts) == 1 {
						isTVFPosition := lastTableKeyword == "from" || lastTableKeyword == "join" || lastTableKeyword == "using" || lastTableKeyword == "call"
						if isTVFPosition && isUnquotedSingle && builtinTableFunctions[keyword] {
							nextIdx, err := skipWhitespaceAndComments(runes, i+consumed)
							if err != nil {
								return 0, err
							}
							if nextIdx < len(runes) && runes[nextIdx] == '(' {
								consumedTable = true
							} else if !isReservedNonTableToken(keyword) {
								unqualifiedCandidates[strings.ToLower(parts[0])] = struct{}{}
								consumedTable = true
							}
						} else if runes[i] == '`' || !isReservedNonTableToken(keyword) {
							unqualifiedCandidates[strings.ToLower(parts[0])] = struct{}{}
							consumedTable = true
						}
					}
					expectingTable = false
				}

				justConsumedTVF = false
				if consumedTable {
					if parenDepth == 0 &&
						(lastTableKeyword == "from" || lastTableKeyword == "join" || lastTableKeyword == "using" || lastTableKeyword == "call") {
						justConsumedTVF = true
					}
				} else if !registeredCTE && (len(parts) >= 2 || (isUnquotedSingle && builtinTableFunctions[keyword])) {
					justConsumedTVF = true
				}

				if registeredCTE || consumedTable {
					lastToken = tokenOther
				} else if isUnquotedSingle {
					if keyword == "drop" && lastToken == "|>" && parenDepth == 0 {
						// Pipe SQL `|> DROP col` drops columns, not schema/table objects.
						lastToken = tokenOther
						i += consumed
						continue
					}
					if keyword == "with" {
						if parenDepth == 0 && (statementVerb == "" || lastToken == "as" || lastToken == "|>" || statementVerb == verbInsert) {
							expectingCTE = true
							statementVerb = "with"
						}
					} else if keyword == "call" && lastToken == "|>" && parenDepth == 0 {
						expectingTable = true
						lastTableKeyword = "call"
					} else if keyword == "as" {
						expectingTable = false
					} else if keyword == "schema" &&
						(((statementVerb == verbGrant || statementVerb == verbRevoke) && (lastToken == "on" || lastToken == "external")) ||
							(schemaOperationVerbs[statementVerb] && lastToken == "external")) {
						expectingDataset = true
						expectingTable = false
					} else if keyword == "overwrite" && statementVerb == verbLoad {
						expectingTable = true
						if parenDepth == 0 {
							lastTableKeyword = keyword
						}
					} else if _, ok := tableFollowsKeywords[keyword]; ok {
						inTVFArgs := len(tvfParenStack) > 0 && parenDepth == tvfParenStack[len(tvfParenStack)-1] &&
							(lastToken == "(" || lastToken == "," || lastToken == "=>")
						enterTable := true
						switch keyword {
						case "from":
							enterTable = parenDepth == 0 && lastToken != "is distinct" &&
								statementVerb != verbRevoke && statementVerb != verbLoad
						case "insert", "update", "delete":
							enterTable = isBoundary && statementVerb != verbMerge
						case "merge":
							enterTable = isBoundary
						case "table":
							enterTable = tableObjectPrevTokens[lastToken] || inTVFArgs
						case "model":
							enterTable = tableObjectPrevTokens[lastToken] || lastToken == "export" || inTVFArgs
						case "view":
							enterTable = tableObjectPrevTokens[lastToken]
						}
						if enterTable {
							expectingTable = true
							if parenDepth == 0 {
								lastTableKeyword = keyword
								if keyword == "from" {
									inFromClause = true
									if statementVerb == "with" {
										statementVerb = verbSelect
									}
								}
							}
						}
					} else if _, ok := tableContextExitKeywords[keyword]; ok {
						expectingTable = false
						if parenDepth == 0 {
							lastTableKeyword = ""
							if keyword != "on" {
								inFromClause = false
							}
						}
					}
					if lastToken == "create" && keyword == "or" {
						lastToken = "create or"
					} else if lastToken == "create or" && keyword == "replace" {
						lastToken = "create or replace"
					} else if lastToken == "is" && keyword == "not" {
						lastToken = "is not"
					} else if (lastToken == "is" || lastToken == "is not") && keyword == "distinct" {
						lastToken = "is distinct"
					} else {
						lastToken = keyword
					}
					// Also track statement verb for schema checks
					if sqlStatementVerbs[keyword] {
						if statementVerb == "" || statementVerb == "with" || (statementVerb == verbInsert && keyword == verbSelect) {
							statementVerb = keyword
						}
					}
				} else {
					lastToken = tokenOther
				}
				i += consumed
				continue
			}
			if !unicode.IsSpace(char) {
				lastToken = tokenOther
				expectingTable = false
				justConsumedTVF = false
			}
			i++
		case stateInSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '\'' {
				state = stateNormal
			}
			i++
		case stateInDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '"' {
				state = stateNormal
			}
			i++
		case stateInTripleSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, "'''") {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		case stateInTripleDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, `"""`) {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		case stateInSingleLineCommentDash, stateInSingleLineCommentHash:
			if char == '\n' || char == '\r' {
				state = stateNormal
			}
			i++
		case stateInMultiLineComment:
			if hasPrefix(runes, i, "*/") {
				state = stateNormal
				i += 2
			} else {
				i++
			}
		case stateInRawSingleQuoteString:
			// In GoogleSQL, backslash escapes the following character for literal
			// termination even in raw strings and raw bytes (e.g. r'\'' or br'\'').
			if char == '\\' {
				i += 2
				continue
			}
			if char == '\'' {
				state = stateNormal
			}
			i++
		case stateInRawDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '"' {
				state = stateNormal
			}
			i++
		case stateInRawTripleSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, "'''") {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		case stateInRawTripleDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, `"""`) {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		}
	}
	switch state {
	case stateNormal, stateInSingleLineCommentDash, stateInSingleLineCommentHash:
	default:
		return 0, fmt.Errorf("unclosed string literal or multiline comment")
	}
	if inSubquery {
		return 0, fmt.Errorf("unclosed subquery parenthesis")
	}
	return len(runes), nil
}

// IsAnyTableExplicitlyReferenced performs a lexical audit of the SQL to see if any of the target tables
// are explicitly named as identifiers. It correctly ignores names inside comments or strings.
func IsAnyTableExplicitlyReferenced(sql, defaultProjectID string, targetTableIDs []string) (bool, error) {
	type targetInfo struct {
		cleanTarget string
	}
	targets := make([]targetInfo, 0, len(targetTableIDs))
	for _, id := range targetTableIDs {
		lower := strings.ToLower(id)
		targets = append(targets, targetInfo{
			cleanTarget: strings.ReplaceAll(lower, "`", ""),
		})
	}
	cleanDefaultProjectID := strings.ReplaceAll(strings.ToLower(defaultProjectID), "`", "")

	runes := []rune(sql)
	state := stateNormal

	for i := 0; i < len(runes); {
		char := runes[i]

		switch state {
		case stateNormal:
			if hasPrefix(runes, i, "--") {
				state = stateInSingleLineCommentDash
				i += 2
				continue
			}
			if char == '#' {
				state = stateInSingleLineCommentHash
				i++
				continue
			}
			if hasPrefix(runes, i, "/*") {
				state = stateInMultiLineComment
				i += 2
				continue
			}

			// Handle various BigQuery string and bytes literal formats.
			if nextState, adv, ok := matchStringLiteralStart(runes, i); ok {
				state = nextState
				i += adv
				continue
			}

			if unicode.IsLetter(char) || char == '`' || char == '_' {
				parts, consumed, err := parseIdentifierSequence(runes[i:])
				if err != nil {
					return false, err
				}
				if consumed > 0 {
					fullID := strings.ToLower(strings.Join(parts, "."))
					for _, target := range targets {
						cleanTarget := target.cleanTarget
						if matchesTableTarget(fullID, cleanTarget) {
							return true, nil
						}
						// Try matching with the default project ID prefix.
						if cleanDefaultProjectID != "" {
							withDefault := cleanDefaultProjectID + "." + fullID
							if matchesTableTarget(withDefault, cleanTarget) {
								return true, nil
							}
						}
					}
					i += consumed
					continue
				}
			}

		case stateInSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '\'' {
				state = stateNormal
			}
		case stateInDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '"' {
				state = stateNormal
			}
		case stateInTripleSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, "'''") {
				state = stateNormal
				i += 3
				continue
			}
		case stateInTripleDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, `"""`) {
				state = stateNormal
				i += 3
				continue
			}
		case stateInSingleLineCommentDash, stateInSingleLineCommentHash:
			if char == '\n' || char == '\r' {
				state = stateNormal
			}
		case stateInMultiLineComment:
			if hasPrefix(runes, i, "*/") {
				state = stateNormal
				i += 2
				continue
			}
		case stateInRawSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '\'' {
				state = stateNormal
			}
		case stateInRawDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '"' {
				state = stateNormal
			}
		case stateInRawTripleSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, "'''") {
				state = stateNormal
				i += 3
				continue
			}
		case stateInRawTripleDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, `"""`) {
				state = stateNormal
				i += 3
				continue
			}
		}
		i++
	}

	switch state {
	case stateNormal, stateInSingleLineCommentDash, stateInSingleLineCommentHash:
	default:
		return false, fmt.Errorf("unclosed string literal or multiline comment")
	}

	return false, nil
}

// matchesTableTarget checks whether an identifier (already lowercased and
// stripped of backticks) matches a target table ID exactly, as a column
// reference prefix, or as a BigQuery wildcard table prefix (e.g. events_*).
func matchesTableTarget(candidate, cleanTarget string) bool {
	if candidate == cleanTarget || strings.HasPrefix(candidate, cleanTarget+".") {
		return true
	}
	if strings.HasSuffix(candidate, "*") {
		prefix := strings.TrimSuffix(candidate, "*")
		// Require at least project.dataset. prefix (2 dots) before wildcard matching
		// so bare "*" or unqualified prefixes do not match unrelated tables.
		if strings.Count(prefix, ".") >= 2 && strings.HasPrefix(cleanTarget, prefix) {
			return true
		}
	}
	return false
}

// findLineEnd returns the index of the first '\n' or '\r' in runes, or -1 if none.
func findLineEnd(runes []rune) int {
	for i, r := range runes {
		if r == '\n' || r == '\r' {
			return i
		}
	}
	return -1
}

// skipWhitespaceAndComments advances offset past any whitespace, block comments,
// and single-line comments starting at runes[offset].
func skipWhitespaceAndComments(runes []rune, offset int) (int, error) {
	for offset < len(runes) {
		original := offset
		for offset < len(runes) && unicode.IsSpace(runes[offset]) {
			offset++
		}
		if hasPrefix(runes, offset, "/*") {
			endIdx := indexRunes(runes[offset+2:], "*/")
			if endIdx == -1 {
				return 0, fmt.Errorf("unclosed string literal or multiline comment")
			}
			offset += 2 + endIdx + 2
		} else if hasPrefix(runes, offset, "--") || (offset < len(runes) && runes[offset] == '#') {
			endIdx := findLineEnd(runes[offset:])
			if endIdx != -1 {
				offset += endIdx + 1
			} else {
				offset = len(runes)
			}
		}
		if offset == original {
			break
		}
	}
	return offset, nil
}

// parseIdentifierSequence parses a sequence of dot-separated identifiers.
// It returns the parts of the identifier, the number of characters consumed, and an error.
func parseIdentifierSequence(runes []rune) ([]string, int, error) {
	var parts []string
	var totalConsumed int
	for {
		var err error
		// Skip whitespace and comments before identifier part
		totalConsumed, err = skipWhitespaceAndComments(runes, totalConsumed)
		if err != nil {
			return nil, 0, err
		}
		if totalConsumed >= len(runes) {
			break
		}

		var part string
		var consumed int

		if runes[totalConsumed] == '`' {
			end := indexRunes(runes[totalConsumed+1:], "`")
			if end == -1 {
				return nil, 0, fmt.Errorf("unclosed backtick identifier")
			}
			part = string(runes[totalConsumed+1 : totalConsumed+end+1])
			if strings.ContainsRune(part, '\\') {
				return nil, 0, fmt.Errorf("backslash escapes in backtick identifiers are not allowed")
			}
			consumed = end + 2
		} else if unicode.IsLetter(runes[totalConsumed]) || runes[totalConsumed] == '_' || (len(parts) > 0 && unicode.IsNumber(runes[totalConsumed])) {
			end := totalConsumed
			for end < len(runes) && (unicode.IsLetter(runes[end]) || unicode.IsNumber(runes[end]) || runes[end] == '_' || (runes[end] == '-' && (end+1 >= len(runes) || runes[end+1] != '-'))) {
				end++
			}
			part = string(runes[totalConsumed:end])
			consumed = end - totalConsumed
		} else {
			break
		}

		parts = append(parts, strings.Split(part, ".")...)
		totalConsumed += consumed

		// Skip whitespace and comments between parts (before potential dot)
		totalConsumed, err = skipWhitespaceAndComments(runes, totalConsumed)
		if err != nil {
			return nil, 0, err
		}

		if totalConsumed >= len(runes) || runes[totalConsumed] != '.' {
			break
		}
		totalConsumed++
	}

	return parts, totalConsumed, nil
}

func formatTableID(parts []string, defaultProjectID string) (string, error) {
	if len(parts) == 4 && strings.Contains(parts[1], ":") {
		parts = []string{parts[0] + "." + parts[1], parts[2], parts[3]}
	}
	if len(parts) < 2 || len(parts) > 3 {
		// Not a table identifier (could be a CTE, column, etc.).
		return "", nil
	}

	if len(parts) == 3 { // project.dataset.table
		return strings.Join(parts, "."), nil
	}

	// dataset.table
	if defaultProjectID == "" {
		return "", fmt.Errorf("query contains table '%s' without project ID, and no default project ID is provided", strings.Join(parts, "."))
	}
	return fmt.Sprintf("%s.%s", defaultProjectID, strings.Join(parts, ".")), nil
}

func formatDatasetID(parts []string, defaultProjectID string) (string, error) {
	if len(parts) == 3 && strings.Contains(parts[1], ":") {
		parts = []string{parts[0] + "." + parts[1], parts[2]}
	}
	if len(parts) == 0 || len(parts) > 2 {
		return "", fmt.Errorf("invalid dataset identifier %q", strings.Join(parts, "."))
	}
	if len(parts) == 2 { // project.dataset
		return strings.Join(parts, "."), nil
	}
	// dataset
	if defaultProjectID == "" {
		return "", fmt.Errorf("query contains dataset '%s' without project ID, and no default project ID is provided", parts[0])
	}
	return fmt.Sprintf("%s.%s", defaultProjectID, parts[0]), nil
}

// peekNextKeyword returns the lowercased unquoted single-part identifier immediately
// following offset (after whitespace and SQL comments), or "" if none is present.
func peekNextKeyword(runes []rune, offset int) string {
	nextIdx, err := skipWhitespaceAndComments(runes, offset)
	if err != nil || nextIdx >= len(runes) {
		return ""
	}
	if !unicode.IsLetter(runes[nextIdx]) && runes[nextIdx] != '_' {
		return ""
	}
	parts, consumed, err := parseIdentifierSequence(runes[nextIdx:])
	if err != nil || consumed == 0 || len(parts) != 1 {
		return ""
	}
	return strings.ToLower(parts[0])
}

// containsSessionVarInTuple scans a parenthesized SET target tuple starting at
// runes[openParenIdx] == '(' and reports whether it contains a session variable
// reference (@@...), skipping nested parentheses, literals, and SQL comments.
func containsSessionVarInTuple(runes []rune, openParenIdx int) (bool, error) {
	if openParenIdx >= len(runes) || runes[openParenIdx] != '(' {
		return false, nil
	}
	state := stateNormal
	depth := 1
	found := false
	for i := openParenIdx + 1; i < len(runes); {
		char := runes[i]
		switch state {
		case stateNormal:
			if hasPrefix(runes, i, "--") {
				state = stateInSingleLineCommentDash
				i += 2
				continue
			}
			if char == '#' {
				state = stateInSingleLineCommentHash
				i++
				continue
			}
			if hasPrefix(runes, i, "/*") {
				state = stateInMultiLineComment
				i += 2
				continue
			}
			if nextState, adv, ok := matchStringLiteralStart(runes, i); ok {
				state = nextState
				i += adv
				continue
			}
			if char == '`' {
				end := indexRunes(runes[i+1:], "`")
				if end == -1 {
					return false, fmt.Errorf("unclosed backtick identifier")
				}
				i += end + 2
				continue
			}
			if hasPrefix(runes, i, "@@") {
				found = true
				i += 2
				continue
			}
			if char == '(' {
				depth++
				i++
				continue
			}
			if char == ')' {
				depth--
				if depth == 0 {
					return found, nil
				}
				i++
				continue
			}
			i++
		case stateInSingleQuoteString, stateInRawSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '\'' {
				state = stateNormal
			}
			i++
		case stateInDoubleQuoteString, stateInRawDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if char == '"' {
				state = stateNormal
			}
			i++
		case stateInTripleSingleQuoteString, stateInRawTripleSingleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, "'''") {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		case stateInTripleDoubleQuoteString, stateInRawTripleDoubleQuoteString:
			if char == '\\' {
				i += 2
				continue
			}
			if hasPrefix(runes, i, `"""`) {
				state = stateNormal
				i += 3
			} else {
				i++
			}
		case stateInSingleLineCommentDash, stateInSingleLineCommentHash:
			if char == '\n' || char == '\r' {
				state = stateNormal
			}
			i++
		case stateInMultiLineComment:
			if hasPrefix(runes, i, "*/") {
				state = stateNormal
				i += 2
			} else {
				i++
			}
		}
	}
	switch state {
	case stateNormal, stateInSingleLineCommentDash, stateInSingleLineCommentHash:
		return false, fmt.Errorf("unclosed parenthesis in SET statement")
	default:
		return false, fmt.Errorf("unclosed string literal or multiline comment")
	}
}

func indexRunes(r []rune, sub string) int {
	subRunes := []rune(sub)
	if len(subRunes) == 0 {
		return 0
	}
	for i := 0; i <= len(r)-len(subRunes); i++ {
		match := true
		for j := 0; j < len(subRunes); j++ {
			if r[i+j] != subRunes[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// isSubqueryStart checks if the runes starting at offset begin a subquery
// (i.e., after skipping whitespace, SQL comments, and nested opening parentheses,
// the first identifier is SELECT, WITH, or FROM).
func isSubqueryStart(runes []rune, offset int) bool {
	i := offset
	for i < len(runes) {
		original := i
		for i < len(runes) && (unicode.IsSpace(runes[i]) || runes[i] == '(') {
			i++
		}
		if hasPrefix(runes, i, "/*") {
			endIdx := indexRunes(runes[i+2:], "*/")
			if endIdx == -1 {
				return false
			}
			i += 2 + endIdx + 2
		} else if hasPrefix(runes, i, "--") || (i < len(runes) && runes[i] == '#') {
			endIdx := findLineEnd(runes[i:])
			if endIdx == -1 {
				return false
			}
			i += endIdx + 1
		}
		if i == original {
			break
		}
	}
	if i >= len(runes) || runes[i] == '`' {
		return false
	}
	parts, consumed, err := parseIdentifierSequence(runes[i:])
	if err != nil || consumed == 0 || len(parts) != 1 {
		return false
	}
	kw := strings.ToLower(parts[0])
	return kw == "select" || kw == "with" || kw == "from"
}
