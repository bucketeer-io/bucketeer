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

package api

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func (s *FeatureService) CreateHoldoutGroup(
	ctx context.Context,
	req *featureproto.CreateHoldoutGroupRequest,
) (*featureproto.CreateHoldoutGroupResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireEnvironment(req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	if err := holdoutdomain.RejectClientAssignment(req.BucketStart, req.SamplingSeed); err != nil {
		return nil, holdoutStatus(err)
	}
	if err := s.validateGoalIDs(ctx, req.EnvironmentId, req.GoalIds); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	var group *holdoutdomain.HoldoutGroup
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		active, err := s.holdoutStorage.ListActiveGroups(txCtx, req.EnvironmentId)
		if err != nil {
			return err
		}
		if conflict, ok := holdoutdomain.OverlappingGroup(req.StartAt, req.StopAt, "", active); ok {
			return holdoutdomain.NewPeriodOverlapError(conflict)
		}
		segmentID := req.SegmentId
		if req.AssignmentType == featureproto.HoldoutGroup_SEGMENT {
			segment, err := s.ensureSegmentExists(txCtx, req.SegmentId, req.EnvironmentId)
			if err != nil {
				return err
			}
			segmentID = segment.Id
			if serving, ok := holdoutdomain.ServingGroupForSegment(segmentID, active); ok {
				return holdoutdomain.NewSegmentLockedError(segmentID, serving)
			}
			// The segment can still grow while the group is WAITING, so the
			// start checks the limit again.
			if err := s.ensureSegmentWithinLimit(txCtx, segmentID, req.EnvironmentId); err != nil {
				return err
			}
		}
		var seed string
		if req.AssignmentType == featureproto.HoldoutGroup_HASH {
			seed, err = s.holdoutStorage.GetEnvironmentSamplingSeed(txCtx, req.EnvironmentId)
			if err != nil {
				return err
			}
		}
		group, err = holdoutdomain.NewHoldoutGroup(holdoutdomain.CreateParams{
			EnvironmentID:   req.EnvironmentId,
			Name:            req.Name,
			Description:     req.Description,
			AssignmentType:  req.AssignmentType,
			Percentage:      req.Percentage,
			SegmentID:       segmentID,
			StartAt:         req.StartAt,
			StopAt:          req.StopAt,
			StartAnalysisAt: req.StartAnalysisAt,
			GoalIDs:         req.GoalIds,
			CreatedBy:       editor.Email,
			Now:             now,
			ExistingSeed:    seed,
		})
		if err != nil {
			return err
		}
		event, err = newHoldoutEvent(
			editor,
			req.EnvironmentId,
			group.Id,
			eventproto.Event_HOLDOUT_GROUP_CREATED,
			&eventproto.HoldoutGroupCreatedEvent{
				Id:              group.Id,
				Name:            group.Name,
				AssignmentType:  group.AssignmentType,
				Percentage:      group.Percentage,
				SegmentId:       group.SegmentId,
				StartAt:         group.StartAt,
				StopAt:          group.StopAt,
				StartAnalysisAt: group.StartAnalysisAt,
				GoalIds:         group.GoalIds,
			},
			group.HoldoutGroup,
			nil,
		)
		if err != nil {
			return err
		}
		return s.holdoutStorage.CreateHoldoutGroup(txCtx, group)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to create holdout group", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutEvents(ctx, []*eventproto.Event{event}); err != nil {
		return nil, err
	}
	return &featureproto.CreateHoldoutGroupResponse{HoldoutGroup: group.HoldoutGroup}, nil
}

func (s *FeatureService) GetHoldoutGroup(
	ctx context.Context,
	req *featureproto.GetHoldoutGroupRequest,
) (*featureproto.GetHoldoutGroupResponse, error) {
	if _, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER, req.EnvironmentId,
	); err != nil {
		return nil, err
	}
	if err := requireHoldoutID(req.Id, req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	group, err := s.loadHoldoutGroup(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to get holdout group", req.EnvironmentId, err)
	}
	if err := s.attachScheduledTransitionFailures(
		ctx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{group},
	); err != nil {
		return nil, s.holdoutError(ctx, "Failed to get holdout group", req.EnvironmentId, err)
	}
	return &featureproto.GetHoldoutGroupResponse{HoldoutGroup: group.HoldoutGroup}, nil
}

