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
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	failureReasonInternal        = featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL
	failureReasonSegmentNotFound = featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND
)

func scheduledGroup(
	status featureproto.HoldoutGroup_Status,
	startAt, startAnalysisAt, stopAt int64,
) *featureproto.HoldoutGroup {
	return &featureproto.HoldoutGroup{
		Id:              "hg",
		EnvironmentId:   "env",
		Status:          status,
		StartAt:         startAt,
		StartAnalysisAt: startAnalysisAt,
		StopAt:          stopAt,
	}
}

func TestNewScheduledTransitionFailure(t *testing.T) {
	t.Parallel()
	const now = int64(1_000)
	waiting := featureproto.HoldoutGroup_WAITING
	running := featureproto.HoldoutGroup_RUNNING
	analysis := featureproto.HoldoutGroup_ANALYSIS
	stopped := featureproto.HoldoutGroup_STOPPED

	patterns := []struct {
		desc        string
		group       *featureproto.HoldoutGroup
		transition  ScheduledTransition
		due         bool
		scheduledAt int64
	}{
		{
			desc:        "start of a waiting group whose start_at has passed",
			group:       scheduledGroup(waiting, 900, 0, 2_000),
			transition:  ScheduledStart,
			due:         true,
			scheduledAt: 900,
		},
		{
			desc:        "start at exactly start_at",
			group:       scheduledGroup(waiting, now, 0, 2_000),
			transition:  ScheduledStart,
			due:         true,
			scheduledAt: now,
		},
		{
			desc:       "start before start_at",
			group:      scheduledGroup(waiting, now+1, 0, 2_000),
			transition: ScheduledStart,
		},
		{
			desc:       "start of a group whose whole window has passed",
			group:      scheduledGroup(waiting, 800, 0, now),
			transition: ScheduledStart,
		},
		{
			desc:       "start of a group that is already running",
			group:      scheduledGroup(running, 900, 0, 2_000),
			transition: ScheduledStart,
		},
		{
			desc:        "analysis of a running group whose start_analysis_at has passed",
			group:       scheduledGroup(running, 800, 950, 2_000),
			transition:  ScheduledStartAnalysis,
			due:         true,
			scheduledAt: 950,
		},
		{
			desc:       "analysis without a start_analysis_at",
			group:      scheduledGroup(running, 800, 0, 2_000),
			transition: ScheduledStartAnalysis,
		},
		{
			desc:       "analysis before start_analysis_at",
			group:      scheduledGroup(running, 800, now+1, 2_000),
			transition: ScheduledStartAnalysis,
		},
		{
			desc:       "analysis of a group whose stop_at has passed",
			group:      scheduledGroup(running, 800, 900, now),
			transition: ScheduledStartAnalysis,
		},
		{
			desc:       "analysis of a group already in analysis",
			group:      scheduledGroup(analysis, 800, 900, 2_000),
			transition: ScheduledStartAnalysis,
		},
		{
			desc:        "stop of a running group whose stop_at has passed",
			group:       scheduledGroup(running, 800, 0, now),
			transition:  ScheduledStop,
			due:         true,
			scheduledAt: now,
		},
		{
			desc:        "stop of a group in analysis",
			group:       scheduledGroup(analysis, 800, 900, 990),
			transition:  ScheduledStop,
			due:         true,
			scheduledAt: 990,
		},
		{
			desc:        "stop of a waiting group whose whole window has passed",
			group:       scheduledGroup(waiting, 800, 0, 990),
			transition:  ScheduledStop,
			due:         true,
			scheduledAt: 990,
		},
		{
			desc:       "stop before stop_at",
			group:      scheduledGroup(running, 800, 0, now+1),
			transition: ScheduledStop,
		},
		{
			desc:       "stop of a stopped group",
			group:      scheduledGroup(stopped, 800, 0, 990),
			transition: ScheduledStop,
		},
		{
			desc: "deleted group",
			group: func() *featureproto.HoldoutGroup {
				group := scheduledGroup(waiting, 900, 0, 2_000)
				group.Deleted = true
				return group
			}(),
			transition: ScheduledStart,
		},
		{
			desc:       "no group",
			transition: ScheduledStart,
		},
		{
			desc:       "a request that is not scheduled",
			group:      scheduledGroup(waiting, 900, 0, 2_000),
			transition: NoScheduledTransition,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			failure, ok := NewScheduledTransitionFailure(p.group, p.transition, failureReasonSegmentNotFound, now)
			require.Equal(t, p.due, ok)
			if !p.due {
				assert.Nil(t, failure)
				return
			}
			assert.Equal(t, &ScheduledTransitionFailure{
				HoldoutGroupID: "hg",
				EnvironmentID:  "env",
				Transition:     p.transition,
				Reason:         failureReasonSegmentNotFound,
				ScheduledAt:    p.scheduledAt,
				FirstFailedAt:  now,
				LastFailedAt:   now,
				Count:          1,
			}, failure)
		})
	}
}

