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

package tools

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/util/orderedmap"
)

// FormatTabular renders tabular results (slices of orderedmap.Row or map[string]any)
// in the requested OutputFormat ("csv" or "markdown"). If format is empty/"json"
// or results is not tabular, it returns ("", false, nil) so callers can use the
// standard JSON serialization path.
func FormatTabular(results any, format OutputFormat) (string, bool, error) {
	if format == "" || format == OutputFormatJSON {
		return "", false, nil
	}
	if format != OutputFormatCSV && format != OutputFormatMarkdown {
		return "", false, fmt.Errorf("unsupported output format: %q", format)
	}

	headers, rows, ok := extractTable(results)
	if !ok {
		return "", false, nil
	}
	if len(headers) == 0 || len(rows) == 0 {
		return "", true, nil
	}

	switch format {
	case OutputFormatCSV:
		out, err := renderCSV(headers, rows)
		if err != nil {
			return "", true, err
		}
		return out, true, nil
	case OutputFormatMarkdown:
		return renderMarkdown(headers, rows), true, nil
	default:
		return "", false, nil
	}
}

// FormatMCPTexts converts a tool invocation result into MCP TextContent text
// entries according to the configured OutputFormat. Tabular results formatted as
// csv or markdown are returned as a single text entry; all other cases use the
// existing JSON serialization.
func FormatMCPTexts(results any, format OutputFormat) []string {
	if formatted, ok, err := FormatTabular(results, format); err == nil && ok {
		if formatted == "" {
			return []string{}
		}
		return []string{formatted}
	}

	sliceRes, ok := results.([]any)
	if !ok {
		sliceRes = []any{results}
	}

	texts := make([]string, 0, len(sliceRes))
	for _, d := range sliceRes {
		dM, err := json.Marshal(d)
		if err != nil {
			texts = append(texts, fmt.Sprintf("fail to marshal: %s, result: %s", err, d))
		} else {
			texts = append(texts, string(dM))
		}
	}
	return texts
}

// FormatAPIResult serializes a tool result for the HTTP /api/tool/{name}/invoke
// endpoint according to the configured OutputFormat.
func FormatAPIResult(res any, format OutputFormat) (string, error) {
	if formatted, ok, err := FormatTabular(res, format); err != nil {
		return "", err
	} else if ok {
		return formatted, nil
	}

	resMarshal, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	return string(resMarshal), nil
}

func extractTable(results any) ([]string, [][]string, bool) {
	switch v := results.(type) {
	case []orderedmap.Row:
		if len(v) == 0 {
			return nil, nil, true
		}
		return rowsFromOrderedMaps(v)
	case []map[string]any:
		if len(v) == 0 {
			return nil, nil, true
		}
		return rowsFromMaps(v)
	case []any:
		if len(v) == 0 {
			return nil, nil, true
		}
		// Fast-path homogeneous orderedmap.Row or map[string]any slices.
		orderedRows := make([]orderedmap.Row, 0, len(v))
		allOrdered := true
		for _, elem := range v {
			switch r := elem.(type) {
			case orderedmap.Row:
				orderedRows = append(orderedRows, r)
			case *orderedmap.Row:
				if r == nil {
					return nil, nil, false
				}
				orderedRows = append(orderedRows, *r)
			default:
				allOrdered = false
			}
			if !allOrdered {
				break
			}
		}
		if allOrdered {
			return rowsFromOrderedMaps(orderedRows)
		}

		mapRows := make([]map[string]any, 0, len(v))
		for _, elem := range v {
			m, ok := elem.(map[string]any)
			if !ok {
				return nil, nil, false
			}
			mapRows = append(mapRows, m)
		}
		return rowsFromMaps(mapRows)
	default:
		return nil, nil, false
	}
}

func rowsFromOrderedMaps(input []orderedmap.Row) ([]string, [][]string, bool) {
	headerIdx := make(map[string]int)
	var headers []string
	for _, r := range input {
		for _, col := range r.Columns {
			if _, exists := headerIdx[col.Name]; !exists {
				headerIdx[col.Name] = len(headers)
				headers = append(headers, col.Name)
			}
		}
	}
	if len(headers) == 0 {
		return nil, nil, true
	}

	rows := make([][]string, len(input))
	for i, r := range input {
		row := make([]string, len(headers))
		for _, col := range r.Columns {
			row[headerIdx[col.Name]] = formatCellValue(col.Value)
		}
		rows[i] = row
	}
	return headers, rows, true
}

func rowsFromMaps(input []map[string]any) ([]string, [][]string, bool) {
	headerSet := make(map[string]struct{})
	for _, m := range input {
		for k := range m {
			headerSet[k] = struct{}{}
		}
	}
	if len(headerSet) == 0 {
		return nil, nil, true
	}

	headers := make([]string, 0, len(headerSet))
	for k := range headerSet {
		headers = append(headers, k)
	}
	slices.Sort(headers)

	rows := make([][]string, len(input))
	for i, m := range input {
		row := make([]string, len(headers))
		for j, h := range headers {
			if val, ok := m[h]; ok {
				row[j] = formatCellValue(val)
			}
		}
		rows[i] = row
	}
	return headers, rows, true
}

func formatCellValue(v any) string {
	if v == nil {
		return ""
	}
	switch val := v.(type) {
	case string:
		return val
	case []byte:
		return string(val)
	case time.Time:
		return val.Format(time.RFC3339Nano)
	case fmt.Stringer:
		return val.String()
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(val)
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return fmt.Sprint(val)
		}
		return string(b)
	}
}

func renderCSV(headers []string, rows [][]string) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(headers); err != nil {
		return "", err
	}
	for _, row := range rows {
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

func renderMarkdown(headers []string, rows [][]string) string {
	var b strings.Builder
	writeMarkdownRow(&b, headers)
	b.WriteByte('\n')

	sep := make([]string, len(headers))
	for i := range sep {
		sep[i] = "---"
	}
	writeMarkdownRow(&b, sep)

	for _, row := range rows {
		b.WriteByte('\n')
		writeMarkdownRow(&b, row)
	}
	return b.String()
}

func writeMarkdownRow(b *strings.Builder, cells []string) {
	b.WriteString("| ")
	for i, cell := range cells {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(escapeMarkdownCell(cell))
	}
	b.WriteString(" |")
}

func escapeMarkdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")
	s = strings.ReplaceAll(s, "\r", "<br>")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}
