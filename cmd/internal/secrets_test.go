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

package internal

import (
	"context"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/gax-go/v2"
	"github.com/googleapis/mcp-toolbox/internal/prompts/custom"
	httpsrc "github.com/googleapis/mcp-toolbox/internal/sources/http"
	pgsrc "github.com/googleapis/mcp-toolbox/internal/sources/postgres"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	httptool "github.com/googleapis/mcp-toolbox/internal/tools/http"
	"google.golang.org/api/option"
)

// fakeSecretManagerClient is safe for concurrent use, because secrets are fetched in parallel.
type fakeSecretManagerClient struct {
	mu       sync.Mutex
	secrets  map[string]*secretmanagerpb.SecretPayload
	accessed []string
	closed   bool
}

func (f *fakeSecretManagerClient) AccessSecretVersion(_ context.Context, req *secretmanagerpb.AccessSecretVersionRequest, _ ...gax.CallOption) (*secretmanagerpb.AccessSecretVersionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accessed = append(f.accessed, req.GetName())
	payload, ok := f.secrets[req.GetName()]
	if !ok {
		return nil, fmt.Errorf("secret version %q not found", req.GetName())
	}
	return &secretmanagerpb.AccessSecretVersionResponse{
		Name:    req.GetName(),
		Payload: payload,
	}, nil
}

func (f *fakeSecretManagerClient) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// fakeFactory returns a client factory that always returns c.
func fakeFactory(c *fakeSecretManagerClient) secretManagerClientFactory {
	return func(context.Context, string, ...option.ClientOption) (SecretManagerClient, error) {
		return c, nil
	}
}

// failingFactory returns a client factory that fails the test if it is called.
func failingFactory(t *testing.T) secretManagerClientFactory {
	t.Helper()
	return func(context.Context, string, ...option.ClientOption) (SecretManagerClient, error) {
		t.Errorf("Secret Manager client factory must not be called")
		return nil, fmt.Errorf("Secret Manager client factory must not be called")
	}
}

// notOnCloudRunOrGKE is a region detector for tests that run outside Cloud Run and GKE.
func notOnCloudRunOrGKE(context.Context) (string, error) {
	return "", nil
}

// runningIn returns a region detector for tests that run on Cloud Run or GKE in region.
func runningIn(region string) runtimeRegionFunc {
	return func(context.Context) (string, error) {
		return region, nil
	}
}

func makeSecretPayload(val string) *secretmanagerpb.SecretPayload {
	return makeSecretPayloadBytes([]byte(val))
}

func makeSecretPayloadBytes(data []byte) *secretmanagerpb.SecretPayload {
	crc := int64(crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli)))
	return &secretmanagerpb.SecretPayload{
		Data:       data,
		DataCrc32C: &crc,
	}
}

// sortedCopy returns a sorted copy of s, because parallel fetches have no fixed order.
func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

