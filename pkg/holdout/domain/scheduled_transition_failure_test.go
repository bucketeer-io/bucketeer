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
			// The attempt fails after stop_at of every group of the
			// table: what is due is told from the time of the attempt.
			failedAt := now + 5_000
			failure, ok := NewScheduledTransitionFailure(
				p.group, p.transition, failureReasonSegmentNotFound, now, failedAt,
			)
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
				FirstFailedAt:  failedAt,
				LastFailedAt:   failedAt,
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
						_, due := NewScheduledTransitionFailure(group, transition, failureReasonInternal, now, now)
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

	start := &ScheduledTransitionFailure{Transition: ScheduledStart, ScheduledAt: 900, Count: 1}
	missedStart := &ScheduledTransitionFailure{
		Transition: ScheduledStart, ScheduledAt: 900, Count: 1, StartMissed: true,
	}
	// What the stop of a group that never started stores when no failure of
	// the start is stored: the mark without a failure.
	missedStartWithoutFailure := &ScheduledTransitionFailure{
		Transition: ScheduledStart, ScheduledAt: 900, StartMissed: true,
	}
	startAnalysis := &ScheduledTransitionFailure{Transition: ScheduledStartAnalysis, ScheduledAt: 950, Count: 1}
	stop := &ScheduledTransitionFailure{Transition: ScheduledStop, ScheduledAt: 2_000, Count: 1}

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
			desc:    "the mark without a failure is not a failure of the stopped group",
			failure: missedStartWithoutFailure,
			group:   scheduledGroup(stopped, 900, 0, 2_000),
		},
		{
			desc:    "the mark without a failure is not a failure of a waiting group",
			failure: missedStartWithoutFailure,
			group:   scheduledGroup(waiting, 900, 0, 2_000),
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

func TestRecordScheduledTransitionFailure(t *testing.T) {
	t.Parallel()
	waiting := featureproto.HoldoutGroup_WAITING
	running := featureproto.HoldoutGroup_RUNNING
	analysis := featureproto.HoldoutGroup_ANALYSIS
	stopped := featureproto.HoldoutGroup_STOPPED
	forceStopped := featureproto.HoldoutGroup_FORCE_STOPPED

	failure := func(
		transition ScheduledTransition,
		reason ScheduledTransitionFailureReason,
		scheduledAt, firstFailedAt, lastFailedAt int64,
		count int32,
	) *ScheduledTransitionFailure {
		return &ScheduledTransitionFailure{
			HoldoutGroupID: "hg",
			EnvironmentID:  "env",
			Transition:     transition,
			Reason:         reason,
			ScheduledAt:    scheduledAt,
			FirstFailedAt:  firstFailedAt,
			LastFailedAt:   lastFailedAt,
			Count:          count,
		}
	}
	// attempt is a failed attempt made at the time at.
	attempt := func(
		transition ScheduledTransition,
		reason ScheduledTransitionFailureReason,
		scheduledAt, at int64,
	) *ScheduledTransitionFailure {
		return failure(transition, reason, scheduledAt, at, at, 1)
	}
	missed := func(f *ScheduledTransitionFailure) *ScheduledTransitionFailure {
		f.StartMissed = true
		return f
	}
	// The group has start_at 900, start_analysis_at 950 and stop_at 2000.
	group := func(status featureproto.HoldoutGroup_Status) *featureproto.HoldoutGroup {
		return scheduledGroup(status, 900, 950, 2_000)
	}

	patterns := []struct {
		desc    string
		stored  *ScheduledTransitionFailure
		attempt *ScheduledTransitionFailure
		group   *featureproto.HoldoutGroup
		// expected is nil when nothing is to be stored.
		expected *ScheduledTransitionFailure
	}{
		{
			desc:     "the first failure of a group",
			attempt:  attempt(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_000, 1),
		},
		{
			desc:     "a repeat is counted and keeps the time of the first failure",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt:  attempt(ScheduledStart, failureReasonSegmentNotFound, 900, 1_120),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_120, 3),
		},
		{
			desc:     "a repeat for another reason is counted too, and the reason is the last one",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt:  attempt(ScheduledStart, failureReasonInternal, 900, 1_120),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonInternal, 900, 1_000, 1_120, 3),
		},
		{
			desc:     "a repeat in the second of the failure stored takes its reason",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt:  attempt(ScheduledStart, failureReasonInternal, 900, 1_060),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonInternal, 900, 1_000, 1_060, 3),
		},
		{
			desc:     "a repeat recorded after a later one is counted and leaves the last reason and time",
			stored:   failure(ScheduledStart, failureReasonInternal, 900, 1_060, 1_120, 2),
			attempt:  attempt(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonInternal, 900, 1_000, 1_120, 3),
		},
		{
			desc:     "the start after start_at was edited starts again",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 800, 850, 880, 4),
			attempt:  attempt(ScheduledStart, failureReasonInternal, 900, 1_000),
			group:    group(waiting),
			expected: failure(ScheduledStart, failureReasonInternal, 900, 1_000, 1_000, 1),
		},
		{
			desc:     "another transition takes the place of the failure stored",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt:  attempt(ScheduledStop, failureReasonInternal, 2_000, 2_010),
			group:    group(waiting),
			expected: failure(ScheduledStop, failureReasonInternal, 2_000, 2_010, 2_010, 1),
		},
		{
			desc:     "an analysis failure of a running group",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 910, 920, 2),
			attempt:  attempt(ScheduledStartAnalysis, failureReasonInternal, 950, 960),
			group:    group(running),
			expected: failure(ScheduledStartAnalysis, failureReasonInternal, 950, 960, 960, 1),
		},
		{
			desc:     "a failure stored that no longer describes the group gives way, whatever its time",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 910, 970, 2),
			attempt:  attempt(ScheduledStartAnalysis, failureReasonInternal, 950, 960),
			group:    group(running),
			expected: failure(ScheduledStartAnalysis, failureReasonInternal, 950, 960, 960, 1),
		},
		{
			desc:     "a stop failure of a group in analysis",
			attempt:  attempt(ScheduledStop, failureReasonInternal, 2_000, 2_010),
			group:    group(analysis),
			expected: failure(ScheduledStop, failureReasonInternal, 2_000, 2_010, 2_010, 1),
		},
		{
			desc:    "a start recorded after a later stop failure does not take its place",
			stored:  failure(ScheduledStop, failureReasonInternal, 2_000, 2_010, 2_010, 1),
			attempt: attempt(ScheduledStart, failureReasonSegmentNotFound, 900, 1_990),
			group:   group(waiting),
		},
		{
			desc:     "a stop in the second of the start failure stored takes its place",
			stored:   failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 2_000, 9),
			attempt:  attempt(ScheduledStop, failureReasonInternal, 2_000, 2_000),
			group:    group(waiting),
			expected: failure(ScheduledStop, failureReasonInternal, 2_000, 2_000, 2_000, 1),
		},
		{
			desc:    "a start recorded after the group started is not stored",
			stored:  failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_120),
			group:   group(running),
		},
		{
			desc:    "a start recorded after start_at was edited is not stored",
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_000),
			group:   scheduledGroup(waiting, 5_000, 0, 9_000),
		},
		{
			desc:    "an analysis recorded after start_analysis_at was cleared is not stored",
			attempt: attempt(ScheduledStartAnalysis, failureReasonInternal, 950, 960),
			group:   scheduledGroup(running, 900, 0, 2_000),
		},
		{
			desc:    "an analysis recorded after the group entered analysis is not stored",
			attempt: attempt(ScheduledStartAnalysis, failureReasonInternal, 950, 960),
			group:   group(analysis),
		},
		{
			desc:    "a stop recorded after the group stopped is not stored",
			stored:  failure(ScheduledStop, failureReasonInternal, 2_000, 2_010, 2_010, 1),
			attempt: attempt(ScheduledStop, failureReasonInternal, 2_000, 2_070),
			group:   group(stopped),
		},
		{
			desc:    "a stop recorded after the group was stopped by hand is not stored",
			attempt: attempt(ScheduledStop, failureReasonInternal, 2_000, 2_070),
			group:   group(forceStopped),
		},
		{
			desc:    "a stop recorded after stop_at was edited is not stored",
			attempt: attempt(ScheduledStop, failureReasonInternal, 2_000, 2_070),
			group:   scheduledGroup(running, 900, 0, 9_000),
		},
		{
			desc:     "a start recorded after the group was stopped without starting is counted and stays marked",
			stored:   missed(failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2)),
			attempt:  attempt(ScheduledStart, failureReasonInternal, 900, 1_990),
			group:    group(stopped),
			expected: missed(failure(ScheduledStart, failureReasonInternal, 900, 1_000, 1_990, 3)),
		},
		{
			desc:     "the first start failure of a group, recorded after it was stopped without starting",
			stored:   missed(failure(ScheduledStart, failureReasonInternal, 900, 0, 0, 0)),
			attempt:  attempt(ScheduledStart, failureReasonSegmentNotFound, 900, 1_990),
			group:    group(stopped),
			expected: missed(failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_990, 1_990, 1)),
		},
		{
			desc:    "a start recorded after the group ran and stopped is not stored",
			stored:  failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2),
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_120),
			group:   group(stopped),
		},
		{
			desc:    "a start of a stopped group without anything stored is not stored",
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_120),
			group:   group(stopped),
		},
		{
			desc:    "a stop recorded after the group was stopped without starting leaves the start failure",
			stored:  missed(failure(ScheduledStart, failureReasonSegmentNotFound, 900, 1_000, 1_060, 2)),
			attempt: attempt(ScheduledStop, failureReasonInternal, 2_000, 2_010),
			group:   group(stopped),
		},
		{
			desc:    "a deleted group",
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_000),
			group: func() *featureproto.HoldoutGroup {
				g := group(waiting)
				g.Deleted = true
				return g
			}(),
		},
		{
			desc:  "no attempt",
			group: group(waiting),
		},
		{
			desc:    "no group",
			attempt: attempt(ScheduledStart, failureReasonInternal, 900, 1_000),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			var storedBefore ScheduledTransitionFailure
			if p.stored != nil {
				storedBefore = *p.stored
			}
			actual, ok := RecordScheduledTransitionFailure(p.stored, p.attempt, p.group)
			assert.Equal(t, p.expected != nil, ok)
			assert.Equal(t, p.expected, actual)
			if p.stored != nil {
				assert.Equal(t, storedBefore, *p.stored, "the failure passed in is not changed")
			}
		})
	}
}

