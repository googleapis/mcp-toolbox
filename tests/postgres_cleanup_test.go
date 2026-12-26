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

package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestNewTimestampedPostgresIdentifier(t *testing.T) {
	now := time.Date(2026, 12, 11, 21, 0, 0, 0, time.UTC)

	prefixes := []string{
		postgresTestDBStatsPrefix,
		postgresTestDBOwnerPrefix,
		postgresTestRoleAdminPrefix,
		postgresTestRoleSuperPrefix,
		postgresTestRoleNormalPrefix,
		postgresPGPrefixedTestRolePrefix,
	}

	for _, prefix := range prefixes {
		t.Run(prefix, func(t *testing.T) {
			id1 := newTimestampedPostgresIdentifier(prefix, now)
			id2 := newTimestampedPostgresIdentifier(prefix, now)

			if !strings.HasPrefix(id1, prefix) {
				t.Errorf("identifier %q does not have prefix %q", id1, prefix)
			}
			// Postgres NAMEDATALEN is 64 bytes (63 usable characters).
			if len(id1) > 63 {
				t.Errorf("identifier %q length %d exceeds Postgres 63-byte limit", id1, len(id1))
			}
			if id1 == id2 {
				t.Errorf("consecutive identifiers collided: %q", id1)
			}
			if shouldCleanupPostgresResource(id1, now, prefix) {
				t.Errorf("fresh identifier %q should not be cleaned up immediately", id1)
			}
			if shouldCleanupPostgresResource(id1, now.Add(postgresOrphanedResourceTTL), prefix) {
				t.Errorf("identifier %q at exact TTL boundary should not be cleaned up", id1)
			}
			if !shouldCleanupPostgresResource(id1, now.Add(postgresOrphanedResourceTTL+time.Second), prefix) {
				t.Errorf("identifier %q past TTL should be cleaned up", id1)
			}
		})
	}

	pgRole := newTimestampedPostgresIdentifier(postgresPGPrefixedTestRolePrefix, now)
	if !strings.HasPrefix(pgRole, "pg") || strings.HasPrefix(pgRole, "pg_") {
		t.Errorf("pgPrefixedRole %q must start with \"pg\" and not \"pg_\"", pgRole)
	}
}

func TestShouldCleanupPostgresResource(t *testing.T) {
	now := time.Date(2026, 12, 11, 21, 0, 0, 0, time.UTC)
	staleTS := now.Add(-(postgresOrphanedResourceTTL + time.Minute)).Unix()
	justPastTTLTS := now.Add(-(postgresOrphanedResourceTTL + time.Second)).Unix()
	exactTTLTS := now.Add(-postgresOrphanedResourceTTL).Unix()
	freshTS := now.Add(-(postgresOrphanedResourceTTL - time.Minute)).Unix()
	futureTS := now.Add(5 * time.Minute).Unix()

	allPrefixes := []string{
		postgresTestDBStatsPrefix,
		postgresTestDBOwnerPrefix,
		postgresTestRoleAdminPrefix,
		postgresTestRoleSuperPrefix,
		postgresTestRoleNormalPrefix,
		postgresPGPrefixedTestRolePrefix,
	}

	tcs := []struct {
		name     string
		resource string
		want     bool
	}{
		{
			name:     "stale test_db_stats database is swept",
			resource: fmt.Sprintf("test_db_stats_%d_a1b2c3d4", staleTS),
			want:     true,
		},
		{
			name:     "test_user role 1s past TTL is swept",
			resource: fmt.Sprintf("test_user_%d_a1b2c3d4", justPastTTLTS),
			want:     true,
		},
		{
			name:     "stale test_role_admin role is swept",
			resource: fmt.Sprintf("test_role_admin_%d_a1b2c3d4", staleTS),
			want:     true,
		},
		{
			name:     "stale pgxtest role is swept",
			resource: fmt.Sprintf("pgxtest_%d_a1b2c3d4", staleTS),
			want:     true,
		},
		{
			name:     "exact TTL boundary is kept",
			resource: fmt.Sprintf("test_db_stats_%d_a1b2c3d4", exactTTLTS),
			want:     false,
		},
		{
			name:     "fresh resource is kept",
			resource: fmt.Sprintf("test_db_stats_%d_a1b2c3d4", freshTS),
			want:     false,
		},
		{
			name:     "future timestamp is kept",
			resource: fmt.Sprintf("test_user_%d_a1b2c3d4", futureTS),
			want:     false,
		},
		{
			name:     "untimestamped test_db_stats database is not swept",
			resource: "test_db_stats_0123456789abcdef0123456789abcdef",
			want:     false,
		},
		{
			name:     "untimestamped test_role_normal role is not swept",
			resource: "test_role_normal_0123456789abcdef0123456789abcdef",
			want:     false,
		},
		{
			name:     "unparseable timestamp segment is not swept",
			resource: "test_user_legacy_a1b2c3d4",
			want:     false,
		},
		{
			name:     "numeric prefix with non-hex backup suffix is not swept",
			resource: "test_db_stats_2024_backup",
			want:     false,
		},
		{
			name:     "numeric prefix with non-hex name suffix is not swept",
			resource: "test_user_123_alice",
			want:     false,
		},
		{
			name:     "empty hex suffix after timestamp underscore is not swept",
			resource: fmt.Sprintf("test_db_stats_%d_", staleTS),
			want:     false,
		},
		{
			name:     "short hex suffix is not swept",
			resource: fmt.Sprintf("test_db_stats_%d_a1b2c3d", staleTS),
			want:     false,
		},
		{
			name:     "uppercase hex suffix is not swept",
			resource: fmt.Sprintf("test_db_stats_%d_A1B2C3D4", staleTS),
			want:     false,
		},
		{
			name:     "empty suffix after prefix is not swept",
			resource: "test_db_stats_",
			want:     false,
		},
		{
			name:     "missing trailing underscore is not swept",
			resource: "test_db_stats",
			want:     false,
		},
		{
			name:     "system database postgres is never swept",
			resource: "postgres",
			want:     false,
		},
		{
			name:     "system role cloudsqladmin is never swept",
			resource: "cloudsqladmin",
			want:     false,
		},
		{
			name:     "pg_ prefixed system role is never swept",
			resource: "pg_monitor",
			want:     false,
		},
		{
			name:     "unrelated pg prefixed role is never swept",
			resource: "pgbouncer",
			want:     false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldCleanupPostgresResource(tc.resource, now, allPrefixes...); got != tc.want {
				t.Errorf("shouldCleanupPostgresResource(%q, %v) = %v, want %v", tc.resource, now, got, tc.want)
			}
		})
	}
}