func TestParseInlineSecretRef(t *testing.T) {
	tcs := []struct {
		desc    string
		input   string
		want    SecretRef
		wantErr string
	}{
		{
			desc:  "double-quoted latest alias",
			input: `"//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest"`,
			want: SecretRef{
				Project:  "project1",
				SecretID: "pass",
				Version:  "latest",
			},
		},
		{
			desc:  "single-quoted cross-project reference with surrounding spaces",
			input: ` '//secretmanager.googleapis.com/projects/project3/secrets/api-key/versions/prod-alias' `,
			want: SecretRef{
				Project:  "project3",
				SecretID: "api-key",
				Version:  "prod-alias",
			},
		},
		{
			desc:  "unquoted reference",
			input: `//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/1`,
			want: SecretRef{
				Project:  "project1",
				SecretID: "pass",
				Version:  "1",
			},
		},
		{
			desc:  "regional secret reference",
			input: `"//secretmanager.googleapis.com/projects/project1/locations/us-central1/secrets/pass/versions/latest"`,
			want: SecretRef{
				Project:  "project1",
				Location: "us-central1",
				SecretID: "pass",
				Version:  "latest",
			},
		},
		{
			desc:  "domain-scoped project regional reference",
			input: `'//secretmanager.googleapis.com/projects/example.com:proj-1/locations/europe-west1/secrets/db_pass/versions/2'`,
			want: SecretRef{
				Project:  "example.com:proj-1",
				Location: "europe-west1",
				SecretID: "db_pass",
				Version:  "2",
			},
		},
		{
			desc:    "locations/global is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/global/secrets/pass/versions/latest"`,
			wantErr: `global secrets must omit '/locations/global'`,
		},
		{
			desc:    "uppercase locations/GLOBAL is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/GLOBAL/secrets/pass/versions/latest"`,
			wantErr: `global secrets must omit '/locations/global'`,
		},
		{
			desc:    "underscore in location is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/us_central1/secrets/pass/versions/1"`,
			wantErr: `invalid location "us_central1"`,
		},
		{
			desc:    "uppercase location is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/US-CENTRAL1/secrets/pass/versions/1"`,
			wantErr: `invalid location "US-CENTRAL1"`,
		},
		{
			desc:    "location ending in hyphen is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/us-central1-/secrets/pass/versions/1"`,
			wantErr: `invalid location "us-central1-"`,
		},
		{
			desc:    "location starting with digit is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/locations/1us-central/secrets/pass/versions/1"`,
			wantErr: `invalid location "1us-central"`,
		},
		{
			desc:    "whitespace inside resource segment is rejected",
			input:   `"//secretmanager.googleapis.com/projects/my project/secrets/pass/versions/latest"`,
			wantErr: `invalid secret reference`,
		},
		{
			desc:    "query string in version segment is rejected",
			input:   `"//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest?foo=bar"`,
			wantErr: `invalid secret reference`,
		},
		{
			desc:    "empty reference",
			input:   `   `,
			wantErr: `empty secret reference in __REF__()`,
		},
		{
			desc:    "empty quoted reference",
			input:   `""`,
			wantErr: `empty secret reference in __REF__("")`,
		},
		{
			desc:    "mismatched quotes",
			input:   `"//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest'`,
			wantErr: `mismatched quotes in secret reference`,
		},
		{
			desc:    "missing closing quote",
			input:   `"//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest`,
			wantErr: `mismatched quotes in secret reference`,
		},
		{
			desc:    "missing versions segment",
			input:   `"//secretmanager.googleapis.com/projects/project1/secrets/pass"`,
			wantErr: `invalid secret reference "//secretmanager.googleapis.com/projects/project1/secrets/pass"`,
		},
		{
			desc:    "missing secretmanager.googleapis.com prefix",
			input:   `"projects/project1/secrets/pass/versions/latest"`,
			wantErr: `invalid secret reference "projects/project1/secrets/pass/versions/latest"`,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := ParseInlineSecretRef(tc.input)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("ParseInlineSecretRef mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSecretRefResourceNameAndRegionalEndpoint(t *testing.T) {
	globalRef := SecretRef{Project: "p1", SecretID: "s1", Version: "latest"}
	if got, want := globalRef.ResourceName(), "projects/p1/secrets/s1/versions/latest"; got != want {
		t.Errorf("global ResourceName() = %q, want %q", got, want)
	}

	regionalRef := SecretRef{Project: "p1", Location: "us-central1", SecretID: "s1", Version: "3"}
	if got, want := regionalRef.ResourceName(), "projects/p1/locations/us-central1/secrets/s1/versions/3"; got != want {
		t.Errorf("regional ResourceName() = %q, want %q", got, want)
	}

	if got, want := regionalSecretManagerEndpoint("us-central1"), "secretmanager.us-central1.rep.googleapis.com:443"; got != want {
		t.Errorf("regionalSecretManagerEndpoint() = %q, want %q", got, want)
	}
}

func TestParseConfig_InlineSecretResolution(t *testing.T) {
	clientsByLocation := map[string]*fakeSecretManagerClient{
		"": {
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/project1/secrets/pass/versions/latest": makeSecretPayload("latest-pass"),
				"projects/project1/secrets/pass/versions/3":      makeSecretPayload("v3-pass"),
				"projects/project3/secrets/pass/versions/latest": makeSecretPayload(`p#ss: "with" {braces}`),
				"projects/project1/secrets/num/versions/1":       makeSecretPayload("123456"),
			},
		},
		"us-central1": {
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/project1/locations/us-central1/secrets/pass/versions/latest": makeSecretPayload("regional-usc1-pass"),
			},
		},
		"europe-west1": {
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/project2/locations/europe-west1/secrets/api-key/versions/2": makeSecretPayload("regional-euw1-key"),
			},
		},
	}
	// Clients are created sequentially before the parallel fetches start, so
	// appending here without a lock is safe.
	var initLocations []string
	factory := func(_ context.Context, location string, _ ...option.ClientOption) (SecretManagerClient, error) {
		initLocations = append(initLocations, location)
		c, ok := clientsByLocation[location]
		if !ok {
			return nil, fmt.Errorf("unexpected client location %q", location)
		}
		return c, nil
	}

	t.Setenv("PROJECT_ID", "project1")
	t.Setenv("EMBEDDED_REF", `__REF__("//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/3")`)

	yamlInput := `
# Commented out ref should be ignored: __REF__("//secretmanager.googleapis.com/projects/nonexistent/secrets/nope/versions/1")
sources:
  pg-default:
    kind: postgres
    host: 127.0.0.1
    port: 5432
    database: flights
    user: app_user # inline comment __REF__("//secretmanager.googleapis.com/projects/nonexistent/secrets/nope/versions/2")
    password: __REF__("//secretmanager.googleapis.com/projects/${PROJECT_ID}/secrets/pass/versions/latest")
  pg-dedup:
    kind: postgres
    host: 127.0.0.2
    port: 5432
    database: flights
    user: app_user
    password: __REF__ ( '//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/latest' )
  pg-from-env:
    kind: postgres
    host: 127.0.0.3
    port: 5432
    database: flights
    user: app_user
    password: ${EMBEDDED_REF}
  pg-quoted-special-chars:
    kind: postgres
    host: 127.0.0.4
    port: 5432
    database: flights
    user: "__REF__(\"//secretmanager.googleapis.com/projects/project1/secrets/num/versions/1\")"
    password: '__REF__("//secretmanager.googleapis.com/projects/project3/secrets/pass/versions/latest")'
  pg-regional:
    kind: postgres
    host: 127.0.0.5
    port: 5432
    database: flights
    user: app_user
    password: __REF__("//secretmanager.googleapis.com/projects/project1/locations/us-central1/secrets/pass/versions/latest")
  pg-regional-dedup:
    kind: postgres
    host: 127.0.0.6
    port: 5432
    database: flights
    user: app_user
    password: '__REF__("//secretmanager.googleapis.com/projects/project1/locations/us-central1/secrets/pass/versions/latest")'
  api-source:
    kind: http
    baseUrl: https://api.example.com/
    headers:
      Authorization: Bearer __REF__("//secretmanager.googleapis.com/projects/project1/secrets/pass/versions/3")
      X-Regional-Key: __REF__("//secretmanager.googleapis.com/projects/project2/locations/europe-west1/secrets/api-key/versions/2")
tools:
  get_item:
    kind: http
    source: api-source
    method: GET
    path: items/{{.item_id}}
    description: Fetch item by ID
prompts:
  code_review:
    description: Review code
    messages:
      - content: "Review this snippet: {{.code}}"
    arguments:
      - name: code
        description: Code to review
`

	parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: factory}
	cfg, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}

	pgDefault, ok := cfg.Sources["pg-default"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-default, got %T", cfg.Sources["pg-default"])
	}
	if pgDefault.Password != "latest-pass" {
		t.Errorf("pg-default password = %q, want %q", pgDefault.Password, "latest-pass")
	}

	pgDedup, ok := cfg.Sources["pg-dedup"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-dedup, got %T", cfg.Sources["pg-dedup"])
	}
	if pgDedup.Password != "latest-pass" {
		t.Errorf("pg-dedup password = %q, want %q", pgDedup.Password, "latest-pass")
	}

	pgFromEnv, ok := cfg.Sources["pg-from-env"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-from-env, got %T", cfg.Sources["pg-from-env"])
	}
	if pgFromEnv.Password != "v3-pass" {
		t.Errorf("pg-from-env password = %q, want %q", pgFromEnv.Password, "v3-pass")
	}

	pgSpecial, ok := cfg.Sources["pg-quoted-special-chars"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-quoted-special-chars, got %T", cfg.Sources["pg-quoted-special-chars"])
	}
	if pgSpecial.User != "123456" {
		t.Errorf("pg-quoted-special-chars user = %q, want %q", pgSpecial.User, "123456")
	}
	wantSpecial := `p#ss: "with" {braces}`
	if pgSpecial.Password != wantSpecial {
		t.Errorf("pg-quoted-special-chars password = %q, want %q", pgSpecial.Password, wantSpecial)
	}

	pgRegional, ok := cfg.Sources["pg-regional"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-regional, got %T", cfg.Sources["pg-regional"])
	}
	if pgRegional.Password != "regional-usc1-pass" {
		t.Errorf("pg-regional password = %q, want %q", pgRegional.Password, "regional-usc1-pass")
	}

	pgRegionalDedup, ok := cfg.Sources["pg-regional-dedup"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg-regional-dedup, got %T", cfg.Sources["pg-regional-dedup"])
	}
	if pgRegionalDedup.Password != "regional-usc1-pass" {
		t.Errorf("pg-regional-dedup password = %q, want %q", pgRegionalDedup.Password, "regional-usc1-pass")
	}

	httpCfg, ok := cfg.Sources["api-source"].(httpsrc.Config)
	if !ok {
		t.Fatalf("expected httpsrc.Config for api-source, got %T", cfg.Sources["api-source"])
	}
	if got := httpCfg.DefaultHeaders["Authorization"]; got != "Bearer v3-pass" {
		t.Errorf("Authorization header = %q, want %q", got, "Bearer v3-pass")
	}
	if got := httpCfg.DefaultHeaders["X-Regional-Key"]; got != "regional-euw1-key" {
		t.Errorf("X-Regional-Key header = %q, want %q", got, "regional-euw1-key")
	}

	// Verify existing {{.param}} Go templates in HTTP tools and prompts are preserved untouched.
	toolCfg, ok := cfg.Tools["get_item"].(httptool.Config)
	if !ok {
		t.Fatalf("expected httptool.Config for get_item, got %T", cfg.Tools["get_item"])
	}
	if toolCfg.Path != "items/{{.item_id}}" {
		t.Errorf("get_item path = %q, want %q", toolCfg.Path, "items/{{.item_id}}")
	}

	promptCfg, ok := cfg.Prompts["code_review"].(*custom.Config)
	if !ok {
		t.Fatalf("expected *custom.Config for code_review, got %T", cfg.Prompts["code_review"])
	}
	if len(promptCfg.Messages) != 1 || promptCfg.Messages[0].Content != "Review this snippet: {{.code}}" {
		t.Errorf("code_review prompt messages = %+v, want {{.code}} preserved", promptCfg.Messages)
	}

	// Verify one client initialized per unique location ("", "us-central1", "europe-west1").
	wantLocations := []string{"", "us-central1", "europe-west1"}
	if diff := cmp.Diff(wantLocations, initLocations); diff != "" {
		t.Errorf("initialized client locations mismatch (-want +got):\n%s", diff)
	}

	// Verify each unique secret is fetched exactly once, and all clients are closed.
	// Fetches run in parallel, so compare sorted lists.
	wantGlobalAccessed := []string{
		"projects/project1/secrets/num/versions/1",
		"projects/project1/secrets/pass/versions/3",
		"projects/project1/secrets/pass/versions/latest",
		"projects/project3/secrets/pass/versions/latest",
	}
	if diff := cmp.Diff(wantGlobalAccessed, sortedCopy(clientsByLocation[""].accessed)); diff != "" {
		t.Errorf("global accessed secrets mismatch (-want +got):\n%s", diff)
	}
	wantUSC1Accessed := []string{
		"projects/project1/locations/us-central1/secrets/pass/versions/latest",
	}
	if diff := cmp.Diff(wantUSC1Accessed, sortedCopy(clientsByLocation["us-central1"].accessed)); diff != "" {
		t.Errorf("us-central1 accessed secrets mismatch (-want +got):\n%s", diff)
	}
	wantEUW1Accessed := []string{
		"projects/project2/locations/europe-west1/secrets/api-key/versions/2",
	}
	if diff := cmp.Diff(wantEUW1Accessed, sortedCopy(clientsByLocation["europe-west1"].accessed)); diff != "" {
		t.Errorf("europe-west1 accessed secrets mismatch (-want +got):\n%s", diff)
	}
	for loc, c := range clientsByLocation {
		if !c.closed {
			t.Errorf("expected Secret Manager client for location %q to be closed", loc)
		}
	}
}

