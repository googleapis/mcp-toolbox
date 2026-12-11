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

package dataplex

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/gax-go/v2"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

type fakeDeleteOpStep struct {
	err  error
	done bool
}

type fakeDeleteOp struct {
	steps []fakeDeleteOpStep
	calls int
	done  bool
}

func (f *fakeDeleteOp) Poll(context.Context, ...gax.CallOption) error {
	f.calls++
	if len(f.steps) == 0 {
		f.done = true
		return nil
	}
	idx := f.calls - 1
	if idx >= len(f.steps) {
		idx = len(f.steps) - 1
	}
	step := f.steps[idx]
	f.done = step.done
	return step.err
}

func (f *fakeDeleteOp) Done() bool {
	return f.done
}

func TestIsTransientDataplexQuotaErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "resource exhausted",
			err:  grpcstatus.Error(grpccodes.ResourceExhausted, "Quota exceeded for dataplex.googleapis.com/api_requests"),
			want: true,
		},
		{
			name: "wrapped resource exhausted",
			err:  fmt.Errorf("poll failed: %w", grpcstatus.Error(grpccodes.ResourceExhausted, "rate limit")),
			want: true,
		},
		{
			name: "unavailable",
			err:  grpcstatus.Error(grpccodes.Unavailable, "service unavailable"),
			want: true,
		},
		{
			name: "failed precondition",
			err:  grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources"),
			want: false,
		},
		{
			name: "not found",
			err:  grpcstatus.Error(grpccodes.NotFound, "not found"),
			want: false,
		},
		{
			name: "permission denied",
			err:  grpcstatus.Error(grpccodes.PermissionDenied, "denied"),
			want: false,
		},
		{
			name: "plain error",
			err:  errors.New("boom"),
			want: false,
		},
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientDataplexQuotaErr(tc.err); got != tc.want {
				t.Fatalf("isTransientDataplexQuotaErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsDataProductNestedResourcesErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nested resources precondition",
			err: grpcstatus.Error(
				grpccodes.FailedPrecondition,
				`Resource '"projects/p/locations/us/dataProducts/dp1"' has nested resources. If the API supports cascading delete, set 'force' to true to delete it and its nested resources.`,
			),
			want: true,
		},
		{
			name: "wrapped nested resources precondition",
			err:  fmt.Errorf("delete failed: %w", grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")),
			want: true,
		},
		{
			name: "other failed precondition",
			err:  grpcstatus.Error(grpccodes.FailedPrecondition, "invalid state"),
			want: false,
		},
		{
			name: "wrong code with nested message",
			err:  grpcstatus.Error(grpccodes.ResourceExhausted, "has nested resources"),
			want: false,
		},
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isDataProductNestedResourcesErr(tc.err); got != tc.want {
				t.Fatalf("isDataProductNestedResourcesErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestWaitSlowlyForDeletionWithConfig(t *testing.T) {
	fastCfg := deletionWaitConfig{
		initialBackoff:  time.Millisecond,
		quotaMinBackoff: 2 * time.Millisecond,
		maxBackoff:      4 * time.Millisecond,
	}

	t.Run("polls until done", func(t *testing.T) {
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{done: false},
				{done: false},
				{done: true},
			},
		}
		if err := waitSlowlyForDeletionWithConfig(context.Background(), op, fastCfg); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if op.calls != 3 {
			t.Fatalf("got %d polls, want 3", op.calls)
		}
	})

	t.Run("retries transient quota errors while not done", func(t *testing.T) {
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded"), done: false},
				{err: grpcstatus.Error(grpccodes.Unavailable, "transient unavailable"), done: false},
				{done: false},
				{done: true},
			},
		}
		if err := waitSlowlyForDeletionWithConfig(context.Background(), op, fastCfg); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if op.calls != 4 {
			t.Fatalf("got %d polls, want 4", op.calls)
		}
	})

	t.Run("does not retry terminal error when operation is done", func(t *testing.T) {
		terminalErr := grpcstatus.Error(grpccodes.ResourceExhausted, "terminal operation failure")
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: terminalErr, done: true},
			},
		}
		err := waitSlowlyForDeletionWithConfig(context.Background(), op, fastCfg)
		if !errors.Is(err, terminalErr) {
			t.Fatalf("got error %v, want %v", err, terminalErr)
		}
		if op.calls != 1 {
			t.Fatalf("got %d polls, want 1", op.calls)
		}
	})

	t.Run("does not retry non-quota poll error", func(t *testing.T) {
		permErr := grpcstatus.Error(grpccodes.PermissionDenied, "forbidden")
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: permErr, done: false},
			},
		}
		err := waitSlowlyForDeletionWithConfig(context.Background(), op, fastCfg)
		if !errors.Is(err, permErr) {
			t.Fatalf("got error %v, want %v", err, permErr)
		}
		if op.calls != 1 {
			t.Fatalf("got %d polls, want 1", op.calls)
		}
	})

	t.Run("returns context error with last poll error on timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()

		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded"), done: false},
			},
		}
		err := waitSlowlyForDeletionWithConfig(ctx, op, deletionWaitConfig{
			initialBackoff:  time.Millisecond,
			quotaMinBackoff: 50 * time.Millisecond,
			maxBackoff:      50 * time.Millisecond,
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got error %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected error to include last poll error context, got: %v", err)
		}
	})
}

