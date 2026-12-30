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

package http

import (
	"context"
	"fmt"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/server"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	httpsource "github.com/googleapis/mcp-toolbox/internal/sources/http"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

func TestParseFromYamlHTTP(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		want server.ToolConfigs
	}{
		{
			desc: "basic example",
			in: `
			kind: tool
			name: example_tool
			type: http
			source: my-instance
			method: GET
			description: some description
			path: search
			`,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{},
					},
					Type:   "http",
					Source: "my-instance",
					Method: "GET",
					Path:   "search",
				},
			},
		},
		{
			desc: "advanced example",
			in: `
			kind: tool
			name: example_tool
			type: http
			source: my-instance
			method: GET
			path: "{{.pathParam}}?name=alice&pet=cat"
			description: some description
			authRequired:
				- my-google-auth-service
				- other-auth-service
			queryParams:
				- name: country
				  type: string
				  description: some description
				  authServices:
					- name: my-google-auth-service
					  field: user_id
					- name: other-auth-service
					  field: user_id
			pathParams:
			    - name: pathParam
			      type: string
			      description: path param
			requestBody: |
					{
						"age": {{.age}},
						"city": "{{.city}}",
						"food": {{.food}}
					}
			bodyParams:
				- name: age
				  type: integer
				  description: age num
				- name: city
				  type: string
				  description: city string
			headers:
				Authorization: API_KEY
				Content-Type: application/json
			headerParams:
				- name: Language
				  type: string
				  description: language string
			`,
			want: server.ToolConfigs{
				"example_tool": Config{
					ConfigBase: tools.ConfigBase{
						Name:         "example_tool",
						Description:  "some description",
						AuthRequired: []string{"my-google-auth-service", "other-auth-service"},
					},
					Type:   "http",
					Source: "my-instance",
					Method: "GET",
					Path:   "{{.pathParam}}?name=alice&pet=cat",
					QueryParams: []parameters.Parameter{
						parameters.NewStringParameter("country", "some description", parameters.WithStringAuth(
							[]parameters.ParamAuthService{{Name: "my-google-auth-service", Field: "user_id"},
								{Name: "other-auth-service", Field: "user_id"}})),
					},
					PathParams: parameters.Parameters{
						&parameters.StringParameter{
							CommonParameter: parameters.CommonParameter{Name: "pathParam", Type: "string", Desc: "path param"},
						},
					},
					RequestBody: `{
  "age": {{.age}},
  "city": "{{.city}}",
  "food": {{.food}}
}
`,
					BodyParams:   []parameters.Parameter{parameters.NewIntParameter("age", "age num"), parameters.NewStringParameter("city", "city string")},
					Headers:      map[string]string{"Authorization": "API_KEY", "Content-Type": "application/json"},
					HeaderParams: []parameters.Parameter{parameters.NewStringParameter("Language", "language string")},
				},
			},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, got, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err != nil {
				t.Fatalf("unable to unmarshal: %s", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect parse: diff %v", diff)
			}
		})
	}

}

func TestFailParseFromYamlHTTP(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	tcs := []struct {
		desc string
		in   string
		err  string
	}{
		{
			desc: "Invalid method",
			in: `
			kind: tool
			name: example_tool
			type: http
			source: my-instance
			method: GOT
			path: "search?name=alice&pet=cat"
			description: some description
			authRequired:
				- my-google-auth-service
				- other-auth-service
			queryParams:
				- name: country
				  type: string
				  description: some description
				  authServices:
					- name: my-google-auth-service
					  field: user_id
					- name: other-auth-service
					  field: user_id
			requestBody: |
					{
						"age": {{.age}},
						"city": "{{.city}}"
					}
			bodyParams:
				- name: age
				  type: integer
				  description: age num
				- name: city
				  type: string
				  description: city string
			headers:
				Authorization: API_KEY
				Content-Type: application/json
			headerParams:
				- name: Language
				  type: string
				  description: language string
			`,
			err: `GOT is not a valid http method`,
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			_, _, _, _, _, _, _, _, err := server.UnmarshalPrimitiveConfig(ctx, testutils.FormatYaml(tc.in))
			if err == nil {
				t.Fatalf("expect parsing to fail")
			}
			errStr := err.Error()
			if !strings.Contains(errStr, tc.err) {
				t.Fatalf("unexpected error string: got %q, want substring %q", errStr, tc.err)
			}
		})
	}

}

// headerCaptureSource is a minimal HTTP source that records the headers of
// the request it is asked to run instead of sending it.
type headerCaptureSource struct {
	got nethttp.Header
}

