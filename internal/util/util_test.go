// Copyright 2026 Google LLC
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
package util

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestExtractClientIP(t *testing.T) {
	tests := []struct {
		name     string
		nilHdr   bool
		headers  map[string][]string
		expected string
	}{
		{
			name:     "Nil header",
			nilHdr:   true,
			expected: "",
		},
		{
			name:     "No headers",
			headers:  map[string][]string{},
			expected: "",
		},
		{
			name: "Only X-Real-IP",
			headers: map[string][]string{
				"X-Real-IP": {"1.2.3.4"},
			},
			expected: "1.2.3.4",
		},
		{
			name: "X-Real-IP with whitespace",
			headers: map[string][]string{
				"X-Real-IP": {"  1.2.3.4  "},
			},
			expected: "1.2.3.4",
		},
		{
			name: "Multiple X-Real-IP headers selects rightmost",
			headers: map[string][]string{
				"X-Real-IP": {"127.0.0.1", "203.0.113.10"},
			},
			expected: "203.0.113.10",
		},
		{
			name: "Only X-Forwarded-For single IP",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.2.3.4"},
			},
			expected: "1.2.3.4",
		},
		{
			name: "Only X-Forwarded-For multiple IPs selects rightmost",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.2.3.4, 5.6.7.8, 9.10.11.12"},
			},
			expected: "9.10.11.12",
		},
		{
			name: "X-Forwarded-For spoofed loopback followed by real IP",
			headers: map[string][]string{
				"X-Forwarded-For": {"127.0.0.1, 203.0.113.10"},
			},
			expected: "203.0.113.10",
		},
		{
			name: "X-Forwarded-For IPv6 addresses selects rightmost",
			headers: map[string][]string{
				"X-Forwarded-For": {"::1, 2001:db8::1"},
			},
			expected: "2001:db8::1",
		},
		{
			name: "Multiple X-Forwarded-For headers selects rightmost",
			headers: map[string][]string{
				"X-Forwarded-For": {"127.0.0.1", "198.51.100.1, 203.0.113.10"},
			},
			expected: "203.0.113.10",
		},
		{
			name: "Multiple X-Forwarded-For headers with empty last header falls back to prior header",
			headers: map[string][]string{
				"X-Forwarded-For": {"127.0.0.1, 203.0.113.10", " , "},
			},
			expected: "203.0.113.10",
		},
		{
			name: "X-Forwarded-For starts with empty and whitespace",
			headers: map[string][]string{
				"X-Forwarded-For": {", 1.2.3.4"},
			},
			expected: "1.2.3.4",
		},
		{
			name: "X-Forwarded-For ends with empty and whitespace",
			headers: map[string][]string{
				"X-Forwarded-For": {"1.2.3.4,  ,   "},
			},
			expected: "1.2.3.4",
		},
		{
			name: "X-Forwarded-For and X-Real-IP prefers rightmost X-Forwarded-For",
			headers: map[string][]string{
				"X-Forwarded-For": {"127.0.0.1, 1.2.3.4"},
				"X-Real-IP":       {"5.6.7.8"},
			},
			expected: "1.2.3.4",
		},
		{
			name: "X-Forwarded-For empty and X-Real-IP fallback",
			headers: map[string][]string{
				"X-Forwarded-For": {", "},
				"X-Real-IP":       {"5.6.7.8"},
			},
			expected: "5.6.7.8",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hdr http.Header
			if !tt.nilHdr {
				hdr = make(http.Header)
				for k, vals := range tt.headers {
					for _, v := range vals {
						hdr.Add(k, v)
					}
				}
			}
			actual := ExtractClientIP(hdr)
			if actual != tt.expected {
				t.Errorf("ExtractClientIP() = %q, expected %q", actual, tt.expected)
			}
		})
	}
}

