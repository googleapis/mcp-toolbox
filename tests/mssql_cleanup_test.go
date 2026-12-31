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

import "testing"

func TestMSSQLTestTableNames(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for _, prefix := range []string{"param_table_", "auth_table_", "template_param_table_", "exec_sql_table_", "t_"} {
		if !mssqlTestTable.MatchString(prefix + id) {
			t.Errorf("cleanup missed generated table %q", prefix+id)
		}
	}
	for _, name := range []string{"t", "t_orders", "exec_sql_table_" + id[:8], "exec_sql_table_" + id + "_backup", "t_" + id[:8], "t_" + id + "0", "t_" + id[:31] + "g", "other_" + id, "my_param_table_" + id, "auth_table_" + id + "_backup"} {
		if mssqlTestTable.MatchString(name) {
			t.Errorf("cleanup would drop unrelated table %q", name)
		}
	}
}
