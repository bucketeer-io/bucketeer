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

package processor

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	ftdomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

// goalHoldoutGroups gives the linker of goal events the holdout groups of
// one environment, for one experiments list.
//
// It reads nothing until a goal event needs a group, and reads each source
// at most once:
//   - the measured groups, when a goal event matches an internal experiment
//     or finds no evaluation for the experiment of a flag. They are read only
//     when the experiments list has an internal experiment.
//   - the serving snapshot, when a goal event finds no evaluation for the
//     experiment of a flag and no measured group is serving. It is the only
//     source that has a group without goals.
//
// A goal event that is linked to the experiments of flags, or that matches no
// experiment, reads neither.
type goalHoldoutGroups struct {
	w             *goalEvtWriter
	environmentID string
	experiments   []*exproto.Experiment

	measuredRead bool
	measured     []*measuredHoldoutGroup
	servingRead  bool
	serving      *ftproto.HoldoutGroup
	// segmentMembers holds the memberships of SEGMENT groups read so far.
	segmentMembers map[holdoutSegmentMember]bool
}

type holdoutSegmentMember struct {
	groupID string
	userID  string
}

func (w *goalEvtWriter) newGoalHoldoutGroups(
	environmentID string,
	experiments []*exproto.Experiment,
) *goalHoldoutGroups {
	return &goalHoldoutGroups{
		w:              w,
		environmentID:  environmentID,
		experiments:    experiments,
		segmentMembers: make(map[holdoutSegmentMember]bool),
	}
}

// measuredGroups returns the measured groups that own an internal experiment
// of the experiments list. When they cannot be read it returns none, and
// the caller treats what it wanted to know about a group as unknown.
func (h *goalHoldoutGroups) measuredGroups(ctx context.Context) []*measuredHoldoutGroup {
	if h.measuredRead {
		return h.measured
	}
	h.measuredRead = true
	measured, err := h.w.holdoutGroupsReader.measuredGroups(ctx, h.environmentID, h.experiments)
	if err != nil {
		h.w.logger.Error("Failed to list the measured holdout groups for goal events",
			zap.Error(err),
			zap.String("environmentId", h.environmentID),
		)
		subscriberHandledCounter.WithLabelValues(h.w.subscriberType, codeFailedToListMeasuredHoldoutGroups).Inc()
		return nil
	}
	h.measured = measured
	return h.measured
}

// servingGroup returns the group of the serving snapshot, or nil when no
// group is serving or the snapshot cannot be read. The snapshot is read from
// the cache only: a missing entry is not filled from the storage.
func (h *goalHoldoutGroups) servingGroup() *ftproto.HoldoutGroup {
	if h.servingRead {
		return h.serving
	}
	h.servingRead = true
	snapshot, err := h.w.servingHoldoutCache.Get(h.environmentID)
	if err != nil {
		if !errors.Is(err, cache.ErrNotFound) {
			h.w.logger.Warn("Failed to read the serving holdout group for goal events",
				zap.Error(err),
				zap.String("environmentId", h.environmentID),
			)
			subscriberHandledCounter.WithLabelValues(h.w.subscriberType, codeFailedToGetServingHoldoutGroup).Inc()
		}
		return nil
	}
	h.serving = evaluation.ServingHoldout(snapshot)
	return h.serving
}

