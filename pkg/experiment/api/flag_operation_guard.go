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

	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	autoopsdomain "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// An experiment measures a flag whose state stays the same until the
// experiment ends. The statuses below reject an experiment on a flag that is
// off, or that an operation already planned on the flag would change before
// the experiment ends.
var (
	statusFeatureDisabled = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"feature flag is disabled",
		).WithMessageKey("ExperimentFeatureFlagDisabled"))
	statusWaitingOrRunningProgressiveRolloutExists = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"feature flag has a waiting or running progressive rollout",
		).WithMessageKey("ExperimentWaitingOrRunningProgressiveRolloutExists"))
	statusScheduleBeforeExperimentStop = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"feature flag has a scheduled operation that runs before the experiment stops",
		).WithMessageKey("ExperimentScheduledOperationBeforeStop"))
)

// checkFeatureAcceptsExperiment is the set of checks every new experiment
// passes, whatever it measures. It rejects the experiment when:
//   - the flag is disabled: it serves the off variation to everyone, and it
//     cannot be enabled from the console once the experiment locks it;
//   - the flag has a waiting or running progressive rollout, which changes
//     the flag while the experiment runs;
//   - the flag has a schedule that runs before the experiment stops.
func (s *experimentService) checkFeatureAcceptsExperiment(
	ctx context.Context,
	feature *featureproto.Feature,
	environmentID string,
	stopAt int64,
) error {
	if !feature.Enabled {
		return statusFeatureDisabled.Err()
	}
	if err := s.checkNoWaitingOrRunningProgressiveRollout(ctx, feature.Id, environmentID); err != nil {
		return err
	}
	return s.checkNoScheduleBeforeStop(ctx, feature.Id, environmentID, stopAt)
}

// checkScheduleOnPeriodChange runs the schedule check again when the request
// moves the period of an experiment that is still waiting or running, because
// a schedule that was after the old stop time can be before the new one.
// Only a period set by the request counts. A status change that moves the
// start time, as when the experiment starts, is never rejected here.
//
// It runs before the transaction that updates the experiment, and reads the
// experiment on its own, so that the transaction does not hold its database
// connection while this check waits for the auto ops service. It only answers
// whether a schedule is in the way: an experiment that is missing, or that
// the request cannot update, is left to the transaction to reject.
func (s *experimentService) checkScheduleOnPeriodChange(
	ctx context.Context,
	req *proto.UpdateExperimentRequest,
) error {
	if req.StartAt == nil || req.StopAt == nil {
		return nil
	}
	current, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) {
			return nil
		}
		s.logger.Error(
			"Failed to get experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("id", req.Id),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	if current.Kind == proto.Experiment_HOLDOUT {
		return nil
	}
	if req.StartAt.Value == current.StartAt && req.StopAt.Value == current.StopAt {
		return nil
	}
	// The experiment as the request would leave it. Update returns a copy.
	updated, err := current.Update(
		req.Name,
		req.Description,
		req.StartAt,
		req.StopAt,
		req.Status,
		req.Archived,
	)
	if err != nil {
		return nil
	}
	if updated.Status != proto.Experiment_WAITING && updated.Status != proto.Experiment_RUNNING {
		return nil
	}
	return s.checkNoScheduleBeforeStop(ctx, updated.FeatureId, req.EnvironmentId, updated.StopAt)
}

func (s *experimentService) checkNoWaitingOrRunningProgressiveRollout(
	ctx context.Context,
	featureID, environmentID string,
) error {
	resp, err := s.autoOpsClient.ListProgressiveRollouts(ctx, &autoopsproto.ListProgressiveRolloutsRequest{
		EnvironmentId: environmentID,
		FeatureIds:    []string{featureID},
	})
	if err != nil {
		s.logger.Error(
			"Failed to list progressive rollouts",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", featureID),
			)...,
		)
		return statusInternal.Err()
	}
	for _, rollout := range resp.ProgressiveRollouts {
		// The feature id is compared here as well, so that a rollout of
		// another flag can never reject the experiment.
		if rollout.FeatureId != featureID {
			continue
		}
		if rollout.Status == autoopsproto.ProgressiveRollout_WAITING ||
			rollout.Status == autoopsproto.ProgressiveRollout_RUNNING {
			return statusWaitingOrRunningProgressiveRolloutExists.Err()
		}
	}
	return nil
}

// checkNoScheduleBeforeStop rejects when a waiting or running schedule of the
// flag still has an execution at or before stopAt. An event rate rule is not
// checked: nobody knows in advance whether it fires.
func (s *experimentService) checkNoScheduleBeforeStop(
	ctx context.Context,
	featureID, environmentID string,
	stopAt int64,
) error {
	resp, err := s.autoOpsClient.ListAutoOpsRules(ctx, &autoopsproto.ListAutoOpsRulesRequest{
		EnvironmentId: environmentID,
		FeatureIds:    []string{featureID},
	})
	if err != nil {
		s.logger.Error(
			"Failed to list auto ops rules",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", featureID),
			)...,
		)
		return statusInternal.Err()
	}
	for _, rule := range resp.AutoOpsRules {
		if rule.FeatureId != featureID || rule.Deleted {
			continue
		}
		if rule.OpsType != autoopsproto.OpsType_SCHEDULE {
			continue
		}
		if rule.AutoOpsStatus != autoopsproto.AutoOpsStatus_WAITING &&
			rule.AutoOpsStatus != autoopsproto.AutoOpsStatus_RUNNING {
			continue
		}
		// The next execution is the earliest one that is still pending. It is
		// zero when every clause of the rule has been executed.
		next, err := (&autoopsdomain.AutoOpsRule{AutoOpsRule: rule}).GetNextExecutionTime()
		if err != nil {
			s.logger.Error(
				"Failed to get the next execution time of the auto ops rule",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", environmentID),
					zap.String("featureId", featureID),
					zap.String("autoOpsRuleId", rule.Id),
				)...,
			)
			return statusInternal.Err()
		}
		if next > 0 && next <= stopAt {
			return statusScheduleBeforeExperimentStop.Err()
		}
	}
	return nil
}
