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

package cloudsqlconnectgce

import (
	"context"
	"testing"

	"github.com/googleapis/mcp-toolbox/internal/tools"
	sqladmin "google.golang.org/api/sqladmin/v1"
)

// fakeSource is a compatibleSource with a configurable client OAuth setting.
type fakeSource struct {
	clientOAuth bool
}

func (s fakeSource) GetService(context.Context, string) (*sqladmin.Service, error) {
	return nil, nil
}

func (s fakeSource) UseClientAuthorization() bool { return s.clientOAuth }

func TestComputeAccessToken(t *testing.T) {
	const callerToken = tools.AccessToken("Bearer caller-token")
	tests := []struct {
		name        string
		clientOAuth bool
		want        string
	}{
		{
			name:        "source without client OAuth ignores the caller token",
			clientOAuth: false,
			want:        "",
		},
		{
			name:        "source with client OAuth uses the caller token",
			clientOAuth: true,
			want:        string(callerToken),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := computeAccessToken(fakeSource{clientOAuth: tc.clientOAuth}, callerToken)
			if got != tc.want {
				t.Errorf("computeAccessToken() = %q, want %q", got, tc.want)
			}
		})
	}
}
