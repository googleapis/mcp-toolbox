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

// Package pinoterrors maps errors from the Pinot source to Toolbox error
// categories, which the Pinot tools share.
package pinoterrors

import (
	"errors"
	"net/http"

	"github.com/googleapis/mcp-toolbox/internal/sources/pinot"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

// ToToolboxError returns an AgentError for errors the caller can fix by
// changing its input, such as a syntax error, an unknown column or a write
// sent to a read-only source, and a ClientServerError for failures it cannot
// fix, such as an unreachable cluster or rejected credentials.
func ToToolboxError(err error) util.ToolboxError {
	if err == nil {
		return nil
	}

	if errors.Is(err, pinot.ErrNotReadOnly) {
		return util.NewAgentError(err.Error(), err)
	}

	var queryErr *pinot.QueryError
	if errors.As(err, &queryErr) {
		if queryErr.IsServerError() {
			return util.NewClientServerError("pinot could not serve the query", http.StatusBadGateway, err)
		}
		return util.NewAgentError("error executing the query", err)
	}

	var httpErr *pinot.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return util.NewClientServerError("pinot rejected the configured credentials", httpErr.StatusCode, err)
		case http.StatusBadRequest:
			// A request Pinot rejects as malformed is a problem with the
			// statement, not with the cluster.
			return util.NewAgentError("error executing the query", err)
		}
		return util.NewClientServerError("unexpected response from pinot", http.StatusBadGateway, err)
	}

	if errors.Is(err, pinot.ErrNoController) {
		return util.NewClientServerError(err.Error(), http.StatusInternalServerError, err)
	}
	return util.NewClientServerError("unable to reach pinot", http.StatusBadGateway, err)
}