func TestMarkScheduledStartMissed(t *testing.T) {
	t.Parallel()
	group := scheduledGroup(featureproto.HoldoutGroup_STOPPED, 900, 0, 2_000)
	mark := &ScheduledTransitionFailure{
		HoldoutGroupID: "hg",
		EnvironmentID:  "env",
		Transition:     ScheduledStart,
		ScheduledAt:    900,
		StartMissed:    true,
	}

	t.Run("the failure of the start is kept and marked", func(t *testing.T) {
		t.Parallel()
		stored := &ScheduledTransitionFailure{
			HoldoutGroupID: "hg",
			EnvironmentID:  "env",
			Transition:     ScheduledStart,
			Reason:         failureReasonSegmentNotFound,
			ScheduledAt:    900,
			FirstFailedAt:  1_000,
			LastFailedAt:   1_600,
			Count:          11,
		}
		expected := *stored
		expected.StartMissed = true
		actual := MarkScheduledStartMissed(stored, group)
		assert.Equal(t, &expected, actual)
		assert.False(t, stored.StartMissed, "the failure passed in is not changed")
		assert.True(t, actual.AppliesTo(group))
	})
	t.Run("nothing stored: the mark alone", func(t *testing.T) {
		t.Parallel()
		actual := MarkScheduledStartMissed(nil, group)
		assert.Equal(t, mark, actual)
		assert.False(t, actual.AppliesTo(group))
	})
	t.Run("a start failure of an earlier start_at gives way to the mark", func(t *testing.T) {
		t.Parallel()
		stored := &ScheduledTransitionFailure{
			HoldoutGroupID: "hg", EnvironmentID: "env", Transition: ScheduledStart,
			ScheduledAt: 800, FirstFailedAt: 810, LastFailedAt: 820, Count: 2,
		}
		assert.Equal(t, mark, MarkScheduledStartMissed(stored, group))
	})
	t.Run("a failure of the stop gives way to the mark", func(t *testing.T) {
		t.Parallel()
		stored := &ScheduledTransitionFailure{
			HoldoutGroupID: "hg", EnvironmentID: "env", Transition: ScheduledStop,
			ScheduledAt: 2_000, FirstFailedAt: 2_010, LastFailedAt: 2_070, Count: 2,
		}
		assert.Equal(t, mark, MarkScheduledStartMissed(stored, group))
	})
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

func TestMissedStartOf(t *testing.T) {
	t.Parallel()
	const startAt = int64(1_000)
	stopped := &featureproto.HoldoutGroup{
		Id:      "hg",
		Status:  featureproto.HoldoutGroup_STOPPED,
		StartAt: startAt,
		StopAt:  2_000,
	}
	withStatus := func(status featureproto.HoldoutGroup_Status) *featureproto.HoldoutGroup {
		return &featureproto.HoldoutGroup{Id: "hg", Status: status, StartAt: startAt, StopAt: 2_000}
	}
	patterns := []struct {
		desc     string
		stored   *ScheduledTransitionFailure
		group    *featureproto.HoldoutGroup
		expected bool
	}{
		{
			desc:     "the row of a stop without a failed start",
			stored:   MarkScheduledStartMissed(nil, stopped),
			group:    stopped,
			expected: true,
		},
		{
			desc: "the failure of the start, kept by the stop",
			stored: MarkScheduledStartMissed(&ScheduledTransitionFailure{
				HoldoutGroupID: "hg",
				Transition:     ScheduledStart,
				ScheduledAt:    startAt,
				FirstFailedAt:  1_100,
				LastFailedAt:   1_900,
				Count:          4,
			}, stopped),
			group:    stopped,
			expected: true,
		},
		{
			desc:   "no row is stored for a group that started",
			stored: nil,
			group:  stopped,
		},
		{
			desc: "a failed start that the stop did not mark",
			stored: &ScheduledTransitionFailure{
				HoldoutGroupID: "hg", Transition: ScheduledStart, ScheduledAt: startAt, Count: 1,
			},
			group: stopped,
		},
		{
			desc: "the failure of a stop",
			stored: &ScheduledTransitionFailure{
				HoldoutGroupID: "hg", Transition: ScheduledStop, ScheduledAt: 2_000, Count: 1, StartMissed: true,
			},
			group: stopped,
		},
		{
			desc: "a row about another start_at",
			stored: &ScheduledTransitionFailure{
				HoldoutGroupID: "hg", Transition: ScheduledStart, ScheduledAt: startAt - 1, StartMissed: true,
			},
			group: stopped,
		},
		{
			desc:   "a group that was stopped by hand",
			stored: MarkScheduledStartMissed(nil, stopped),
			group:  withStatus(featureproto.HoldoutGroup_FORCE_STOPPED),
		},
		{
			desc:   "a group that is still waiting",
			stored: MarkScheduledStartMissed(nil, stopped),
			group:  withStatus(featureproto.HoldoutGroup_WAITING),
		},
		{
			desc:   "no group",
			stored: MarkScheduledStartMissed(nil, stopped),
			group:  nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, p.stored.MissedStartOf(p.group))
		})
	}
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
