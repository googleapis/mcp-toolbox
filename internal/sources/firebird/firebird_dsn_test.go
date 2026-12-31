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

package firebird

import (
	"net/url"
	"testing"
)

func TestBuildFirebirdDSN(t *testing.T) {
	tcs := []struct {
		desc   string
		user   string
		pass   string
		dbname string
	}{
		{desc: "plain values", user: "SYSDBA", pass: "masterkey", dbname: "employee"},
		{desc: "absolute database path", user: "SYSDBA", pass: "masterkey", dbname: "/var/lib/firebird/data/employee.fdb"},
		{desc: "reserved characters in password", user: "app", pass: "p@ss#w/rd?100%", dbname: "employee"},
		{desc: "reserved characters in user and database path", user: "us:er@x", pass: "pa ss+1", dbname: "/data/my db#1.fdb"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			dsn := buildFirebirdDSN("127.0.0.1", "3050", tc.user, tc.pass, tc.dbname)
			// The firebirdsql driver parses the DSN with url.Parse and reads the
			// user, password, host and path from the result.
			u, err := url.Parse(dsn)
			if err != nil {
				t.Fatalf("unable to parse DSN: %s", err)
			}
			pass, _ := u.User.Password()
			if u.Scheme != "firebird" || u.User.Username() != tc.user || pass != tc.pass || u.Host != "127.0.0.1:3050" || u.Path != "/"+tc.dbname {
				t.Fatalf("got scheme=%q user=%q password=%q host=%q path=%q, want scheme=%q user=%q password=%q host=%q path=%q",
					u.Scheme, u.User.Username(), pass, u.Host, u.Path, "firebird", tc.user, tc.pass, "127.0.0.1:3050", "/"+tc.dbname)
			}
		})
	}
}

func TestBuildFirebirdDSNPlainValues(t *testing.T) {
	got := buildFirebirdDSN("127.0.0.1", "3050", "SYSDBA", "masterkey", "employee")
	want := "firebird://SYSDBA:masterkey@127.0.0.1:3050/employee"
	if got != want {
		t.Fatalf("got DSN %q, want %q", got, want)
	}
}
