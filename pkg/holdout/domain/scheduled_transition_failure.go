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
	"time"

	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

type (
	ScheduledTransition              = featureproto.HoldoutGroupScheduledTransitionFailure_Transition
	ScheduledTransitionFailureReason = featureproto.HoldoutGroupScheduledTransitionFailure_FailureReason
)

const (
	// NoScheduledTransition is the transition of a request that is not in
	// SCHEDULED mode.
	NoScheduledTransition  = featureproto.HoldoutGroupScheduledTransitionFailure_TRANSITION_UNSPECIFIED
	ScheduledStart         = featureproto.HoldoutGroupScheduledTransitionFailure_START
	ScheduledStartAnalysis = featureproto.HoldoutGroupScheduledTransitionFailure_START_ANALYSIS
	ScheduledStop          = featureproto.HoldoutGroupScheduledTransitionFailure_STOP
)

// ScheduledTransitionFailure is the stored last failed scheduled transition
// of a holdout group. A group has at most one.
type ScheduledTransitionFailure struct {
	HoldoutGroupID string
	EnvironmentID  string
	Transition     ScheduledTransition
	// Reason is why the last attempt failed.
	Reason ScheduledTransitionFailureReason
	// ScheduledAt is the start_at, start_analysis_at or stop_at the group had
	// when the transition failed: the time the transition was due at.
	ScheduledAt int64
	// FirstFailedAt and Count cover the attempts of this transition at this
	// ScheduledAt. A failure of another transition, or of the same one after
	// it was rescheduled, starts them again.
	FirstFailedAt int64
	LastFailedAt  int64
	Count         int32
	// StartMissed is set on a START failure when the group was stopped at
	// stop_at while it was still WAITING: the start never succeeded.
	StartMissed bool
}

// NewScheduledTransitionFailure describes a failed attempt, at now, of a
// scheduled transition of the group. ok is false when the transition was not
// due for the group at now: the request asked for a transition the schedule
// does not ask for, so its error is not a failure of the schedule.
func NewScheduledTransitionFailure(
	group *featureproto.HoldoutGroup,
	transition ScheduledTransition,
	reason ScheduledTransitionFailureReason,
	now int64,
) (failure *ScheduledTransitionFailure, ok bool) {
	scheduledAt, due := scheduledTransitionDue(group, transition, now)
	if !due {
		return nil, false
	}
	return &ScheduledTransitionFailure{
		HoldoutGroupID: group.GetId(),
		EnvironmentID:  group.GetEnvironmentId(),
		Transition:     transition,
		Reason:         reason,
		ScheduledAt:    scheduledAt,
		FirstFailedAt:  now,
		LastFailedAt:   now,
		Count:          1,
	}, true
}

// scheduledTransitionDue reports whether the scheduled transition is due for
// the group at now, and the time it is scheduled for.
func scheduledTransitionDue(
	group *featureproto.HoldoutGroup,
	transition ScheduledTransition,
	now int64,
) (scheduledAt int64, due bool) {
	if group == nil || group.GetDeleted() || group.GetArchived() {
		return 0, false
	}
	at := time.Unix(now, 0)
	switch transition {
	case ScheduledStart:
		return group.GetStartAt(), DueForScheduledStart(group, at)
	case ScheduledStartAnalysis:
		return group.GetStartAnalysisAt(), DueForScheduledAnalysis(group, at)
	case ScheduledStop:
		return group.GetStopAt(), DueForScheduledStop(group, at)
	}
	return 0, false
}

// AppliesTo reports whether the failure is the last scheduled-transition
// failure of the group as it is now. The stored row is never deleted, so this
// is what clears a failure: the row stops applying when the group leaves the
// status the transition starts from, which a success of the transition in
// either mode does, and when the time the transition is scheduled for is
// edited. Other edits of the group leave it in place.
//
// A START failure also applies to the STOPPED group whose start it was, when
// that group was stopped without ever starting. There it tells why the group
// never ran.
func (f *ScheduledTransitionFailure) AppliesTo(group *featureproto.HoldoutGroup) bool {
	if f == nil || group == nil {
		return false
	}
	switch f.Transition {
	case ScheduledStart:
		if group.GetStartAt() != f.ScheduledAt {
			return false
		}
		if group.GetStatus() == featureproto.HoldoutGroup_STOPPED {
			return f.StartMissed
		}
		return group.GetStatus() == featureproto.HoldoutGroup_WAITING
	case ScheduledStartAnalysis:
		return group.GetStatus() == featureproto.HoldoutGroup_RUNNING &&
			group.GetStartAnalysisAt() == f.ScheduledAt
	case ScheduledStop:
		return IsActive(group.GetStatus()) && group.GetStopAt() == f.ScheduledAt
	}
	return false
}

// Proto is the failure as the web API returns it.
func (f *ScheduledTransitionFailure) Proto() *featureproto.HoldoutGroupScheduledTransitionFailure {
	return &featureproto.HoldoutGroupScheduledTransitionFailure{
		Transition:    f.Transition,
		Reason:        f.Reason,
		FirstFailedAt: f.FirstFailedAt,
		LastFailedAt:  f.LastFailedAt,
		Count:         f.Count,
	}
}

// MissesScheduledStart reports the stop of a group that never started: the
// scheduled stop of a WAITING group whose whole window has passed.
func MissesScheduledStart(previous, current *featureproto.HoldoutGroup) bool {
	return previous.GetStatus() == featureproto.HoldoutGroup_WAITING &&
		current.GetStatus() == featureproto.HoldoutGroup_STOPPED
}

// ReasonOfScheduledTransitionFailure maps the error of a failed transition
// to the reason stored for it. The reason is a fixed set of codes: the error
// text names other groups and segments and can carry database errors, so it
// is never stored. An error that is none of the known ones is INTERNAL.
func ReasonOfScheduledTransitionFailure(err error) ScheduledTransitionFailureReason {
	switch {
	case errors.Is(err, ErrSegmentNotFound):
		return featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND
	case errors.Is(err, ErrSegmentUploading):
		return featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_UPLOADING
	}
	var bktErr *pkgErr.BktError
	if errors.As(err, &bktErr) {
		switch bktErr.MessageKey() {
		case segmentTooLargeMessageKey:
			return featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_TOO_LARGE
		case servingGroupExistsMessageKey:
			return featureproto.HoldoutGroupScheduledTransitionFailure_SERVING_GROUP_EXISTS
		case periodOverlapMessageKey:
			return featureproto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return featureproto.HoldoutGroupScheduledTransitionFailure_TIMED_OUT
	}
	return featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL
}
