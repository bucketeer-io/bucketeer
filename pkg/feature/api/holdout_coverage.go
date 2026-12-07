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
	"strconv"
	"time"

	"go.uber.org/zap"

	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// GetHoldoutGroupCoverageReport returns one page of the coverage report of a
// group: the flags created in the environment during the period of the group
// that are not targets of the group. It reads the flag and holdout tables
// when it is called and stores nothing.
func (s *FeatureService) GetHoldoutGroupCoverageReport(
	ctx context.Context,
	req *featureproto.GetHoldoutGroupCoverageReportRequest,
) (*featureproto.GetHoldoutGroupCoverageReportResponse, error) {
	if _, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER, req.EnvironmentId,
	); err != nil {
		return nil, err
	}
	if err := requireHoldoutID(req.Id, req.EnvironmentId); err != nil {
		return nil, holdoutStatus(err)
	}
	if req.PageSize > maxPageSizePerRequest {
		return nil, statusExceededMaxPageSizePerRequest.Err()
	}
	pageSize := int(req.PageSize)
	if pageSize <= 0 {
		pageSize = maxPageSizePerRequest
	}
	offset, err := v2hs.CoverageOffset(req.Cursor)
	if err != nil {
		return nil, holdoutStatus(err)
	}
	group, err := s.holdoutStorage.GetHoldoutGroup(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to get holdout group", req.EnvironmentId, err)
	}
	start, end, err := s.holdoutCoveragePeriod(ctx, req.EnvironmentId, group, time.Now().Unix())
	if err != nil {
		return nil, s.holdoutError(
			ctx, "Failed to get the scheduled transition failure of the holdout group", req.EnvironmentId, err,
		)
	}
	resp := &featureproto.GetHoldoutGroupCoverageReportResponse{
		PeriodStartAt: start,
		PeriodEndAt:   end,
		Entries:       []*featureproto.HoldoutGroupCoverageEntry{},
		Cursor:        strconv.Itoa(offset),
	}
	// No flag is an entry of an empty period, so the flag table is not read
	// for a group that has not started or never did.
	if end <= start {
		return resp, nil
	}
	entries, next, total, err := s.holdoutStorage.ListCoverageEntries(ctx, v2hs.ListCoverageEntriesParams{
		EnvironmentID: req.EnvironmentId,
		GroupID:       group.Id,
		CreatedFrom:   start,
		CreatedBefore: end,
		Dismissed:     optionalBool(req.Dismissed),
		PageSize:      pageSize,
		Cursor:        req.Cursor,
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to list holdout group coverage entries", req.EnvironmentId, err)
	}
	if err := s.attachOtherHoldoutGroups(ctx, req.EnvironmentId, group.Id, entries); err != nil {
		return nil, s.holdoutError(ctx, "Failed to list the targets of the other holdout groups", req.EnvironmentId, err)
	}
	for _, entry := range entries {
		resp.Entries = append(resp.Entries, entry.HoldoutGroupCoverageEntry)
	}
	resp.Cursor = strconv.Itoa(next)
	resp.TotalCount = total
	return resp, nil
}

// DismissHoldoutGroupCoverageEntry records, with a note, that a flag of the
// coverage report is left out of the group on purpose. It writes the
// dismissal and nothing else: the group row, and with it the updated_at that
// evaluation IDs are derived from, stays as it is.
func (s *FeatureService) DismissHoldoutGroupCoverageEntry(
	ctx context.Context,
	req *featureproto.DismissHoldoutGroupCoverageEntryRequest,
) (*featureproto.DismissHoldoutGroupCoverageEntryResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireCoverageEntryID(req.Id, req.EnvironmentId, req.FeatureId); err != nil {
		return nil, holdoutStatus(err)
	}
	now := time.Now().Unix()
	dismissal, err := holdoutdomain.NewCoverageDismissal(
		req.Id, req.EnvironmentId, req.FeatureId, req.Note, editor.Email, now,
	)
	if err != nil {
		return nil, holdoutStatus(err)
	}
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		// The environment lock keeps the flag from becoming a target of the
		// group between the check below and the write.
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		group, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if err := group.CanChangeCoverage(); err != nil {
			return err
		}
		start, end, err := s.holdoutCoveragePeriod(txCtx, req.EnvironmentId, group, now)
		if err != nil {
			return err
		}
		if end <= start {
			return v2hs.ErrCoverageEntryNotFound
		}
		entry, err := s.holdoutStorage.GetCoverageEntry(txCtx, v2hs.GetCoverageEntryParams{
			EnvironmentID: req.EnvironmentId,
			GroupID:       group.Id,
			FeatureID:     req.FeatureId,
			CreatedFrom:   start,
			CreatedBefore: end,
		})
		if err != nil {
			return err
		}
		if entry.FeatureId != req.FeatureId {
			return holdoutdomain.ErrCoverageFeatureIDNotCanonical
		}
		// The dismissal carries the ID of the group as it is stored, which
		// is not always the spelling of the request: MySQL matches IDs
		// without regard to case.
		dismissal.HoldoutGroupId = group.Id
		// A nil interface, not a nil dismissal, leaves the previous entity
		// data of the event empty when the entry was not dismissed before.
		var previous interface{}
		if entry.Dismissal != nil {
			previous = entry.Dismissal
		}
		event, err = newHoldoutEvent(
			editor,
			req.EnvironmentId,
			group.Id,
			eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED,
			&eventproto.HoldoutGroupCoverageEntryDismissedEvent{
				Id:        group.Id,
				FeatureId: dismissal.FeatureId,
				Note:      dismissal.Note,
			},
			dismissal.HoldoutGroupCoverageDismissal,
			previous,
		)
		if err != nil {
			return err
		}
		return s.holdoutStorage.UpsertCoverageDismissal(txCtx, dismissal)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to dismiss holdout group coverage entry", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutCoverageEvent(ctx, event); err != nil {
		return nil, err
	}
	return &featureproto.DismissHoldoutGroupCoverageEntryResponse{
		Dismissal: dismissal.HoldoutGroupCoverageDismissal,
	}, nil
}