func TestFilterStalePostgresResources(t *testing.T) {
	now := time.Date(2026, 12, 11, 21, 0, 0, 0, time.UTC)
	staleTS := now.Add(-3 * time.Hour).Unix()
	freshTS := now.Add(-15 * time.Minute).Unix()

	staleAdmin := fmt.Sprintf("test_role_admin_%d_11111111", staleTS)
	staleSuper := fmt.Sprintf("test_role_super_%d_22222222", staleTS)
	staleNormal := fmt.Sprintf("test_role_normal_%d_33333333", staleTS)
	legacyNormal := "test_role_normal_0123456789abcdef0123456789abcdef"
	stalePGX := fmt.Sprintf("pgxtest_%d_44444444", staleTS)
	freshAdmin := fmt.Sprintf("test_role_admin_%d_55555555", freshTS)
	freshNormal := fmt.Sprintf("test_role_normal_%d_66666666", freshTS)

	input := []string{
		"postgres",
		stalePGX,
		staleAdmin,
		freshAdmin,
		staleSuper,
		freshNormal,
		staleNormal,
		legacyNormal,
		"pg_read_all_data",
	}

	got := filterStalePostgresResources(
		input,
		now,
		postgresTestRoleNormalPrefix,
		postgresTestRoleSuperPrefix,
		postgresTestRoleAdminPrefix,
		postgresPGPrefixedTestRolePrefix,
	)

	want := []string{
		staleNormal,
		staleSuper,
		staleAdmin,
		stalePGX,
	}

	if !slices.Equal(got, want) {
		t.Errorf("filterStalePostgresResources() = %v, want %v", got, want)
	}
}

func TestIsTransientDropDatabaseErr(t *testing.T) {
	tcs := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "42501 insufficient_privilege",
			err:  &pgconn.PgError{Code: "42501", Message: "permission denied to terminate process"},
			want: true,
		},
		{
			name: "55006 object_in_use",
			err:  &pgconn.PgError{Code: "55006", Message: "database is being accessed by other users"},
			want: true,
		},
		{
			name: "wrapped 42501 error",
			err:  fmt.Errorf("drop failed: %w", &pgconn.PgError{Code: "42501"}),
			want: true,
		},
		{
			name: "wrapped 55006 error",
			err:  fmt.Errorf("drop failed: %w", &pgconn.PgError{Code: "55006"}),
			want: true,
		},
		{
			name: "2BP01 dependent_objects_still_exist",
			err:  &pgconn.PgError{Code: "2BP01"},
			want: false,
		},
		{
			name: "42601 syntax_error",
			err:  &pgconn.PgError{Code: "42601"},
			want: false,
		},
		{
			name: "non-pg error",
			err:  errors.New("connection refused"),
			want: false,
		},
		{
			name: "context deadline exceeded",
			err:  context.DeadlineExceeded,
			want: false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientDropDatabaseErr(tc.err); got != tc.want {
				t.Errorf("isTransientDropDatabaseErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
