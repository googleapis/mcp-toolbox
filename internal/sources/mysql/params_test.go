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

package mysql

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestConnectionParams(t *testing.T) {
	tcs := []struct {
		desc        string
		queryParams map[string]string
		want        map[string]string
	}{
		{
			desc: "defaults",
			want: map[string]string{"parseTime": "true", "time_zone": "'+00:00'"},
		},
		{
			desc:        "user params are added",
			queryParams: map[string]string{"tls": "preferred"},
			want:        map[string]string{"parseTime": "true", "time_zone": "'+00:00'", "tls": "preferred"},
		},
		{
			desc:        "user time zone wins",
			queryParams: map[string]string{"time_zone": "'America/New_York'"},
			want:        map[string]string{"parseTime": "true", "time_zone": "'America/New_York'"},
		},
		{
			desc:        "empty values are skipped",
			queryParams: map[string]string{"time_zone": ""},
			want:        map[string]string{"parseTime": "true", "time_zone": "'+00:00'"},
		},
	}
	for _, tc := range tcs {
		t.Run(tc.desc, func(t *testing.T) {
			got := connectionParams(tc.queryParams)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatalf("incorrect params (-want +got):\n%s", diff)
			}
		})
	}
}
