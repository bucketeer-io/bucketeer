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
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.uber.org/zap"
	pb "google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/uuid"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	statusIterationNotPaused = api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		"a new iteration can only start while the experiment is running and its last iteration is stopped",
	))
	statusIterationStopAtInvalid = api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		"the iteration must stop after now and not later than the experiment",
	))
	statusIterationStartTooSoon = api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		"a new iteration must start after the second its previous iteration stopped",
	))
)

// Iterations are not served until the backend for them ships.
var statusIterationUnimplemented = status.Error(codes.Unimplemented, "experiment: iterations are not available yet")

func snapshotOf(feature *featureproto.Feature) *proto.FeatureSnapshot {
	return &proto.FeatureSnapshot{
		Variations:      feature.Variations,
		Rules:           feature.Rules,
		DefaultStrategy: feature.DefaultStrategy,
		SamplingSeed:    feature.SamplingSeed,
	}
}

func latestIteration(iterations []*proto.ExperimentIteration) *proto.ExperimentIteration {
	if len(iterations) == 0 {
		return nil
	}
	return iterations[len(iterations)-1]
}

func iterationActive(it *proto.ExperimentIteration) bool {
	return it != nil && (it.Status == proto.Experiment_WAITING || it.Status == proto.Experiment_RUNNING)
}

