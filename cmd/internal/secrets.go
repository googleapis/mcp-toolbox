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
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	"cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/gax-go/v2"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"golang.org/x/sync/errgroup"
	"google.golang.org/api/option"
)

const (
	refKey = "__REF__"

	// secretFetchWorkers is the maximum number of secrets fetched at the same time.
	secretFetchWorkers = 8
	// secretFetchTimeout is the maximum time to fetch all secrets.
	secretFetchTimeout = 60 * time.Second
	// secretAccessTimeout is the maximum time for one AccessSecretVersion call.
	secretAccessTimeout = 10 * time.Second
)

var (
	refOpenRegex                   = regexp.MustCompile(`__REF__\s*\(`)
	globalSecretResourceURIRegex   = regexp.MustCompile(`^//secretmanager\.googleapis\.com/projects/([a-zA-Z0-9._:-]+)/secrets/([a-zA-Z0-9_-]+)/versions/([a-zA-Z0-9_-]+)$`)
	regionalSecretResourceURIRegex = regexp.MustCompile(`^//secretmanager\.googleapis\.com/projects/([a-zA-Z0-9._:-]+)/locations/([a-zA-Z0-9_-]+)/secrets/([a-zA-Z0-9_-]+)/versions/([a-zA-Z0-9_-]+)$`)
	// locationRegex matches lowercase DNS labels, for example "us-central1".
	locationRegex = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$`)
	crc32cTable   = crc32.MakeTable(crc32.Castagnoli)
)

// SecretManagerClient abstracts the Google Cloud Secret Manager client for testing.
type SecretManagerClient interface {
	AccessSecretVersion(ctx context.Context, req *secretmanagerpb.AccessSecretVersionRequest, opts ...gax.CallOption) (*secretmanagerpb.AccessSecretVersionResponse, error)
	Close() error
}

// secretManagerClientFactory creates a Secret Manager client for a location
// ("" means the global endpoint).
type secretManagerClientFactory func(ctx context.Context, location string, opts ...option.ClientOption) (SecretManagerClient, error)

// runtimeRegionDetector returns the region detector that tests set, or the real detector.
func (p *ConfigParser) runtimeRegionDetector() runtimeRegionFunc {
	if p.runtimeRegion != nil {
		return p.runtimeRegion
	}
	return detectRuntimeRegion
}

func regionalSecretManagerEndpoint(location string) string {
	return fmt.Sprintf("secretmanager.%s.rep.googleapis.com:443", location)
}

// newSecretManagerClient creates a Global or Regional Google Cloud Secret Manager client using ADC.
// When location is non-empty, requests are routed to the regional endpoint
// (secretmanager.<location>.rep.googleapis.com:443).
func newSecretManagerClient(ctx context.Context, location string, opts ...option.ClientOption) (SecretManagerClient, error) {
	if location != "" {
		opts = slices.Clone(opts)
		opts = append(opts, option.WithEndpoint(regionalSecretManagerEndpoint(location)))
	}
	return secretmanager.NewClient(ctx, opts...)
}

// secretManagerClientFactory returns the factory that tests set, or the real client factory.
func (p *ConfigParser) secretManagerClientFactory() secretManagerClientFactory {
	if p.secretClientFactory != nil {
		return p.secretClientFactory
	}
	return newSecretManagerClient
}

// SecretRef represents a parsed inline __REF__(...) Secret Manager reference.
type SecretRef struct {
	Project  string
	Location string // empty for Global Secret Manager, non-empty for Regional Secret Manager
	SecretID string
	Version  string
}

// ResourceName returns the Secret Manager secret version resource path.
func (r SecretRef) ResourceName() string {
	if r.Location != "" {
		return fmt.Sprintf("projects/%s/locations/%s/secrets/%s/versions/%s", r.Project, r.Location, r.SecretID, r.Version)
	}
	return fmt.Sprintf("projects/%s/secrets/%s/versions/%s", r.Project, r.SecretID, r.Version)
}

// ParseInlineSecretRef parses the inner expression inside __REF__(...).
// Supports matching double quotes, matching single quotes, or unquoted URI strings of the form:
//   - //secretmanager.googleapis.com/projects/<project>/secrets/<secret>/versions/<version>
//   - //secretmanager.googleapis.com/projects/<project>/locations/<location>/secrets/<secret>/versions/<version>
func ParseInlineSecretRef(rawInner string) (SecretRef, error) {
	trimmed := strings.TrimSpace(rawInner)
	if trimmed == "" {
		return SecretRef{}, fmt.Errorf("empty secret reference in __REF__()")
	}

	uri := trimmed
	first, last := trimmed[0], trimmed[len(trimmed)-1]
	if first == '"' || first == '\'' || last == '"' || last == '\'' {
		if len(trimmed) < 2 || first != last || (first != '"' && first != '\'') {
			return SecretRef{}, fmt.Errorf("mismatched quotes in secret reference __REF__(%s)", rawInner)
		}
		uri = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if uri == "" {
			return SecretRef{}, fmt.Errorf("empty secret reference in __REF__(%s)", rawInner)
		}
	}

	if m := regionalSecretResourceURIRegex.FindStringSubmatch(uri); m != nil {
		if strings.EqualFold(m[2], "global") {
			return SecretRef{}, fmt.Errorf(
				"invalid secret reference %q in __REF__(...): global secrets must omit '/locations/global' and use \"//secretmanager.googleapis.com/projects/<project>/secrets/<secret>/versions/<version>\"",
				uri,
			)
		}
		if !locationRegex.MatchString(m[2]) {
			return SecretRef{}, fmt.Errorf(
				"invalid location %q in secret reference %q: use lowercase letters, digits, and hyphens (for example, \"us-central1\")",
				m[2], uri,
			)
		}
		return SecretRef{
			Project:  m[1],
			Location: m[2],
			SecretID: m[3],
			Version:  m[4],
		}, nil
	}

	if m := globalSecretResourceURIRegex.FindStringSubmatch(uri); m != nil {
		return SecretRef{
			Project:  m[1],
			Location: "",
			SecretID: m[2],
			Version:  m[3],
		}, nil
	}

	return SecretRef{}, fmt.Errorf(
		"invalid secret reference %q in __REF__(...): expected \"//secretmanager.googleapis.com/projects/<project>/secrets/<secret>/versions/<version>\" or \"//secretmanager.googleapis.com/projects/<project>/locations/<location>/secrets/<secret>/versions/<version>\"",
		uri,
	)
}

// replaceInlineSecretRefs parses every __REF__(...) in s. It returns s with each
// reference replaced by resolved[ref.ResourceName()], and the references it found.
// When resolved is nil, use only the returned references.
func replaceInlineSecretRefs(s string, resolved map[string]string) (string, []SecretRef, error) {
	if !strings.Contains(s, refKey) {
		return s, nil, nil
	}

	var out strings.Builder
	var refs []SecretRef
	pos := 0
	for {
		loc := refOpenRegex.FindStringIndex(s[pos:])
		if loc == nil {
			break
		}
		innerStart := pos + loc[1]
		closeRel := strings.IndexByte(s[innerStart:], ')')
		if closeRel == -1 {
			return "", nil, fmt.Errorf("unclosed __REF__(...) secret reference")
		}
		ref, err := ParseInlineSecretRef(s[innerStart : innerStart+closeRel])
		if err != nil {
			return "", nil, err
		}
		refs = append(refs, ref)
		out.WriteString(s[pos : pos+loc[0]])
		out.WriteString(resolved[ref.ResourceName()])
		pos = innerStart + closeRel + 1
	}
	out.WriteString(s[pos:])
	return out.String(), refs, nil
}

// FetchSecretRefs fetches each unique secret version from Secret Manager
// (at most secretFetchWorkers at the same time), and checks the CRC32C checksum
// and UTF-8 of each payload. It returns the payloads by resource name.
func FetchSecretRefs(ctx context.Context, refs []SecretRef, newClient secretManagerClientFactory) (map[string]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}

	var uniqueRefs []SecretRef
	seen := make(map[string]bool, len(refs))
	for _, r := range refs {
		resName := r.ResourceName()
		if !seen[resName] {
			seen[resName] = true
			uniqueRefs = append(uniqueRefs, r)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, secretFetchTimeout)
	defer cancel()

	var baseOpts []option.ClientOption
	if ua, err := util.UserAgentFromContext(ctx); err == nil && ua != "" {
		baseOpts = append(baseOpts, option.WithUserAgent(ua))
	}

	// Create one client for each location before the workers start, so that
	// the workers only read the map.
	clients := make(map[string]SecretManagerClient)
	defer func() {
		for _, c := range clients {
			_ = c.Close()
		}
	}()
	for _, ref := range uniqueRefs {
		if _, ok := clients[ref.Location]; ok {
			continue
		}
		client, err := newClient(ctx, ref.Location, baseOpts...)
		if err != nil {
			return nil, fmt.Errorf("failed to initialize Secret Manager client: %w", err)
		}
		clients[ref.Location] = client
	}

	payloads := make([]string, len(uniqueRefs))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(secretFetchWorkers)
	for i, ref := range uniqueRefs {
		g.Go(func() error {
			payload, err := accessSecret(gctx, clients[ref.Location], ref.ResourceName())
			if err != nil {
				return err
			}
			payloads[i] = payload
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	resolved := make(map[string]string, len(uniqueRefs))
	for i, ref := range uniqueRefs {
		resolved[ref.ResourceName()] = payloads[i]
	}
	return resolved, nil
}

// accessSecret fetches one secret version, with a timeout for the call, and checks the payload.
func accessSecret(ctx context.Context, client SecretManagerClient, resName string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, secretAccessTimeout)
	defer cancel()

	resp, err := client.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{
		Name: resName,
	})
	if err != nil {
		return "", fmt.Errorf("failed to access secret %q: %w", resName, err)
	}

	payload := resp.GetPayload()
	if payload == nil {
		return "", fmt.Errorf("secret %q returned an empty payload", resName)
	}

	data := payload.GetData()
	if payload.DataCrc32C != nil {
		if int64(crc32.Checksum(data, crc32cTable)) != payload.GetDataCrc32C() {
			return "", fmt.Errorf("secret %q failed CRC32C integrity check", resName)
		}
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("secret %q payload is not valid UTF-8", resName)
	}
	return string(data), nil
}

// quotedString is always encoded as a double-quoted YAML scalar. Characters
// such as ", ', #, \, and newlines in a secret are escaped, so they cannot
// change the structure of the YAML or the value.
type quotedString string

func (s quotedString) MarshalYAML() ([]byte, error) {
	return []byte(strconv.Quote(string(s))), nil
}

// collectSecretRefsFromValue collects __REF__(...) references from the string
// values of a decoded YAML value. Map keys are ignored.
func collectSecretRefsFromValue(v any, out *[]SecretRef) error {
	switch val := v.(type) {
	case string:
		_, found, err := replaceInlineSecretRefs(val, nil)
		if err != nil {
			return err
		}
		*out = append(*out, found...)
	case yaml.MapSlice:
		for _, item := range val {
			if err := collectSecretRefsFromValue(item.Value, out); err != nil {
				return err
			}
		}
	case []any:
		for _, elem := range val {
			if err := collectSecretRefsFromValue(elem, out); err != nil {
				return err
			}
		}
	}
	return nil
}

// replaceSecretRefs replaces __REF__(...) references in the string values of a
// decoded YAML value with the resolved secrets. Map keys are ignored.
func replaceSecretRefs(v any, resolved map[string]string) (any, error) {
	switch val := v.(type) {
	case string:
		if !strings.Contains(val, refKey) {
			return val, nil
		}
		out, _, err := replaceInlineSecretRefs(val, resolved)
		if err != nil {
			return nil, err
		}
		return quotedString(out), nil
	case yaml.MapSlice:
		for i := range val {
			newVal, err := replaceSecretRefs(val[i].Value, resolved)
			if err != nil {
				return nil, err
			}
			val[i].Value = newVal
		}
	case []any:
		for i := range val {
			newVal, err := replaceSecretRefs(val[i], resolved)
			if err != nil {
				return nil, err
			}
			val[i] = newVal
		}
	}
	return v, nil
}

// checkSecretRegions returns an error if Toolbox runs on Cloud Run or GKE and
// a secret is not a regional secret in the same region as Toolbox.
func checkSecretRegions(ctx context.Context, refs []SecretRef, detectRegion runtimeRegionFunc) error {
	region, err := detectRegion(ctx)
	if err != nil {
		return err
	}
	if region == "" {
		// Toolbox does is not running on Cloud Run or GKE.
		return nil
	}
	for _, ref := range refs {
		if ref.Location == "" {
			return fmt.Errorf(
				"secret %q is a global secret, but Toolbox runs on Cloud Run or GKE in region %q: use a regional secret in the same region (\"//secretmanager.googleapis.com/projects/<project>/locations/%s/secrets/<secret>/versions/<version>\")",
				ref.ResourceName(), region, region,
			)
		}
		if ref.Location != region {
			return fmt.Errorf(
				"secret %q is in region %q, but Toolbox runs on Cloud Run or GKE in region %q: the secret must be in the same region as Toolbox",
				ref.ResourceName(), ref.Location, region,
			)
		}
	}
	return nil
}

// resolveSecretRefsInYAML replaces __REF__(...) references in YAML string
// values with secrets from Secret Manager. It returns nil when raw has no
// references, or when p.AllowMissingEnvVars is true (offline commands such as
// skills-generate). Offline, it does not parse the references, because a
// missing environment variable in a reference (for example,
// locations/${SECRET_REGION}) is replaced with the variable name, which is
// not a valid reference.
// On Cloud Run and GKE, each secret must be in the same region as Toolbox.
func (p *ConfigParser) resolveSecretRefsInYAML(ctx context.Context, raw []byte) ([]byte, error) {

	if p.AllowMissingEnvVars || !bytes.Contains(raw, []byte(refKey)) {
		return nil, nil
	}

	if !bytes.Contains(raw, []byte(refKey)) {
		return nil, nil
	}

	// Parse the YAML first, so that references are found only in string
	// values (not in comments or map keys).
	var docs []any
	decoder := yaml.NewDecoder(bytes.NewReader(raw), yaml.UseOrderedMap())
	for {
		var doc any
		if err := decoder.Decode(&doc); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		docs = append(docs, doc)
	}

	var refs []SecretRef
	for _, doc := range docs {
		if err := collectSecretRefsFromValue(doc, &refs); err != nil {
			return nil, err
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}

	if err := checkSecretRegions(ctx, refs, p.runtimeRegionDetector()); err != nil {
		return nil, err
	}

	resolved, err := FetchSecretRefs(ctx, refs, p.secretManagerClientFactory())
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out, yaml.UseLiteralStyleIfMultiline(true))
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		doc, err := replaceSecretRefs(doc, resolved)
		if err != nil {
			return nil, err
		}
		if err := encoder.Encode(doc); err != nil {
			// Do not include err: it can contain secret values.
			return nil, fmt.Errorf("failed to encode config with resolved secret references")
		}
	}
	return out.Bytes(), nil
}
