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
	"fmt"

	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// checkExperimentFlagLock rejects a flag update that a waiting or running
// experiment does not allow. A running experiment whose latest iteration is
// waiting or running rejects every update. A waiting experiment, or a running
// one between iterations, rejects archiving the flag, deleting the rule it is
// bound to, and deleting a variation it uses.
//
// The caller holds the lock of the flag. The experiments are read from the
// storage on that connection, so an experiment committed while this update
// waited for the lock is seen, and no request is made while the lock is held.
func (s *FeatureService) checkExperimentFlagLock(
	ctx context.Context,
	feature *featureproto.Feature,
	req *featureproto.UpdateFeatureRequest,
) error {
	experiments, _, _, err := s.experimentStorage.ListExperiments(ctx, v2es.ListExperimentsParams{
		EnvironmentID: req.EnvironmentId,
		FeatureID:     feature.Id,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{experimentproto.Experiment_KIND_EXPERIMENT},
	})
	if err != nil {
		return err
	}
	var running *experimentproto.Experiment
	waiting := make([]*experimentproto.Experiment, 0, len(experiments))
	for _, experiment := range experiments {
		if experiment.GetDeleted() {
			continue
		}
		if experiment.Status == experimentproto.Experiment_RUNNING {
			active, err := s.hasActiveIteration(ctx, experiment, req.EnvironmentId)
			if err != nil {
				return err
			}
			if active {
				if running == nil {
					running = experiment
				}
				continue
			}
			waiting = append(waiting, experiment)
			continue
		}
		if experiment.Status == experimentproto.Experiment_WAITING {
			waiting = append(waiting, experiment)
		}
	}
	if running != nil {
		return experimentUpdateRejected(running)
	}
	if len(waiting) == 0 {
		return nil
	}
	if req.Archived != nil && req.Archived.Value && !feature.Archived {
		return experimentArchiveRejected(waiting[0])
	}
	for _, change := range req.RuleChanges {
		if change.GetChangeType() != featureproto.ChangeType_DELETE {
			continue
		}
		ruleID := change.GetRule().GetId()
		for _, experiment := range waiting {
			bound := experiment.GetEnrollment().GetRuleId()
			if bound != "" && bound == ruleID {
				return experimentRuleDeletionRejected(experiment)
			}
		}
	}
	for _, change := range req.VariationChanges {
		if change.GetChangeType() != featureproto.ChangeType_DELETE {
			continue
		}
		variationID := change.GetVariation().GetId()
		for _, experiment := range waiting {
			if waitingExperimentUsesVariation(experiment, variationID) {
				return experimentVariationDeletionRejected(experiment, variationID)
			}
		}
	}
	return nil
}

// hasActiveIteration reports whether the latest iteration of a running
// experiment is waiting or running. One without iterations, or whose stopped
// iteration has no snapshot, stays locked.
func (s *FeatureService) hasActiveIteration(
	ctx context.Context,
	experiment *experimentproto.Experiment,
	environmentID string,
) (bool, error) {
	iterations, err := s.experimentStorage.ListExperimentIterations(ctx, experiment.Id, environmentID)
	if err != nil {
		return false, err
	}
	if len(iterations) == 0 {
		return true, nil
	}
	last := iterations[len(iterations)-1]
	switch last.Status {
	case experimentproto.Experiment_WAITING, experimentproto.Experiment_RUNNING:
		return true, nil
	}
	// Without a snapshot, the next start records the flag as this iteration's.
	return last.FeatureSnapshot == nil, nil
}

// waitingExperimentUsesVariation reports whether a waiting experiment counts
// the variation or serves it to the users its audience leaves out.
func waitingExperimentUsesVariation(experiment *experimentproto.Experiment, variationID string) bool {
	for _, variation := range experiment.Variations {
		if variation.GetId() == variationID {
			return true
		}
	}
	audience := experiment.GetEnrollment().GetRolloutStrategy().GetAudience()
	if audience == nil || audience.Percentage < 1 || audience.Percentage > 99 {
		return false
	}
	return audience.DefaultVariation == variationID
}

func experimentMetadata(experiment *experimentproto.Experiment) map[string]string {
	return map[string]string{
		"experimentId":   experiment.Id,
		"experimentName": experiment.Name,
	}
}

func experimentUpdateRejected(experiment *experimentproto.Experiment) error {
	return pkgErr.NewErrorFailedPrecondition(
		pkgErr.FeaturePackageName,
		fmt.Sprintf(
			"feature flag cannot be updated while experiment %q (%s) is running",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("HasRunningExperiment").WithEmbeddedKeyValues(experimentMetadata(experiment))
}

func experimentArchiveRejected(experiment *experimentproto.Experiment) error {
	return pkgErr.NewErrorFailedPrecondition(
		pkgErr.FeaturePackageName,
		fmt.Sprintf(
			"feature flag cannot be archived while experiment %q (%s) is waiting",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("WaitingExperimentBlocksArchive").WithEmbeddedKeyValues(experimentMetadata(experiment))
}

func experimentRuleDeletionRejected(experiment *experimentproto.Experiment) error {
	return pkgErr.NewErrorFailedPrecondition(
		pkgErr.FeaturePackageName,
		fmt.Sprintf(
			"rule cannot be deleted while experiment %q (%s) is waiting",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("WaitingExperimentBlocksRuleDeletion").WithEmbeddedKeyValues(experimentMetadata(experiment))
}

func experimentVariationDeletionRejected(experiment *experimentproto.Experiment, variationID string) error {
	values := experimentMetadata(experiment)
	values["variationId"] = variationID
	return pkgErr.NewErrorVariationInUse(
		pkgErr.FeaturePackageName,
		pkgErr.ErrorTypeVariationInUseByExperiment,
		fmt.Sprintf(
			"variation cannot be deleted while experiment %q (%s) is waiting",
			experiment.Name, experiment.Id,
		),
		values,
	)
}
