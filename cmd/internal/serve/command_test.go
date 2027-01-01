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

package serve

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/cmd/internal"
	"github.com/spf13/cobra"
)

func serveCommand(ctx context.Context, args []string) (string, error) {
	parentCmd := &cobra.Command{Use: "toolbox"}

	buf := new(bytes.Buffer)
	opts := internal.NewToolboxOptions(internal.WithIOStreams(buf, buf))
	internal.PersistentFlags(parentCmd, opts)

	cmd := NewCommand(opts)
	parentCmd.AddCommand(cmd)
	parentCmd.SetArgs(args)
	// Inject the context into the Cobra command
	parentCmd.SetContext(ctx)

	err := parentCmd.Execute()
	return buf.String(), err
}

func TestServe(t *testing.T) {
	// context will automatically shutdown in 1 second.
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	args := []string{"serve", "--port", "0"}
	output, err := serveCommand(ctx, args)
	if err != nil {
		t.Fatalf("expected graceful shutdown without error, got: %v", err)
	}

	if !strings.Contains(output, "Server ready to serve!") {
		t.Errorf("expected to find server ready message in output, got: %s", output)
	}

	if !strings.Contains(output, "Shutting down gracefully...") {
		t.Errorf("expected to find graceful shutdown message in output, got: %s", output)
	}
}

func TestServeShutdownTimeout(t *testing.T) {
	// Reserve a free port so the test can connect to the server.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("unable to reserve a port: %v", err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		// The SSE handler outlives Execute and keeps logging, so discard the
		// output instead of sharing serveCommand's bytes.Buffer with it.
		parentCmd := &cobra.Command{Use: "toolbox", SilenceUsage: true, SilenceErrors: true}
		opts := internal.NewToolboxOptions(internal.WithIOStreams(io.Discard, io.Discard))
		internal.PersistentFlags(parentCmd, opts)
		parentCmd.AddCommand(NewCommand(opts))
		parentCmd.SetArgs([]string{"serve", "--port", port, "--shutdown-timeout", "100ms"})
		parentCmd.SetContext(ctx)
		errCh <- parentCmd.Execute()
	}()

	// Open an SSE stream: it never goes idle, so graceful shutdown has to
	// wait for the full shutdown timeout.
	var resp *http.Response
	for i := 0; i < 50; i++ {
		resp, err = http.Get("http://127.0.0.1:" + port + "/mcp/sse")
		if err == nil {
			break
		}
		select {
		case serveErr := <-errCh:
			t.Fatalf("server exited before the SSE stream was opened: %v", serveErr)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err != nil {
		t.Fatalf("unable to open SSE stream: %v", err)
	}
	defer resp.Body.Close()

	cancel()
	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "graceful shutdown timed out") {
			t.Fatalf("expected graceful shutdown timeout error, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not honor --shutdown-timeout")
	}
}
