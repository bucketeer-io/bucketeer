// Copyright 2026 The Bucketeer Authors.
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

package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestSegmentUserSnapshotExpired(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 3, 15, 0, 0, time.UTC)
	limit := now.Add(-SegmentUserSnapshotRetention).Unix()

	patterns := []struct {
		desc     string
		group    *featureproto.HoldoutGroup
		expected bool
	}{
		{
			desc:     "waiting",
			group:    &featureproto.HoldoutGroup{Status: featureproto.HoldoutGroup_WAITING},
			expected: false,
		},
		{
			desc:     "running",
			group:    &featureproto.HoldoutGroup{Status: featureproto.HoldoutGroup_RUNNING},
			expected: false,
		},
		{
			desc:     "analysis",
			group:    &featureproto.HoldoutGroup{Status: featureproto.HoldoutGroup_ANALYSIS},
			expected: false,
		},
		{
			desc: "serving with a stopped_at is kept",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_RUNNING,
				StoppedAt: limit - 1,
			},
			expected: false,
		},
		{
			desc: "stopped less than the retention ago",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_STOPPED,
				StoppedAt: now.Add(-time.Hour).Unix(),
			},
			expected: false,
		},
		{
			desc: "stopped exactly the retention ago",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_STOPPED,
				StoppedAt: limit,
			},
			expected: false,
		},
		{
			desc: "stopped one second more than the retention ago",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_STOPPED,
				StoppedAt: limit - 1,
			},
			expected: true,
		},
		{
			desc: "force stopped less than the retention ago",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_FORCE_STOPPED,
				StoppedAt: limit + 1,
			},
			expected: false,
		},
		{
			desc: "force stopped more than the retention ago",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_FORCE_STOPPED,
				StoppedAt: limit - 1,
			},
			expected: true,
		},
		{
			desc: "stopped without a stopped_at is kept",
			group: &featureproto.HoldoutGroup{
				Status: featureproto.HoldoutGroup_STOPPED,
				// stop_at is the scheduled end, not the moment the group stopped.
				StopAt: limit - 1,
			},
			expected: false,
		},
		{
			desc: "archiving does not delete earlier",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_STOPPED,
				StoppedAt: limit + 1,
				Archived:  true,
			},
			expected: false,
		},
		{
			desc: "archiving does not keep longer",
			group: &featureproto.HoldoutGroup{
				Status:    featureproto.HoldoutGroup_FORCE_STOPPED,
				StoppedAt: limit - 1,
				Archived:  true,
			},
			expected: true,
		},
		{
			desc: "a group without goals follows the same rule",
			group: &featureproto.HoldoutGroup{
				Status:         featureproto.HoldoutGroup_STOPPED,
				AssignmentType: featureproto.HoldoutGroup_SEGMENT,
				StoppedAt:      limit - 1,
			},
			expected: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, SegmentUserSnapshotExpired(p.group, now))
		})
	}
}

// The users are read for as long as the internal experiments of the stopped
// group are listed, and for the retry period of the subscriber after that.
// A day is the retry period the chart documents.
func TestSegmentUserSnapshotRetentionCoversLateGoalEvents(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 7*24*time.Hour, SegmentUserSnapshotRetention)
	assert.Greater(
		t,
		SegmentUserSnapshotRetention,
		experimentdomain.StoppedExperimentEventWindow+24*time.Hour,
	)
}
