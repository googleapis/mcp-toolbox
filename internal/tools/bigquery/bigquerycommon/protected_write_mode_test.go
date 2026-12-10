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

package bigquerycommon_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	bigqueryds "github.com/googleapis/mcp-toolbox/internal/sources/bigquery"
	"github.com/googleapis/mcp-toolbox/internal/tools/bigquery/bigquerycommon"
	"github.com/googleapis/mcp-toolbox/internal/util"
	bigqueryrestapi "google.golang.org/api/bigquery/v2"
)

func TestProtectedModeSession(t *testing.T) {
	providerErr := errors.New("session init failed")
	validSession := &bigqueryds.Session{
		ID:        "sess-123",
		ProjectID: "test-project",
		DatasetID: "_anon_session_ds",
	}

	testCases := []struct {
		name        string
		provider    bigqueryds.BigQuerySessionProvider
		wantSession *bigqueryds.Session
		wantErrSub  string
		wantWrapped error
	}{
		{
			name:       "nil provider",
			provider:   nil,
			wantErrSub: "failed to get BigQuery session for protected mode",
		},
		{
			name: "provider returns error",
			provider: func(context.Context) (*bigqueryds.Session, error) {
				return nil, providerErr
			},
			wantErrSub:  "failed to get BigQuery session for protected mode",
			wantWrapped: providerErr,
		},
		{
			name: "provider returns nil session",
			provider: func(context.Context) (*bigqueryds.Session, error) {
				return nil, nil
			},
			wantErrSub: "incomplete session metadata",
		},
		{
			name: "provider returns session with empty ID",
			provider: func(context.Context) (*bigqueryds.Session, error) {
				return &bigqueryds.Session{ProjectID: "test-project", DatasetID: "_anon_session_ds"}, nil
			},
			wantErrSub: "incomplete session metadata",
		},
		{
			name: "provider returns session with empty DatasetID",
			provider: func(context.Context) (*bigqueryds.Session, error) {
				return &bigqueryds.Session{ID: "sess-123", ProjectID: "test-project"}, nil
			},
			wantErrSub: "incomplete session metadata",
		},
		{
			name: "provider returns valid session",
			provider: func(context.Context) (*bigqueryds.Session, error) {
				return validSession, nil
			},
			wantSession: validSession,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, tbErr := bigquerycommon.ProtectedModeSession(context.Background(), tc.provider)
			if tc.wantErrSub != "" {
				if tbErr == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(tbErr.Error(), tc.wantErrSub) {
					t.Errorf("error = %q, want substring %q", tbErr.Error(), tc.wantErrSub)
				}
				var csErr *util.ClientServerError
				if !errors.As(tbErr, &csErr) {
					t.Fatalf("error type = %T, want *util.ClientServerError", tbErr)
				}
				if csErr.Code != http.StatusInternalServerError {
					t.Errorf("ClientServerError.Code = %d, want %d", csErr.Code, http.StatusInternalServerError)
				}
				if tc.wantWrapped != nil && !errors.Is(tbErr, tc.wantWrapped) {
					t.Errorf("expected error to wrap %v, got %v", tc.wantWrapped, tbErr)
				}
				if got != nil {
					t.Errorf("got session %+v, want nil on error", got)
				}
				return
			}

			if tbErr != nil {
				t.Fatalf("unexpected error: %v", tbErr)
			}
			if got != tc.wantSession {
				t.Errorf("got session %p (%+v), want %p (%+v)", got, got, tc.wantSession, tc.wantSession)
			}
		})
	}
}

