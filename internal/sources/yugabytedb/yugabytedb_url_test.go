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

package yugabytedb

import (
	"strings"
	"testing"

	"github.com/yugabyte/pgx/v5/pgxpool"
)

func TestBuildYugabyteDBURL(t *testing.T) {
	tcs := []struct {
		desc   string
		user   string
		pass   string
		dbname string
	}{
		{desc: "plain values", user: "yugabyte", pass: "yugabyte", dbname: "yugabyte"},
		{desc: "reserved characters in password", user: "app", pass: "p@ss#w/rd?100%", dbname: "appdb"},
		{desc: "reserved characters in user and database", user: "us:er@x", pass: "pw", dbname: "my db/1"},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			cfg, err := pgxpool.ParseConfig(buildYugabyteDBURL("127.0.0.1", "5433", tc.user, tc.pass, tc.dbname, "", "", "", "", ""))
			if err != nil {
				t.Fatalf("unable to parse connection URL: %s", err)
			}
			cc := cfg.ConnConfig
			if cc.Host != "127.0.0.1" || cc.Port != 5433 || cc.User != tc.user || cc.Password != tc.pass || cc.Database != tc.dbname {
				t.Fatalf("got host=%q port=%d user=%q password=%q database=%q, want host=%q port=%d user=%q password=%q database=%q",
					cc.Host, cc.Port, cc.User, cc.Password, cc.Database, "127.0.0.1", 5433, tc.user, tc.pass, tc.dbname)
			}
		})
	}
}

func TestBuildYugabyteDBURLLoadBalanceParams(t *testing.T) {
	got := buildYugabyteDBURL("127.0.0.1", "5433", "yugabyte", "p@ss", "yugabyte", "true", "cloud.region.zone1", "300", "true", "5")
	want := "?load_balance=true&topology_keys=cloud.region.zone1&fallback_to_topology_keys_only=true&yb_servers_refresh_interval=300&failed_host_reconnect_delay_secs=5"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("got URL %q, want query %q", got, want)
	}
	if _, err := pgxpool.ParseConfig(got); err != nil {
		t.Fatalf("unable to parse connection URL: %s", err)
	}
}
