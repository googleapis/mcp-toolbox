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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/googleapis/gax-go/v2"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
)

type recordingSleeper struct {
	sleeps  []time.Duration
	failOn  int
	failErr error
}

func (s *recordingSleeper) sleep(ctx context.Context, d time.Duration) error {
	s.sleeps = append(s.sleeps, d)
	if s.failOn > 0 && len(s.sleeps) == s.failOn {
		return s.failErr
	}
	return ctx.Err()
}

func assertSleeps(t *testing.T, got []time.Duration, want ...time.Duration) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got sleeps %v, want %v", got, want)
	}
}

func useFakeDataplexSleep(t *testing.T, sleeper *recordingSleeper) {
	t.Helper()
	orig := dataplexSleep
	dataplexSleep = sleeper.sleep
	t.Cleanup(func() {
		dataplexSleep = orig
	})
}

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

func TestWaitSlowlyForDeletion(t *testing.T) {
	t.Run("polls until done with exponential backoff and cap", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{done: false},
				{done: false},
				{done: false},
				{done: false},
				{done: true},
			},
		}
		if err := waitSlowlyForDeletion(context.Background(), op); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if op.calls != 5 {
			t.Fatalf("got %d polls, want 5", op.calls)
		}
		assertSleeps(t, sleeper.sleeps, 3*time.Second, 6*time.Second, 12*time.Second, 24*time.Second, 30*time.Second)
	})

	t.Run("retries transient quota errors while not done and clamps to quotaMinBackoff", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: fmt.Errorf("poll failed: %w", grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded")), done: false},
				{err: grpcstatus.Error(grpccodes.Unavailable, "transient unavailable"), done: false},
				{done: false},
				{done: true},
			},
		}
		if err := waitSlowlyForDeletion(context.Background(), op); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if op.calls != 4 {
			t.Fatalf("got %d polls, want 4", op.calls)
		}
		assertSleeps(t, sleeper.sleeps, 3*time.Second, 15*time.Second, 30*time.Second, 30*time.Second)
	})

	t.Run("does not retry terminal error when operation is done", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		terminalErr := grpcstatus.Error(grpccodes.ResourceExhausted, "terminal operation failure")
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: terminalErr, done: true},
			},
		}
		err := waitSlowlyForDeletion(context.Background(), op)
		if !errors.Is(err, terminalErr) {
			t.Fatalf("got error %v, want %v", err, terminalErr)
		}
		if op.calls != 1 {
			t.Fatalf("got %d polls, want 1", op.calls)
		}
		assertSleeps(t, sleeper.sleeps, 3*time.Second)
	})

	t.Run("does not retry non-quota poll error", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		permErr := grpcstatus.Error(grpccodes.PermissionDenied, "forbidden")
		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: permErr, done: false},
			},
		}
		err := waitSlowlyForDeletion(context.Background(), op)
		if !errors.Is(err, permErr) {
			t.Fatalf("got error %v, want %v", err, permErr)
		}
		if op.calls != 1 {
			t.Fatalf("got %d polls, want 1", op.calls)
		}
		assertSleeps(t, sleeper.sleeps, 3*time.Second)
	})

	t.Run("returns context error with last poll error on timeout", func(t *testing.T) {
		sleeper := &recordingSleeper{
			failOn:  2,
			failErr: context.DeadlineExceeded,
		}
		useFakeDataplexSleep(t, sleeper)

		op := &fakeDeleteOp{
			steps: []fakeDeleteOpStep{
				{err: grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded"), done: false},
			},
		}
		err := waitSlowlyForDeletion(context.Background(), op)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got error %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected error to include last poll error context, got: %v", err)
		}
		if op.calls != 1 {
			t.Fatalf("got %d polls, want 1", op.calls)
		}
		assertSleeps(t, sleeper.sleeps, 3*time.Second, 15*time.Second)
	})
}

