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

package sources

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"

	"cloud.google.com/go/cloudsqlconn"
	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// NormalizeValue converts specific database types to friendly representations (e.g. UUID to string).
func NormalizeValue(val any, oid uint32) any {
	// 2950 is the standard OID for UUID in PostgreSQL
	if oid == 2950 {
		if b, ok := val.([16]byte); ok {
			return uuid.UUID(b).String()
		}
	}
	// 2951 is the standard OID for _uuid (UUID array) in PostgreSQL
	if oid == 2951 {
		if arr, ok := val.([][16]byte); ok {
			strs := make([]string, len(arr))
			for i, b := range arr {
				strs[i] = uuid.UUID(b).String()
			}
			return strs
		}
		if arr, ok := val.([]any); ok {
			strs := make([]any, len(arr))
			for i, item := range arr {
				if b, ok := item.([16]byte); ok {
					strs[i] = uuid.UUID(b).String()
				} else {
					strs[i] = item
				}
			}
			return strs
		}
	}
	// Geometric types other than point, and tid, are decoded by pgx into
	// pgtype structs without a MarshalJSON method, which encoding/json would
	// otherwise return as their Go fields (e.g. {"P":[{"X":1,"Y":2}],"Valid":true}).
	// Return them in PostgreSQL's text format instead.
	if textFormatOIDs[oid] {
		return pgValueToText(val)
	}
	if textFormatArrayOIDs[oid] {
		if arr, ok := val.([]any); ok {
			strs := make([]any, len(arr))
			for i, item := range arr {
				strs[i] = pgValueToText(item)
			}
			return strs
		}
	}
	// 1560 is the OID for bit and 1562 for varbit in PostgreSQL. pgx decodes
	// them into pgtype.Bits, which has no JSON encoding of its own, so without
	// this B'1010' would be returned as {"Bytes":"oA==","Len":4,"Valid":true}.
	// Return the bit string instead, e.g. "1010".
	if oid == 1560 || oid == 1562 {
		if s, ok := pgBitsText(val); ok {
			return s
		}
	}
	// 1561 (_bit) and 1563 (_varbit) are the corresponding array OIDs.
	if oid == 1561 || oid == 1563 {
		if arr, ok := val.([]any); ok {
			strs := make([]any, len(arr))
			for i, item := range arr {
				if s, ok := pgBitsText(item); ok {
					strs[i] = s
				} else {
					strs[i] = item
				}
			}
			return strs
		}
	}
	// PostgreSQL range and multirange types (e.g. int4range, daterange,
	// tstzrange, int4multirange). pgx decodes them into pgtype.Range and
	// pgtype.Multirange, which have no JSON encoding of their own, so without
	// this they would be returned as
	// {"Lower":1,"Upper":10,"LowerType":105,"UpperType":101,"Valid":true}.
	// Return PostgreSQL's text form instead, e.g. "[1,10)" or "{[1,3),[5,7)}".
	if pgRangeOIDs[oid] {
		if s, ok := pgRangeText(val, oid); ok {
			return s
		}
	}
	if elemOID, ok := pgRangeArrayElemOIDs[oid]; ok {
		if arr, ok := val.([]any); ok {
			strs := make([]any, len(arr))
			for i, item := range arr {
				if s, ok := pgRangeText(item, elemOID); ok {
					strs[i] = s
				} else {
					strs[i] = item
				}
			}
			return strs
		}
	}
	return val
}

// textFormatOIDs are the PostgreSQL types (lseg, path, box, polygon, line,
// circle and tid) whose pgx values are returned in text format.
var textFormatOIDs = map[uint32]bool{601: true, 602: true, 603: true, 604: true, 628: true, 718: true, 27: true}

// textFormatArrayOIDs are the array types of textFormatOIDs.
var textFormatArrayOIDs = map[uint32]bool{1018: true, 1019: true, 1020: true, 1027: true, 629: true, 719: true, 1010: true}

// pgValueToText converts a pgx geometric or tid value to its PostgreSQL text
// format. Any other value, including nil, is returned unchanged.
func pgValueToText(val any) any {
	switch val.(type) {
	case pgtype.Lseg, pgtype.Path, pgtype.Box, pgtype.Polygon, pgtype.Line, pgtype.Circle, pgtype.TID:
		text, err := val.(driver.Valuer).Value()
		if err != nil {
			return val
		}
		return text
	default:
		return val
	}
}