func (s *headerCaptureSource) SourceType() string                 { return "http" }
func (s *headerCaptureSource) ToConfig() sources.SourceConfig     { return nil }
func (s *headerCaptureSource) IsReadOnly() bool                   { return false }
func (s *headerCaptureSource) HttpBaseURL() string                { return "http://example.com" }
func (s *headerCaptureSource) HttpQueryParams() map[string]string { return nil }
func (s *headerCaptureSource) HttpDefaultHeaders() map[string]string {
	return map[string]string{"Content-Type": "application/json"}
}

func (s *headerCaptureSource) RunRequest(_ context.Context, req *nethttp.Request) (any, error) {
	s.got = req.Header.Clone()
	return "ok", nil
}

func TestInvokeOptionalHeaderParams(t *testing.T) {
	cfg := Config{
		ConfigBase: tools.ConfigBase{
			Name:        "example_tool",
			Description: "some description",
		},
		Type:   "http",
		Source: "my-instance",
		Method: "GET",
		Path:   "/test",
		HeaderParams: []parameters.Parameter{
			parameters.NewStringParameter("X-Trace-Id", "optional trace id", parameters.WithStringRequired(false)),
		},
	}
	tool, err := cfg.Initialize(context.Background())
	if err != nil {
		t.Fatalf("unexpected error initializing tool: %s", err)
	}

	tcs := []struct {
		desc string
		in   map[string]any
		want map[string]string
	}{
		{
			desc: "optional header omitted",
			in:   map[string]any{},
			want: map[string]string{"Content-Type": "application/json"},
		},
		{
			desc: "optional header provided",
			in:   map[string]any{"X-Trace-Id": "abc123"},
			want: map[string]string{"Content-Type": "application/json", "X-Trace-Id": "abc123"},
		},
		{
			desc: "empty string header provided",
			in:   map[string]any{"X-Trace-Id": ""},
			want: map[string]string{"Content-Type": "application/json"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			// Build the param values through ParseParams, as the server does
			// before calling Invoke.
			params, err := parameters.ParseParams(cfg.HeaderParams, tc.in, nil)
			if err != nil {
				t.Fatalf("unexpected error parsing params: %s", err)
			}
			src := &headerCaptureSource{}
			if _, toolErr := tool.Invoke(context.Background(), src, params, ""); toolErr != nil {
				t.Fatalf("unexpected error invoking tool: %s", toolErr)
			}
			got := make(map[string]string)
			for k := range src.got {
				got[k] = src.got.Get(k)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect request headers (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGetHeadersNonStringValueNamesType(t *testing.T) {
	headerParams := parameters.Parameters{parameters.NewStringParameter("X-Token", "token header")}
	paramsMap := map[string]any{"X-Token": 42}

	_, err := getHeaders(headerParams, map[string]string{}, paramsMap)
	if err == nil {
		t.Fatal("expected an error for a non-string header value, got nil")
	}

	msg := err.Error()
	// The message should name the real type (e.g. "int"); a wrong format verb
	// would instead emit a malformed token like "%!t(int=42)".
	if strings.Contains(msg, "%!") {
		t.Errorf("error message has a malformed format verb: %q", msg)
	}
	if !strings.Contains(msg, "type int,") {
		t.Errorf("error message should name the type as int, got: %q", msg)
	}
}

func TestInvokeRedactsSourceSecretsOnTransportError(t *testing.T) {
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("unexpected error creating logger context: %s", err)
	}

	toolCfg := Config{
		ConfigBase: tools.ConfigBase{
			Name:        "weather_tool",
			Description: "fetch weather",
		},
		Type:   "http",
		Source: "weather-source",
		Method: "GET",
		Path:   "weather",
		QueryParams: []parameters.Parameter{
			parameters.NewStringParameter("city", "city name"),
		},
	}
	tool, err := toolCfg.Initialize(ctx)
	if err != nil {
		t.Fatalf("unexpected error initializing tool: %s", err)
	}
	params, err := parameters.ParseParams(toolCfg.QueryParams, map[string]any{"city": "tokyo"}, nil)
	if err != nil {
		t.Fatalf("unexpected error parsing params: %s", err)
	}

	t.Run("successful invoke still sends configured queryParams and userinfo", func(t *testing.T) {
		var gotAPIKey, gotCity, gotUser, gotPass string
		var gotBasicOK bool
		srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			gotAPIKey = r.URL.Query().Get("api_key")
			gotCity = r.URL.Query().Get("city")
			gotUser, gotPass, gotBasicOK = r.BasicAuth()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		defer srv.Close()

		srcCfg := httpsource.Config{
			Name:                 "weather-source",
			Type:                 httpsource.SourceType,
			BaseURL:              fmt.Sprintf("http://svc-user:svc-pass@%s/api/", srv.Listener.Addr().String()),
			Timeout:              "5s",
			QueryParams:          map[string]string{"api_key": "e2e-static-secret"},
			AllowPrivateNetworks: true,
		}
		src, err := srcCfg.Initialize(ctx, nil)
		if err != nil {
			t.Fatalf("failed to initialize http source: %s", err)
		}

		res, toolErr := tool.Invoke(ctx, src, params, "")
		if toolErr != nil {
			t.Fatalf("expected successful invoke, got error: %s", toolErr)
		}
		if gotAPIKey != "e2e-static-secret" || gotCity != "tokyo" || !gotBasicOK || gotUser != "svc-user" || gotPass != "svc-pass" {
			t.Fatalf("upstream did not receive expected credentials/params: api_key=%q city=%q basic=(%v,%q,%q)", gotAPIKey, gotCity, gotBasicOK, gotUser, gotPass)
		}
		want := map[string]any{"status": "ok"}
		if diff := cmp.Diff(want, res); diff != "" {
			t.Fatalf("unexpected invoke result (-want +got):\n%s", diff)
		}
	})

	t.Run("transport error redacts configured queryParams and userinfo", func(t *testing.T) {
		closedSrv := httptest.NewServer(nethttp.NewServeMux())
		closedAddr := closedSrv.Listener.Addr().String()
		closedSrv.Close()

		for _, returnFullError := range []bool{false, true} {
			srcCfg := httpsource.Config{
				Name:                 "weather-source",
				Type:                 httpsource.SourceType,
				BaseURL:              fmt.Sprintf("http://svc-user:svc-pass@%s/api/", closedAddr),
				Timeout:              "5s",
				QueryParams:          map[string]string{"api_key": "e2e-static-secret"},
				ReturnFullError:      returnFullError,
				AllowPrivateNetworks: true,
			}
			src, err := srcCfg.Initialize(ctx, nil)
			if err != nil {
				t.Fatalf("failed to initialize http source: %s", err)
			}

			_, toolErr := tool.Invoke(ctx, src, params, "")
			if toolErr == nil {
				t.Fatalf("expected transport error for closed server (returnFullError=%t)", returnFullError)
			}
			errStr := toolErr.Error()
			for _, secret := range []string{"e2e-static-secret", "api_key", "svc-user", "svc-pass", "city=tokyo"} {
				if strings.Contains(errStr, secret) {
					t.Fatalf("expected %q to be redacted from tool error (returnFullError=%t), got %q", secret, returnFullError, errStr)
				}
			}
			wantSanitized := fmt.Sprintf("http://%s/api/weather", closedAddr)
			if !strings.Contains(errStr, wantSanitized) {
				t.Fatalf("expected sanitized URL %q in tool error %q", wantSanitized, errStr)
			}
		}
	})

	t.Run("ssrf redirect error redacts both source and redirect secrets", func(t *testing.T) {
		redirectSrv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			nethttp.Redirect(w, r, "http://internal-user:internal-pass@169.254.169.254/latest/meta-data?token=meta-secret", nethttp.StatusFound)
		}))
		defer redirectSrv.Close()

		srcCfg := httpsource.Config{
			Name:                 "weather-source",
			Type:                 httpsource.SourceType,
			BaseURL:              fmt.Sprintf("http://svc-user:svc-pass@%s/api/", redirectSrv.Listener.Addr().String()),
			Timeout:              "5s",
			QueryParams:          map[string]string{"api_key": "e2e-static-secret"},
			AllowPrivateNetworks: false,
			AllowedIPRanges:      []string{"127.0.0.1", "::1"},
		}
		src, err := srcCfg.Initialize(ctx, nil)
		if err != nil {
			t.Fatalf("failed to initialize http source: %s", err)
		}

		_, toolErr := tool.Invoke(ctx, src, params, "")
		if toolErr == nil {
			t.Fatalf("expected SSRF redirect block error")
		}
		errStr := toolErr.Error()
		for _, secret := range []string{"e2e-static-secret", "svc-user", "svc-pass", "internal-user", "internal-pass", "meta-secret"} {
			if strings.Contains(errStr, secret) {
				t.Fatalf("expected %q to be redacted from tool error %q", secret, errStr)
			}
		}
		if !strings.Contains(errStr, "http://169.254.169.254/latest/meta-data") || !strings.Contains(errStr, "redirect to blocked IP") {
			t.Fatalf("expected sanitized redirect target and SSRF reason in tool error %q", errStr)
		}
	})
}