// createFirstIteration stores iteration 1 of a new experiment as waiting.
func (s *experimentService) createFirstIteration(
	ctx context.Context,
	experiment *domain.Experiment,
	feature *featureproto.Feature,
	environmentID string,
) error {
	now := time.Now().Unix()
	return s.experimentStorage.CreateExperimentIteration(ctx, &proto.ExperimentIteration{
		Id:              experiment.Id,
		ExperimentId:    experiment.Id,
		Sequence:        1,
		FeatureVersion:  experiment.FeatureVersion,
		FeatureSnapshot: snapshotOf(feature),
		Enrollment:      experiment.Enrollment,
		Status:          proto.Experiment_WAITING,
		StartAt:         experiment.StartAt,
		StopAt:          experiment.StopAt,
		CreatedBy:       experiment.Maintainer,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, environmentID)
}

func (s *experimentService) StartExperimentIteration(
	ctx context.Context,
	req *proto.StartExperimentIterationRequest,
) (*proto.StartExperimentIterationResponse, error) {
	editor, err := s.checkEnvironmentRole(ctx, accountproto.AccountV2_Role_Environment_EDITOR, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if req.Id == "" {
		return nil, statusExperimentIDRequired.Err()
	}
	current, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		return nil, s.iterationError(ctx, err, req.EnvironmentId)
	}
	// The flag ID of a holdout experiment is its holdout group.
	if current.Kind == proto.Experiment_HOLDOUT {
		return nil, statusExperimentOwnedByHoldoutGroup.Err()
	}
	var started *proto.ExperimentIteration
	var events []*eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		feature, err := s.lockFlag(ctxWithTx, current.FeatureId, req.EnvironmentId)
		if err != nil {
			return err
		}
		if feature == nil || feature.Deleted {
			return statusFeatureNotFound.Err()
		}
		experiment, err := s.experimentStorage.GetExperimentForUpdate(ctxWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if experiment.Kind == proto.Experiment_HOLDOUT {
			return statusExperimentOwnedByHoldoutGroup.Err()
		}
		iterations, err := s.experimentStorage.ListExperimentIterations(ctxWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		last := latestIteration(iterations)
		if experiment.Status != proto.Experiment_RUNNING || last == nil || iterationActive(last) {
			return statusIterationNotPaused.Err()
		}
		now := time.Now().Unix()
		if now <= last.StoppedAt {
			return statusIterationStartTooSoon.Err()
		}
		stopAt := req.StopAt
		if stopAt == 0 {
			stopAt = experiment.StopAt
		}
		if stopAt <= now || stopAt > experiment.StopAt {
			return statusIterationStopAtInvalid.Err()
		}
		updated := &domain.Experiment{Experiment: pb.Clone(experiment.Experiment).(*proto.Experiment)}
		updated.Enrollment, err = newEnrollment(feature.Feature, req.EnrollmentTarget, experiment.BaseVariationId)
		if err != nil {
			return err
		}
		if err := s.checkExperimentPeriodOverlap(ctxWithTx, updated.Experiment, req.EnvironmentId); err != nil {
			return err
		}
		if req.ResetSamplingSeed {
			if err := s.runningExperimentNeedsTheFlagVersion(ctxWithTx, updated, req.EnvironmentId); err != nil {
				return err
			}
			next := &featuredomain.Feature{Feature: pb.Clone(feature.Feature).(*featureproto.Feature)}
			if err := next.ResetSamplingSeed(); err != nil {
				return err
			}
			if err := next.IncrementVersion(); err != nil {
				return err
			}
			if err := s.featureStorage.UpdateFeature(ctxWithTx, next, req.EnvironmentId); err != nil {
				return err
			}
			featureEvent, err := domainevent.NewEvent(
				editor,
				eventproto.Event_FEATURE,
				next.Id,
				eventproto.Event_FEATURE_UPDATED,
				&eventproto.FeatureUpdatedEvent{Id: next.Id},
				req.EnvironmentId,
				next.Feature,
				feature.Feature,
				domainevent.WithComment(fmt.Sprintf(
					"Sampling seed reset for iteration %d of experiment %q (%s)",
					last.Sequence+1, experiment.Name, experiment.Id,
				)),
				domainevent.WithNewVersion(next.Version),
			)
			if err != nil {
				return err
			}
			events = append(events, featureEvent)
			feature = next
		}
		// The same checks and rollout write as starting the experiment.
		flagEvent, err := s.startOnFlag(ctxWithTx, editor, feature, updated, req.EnvironmentId)
		if err != nil {
			return err
		}
		if flagEvent != nil {
			events = append(events, flagEvent)
			if feature, err = s.featureStorage.GetFeature(ctxWithTx, feature.Id, req.EnvironmentId); err != nil {
				return err
			}
		}
		id, err := uuid.NewUUID()
		if err != nil {
			return err
		}
		started = &proto.ExperimentIteration{
			Id:                id.String(),
			ExperimentId:      experiment.Id,
			Sequence:          last.Sequence + 1,
			FeatureVersion:    updated.FeatureVersion,
			FeatureSnapshot:   snapshotOf(feature.Feature),
			Enrollment:        updated.Enrollment,
			ResetSamplingSeed: req.ResetSamplingSeed,
			Status:            proto.Experiment_RUNNING,
			StartAt:           now,
			StopAt:            stopAt,
			CreatedBy:         editor.Email,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		if err := s.experimentStorage.CreateExperimentIteration(ctxWithTx, started, req.EnvironmentId); err != nil {
			return err
		}
		updated.UpdatedAt = now
		if err := s.experimentStorage.UpdateExperiment(ctxWithTx, updated, req.EnvironmentId); err != nil {
			return err
		}
		event, err := s.iterationEvent(editor, experiment, updated, req.EnvironmentId,
			fmt.Sprintf("Iteration %d started", started.Sequence))
		if err != nil {
			return err
		}
		events = append([]*eventproto.Event{event}, events...)
		return nil
	})
	if err != nil {
		return nil, s.iterationError(ctx, err, req.EnvironmentId)
	}
	var publishErr error
	for _, e := range events {
		if err := s.publishDomainEvent(ctx, e); err != nil && publishErr == nil {
			publishErr = err
		}
	}
	if publishErr != nil {
		return nil, publishErr
	}
	return &proto.StartExperimentIterationResponse{Iteration: started}, nil
}

func (s *experimentService) StopExperimentIteration(
	ctx context.Context,
	req *proto.StopExperimentIterationRequest,
) (*proto.StopExperimentIterationResponse, error) {
	return nil, statusIterationUnimplemented
}

func (s *experimentService) ListExperimentIterations(
	ctx context.Context,
	req *proto.ListExperimentIterationsRequest,
) (*proto.ListExperimentIterationsResponse, error) {
	if _, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER, req.EnvironmentId,
	); err != nil {
		return nil, err
	}
	if req.Id == "" {
		return nil, statusExperimentIDRequired.Err()
	}
	if _, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId); err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) {
			return nil, statusExperimentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	iterations, err := s.experimentStorage.ListExperimentIterations(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		s.logger.Error(
			"Failed to list experiment iterations",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("experimentId", req.Id),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &proto.ListExperimentIterationsResponse{Iterations: iterations}, nil
}

func (s *experimentService) iterationEvent(
	editor *eventproto.Editor,
	before, after *domain.Experiment,
	environmentID, comment string,
) (*eventproto.Event, error) {
	return domainevent.NewEvent(
		editor,
		eventproto.Event_EXPERIMENT,
		after.Id,
		eventproto.Event_EXPERIMENT_UPDATED,
		&eventproto.ExperimentUpdatedEvent{
			Id:          after.Id,
			Name:        after.Name,
			Description: after.Description,
			StartAt:     after.StartAt,
			StopAt:      after.StopAt,
			Status:      after.Status,
		},
		environmentID,
		after.Experiment,
		before.Experiment,
		domainevent.WithComment(comment),
	)
}

func (s *experimentService) iterationError(ctx context.Context, err error, environmentID string) error {
	if errors.Is(err, v2es.ErrExperimentNotFound) || errors.Is(err, v2es.ErrExperimentUnexpectedAffectedRows) {
		return statusExperimentNotFound.Err()
	}
	for _, st := range []error{
		statusIterationNotPaused.Err(),
		statusIterationStopAtInvalid.Err(),
		statusIterationStartTooSoon.Err(),
		statusExperimentPeriodOverlap.Err(),
		statusExperimentOwnedByHoldoutGroup.Err(),
		statusFeatureNotFound.Err(),
	} {
		if errors.Is(err, st) {
			return st
		}
	}
	s.logger.Error(
		"Failed to change experiment iteration",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("environmentId", environmentID),
		)...,
	)
	return api.NewGRPCStatus(err).Err()
}