func (s *FeatureService) ListHoldoutGroups(
	ctx context.Context,
	req *featureproto.ListHoldoutGroupsRequest,
) (*featureproto.ListHoldoutGroupsResponse, error) {
	if _, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER, req.EnvironmentId,
	); err != nil {
		return nil, err
	}
	if err := requireEnvironment(req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	if req.PageSize > maxPageSizePerRequest {
		return nil, statusExceededMaxPageSizePerRequest.Err()
	}
	groups, next, total, err := s.holdoutStorage.ListHoldoutGroups(ctx, v2hs.ListHoldoutGroupsParams{
		EnvironmentID:  req.EnvironmentId,
		Archived:       optionalBool(req.Archived),
		Statuses:       req.Statuses,
		SearchKeyword:  req.SearchKeyword,
		OrderBy:        req.OrderBy,
		OrderDirection: req.OrderDirection,
		PageSize:       int(req.PageSize),
		Cursor:         req.Cursor,
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to list holdout groups", req.EnvironmentId, err)
	}
	if err := s.attachCurrentFeatures(ctx, req.EnvironmentId, groups); err != nil {
		return nil, s.holdoutError(ctx, "Failed to list holdout group features", req.EnvironmentId, err)
	}
	if err := s.attachScheduledTransitionFailures(ctx, req.EnvironmentId, groups); err != nil {
		return nil, s.holdoutError(ctx, "Failed to list holdout groups", req.EnvironmentId, err)
	}
	out := make([]*featureproto.HoldoutGroup, 0, len(groups))
	for _, group := range groups {
		out = append(out, group.HoldoutGroup)
	}
	return &featureproto.ListHoldoutGroupsResponse{
		HoldoutGroups: out,
		Cursor:        strconv.Itoa(next),
		TotalCount:    total,
	}, nil
}

func (s *FeatureService) UpdateHoldoutGroup(
	ctx context.Context,
	req *featureproto.UpdateHoldoutGroupRequest,
) (*featureproto.UpdateHoldoutGroupResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireHoldoutID(req.Id, req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	goalIDs := []string(nil)
	goalIDsSet := req.GoalIds != nil
	if goalIDsSet {
		goalIDs = req.GoalIds.Values
		if err := s.validateGoalIDs(ctx, req.EnvironmentId, goalIDs); err != nil {
			return nil, err
		}
	}
	now := time.Now().Unix()
	var updated *holdoutdomain.HoldoutGroup
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		current, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		previous := current.Clone()
		scheduleChanged := req.StartAt != nil || req.StopAt != nil || req.StartAnalysisAt != nil
		if err := current.Update(holdoutdomain.UpdateParams{
			Name:            req.Name,
			Description:     req.Description,
			StartAt:         req.StartAt,
			StopAt:          req.StopAt,
			StartAnalysisAt: req.StartAnalysisAt,
			GoalIDsSet:      goalIDsSet,
			GoalIDs:         goalIDs,
			UpdatedBy:       editor.Email,
			Now:             now,
		}); err != nil {
			return err
		}
		if scheduleChanged {
			active, err := s.holdoutStorage.ListActiveGroups(txCtx, req.EnvironmentId)
			if err != nil {
				return err
			}
			if conflict, ok := holdoutdomain.OverlappingGroup(
				current.StartAt, current.StopAt, current.Id, active,
			); ok {
				return holdoutdomain.NewPeriodOverlapError(conflict)
			}
		}
		if err := s.syncHoldoutExperiments(txCtx, current, previous.Status, now); err != nil {
			return err
		}
		event, err = newHoldoutEvent(
			editor,
			req.EnvironmentId,
			current.Id,
			eventproto.Event_HOLDOUT_GROUP_UPDATED,
			&eventproto.HoldoutGroupUpdatedEvent{Id: current.Id},
			current.HoldoutGroup,
			previous.HoldoutGroup,
		)
		if err != nil {
			return err
		}
		updated = current
		return s.holdoutStorage.UpdateHoldoutGroup(txCtx, current)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to update holdout group", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutEvents(ctx, []*eventproto.Event{event}); err != nil {
		return nil, err
	}
	if err := s.attachCurrentFeatures(ctx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{updated}); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group features", req.EnvironmentId, err)
	}
	if err := s.attachScheduledTransitionFailures(
		ctx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{updated},
	); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group", req.EnvironmentId, err)
	}
	return &featureproto.UpdateHoldoutGroupResponse{HoldoutGroup: updated.HoldoutGroup}, nil
}

func (s *FeatureService) StartHoldoutGroup(
	ctx context.Context,
	req *featureproto.StartHoldoutGroupRequest,
) (*featureproto.StartHoldoutGroupResponse, error) {
	scheduled := holdoutdomain.NoScheduledTransition
	if req.Mode == featureproto.StartHoldoutGroupRequest_SCHEDULED {
		scheduled = holdoutdomain.ScheduledStart
	}
	group, err := s.transitionHoldout(ctx, req.Id, req.EnvironmentId, scheduled, func(
		group *holdoutdomain.HoldoutGroup, now int64, active []holdoutdomain.GroupSnapshot,
	) error {
		var err error
		if req.Mode == featureproto.StartHoldoutGroupRequest_SCHEDULED {
			err = group.StartScheduled(now)
		} else {
			err = group.Start(now)
		}
		if err != nil {
			return err
		}
		if serving, ok := holdoutdomain.OtherServingGroup(group.Id, active); ok {
			return holdoutdomain.NewServingGroupExistsError(serving)
		}
		if conflict, ok := holdoutdomain.OverlappingGroup(group.StartAt, group.StopAt, group.Id, active); ok {
			return holdoutdomain.NewPeriodOverlapError(conflict)
		}
		return nil
	}, eventproto.Event_HOLDOUT_GROUP_STARTED, func(group *holdoutdomain.HoldoutGroup) proto.Message {
		return &eventproto.HoldoutGroupStartedEvent{Id: group.Id}
	})
	if err != nil {
		return nil, err
	}
	return &featureproto.StartHoldoutGroupResponse{HoldoutGroup: group}, nil
}

func (s *FeatureService) StartHoldoutGroupAnalysis(
	ctx context.Context,
	req *featureproto.StartHoldoutGroupAnalysisRequest,
) (*featureproto.StartHoldoutGroupAnalysisResponse, error) {
	scheduled := holdoutdomain.NoScheduledTransition
	if req.Mode == featureproto.StartHoldoutGroupAnalysisRequest_SCHEDULED {
		scheduled = holdoutdomain.ScheduledStartAnalysis
	}
	group, err := s.transitionHoldout(ctx, req.Id, req.EnvironmentId, scheduled, func(
		group *holdoutdomain.HoldoutGroup, now int64, _ []holdoutdomain.GroupSnapshot,
	) error {
		if req.Mode == featureproto.StartHoldoutGroupAnalysisRequest_SCHEDULED {
			return group.StartAnalysisScheduled(now)
		}
		return group.StartAnalysis(now)
	}, eventproto.Event_HOLDOUT_GROUP_ANALYSIS_STARTED, func(group *holdoutdomain.HoldoutGroup) proto.Message {
		return &eventproto.HoldoutGroupAnalysisStartedEvent{Id: group.Id}
	})
	if err != nil {
		return nil, err
	}
	return &featureproto.StartHoldoutGroupAnalysisResponse{HoldoutGroup: group}, nil
}

func (s *FeatureService) StopHoldoutGroup(
	ctx context.Context,
	req *featureproto.StopHoldoutGroupRequest,
) (*featureproto.StopHoldoutGroupResponse, error) {
	scheduled := holdoutdomain.NoScheduledTransition
	if req.Mode == featureproto.StopHoldoutGroupRequest_SCHEDULED {
		scheduled = holdoutdomain.ScheduledStop
	}
	group, err := s.transitionHoldout(ctx, req.Id, req.EnvironmentId, scheduled, func(
		group *holdoutdomain.HoldoutGroup, now int64, _ []holdoutdomain.GroupSnapshot,
	) error {
		if req.Mode == featureproto.StopHoldoutGroupRequest_SCHEDULED {
			return group.FinishScheduled(now)
		}
		return group.StopManual(now)
	}, eventproto.Event_HOLDOUT_GROUP_STOPPED, func(group *holdoutdomain.HoldoutGroup) proto.Message {
		return &eventproto.HoldoutGroupStoppedEvent{Id: group.Id, Status: group.Status}
	})
	if err != nil {
		return nil, err
	}
	return &featureproto.StopHoldoutGroupResponse{HoldoutGroup: group}, nil
}

