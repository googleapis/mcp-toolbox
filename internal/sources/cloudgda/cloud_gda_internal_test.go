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

package cloudgda

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestContextBearerCreds(t *testing.T) {
	t.Parallel()
	creds := contextBearerCreds{}

	if !creds.RequireTransportSecurity() {
		t.Fatal("RequireTransportSecurity() = false, want true")
	}

	t.Run("attaches bearer token from context", func(t *testing.T) {
		t.Parallel()
		ctx := withBearerToken(context.Background(), "test-access-token")
		got, err := creds.GetRequestMetadata(ctx)
		if err != nil {
			t.Fatalf("GetRequestMetadata() unexpected error: %v", err)
		}
		want := map[string]string{"authorization": "Bearer test-access-token"}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("GetRequestMetadata() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("rejects missing or whitespace token", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			ctx  context.Context
		}{
			{name: "missing", ctx: context.Background()},
			{name: "empty", ctx: withBearerToken(context.Background(), "")},
			{name: "whitespace", ctx: withBearerToken(context.Background(), "   ")},
		} {
			if _, err := creds.GetRequestMetadata(tc.ctx); err == nil {
				t.Errorf("%s: expected error for missing/empty token, got nil", tc.name)
			}
		}
	})
}
