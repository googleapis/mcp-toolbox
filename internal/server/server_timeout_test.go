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

package server

import (
	"io"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/telemetry"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

// TestServerTimeouts checks that the server closes unfinished and idle
// connections, but not while a Google Cloud load balancer may still reuse them.
func TestServerTimeouts(t *testing.T) {
	logger, err := log.NewStdLogger(io.Discard, io.Discard, "error")
	if err != nil {
		t.Fatalf("unable to initialize logger: %v", err)
	}
	instrumentation, err := telemetry.CreateTelemetryInstrumentation(testutils.MockVersionString)
	if err != nil {
		t.Fatalf("unable to create instrumentation: %v", err)
	}
	ctx := util.WithInstrumentation(util.WithLogger(t.Context(), logger), instrumentation)

	s, err := NewServer(ctx, ServerConfig{Version: testutils.MockVersionString})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	if got := s.srv.ReadTimeout; got <= 0 {
		t.Errorf("ReadTimeout = %v, want a limit", got)
	}
	const loadBalancerKeepAlive = 600 * time.Second
	if got := s.srv.IdleTimeout; got <= loadBalancerKeepAlive {
		t.Errorf("IdleTimeout = %v, want more than %v", got, loadBalancerKeepAlive)
	}
}