func (s *FeatureService) ArchiveHoldoutGroup(
	ctx context.Context,
	req *featureproto.ArchiveHoldoutGroupRequest,
) (*featureproto.ArchiveHoldoutGroupResponse, error) {
	group, err := s.transitionHoldout(ctx, req.Id, req.EnvironmentId, holdoutdomain.NoScheduledTransition, func(
		group *holdoutdomain.HoldoutGroup, now int64, _ []holdoutdomain.GroupSnapshot,
	) error {
		return group.Archive(now)
	}, eventproto.Event_HOLDOUT_GROUP_ARCHIVED, func(group *holdoutdomain.HoldoutGroup) proto.Message {
		return &eventproto.HoldoutGroupArchivedEvent{Id: group.Id}
	})
	if err != nil {
		return nil, err
	}
	return &featureproto.ArchiveHoldoutGroupResponse{HoldoutGroup: group}, nil
}

func (s *FeatureService) DeleteHoldoutGroup(
	ctx context.Context,
	req *featureproto.DeleteHoldoutGroupRequest,
) (*featureproto.DeleteHoldoutGroupResponse, error) {
	_, err := s.transitionHoldout(ctx, req.Id, req.EnvironmentId, holdoutdomain.NoScheduledTransition, func(
		group *holdoutdomain.HoldoutGroup, now int64, _ []holdoutdomain.GroupSnapshot,
	) error {
		return group.Delete(now)
	}, eventproto.Event_HOLDOUT_GROUP_DELETED, func(group *holdoutdomain.HoldoutGroup) proto.Message {
		return &eventproto.HoldoutGroupDeletedEvent{Id: group.Id}
	})
	if err != nil {
		return nil, err
	}
	return &featureproto.DeleteHoldoutGroupResponse{}, nil
}

func (s *FeatureService) AddHoldoutGroupFeatures(
	ctx context.Context,
	req *featureproto.AddHoldoutGroupFeaturesRequest,
) (*featureproto.AddHoldoutGroupFeaturesResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireHoldoutID(req.Id, req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	if err := holdoutdomain.ValidateFeatureInputs(req.Features); err != nil {
		return nil, holdoutStatus(err)
	}
	now := time.Now().Unix()
	var updated *holdoutdomain.HoldoutGroup
	var events []*eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		group, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if err := group.CanAddFeatures(); err != nil {
			return err
		}
		// Flag rows are locked in a fixed order so two enrollments that share
		// flags cannot deadlock on each other. Flag writers lock only their
		// own row and never the environment, so the order environment → flag
		// is acyclic.
		inputs := sortedHoldoutFeatureInputs(req.Features)
		created := make([]*holdoutdomain.HoldoutGroupFeature, 0, len(inputs))
		features := make([]*featureproto.Feature, 0, len(inputs))
		for _, input := range inputs {
			row, feature, err := s.prepareHoldoutFeature(txCtx, group, input, now)
			if err != nil {
				return err
			}
			created = append(created, row)
			features = append(features, feature)
		}
		// Load the current targets before applying the change so the audit
		// snapshots show the membership before and after.
		if err := s.attachCurrentFeatures(txCtx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{group}); err != nil {
			return err
		}
		previous := group.Clone()
		for _, row := range created {
			group.Features = append(group.Features, row.HoldoutGroupFeature)
		}
		group.Touch(editor.Email, now)
		for i, input := range inputs {
			groupEvent, err := newHoldoutEvent(
				editor, req.EnvironmentId, group.Id, eventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
				&eventproto.HoldoutGroupFeatureAddedEvent{
					Id: group.Id, FeatureId: input.FeatureId, HoldoutVariationId: input.HoldoutVariationId,
				},
				group.HoldoutGroup, previous.HoldoutGroup,
			)
			if err != nil {
				return err
			}
			featureEvent, err := newFeatureHoldoutEvent(
				editor, req.EnvironmentId, input.FeatureId, eventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
				&eventproto.HoldoutGroupFeatureAddedEvent{
					Id: group.Id, FeatureId: input.FeatureId, HoldoutVariationId: input.HoldoutVariationId,
				},
				features[i],
			)
			if err != nil {
				return err
			}
			events = append(events, groupEvent, featureEvent)
		}
		if err := s.holdoutStorage.CreateHoldoutGroupFeatures(txCtx, created); err != nil {
			return err
		}
		// A target is not an entry of the coverage report, so the dismissal
		// of an added flag goes with it. If the flag is removed later, it
		// comes back to the report as an open entry.
		addedIDs := make([]string, 0, len(created))
		for _, row := range created {
			addedIDs = append(addedIDs, row.FeatureId)
		}
		if err := s.holdoutStorage.DeleteCoverageDismissals(txCtx, req.EnvironmentId, group.Id, addedIDs); err != nil {
			return err
		}
		updated = group
		return s.holdoutStorage.UpdateHoldoutGroup(txCtx, group)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to add holdout group features", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutEvents(ctx, events); err != nil {
		return nil, err
	}
	if err := s.attachScheduledTransitionFailures(
		ctx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{updated},
	); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group", req.EnvironmentId, err)
	}
	return &featureproto.AddHoldoutGroupFeaturesResponse{HoldoutGroup: updated.HoldoutGroup}, nil
}