func TestRetryDataplexDeleteOp(t *testing.T) {
	t.Run("retries transient quota errors with quotaMinBackoff and cap", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		attempts := 0
		got, err := retryDataplexDeleteOp(context.Background(), false, func(context.Context) (string, error) {
			attempts++
			switch attempts {
			case 1:
				return "", grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded")
			case 2:
				return "", grpcstatus.Error(grpccodes.Unavailable, "unavailable")
			case 3:
				return "", grpcstatus.Error(grpccodes.ResourceExhausted, "still limited")
			default:
				return "op-1", nil
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "op-1" || attempts != 4 {
			t.Fatalf("got (%q, %d attempts), want (op-1, 4)", got, attempts)
		}
		assertSleeps(t, sleeper.sleeps, 15*time.Second, 30*time.Second, 30*time.Second)
	})

	t.Run("retries nested resources precondition when enabled without quota clamping", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		attempts := 0
		got, err := retryDataplexDeleteOp(context.Background(), true, func(context.Context) (string, error) {
			attempts++
			if attempts <= 2 {
				return "", fmt.Errorf("delete failed: %w", grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources"))
			}
			return "op-dp", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "op-dp" || attempts != 3 {
			t.Fatalf("got (%q, %d attempts), want (op-dp, 3)", got, attempts)
		}
		assertSleeps(t, sleeper.sleeps, 5*time.Second, 10*time.Second)
	})

	t.Run("caps nested resources retries and backoff and returns error", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		attempts := 0
		nestedErr := grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")
		_, err := retryDataplexDeleteOp(context.Background(), true, func(context.Context) (string, error) {
			attempts++
			return "", nestedErr
		})
		if !errors.Is(err, nestedErr) {
			t.Fatalf("got error %v, want %v", err, nestedErr)
		}
		// 1 initial attempt + 5 retries = 6 calls.
		if attempts != 6 {
			t.Fatalf("got %d attempts, want 6", attempts)
		}
		assertSleeps(t, sleeper.sleeps, 5*time.Second, 10*time.Second, 20*time.Second, 30*time.Second, 30*time.Second)
	})

	t.Run("does not retry nested resources when disabled", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		attempts := 0
		nestedErr := grpcstatus.Error(grpccodes.FailedPrecondition, "Resource has nested resources")
		_, err := retryDataplexDeleteOp(context.Background(), false, func(context.Context) (string, error) {
			attempts++
			return "", nestedErr
		})
		if !errors.Is(err, nestedErr) {
			t.Fatalf("got error %v, want %v", err, nestedErr)
		}
		if attempts != 1 {
			t.Fatalf("got %d attempts, want 1", attempts)
		}
		assertSleeps(t, sleeper.sleeps)
	})

	t.Run("does not retry non-nested precondition or not found", func(t *testing.T) {
		sleeper := &recordingSleeper{}
		useFakeDataplexSleep(t, sleeper)

		for _, nonRetryErr := range []error{
			grpcstatus.Error(grpccodes.FailedPrecondition, "invalid state"),
			grpcstatus.Error(grpccodes.NotFound, "missing"),
		} {
			attempts := 0
			_, err := retryDataplexDeleteOp(context.Background(), true, func(context.Context) (string, error) {
				attempts++
				return "", nonRetryErr
			})
			if !errors.Is(err, nonRetryErr) {
				t.Fatalf("got error %v, want %v", err, nonRetryErr)
			}
			if attempts != 1 {
				t.Fatalf("got %d attempts, want 1", attempts)
			}
		}
		assertSleeps(t, sleeper.sleeps)
	})

	t.Run("stops on context deadline during quota backoff", func(t *testing.T) {
		sleeper := &recordingSleeper{
			failOn:  1,
			failErr: context.DeadlineExceeded,
		}
		useFakeDataplexSleep(t, sleeper)

		attempts := 0
		_, err := retryDataplexDeleteOp(context.Background(), true, func(context.Context) (string, error) {
			attempts++
			return "", grpcstatus.Error(grpccodes.ResourceExhausted, "quota exceeded")
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got error %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected error to include last delete error context, got: %v", err)
		}
		if attempts != 1 {
			t.Fatalf("got %d attempts, want 1", attempts)
		}
		assertSleeps(t, sleeper.sleeps, 15*time.Second)
	})
}