// A transition is recorded as failed exactly when its scheduled method
// would have run it: a request the method rejects as not due leaves nothing.
func TestNewScheduledTransitionFailureFollowsTheScheduledMethods(t *testing.T) {
	t.Parallel()
	const now = int64(1_000)
	notDue := []error{ErrInvalidStatus, ErrBeforeStart, ErrBeforeAnalysis, ErrBeforeStop, ErrAfterStop}
	statuses := []featureproto.HoldoutGroup_Status{
		featureproto.HoldoutGroup_WAITING,
		featureproto.HoldoutGroup_RUNNING,
		featureproto.HoldoutGroup_ANALYSIS,
		featureproto.HoldoutGroup_STOPPED,
		featureproto.HoldoutGroup_FORCE_STOPPED,
	}
	times := []int64{now - 100, now - 1, now, now + 1, now + 100}
	apply := map[ScheduledTransition]func(*HoldoutGroup) error{
		ScheduledStart:         func(g *HoldoutGroup) error { return g.StartScheduled(now) },
		ScheduledStartAnalysis: func(g *HoldoutGroup) error { return g.StartAnalysisScheduled(now) },
		ScheduledStop:          func(g *HoldoutGroup) error { return g.FinishScheduled(now) },
	}
	for transition, run := range apply {
		for _, status := range statuses {
			for _, startAt := range times {
				for _, stopAt := range times {
					if startAt >= stopAt {
						continue
					}
					for _, startAnalysisAt := range []int64{0, startAt + 1} {
						if startAnalysisAt >= stopAt {
							continue
						}
						group := scheduledGroup(status, startAt, startAnalysisAt, stopAt)
						desc := fmt.Sprintf("%s %s start=%d analysis=%d stop=%d",
							transition, status, startAt, startAnalysisAt, stopAt)
						_, due := NewScheduledTransitionFailure(group, transition, failureReasonInternal, now)
						err := run(&HoldoutGroup{HoldoutGroup: scheduledGroup(status, startAt, startAnalysisAt, stopAt)})
						rejectedAsNotDue := false
						for _, target := range notDue {
							rejectedAsNotDue = rejectedAsNotDue || errors.Is(err, target)
						}
						assert.Equal(t, !rejectedAsNotDue, due, desc)
						if due {
							assert.NoError(t, err, desc)
						}
					}
				}
			}
		}
	}
}