// RestoreHoldoutGroupCoverageEntry undoes a dismissal: the flag is an open
// entry of the coverage report again. Like the dismissal, it leaves the
// group row as it is.
func (s *FeatureService) RestoreHoldoutGroupCoverageEntry(
	ctx context.Context,
	req *featureproto.RestoreHoldoutGroupCoverageEntryRequest,
) (*featureproto.RestoreHoldoutGroupCoverageEntryResponse, error) {
	editor, err := s.checkHoldoutAdmin(ctx, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := requireCoverageEntryID(req.Id, req.EnvironmentId, req.FeatureId); err != nil {
		return nil, holdoutStatus(err)
	}
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(txCtx context.Context) error {
		if err := s.holdoutStorage.LockEnvironment(txCtx, req.EnvironmentId); err != nil {
			return err
		}
		group, err := s.holdoutStorage.GetHoldoutGroupForUpdate(txCtx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if err := group.CanChangeCoverage(); err != nil {
			return err
		}
		dismissal, err := s.holdoutStorage.GetCoverageDismissal(txCtx, req.EnvironmentId, group.Id, req.FeatureId)
		if err != nil {
			return err
		}
		if dismissal.FeatureId != req.FeatureId {
			return holdoutdomain.ErrCoverageFeatureIDNotCanonical
		}
		event, err = newHoldoutEvent(
			editor,
			req.EnvironmentId,
			group.Id,
			eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED,
			&eventproto.HoldoutGroupCoverageEntryRestoredEvent{
				Id:        group.Id,
				FeatureId: dismissal.FeatureId,
			},
			nil,
			dismissal.HoldoutGroupCoverageDismissal,
		)
		if err != nil {
			return err
		}
		return s.holdoutStorage.DeleteCoverageDismissals(
			txCtx, req.EnvironmentId, group.Id, []string{dismissal.FeatureId},
		)
	})
	if err != nil {
		return nil, s.holdoutError(ctx, "Failed to restore holdout group coverage entry", req.EnvironmentId, err)
	}
	if err := s.publishHoldoutCoverageEvent(ctx, event); err != nil {
		return nil, err
	}
	return &featureproto.RestoreHoldoutGroupCoverageEntryResponse{}, nil
}

// holdoutCoveragePeriod returns the period the coverage report of the group
// covers at now. The period of a group that was stopped without having
// started is empty, and only the row stored with that stop tells such a
// group from one that ran until its scheduled stop. Nothing but the
// scheduled stop of a WAITING group stops a group that has not started, so
// the row is read for a STOPPED group and for no other.
func (s *FeatureService) holdoutCoveragePeriod(
	ctx context.Context,
	environmentID string,
	group *holdoutdomain.HoldoutGroup,
	now int64,
) (start, end int64, err error) {
	neverStarted := false
	if group.Status == featureproto.HoldoutGroup_STOPPED {
		stored, err := s.storedScheduledTransitionFailure(ctx, environmentID, group.Id)
		if err != nil {
			return 0, 0, err
		}
		neverStarted = stored.MissedStartOf(group.HoldoutGroup)
	}
	start, end = group.CoveragePeriod(now, neverStarted)
	return start, end, nil
}

// attachOtherHoldoutGroups sets, on each entry whose flag is a current
// target of another group that is waiting or serving, the ID and the name of
// that group. Such a flag cannot be added to this group.
func (s *FeatureService) attachOtherHoldoutGroups(
	ctx context.Context,
	environmentID, groupID string,
	entries []*holdoutdomain.CoverageEntry,
) error {
	if len(entries) == 0 {
		return nil
	}
	active, err := s.holdoutStorage.ListActiveGroups(ctx, environmentID)
	if err != nil {
		return err
	}
	otherIDs := make([]string, 0, len(active))
	for _, group := range active {
		if group.ID != groupID {
			otherIDs = append(otherIDs, group.ID)
		}
	}
	if len(otherIDs) == 0 {
		return nil
	}
	features, err := s.holdoutStorage.ListCurrentFeatures(ctx, environmentID, otherIDs)
	if err != nil {
		return err
	}
	targets := holdoutdomain.OtherGroupTargets(groupID, active, features)
	for _, entry := range entries {
		if other, ok := targets[entry.FeatureId]; ok {
			entry.OtherHoldoutGroupId = other.ID
			entry.OtherHoldoutGroupName = other.Name
		}
	}
	return nil
}

// publishHoldoutCoverageEvent publishes the audit log event of a dismissal
// or a restore. Neither changes what a group serves, so the serving snapshot
// of the environment is not rewritten.
func (s *FeatureService) publishHoldoutCoverageEvent(ctx context.Context, event *eventproto.Event) error {
	if errs := s.publishDomainEvents(ctx, []*eventproto.Event{event}); len(errs) > 0 {
		s.logger.Error(
			"Failed to publish holdout coverage event",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Any("errors", errs))...,
		)
		return statusInternal.Err()
	}
	return nil
}

func requireCoverageEntryID(id, environmentID, featureID string) error {
	if err := requireHoldoutID(id, environmentID); err != nil {
		return err
	}
	if featureID == "" {
		return holdoutdomain.ErrFeatureIDRequired
	}
	return nil
}
