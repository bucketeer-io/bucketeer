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
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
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
	// statusFeatureChanged asks the caller to create the experiment again:
	// the flag was changed while the experiment was being created.
	statusFeatureChanged = api.NewGRPCStatus(
		pkgErr.NewErrorAborted(
			pkgErr.ExperimentPackageName,
			"feature flag was changed while the experiment was being created",
		).WithMessageKey("ExperimentFeatureFlagChanged"))
)

// checkFeatureAcceptsExperiment is the set of checks every new experiment
// passes before it is created, whatever it measures. It rejects the
// experiment when:
//   - the flag is disabled: it serves the off variation to everyone, and it
//     cannot be enabled from the console once the experiment locks it;
//   - the flag has a waiting or running progressive rollout, which changes
//     the flag while the experiment runs.
//
// The schedules of the flag are checked in the transaction that creates the
// experiment, which also rejects the experiment when the flag was changed
// after these checks: see checkNoScheduleBeforeStop and lockUnchangedFlag.
func (s *experimentService) checkFeatureAcceptsExperiment(
	ctx context.Context,
	feature *featureproto.Feature,
	environmentID string,
) error {
	if !feature.Enabled {
		return statusFeatureDisabled.Err()
	}
	return s.checkNoWaitingOrRunningProgressiveRollout(ctx, feature.Id, environmentID)
}

// lockFlag takes the row lock of the flag, which the transaction then holds
// until it ends, and returns the flag as it is under the lock. It must be the
// first read of the transaction.
//
// The lock is what makes a check and the write of the experiment one step.
// The period of the experiment is checked under it, and so are the schedules
// of the flag. Creating or changing a schedule takes the same lock before it
// looks at the experiments of the flag, and so does every write that changes
// the flag. Of two such writes at the same moment, the second waits for the
// first to commit and then sees it. Without the lock both could look before
// either had written, and both would be accepted.
//
// It comes first because of what a transaction can see. A plain read can see
// only what was committed before the first plain read of its transaction, so
// a transaction that read before it waited for the lock would not see what
// the other one committed in the meantime.
//
// A flag that does not exist has nothing to lock, and the flag returned is
// nil. An error is returned as it is, for the caller to log and convert.
func (s *experimentService) lockFlag(
	ctx context.Context,
	featureID, environmentID string,
) (*featuredomain.Feature, error) {
	feature, err := s.featureStorage.GetFeatureForUpdate(ctx, featureID, environmentID)
	if err != nil {
		if errors.Is(err, v2fs.ErrFeatureNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return feature, nil
}

// lockUnchangedFlag is lockFlag for the transaction that creates an
// experiment. It rejects the experiment when the flag is no longer at the
// version the experiment was built from.
//
// CreateExperiment reads the flag before its transaction, and checks and
// builds the experiment from that read. A flag trigger or an auto operation
// that changes the flag after the read looks for the experiments to stop
// once its change is committed, and finds none when the experiment is
// written later. The experiment would stay, unstopped, on a flag that is not
// the one it was checked against. Every change of a flag increments its
// version, so under the lock the version tells whether the flag changed
// since the read: a change either is committed before the lock is taken,
// and is seen here, or waits for the lock, and then finds the experiment.
//
// Deleting a flag is the one write that does not increment the version: it
// only marks the row as deleted. A flag that is marked so is not found, like
// a flag whose row is gone, whether it was deleted since the read or before.
func (s *experimentService) lockUnchangedFlag(
	ctx context.Context,
	featureID, environmentID string,
	version int32,
) error {
	feature, err := s.lockFlag(ctx, featureID, environmentID)
	if err != nil {
		return err
	}
	if feature == nil || feature.Deleted {
		return statusFeatureNotFound.Err()
	}
	if feature.Version != version {
		return statusFeatureChanged.Err()
	}
	return nil
}

// flagOfPeriodUpdate tells whether the transaction of the update has to lock
// the flag of the experiment, and returns the ID of that flag. It does when
// the update can move the period: the request sets a period, or it changes
// the status to running, which sets the start time to now. A stop leaves the
// period as it is and takes no lock.
//
// UpdateExperiment calls it before its transaction, because the transaction
// must lock the flag before it reads anything, the experiment included: see
// lockFlag. The flag of an experiment never changes, so the ID read here is
// the one the transaction locks. The experiment is read again under the lock.
//
// It answers from the request and from what never changes in an experiment.
// Whether the period really moves is decided in the transaction, on the
// experiment as it is under the lock.
//
// An experiment that does not exist, or that belongs to a holdout group,
// needs no lock: the transaction rejects both. A holdout experiment has no
// flag.
func (s *experimentService) flagOfPeriodUpdate(
	ctx context.Context,
	req *proto.UpdateExperimentRequest,
) (featureID string, lock bool, err error) {
	if !updateCanMovePeriod(req) {
		return "", false, nil
	}
	current, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) {
			return "", false, nil
		}
		s.logger.Error(
			"Failed to get experiment",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("id", req.Id),
			)...,
		)
		return "", false, api.NewGRPCStatus(err).Err()
	}
	if current.Kind == proto.Experiment_HOLDOUT {
		return "", false, nil
	}
	return current.FeatureId, true, nil
}