func (s *FeatureService) RemoveHoldoutGroupFeatures(
	ctx context.Context,
	req *featureproto.RemoveHoldoutGroupFeaturesRequest,
) (*featureproto.RemoveHoldoutGroupFeaturesResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireHoldoutID(req.Id, req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	if err := holdoutdomain.ValidateFeatureInputs(featureInputs(req.FeatureIds)); err != nil {
		return nil, holdoutStatus(err)
	}
	now := time.Now().Unix()
	var updated *holdoutdomain.HoldoutGroup
	var events []*eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		group, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if err := group.CanRemoveFeatures(); err != nil {
			return err
		}
		// Load the current targets first so the audit snapshots show the
		// membership before and after this change.
		if err := s.attachCurrentFeatures(txCtx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{group}); err != nil {
			return err
		}
		previous := group.Clone()
		features := make([]*featureproto.Feature, 0, len(req.FeatureIds))
		for _, featureID := range req.FeatureIds {
			if err := s.holdoutStorage.RemoveHoldoutGroupFeature(
				txCtx, req.EnvironmentId, group.Id, featureID, now,
			); err != nil {
				return err
			}
			feature, err := s.featureStorage.GetFeature(txCtx, featureID, req.EnvironmentId)
			if err != nil {
				if errors.Is(err, v2fs.ErrFeatureNotFound) {
					return pkgErr.NewErrorNotFound(pkgErr.HoldoutPackageName, "feature not found", "feature_id")
				}
				return err
			}
			features = append(features, feature.Feature)
			group.Features = removeHoldoutFeature(group.Features, feature.Id)
		}
		group.Touch(editor.Email, now)
		for i, featureID := range req.FeatureIds {
			groupEvent, err := newHoldoutEvent(
				editor, req.EnvironmentId, group.Id, eventproto.Event_HOLDOUT_GROUP_FEATURE_REMOVED,
				&eventproto.HoldoutGroupFeatureRemovedEvent{Id: group.Id, FeatureId: featureID},
				group.HoldoutGroup, previous.HoldoutGroup,
			)
			if err != nil {
				return err
			}
			featureEvent, err := newFeatureHoldoutEvent(
				editor, req.EnvironmentId, featureID, eventproto.Event_HOLDOUT_GROUP_FEATURE_REMOVED,
				&eventproto.HoldoutGroupFeatureRemovedEvent{Id: group.Id, FeatureId: featureID},
				features[i],
			)
			if err != nil {
				return err
			}
			events = append(events, groupEvent, featureEvent)
		}
		updated = group
		return s.holdoutStorage.UpdateHoldoutGroup(txCtx, group)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to remove holdout group features", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutEvents(ctx, events); err != nil {
		return nil, err
	}
	if err := s.attachScheduledTransitionFailures(
		ctx, req.EnvironmentId, []*holdoutdomain.HoldoutGroup{updated},
	); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group", req.EnvironmentId, err)
	}
	return &featureproto.RemoveHoldoutGroupFeaturesResponse{HoldoutGroup: updated.HoldoutGroup}, nil
}

// transitionHoldout changes the status of a group in one transaction.
// scheduled names the transition when the request is in SCHEDULED mode, and
// is NoScheduledTransition otherwise. A scheduled transition that fails
// leaves its failure on the group (recordScheduledTransitionFailure); the
// caller of any other request gets the error and nothing is stored.
func (s *FeatureService) transitionHoldout(
	ctx context.Context,
	id, environmentID string,
	scheduled holdoutdomain.ScheduledTransition,
	apply func(*holdoutdomain.HoldoutGroup, int64, []holdoutdomain.GroupSnapshot) error,
	eventType eventproto.Event_Type,
	eventMessage func(*holdoutdomain.HoldoutGroup) proto.Message,
) (*featureproto.HoldoutGroup, error) {
	editor, err := s.checkHoldoutAdmin(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	if err := requireHoldoutID(id, environmentID); err != nil {
		return nil, holdoutStatus(err)
	}
	now := time.Now().Unix()
	var updated *holdoutdomain.HoldoutGroup
	var event *eventproto.Event
	// read is the group as the transaction read it, before the transition.
	var read *holdoutdomain.HoldoutGroup
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, environmentID); err != nil {
			return err
		}
		group, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, id, environmentID)
		if err != nil {
			return err
		}
		previous := group.Clone()
		read = previous
		active, err := s.holdoutStorage.ListActiveGroups(txCtx, environmentID)
		if err != nil {
			return err
		}
		if err := apply(group, now, active); err != nil {
			return err
		}
		if err := s.revalidateSegmentForActivation(txCtx, previous, group); err != nil {
			return err
		}
		if err := s.snapshotSegmentUsersForActivation(txCtx, previous, group); err != nil {
			return err
		}
		if err := s.syncHoldoutExperiments(txCtx, group, previous.Status, now); err != nil {
			return err
		}
		// The group stops without having started. The failure of its start
		// stays readable on the stopped group, also when it is recorded
		// after this transaction.
		if holdoutdomain.MissesScheduledStart(previous.HoldoutGroup, group.HoldoutGroup) {
			stored, err := s.storedScheduledTransitionFailure(txCtx, environmentID, group.Id)
			if err != nil {
				return err
			}
			if err := s.holdoutStorage.UpsertScheduledTransitionFailure(
				txCtx, holdoutdomain.MarkScheduledStartMissed(stored, group.HoldoutGroup),
			); err != nil {
				return err
			}
		}
		group.UpdatedBy = editor.Email
		event, err = newHoldoutEvent(
			editor, environmentID, group.Id, eventType, eventMessage(group), group.HoldoutGroup, previous.HoldoutGroup,
		)
		if err != nil {
			return err
		}
		updated = group
		return s.holdoutStorage.UpdateHoldoutGroup(txCtx, group)
	})
	if err != nil {
		if scheduled != holdoutdomain.NoScheduledTransition {
			// The transition can have waited for a lock or copied a
			// segment since now: the failure carries the time it failed.
			failedAt := time.Now().Unix()
			s.recordScheduledTransitionFailure(ctx, id, environmentID, scheduled, read, now, failedAt, err)
		}
		return nil, s.holdoutError(ctx, "Failed to update holdout group status", environmentID, err)
	}
	if err := s.publishHoldoutEvents(ctx, []*eventproto.Event{event}); err != nil {
		return nil, err
	}
	if err := s.attachCurrentFeatures(ctx, environmentID, []*holdoutdomain.HoldoutGroup{updated}); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group features", environmentID, err)
	}
	if err := s.attachScheduledTransitionFailures(
		ctx, environmentID, []*holdoutdomain.HoldoutGroup{updated},
	); err != nil {
		return nil, s.holdoutError(ctx, "Failed to load holdout group", environmentID, err)
	}
	return updated.HoldoutGroup, nil
}

// scheduledTransitionFailureWriteTimeout bounds the write of a failure. The
// write has a context of its own because the context of the request may have
// ended: that is one of the failures it records.
const scheduledTransitionFailureWriteTimeout = 5 * time.Second