func TestScheduledTransitionFailureAppliesTo(t *testing.T) {
	t.Parallel()
	waiting := featureproto.HoldoutGroup_WAITING
	running := featureproto.HoldoutGroup_RUNNING
	analysis := featureproto.HoldoutGroup_ANALYSIS
	stopped := featureproto.HoldoutGroup_STOPPED
	forceStopped := featureproto.HoldoutGroup_FORCE_STOPPED

	start := &ScheduledTransitionFailure{Transition: ScheduledStart, ScheduledAt: 900}
	missedStart := &ScheduledTransitionFailure{Transition: ScheduledStart, ScheduledAt: 900, StartMissed: true}
	startAnalysis := &ScheduledTransitionFailure{Transition: ScheduledStartAnalysis, ScheduledAt: 950}
	stop := &ScheduledTransitionFailure{Transition: ScheduledStop, ScheduledAt: 2_000}

	patterns := []struct {
		desc     string
		failure  *ScheduledTransitionFailure
		group    *featureproto.HoldoutGroup
		expected bool
	}{
		{
			desc:     "start: the group is still waiting for the same start_at",
			failure:  start,
			group:    scheduledGroup(waiting, 900, 0, 2_000),
			expected: true,
		},
		{
			desc:     "start: an edit of stop_at leaves it",
			failure:  start,
			group:    scheduledGroup(waiting, 900, 0, 3_000),
			expected: true,
		},
		{
			desc:    "start: an edit of start_at clears it",
			failure: start,
			group:   scheduledGroup(waiting, 901, 0, 2_000),
		},
		{
			desc:    "start: a start in either mode clears it",
			failure: start,
			group:   scheduledGroup(running, 900, 0, 2_000),
		},
		{
			desc:    "start: a group that started and stopped does not get it back",
			failure: start,
			group:   scheduledGroup(stopped, 900, 0, 2_000),
		},
		{
			desc:     "start: a group stopped without ever starting keeps it",
			failure:  missedStart,
			group:    scheduledGroup(stopped, 900, 0, 2_000),
			expected: true,
		},
		{
			desc:     "start: the marked failure of a group that is still waiting",
			failure:  missedStart,
			group:    scheduledGroup(waiting, 900, 0, 2_000),
			expected: true,
		},
		{
			desc:    "start: the marked failure of another start_at",
			failure: missedStart,
			group:   scheduledGroup(stopped, 901, 0, 2_000),
		},
		{
			desc:    "start: the marked failure never applies to a manual stop",
			failure: missedStart,
			group:   scheduledGroup(forceStopped, 900, 0, 2_000),
		},
		{
			desc:     "analysis: the group is still running with the same start_analysis_at",
			failure:  startAnalysis,
			group:    scheduledGroup(running, 900, 950, 2_000),
			expected: true,
		},
		{
			desc:    "analysis: an edit of start_analysis_at clears it",
			failure: startAnalysis,
			group:   scheduledGroup(running, 900, 960, 2_000),
		},
		{
			desc:    "analysis: clearing start_analysis_at clears it",
			failure: startAnalysis,
			group:   scheduledGroup(running, 900, 0, 2_000),
		},
		{
			desc:    "analysis: the start of the analysis in either mode clears it",
			failure: startAnalysis,
			group:   scheduledGroup(analysis, 900, 950, 2_000),
		},
		{
			desc:    "analysis: a stop clears it",
			failure: startAnalysis,
			group:   scheduledGroup(stopped, 900, 950, 2_000),
		},
		{
			desc:     "stop: a running group with the same stop_at",
			failure:  stop,
			group:    scheduledGroup(running, 900, 0, 2_000),
			expected: true,
		},
		{
			desc:     "stop: a group in analysis with the same stop_at",
			failure:  stop,
			group:    scheduledGroup(analysis, 900, 950, 2_000),
			expected: true,
		},
		{
			desc:     "stop: a waiting group whose missed-window stop failed",
			failure:  stop,
			group:    scheduledGroup(waiting, 900, 0, 2_000),
			expected: true,
		},
		{
			desc:    "stop: an edit of stop_at clears it",
			failure: stop,
			group:   scheduledGroup(running, 900, 0, 2_001),
		},
		{
			desc:    "stop: the scheduled stop clears it",
			failure: stop,
			group:   scheduledGroup(stopped, 900, 0, 2_000),
		},
		{
			desc:    "stop: a manual stop clears it",
			failure: stop,
			group:   scheduledGroup(forceStopped, 900, 0, 2_000),
		},
		{
			desc:    "a row without a transition applies to nothing",
			failure: &ScheduledTransitionFailure{},
			group:   &featureproto.HoldoutGroup{},
		},
		{
			desc:  "no failure",
			group: scheduledGroup(waiting, 900, 0, 2_000),
		},
		{
			desc:    "no group",
			failure: start,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, p.failure.AppliesTo(p.group))
		})
	}
}

