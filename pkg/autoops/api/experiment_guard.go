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

	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/stopper"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// statusScheduleBeforeExperimentStop rejects a schedule that would change
// the flag while an experiment of the flag is waiting or running.
var statusScheduleBeforeExperimentStop = api.NewGRPCStatus(
	pkgErr.NewErrorFailedPrecondition(
		pkgErr.AutoopsPackageName,
		"the schedule runs before a waiting or running experiment of the feature flag stops",
	).WithMessageKey("AutoOpsScheduleBeforeExperimentStop"))

// checkScheduleAgainstExperiments rejects a schedule whose next execution is
// at or before the stop time of a waiting or running experiment of the flag.
// An experiment measures a flag that stays as it is until the experiment
// ends, and a schedule is known in advance to change it.
//
// The next execution is the earliest pending one, for a one-time clause and
// for a recurring clause alike, so a later execution cannot be before it.
// It is zero when nothing is pending, for example when the recurrence has
// already ended.
//
// A rule of another type is never rejected: nobody knows in advance whether
// an event rate rule fires.
func (s *AutoOpsService) checkScheduleAgainstExperiments(
	ctx context.Context,
	rule *domain.AutoOpsRule,
	environmentID string,
) error {
	if rule.OpsType != autoopsproto.OpsType_SCHEDULE {
		return nil
	}
	next, err := rule.GetNextExecutionTime()
	if err != nil {
		s.logger.Error(
			"Failed to get the next execution time of the auto ops rule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", rule.FeatureId),
			)...,
		)
		return statusInternal.Err()
	}
	if next == 0 {
		return nil
	}
	resp, err := s.experimentClient.ListExperiments(ctx, &experimentproto.ListExperimentsRequest{
		FeatureId:     rule.FeatureId,
		EnvironmentId: environmentID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		// An experiment whose kind is HOLDOUT is internal to a holdout group
		// and does not lock the flag.
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	})
	if err != nil {
		s.logger.Error(
			"Failed to list experiments",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", rule.FeatureId),
			)...,
		)
		return statusInternal.Err()
	}
	for _, e := range resp.Experiments {
		if next <= e.StopAt {
			return statusScheduleBeforeExperimentStop.Err()
		}
	}
	return nil
}

// stopExperimentsAfterFlagChange stops the waiting and running experiments of
// a flag that an auto operation has just enabled or disabled. It is called
// after the flag change is committed and never fails: see stopper.Stop.
//
// featureEvent is the event of the flag change. It carries the ID of the flag
// and the version that the change committed.
func (s *AutoOpsService) stopExperimentsAfterFlagChange(
	ctx context.Context,
	environmentID string,
	featureEvent *eventproto.Event,
) {
	stopper.Stop(ctx, s.experimentClient, s.logger, stopper.FlagChange{
		EnvironmentID: environmentID,
		FeatureID:     featureEvent.EntityId,
		Version:       featureEvent.GetOptions().GetNewVersion(),
		Cause:         stopper.CauseAutoOperation,
	})
}