// recordScheduledTransitionFailure stores cause, the error of a scheduled
// transition, as the last scheduled-transition failure of the group. The
// transaction of the transition is rolled back by now, so this is a
// transaction of its own. It writes a table of its own and publishes no
// event: the row of the group, its updated_at and every cache built from it
// stay as they were, so a group that fails on every run of the job changes
// nothing an SDK fetches.
//
// attempted is the group as the transaction of the transition read it, or
// nil when that transaction ended before it read the group. attemptedAt is
// the time the transition was attempted with and failedAt the time it
// failed. Nothing is stored when the transition was not due for the group at
// attemptedAt: the request asked for a transition its schedule does not ask
// for.
//
// The transaction locks the row of the group, as every write of the group
// does, and reads the group and the failure stored for it again. Another
// transition or an edit of the group can commit between the rollback and
// this write; domain.RecordScheduledTransitionFailure decides from what is
// there now.
//
// A failed write is logged and nothing else: the caller returns the error of
// the transition either way. The job runs the transition again on its next
// run, and when that fails too it is recorded then.
func (s *FeatureService) recordScheduledTransitionFailure(
	ctx context.Context,
	id, environmentID string,
	transition holdoutdomain.ScheduledTransition,
	attempted *holdoutdomain.HoldoutGroup,
	attemptedAt, failedAt int64,
	cause error,
) {
	reason := holdoutdomain.ReasonOfScheduledTransitionFailure(cause)
	// The database driver does not always return the error of the context.
	if reason == featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL && ctx.Err() != nil {
		reason = featureproto.HoldoutGroupScheduledTransitionFailure_TIMED_OUT
	}
	if attempted != nil {
		if _, due := holdoutdomain.NewScheduledTransitionFailure(
			attempted.HoldoutGroup, transition, reason, attemptedAt, failedAt,
		); !due {
			return
		}
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scheduledTransitionFailureWriteTimeout)
	defer cancel()
	err := s.dbClient.RunInTransactionV2(writeCtx, func(txCtx context.Context) error {
		current, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, id, environmentID)
		if err != nil {
			if errors.Is(err, v2hs.ErrHoldoutGroupNotFound) {
				return nil
			}
			return err
		}
		group := attempted
		if group == nil {
			group = current
		}
		attempt, due := holdoutdomain.NewScheduledTransitionFailure(
			group.HoldoutGroup, transition, reason, attemptedAt, failedAt,
		)
		if !due {
			return nil
		}
		stored, err := s.storedScheduledTransitionFailure(txCtx, environmentID, id)
		if err != nil {
			return err
		}
		failure, ok := holdoutdomain.RecordScheduledTransitionFailure(stored, attempt, current.HoldoutGroup)
		if !ok {
			return nil
		}
		return s.holdoutStorage.UpsertScheduledTransitionFailure(txCtx, failure)
	})
	if err != nil {
		s.logScheduledTransitionFailureNotRecorded(ctx, id, environmentID, transition, reason, err)
	}
}

// storedScheduledTransitionFailure returns the failure stored for the group,
// or nil. It is the stored row, whether or not it still applies to the
// group.
func (s *FeatureService) storedScheduledTransitionFailure(
	ctx context.Context,
	environmentID, id string,
) (*holdoutdomain.ScheduledTransitionFailure, error) {
	failures, err := s.holdoutStorage.ListScheduledTransitionFailures(ctx, environmentID, []string{id})
	if err != nil || len(failures) == 0 {
		return nil, err
	}
	return failures[0], nil
}

func (s *FeatureService) logScheduledTransitionFailureNotRecorded(
	ctx context.Context,
	id, environmentID string,
	transition holdoutdomain.ScheduledTransition,
	reason holdoutdomain.ScheduledTransitionFailureReason,
	err error,
) {
	s.logger.Error(
		"Failed to record the scheduled transition failure of a holdout group",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("environmentId", environmentID),
			zap.String("holdoutGroupId", id),
			zap.String("transition", transition.String()),
			zap.String("reason", reason.String()),
		)...,
	)
}

// attachScheduledTransitionFailures sets last_scheduled_transition_failure on
// the groups of a response of this service. The failure is read from its own
// table and kept only while it applies to the group as it is now. It is set
// here and nowhere else, after the audit event of the request is built: the
// serving snapshot, the list of measured groups and the audit log are built
// from the group without it.
func (s *FeatureService) attachScheduledTransitionFailures(
	ctx context.Context,
	environmentID string,
	groups []*holdoutdomain.HoldoutGroup,
) error {
	if len(groups) == 0 {
		return nil
	}
	ids := make([]string, 0, len(groups))
	byID := make(map[string]*holdoutdomain.HoldoutGroup, len(groups))
	for _, group := range groups {
		ids = append(ids, group.Id)
		byID[group.Id] = group
		group.LastScheduledTransitionFailure = nil
	}
	failures, err := s.holdoutStorage.ListScheduledTransitionFailures(ctx, environmentID, ids)
	if err != nil {
		return err
	}
	for _, failure := range failures {
		group := byID[failure.HoldoutGroupID]
		if group == nil || !failure.AppliesTo(group.HoldoutGroup) {
			continue
		}
		group.LastScheduledTransitionFailure = failure.Proto()
	}
	return nil
}

func (s *FeatureService) prepareHoldoutFeature(
	ctx context.Context,
	group *holdoutdomain.HoldoutGroup,
	input *featureproto.HoldoutGroupFeatureInput,
	now int64,
) (*holdoutdomain.HoldoutGroupFeature, *featureproto.Feature, error) {
	// Lock the flag row: a concurrent archive, delete, or whole-row save of
	// this flag waits here until the enrollment is committed and then sees it.
	feature, err := s.featureStorage.GetFeatureForUpdate(ctx, input.FeatureId, group.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2fs.ErrFeatureNotFound) {
			return nil, nil, pkgErr.NewErrorNotFound(pkgErr.HoldoutPackageName, "feature not found", "feature_id")
		}
		return nil, nil, err
	}
	if input.FeatureId != feature.Id {
		return nil, nil, pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.HoldoutPackageName,
			"feature_id must use its canonical spelling",
			"feature_id",
		)
	}
	if feature.Archived || feature.Deleted {
		return nil, nil, holdoutdomain.NewFeatureUnavailableError(feature.Id)
	}
	// Such a flag is filtered out of the serving caches, so a member would
	// never receive the holdout variation. The API does not allow creating
	// one; this guards legacy rows.
	if feature.IsDisabledAndOffVariationEmpty() {
		return nil, nil, holdoutdomain.NewFeatureNotServableError(feature.Id)
	}
	if !holdoutdomain.VariationBelongsToFeature(input.HoldoutVariationId, feature.Variations) {
		return nil, nil, holdoutdomain.NewVariationNotOnFeatureError(input.FeatureId, input.HoldoutVariationId)
	}
	targets, err := s.holdoutStorage.ListLiveFeatureTargets(ctx, group.EnvironmentId, feature.Id)
	if err != nil {
		return nil, nil, err
	}
	for _, target := range targets {
		if target.GroupID == group.Id {
			return nil, nil, holdoutdomain.NewFeatureAlreadyAddedError(input.FeatureId)
		}
	}
	if conflict, ok := holdoutdomain.ConflictingFeatureTarget(input.FeatureId, group.Id, targets); ok {
		return nil, nil, holdoutdomain.NewFeatureInUseError(input.FeatureId, conflict)
	}
	row, err := holdoutdomain.NewHoldoutGroupFeature(
		group.Id, group.EnvironmentId, feature.Id, input.HoldoutVariationId, now,
	)
	if err != nil {
		return nil, nil, err
	}
	return row, feature.Feature, nil
}