func TestRetryDataplexDeleteOpWithConfig(t *testing.T) {
	fastCfg := deleteRetryConfig{
		initialBackoff:     time.Millisecond,
		quotaMinBackoff:    2 * time.Millisecond,
		maxBackoff:         4 * time.Millisecond,
		maxNonQuotaRetries: 3,
	}

	t.Run("retries transient quota errors", func(t *testing.T) {
		attempts := 0
		got, err := retryDataplexDeleteOpWithConfig(context.Background(), false, fastCfg, func(context.Context) (string, error) {
			attempts++
			if attempts == 1 {
				return "", grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded")
			}
			if attempts == 2 {
				return "", grpcstatus.Error(grpccodes.Unavailable, "unavailable")
			}
			return "op-1", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "op-1" || attempts != 3 {
			t.Fatalf("got (%q, %d attempts), want (op-1, 3)", got, attempts)
		}
	})

	t.Run("retries nested resources precondition when enabled", func(t *testing.T) {
		attempts := 0
		got, err := retryDataplexDeleteOpWithConfig(context.Background(), true, fastCfg, func(context.Context) (string, error) {
			attempts++
			if attempts <= 2 {
				return "", grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")
			}
			return "op-dp", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "op-dp" || attempts != 3 {
			t.Fatalf("got (%q, %d attempts), want (op-dp, 3)", got, attempts)
		}
	})

	t.Run("caps nested resources retries and returns error", func(t *testing.T) {
		attempts := 0
		nestedErr := grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")
		_, err := retryDataplexDeleteOpWithConfig(context.Background(), true, fastCfg, func(context.Context) (string, error) {
			attempts++
			return "", nestedErr
		})
		if !errors.Is(err, nestedErr) {
			t.Fatalf("got error %v, want %v", err, nestedErr)
		}
		// 1 initial attempt + 3 retries = 4 calls.
		if attempts != 4 {
			t.Fatalf("got %d attempts, want 4", attempts)
		}
	})

	t.Run("does not retry nested resources when disabled", func(t *testing.T) {
		attempts := 0
		nestedErr := grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")
		_, err := retryDataplexDeleteOpWithConfig(context.Background(), false, fastCfg, func(context.Context) (string, error) {
			attempts++
			return "", nestedErr
		})
		if !errors.Is(err, nestedErr) {
			t.Fatalf("got error %v, want %v", err, nestedErr)
		}
		if attempts != 1 {
			t.Fatalf("got %d attempts, want 1", attempts)
		}
	})

	t.Run("does not retry not found", func(t *testing.T) {
		attempts := 0
		notFoundErr := grpcstatus.Error(grpccodes.NotFound, "missing")
		_, err := retryDataplexDeleteOpWithConfig(context.Background(), true, fastCfg, func(context.Context) (string, error) {
			attempts++
			return "", notFoundErr
		})
		if !errors.Is(err, notFoundErr) {
			t.Fatalf("got error %v, want %v", err, notFoundErr)
		}
		if attempts != 1 {
			t.Fatalf("got %d attempts, want 1", attempts)
		}
	})

	t.Run("stops on context deadline during quota backoff", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()

		_, err := retryDataplexDeleteOpWithConfig(ctx, true, deleteRetryConfig{
			initialBackoff:     time.Millisecond,
			quotaMinBackoff:    50 * time.Millisecond,
			maxBackoff:         50 * time.Millisecond,
			maxNonQuotaRetries: 3,
		}, func(context.Context) (string, error) {
			return "", grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded")
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got error %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected error to include last delete error context, got: %v", err)
		}
	})
}
