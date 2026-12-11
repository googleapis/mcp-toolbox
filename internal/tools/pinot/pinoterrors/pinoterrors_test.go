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

package pinoterrors

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/sources/pinot"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

func TestToToolboxError(t *testing.T) {
	tcs := []struct {
		desc string
		err  error
		want util.ErrorCategory
	}{
		{"syntax error", &pinot.QueryError{Code: 150, Message: "syntax error"}, util.CategoryAgent},
		{"unknown column", &pinot.QueryError{Code: 710, Message: "unknown column"}, util.CategoryAgent},
		{"wrapped query error", fmt.Errorf("context: %w", &pinot.QueryError{Code: 190}), util.CategoryAgent},
		{"write on a read-only source", pinot.ErrNotReadOnly, util.CategoryAgent},
		{"malformed request", &pinot.HTTPError{StatusCode: http.StatusBadRequest}, util.CategoryAgent},
		{"server unavailable", &pinot.QueryError{Code: 211}, util.CategoryServer},
		{"rejected credentials", &pinot.HTTPError{StatusCode: http.StatusForbidden}, util.CategoryServer},
		{"unexpected status", &pinot.HTTPError{StatusCode: http.StatusServiceUnavailable}, util.CategoryServer},
		{"no controller", pinot.ErrNoController, util.CategoryServer},
		{"network failure", errors.New("connection refused"), util.CategoryServer},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := ToToolboxError(tc.err)
			if got == nil || got.Category() != tc.want {
				t.Fatalf("got %v, want category %v", got, tc.want)
			}
			if !errors.Is(got, tc.err) {
				t.Fatalf("the original error is not kept as the cause: %v", got)
			}
		})
	}
	if ToToolboxError(nil) != nil {
		t.Fatalf("ToToolboxError(nil) should be nil")
	}
}
