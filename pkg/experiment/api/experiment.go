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
	"strconv"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	maxExperimentPeriodDays = 30
	maxExperimentPeriod     = maxExperimentPeriodDays * 24 * 60 * 60
)

func (s *experimentService) GetExperiment(
	ctx context.Context,
	req *proto.GetExperimentRequest,
) (*proto.GetExperimentResponse, error) {
	_, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := validateGetExperimentRequest(req); err != nil {
		return nil, err
	}
	experiment, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) {
			return nil, statusExperimentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &proto.GetExperimentResponse{
		Experiment: experiment.Experiment,
	}, nil
}

func validateGetExperimentRequest(req *proto.GetExperimentRequest) error {
	if req.Id == "" {
		return statusExperimentIDRequired.Err()
	}
	return nil
}

func (s *experimentService) ListExperiments(
	ctx context.Context,
	req *proto.ListExperimentsRequest,
) (*proto.ListExperimentsResponse, error) {
	_, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	params := v2es.ListExperimentsParams{
		EnvironmentID:  req.EnvironmentId,
		FeatureID:      req.FeatureId,
		StartAt:        req.StartAt,
		StopAt:         req.StopAt,
		Maintainer:     req.Maintainer,
		Statuses:       req.Statuses,
		Kinds:          req.Kinds,
		SearchKeyword:  req.SearchKeyword,
		OrderBy:        req.OrderBy,
		OrderDirection: req.OrderDirection,
		PageSize:       int(req.PageSize),
		Cursor:         req.Cursor,
	}
	if req.Archived != nil {
		params.Archived = &req.Archived.Value
	}
	if req.FeatureVersion != nil {
		params.FeatureVersion = &req.FeatureVersion.Value
	}
	experiments, nextCursor, totalCount, err := s.experimentStorage.ListExperiments(
		ctx,
		params,
	)
	if err != nil {
		if errors.Is(err, v2es.ErrInvalidCursor) {
			return nil, statusInvalidCursor.Err()
		}
		if errors.Is(err, v2es.ErrInvalidOrderBy) {
			return nil, statusInvalidOrderBy.Err()
		}
		s.logger.Error(
			"Failed to list experiments",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}

	// The summary counts the same kinds as the list.
	summary, err := s.experimentStorage.GetExperimentSummary(ctx, req.EnvironmentId, req.Kinds)
	if err != nil {
		s.logger.Error(
			"Failed to get experiment summary",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId",
					req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &proto.ListExperimentsResponse{
		Experiments: experiments,
		Cursor:      strconv.Itoa(nextCursor),
		TotalCount:  totalCount,
		Summary: &proto.ListExperimentsResponse_Summary{
			TotalWaitingCount: summary.TotalWaitingCount,
			TotalRunningCount: summary.TotalRunningCount,
			TotalStoppedCount: summary.TotalStoppedCount,
		},
	}, nil
}

func (s *experimentService) CreateExperiment(
	ctx context.Context,
	req *proto.CreateExperimentRequest,
) (*proto.CreateExperimentResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	err = validateCreateExperimentRequest(req)
	if err != nil {
		return nil, err
	}
	getFeatureResp, err := s.featureClient.GetFeature(ctx, &featureproto.GetFeatureRequest{
		Id:            req.FeatureId,
		EnvironmentId: req.EnvironmentId,
	})
	if err != nil {
		if code := status.Code(err); code == codes.NotFound {
			return nil, statusFeatureNotFound.Err()
		}
		s.logger.Error(
			"Failed to get feature",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.checkFeatureAcceptsExperiment(ctx, getFeatureResp.Feature, req.EnvironmentId); err != nil {
		return nil, err
	}
	experiment, err := domain.NewExperiment(
		req.FeatureId,
		getFeatureResp.Feature.Version,
		getFeatureResp.Feature.Variations,
		req.GoalIds,
		req.StartAt,
		req.StopAt,
		req.Name,
		req.Description,
		req.BaseVariationId,
		editor.Email,
	)
	if err != nil {
		s.logger.Error(
			"Failed to create experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("featureId", getFeatureResp.Feature.Id),
				zap.String("baseVariationId", req.BaseVariationId),
				zap.Any("featureVariations", getFeatureResp.Feature.Variations),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := bindEnrollmentTarget(experiment, getFeatureResp.Feature, req); err != nil {
		return nil, err
	}
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		// The lock is the first read. On MySQL a transaction that read before
		// it waited for the lock would not see what the other one committed,
		// so the version and the period are both checked after it is held.
		if err := s.lockUnchangedFlag(
			ctxWithTx, experiment.FeatureId, req.EnvironmentId, experiment.FeatureVersion,
		); err != nil {
			return err
		}
		if err := s.checkExperimentPeriodOverlap(ctxWithTx, experiment.Experiment, req.EnvironmentId); err != nil {
			return err
		}
		if err := s.checkNoScheduleBeforeStop(
			ctxWithTx, experiment.FeatureId, req.EnvironmentId, experiment.StopAt,
		); err != nil {
			return err
		}
		for _, gid := range req.GoalIds {
			goal, err := s.getGoalMySQL(ctxWithTx, gid, req.EnvironmentId)
			if err != nil {
				return err
			}
			if goal.ConnectionType != proto.Goal_EXPERIMENT {
				return statusGoalTypeMismatch.Err()
			}
		}
		var err error
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_EXPERIMENT,
			experiment.Id,
			eventproto.Event_EXPERIMENT_CREATED,
			&eventproto.ExperimentCreatedEvent{
				Id:              experiment.Id,
				FeatureId:       experiment.FeatureId,
				FeatureVersion:  experiment.FeatureVersion,
				Variations:      experiment.Variations,
				GoalIds:         experiment.GoalIds,
				StartAt:         experiment.StartAt,
				StopAt:          experiment.StopAt,
				StoppedAt:       experiment.StoppedAt,
				CreatedAt:       experiment.CreatedAt,
				UpdatedAt:       experiment.UpdatedAt,
				Name:            experiment.Name,
				Description:     experiment.Description,
				BaseVariationId: experiment.BaseVariationId,
			},
			req.EnvironmentId,
			experiment.Experiment,
			nil,
		)
		if err != nil {
			return err
		}
		if err := s.experimentStorage.CreateExperiment(ctxWithTx, experiment, req.EnvironmentId); err != nil {
			return err
		}
		return s.createFirstIteration(ctxWithTx, experiment, getFeatureResp.Feature, req.EnvironmentId)
	})
	if err != nil {
		if errors.Is(err, v2es.ErrGoalNotFound) {
			return nil, statusInvalidGoalID.Err()
		}
		if errors.Is(err, statusGoalTypeMismatch.Err()) {
			return nil, statusGoalTypeMismatch.Err()
		}
		if errors.Is(err, v2es.ErrExperimentAlreadyExists) {
			return nil, statusAlreadyExists.Err()
		}
		if errors.Is(err, statusScheduleBeforeExperimentStop.Err()) {
			return nil, statusScheduleBeforeExperimentStop.Err()
		}
		if errors.Is(err, statusExperimentPeriodOverlap.Err()) {
			return nil, statusExperimentPeriodOverlap.Err()
		}
		if errors.Is(err, statusFeatureChanged.Err()) {
			return nil, statusFeatureChanged.Err()
		}
		if errors.Is(err, statusFeatureNotFound.Err()) {
			return nil, statusFeatureNotFound.Err()
		}
		s.logger.Error(
			"Failed to create experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &proto.CreateExperimentResponse{
		Experiment: experiment.Experiment,
	}, nil
}

func validateCreateExperimentRequest(
	req *proto.CreateExperimentRequest,
) error {
	if req.FeatureId == "" {
		return statusFeatureIDRequired.Err()
	}
	if len(req.GoalIds) == 0 {
		return statusGoalIDRequired.Err()
	}
	for _, gid := range req.GoalIds {
		if gid == "" {
			return statusGoalIDRequired.Err()
		}
	}
	if err := validateExperimentPeriod(req.StartAt, req.StopAt); err != nil {
		return err
	}
	if req.Name == "" {
		return statusExperimentNameRequired.Err()
	}
	return nil
}

// requestsFlagWrite reports whether the request would change the flag: a
// waiting experiment starting, or a stop that sets the bound variation.
func requestsFlagWrite(
	current *domain.Experiment,
	req *proto.UpdateExperimentRequest,
) bool {
	if req.RuleVariationId != nil {
		return true
	}
	return current.Status == proto.Experiment_WAITING &&
		req.Status != nil &&
		req.Status.Status == proto.Experiment_RUNNING
}

// statusToApply is the status the update stores. A scheduled stop of an
// experiment that is still waiting after its stop time is stored as
// force-stopped: the row is read under the lock, so a period extended after
// the caller listed the experiment is not ended, and an experiment that has
// started since is stopped as a running experiment. A force-stopped
// experiment is not read by the analytics caches. One that ran is.
func statusToApply(
	current *domain.Experiment,
	req *proto.UpdateExperimentRequest,
) *proto.UpdateExperimentRequest_UpdatedStatus {
	status := req.Status
	if status == nil || status.Status != proto.Experiment_STOPPED {
		return status
	}
	if current.Status != proto.Experiment_WAITING {
		return status
	}
	stopAt := current.StopAt
	if req.StopAt != nil {
		stopAt = req.StopAt.Value
	}
	if stopAt <= 0 || stopAt > time.Now().Unix() {
		return status
	}
	return &proto.UpdateExperimentRequest_UpdatedStatus{
		Status: proto.Experiment_FORCE_STOPPED,
	}
}

func validateExperimentPeriod(startAt, stopAt int64) error {
	period := stopAt - startAt
	if period <= 0 || period > int64(maxExperimentPeriod) {
		return statusExperimentPeriodOutOfRange.Err()
	}
	return nil
}

func (s *experimentService) UpdateExperiment(
	ctx context.Context,
	req *proto.UpdateExperimentRequest,
) (*proto.UpdateExperimentResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	err = validateUpdateExperimentRequest(req)
	if err != nil {
		s.logger.Error(
			"Failed validate update experiment request",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, err
	}
	flagID, lockFlag, err := s.flagOfPeriodUpdate(ctx, req)
	if err != nil {
		return nil, err
	}

	var experimentPb *proto.Experiment
	var event *eventproto.Event
	var featureEvent *eventproto.Event
	var locked *featuredomain.Feature
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		// The flag is locked before anything else is read when the update
		// reads it: a period that can move, a rollout replacement, or a stop
		// that sets the variation of the bound strategy. A stop that leaves
		// the flag as it is takes no lock, and neither does an experiment of
		// a holdout group, which has no flag.
		if lockFlag {
			locked, err = s.lockFlag(ctxWithTx, flagID, req.EnvironmentId)
			if err != nil {
				return err
			}
		}
		// The row of the experiment is locked before it is read. An update
		// writes the whole experiment, so one that read it before another
		// update was committed would write the old values back: the batch
		// that starts a waiting experiment could undo a stop made at the
		// same moment. With the lock, the second update reads what the
		// first one committed.
		experiment, err := s.experimentStorage.GetExperimentForUpdate(ctxWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if experiment.Kind == proto.Experiment_HOLDOUT {
			return statusExperimentOwnedByHoldoutGroup.Err()
		}
		// A deleted experiment is absent from the flag lock and the caches.
		// Reject it before a start or a variation stop can change the flag.
		if experiment.Deleted && requestsFlagWrite(experiment, req) {
			return statusExperimentNotFound.Err()
		}
		// A variation for the bound strategy is only accepted for a running
		// experiment that has an enrollment. Checked before the status
		// changes, so a waiting experiment is not stopped.
		if req.RuleVariationId != nil &&
			(experiment.Status != proto.Experiment_RUNNING || !domain.HasEnrollment(experiment.Experiment)) {
			return statusRuleVariationNotAccepted.Err()
		}
		// Copied before Update, which can change the period on the same request.
		// The variation stop judges later experiments from the run that is
		// locked, and a shallow copy would share that period with the update.
		var running *domain.Experiment
		if req.RuleVariationId != nil {
			running = &domain.Experiment{Experiment: pb.Clone(experiment.Experiment).(*proto.Experiment)}
		}
		updated, err := experiment.Update(
			req.Name,
			req.Description,
			req.StartAt,
			req.StopAt,
			statusToApply(experiment, req),
			req.Archived,
		)
		if err != nil {
			return err
		}
		if err := s.checkExperimentPeriodChange(ctxWithTx, experiment, updated, req.EnvironmentId); err != nil {
			return err
		}
		if err := s.checkScheduleOnPeriodChange(
			ctxWithTx, req.StartAt != nil && req.StopAt != nil, experiment, updated, req.EnvironmentId,
		); err != nil {
			return err
		}
		if req.EnrollmentTarget != nil {
			if err := replaceWaitingRollout(locked, experiment, updated, req.EnrollmentTarget); err != nil {
				return err
			}
		}
		if experiment.Status == proto.Experiment_WAITING && updated.Status == proto.Experiment_RUNNING {
			featureEvent, err = s.startOnFlag(ctxWithTx, editor, locked, updated, req.EnvironmentId)
			if err != nil {
				return err
			}
		}
		if req.RuleVariationId != nil {
			featureEvent, err = s.stopOnVariation(
				ctxWithTx, editor, locked, running, updated, req.RuleVariationId.Value, req.EnvironmentId,
			)
			if err != nil {
				return err
			}
		}

		var eventMsg pb.Message
		if req.Archived != nil {
			if experiment.Status == proto.Experiment_RUNNING {
				return v2es.ErrExperimentCannotBeArchived
			}
			eventMsg = &eventproto.ExperimentArchivedEvent{
				Id: req.Id,
			}
		} else {
			eventMsg = &eventproto.ExperimentUpdatedEvent{
				Id:          experiment.Id,
				Name:        updated.Name,
				Description: updated.Description,
				StartAt:     updated.StartAt,
				StopAt:      updated.StopAt,
				Status:      updated.Status,
			}
		}
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_EXPERIMENT,
			experiment.Id,
			eventproto.Event_EXPERIMENT_UPDATED,
			eventMsg,
			req.EnvironmentId,
			updated,
			experiment,
			domainevent.WithComment(req.Comment),
		)
		if err != nil {
			return err
		}
		experimentPb = updated.Experiment
		if err := s.experimentStorage.UpdateExperiment(ctxWithTx, updated, req.EnvironmentId); err != nil {
			return err
		}
		return s.syncIterationOnUpdate(ctxWithTx, experiment, updated, req.EnvironmentId)
	})
	if err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) || errors.Is(err, v2es.ErrExperimentUnexpectedAffectedRows) {
			return nil, statusExperimentNotFound.Err()
		}
		if errors.Is(err, statusExperimentOwnedByHoldoutGroup.Err()) {
			return nil, statusExperimentOwnedByHoldoutGroup.Err()
		}
		if errors.Is(err, statusExperimentPeriodOverlap.Err()) {
			return nil, statusExperimentPeriodOverlap.Err()
		}
		if errors.Is(err, statusScheduleBeforeExperimentStop.Err()) {
			return nil, statusScheduleBeforeExperimentStop.Err()
		}
		s.logger.Error(
			"Failed to update experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	// The experiment event goes out first. A failure still tries the flag
	// event: both writes are already committed, and the cache is rebuilt
	// from the storage.
	publishErr := s.publishDomainEvent(ctx, event)
	if featureEvent != nil {
		if err := s.publishDomainEvent(ctx, featureEvent); err != nil && publishErr == nil {
			publishErr = err
		}
	}
	if publishErr != nil {
		return nil, publishErr
	}
	return &proto.UpdateExperimentResponse{
		Experiment: experimentPb,
	}, nil
}

func validateUpdateExperimentRequest(
	req *proto.UpdateExperimentRequest,
) error {
	if req.Id == "" {
		return statusExperimentIDRequired.Err()
	}
	if req.Name != nil && req.Name.Value == "" {
		return statusExperimentNameRequired.Err()
	}
	if (req.StartAt != nil && req.StopAt == nil) ||
		(req.StartAt == nil && req.StopAt != nil) {
		return statusExperimentPeriodInvalid.Err()
	}
	if req.StartAt != nil && req.StopAt != nil {
		if err := validateExperimentPeriod(
			req.StartAt.Value,
			req.StopAt.Value,
		); err != nil {
			return err
		}
	}
	if req.EnrollmentTarget != nil && req.Status != nil {
		return statusEnrollmentAndStatus.Err()
	}
	if req.RuleVariationId != nil {
		if req.Status == nil || req.Status.Status != proto.Experiment_FORCE_STOPPED {
			return statusRuleVariationStatus.Err()
		}
		if req.RuleVariationId.Value == "" {
			return statusRuleVariationUnknown.Err()
		}
	}
	return nil
}

func (s *experimentService) DeleteExperiment(
	ctx context.Context,
	req *proto.DeleteExperimentRequest,
) (*proto.DeleteExperimentResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err = validateDeleteExperimentRequest(req); err != nil {
		return nil, err
	}

	var experimentPb *domain.Experiment
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		// The row is locked before it is read, as in UpdateExperiment: the
		// deletion writes the whole row, and must not write back the status
		// that the experiment had before an update that stopped it.
		experiment, err := s.experimentStorage.GetExperimentForUpdate(ctxWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			s.logger.Error(
				"Failed to get experiment",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", req.EnvironmentId),
					zap.String("experimentId", req.Id),
				)...,
			)
			return err
		}
		if experiment.Kind == proto.Experiment_HOLDOUT {
			return statusExperimentOwnedByHoldoutGroup.Err()
		}
		experimentPb = experiment

		err = experiment.SetDeleted()
		if err != nil {
			s.logger.Error(
				"Failed to set deleted",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", req.EnvironmentId),
					zap.String("experimentId", req.Id),
				)...,
			)
			return err
		}

		return s.experimentStorage.UpdateExperiment(ctxWithTx, experiment, req.EnvironmentId)
	})
	if err != nil {
		if errors.Is(err, statusExperimentOwnedByHoldoutGroup.Err()) {
			return nil, statusExperimentOwnedByHoldoutGroup.Err()
		}
		s.logger.Error(
			"Failed to delete experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("experimentId", req.Id),
			)...,
		)
		if errors.Is(err, v2es.ErrExperimentNotFound) ||
			errors.Is(err, v2es.ErrExperimentUnexpectedAffectedRows) {
			return nil, statusExperimentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}

	event, err := domainevent.NewEvent(
		editor,
		eventproto.Event_EXPERIMENT,
		req.Id,
		eventproto.Event_EXPERIMENT_DELETED,
		&eventproto.ExperimentDeletedEvent{
			Id: req.Id,
		},
		req.EnvironmentId,
		nil,
		experimentPb,
	)
	if err != nil {
		s.logger.Error(
			"Failed to create event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("experimentId", req.Id),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("experimentId", req.Id),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}

	return &proto.DeleteExperimentResponse{}, nil
}

func validateDeleteExperimentRequest(req *proto.DeleteExperimentRequest) error {
	if req.Id == "" {
		return statusExperimentIDRequired.Err()
	}
	return nil
}