// isNeverMeasured reports whether the user can have no derived evaluation
// row of the group, so a goal event of the user is not linked to the
// internal experiments of the group and is not retried for them:
//   - the event has no user ID, or
//   - the group assigns by hash and the user is in neither the holdout range
//     nor the comparison range. That is decided from the group and the user
//     ID alone.
//
// The hash of a group is set when the group is created and is not changed,
// and an evaluation gives the HOLDOUT reason of a HASH group only to a user
// in its holdout range. A user outside both ranges therefore gets neither
// the row derived from that reason nor the row of the comparison range.
//
// Every user of a SEGMENT group is in one of the two variations. When the
// group cannot be read the answer is false: the evaluation is looked up and
// a missing one is retried.
func (h *goalHoldoutGroups) isNeverMeasured(ctx context.Context, groupID, userID string) bool {
	if userID == "" {
		return true
	}
	for _, m := range h.measuredGroups(ctx) {
		if m.group.Id != groupID {
			continue
		}
		if m.group.AssignmentType != ftproto.HoldoutGroup_HASH {
			return false
		}
		return !evaluation.IsHeldOut(m.group, &userproto.User{Id: userID}, nil) &&
			!evaluation.IsInHoldoutComparisonRange(m.group, userID)
	}
	return false
}

// isHeldOutOfFlag reports whether one holdout group held the user out of the
// flag from the time from up to timestamp, the time of the goal event. from
// is the start of the window the evaluation of the user is looked up in. The
// experiment of the flag then has no evaluation of the user to wait for: an
// evaluation event with the HOLDOUT reason is not written for it, and the
// user got no other evaluation in that time. All three must be known for
// the whole of that time:
//   - a group was serving,
//   - the flag was a target of that group, and
//   - the user was a member of that group.
//
// Holding at timestamp is not enough. A user who was evaluated in the window
// before the group held the user out has an evaluation, and the goal event
// can be processed before that evaluation is written.
//
// It returns false when one of them does not hold or cannot be told, and
// the caller keeps retrying the goal event.
func (h *goalHoldoutGroups) isHeldOutOfFlag(
	ctx context.Context,
	featureID, userID string,
	from, timestamp int64,
) bool {
	if userID == "" {
		return false
	}
	measuredIsServing := false
	for _, m := range h.measuredGroups(ctx) {
		if holdoutdomain.IsServing(m.group.Status) {
			measuredIsServing = true
		}
		servingSince := measuredGroupServingSince(m)
		if timestamp < servingSince || timestamp >= holdoutdomain.InternalExperimentStopAt(m.group) {
			continue
		}
		return from >= servingSince &&
			isHoldoutTargetDuring(m.group, featureID, from, timestamp) &&
			h.isMember(ctx, m.group, userID)
	}
	// One group serves at a time, so the serving snapshot has nothing to
	// add when a measured group is serving.
	if measuredIsServing {
		return false
	}
	group := h.servingGroup()
	if group == nil {
		return false
	}
	// The snapshot is the group as its last change left it: serving, with
	// the targets it has now. That is known to hold from updated_at on. A
	// scheduled start does not record when the group began to serve, and a
	// removed target is not in the snapshot, so an earlier time is left
	// undecided.
	if from < group.UpdatedAt || timestamp >= group.StopAt {
		return false
	}
	return isHoldoutTargetDuring(group, featureID, from, timestamp) && h.isMember(ctx, group, userID)
}

// isHoldoutTargetDuring reports whether the flag was a target of the group
// from the time from up to the time to, without a gap: one target row was
// added at or before from, and is not removed, or was removed after to. A
// flag that was removed and added again in between has two rows, and
// neither covers the time.
func isHoldoutTargetDuring(group *ftproto.HoldoutGroup, featureID string, from, to int64) bool {
	for _, f := range group.Features {
		if f.FeatureId != featureID || f.AddedAt > from {
			continue
		}
		if f.RemovedAt == 0 || to < f.RemovedAt {
			return true
		}
	}
	return false
}

// measuredGroupServingSince returns a time from which the group is known to
// have been serving. An internal experiment is created in the transaction of
// a change of a serving group, so the group was serving when its first
// internal experiment was created. start_at is not used alone: a scheduled
// start happens when the batch job runs, which is after start_at, and the
// users are served normally until then.
func measuredGroupServingSince(m *measuredHoldoutGroup) int64 {
	var createdAt int64
	for i, e := range m.experiments {
		if i == 0 || e.CreatedAt < createdAt {
			createdAt = e.CreatedAt
		}
	}
	return max(m.group.StartAt, createdAt)
}