func TestSnakeFromCamelCase(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "displayName", want: "display_name"},
		{in: "ownerEmails", want: "owner_emails"},
		{in: "accessGroups", want: "access_groups"},
		{in: "description", want: "description"},
		{in: "display_name", want: "display_name"},
		{in: "a", want: "a"},
		{in: "A", want: "a"},
		{in: "locationId", want: "location_id"},
		{in: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := SnakeFromCamelCase(tt.in)
			if got != tt.want {
				t.Errorf("SnakeFromCamelCase(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestConvertNumbers(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want any
	}{
		{"integer", json.Number("123"), int64(123)},
		{"negative integer", json.Number("-7"), int64(-7)},
		{"decimal", json.Number("1.5"), float64(1.5)},
		// Exponent-form numbers contain no ".", so deciding the type on the
		// presence of a "." alone sent them to Int64, which rejects exponent
		// syntax and returned an error. json.Marshal emits this form for
		// large or small floats (e.g. 1e-07, 1e+21), so it is reachable.
		{"positive exponent", json.Number("1e5"), float64(100000)},
		{"uppercase exponent", json.Number("1E5"), float64(100000)},
		{"negative exponent", json.Number("1e-07"), float64(1e-07)},
		{"large exponent beyond int64", json.Number("1e+21"), float64(1e21)},
		// An integer literal larger than int64 also falls back to float
		// instead of erroring.
		{"integer overflowing int64", json.Number("99999999999999999999"), float64(99999999999999999999)},
		{"string passthrough", "hello", "hello"},
		{"bool passthrough", true, true},
		{
			"nested map and slice",
			map[string]any{"a": json.Number("2e3"), "b": []any{json.Number("4")}},
			map[string]any{"a": float64(2000), "b": []any{int64(4)}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConvertNumbers(tc.in)
			if err != nil {
				t.Fatalf("ConvertNumbers(%v) returned error: %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ConvertNumbers(%v) = %#v (%T), want %#v (%T)", tc.in, got, got, tc.want, tc.want)
			}
		})
	}
}

func TestRequestHeaderContext(t *testing.T) {
	ctx := context.Background()
	if got := RequestHeaderFromContext(ctx); got != nil {
		t.Fatalf("expected nil header on empty context, got %v", got)
	}

	if gotCtx := WithRequestHeader(ctx, nil); gotCtx != ctx {
		t.Fatalf("expected WithRequestHeader(ctx, nil) to return original ctx")
	}

	orig := http.Header{"Authorization": []string{"Bearer secret-token"}}
	ctx = WithRequestHeader(ctx, orig)

	// Mutating original map after WithRequestHeader must not affect stored headers
	orig.Set("Authorization", "Bearer mutated")

	got := RequestHeaderFromContext(ctx)
	if got == nil {
		t.Fatal("expected non-nil header from context")
	}
	if got.Get("Authorization") != "Bearer secret-token" {
		t.Errorf("got Authorization %q, want %q", got.Get("Authorization"), "Bearer secret-token")
	}

	// Mutating returned map must not affect subsequent reads
	got.Set("Authorization", "Bearer mutated-2")
	gotAgain := RequestHeaderFromContext(ctx)
	if gotAgain.Get("Authorization") != "Bearer secret-token" {
		t.Errorf("got Authorization %q after mutating returned copy, want %q", gotAgain.Get("Authorization"), "Bearer secret-token")
	}
}

func TestClientIPContext(t *testing.T) {
	ctx := context.Background()
	if got, ok := ClientIPFromContext(ctx); ok || got != "" {
		t.Fatalf("ClientIPFromContext(empty) = (%q, %v), want (\"\", false)", got, ok)
	}

	ctx = WithClientIP(ctx, "203.0.113.10")
	if got, ok := ClientIPFromContext(ctx); !ok || got != "203.0.113.10" {
		t.Errorf("ClientIPFromContext() = (%q, %v), want (%q, true)", got, ok, "203.0.113.10")
	}

	emptyCtx := WithClientIP(context.Background(), "")
	if got, ok := ClientIPFromContext(emptyCtx); !ok || got != "" {
		t.Errorf("ClientIPFromContext(empty string) = (%q, %v), want (\"\", true)", got, ok)
	}
}

func TestClientUserAgentContext(t *testing.T) {
	ctx := context.Background()
	if got, ok := ClientUserAgentFromContext(ctx); ok || got != "" {
		t.Fatalf("ClientUserAgentFromContext(empty) = (%q, %v), want (\"\", false)", got, ok)
	}

	t.Run("populated value", func(t *testing.T) {
		uaCtx := WithClientUserAgent(context.Background(), "Claude-Desktop/1.2.3")
		if got, ok := ClientUserAgentFromContext(uaCtx); !ok || got != "Claude-Desktop/1.2.3" {
			t.Errorf("ClientUserAgentFromContext() = (%q, %v), want (%q, true)", got, ok, "Claude-Desktop/1.2.3")
		}
	})

	t.Run("trims surrounding whitespace", func(t *testing.T) {
		uaCtx := WithClientUserAgent(context.Background(), "  ChatGPT-MCP/2.0  ")
		if got, ok := ClientUserAgentFromContext(uaCtx); !ok || got != "ChatGPT-MCP/2.0" {
			t.Errorf("ClientUserAgentFromContext() = (%q, %v), want (%q, true)", got, ok, "ChatGPT-MCP/2.0")
		}
	})

	t.Run("empty and whitespace-only values ignored", func(t *testing.T) {
		for _, in := range []string{"", "   \t\r\n  "} {
			base := context.Background()
			gotCtx := WithClientUserAgent(base, in)
			if gotCtx != base {
				t.Errorf("WithClientUserAgent(%q) did not return original ctx", in)
			}
			if got, ok := ClientUserAgentFromContext(gotCtx); ok || got != "" {
				t.Errorf("ClientUserAgentFromContext(%q) = (%q, %v), want (\"\", false)", in, got, ok)
			}
		}
	})

	t.Run("control characters ignored", func(t *testing.T) {
		payloads := []string{
			"Evil/1.0\r\nX-Injected: 1",
			"Evil/1.0\nX-Injected: 1",
			"Evil/1.0\rX-Injected: 1",
			"Evil\x00Agent",
		}
		for _, in := range payloads {
			base := context.Background()
			gotCtx := WithClientUserAgent(base, in)
			if gotCtx != base {
				t.Errorf("WithClientUserAgent(%q) did not return original ctx", in)
			}
			if got, ok := ClientUserAgentFromContext(gotCtx); ok || got != "" {
				t.Errorf("ClientUserAgentFromContext(%q) = (%q, %v), want (\"\", false)", in, got, ok)
			}
		}
	})

	t.Run("isolated from WithUserAgent", func(t *testing.T) {
		const wantToolboxUA = "genai-toolbox/1.0.0+meta"
		const wantClientUA = "Claude-Desktop/1.2.3"

		// WithUserAgent then WithClientUserAgent
		c1 := WithUserAgent(context.Background(), "1.0.0+meta")
		if got, err := UserAgentFromContext(c1); err != nil || got != wantToolboxUA {
			t.Fatalf("UserAgentFromContext() = (%q, %v), want (%q, nil)", got, err, wantToolboxUA)
		}
		if got, ok := ClientUserAgentFromContext(c1); ok || got != "" {
			t.Fatalf("ClientUserAgentFromContext() = (%q, %v), want (\"\", false)", got, ok)
		}
		c1 = WithClientUserAgent(c1, wantClientUA)
		if got, ok := ClientUserAgentFromContext(c1); !ok || got != wantClientUA {
			t.Errorf("ClientUserAgentFromContext() = (%q, %v), want (%q, true)", got, ok, wantClientUA)
		}
		if got, err := UserAgentFromContext(c1); err != nil || got != wantToolboxUA {
			t.Errorf("UserAgentFromContext() after WithClientUserAgent = (%q, %v), want (%q, nil)", got, err, wantToolboxUA)
		}

		// WithClientUserAgent then WithUserAgent
		c2 := WithClientUserAgent(context.Background(), wantClientUA)
		c2 = WithUserAgent(c2, "1.0.0+meta")
		if got, ok := ClientUserAgentFromContext(c2); !ok || got != wantClientUA {
			t.Errorf("ClientUserAgentFromContext() after WithUserAgent = (%q, %v), want (%q, true)", got, ok, wantClientUA)
		}
		if got, err := UserAgentFromContext(c2); err != nil || got != wantToolboxUA {
			t.Errorf("UserAgentFromContext() = (%q, %v), want (%q, nil)", got, err, wantToolboxUA)
		}
	})
}