func TestValidateProtectedWriteMode(t *testing.T) {
	defaultSession := &bigqueryds.Session{
		ID:        "sess-123",
		ProjectID: "test-project",
		DatasetID: "_anon_session_ds",
	}
	fallbackProjectSession := &bigqueryds.Session{
		ID:        "sess-123",
		ProjectID: "",
		DatasetID: "_anon_session_ds",
	}

	sessionDest := &bigqueryrestapi.TableReference{
		ProjectId: "test-project",
		DatasetId: "_anon_session_ds",
		TableId:   "temp_t",
	}
	permDest := &bigqueryrestapi.TableReference{
		ProjectId: "test-project",
		DatasetId: "perm_ds",
		TableId:   "perm_t",
	}

	makeJob := func(stmtType string, configDest *bigqueryrestapi.TableReference, queryStats *bigqueryrestapi.JobStatistics2) *bigqueryrestapi.Job {
		if queryStats == nil {
			queryStats = &bigqueryrestapi.JobStatistics2{}
		}
		queryStats.StatementType = stmtType
		job := &bigqueryrestapi.Job{
			Statistics: &bigqueryrestapi.JobStatistics{
				Query: queryStats,
			},
		}
		if configDest != nil {
			job.Configuration = &bigqueryrestapi.JobConfiguration{
				Query: &bigqueryrestapi.JobConfigurationQuery{
					DestinationTable: configDest,
				},
			}
		}
		return job
	}

	testCases := []struct {
		name             string
		defaultProjectID string
		session          *bigqueryds.Session
		dryRunJob        *bigqueryrestapi.Job
		wantServerErr    bool
		wantAgentErr     bool
		wantErrSub       string
	}{
		{
			name:             "nil session fails closed",
			defaultProjectID: "test-project",
			session:          nil,
			dryRunJob:        makeJob("SELECT", nil, nil),
			wantServerErr:    true,
			wantErrSub:       "incomplete session metadata",
		},
		{
			name:             "empty session DatasetID fails closed",
			defaultProjectID: "test-project",
			session:          &bigqueryds.Session{ID: "sess-123", ProjectID: "test-project"},
			dryRunJob:        makeJob("SELECT", nil, nil),
			wantServerErr:    true,
			wantErrSub:       "incomplete session metadata",
		},
		{
			name:             "nil dryRunJob fails closed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        nil,
			wantServerErr:    true,
			wantErrSub:       "dry run failed to return query statistics",
		},
		{
			name:             "nil Statistics fails closed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        &bigqueryrestapi.Job{},
			wantServerErr:    true,
			wantErrSub:       "dry run failed to return query statistics",
		},
		{
			name:             "nil Statistics.Query fails closed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        &bigqueryrestapi.Job{Statistics: &bigqueryrestapi.JobStatistics{}},
			wantServerErr:    true,
			wantErrSub:       "dry run failed to return query statistics",
		},
		{
			name:             "SELECT with nil destination allowed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("SELECT", nil, nil),
		},
		{
			name:             "SELECT with session destination allowed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("SELECT", sessionDest, nil),
		},
		{
			name:             "SELECT with permanent destination rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("SELECT", permDest, nil),
			wantAgentErr:     true,
			wantErrSub:       `destination was "perm_ds"`,
		},
		{
			name:             "INSERT into session DestinationTable allowed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("INSERT", sessionDest, nil),
		},
		{
			name:             "CREATE_TABLE in session DdlTargetTable allowed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("CREATE_TABLE", nil, &bigqueryrestapi.JobStatistics2{DdlTargetTable: sessionDest}),
		},
		{
			name:             "empty session ProjectID falls back to defaultProjectID and allows matching project",
			defaultProjectID: "test-project",
			session:          fallbackProjectSession,
			dryRunJob:        makeJob("INSERT", sessionDest, nil),
		},
		{
			name:             "empty session ProjectID falls back to defaultProjectID and rejects different project",
			defaultProjectID: "test-project",
			session:          fallbackProjectSession,
			dryRunJob: makeJob("INSERT", &bigqueryrestapi.TableReference{
				ProjectId: "other-project",
				DatasetId: "_anon_session_ds",
				TableId:   "temp_t",
			}, nil),
			wantAgentErr: true,
			wantErrSub:   `destination was "other-project._anon_session_ds"`,
		},
		{
			name:             "case-insensitive project match allowed",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("INSERT", &bigqueryrestapi.TableReference{
				ProjectId: "TEST-PROJECT",
				DatasetId: "_anon_session_ds",
				TableId:   "temp_t",
			}, nil),
		},
		{
			name:             "cross-project target with identical session DatasetID rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("DELETE", &bigqueryrestapi.TableReference{
				ProjectId: "evil-project",
				DatasetId: "_anon_session_ds",
				TableId:   "temp_t",
			}, nil),
			wantAgentErr: true,
			wantErrSub:   `destination was "evil-project._anon_session_ds"`,
		},
		{
			name:             "non-session DestinationTable rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("INSERT", permDest, nil),
			wantAgentErr:     true,
			wantErrSub:       `destination was "perm_ds"`,
		},
		{
			name:             "non-session DdlTargetTable rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("CREATE_TABLE", nil, &bigqueryrestapi.JobStatistics2{DdlTargetTable: permDest}),
			wantAgentErr:     true,
			wantErrSub:       `destination was "perm_ds"`,
		},
		{
			name:             "non-session DdlDestinationTable rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("ALTER_TABLE", nil, &bigqueryrestapi.JobStatistics2{
				DdlTargetTable:      sessionDest,
				DdlDestinationTable: permDest,
			}),
			wantAgentErr: true,
			wantErrSub:   `destination was "perm_ds"`,
		},
		{
			name:             "non-session DdlTargetDataset rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("CREATE_SCHEMA", nil, &bigqueryrestapi.JobStatistics2{
				DdlTargetDataset: &bigqueryrestapi.DatasetReference{
					ProjectId: "test-project",
					DatasetId: "perm_ds",
				},
			}),
			wantAgentErr: true,
			wantErrSub:   `destination was "perm_ds"`,
		},
		{
			name:             "non-session DdlTargetRoutine rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("CREATE_FUNCTION", nil, &bigqueryrestapi.JobStatistics2{
				DdlTargetRoutine: &bigqueryrestapi.RoutineReference{
					ProjectId: "test-project",
					DatasetId: "perm_ds",
					RoutineId: "fn",
				},
			}),
			wantAgentErr: true,
			wantErrSub:   `destination was "perm_ds"`,
		},
		{
			name:             "non-session DdlTargetRowAccessPolicy rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("CREATE_ROW_ACCESS_POLICY", nil, &bigqueryrestapi.JobStatistics2{
				DdlTargetRowAccessPolicy: &bigqueryrestapi.RowAccessPolicyReference{
					ProjectId: "test-project",
					DatasetId: "perm_ds",
					TableId:   "perm_t",
					PolicyId:  "pol",
				},
			}),
			wantAgentErr: true,
			wantErrSub:   `destination was "perm_ds"`,
		},
		{
			name:             "SCRIPT without session target rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("SCRIPT", nil, nil),
			wantAgentErr:     true,
			wantErrSub:       `statement type was "SCRIPT"`,
		},
		{
			name:             "DELETE with nil destination rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("DELETE", nil, nil),
			wantAgentErr:     true,
			wantErrSub:       `statement type was "DELETE"`,
		},
		{
			name:             "empty statementType rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob:        makeJob("", nil, nil),
			wantAgentErr:     true,
			wantErrSub:       `statement type was ""`,
		},
		{
			name:             "DestinationTable with empty DatasetId rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("INSERT", &bigqueryrestapi.TableReference{
				ProjectId: "test-project",
				DatasetId: "",
				TableId:   "t",
			}, nil),
			wantAgentErr: true,
			wantErrSub:   `destination was "test-project."`,
		},
		{
			name:             "session DdlTargetRoutine without session table target rejected",
			defaultProjectID: "test-project",
			session:          defaultSession,
			dryRunJob: makeJob("CREATE_FUNCTION", nil, &bigqueryrestapi.JobStatistics2{
				DdlTargetRoutine: &bigqueryrestapi.RoutineReference{
					ProjectId: "test-project",
					DatasetId: "_anon_session_ds",
					RoutineId: "fn",
				},
			}),
			wantAgentErr: true,
			wantErrSub:   `statement type was "CREATE_FUNCTION"`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tbErr := bigquerycommon.ValidateProtectedWriteMode(tc.defaultProjectID, tc.session, tc.dryRunJob)
			if tc.wantServerErr || tc.wantAgentErr {
				if tbErr == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(tbErr.Error(), tc.wantErrSub) {
					t.Errorf("error = %q, want substring %q", tbErr.Error(), tc.wantErrSub)
				}
				if tc.wantServerErr {
					var csErr *util.ClientServerError
					if !errors.As(tbErr, &csErr) {
						t.Fatalf("error type = %T, want *util.ClientServerError", tbErr)
					}
					if csErr.Code != http.StatusInternalServerError {
						t.Errorf("ClientServerError.Code = %d, want %d", csErr.Code, http.StatusInternalServerError)
					}
				}
				if tc.wantAgentErr {
					var agentErr *util.AgentError
					if !errors.As(tbErr, &agentErr) {
						t.Fatalf("error type = %T, want *util.AgentError", tbErr)
					}
				}
				return
			}

			if tbErr != nil {
				t.Fatalf("unexpected error: %v", tbErr)
			}
		})
	}
}