// pgBitsText returns the PostgreSQL text form of a bit or varbit value decoded
// by pgx (e.g. "1010"). It reports false if val is not a valid pgtype.Bits
// (e.g. nil for NULL) or if its Len is negative or longer than its Bytes.
func pgBitsText(val any) (string, bool) {
	b, ok := val.(pgtype.Bits)
	if !ok || !b.Valid || b.Len < 0 || int(b.Len) > len(b.Bytes)*8 {
		return "", false
	}
	var sb strings.Builder
	sb.Grow(int(b.Len))
	for i := 0; i < int(b.Len); i++ {
		if b.Bytes[i/8]&(0x80>>(i%8)) != 0 {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
	}
	return sb.String(), true
}

// GetCloudSQLDialOpts retrieve dial options with the right ip type and user agent for cloud sql
// databases.
func GetCloudSQLOpts(ipType, userAgent string, useIAM bool) ([]cloudsqlconn.Option, error) {
	opts := []cloudsqlconn.Option{cloudsqlconn.WithUserAgent(userAgent)}
	switch strings.ToLower(ipType) {
	case "private":
		opts = append(opts, cloudsqlconn.WithDefaultDialOptions(cloudsqlconn.WithPrivateIP()))
	case "public":
		opts = append(opts, cloudsqlconn.WithDefaultDialOptions(cloudsqlconn.WithPublicIP()))
	case "psc":
		opts = append(opts, cloudsqlconn.WithDefaultDialOptions(cloudsqlconn.WithPSC()))
	default:
		return nil, fmt.Errorf("invalid ipType %s. Must be one of `public`, `private`, or `psc`", ipType)
	}

	if useIAM {
		opts = append(opts, cloudsqlconn.WithIAMAuthN())
	}
	return opts, nil
}

// GetIAMPrincipalEmailFromADC finds the email associated with ADC
func GetIAMPrincipalEmailFromADC(ctx context.Context, dbType string) (string, error) {
	// Finds ADC and returns an HTTP client associated with it
	client, err := google.DefaultClient(ctx,
		"https://www.googleapis.com/auth/userinfo.email")
	if err != nil {
		return "", fmt.Errorf("failed to call userinfo endpoint: %w", err)
	}

	// Retrieve the email associated with the token
	resp, err := client.Get("https://oauth2.googleapis.com/tokeninfo")
	if err != nil {
		return "", fmt.Errorf("failed to call tokeninfo endpoint: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("error reading response body %d: %s", resp.StatusCode, string(bodyBytes))
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("tokeninfo endpoint returned non-OK status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	// Unmarshal response body and get `email`
	var responseJSON map[string]any
	err = json.Unmarshal(bodyBytes, &responseJSON)
	if err != nil {

		return "", fmt.Errorf("error parsing JSON: %v", err)
	}

	emailValue, ok := responseJSON["email"]
	if !ok {
		return "", fmt.Errorf("email not found in response: %v", err)
	}

	fullEmail, ok := emailValue.(string)
	if !ok {
		return "", fmt.Errorf("email field is not a string")
	}

	var username string
	// Format the username based on Database Type
	switch strings.ToLower(dbType) {
	case "mysql":
		username, _, _ = strings.Cut(fullEmail, "@")

	case "postgres":
		// service account email used for IAM should trim the suffix
		username = strings.TrimSuffix(fullEmail, ".gserviceaccount.com")

	default:
		return "", fmt.Errorf("unsupported dbType: %s. Use 'mysql' or 'postgres'", dbType)
	}

	if username == "" {
		return "", fmt.Errorf("username from ADC cannot be an empty string")
	}

	return username, nil
}

func GetIAMAccessToken(ctx context.Context) (string, error) {
	creds, err := google.FindDefaultCredentials(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		return "", fmt.Errorf("failed to find default credentials (run 'gcloud auth application-default login'?): %w", err)
	}

	token, err := creds.TokenSource.Token() // This gets an oauth2.Token
	if err != nil {
		return "", fmt.Errorf("failed to get token from token source: %w", err)
	}

	if !token.Valid() {
		return "", fmt.Errorf("retrieved token is invalid or expired")
	}
	return token.AccessToken, nil
}

// reloadingTokenSource wraps an ADC token source and reloads credentials from
// disk when a token mint fails and the on-disk ADC JSON has changed.
type reloadingTokenSource struct {
	mu                 sync.Mutex
	gen                uint64
	cur                oauth2.TokenSource
	curJSON            []byte
	baseJSON           []byte
	discover           func() (*google.Credentials, error)
	name               string
	logger             log.Logger
	pinnedQuotaProject string
	skipQuotaGuard     bool
	baseQuotaProject   string
}

func (r *reloadingTokenSource) Token() (*oauth2.Token, error) {
	r.mu.Lock()
	cur, gen := r.cur, r.gen
	r.mu.Unlock()
	var tok *oauth2.Token
	var mintErr error
	if cur != nil {
		tok, mintErr = cur.Token()
		if mintErr == nil {
			return tok, nil
		}
	} else {
		mintErr = errors.New("current token source is nil")
	}

	nextTS, err := func() (oauth2.TokenSource, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.gen != gen && r.cur != nil {
			return r.cur, nil
		}
		newCred, err := r.discover()
		if err != nil {
			return nil, fmt.Errorf("failed to reload default credentials after a mint failure (%v): %w", mintErr, err)
		}
		if newCred == nil || newCred.TokenSource == nil {
			return nil, fmt.Errorf("failed to reload default credentials after a mint failure (%v): discovered credentials have no token source", mintErr)
		}
		if bytes.Equal(newCred.JSON, r.curJSON) {
			return nil, mintErr
		}
		if err := r.checkADCDrift(newCred.JSON); err != nil {
			r.warn("refused to adopt reloaded application default credentials", "source", r.name, "error", err.Error())
			return nil, fmt.Errorf("%w (after mint failure: %v)", err, mintErr)
		}
		r.cur, r.curJSON = newCred.TokenSource, newCred.JSON
		r.gen++
		r.warn("adopted reloaded application default credentials from disk after a token mint failure", "source", r.name, "credentialType", adcFieldString(newCred.JSON, "type"))
		return r.cur, nil
	}()
	if err != nil {
		return nil, err
	}
	tok, err = nextTS.Token()
	if err != nil {
		return nil, fmt.Errorf("failed to mint a token from the reloaded default credentials: %w", err)
	}
	return tok, nil
}

func (r *reloadingTokenSource) warn(msg string, keysAndValues ...any) {
	if r.logger != nil {
		r.logger.WarnContext(context.Background(), msg, keysAndValues...)
		return
	}
	slog.Warn(msg, keysAndValues...)
}

// adcRotationFields lists top-level ADC JSON fields allowed to change across routine re-auth or key rotation.
var adcRotationFields = map[string]bool{
	"refresh_token":    true,
	"private_key":      true,
	"private_key_id":   true,
	"expiry":           true,
	"quota_project_id": true,
}

// checkADCDrift rejects reloaded credentials whose identity/endpoint fields or effective quota project changed.
func (r *reloadingTokenSource) checkADCDrift(newJSON []byte) error {
	if field := adcFieldDrift(r.baseJSON, newJSON); field != "" {
		return fmt.Errorf("failed to reload default credentials: the %s field on disk changed from what this server started with, which a routine re-auth would not do; restart the server to adopt the new credentials", field)
	}
	if !r.skipQuotaGuard && r.pinnedQuotaProject == "" && r.baseQuotaProject != "" {
		if qp := adcQuotaProjectFromJSON(newJSON); qp != r.baseQuotaProject {
			return fmt.Errorf("failed to reload default credentials: their quota project changed from %q to %q and clients built from this source still send the original value; restart the server to pick up the change", r.baseQuotaProject, qp)
		}
	}
	return nil
}

// adcFieldDrift returns the first non-rotation field that differs between baseJSON and newJSON, or "".
func adcFieldDrift(baseJSON, newJSON []byte) string {
	base, ok := adcFields(baseJSON)
	if !ok {
		return "unparseable baseline"
	}
	next, ok := adcFields(newJSON)
	if !ok {
		return "unparseable reload"
	}
	fields := make([]string, 0, len(base)+len(next))
	for f := range base {
		fields = append(fields, f)
	}
	for f := range next {
		if _, seen := base[f]; !seen {
			fields = append(fields, f)
		}
	}
	sort.Strings(fields)
	for _, f := range fields {
		if adcRotationFields[f] {
			continue
		}
		if f == "source_credentials" {
			if len(base[f]) == 0 || len(next[f]) == 0 {
				return f
			}
			if _, ok := adcFields(base[f]); !ok {
				return f
			}
			if _, ok := adcFields(next[f]); !ok {
				return f
			}
			if sub := adcFieldDrift(base[f], next[f]); sub != "" {
				return f + "." + sub
			}
			continue
		}
		if !jsonRawEqual(base[f], next[f]) {
			return f
		}
	}
	return ""
}

func jsonRawEqual(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func adcFields(credJSON []byte) (map[string]json.RawMessage, bool) {
	fields := map[string]json.RawMessage{}
	if len(credJSON) == 0 {
		return fields, true
	}
	if err := json.Unmarshal(credJSON, &fields); err != nil || fields == nil {
		return nil, false
	}
	if _, ok := fields["universe_domain"]; !ok {
		fields["universe_domain"] = json.RawMessage(`"googleapis.com"`)
	}
	return fields, true
}

func adcFieldString(credJSON []byte, field string) string {
	fields, ok := adcFields(credJSON)
	if !ok {
		return ""
	}
	var v string
	if err := json.Unmarshal(fields[field], &v); err != nil {
		return ""
	}
	return v
}

const quotaProjectEnvVar = "GOOGLE_CLOUD_QUOTA_PROJECT"

// ADCReloadParams configures NewReloadingDefaultCredentials.
type ADCReloadParams struct {
	Name                  string
	Scopes                []string
	QuotaProjectPin       string
	SkipQuotaProjectGuard bool
}

// NewReloadingDefaultCredentials finds Application Default Credentials and wraps
// their TokenSource so rotated on-disk credentials are reloaded automatically on mint failure.
func NewReloadingDefaultCredentials(ctx context.Context, p ADCReloadParams) (*google.Credentials, error) {
	cred, err := google.FindDefaultCredentials(ctx, p.Scopes...)
	if err != nil {
		return nil, fmt.Errorf("failed to find default Google Cloud credentials with scopes %v: %w", p.Scopes, err)
	}
	cred.TokenSource = newReloadingTokenSource(ctx, cred, p)
	return cred, nil
}

func newReloadingTokenSource(ctx context.Context, cred *google.Credentials, p ADCReloadParams) oauth2.TokenSource {
	return oauth2.ReuseTokenSource(nil, newReloader(ctx, cred, p))
}

func newReloader(ctx context.Context, cred *google.Credentials, p ADCReloadParams) *reloadingTokenSource {
	pinned := p.QuotaProjectPin
	if pinned == "" {
		pinned = os.Getenv(quotaProjectEnvVar)
	}
	logger, err := util.LoggerFromContext(ctx)
	if err != nil {
		logger = nil
	}
	scopes := p.Scopes
	return &reloadingTokenSource{
		cur:      cred.TokenSource,
		curJSON:  cred.JSON,
		baseJSON: cred.JSON,
		discover: func() (*google.Credentials, error) {
			return google.FindDefaultCredentials(context.Background(), scopes...)
		},
		name:               p.Name,
		logger:             logger,
		pinnedQuotaProject: pinned,
		skipQuotaGuard:     p.SkipQuotaProjectGuard,
		baseQuotaProject:   adcQuotaProjectFromJSON(cred.JSON),
	}
}

func adcQuotaProjectFromJSON(credJSON []byte) string {
	if len(credJSON) == 0 {
		return ""
	}
	var f struct {
		QuotaProjectID string `json:"quota_project_id"`
	}
	if err := json.Unmarshal(credJSON, &f); err != nil {
		return ""
	}
	return f.QuotaProjectID
}

// pgRangeOIDs are the OIDs of the built-in PostgreSQL range and multirange types.
var pgRangeOIDs = map[uint32]bool{
	3904: true, // int4range
	3906: true, // numrange
	3908: true, // tsrange
	3910: true, // tstzrange
	3912: true, // daterange
	3926: true, // int8range
	4451: true, // int4multirange
	4532: true, // nummultirange
	4533: true, // tsmultirange
	4534: true, // tstzmultirange
	4535: true, // datemultirange
	4536: true, // int8multirange
}

// pgRangeArrayElemOIDs maps the OIDs of the built-in PostgreSQL range array
// types to the OIDs of their element range types.
var pgRangeArrayElemOIDs = map[uint32]uint32{
	3905: 3904, // _int4range
	3907: 3906, // _numrange
	3909: 3908, // _tsrange
	3911: 3910, // _tstzrange
	3913: 3912, // _daterange
	3927: 3926, // _int8range
}

// pgRangeText returns the PostgreSQL text form of a range or multirange value
// decoded by pgx (e.g. "[1,10)", "empty" or "{[1,3),[5,7)}"), using pgx's own
// text encoding for the given type OID. It reports false if val is not a range
// or multirange value (e.g. nil for NULL).
func pgRangeText(val any, oid uint32) (string, bool) {
	switch val.(type) {
	case pgtype.Range[any], pgtype.Multirange[pgtype.Range[any]]:
	default:
		return "", false
	}
	buf, err := pgtype.NewMap().Encode(oid, pgtype.TextFormatCode, val, nil)
	if err != nil || buf == nil {
		return "", false
	}
	return string(buf), true
}
