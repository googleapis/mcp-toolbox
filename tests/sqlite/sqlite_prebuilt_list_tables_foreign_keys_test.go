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

package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// TestSQLitePrebuiltListTablesForeignKeyReferencedColumns checks that the
// prebuilt list_tables tool reports the referenced columns of a foreign key
// that omits the parent column list (REFERENCES parent). Such a key refers to
// the parent's PRIMARY KEY, and PRAGMA foreign_key_list returns NULL in "to".
func TestSQLitePrebuiltListTablesForeignKeyReferencedColumns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	dbPath := filepath.Join(t.TempDir(), "fk.db")
	setupDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("opening sqlite db failed: %v", err)
	}
	setupStatements := []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT UNIQUE);`,
		`CREATE TABLE orders (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users, email TEXT REFERENCES users(email));`,
		`CREATE TABLE line_items (a INTEGER, b INTEGER, PRIMARY KEY (b, a));`,
		`CREATE TABLE shipments (id INTEGER PRIMARY KEY, la INTEGER, lb INTEGER, FOREIGN KEY (lb, la) REFERENCES line_items);`,
	}
	for _, stmt := range setupStatements {
		if _, err := setupDB.ExecContext(ctx, stmt); err != nil {
			_ = setupDB.Close()
			t.Fatalf("executing setup SQL %q failed: %v", stmt, err)
		}
	}
	if err := setupDB.Close(); err != nil {
		t.Fatalf("closing setup sqlite db failed: %v", err)
	}

	t.Setenv("SQLITE_DATABASE", filepath.ToSlash(dbPath))

	args := []string{"--prebuilt", "sqlite", "--enable-api"}
	cmd, cleanup, err := tests.StartCmd(ctx, map[string]any{}, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %v", err)
	}
	defer cleanup()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs:\n%s", out)
		t.Fatalf("toolbox didn't start successfully: %v", err)
	}

	// foreignKeys maps each FOREIGN KEY constraint of the table, keyed as
	// "<referenced table>:[<columns>]", to its foreign_key_referenced_columns.
	foreignKeys := func(t *testing.T, table string) map[string]any {
		t.Helper()
		rows := invokePrebuiltSQLiteListTables(t, map[string]any{
			"table_names": table,
		})
		if len(rows) != 1 {
			t.Fatalf("expected 1 row for %q, got %d: %+v", table, len(rows), rows)
		}
		constraints, ok := rows[0].ObjectDetails["constraints"].([]any)
		if !ok {
			t.Fatalf("expected constraints array for %q, got %T (%v)", table, rows[0].ObjectDetails["constraints"], rows[0].ObjectDetails["constraints"])
		}
		got := map[string]any{}
		for _, c := range constraints {
			m, ok := c.(map[string]any)
			if !ok || m["constraint_type"] != "FOREIGN KEY" {
				continue
			}
			key, _ := m["foreign_key_referenced_table"].(string)
			got[key+":"+fkColumnsKey(m["constraint_columns"])] = m["foreign_key_referenced_columns"]
		}
		return got
	}

	t.Run("single-column key without parent columns", func(t *testing.T) {
		want := map[string]any{
			"users:[user_id]": []any{"id"},
			"users:[email]":   []any{"email"},
		}
		if diff := cmp.Diff(want, foreignKeys(t, "orders")); diff != "" {
			t.Fatalf("foreign keys mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("composite key without parent columns", func(t *testing.T) {
		want := map[string]any{
			"line_items:[lb la]": []any{"b", "a"},
		}
		if diff := cmp.Diff(want, foreignKeys(t, "shipments")); diff != "" {
			t.Fatalf("foreign keys mismatch (-want +got):\n%s", diff)
		}
	})
}

// fkColumnsKey renders a JSON array of column names as "[a b]".
func fkColumnsKey(v any) string {
	cols, _ := v.([]any)
	s := "["
	for i, c := range cols {
		if i > 0 {
			s += " "
		}
		name, _ := c.(string)
		s += name
	}
	return s + "]"
}
