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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestCoveragePeriod(t *testing.T) {
	t.Parallel()
	const startAt, stopAt, stoppedAt = int64(100), int64(200), int64(150)
	patterns := []struct {
		desc         string
		status       featureproto.HoldoutGroup_Status
		now          int64
		stoppedAt    int64
		neverStarted bool
		expected     int64
	}{
		{
			desc:     "a waiting group before its start has an empty period",
			status:   featureproto.HoldoutGroup_WAITING,
			now:      50,
			expected: startAt,
		},
		{
			desc:     "a waiting group at its start has an empty period",
			status:   featureproto.HoldoutGroup_WAITING,
			now:      startAt,
			expected: startAt,
		},
		{
			desc:     "a waiting group whose start is not carried out yet is covered up to now",
			status:   featureproto.HoldoutGroup_WAITING,
			now:      120,
			expected: 120,
		},
		{
			desc:     "a running group is covered up to now",
			status:   featureproto.HoldoutGroup_RUNNING,
			now:      130,
			expected: 130,
		},
		{
			desc:     "a group in analysis is covered up to now",
			status:   featureproto.HoldoutGroup_ANALYSIS,
			now:      180,
			expected: 180,
		},
		{
			desc:     "a group whose stop is not carried out yet is covered up to stop_at",
			status:   featureproto.HoldoutGroup_ANALYSIS,
			now:      260,
			expected: stopAt,
		},
		{
			desc:      "a scheduled stop ends the period at stop_at",
			status:    featureproto.HoldoutGroup_STOPPED,
			now:       1_000,
			stoppedAt: 230,
			expected:  stopAt,
		},
		{
			desc:      "a manual stop ends the period at stopped_at",
			status:    featureproto.HoldoutGroup_FORCE_STOPPED,
			now:       1_000,
			stoppedAt: stoppedAt,
			expected:  stoppedAt,
		},
		{
			desc:      "a manual stop before the start leaves an empty period",
			status:    featureproto.HoldoutGroup_FORCE_STOPPED,
			now:       1_000,
			stoppedAt: 60,
			expected:  startAt,
		},
		{
			desc:         "a group that was stopped without having started has an empty period",
			status:       featureproto.HoldoutGroup_STOPPED,
			now:          1_000,
			stoppedAt:    230,
			neverStarted: true,
			expected:     startAt,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			group := &HoldoutGroup{HoldoutGroup: &featureproto.HoldoutGroup{
				Status:    p.status,
				StartAt:   startAt,
				StopAt:    stopAt,
				StoppedAt: p.stoppedAt,
			}}
			start, end := group.CoveragePeriod(p.now, p.neverStarted)
			assert.Equal(t, startAt, start)
			assert.Equal(t, p.expected, end)
		})
	}
}

func TestCanChangeCoverage(t *testing.T) {
	t.Parallel()
	for _, status := range []featureproto.HoldoutGroup_Status{
		featureproto.HoldoutGroup_WAITING,
		featureproto.HoldoutGroup_RUNNING,
		featureproto.HoldoutGroup_ANALYSIS,
		featureproto.HoldoutGroup_STOPPED,
		featureproto.HoldoutGroup_FORCE_STOPPED,
	} {
		t.Run(status.String(), func(t *testing.T) {
			t.Parallel()
			group := &HoldoutGroup{HoldoutGroup: &featureproto.HoldoutGroup{Status: status}}
			assert.NoError(t, group.CanChangeCoverage())
			group.Archived = true
			assert.ErrorIs(t, group.CanChangeCoverage(), ErrInvalidStatus)
			group.Archived = false
			group.Deleted = true
			assert.ErrorIs(t, group.CanChangeCoverage(), ErrInvalidStatus)
		})
	}
}

func TestNewCoverageDismissal(t *testing.T) {
	t.Parallel()

	t.Run("the note is trimmed", func(t *testing.T) {
		t.Parallel()
		dismissal, err := NewCoverageDismissal("hg", "env", "flag", " \tinternal tool\n", "admin@example.com", 150)
		require.NoError(t, err)
		assert.Equal(t, &featureproto.HoldoutGroupCoverageDismissal{
			HoldoutGroupId: "hg",
			FeatureId:      "flag",
			EnvironmentId:  "env",
			Note:           "internal tool",
			DismissedBy:    "admin@example.com",
			DismissedAt:    150,
		}, dismissal.HoldoutGroupCoverageDismissal)
	})

	t.Run("the note is required", func(t *testing.T) {
		t.Parallel()
		for _, note := range []string{"", "  ", "\n\t"} {
			_, err := NewCoverageDismissal("hg", "env", "flag", note, "admin@example.com", 150)
			assert.ErrorIs(t, err, ErrCoverageNoteRequired)
		}
	})

	t.Run("the length is counted in characters after trimming", func(t *testing.T) {
		t.Parallel()
		longest := strings.Repeat("あ", MaxCoverageNoteLength)
		dismissal, err := NewCoverageDismissal("hg", "env", "flag", "  "+longest+"  ", "admin@example.com", 150)
		require.NoError(t, err)
		assert.Equal(t, longest, dismissal.Note)
		_, err = NewCoverageDismissal("hg", "env", "flag", longest+"あ", "admin@example.com", 150)
		assert.ErrorIs(t, err, ErrCoverageNoteTooLong)
	})
}

func TestOtherGroupTargets(t *testing.T) {
	t.Parallel()
	target := func(groupID, featureID string, removedAt int64) *HoldoutGroupFeature {
		return &HoldoutGroupFeature{HoldoutGroupFeature: &featureproto.HoldoutGroupFeature{
			HoldoutGroupId: groupID,
			FeatureId:      featureID,
			RemovedAt:      removedAt,
		}}
	}
	groups := []GroupSnapshot{
		{ID: "self", Name: "this group", Status: featureproto.HoldoutGroup_RUNNING},
		{ID: "next", Name: "next group", Status: featureproto.HoldoutGroup_WAITING},
		{ID: "done", Name: "stopped group", Status: featureproto.HoldoutGroup_STOPPED},
	}
	targets := OtherGroupTargets("self", groups, []*HoldoutGroupFeature{
		target("self", "own", 0),
		target("next", "elsewhere", 0),
		target("next", "removed", 10),
		target("done", "of-stopped", 0),
		target("unknown", "of-unknown", 0),
	})
	assert.Equal(t, map[string]GroupSnapshot{"elsewhere": groups[1]}, targets)
	assert.Empty(t, OtherGroupTargets("self", nil, nil))
}
