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

package experiment

import (
	"context"
	"time"

	"go.uber.org/zap"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	listRequestSize = 500
)

type experimentStatusUpdater struct {
	environmentClient environmentclient.Client
	experimentClient  experimentclient.Client
	opts              *jobs.Options
	logger            *zap.Logger
}

func NewExperimentStatusUpdater(
	environmentClient environmentclient.Client,
	experimentClient experimentclient.Client,
	opts ...jobs.Option) jobs.Job {

	dopts := &jobs.Options{
		Timeout: 1 * time.Minute,
		Logger:  zap.NewNop(),
	}
	for _, opt := range opts {
		opt(dopts)
	}
	return &experimentStatusUpdater{
		environmentClient: environmentClient,
		experimentClient:  experimentClient,
		opts:              dopts,
		logger:            dopts.Logger.Named("status-updater"),
	}
}

func (u *experimentStatusUpdater) Run(ctx context.Context) (lastErr error) {
	startTime := time.Now()
	defer func() {
		jobs.RecordJob(jobs.JobExperimentStatusUpdater, lastErr, time.Since(startTime))
	}()

	ctx, cancel := context.WithTimeout(ctx, u.opts.Timeout)
	defer cancel()
	environments, err := u.listEnvironments(ctx)
	if err != nil {
		u.logger.Error("Failed to list environments", zap.Error(err))
		lastErr = err
		return
	}
	for _, env := range environments {
		experiments, err := u.listExperiments(ctx, env.Id)
		if err != nil {
			u.logger.Error("Failed to list experiments", zap.Error(err),
				zap.String("environmentId", env.Id),
			)
			lastErr = err
			continue
		}
		for _, e := range experiments {
			if err = u.updateStatus(ctx, env.Id, e); err != nil {
				lastErr = err
			}
		}
	}
	return
}

func (u *experimentStatusUpdater) updateStatus(
	ctx context.Context,
	environmentId string,
	experiment *experimentproto.Experiment,
) error {
	if experiment.Status == experimentproto.Experiment_WAITING {
		// A waiting experiment whose stop time has passed never ran. Ask to
		// stop it instead of starting it, so its rollout is never written
		// onto the flag. The list is a snapshot: the server stops it only
		// when the locked row is still waiting and expired, and then stores
		// the stop as force-stopped so the analytics caches do not read an
		// experiment that never ran.
		if experiment.StopAt > 0 && experiment.StopAt <= time.Now().Unix() {
			return u.updateToStopped(ctx, environmentId, experiment, experimentproto.Experiment_STOPPED)
		}
		if err := u.updateToRunning(ctx, environmentId, experiment); err != nil {
			return err
		}
		return nil
	}
	if experiment.Status == experimentproto.Experiment_RUNNING {
		if err := u.updateToStopped(ctx, environmentId, experiment, experimentproto.Experiment_STOPPED); err != nil {
			return err
		}
	}
	return nil
}

func (u *experimentStatusUpdater) updateToRunning(
	ctx context.Context,
	environmentId string,
	experiment *experimentproto.Experiment,
) error {
	de := domain.Experiment{Experiment: experiment}
	if err := de.Start(); err != nil {
		if err != domain.ErrExperimentBeforeStart {
			u.logger.Error("Failed to start check if experiment running", zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("id", experiment.Id))
			return err
		}
		return nil
	}
	_, err := u.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		EnvironmentId: environmentId,
		Id:            experiment.Id,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	if err != nil {
		if experimentStartSkipped(err) {
			u.logger.Info("Skipped starting the experiment",
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("id", experiment.Id))
			return nil
		}
		u.logger.Error("Failed to update status to running", zap.Error(err),
			zap.String("environmentId", environmentId),
			zap.String("id", experiment.Id))
		return err
	}
	return nil
}

// experimentStartSkipped reports whether the start was rejected because the
// flag is disabled or the experiment is archived. The experiment stays
// waiting. A disabled flag is tried again after it is enabled. An archived
// experiment is tried again after it is unarchived. Any other rejection is
// a failure of the job.
func experimentStartSkipped(err error) bool {
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.FailedPrecondition {
		return false
	}
	for _, detail := range st.Details() {
		info, ok := detail.(*errdetails.ErrorInfo)
		if !ok {
			continue
		}
		switch info.Metadata["messageKey"] {
		case "ExperimentFeatureFlagDisabled", "ExperimentArchived":
			return true
		}
	}
	return false
}

func (u *experimentStatusUpdater) updateToStopped(
	ctx context.Context,
	environmentId string,
	experiment *experimentproto.Experiment,
	stopped experimentproto.Experiment_Status,
) error {
	de := domain.Experiment{Experiment: experiment}
	if err := de.Finish(); err != nil {
		if err != domain.ErrExperimentBeforeStop {
			u.logger.Error("Failed to end check if experiment running", zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("id", experiment.Id))
			return err
		}
		return nil
	}
	_, err := u.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		EnvironmentId: environmentId,
		Id:            experiment.Id,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: stopped,
		},
	})
	if err != nil {
		u.logger.Error("Failed to update status to stopped", zap.Error(err),
			zap.String("environmentId", environmentId),
			zap.String("id", experiment.Id))
		return err
	}
	return nil
}

func (u *experimentStatusUpdater) listExperiments(
	ctx context.Context,
	environmentId string,
) ([]*experimentproto.Experiment, error) {
	var experiments []*experimentproto.Experiment
	cursor := ""
	for {
		resp, err := u.experimentClient.ListExperiments(ctx, &experimentproto.ListExperimentsRequest{
			PageSize:      listRequestSize,
			Cursor:        cursor,
			EnvironmentId: environmentId,
			Statuses: []experimentproto.Experiment_Status{
				experimentproto.Experiment_WAITING,
				experimentproto.Experiment_RUNNING,
			},
			// An experiment whose kind is HOLDOUT follows its holdout group.
			// The holdout service changes its status, not this job.
			Kinds: []experimentproto.Experiment_Kind{
				experimentproto.Experiment_KIND_EXPERIMENT,
			},
			// An archived experiment is not counted. Starting it would lock
			// the flag for a run that the caches never read.
			Archived: &wrapperspb.BoolValue{Value: false},
		})
		if err != nil {
			return nil, err
		}
		experiments = append(experiments, resp.Experiments...)
		size := len(resp.Experiments)
		if size == 0 || size < listRequestSize {
			return experiments, nil
		}
		cursor = resp.Cursor
	}
}

func (u *experimentStatusUpdater) listEnvironments(ctx context.Context) ([]*environmentproto.EnvironmentV2, error) {
	var environments []*environmentproto.EnvironmentV2
	cursor := ""
	for {
		resp, err := u.environmentClient.ListEnvironmentsV2(ctx, &environmentproto.ListEnvironmentsV2Request{
			PageSize: listRequestSize,
			Cursor:   cursor,
			Archived: &wrapperspb.BoolValue{Value: false},
		})
		if err != nil {
			return nil, err
		}
		environments = append(environments, resp.Environments...)
		environmentSize := len(resp.Environments)
		if environmentSize == 0 || environmentSize < listRequestSize {
			return environments, nil
		}
		cursor = resp.Cursor
	}
}