func (s *FeatureService) loadHoldoutGroup(
	ctx context.Context,
	id, environmentID string,
) (*holdoutdomain.HoldoutGroup, error) {
	group, err := s.holdoutStorage.GetHoldoutGroup(ctx, id, environmentID)
	if err != nil {
		return nil, err
	}
	if err := s.attachCurrentFeatures(ctx, environmentID, []*holdoutdomain.HoldoutGroup{group}); err != nil {
		return nil, err
	}
	return group, nil
}

func (s *FeatureService) attachCurrentFeatures(
	ctx context.Context,
	environmentID string,
	groups []*holdoutdomain.HoldoutGroup,
) error {
	if len(groups) == 0 {
		return nil
	}
	ids := make([]string, 0, len(groups))
	byID := make(map[string]*holdoutdomain.HoldoutGroup, len(groups))
	for _, group := range groups {
		ids = append(ids, group.Id)
		byID[group.Id] = group
		group.Features = nil
	}
	features, err := s.holdoutStorage.ListCurrentFeatures(ctx, environmentID, ids)
	if err != nil {
		return err
	}
	for _, feature := range features {
		group := byID[feature.HoldoutGroupId]
		if group == nil {
			continue
		}
		group.Features = append(group.Features, feature.HoldoutGroupFeature)
	}
	return nil
}

// revalidateSegmentForActivation reloads a SEGMENT cohort inside the transition
// transaction. Create checked the segment, but a later delete or upload can
// finish while the group is still WAITING. The row lock is taken after the
// environment lock; segment writers lock only the segment row, so the order is
// acyclic and a concurrent edit waits until RUNNING is committed.
func (s *FeatureService) revalidateSegmentForActivation(
	ctx context.Context,
	previous, group *holdoutdomain.HoldoutGroup,
) error {
	if !activatesSegmentGroup(previous, group) {
		return nil
	}
	segment, _, err := s.segmentStorage.GetSegmentForUpdate(ctx, group.SegmentId, group.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2fs.ErrSegmentNotFound) {
			return holdoutdomain.ErrSegmentNotFound
		}
		return err
	}
	if segment.Deleted {
		return holdoutdomain.ErrSegmentNotFound
	}
	if segment.Status == featureproto.Segment_UPLOADING {
		return holdoutdomain.ErrSegmentUploading
	}
	return nil
}

// activatesSegmentGroup reports whether the transition starts a SEGMENT group.
func activatesSegmentGroup(previous, group *holdoutdomain.HoldoutGroup) bool {
	return previous.Status == featureproto.HoldoutGroup_WAITING &&
		group.Status == featureproto.HoldoutGroup_RUNNING &&
		group.AssignmentType == featureproto.HoldoutGroup_SEGMENT
}

// snapshotSegmentUsersForActivation stores the users the segment includes at
// the moment a SEGMENT group starts. It runs after
// revalidateSegmentForActivation, which holds the lock on the segment row, so
// no upload can change the users between the copy and the commit. From the
// commit on, the segment is locked by the serving group, so the copy is the
// membership of the whole serving period. A group with or without goals gets
// one. The database copies the rows in one statement; the cost grows with the
// number of users and is paid inside the transaction, so a segment over
// MaxSegmentUsers is rejected before the copy.
func (s *FeatureService) snapshotSegmentUsersForActivation(
	ctx context.Context,
	previous, group *holdoutdomain.HoldoutGroup,
) error {
	if !activatesSegmentGroup(previous, group) {
		return nil
	}
	if err := s.ensureSegmentWithinLimit(ctx, group.SegmentId, group.EnvironmentId); err != nil {
		return err
	}
	copied, err := s.holdoutStorage.CreateSegmentUserSnapshot(ctx, group.Id, group.SegmentId, group.EnvironmentId)
	if err != nil {
		return err
	}
	// The count and the copy are two statements and can read different rows,
	// so the number of copied rows decides. The error undoes the copy.
	if copied > holdoutdomain.MaxSegmentUsers {
		return holdoutdomain.NewSegmentTooLargeError(group.SegmentId)
	}
	return nil
}

// ensureSegmentWithinLimit rejects a segment that includes more users than
// the segment of a SEGMENT group may have. The count stops when it has
// counted one user over the limit.
func (s *FeatureService) ensureSegmentWithinLimit(ctx context.Context, segmentID, environmentID string) error {
	count, err := s.holdoutStorage.CountSegmentUsers(
		ctx, segmentID, environmentID, holdoutdomain.MaxSegmentUsers+1,
	)
	if err != nil {
		return err
	}
	if count > holdoutdomain.MaxSegmentUsers {
		return holdoutdomain.NewSegmentTooLargeError(segmentID)
	}
	return nil
}

// syncHoldoutExperiments keeps the internal experiments of the group in step
// with it, inside the transaction that changes the group. It creates the
// experiment the group needs and does not have, then writes the state of the
// group onto the experiments it already had. The experiment storage is used
// directly: the experiment API rejects every write to an internal experiment
// and would not run in this transaction. The rows are read without a lock of
// their own, because the lock on the group row serializes every writer.
//
// A group without goals has no internal experiment, so nothing is read or
// written for it.
func (s *FeatureService) syncHoldoutExperiments(
	ctx context.Context,
	group *holdoutdomain.HoldoutGroup,
	previousStatus featureproto.HoldoutGroup_Status,
	now int64,
) error {
	existing := []string{group.ExperimentId, group.AnalysisExperimentId}
	created, err := group.NewInternalExperiment(previousStatus, now)
	if err != nil {
		return err
	}
	if created != nil {
		if err := s.experimentStorage.CreateExperiment(ctx, created, group.EnvironmentId); err != nil {
			return err
		}
	}
	for _, id := range existing {
		if id == "" {
			continue
		}
		experiment, err := s.experimentStorage.GetExperiment(ctx, id, group.EnvironmentId)
		if err != nil {
			return err
		}
		if !group.MirrorToExperiment(experiment, now) {
			continue
		}
		if err := s.experimentStorage.UpdateExperiment(ctx, experiment, group.EnvironmentId); err != nil {
			return err
		}
	}
	return nil
}

