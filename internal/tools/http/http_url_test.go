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

package http

import (
	"maps"
	"net/url"
	"strings"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestGetHeadersCaseInsensitiveOverride(t *testing.T) {
	for _, tc := range []struct {
		name      string
		params    map[string]any
		want      map[string]string
		wantError bool
	}{
		{
			name:   "provided parameter overrides static header",
			params: map[string]any{"CONTENT-type": "application/json; charset=UTF-8"},
			want:   map[string]string{"Content-Type": "application/json; charset=UTF-8"},
		},
		{
			name: "omitted parameter retains static header",
			want: map[string]string{"Content-Type": "text/plain; charset=UTF-8"},
		},
		{
			name:   "nil parameter retains static header",
			params: map[string]any{"CONTENT-type": nil},
			want:   map[string]string{"Content-Type": "text/plain; charset=UTF-8"},
		},
		{
			name:   "empty string parameter retains static header",
			params: map[string]any{"CONTENT-type": ""},
			want:   map[string]string{"Content-Type": "text/plain; charset=UTF-8"},
		},
		{
			name:      "non-string parameter returns an error",
			params:    map[string]any{"CONTENT-type": 1},
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headerParams := parameters.Parameters{parameters.NewStringParameter("CONTENT-type", "content type", parameters.WithStringRequired(false))}
			got, err := getHeaders(headerParams, map[string]string{"content-type": "text/plain; charset=UTF-8"}, tc.params)
			if (err != nil) != tc.wantError {
				t.Fatalf("getHeaders() error = %v, wantError %v", err, tc.wantError)
			}
			if !tc.wantError && !maps.Equal(got, tc.want) {
				t.Fatalf("getHeaders() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGetURLHostOverride(t *testing.T) {
	testCases := []struct {
		name         string
		pathParam    string
		expectError  bool
		expectedHost string
	}{
		{
			name:         "at sign in path is not a host override",
			pathParam:    "@evil.com/v1",
			expectError:  false,
			expectedHost: "api.good.com",
		},
		{
			name:        "absolute url in path is rejected",
			pathParam:   "https://evil.com/v1",
			expectError: true,
		},
		{
			name:        "authority override in path is rejected",
			pathParam:   "//evil.com/v1",
			expectError: true,
		},
	}

	baseURL := "https://api.good.com"
	path := "{{.pathParam}}"
	pathParams := parameters.Parameters{parameters.NewStringParameter("pathParam", "path")}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			paramsMap := map[string]any{"pathParam": tc.pathParam}

			urlString, err := getURL(baseURL, path, pathParams, nil, nil, paramsMap)
			if tc.expectError {
				if err == nil {
					t.Fatalf("expected error but got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			parsed, err := url.Parse(urlString)
			if err != nil {
				t.Fatalf("failed to parse URL: %v", err)
			}

			if parsed.Host != tc.expectedHost {
				t.Fatalf("expected host to be %q, got %q", tc.expectedHost, parsed.Host)
			}
		})
	}
}

func TestGetURLPathValidation(t *testing.T) {
	testCases := []struct {
		name         string
		baseURL      string
		path         string
		pathParam    string
		expectError  bool
		expectedPath string
		expectedRaw  string
	}{
		{
			name:         "valid subpath stays within base path",
			baseURL:      "https://api.good.com/base/",
			pathParam:    "v1",
			expectError:  false,
			expectedPath: "/base/v1",
		},
		{
			name:        "path with dot segments is rejected",
			baseURL:     "https://api.good.com/base/",
			pathParam:   "../v1",
			expectError: true,
		},
		{
			name:        "absolute path escaping base path scope is rejected",
			baseURL:     "https://api.good.com/base/",
			pathParam:   "/v1",
			expectError: true,
		},
		{
			name:         "absolute path for root base path is allowed",
			baseURL:      "https://api.good.com/",
			pathParam:    "/v1",
			expectError:  false,
			expectedPath: "/v1",
		},
		{
			name:        "path with url-encoded dot segments is rejected",
			baseURL:     "https://api.good.com/base/",
			pathParam:   "%2e%2e/v1",
			expectError: true,
		},
		{
			name:        "sibling path traversal via simple prefix matching is rejected",
			baseURL:     "https://api.good.com/base",
			pathParam:   "/base-private",
			expectError: true,
		},
		{
			name:         "exact match of base path without trailing slash is allowed",
			baseURL:      "https://api.good.com/base",
			pathParam:    "",
			expectError:  false,
			expectedPath: "/base",
		},
		{
			name:         "double dots in query parameters are allowed",
			baseURL:      "https://api.good.com/base/",
			path:         "{{.pathParam}}?date=2023-01-01..2023-01-31",
			pathParam:    "v1",
			expectError:  false,
			expectedPath: "/base/v1",
		},
		{
			name:         "double dots in non-dot segments are allowed",
			baseURL:      "https://api.good.com/base/",
			pathParam:    "file..txt",
			expectError:  false,
			expectedPath: "/base/file..txt",
		},
		{
			name:        "query string injection in pathParam is rejected",
			baseURL:     "https://api.good.com/base/",
			pathParam:   "v1?admin=true",
			expectError: true,
		},
		{
			name:        "fragment injection in pathParam is rejected",
			baseURL:     "https://api.good.com/base/",
			pathParam:   "v1#fragment",
			expectError: true,
		},
		{
			name:        "query string injection after static prefix is rejected",
			baseURL:     "https://api.good.com/base/",
			path:        "users/{{.pathParam}}/profile",
			pathParam:   "123?admin=true",
			expectError: true,
		},
		{
			name:        "query injection with existing static query is rejected",
			baseURL:     "https://api.good.com/base/",
			path:        "{{.pathParam}}?role=user",
			pathParam:   "v1?role=admin",
			expectError: true,
		},
		{
			name:        "fragment injection in query template param is rejected",
			baseURL:     "https://api.good.com/base/",
			path:        "search?q={{.pathParam}}",
			pathParam:   "foo#bar",
			expectError: true,
		},
		{
			name:         "pathEscape encodes question mark and hash safely",
			baseURL:      "https://api.good.com/base/",
			path:         "users/{{pathEscape .pathParam}}/details",
			pathParam:    "a?b#c/d",
			expectError:  false,
			expectedPath: "/base/users/a?b#c/d/details",
			expectedRaw:  "https://api.good.com/base/users/a%3Fb%23c%2Fd/details",
		},
		{
			name:         "static fragment in path template is allowed",
			baseURL:      "https://api.good.com/base/",
			path:         "users/{{.pathParam}}#about",
			pathParam:    "alice",
			expectError:  false,
			expectedPath: "/base/users/alice",
			expectedRaw:  "https://api.good.com/base/users/alice#about",
		},
		{
			name:        "fragment injection into path with static fragment is rejected",
			baseURL:     "https://api.good.com/base/",
			path:        "users/{{.pathParam}}#about",
			pathParam:   "alice#evil",
			expectError: true,
		},
		{
			name:         "static fragment in query template is allowed",
			baseURL:      "https://api.good.com/base/",
			path:         "search?q={{.pathParam}}#results",
			pathParam:    "foo",
			expectError:  false,
			expectedPath: "/base/search",
			expectedRaw:  "https://api.good.com/base/search?q=foo#results",
		},
		{
			name:        "fragment injection into query with static fragment is rejected",
			baseURL:     "https://api.good.com/base/",
			path:        "search?q={{.pathParam}}#results",
			pathParam:   "foo#evil",
			expectError: true,
		},
	}

	pathParams := parameters.Parameters{parameters.NewStringParameter("pathParam", "path")}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = "{{.pathParam}}"
			}
			paramsMap := map[string]any{"pathParam": tc.pathParam}

			urlString, err := getURL(tc.baseURL, path, pathParams, nil, nil, paramsMap)
			if tc.expectError {
				if err == nil {
					t.Fatalf("expected error but got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.expectedRaw != "" && urlString != tc.expectedRaw {
				t.Fatalf("expected URL %q, got %q", tc.expectedRaw, urlString)
			}

			parsed, err := url.Parse(urlString)
			if err != nil {
				t.Fatalf("failed to parse URL: %v", err)
			}

			if parsed.Path != tc.expectedPath {
				t.Fatalf("expected path to be %q, got %q", tc.expectedPath, parsed.Path)
			}
			if strings.Contains(path, "pathEscape") && (parsed.RawQuery != "" || parsed.Fragment != "") {
				t.Fatalf("expected no raw query or fragment after pathEscape, got query=%q fragment=%q", parsed.RawQuery, parsed.Fragment)
			}
		})
	}
}

func TestGetURLCustomFuncs(t *testing.T) {
	baseURL := "https://api.good.com/v1/"
	path := "users/{{pathEscape .name}}/details?q={{queryEscape .query}}"
	pathParams := parameters.Parameters{
		parameters.NewStringParameter("name", "user name"),
		parameters.NewStringParameter("query", "search query"),
	}

	t.Run("escapes slashes and spaces", func(t *testing.T) {
		paramsMap := map[string]any{
			"name":  "john/doe",
			"query": "hello world",
		}

		urlString, err := getURL(baseURL, path, pathParams, nil, nil, paramsMap)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		expected := "https://api.good.com/v1/users/john%2Fdoe/details?q=hello+world"
		if urlString != expected {
			t.Fatalf("expected %q, got %q", expected, urlString)
		}
	})

	t.Run("escapes question mark and hash inside pathEscape with query", func(t *testing.T) {
		paramsMap := map[string]any{
			"name":  "a?b#c/d",
			"query": "hello world",
		}

		urlString, err := getURL(baseURL, path, pathParams, nil, nil, paramsMap)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		expected := "https://api.good.com/v1/users/a%3Fb%23c%2Fd/details?q=hello+world"
		if urlString != expected {
			t.Fatalf("expected %q, got %q", expected, urlString)
		}
	})
}

func TestGetURLFloatParams(t *testing.T) {
	pathParams := parameters.Parameters{parameters.NewFloatParameter("price", "price")}
	queryParams := parameters.Parameters{parameters.NewFloatParameter("amount", "amount")}
	for _, tc := range []struct {
		name  string
		path  string
		value float64
		want  string
	}{
		{
			name:  "large float in path and query",
			path:  "/items/{{.price}}",
			value: 1500000,
			want:  "https://api.example.com/items/1500000?amount=1500000",
		},
		{
			name:  "small float in path and query",
			path:  "/items/{{.price}}",
			value: 0.00001,
			want:  "https://api.example.com/items/0.00001?amount=0.00001",
		},
		{
			name:  "float through pathEscape and queryEscape",
			path:  "/items/{{pathEscape .price}}?max={{queryEscape .price}}",
			value: 2500000.5,
			want:  "https://api.example.com/items/2500000.5?amount=2500000.5&max=2500000.5",
		},
		{
			name:  "ordinary float is unchanged",
			path:  "/items/{{.price}}",
			value: 19.99,
			want:  "https://api.example.com/items/19.99?amount=19.99",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paramsMap := map[string]any{"price": tc.value, "amount": tc.value}
			got, err := getURL("https://api.example.com", tc.path, pathParams, queryParams, nil, paramsMap)
			if err != nil {
				t.Fatalf("getURL() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("getURL() = %q, want %q", got, tc.want)
			}
		})
	}
}