// TestParseConfig_SecretValuesAreInsertedVerbatim verifies that secret values
// that contain YAML special characters are inserted exactly as they are, and
// cannot change the structure of the config.
func TestParseConfig_SecretValuesAreInsertedVerbatim(t *testing.T) {
	payloads := []string{
		"yaml: injected",
		"secret\n    injectedKey: evil",
		"{injected: map}",
		"[injected1, injected2]",
		"pass'\n    injectedKey: 'evil",
		"pass\"\n    injectedKey: \"evil",
		`{"key": "va\"lue"}`,
		`p#ss \n\t back\slash`,
		"tab\there\nnewline\n",
		"  leading and trailing spaces  ",
		"- list item",
		"&anchor *alias !tag",
		"null",
		"123",
		"true",
	}
	refStyles := []string{
		`__REF__("//secretmanager.googleapis.com/projects/p1/secrets/s1/versions/1")`,
		`'__REF__("//secretmanager.googleapis.com/projects/p1/secrets/s1/versions/1")'`,
		`"__REF__(\"//secretmanager.googleapis.com/projects/p1/secrets/s1/versions/1\")"`,
	}

	for i, payload := range payloads {
		for j, ref := range refStyles {
			t.Run(fmt.Sprintf("payload%d/style%d", i, j), func(t *testing.T) {
				fake := &fakeSecretManagerClient{
					secrets: map[string]*secretmanagerpb.SecretPayload{
						"projects/p1/secrets/s1/versions/1": makeSecretPayload(payload),
					},
				}
				yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: ` + ref + "\n"

				parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: fakeFactory(fake)}
				cfg, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
				if err != nil {
					t.Fatalf("ParseConfig failed: %v", err)
				}
				pg, ok := cfg.Sources["pg1"].(pgsrc.Config)
				if !ok {
					t.Fatalf("expected pgsrc.Config for pg1, got %T", cfg.Sources["pg1"])
				}
				if pg.Password != payload {
					t.Errorf("password = %q, want %q", pg.Password, payload)
				}
				if pg.User != "u" || pg.Database != "db" || pg.Host != "127.0.0.1" {
					t.Errorf("config structure changed: user=%q database=%q host=%q", pg.User, pg.Database, pg.Host)
				}
			})
		}
	}
}

func TestParseConfig_InvalidConfigFailsBeforeFetchingSecrets(t *testing.T) {
	const secretValue = "super-secret-value"
	fakeCalled := false
	factory := func(context.Context, string, ...option.ClientOption) (SecretManagerClient, error) {
		fakeCalled = true
		return &fakeSecretManagerClient{
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/p1/secrets/s1/versions/1": makeSecretPayload(secretValue),
			},
		}, nil
	}

	// "databse" is a typo for "database", so strict decoding fails.
	yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
databse: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/s1/versions/1")
`
	parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: factory}
	_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err == nil {
		t.Fatalf("expected config validation error, got nil")
	}
	if fakeCalled {
		t.Errorf("Secret Manager was called for an invalid config")
	}
	if strings.Contains(err.Error(), secretValue) {
		t.Fatalf("error message leaked secret payload: %v", err)
	}
}

func TestParseConfig_SecretResolutionFailFastErrors(t *testing.T) {
	t.Run("missing secret fails fast", func(t *testing.T) {
		fake := &fakeSecretManagerClient{secrets: map[string]*secretmanagerpb.SecretPayload{}}

		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/missing/versions/latest")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: fakeFactory(fake)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), `failed to access secret "projects/p1/secrets/missing/versions/latest"`) {
			t.Fatalf("expected missing secret error, got: %v", err)
		}
	})

	t.Run("corrupted CRC32C checksum fails fast", func(t *testing.T) {
		badCRC := int64(99999)
		fake := &fakeSecretManagerClient{
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/p1/secrets/corrupt/versions/1": {
					Data:       []byte("secret-data"),
					DataCrc32C: &badCRC,
				},
			},
		}

		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/corrupt/versions/1")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: fakeFactory(fake)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), "failed CRC32C integrity check") {
			t.Fatalf("expected CRC32C integrity error, got: %v", err)
		}
		if strings.Contains(err.Error(), "secret-data") {
			t.Fatalf("error message leaked secret payload: %v", err)
		}
	})

	t.Run("invalid UTF-8 secret payload fails fast", func(t *testing.T) {
		fake := &fakeSecretManagerClient{
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/p1/secrets/invalid-utf8/versions/1": makeSecretPayloadBytes([]byte{0xe2, 0x8c}),
			},
		}

		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/invalid-utf8/versions/1")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: fakeFactory(fake)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
			t.Fatalf("expected invalid UTF-8 error, got: %v", err)
		}
	})

	t.Run("nil secret payload fails fast", func(t *testing.T) {
		fake := &fakeSecretManagerClient{
			secrets: map[string]*secretmanagerpb.SecretPayload{
				"projects/p1/secrets/empty/versions/1": nil,
			},
		}

		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/empty/versions/1")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: fakeFactory(fake)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), "returned an empty payload") {
			t.Fatalf("expected empty payload error, got: %v", err)
		}
	})

	t.Run("client initialization error fails fast", func(t *testing.T) {
		factory := func(context.Context, string, ...option.ClientOption) (SecretManagerClient, error) {
			return nil, fmt.Errorf("ADC credentials unavailable")
		}

		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/pass/versions/1")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: factory}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), "failed to initialize Secret Manager client") {
			t.Fatalf("expected client initialization error, got: %v", err)
		}
	})

	t.Run("unclosed __REF__ fails fast", func(t *testing.T) {
		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: '__REF__("//secretmanager.googleapis.com/projects/p1/secrets/pass/versions/1"'
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: failingFactory(t)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), "unclosed __REF__(...) secret reference") {
			t.Fatalf("expected unclosed __REF__ error, got: %v", err)
		}
	})

	t.Run("malformed __REF__ URI fails fast", func(t *testing.T) {
		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("invalid-uri")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: failingFactory(t)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), `invalid secret reference "invalid-uri"`) {
			t.Fatalf("expected invalid secret reference error, got: %v", err)
		}
	})

	t.Run("invalid location fails fast", func(t *testing.T) {
		yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/locations/us_central1/secrets/pass/versions/1")
`
		parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: failingFactory(t)}
		_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
		if err == nil || !strings.Contains(err.Error(), `invalid location "us_central1"`) {
			t.Fatalf("expected invalid location error, got: %v", err)
		}
	})
}

func TestOfflineAndMigrateDoNotFetchSecrets(t *testing.T) {
	nestedYAML := `sources:
  pg1:
    kind: postgres
    host: 127.0.0.1
    port: 5432
    database: db
    user: u
    password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/pass/versions/latest")
`

	// 1. ConvertConfig (used by 'toolbox migrate') preserves __REF__(...) without fetching secrets.
	converted, err := ConvertConfig(context.Background(), []byte(nestedYAML))
	if err != nil {
		t.Fatalf("ConvertConfig failed: %v", err)
	}
	if !strings.Contains(string(converted), `//secretmanager.googleapis.com/projects/p1/secrets/pass/versions/latest`) {
		t.Errorf("expected ConvertConfig output to retain secret reference, got:\n%s", string(converted))
	}

	// 2. AllowMissingEnvVars (used by offline 'toolbox skills-generate') skips Secret Manager RPCs.
	ctx, err := testutils.ContextWithNewLogger()
	if err != nil {
		t.Fatalf("ContextWithNewLogger failed: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "tools.yaml")
	if err := os.WriteFile(cfgPath, []byte(nestedYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	opts := &ToolboxOptions{Config: cfgPath}
	offlineParser := &ConfigParser{AllowMissingEnvVars: true, secretClientFactory: failingFactory(t)}
	if _, err := opts.LoadConfig(ctx, offlineParser); err != nil {
		t.Fatalf("LoadConfig in offline mode failed: %v", err)
	}
}

func TestParseConfig_NoSecretRefsDoesNotCreateClient(t *testing.T) {
	yamlInput := `
# __REF__("//secretmanager.googleapis.com/projects/p1/secrets/s1/versions/1") in a comment only
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: plain-password
`
	parser := &ConfigParser{runtimeRegion: notOnCloudRunOrGKE, secretClientFactory: failingFactory(t)}
	cfg, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}
	pg, ok := cfg.Sources["pg1"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg1, got %T", cfg.Sources["pg1"])
	}
	if pg.Password != "plain-password" {
		t.Errorf("password = %q, want %q", pg.Password, "plain-password")
	}
}

func TestCheckSecretRegions(t *testing.T) {
	global := SecretRef{Project: "p1", SecretID: "s1", Version: "1"}
	usc1 := SecretRef{Project: "p1", Location: "us-central1", SecretID: "s1", Version: "1"}
	euw1 := SecretRef{Project: "p1", Location: "europe-west1", SecretID: "s1", Version: "1"}

	tcs := []struct {
		desc         string
		detectRegion runtimeRegionFunc
		refs         []SecretRef
		wantErr      string
	}{
		{
			desc:         "not on Cloud Run or GKE allows any secret",
			detectRegion: notOnCloudRunOrGKE,
			refs:         []SecretRef{global, usc1, euw1},
		},
		{
			desc:         "same region is allowed",
			detectRegion: runningIn("us-central1"),
			refs:         []SecretRef{usc1},
		},
		{
			desc:         "different region is rejected",
			detectRegion: runningIn("us-central1"),
			refs:         []SecretRef{usc1, euw1},
			wantErr:      `is in region "europe-west1", but Toolbox runs on Cloud Run or GKE in region "us-central1"`,
		},
		{
			desc:         "global secret is rejected",
			detectRegion: runningIn("us-central1"),
			refs:         []SecretRef{global},
			wantErr:      `is a global secret, but Toolbox runs on Cloud Run or GKE in region "us-central1"`,
		},
		{
			desc: "region detection error is returned",
			detectRegion: func(context.Context) (string, error) {
				return "", fmt.Errorf("metadata server unavailable")
			},
			refs:    []SecretRef{usc1},
			wantErr: "metadata server unavailable",
		},
	}

	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			err := checkSecretRegions(context.Background(), tc.refs, tc.detectRegion)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestParseConfig_SecretRegionMismatchFailsBeforeFetch(t *testing.T) {
	yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/locations/europe-west1/secrets/pass/versions/1")
`
	parser := &ConfigParser{runtimeRegion: runningIn("us-central1"), secretClientFactory: failingFactory(t)}
	_, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err == nil || !strings.Contains(err.Error(), "the secret must be in the same region as Toolbox") {
		t.Fatalf("expected region mismatch error, got: %v", err)
	}
}

func TestParseConfig_SecretInSameRegionIsResolved(t *testing.T) {
	fake := &fakeSecretManagerClient{
		secrets: map[string]*secretmanagerpb.SecretPayload{
			"projects/p1/locations/us-central1/secrets/pass/versions/1": makeSecretPayload("regional-pass"),
		},
	}
	yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/locations/us-central1/secrets/pass/versions/1")
`
	parser := &ConfigParser{runtimeRegion: runningIn("us-central1"), secretClientFactory: fakeFactory(fake)}
	cfg, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}
	pg, ok := cfg.Sources["pg1"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg1, got %T", cfg.Sources["pg1"])
	}
	if pg.Password != "regional-pass" {
		t.Errorf("password = %q, want %q", pg.Password, "regional-pass")
	}
}

func TestOfflineSkipsSecretRegionCheck(t *testing.T) {
	yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/secrets/pass/versions/1")
`
	parser := &ConfigParser{
		AllowMissingEnvVars: true,
		runtimeRegion: func(context.Context) (string, error) {
			t.Errorf("region detection must not run in offline mode")
			return "", nil
		},
		secretClientFactory: failingFactory(t),
	}
	if _, err := parser.ParseConfig(context.Background(), []byte(yamlInput)); err != nil {
		t.Fatalf("ParseConfig in offline mode failed: %v", err)
	}
}

func TestRegionFromZone(t *testing.T) {
	tcs := []struct {
		zone    string
		want    string
		wantErr bool
	}{
		{zone: "us-central1-a", want: "us-central1"},
		{zone: "europe-west4-b", want: "europe-west4"},
		{zone: "northamerica-northeast1-c", want: "northamerica-northeast1"},
		{zone: "", wantErr: true},
		{zone: "uscentral1", wantErr: true},
		{zone: "us-central1-", wantErr: true},
	}
	for _, tc := range tcs {
		t.Run(tc.zone, func(t *testing.T) {
			got, err := regionFromZone(tc.zone)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for zone %q, got region %q", tc.zone, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("regionFromZone(%q) = %q, want %q", tc.zone, got, tc.want)
			}
		})
	}
}

func TestDetectRuntimeRegion_NotOnCloudRunOrGKE(t *testing.T) {
	t.Setenv("K_SERVICE", "")
	t.Setenv("CLOUD_RUN_JOB", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	region, err := detectRuntimeRegion(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if region != "" {
		t.Errorf("region = %q, want empty", region)
	}
}

func TestOfflineSkipsSecretRefParsingWithUnsetRegionEnvVar(t *testing.T) {
	// parseEnv treats a set-but-empty variable the same as an unset one. In
	// offline mode, it replaces ${SECRET_REGION} with "SECRET_REGION", which
	// is not a valid location.
	t.Setenv("SECRET_REGION", "")

	yamlInput := `
kind: source
name: pg1
type: postgres
host: 127.0.0.1
port: 5432
database: db
user: u
password: __REF__("//secretmanager.googleapis.com/projects/p1/locations/${SECRET_REGION}/secrets/pass/versions/1")
`
	parser := &ConfigParser{
		AllowMissingEnvVars: true,
		runtimeRegion: func(context.Context) (string, error) {
			t.Errorf("region detection must not run in offline mode")
			return "", nil
		},
		secretClientFactory: failingFactory(t),
	}
	cfg, err := parser.ParseConfig(context.Background(), []byte(yamlInput))
	if err != nil {
		t.Fatalf("ParseConfig in offline mode failed: %v", err)
	}

	pg, ok := cfg.Sources["pg1"].(pgsrc.Config)
	if !ok {
		t.Fatalf("expected pgsrc.Config for pg1, got %T", cfg.Sources["pg1"])
	}
	want := `__REF__("//secretmanager.googleapis.com/projects/p1/locations/SECRET_REGION/secrets/pass/versions/1")`
	if pg.Password != want {
		t.Errorf("password = %q, want %q", pg.Password, want)
	}
}