func (s *FeatureService) ensureSegmentExists(
	ctx context.Context,
	segmentID, environmentID string,
) (*domain.Segment, error) {
	if segmentID == "" {
		return nil, holdoutdomain.ErrSegmentRequired
	}
	segment, _, err := s.segmentStorage.GetSegment(ctx, segmentID, environmentID)
	if err != nil {
		if errors.Is(err, v2fs.ErrSegmentNotFound) {
			return nil, holdoutdomain.ErrSegmentNotFound
		}
		return nil, err
	}
	if segment.Deleted {
		return nil, holdoutdomain.ErrSegmentNotFound
	}
	return segment, nil
}

func (s *FeatureService) validateGoalIDs(ctx context.Context, environmentID string, goalIDs []string) error {
	seen := make(map[string]struct{}, len(goalIDs))
	for _, goalID := range goalIDs {
		if goalID == "" {
			return holdoutStatus(holdoutdomain.ErrGoalIDRequired)
		}
		if _, ok := seen[goalID]; ok {
			continue
		}
		seen[goalID] = struct{}{}
		resp, err := s.experimentClient.GetGoal(ctx, &experimentproto.GetGoalRequest{
			Id:            goalID,
			EnvironmentId: environmentID,
		})
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return holdoutStatus(pkgErr.NewErrorInvalidArgNotMatchFormat(
					pkgErr.HoldoutPackageName, "goal not found", "goal_id",
				).WithMessageKey("HoldoutGoalNotFound"))
			}
			return s.holdoutError(ctx, "Failed to get goal", environmentID, err)
		}
		if resp.GetGoal().GetArchived() || resp.GetGoal().GetDeleted() {
			return holdoutStatus(pkgErr.NewErrorInvalidArgNotMatchFormat(
				pkgErr.HoldoutPackageName, "goal is archived or deleted", "goal_id",
			).WithMessageKey("HoldoutGoalNotFound"))
		}
	}
	return nil
}

func (s *FeatureService) checkHoldoutAdmin(
	ctx context.Context,
	environmentID string,
) (*eventproto.Editor, error) {
	return s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		environmentID,
	)
}

func (s *FeatureService) publishHoldoutEvents(ctx context.Context, events []*eventproto.Event) error {
	if len(events) > 0 {
		s.refreshHoldoutCache(ctx, events[0].EnvironmentId)
	}
	if errs := s.publishDomainEvents(ctx, events); len(errs) > 0 {
		s.logger.Error(
			"Failed to publish holdout events",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Any("errors", errs))...,
		)
		return statusInternal.Err()
	}
	return nil
}

func (s *FeatureService) liveHoldoutGroup(environmentID string) *featureproto.HoldoutGroup {
	if s.holdoutGroupCache == nil {
		return nil
	}
	group, err := s.holdoutGroupCache.Get(environmentID)
	if err != nil {
		if !errors.Is(err, cache.ErrNotFound) {
			s.logger.Error("Failed to get the holdout group cache",
				zap.Error(err),
				zap.String("environmentId", environmentID),
			)
		}
		// A miss and a failed read must not look like "no group". The
		// clearance assigns nothing and keeps a disabled flag with no off
		// variation from falling through to a normal variation.
		return evaluation.UnavailableHoldoutSnapshot()
	}
	// EvaluationHoldout keeps a clearance snapshot. ServingHoldout turns
	// that snapshot into nil, and the disabled-flag filter would not run.
	return evaluation.EvaluationHoldout(group)
}

// refreshHoldoutCache writes the serving snapshot the gateway reads.
// The generation is captured before the storage read. A storage error writes
// a generation-guarded empty snapshot so an older in-flight read cannot put
// the previous group back. A rejected write means a newer snapshot is already
// cached.
func (s *FeatureService) refreshHoldoutCache(ctx context.Context, environmentID string) {
	if s.holdoutGroupCache == nil || s.holdoutStorage == nil || environmentID == "" {
		return
	}
	generation := time.Now().UnixNano()
	snapshot, err := v2hs.ServingSnapshot(ctx, s.holdoutStorage, environmentID)
	if err != nil {
		s.logger.Error("Failed to read the live holdout group",
			zap.Error(err),
			zap.String("environmentId", environmentID),
		)
		// Evicting would delete the generation marker and let the in-flight
		// older read put the pre-stop group back. A guarded empty snapshot
		// keeps that marker so the older write is rejected.
		s.putHoldoutBarrier(environmentID, generation)
		return
	}
	accepted, putErr := s.holdoutGroupCache.PutIfNewer(snapshot, environmentID, generation)
	if putErr != nil {
		s.logger.Error("Failed to cache the live holdout group",
			zap.Error(putErr),
			zap.String("environmentId", environmentID),
		)
		return
	}
	if !accepted {
		s.logger.Info("Skipped holdout cache write: a newer snapshot is already cached",
			zap.String("environmentId", environmentID),
			zap.Int64("generation", generation),
		)
	}
}

// putHoldoutBarrier stores the unavailable snapshot under the generation
// captured before the failed read. The value has to stay in place: PutIfNewer
// accepts any write once the value is gone, even if the generation marker
// remains. It is the unavailable snapshot, not a timestamped clearance, so
// evaluation IDs issued while it is cached are marked and the next write of
// the real snapshot forces clients into a full evaluation that restores
// HOLDOUT. A timestamped clearance would issue unmarked IDs, and a restored
// group older than the client's cursor would never be reconciled.
func (s *FeatureService) putHoldoutBarrier(environmentID string, generation int64) {
	barrier := evaluation.UnavailableHoldoutSnapshot()
	accepted, err := s.holdoutGroupCache.PutIfNewer(barrier, environmentID, generation)
	if err != nil {
		s.logger.Error("Failed to cache the holdout read barrier",
			zap.Error(err),
			zap.String("environmentId", environmentID),
			zap.Int64("generation", generation),
		)
		return
	}
	if !accepted {
		s.logger.Info("Skipped holdout read barrier: a newer snapshot is already cached",
			zap.String("environmentId", environmentID),
			zap.Int64("generation", generation),
		)
	}
}

