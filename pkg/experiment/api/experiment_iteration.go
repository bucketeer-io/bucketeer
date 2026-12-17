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
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	statusIterationNotRunning = api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		"no iteration of the experiment is running",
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

// syncIterationOnUpdate keeps the last iteration in step with an experiment
// update: the period of a waiting experiment, its start, and its stop.
func (s *experimentService) syncIterationOnUpdate(
	ctx context.Context,
	before, after *domain.Experiment,
	environmentID string,
) error {
	if after.Kind == proto.Experiment_HOLDOUT {
		return nil
	}
	iterations, err := s.experimentStorage.ListExperimentIterations(ctx, after.Id, environmentID)
	if err != nil {
		return err
	}
	it := latestIteration(iterations)
	if it == nil {
		return nil
	}
	now := time.Now().Unix()
	persisted := pb.Clone(it).(*proto.ExperimentIteration)
	if before.Status == proto.Experiment_WAITING && it.Status == proto.Experiment_WAITING {
		it.StartAt = after.StartAt
		it.StopAt = after.StopAt
		it.FeatureVersion = after.FeatureVersion
		it.Enrollment = after.Enrollment
		if after.Status == proto.Experiment_RUNNING {
			feature, err := s.featureStorage.GetFeature(ctx, after.FeatureId, environmentID)
			if err != nil {
				return err
			}
			it.Status = proto.Experiment_RUNNING
			it.FeatureSnapshot = snapshotOf(feature.Feature)
		}
	}
	stopped := after.Status == proto.Experiment_STOPPED || after.Status == proto.Experiment_FORCE_STOPPED
	if stopped && before.Status != after.Status && iterationActive(it) {
		it.Status = after.Status
		it.StoppedAt = after.StoppedAt
		if it.StoppedAt == 0 {
			it.StoppedAt = now
		}
	}
	// An unchanged row would update nothing and read as missing.
	if pb.Equal(persisted, it) {
		return nil
	}
	it.UpdatedAt = now
	return s.experimentStorage.UpdateExperimentIteration(ctx, it, environmentID)
}

func (s *experimentService) StartExperimentIteration(
	ctx context.Context,
	req *proto.StartExperimentIterationRequest,
) (*proto.StartExperimentIterationResponse, error) {
	return nil, statusIterationUnimplemented
}

func (s *experimentService) StopExperimentIteration(
	ctx context.Context,
	req *proto.StopExperimentIterationRequest,
) (*proto.StopExperimentIterationResponse, error) {
	editor, err := s.checkEnvironmentRole(ctx, accountproto.AccountV2_Role_Environment_EDITOR, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if req.Id == "" {
		return nil, statusExperimentIDRequired.Err()
	}
	var stopped *proto.ExperimentIteration
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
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
		if experiment.Status != proto.Experiment_RUNNING || last == nil || last.Status != proto.Experiment_RUNNING {
			return statusIterationNotRunning.Err()
		}
		now := time.Now().Unix()
		last.Status = proto.Experiment_FORCE_STOPPED
		last.StoppedAt = now
		last.UpdatedAt = now
		if err := s.experimentStorage.UpdateExperimentIteration(ctxWithTx, last, req.EnvironmentId); err != nil {
			return err
		}
		stopped = last
		event, err = s.iterationEvent(editor, experiment, experiment, req.EnvironmentId,
			fmt.Sprintf("Iteration %d stopped", last.Sequence))
		return err
	})
	if err != nil {
		return nil, s.iterationError(ctx, err, req.EnvironmentId)
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &proto.StopExperimentIterationResponse{Iteration: stopped}, nil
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
		statusIterationNotRunning.Err(),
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
