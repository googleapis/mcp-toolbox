// Copyright 2024 Google LLC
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

package parameters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"text/template"
	"text/template/parse"
)

// ConvertAnySliceToTyped a []any to typed slice ([]string, []int, []float etc.)
func ConvertAnySliceToTyped(s []any, itemType string) (any, error) {
	var typedSlice any
	switch itemType {
	case "string":
		tempSlice := make([]string, len(s))
		for j, item := range s {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected item at index %d to be string, got %T", j, item)
			}
			tempSlice[j] = s
		}
		typedSlice = tempSlice
	case "integer":
		tempSlice := make([]int64, len(s))
		for j, item := range s {
			i, ok := item.(int)
			if !ok {
				return nil, fmt.Errorf("expected item at index %d to be integer, got %T", j, item)
			}
			tempSlice[j] = int64(i)
		}
		typedSlice = tempSlice
	case "float":
		tempSlice := make([]float64, len(s))
		for j, item := range s {
			f, ok := item.(float64)
			if !ok {
				return nil, fmt.Errorf("expected item at index %d to be float, got %T", j, item)
			}
			tempSlice[j] = f
		}
		typedSlice = tempSlice
	case "boolean":
		tempSlice := make([]bool, len(s))
		for j, item := range s {
			b, ok := item.(bool)
			if !ok {
				return nil, fmt.Errorf("expected item at index %d to be boolean, got %T", j, item)
			}
			tempSlice[j] = b
		}
		typedSlice = tempSlice
	}
	return typedSlice, nil
}

// convertParamToJSON  is a Go template helper function to convert a parameter to JSON formatted string.
func convertParamToJSON(param any) (string, error) {
	jsonData, err := json.Marshal(param)
	if err != nil {
		return "", fmt.Errorf("failed to marshal param to JSON: %w", err)
	}
	return string(jsonData), nil
}

// jsonEscapeFunc is the template function that PopulateTemplateWithJSON appends
// to actions inside a JSON string literal.
const jsonEscapeFunc = "_jsonEscape"

// escapeParamForJSONString is a Go template helper function that prints a
// parameter as text/template would and escapes it for use inside a JSON string.
func escapeParamForJSONString(param any) (string, error) {
	if param == nil {
		return "<no value>", nil // text/template's output for a missing value
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep <, > and & unescaped
	if err := enc.Encode(fmt.Sprint(param)); err != nil {
		return "", fmt.Errorf("failed to escape param for JSON string: %w", err)
	}
	// Drop the surrounding quotes and the newline that Encode adds.
	return string(buf.Bytes()[1 : buf.Len()-2]), nil
}

// PopulateTemplateWithJSON populate a Go template with a custom `json` array formatter.
// Actions inside a JSON string literal, such as "{{.name}}", are JSON-escaped so
// that a value cannot end the string. Actions outside string literals, such as
// {{.raw}} or {{json .name}}, are output unchanged.
func PopulateTemplateWithJSON(templateName, templateString string, data map[string]any) (string, error) {
	tmpl, err := template.New(templateName).Funcs(template.FuncMap{
		"json":         convertParamToJSON,
		jsonEscapeFunc: escapeParamForJSONString,
	}).Parse(templateString)
	if err != nil {
		return "", fmt.Errorf("error parsing template '%s': %w", templateName, err)
	}

	quoted := make(map[*parse.Tree]bool)
	for _, t := range tmpl.Templates() {
		if t.Tree != nil {
			escapeQuotedActions(tmpl, t.Root, false, quoted)
		}
	}

	var result bytes.Buffer
	if err := tmpl.Execute(&result, data); err != nil {
		return "", fmt.Errorf("error executing template '%s': %w", templateName, err)
	}
	return result.String(), nil
}

// escapeQuotedActions pipes each action under node that sits inside a JSON
// string literal through jsonEscapeFunc. The string state is tracked through
// the template text only, so parameter values cannot change which actions are
// escaped. A named template invoked inside a string is also walked from inside
// a string, once per tree (tracked in quoted). It returns the string state
// after node.
func escapeQuotedActions(tmpl *template.Template, node parse.Node, inString bool, quoted map[*parse.Tree]bool) bool {
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				inString = escapeQuotedActions(tmpl, child, inString, quoted)
			}
		}
	case *parse.TextNode:
		for i := 0; i < len(n.Text); i++ {
			switch {
			case inString && n.Text[i] == '\\':
				i++ // skip the escaped character
			case n.Text[i] == '"':
				inString = !inString
			}
		}
	case *parse.ActionNode:
		// Skip declarations, which print nothing, and pipelines that already
		// end in json or jsonEscapeFunc.
		id, _ := n.Pipe.Cmds[len(n.Pipe.Cmds)-1].Args[0].(*parse.IdentifierNode)
		escaped := id != nil && (id.Ident == "json" || id.Ident == jsonEscapeFunc)
		if inString && len(n.Pipe.Decl) == 0 && !escaped {
			n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{
				NodeType: parse.NodeCommand,
				Pos:      n.Pos,
				Args:     []parse.Node{parse.NewIdentifier(jsonEscapeFunc).SetPos(n.Pos)},
			})
		}
	// Both branches start in the current state and are assumed to end in the
	// same state.
	case *parse.IfNode:
		escapeQuotedActions(tmpl, n.ElseList, inString, quoted)
		inString = escapeQuotedActions(tmpl, n.List, inString, quoted)
	case *parse.RangeNode:
		escapeQuotedActions(tmpl, n.ElseList, inString, quoted)
		inString = escapeQuotedActions(tmpl, n.List, inString, quoted)
	case *parse.WithNode:
		escapeQuotedActions(tmpl, n.ElseList, inString, quoted)
		inString = escapeQuotedActions(tmpl, n.List, inString, quoted)
	case *parse.TemplateNode:
		if sub := tmpl.Lookup(n.Name); inString && sub != nil && sub.Tree != nil && !quoted[sub.Tree] {
			quoted[sub.Tree] = true
			escapeQuotedActions(tmpl, sub.Root, true, quoted)
		}
	}
	return inString
}

// PopulateTemplate populate a Go template with no custom formatters
func PopulateTemplate(templateName, templateString string, data map[string]any) (string, error) {
	return PopulateTemplateWithFunc(templateName, templateString, data, nil)
}

// PopulateTemplateWithFunc populate a Go template with provided functions
func PopulateTemplateWithFunc(templateName, templateString string, data map[string]any, funcMap template.FuncMap) (string, error) {
	tmpl := template.New(templateName)
	if funcMap != nil {
		tmpl = tmpl.Funcs(funcMap)
	}

	parsedTmpl, err := tmpl.Parse(templateString)
	if err != nil {
		return "", fmt.Errorf("error parsing template '%s': %w", templateName, err)
	}

	var result bytes.Buffer
	if err := parsedTmpl.Execute(&result, data); err != nil {
		return "", fmt.Errorf("error executing template '%s': %w", templateName, err)
	}
	return result.String(), nil
}

// CheckDuplicateParameters verify there are no duplicate parameter names
func CheckDuplicateParameters(ps Parameters) error {
	seenNames := make(map[string]bool)
	for _, p := range ps {
		pName := p.GetName()
		if _, exists := seenNames[pName]; exists {
			return fmt.Errorf("parameter name must be unique across all parameter fields. Duplicate parameter: %s", pName)
		}
		seenNames[pName] = true
	}
	return nil
}
