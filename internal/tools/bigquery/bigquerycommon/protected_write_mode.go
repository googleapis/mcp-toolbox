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

package bigquerycommon

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	bigqueryds "github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/util"
	bigqueryrestapi "google.golang.org/api/bigquery/v2"
)

const protectedModeErrPrefix = "protected write mode only supports SELECT statements, or write operations in the anonymous dataset of a BigQuery session"

// ProtectedModeSession retrieves and validates the BigQuery session required for protected write mode.
func ProtectedModeSession(ctx context.Context, provider bigqueryds.BigQuerySessionProvider) (*bigqueryds.Session, util.ToolboxError) {
	if provider == nil {
		return nil, util.NewClientServerError("failed to get BigQuery session for protected mode", http.StatusInternalServerError, fmt.Errorf("session provider is nil"))
	}
	session, err := provider(ctx)
	if err != nil {
		return nil, util.NewClientServerError("failed to get BigQuery session for protected mode", http.StatusInternalServerError, err)
	}
	if session == nil || session.ID == "" || session.DatasetID == "" {
		return nil, util.NewClientServerError("failed to get BigQuery session for protected mode: incomplete session metadata", http.StatusInternalServerError, nil)
	}
	return session, nil
}

// ValidateProtectedWriteMode ensures a dry-run query only runs SELECT statements or writes within the session's anonymous dataset.
func ValidateProtectedWriteMode(defaultProjectID string, session *bigqueryds.Session, dryRunJob *bigqueryrestapi.Job) util.ToolboxError {
	if session == nil || session.DatasetID == "" {
		return util.NewClientServerError("failed to get BigQuery session for protected mode: incomplete session metadata", http.StatusInternalServerError, nil)
	}
	if dryRunJob == nil || dryRunJob.Statistics == nil || dryRunJob.Statistics.Query == nil {
		return util.NewClientServerError("dry run failed to return query statistics", http.StatusInternalServerError, nil)
	}

	queryStats := dryRunJob.Statistics.Query
	statementType := queryStats.StatementType

	var configDest *bigqueryrestapi.TableReference
	if dryRunJob.Configuration != nil && dryRunJob.Configuration.Query != nil {
		configDest = dryRunJob.Configuration.Query.DestinationTable
	}

	expectedProjectID := session.ProjectID
	if expectedProjectID == "" {
		expectedProjectID = defaultProjectID
	}

	matchesSessionDataset := func(projectID, datasetID string) bool {
		if datasetID == "" || datasetID != session.DatasetID {
			return false
		}
		if projectID != "" && expectedProjectID != "" && !strings.EqualFold(projectID, expectedProjectID) {
			return false
		}
		return true
	}

	formatDest := func(projectID, datasetID string) string {
		if datasetID != session.DatasetID && datasetID != "" {
			return datasetID
		}
		return fmt.Sprintf("%s.%s", projectID, datasetID)
	}

	for _, ref := range []*bigqueryrestapi.TableReference{configDest, queryStats.DdlTargetTable, queryStats.DdlDestinationTable} {
		if ref != nil && !matchesSessionDataset(ref.ProjectId, ref.DatasetId) {
			return util.NewAgentError(fmt.Sprintf("%s, but destination was %q", protectedModeErrPrefix, formatDest(ref.ProjectId, ref.DatasetId)), nil)
		}
	}
	if ds := queryStats.DdlTargetDataset; ds != nil && !matchesSessionDataset(ds.ProjectId, ds.DatasetId) {
		return util.NewAgentError(fmt.Sprintf("%s, but destination was %q", protectedModeErrPrefix, formatDest(ds.ProjectId, ds.DatasetId)), nil)
	}
	if routine := queryStats.DdlTargetRoutine; routine != nil && !matchesSessionDataset(routine.ProjectId, routine.DatasetId) {
		return util.NewAgentError(fmt.Sprintf("%s, but destination was %q", protectedModeErrPrefix, formatDest(routine.ProjectId, routine.DatasetId)), nil)
	}
	if rap := queryStats.DdlTargetRowAccessPolicy; rap != nil && !matchesSessionDataset(rap.ProjectId, rap.DatasetId) {
		return util.NewAgentError(fmt.Sprintf("%s, but destination was %q", protectedModeErrPrefix, formatDest(rap.ProjectId, rap.DatasetId)), nil)
	}

	if statementType == "SELECT" {
		return nil
	}

	hasSessionTarget := (configDest != nil && matchesSessionDataset(configDest.ProjectId, configDest.DatasetId)) ||
		(queryStats.DdlTargetTable != nil && matchesSessionDataset(queryStats.DdlTargetTable.ProjectId, queryStats.DdlTargetTable.DatasetId))
	if !hasSessionTarget {
		return util.NewAgentError(fmt.Sprintf("%s, but statement type was %q", protectedModeErrPrefix, statementType), nil)
	}

	return nil
}
