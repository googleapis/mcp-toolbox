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

package bigtable

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/bigtable"
	"github.com/cenkalti/backoff/v7"
	"github.com/googleapis/mcp-toolbox/internal/log"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func wrappedTableCreatingErr() error {
	grpcErr := status.Error(
		codes.FailedPrecondition,
		"Table currently being created: projects/test-proj/instances/test-inst/tables/test-table",
	)
	return fmt.Errorf(
		"bigtable_connpool:  connection factory prime failed: %w",
		fmt.Errorf("factory prime failed after 3 attempts: %w", grpcErr),
	)
}

func TestIsTransientBigtablePrimeErr(t *testing.T) {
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
			name: "direct FailedPrecondition table currently being created",
			err:  status.Error(codes.FailedPrecondition, "Table currently being created: projects/p/instances/i/tables/t"),
			want: true,
		},
		{
			name: "wrapped connpool prime FailedPrecondition",
			err:  wrappedTableCreatingErr(),
			want: true,
		},
		{
			name: "unrelated FailedPrecondition",
			err:  status.Error(codes.FailedPrecondition, "cluster is not ready"),
			want: false,
		},
		{
			name: "non-FailedPrecondition gRPC error with matching text",
			err:  status.Error(codes.PermissionDenied, "Table currently being created"),
			want: false,
		},
		{
			name: "NotFound error",
			err:  status.Error(codes.NotFound, "No tables found for instance"),
			want: false,
		},
		{
			name: "plain non-gRPC error with matching text",
			err:  errors.New("Table currently being created"),
			want: false,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientBigtablePrimeErr(tc.err); got != tc.want {
				t.Fatalf("isTransientBigtablePrimeErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestNewClientWithRetry(t *testing.T) {
	t.Run("succeeds on first attempt", func(t *testing.T) {
		want := &bigtable.Client{}
		attempts := 0

		got, err := newClientWithRetry(
			context.Background(),
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				return want, nil
			},
			backoff.NewConstantBackOff(time.Millisecond),
			time.Second,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != want {
			t.Fatalf("got client %p, want %p", got, want)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("retries transient prime error until success and logs warning", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger, err := log.NewStdLogger(&logBuf, &logBuf, "warn")
		if err != nil {
			t.Fatalf("failed to create logger: %v", err)
		}
		ctx := util.WithLogger(context.Background(), logger)

		want := &bigtable.Client{}
		attempts := 0

		got, err := newClientWithRetry(
			ctx,
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				if attempts < 3 {
					return nil, wrappedTableCreatingErr()
				}
				return want, nil
			},
			backoff.NewConstantBackOff(time.Millisecond),
			time.Second,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != want {
			t.Fatalf("got client %p, want %p", got, want)
		}
		if attempts != 3 {
			t.Fatalf("attempts = %d, want 3", attempts)
		}
		if !strings.Contains(logBuf.String(), "Bigtable client priming hit transient table-creation precondition") {
			t.Fatalf("expected retry warning log, got %q", logBuf.String())
		}
	})

	t.Run("fails immediately on non-matching FailedPrecondition", func(t *testing.T) {
		wantErr := status.Error(codes.FailedPrecondition, "some other precondition")
		attempts := 0

		_, err := newClientWithRetry(
			context.Background(),
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				return nil, wantErr
			},
			backoff.NewConstantBackOff(time.Millisecond),
			time.Second,
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("got error %v, want %v", err, wantErr)
		}
		if errors.Is(err, backoff.ErrPermanent) {
			t.Fatalf("expected permanent wrapper to be unwrapped, got %v", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("fails immediately on PermissionDenied", func(t *testing.T) {
		wantErr := status.Error(codes.PermissionDenied, "permission denied")
		attempts := 0

		_, err := newClientWithRetry(
			context.Background(),
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				return nil, wantErr
			},
			backoff.NewConstantBackOff(time.Millisecond),
			time.Second,
		)
		if !errors.Is(err, wantErr) {
			t.Fatalf("got error %v, want %v", err, wantErr)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
	})

	t.Run("stops when maxElapsed expires", func(t *testing.T) {
		attempts := 0

		_, err := newClientWithRetry(
			context.Background(),
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				return nil, wrappedTableCreatingErr()
			},
			backoff.NewConstantBackOff(5*time.Millisecond),
			30*time.Millisecond,
		)
		if err == nil {
			t.Fatal("expected error after maxElapsed expired")
		}
		if !errors.Is(err, backoff.ErrMaxElapsedTime) {
			t.Fatalf("expected backoff.ErrMaxElapsedTime, got %v", err)
		}
		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("expected wrapped FailedPrecondition status, got %v", status.Code(err))
		}
		if attempts < 2 {
			t.Fatalf("expected multiple attempts before timeout, got %d", attempts)
		}
	})

	t.Run("stops promptly when context is canceled during backoff", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		attempts := 0
		start := time.Now()
		_, err := newClientWithRetry(
			ctx,
			func(context.Context) (*bigtable.Client, error) {
				attempts++
				go func() {
					time.Sleep(15 * time.Millisecond)
					cancel()
				}()
				return nil, wrappedTableCreatingErr()
			},
			backoff.NewConstantBackOff(5*time.Second),
			30*time.Second,
		)
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if attempts != 1 {
			t.Fatalf("attempts = %d, want 1", attempts)
		}
		if elapsed > time.Second {
			t.Fatalf("retry did not stop promptly on context cancel: elapsed %s", elapsed)
		}
	})
}
