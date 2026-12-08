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
	"github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/stopper"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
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
// A rule of another type is never rejected: nobody knows in advance whether
// an event rate rule fires.
//
// It runs in the transaction that creates the rule and must be its first
// read: see lockFlagAndListExperiments.
func (s *AutoOpsService) checkScheduleAgainstExperiments(
	ctx context.Context,
	rule *domain.AutoOpsRule,
	environmentID string,
) error {
	if rule.OpsType != autoopsproto.OpsType_SCHEDULE {
		return nil
	}
	next, err := s.nextExecutionTime(ctx, rule, environmentID)
	if err != nil {
		return err
	}
	if next == 0 {
		return nil
	}
	experiments, err := s.lockFlagAndListExperiments(ctx, rule.FeatureId, environmentID)
	if err != nil {
		return err
	}
	return checkExecutionAgainstExperiments(next, experiments)
}

// flagOfScheduleUpdate tells whether the transaction of the update has to
// lock the flag of the rule, and returns the ID of that flag. It does for
// every update of a schedule.
//
// An update writes all the clauses of the rule. One that read the rule
// before another update was committed would write the old clauses back, and
// could so restore a clause that runs before an experiment accepted in the
// meantime stops. That holds for an update that only deletes clauses too,
// although such an update is not checked against the experiments. With the
// lock, the second update reads what the first one committed.
//
// UpdateAutoOpsRule calls it before its transaction, because the transaction
// must lock the flag before it reads anything, the rule included: see
// lockFlagAndListExperiments. It answers from what never changes in a rule,
// its flag and its type. A rule that does not exist needs no lock: the
// transaction rejects it. Neither does a rule of another type, which is
// never checked against the experiments.
func (s *AutoOpsService) flagOfScheduleUpdate(
	ctx context.Context,
	req *autoopsproto.UpdateAutoOpsRuleRequest,
) (featureID string, lock bool, err error) {
	rule, err := s.autoOpsStorage.GetAutoOpsRule(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) {
			return "", false, nil
		}
		s.logger.Error(
			"Failed to get auto ops rule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("id", req.Id),
			)...,
		)
		return "", false, api.NewGRPCStatus(err).Err()
	}
	if rule.OpsType != autoopsproto.OpsType_SCHEDULE {
		return "", false, nil
	}
	return rule.FeatureId, true, nil
}

// addsOrChangesDatetimeClause tells whether the request can make a schedule
// run earlier. A request that only deletes clauses cannot.
func addsOrChangesDatetimeClause(req *autoopsproto.UpdateAutoOpsRuleRequest) bool {
	for _, c := range req.DatetimeClauseChanges {
		if c.ChangeType != autoopsproto.ChangeType_DELETE {
			return true
		}
	}
	return false
}

// checkUpdatedScheduleAgainstExperiments is checkScheduleAgainstExperiments
// for a rule that an update has just changed, against the experiments that
// lockFlagAndListExperiments returned at the start of the transaction.
//
// Only an update that adds or changes a clause is checked. An update that
// only deletes clauses cannot make the schedule run earlier, and must stay
// possible on a schedule that already runs before an experiment stops: it is
// how such a schedule is taken out of the way.
func (s *AutoOpsService) checkUpdatedScheduleAgainstExperiments(
	ctx context.Context,
	req *autoopsproto.UpdateAutoOpsRuleRequest,
	updated *domain.AutoOpsRule,
	environmentID string,
	experiments []*experimentproto.Experiment,
) error {
	if len(experiments) == 0 || updated.OpsType != autoopsproto.OpsType_SCHEDULE {
		return nil
	}
	if !addsOrChangesDatetimeClause(req) {
		return nil
	}
	next, err := s.nextExecutionTime(ctx, updated, environmentID)
	if err != nil {
		return err
	}
	return checkExecutionAgainstExperiments(next, experiments)
}

// nextExecutionTime returns the time of the earliest pending execution of a
// schedule, for one-time and recurring clauses alike, so no later execution
// can be before it. It is zero when nothing is pending, for example when the
// recurrence has already ended.
func (s *AutoOpsService) nextExecutionTime(
	ctx context.Context,
	rule *domain.AutoOpsRule,
	environmentID string,
) (int64, error) {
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
		return 0, statusInternal.Err()
	}
	return next, nil
}

// lockFlagAndListExperiments takes the row lock of the flag, which the
// transaction then holds until it ends, and returns the waiting and running
// experiments of the flag. It must be the first read of the transaction.
//
// The lock is what makes the check of a schedule against the experiments of
// its flag and the write of the schedule one step. Creating an experiment, or
// moving its period, takes the same lock before it looks at the schedules of
// the flag, so of a schedule and an experiment that are written at the same
// moment, the second one waits for the first to commit and then sees it.
// Without the lock both could look before either had written, and both would
// be accepted.
//
// It comes first because of what a transaction can see. A plain read can see
// only what was committed before the first plain read of its transaction, so
// a transaction that read before it waited for the lock would not see the
// experiment that was committed in the meantime.
//
// The experiments are read from the storage, on the connection of the
// transaction, and not from the experiment service: a transaction must not
// hold its connection and the lock of the flag while it waits for another
// service.
//
// A flag that does not exist has no experiment, and nothing is locked.
// An error is returned as it is, for the caller to log and convert.
func (s *AutoOpsService) lockFlagAndListExperiments(
	ctx context.Context,
	featureID, environmentID string,
) ([]*experimentproto.Experiment, error) {
	if _, err := s.featureStorage.GetFeatureForUpdate(ctx, featureID, environmentID); err != nil {
		if errors.Is(err, v2fs.ErrFeatureNotFound) {
			return nil, nil
		}
		return nil, err
	}
	experiments, _, _, err := s.experimentStorage.ListExperiments(ctx, v2es.ListExperimentsParams{
		EnvironmentID: environmentID,
		FeatureID:     featureID,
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
		return nil, err
	}
	return experiments, nil
}

// checkExecutionAgainstExperiments rejects a schedule whose next execution,
// when it has one, is at or before the stop time of one of the experiments.
func checkExecutionAgainstExperiments(next int64, experiments []*experimentproto.Experiment) error {
	if next == 0 {
		return nil
	}
	for _, e := range experiments {
		if next <= e.StopAt {
			return statusScheduleBeforeExperimentStop.Err()
		}
	}
	return nil
}

// stopExperimentsAfterFlagChange stops the waiting and running experiments of
// a flag that an auto operation or a progressive rollout has just changed. It
// is called after the flag change is committed and never fails: see
// stopper.Stop.
//
// featureEvent is the event of the flag change. It carries the ID of the flag
// and the version that the change committed. cause is what changed the flag.
func (s *AutoOpsService) stopExperimentsAfterFlagChange(
	ctx context.Context,
	environmentID string,
	featureEvent *eventproto.Event,
	cause stopper.Cause,
) {
	stopper.Stop(ctx, s.experimentClient, s.logger, stopper.FlagChange{
		EnvironmentID: environmentID,
		FeatureID:     featureEvent.EntityId,
		Version:       featureEvent.GetOptions().GetNewVersion(),
		Cause:         cause,
	})
}