func TestScheduledTransitionFailureProto(t *testing.T) {
	t.Parallel()
	failure := &ScheduledTransitionFailure{
		HoldoutGroupID: "hg",
		EnvironmentID:  "env",
		Transition:     ScheduledStart,
		Reason:         failureReasonSegmentNotFound,
		ScheduledAt:    900,
		FirstFailedAt:  1_000,
		LastFailedAt:   1_600,
		Count:          3,
		StartMissed:    true,
	}
	assert.Equal(t, &featureproto.HoldoutGroupScheduledTransitionFailure{
		Transition:    featureproto.HoldoutGroupScheduledTransitionFailure_START,
		Reason:        featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND,
		FirstFailedAt: 1_000,
		LastFailedAt:  1_600,
		Count:         3,
	}, failure.Proto())
}

func TestMissesScheduledStart(t *testing.T) {
	t.Parallel()
	group := func(status featureproto.HoldoutGroup_Status) *featureproto.HoldoutGroup {
		return &featureproto.HoldoutGroup{Status: status}
	}
	waiting := group(featureproto.HoldoutGroup_WAITING)
	assert.True(t, MissesScheduledStart(waiting, group(featureproto.HoldoutGroup_STOPPED)))
	assert.False(t, MissesScheduledStart(waiting, group(featureproto.HoldoutGroup_RUNNING)))
	assert.False(t, MissesScheduledStart(waiting, waiting))
	assert.False(t, MissesScheduledStart(
		group(featureproto.HoldoutGroup_RUNNING), group(featureproto.HoldoutGroup_STOPPED),
	))
	assert.False(t, MissesScheduledStart(
		group(featureproto.HoldoutGroup_ANALYSIS), group(featureproto.HoldoutGroup_STOPPED),
	))
	assert.False(t, MissesScheduledStart(
		group(featureproto.HoldoutGroup_RUNNING), group(featureproto.HoldoutGroup_FORCE_STOPPED),
	))
}

func TestReasonOfScheduledTransitionFailure(t *testing.T) {
	t.Parallel()
	other := GroupSnapshot{ID: "other-id", Name: "other name"}
	patterns := []struct {
		desc     string
		err      error
		expected ScheduledTransitionFailureReason
	}{
		{
			desc:     "segment not found",
			err:      ErrSegmentNotFound,
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND,
		},
		{
			desc:     "segment uploading",
			err:      ErrSegmentUploading,
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_UPLOADING,
		},
		{
			desc:     "segment too large",
			err:      NewSegmentTooLargeError("segment-id"),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_TOO_LARGE,
		},
		{
			desc:     "serving group exists",
			err:      NewServingGroupExistsError(other),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_SERVING_GROUP_EXISTS,
		},
		{
			desc:     "period overlap",
			err:      NewPeriodOverlapError(other),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP,
		},
		{
			desc:     "a wrapped known error",
			err:      fmt.Errorf("transition: %w", NewPeriodOverlapError(other)),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP,
		},
		{
			desc:     "deadline exceeded",
			err:      fmt.Errorf("client: begin tx: %w", context.DeadlineExceeded),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_TIMED_OUT,
		},
		{
			desc:     "cancelled",
			err:      context.Canceled,
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_TIMED_OUT,
		},
		{
			desc:     "another holdout error",
			err:      NewSegmentLockedError("segment-id", other),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL,
		},
		{
			desc:     "a database error",
			err:      errors.New("Error 1213 (40001): Deadlock found when trying to get lock"),
			expected: featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, ReasonOfScheduledTransitionFailure(p.err))
		})
	}
}
