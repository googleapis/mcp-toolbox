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

package datalineage_test

import (
	"slices"
	"testing"
	"time"

	lineagepb "cloud.google.com/go/datacatalog/lineage/apiv1/lineagepb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestClassifySharedRuns(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	runs := []*lineagepb.Run{
		{Name: "fresh-completed", State: lineagepb.Run_COMPLETED, EndTime: timestamppb.New(now.Add(-6 * 24 * time.Hour))},
		{Name: "fresh-start-fallback", State: lineagepb.Run_COMPLETED, StartTime: timestamppb.New(now.Add(-1 * time.Hour))},
		{Name: "exact-7d-boundary", State: lineagepb.Run_COMPLETED, EndTime: timestamppb.New(now.Add(-sharedRunRefreshAge))},
		{Name: "mid-age-retained", State: lineagepb.Run_COMPLETED, EndTime: timestamppb.New(now.Add(-10 * 24 * time.Hour))},
		{Name: "exact-14d-boundary", State: lineagepb.Run_COMPLETED, EndTime: timestamppb.New(now.Add(-sharedRunStaleAge))},
		{Name: "stale-completed", State: lineagepb.Run_COMPLETED, EndTime: timestamppb.New(now.Add(-15 * 24 * time.Hour))},
		{Name: "stale-failed", State: lineagepb.Run_FAILED, StartTime: timestamppb.New(now.Add(-20 * 24 * time.Hour))},
		{Name: "fresh-running", State: lineagepb.Run_STARTED, StartTime: timestamppb.New(now.Add(-5 * time.Minute))},
		{Name: "no-timestamp", State: lineagepb.Run_COMPLETED},
	}

	fresh, stale := classifySharedRuns(runs, now)

	var freshNames []string
	for _, r := range fresh {
		freshNames = append(freshNames, r.GetName())
	}
	wantFresh := []string{"fresh-completed", "fresh-start-fallback"}
	if !slices.Equal(freshNames, wantFresh) {
		t.Errorf("freshCandidates = %v, want %v", freshNames, wantFresh)
	}
	wantStale := []string{"stale-completed", "stale-failed"}
	if !slices.Equal(stale, wantStale) {
		t.Errorf("staleRunNames = %v, want %v", stale, wantStale)
	}
}

func TestParseDatalineagePollTimeout(t *testing.T) {
	tcs := []struct {
		name      string
		raw       string
		ephemeral bool
		want      time.Duration
		wantErr   bool
	}{
		{name: "warm default", raw: "", ephemeral: false, want: datalineageWarmPollTimeout},
		{name: "ephemeral default", raw: "", ephemeral: true, want: datalineageColdPollTimeout},
		{name: "explicit override", raw: "2m", ephemeral: false, want: 2 * time.Minute},
		{name: "zero rejected", raw: "0s", ephemeral: false, wantErr: true},
		{name: "negative rejected", raw: "-1m", ephemeral: true, wantErr: true},
		{name: "invalid syntax rejected", raw: "not-a-duration", ephemeral: false, wantErr: true},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDatalineagePollTimeout(tc.raw, tc.ephemeral)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for raw=%q, got %v", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
