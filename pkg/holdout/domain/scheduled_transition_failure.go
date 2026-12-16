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
	// stop_at while it was still WAITING: the start never succeeded. A group
	// stopped that way without a stored failure of its start gets a START
	// row with Count 0, which is no failure and only carries StartMissed, so
	// that a failure of the start that is recorded after the stop is kept.
	StartMissed bool
}

// NewScheduledTransitionFailure describes a failed attempt of a scheduled
// transition of the group. attemptedAt is the time the transition was
// attempted with, which is the time of its request; failedAt is when the
// attempt failed, which is later when the transition waited for a lock or
// copied a segment. ok is false when the transition was not due for the
// group at attemptedAt: the request asked for a transition the schedule does
// not ask for, so its error is not a failure of the schedule.
func NewScheduledTransitionFailure(
	group *featureproto.HoldoutGroup,
	transition ScheduledTransition,
	reason ScheduledTransitionFailureReason,
	attemptedAt, failedAt int64,
) (failure *ScheduledTransitionFailure, ok bool) {
	scheduledAt, due := scheduledTransitionDue(group, transition, attemptedAt)
	if !due {
		return nil, false
	}
	return &ScheduledTransitionFailure{
		HoldoutGroupID: group.GetId(),
		EnvironmentID:  group.GetEnvironmentId(),
		Transition:     transition,
		Reason:         reason,
		ScheduledAt:    scheduledAt,
		FirstFailedAt:  failedAt,
		LastFailedAt:   failedAt,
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
	if f == nil || group == nil || f.Count == 0 {
		return false
	}
	return f.pendingFor(group) || f.MissedStartOf(group)
}

// pendingFor reports whether the group is still in a status the transition
// starts from and still has the time the transition was attempted for.
func (f *ScheduledTransitionFailure) pendingFor(group *featureproto.HoldoutGroup) bool {
	switch f.Transition {
	case ScheduledStart:
		return group.GetStatus() == featureproto.HoldoutGroup_WAITING &&
			group.GetStartAt() == f.ScheduledAt
	case ScheduledStartAnalysis:
		return group.GetStatus() == featureproto.HoldoutGroup_RUNNING &&
			group.GetStartAnalysisAt() == f.ScheduledAt
	case ScheduledStop:
		return IsActive(group.GetStatus()) && group.GetStopAt() == f.ScheduledAt
	}
	return false
}

// MissedStartOf reports whether f is about the start of the group and the
// group was stopped without that start ever succeeding. f is the row stored
// for the group, or nil. Every stop of a WAITING group stores such a row,
// whether a start had failed or not, so the answer does not depend on Count.
func (f *ScheduledTransitionFailure) MissedStartOf(group *featureproto.HoldoutGroup) bool {
	return f != nil &&
		f.Transition == ScheduledStart &&
		f.StartMissed &&
		group.GetStatus() == featureproto.HoldoutGroup_STOPPED &&
		group.GetStartAt() == f.ScheduledAt
}

// RecordScheduledTransitionFailure returns the failure to store when
// attempt, a failed attempt of a scheduled transition, is recorded. stored
// is the failure stored for the group, or nil, and group is the group as it
// is now, which can be later than the group the attempt was made on: the
// failure is written after the transaction of the attempt was rolled back,
// and another transition or an edit of the group can come in between. The
// caller holds the lock on the row of the group, so stored and group do not
// change before the result is written.
//
// ok is false when there is nothing to store:
//   - the group has left the status the transition starts from, or the
//     transition was rescheduled, so the attempt no longer describes it. The
//     one attempt kept past that is a start of a group that was stopped
//     without starting.
//   - a later attempt of another transition is stored already and still
//     describes the group.
//
// An attempt of the transition stored, at the time stored, is counted on top
// of it. Any other attempt takes its place.
func RecordScheduledTransitionFailure(
	stored, attempt *ScheduledTransitionFailure,
	group *featureproto.HoldoutGroup,
) (failure *ScheduledTransitionFailure, ok bool) {
	if attempt == nil || group == nil || group.GetDeleted() {
		return nil, false
	}
	repeats := stored != nil &&
		stored.Transition == attempt.Transition &&
		stored.ScheduledAt == attempt.ScheduledAt
	describesGroup := attempt.pendingFor(group) || (repeats && stored.MissedStartOf(group))
	if !describesGroup {
		return nil, false
	}
	if repeats {
		return stored.repeatedBy(attempt), true
	}
	if stored != nil && stored.pendingFor(group) && stored.LastFailedAt > attempt.LastFailedAt {
		return nil, false
	}
	return attempt, true
}

// repeatedBy is f after one more failed attempt of its transition at its
// ScheduledAt. The attempts are not always recorded in the order they were
// made in, so the times are compared.
func (f *ScheduledTransitionFailure) repeatedBy(attempt *ScheduledTransitionFailure) *ScheduledTransitionFailure {
	next := *f
	next.Count++
	if f.Count == 0 || attempt.FirstFailedAt < f.FirstFailedAt {
		next.FirstFailedAt = attempt.FirstFailedAt
	}
	if f.Count == 0 || attempt.LastFailedAt >= f.LastFailedAt {
		next.LastFailedAt = attempt.LastFailedAt
		next.Reason = attempt.Reason
	}
	return &next
}

// MarkScheduledStartMissed returns the failure to store when the group is
// stopped without having started. stored is the failure stored for the
// group, or nil. A stored failure of the start the group has now is kept
// and gets StartMissed. Anything else stored is about a transition the stop
// makes obsolete, and a START row with Count 0 takes its place.
func MarkScheduledStartMissed(
	stored *ScheduledTransitionFailure,
	group *featureproto.HoldoutGroup,
) *ScheduledTransitionFailure {
	if stored != nil && stored.Transition == ScheduledStart && stored.ScheduledAt == group.GetStartAt() {
		next := *stored
		next.StartMissed = true
		return &next
	}
	return &ScheduledTransitionFailure{
		HoldoutGroupID: group.GetId(),
		EnvironmentID:  group.GetEnvironmentId(),
		Transition:     ScheduledStart,
		ScheduledAt:    group.GetStartAt(),
		StartMissed:    true,
	}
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