// isMember reports whether the group holds the user out. A membership that
// cannot be read is reported as false and is not remembered.
func (h *goalHoldoutGroups) isMember(ctx context.Context, group *ftproto.HoldoutGroup, userID string) bool {
	switch group.AssignmentType {
	case ftproto.HoldoutGroup_HASH:
		return evaluation.IsHeldOut(group, &userproto.User{Id: userID}, nil)
	case ftproto.HoldoutGroup_SEGMENT:
		key := holdoutSegmentMember{groupID: group.Id, userID: userID}
		if member, ok := h.segmentMembers[key]; ok {
			return member
		}
		member, err := h.readSegmentMember(ctx, group, userID)
		if err != nil {
			h.w.logger.Error("Failed to read the holdout membership of a user for a goal event",
				zap.Error(err),
				zap.String("environmentId", h.environmentID),
				zap.String("holdoutGroupId", group.Id),
			)
			subscriberHandledCounter.WithLabelValues(h.w.subscriberType, codeFailedToGetHoldoutMembership).Inc()
			return false
		}
		h.segmentMembers[key] = member
		return member
	}
	return false
}

// readSegmentMember reads whether the segment of a SEGMENT group included
// the user while the group served.
//
// While the group serves, the segment cannot be changed, so the users of the
// segment are the members; a group that started before the snapshot was
// written has no other record. After the stop the segment can be changed,
// and the members are the snapshot taken at the start. A group whose
// snapshot has been deleted, or that never had one, has no member there.
//
// The group that is passed is from a cache and can be older than a stop, so
// a user who is found in the segment is a member only when the group, read
// from the storage after that, still serves: the segment can be changed
// only after the stop is stored, so it was not changed before it was read.
// Otherwise the snapshot answers. A user who is not found in the segment is
// not checked that way: the goal event is retried.
func (h *goalHoldoutGroups) readSegmentMember(
	ctx context.Context,
	group *ftproto.HoldoutGroup,
	userID string,
) (bool, error) {
	if !holdoutdomain.IsServing(group.Status) {
		return h.w.holdoutStorage.IsInSegmentUserSnapshot(ctx, group.Id, h.environmentID, userID)
	}
	segmentUser, err := h.w.segmentUserStorage.GetSegmentUser(
		ctx,
		ftdomain.SegmentUserID(group.SegmentId, userID, ftproto.SegmentUser_INCLUDED),
		h.environmentID,
	)
	if err != nil {
		if errors.Is(err, v2fs.ErrSegmentUserNotFound) {
			return false, nil
		}
		return false, err
	}
	// Evaluation compares user IDs byte for byte. The lookup is by a key
	// that MySQL compares without case, so the user ID is compared here.
	included := !segmentUser.Deleted &&
		segmentUser.State == ftproto.SegmentUser_INCLUDED &&
		segmentUser.SegmentId == group.SegmentId &&
		segmentUser.UserId == userID
	if !included {
		return false, nil
	}
	current, err := h.w.holdoutStorage.GetHoldoutGroup(ctx, group.Id, h.environmentID)
	if err != nil {
		if errors.Is(err, v2hs.ErrHoldoutGroupNotFound) {
			return false, nil
		}
		return false, err
	}
	if holdoutdomain.IsServing(current.Status) {
		return true, nil
	}
	return h.w.holdoutStorage.IsInSegmentUserSnapshot(ctx, group.Id, h.environmentID, userID)
}

// holdoutGoalRowID is the ID of the goal_event row written for a holdout
// group. It differs from the ID of the event, which is the ID of the row
// written for the experiment of a flag, so both rows of one goal event are
// kept where the ID is a key. It is the same on every delivery of the event.
func holdoutGoalRowID(eventID, groupID string) string {
	return fmt.Sprintf("%s:%s", eventID, groupID)
}