func holdoutGroups(group *featureproto.HoldoutGroup) []*featureproto.HoldoutGroup {
	if group == nil {
		return nil
	}
	return []*featureproto.HoldoutGroup{group}
}

func (s *FeatureService) holdoutError(ctx context.Context, message, environmentID string, err error) error {
	var bktErr *pkgErr.BktError
	if !errors.As(err, &bktErr) {
		s.logger.Error(
			message,
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
			)...,
		)
	}
	return holdoutStatus(err)
}

// rejectHoldoutVariationRemoval blocks deletion of a variation that a live holdout serves.
func (s *FeatureService) rejectHoldoutVariationRemoval(
	ctx context.Context,
	environmentID, featureID string,
	changes []*featureproto.VariationChange,
) error {
	if s.holdoutStorage == nil {
		return nil
	}
	var variationIDs []string
	for _, change := range changes {
		if change.GetChangeType() != featureproto.ChangeType_DELETE {
			continue
		}
		if id := change.GetVariation().GetId(); id != "" {
			variationIDs = append(variationIDs, id)
		}
	}
	if len(variationIDs) == 0 {
		return nil
	}
	targets, err := s.holdoutStorage.ListLiveFeatureTargets(ctx, environmentID, featureID)
	if err != nil {
		return err
	}
	for _, variationID := range variationIDs {
		for _, target := range targets {
			if target.VariationID == variationID {
				return holdoutdomain.NewVariationInUseError(variationID, target)
			}
		}
	}
	return nil
}

// rejectHoldoutFeatureArchive blocks archiving or deleting a flag that is a current holdout target.
func (s *FeatureService) rejectHoldoutFeatureArchive(
	ctx context.Context,
	environmentID, featureID string,
) error {
	if s.holdoutStorage == nil {
		return nil
	}
	targets, err := s.holdoutStorage.ListLiveFeatureTargets(ctx, environmentID, featureID)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	return holdoutdomain.NewFeatureTargetedError(featureID, targets[0])
}

// ensureSegmentNotLockedByHoldout rejects edits to a segment referenced by a
// serving group. Callers must already hold the segment row lock
// (GetSegmentForUpdate); StartHoldoutGroup takes the same row lock before it
// commits RUNNING, so the two cannot interleave.
func (s *FeatureService) ensureSegmentNotLockedByHoldout(
	ctx context.Context,
	segmentID, environmentID string,
) error {
	if s.holdoutStorage == nil || segmentID == "" {
		return nil
	}
	groups, err := s.holdoutStorage.ListActiveGroups(ctx, environmentID)
	if err != nil {
		return err
	}
	if group, ok := holdoutdomain.ServingGroupForSegment(segmentID, groups); ok {
		return holdoutdomain.NewSegmentLockedError(segmentID, group)
	}
	return nil
}

func newHoldoutEvent(
	editor *eventproto.Editor,
	environmentID, entityID string,
	eventType eventproto.Event_Type,
	event proto.Message,
	current, previous interface{},
) (*eventproto.Event, error) {
	return domainevent.NewEvent(
		editor,
		eventproto.Event_HOLDOUT_GROUP,
		entityID,
		eventType,
		event,
		environmentID,
		current,
		previous,
	)
}

// newFeatureHoldoutEvent records a holdout membership change on the flag's own
// history. The flag itself is unchanged, so the same snapshot is used on both
// sides; otherwise the audit log would diff the whole flag against nothing.
func newFeatureHoldoutEvent(
	editor *eventproto.Editor,
	environmentID, featureID string,
	eventType eventproto.Event_Type,
	event proto.Message,
	feature *featureproto.Feature,
) (*eventproto.Event, error) {
	return domainevent.NewEvent(
		editor,
		eventproto.Event_FEATURE,
		featureID,
		eventType,
		event,
		environmentID,
		feature,
		feature,
	)
}

// removeHoldoutFeature drops featureID from the in-memory target list.
// Enrollment stores canonical IDs and callers pass the loaded feature.Id, so
// an exact match mirrors what storage removed on both MySQL and PostgreSQL.
func removeHoldoutFeature(
	features []*featureproto.HoldoutGroupFeature,
	featureID string,
) []*featureproto.HoldoutGroupFeature {
	out := features[:0]
	for _, feature := range features {
		if feature.GetFeatureId() == featureID {
			continue
		}
		out = append(out, feature)
	}
	return out
}

func requireHoldoutID(id, environmentID string) error {
	if id == "" {
		return pkgErr.NewErrorInvalidArgEmpty(pkgErr.HoldoutPackageName, "id is required", "id").
			WithMessageKey("HoldoutIDRequired")
	}
	return requireEnvironment(environmentID)
}

func requireEnvironment(environmentID string) error {
	if environmentID == "" {
		return pkgErr.NewErrorInvalidArgEmpty(
			pkgErr.HoldoutPackageName, "environment_id is required", "environment_id",
		).WithMessageKey("HoldoutEnvironmentIDRequired")
	}
	return nil
}

func holdoutStatus(err error) error {
	if err == nil {
		return nil
	}
	return api.NewGRPCStatus(err).Err()
}

func optionalBool(value *wrapperspb.BoolValue) *bool {
	if value == nil {
		return nil
	}
	v := value.GetValue()
	return &v
}

// sortedHoldoutFeatureInputs returns a copy ordered by feature ID, the order in
// which enrollment locks flag rows.
func sortedHoldoutFeatureInputs(
	inputs []*featureproto.HoldoutGroupFeatureInput,
) []*featureproto.HoldoutGroupFeatureInput {
	out := make([]*featureproto.HoldoutGroupFeatureInput, len(inputs))
	copy(out, inputs)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].GetFeatureId() < out[j].GetFeatureId()
	})
	return out
}

func featureInputs(featureIDs []string) []*featureproto.HoldoutGroupFeatureInput {
	inputs := make([]*featureproto.HoldoutGroupFeatureInput, 0, len(featureIDs))
	for _, featureID := range featureIDs {
		inputs = append(inputs, &featureproto.HoldoutGroupFeatureInput{
			FeatureId:          featureID,
			HoldoutVariationId: "placeholder",
		})
	}
	return inputs
}