// updateCanMovePeriod reports whether the request can move the period. A
// period set by the request can. So can a change of the status to running,
// which sets the start time to now. A stop cannot.
func updateCanMovePeriod(req *proto.UpdateExperimentRequest) bool {
	if req.StartAt != nil && req.StopAt != nil {
		return true
	}
	return req.Status != nil && req.Status.Status == proto.Experiment_RUNNING
}

// checkScheduleOnPeriodChange runs the schedule check again when the request
// sets a period and that period moves, for an experiment that is still
// waiting or running. A schedule that was after the old stop time can be
// before the new one.
//
// A status change that moves the start time, as when the experiment starts,
// is never rejected here. The transaction holds the lock of the flag then
// too, for the period check, but a schedule must not keep an experiment from
// starting.
//
// periodSet is true when the request sets a period. It is false when the
// request only starts the experiment, and the schedules are not read.
func (s *experimentService) checkScheduleOnPeriodChange(
	ctx context.Context,
	periodSet bool,
	current, updated *domain.Experiment,
	environmentID string,
) error {
	if !periodSet {
		return nil
	}
	if current.StartAt == updated.StartAt && current.StopAt == updated.StopAt {
		return nil
	}
	if updated.Status != proto.Experiment_WAITING && updated.Status != proto.Experiment_RUNNING {
		return nil
	}
	return s.checkNoScheduleBeforeStop(ctx, updated.FeatureId, environmentID, updated.StopAt)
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
	// The list is scoped to the flag. The flag ID of a rollout is not compared
	// with the one of the request again: MySQL matches an ID without regard
	// to case, so the two can differ in case for the same flag, and such a
	// comparison would skip a rollout of the flag.
	for _, rollout := range resp.ProgressiveRollouts {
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
//
// It runs in the transaction that writes the experiment, after lockFlag. It
// reads the schedules from the storage, on the connection of the transaction,
// and not from the auto ops service: a transaction must not hold its
// connection and the lock of the flag while it waits for another service.
//
// An error that is not the rejection is returned as it is, for the caller to
// log and convert.
func (s *experimentService) checkNoScheduleBeforeStop(
	ctx context.Context,
	featureID, environmentID string,
	stopAt int64,
) error {
	rules, _, err := s.autoOpsRuleStorage.ListAutoOpsRules(ctx, v2as.ListAutoOpsRulesParams{
		EnvironmentID: environmentID,
		FeatureIDs:    []string{featureID},
	})
	if err != nil {
		return err
	}
	// The list is scoped to the flag. The flag ID of a rule is not compared
	// with the one of the experiment again: MySQL matches an ID without
	// regard to case, so the two can differ in case for the same flag, and
	// such a comparison would skip a schedule of the flag.
	for _, rule := range rules {
		if rule.Deleted {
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
			return err
		}
		if next > 0 && next <= stopAt {
			return statusScheduleBeforeExperimentStop.Err()
		}
	}
	return nil
}
