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

	pb "google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	// statusEnrollmentRuleNotFound rejects a target whose rule ID is not the
	// ID of a rule of the flag.
	statusEnrollmentRuleNotFound = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"enrollment target rule is not a rule of the feature flag",
			"EnrollmentTarget",
		).WithMessageKey("EnrollmentRuleNotFound"))
	// statusEnrollmentStrategyNotRollout rejects a target whose strategy is
	// not a rollout. A fixed strategy serves one variation, so an experiment
	// bound to it has nothing to compare.
	statusEnrollmentStrategyNotRollout = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"the strategy of the enrollment target is not a rollout strategy",
		).WithMessageKey("EnrollmentStrategyNotRollout"))
	// statusEnrollmentRolloutServesOneVariation rejects a target whose rollout
	// gives a weight above 0 to fewer than two variations. Like a fixed
	// strategy it serves one variation, and the experiment would have one arm.
	statusEnrollmentRolloutServesOneVariation = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"the rollout strategy of the enrollment target serves fewer than two variations",
		).WithMessageKey("EnrollmentRolloutServesOneVariation"))
	// statusEnrollmentBaseVariationNotInRollout rejects a base variation that
	// the rollout of the target does not serve. A rollout can list a
	// variation with a weight of 0, and the control arm would have no users.
	statusEnrollmentBaseVariationNotInRollout = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"base variation has no weight in the rollout of the enrollment target",
			"BaseVariationID",
		).WithMessageKey("EnrollmentBaseVariationNotInRollout"))
	// statusExperimentPeriodOverlap rejects a period that overlaps the period
	// of another experiment of the flag, when one of the two counts only the
	// users one strategy enrolled.
	statusExperimentPeriodOverlap = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"the period overlaps the period of another experiment of the feature flag that is not finished",
		).WithMessageKey("ExperimentPeriodOverlap"))
	statusEnrollmentRolloutRequired = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgEmpty(
			pkgErr.ExperimentPackageName,
			"rollout strategy is required",
			"RolloutStrategy",
		).WithMessageKey("EnrollmentRolloutRequired"))
	statusEnrollmentRolloutInvalid = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"rollout strategy is not one the feature flag accepts",
			"RolloutStrategy",
		).WithMessageKey("EnrollmentRolloutInvalid"))
	statusEnrollmentRuleDiffers = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"enrollment target rule does not match the experiment",
			"RuleId",
		).WithMessageKey("EnrollmentRuleDiffers"))
	statusEnrollmentNotReplaceable = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"the rollout of the experiment can be replaced only while it is waiting",
		).WithMessageKey("EnrollmentNotReplaceable"))
	statusEnrollmentAndStatus = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"enrollment target cannot be set together with a status",
			"EnrollmentTarget",
		).WithMessageKey("EnrollmentAndStatus"))
	statusRuleVariationStatus = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"rule variation can be set only when the experiment is force-stopped",
			"RuleVariationId",
		).WithMessageKey("RuleVariationStatus"))
	statusRuleVariationNotAccepted = api.NewGRPCStatus(
		pkgErr.NewErrorFailedPrecondition(
			pkgErr.ExperimentPackageName,
			"a variation for the bound strategy can be set only when stopping a running experiment",
		).WithMessageKey("RuleVariationNotAccepted"))
	statusRuleVariationUnknown = api.NewGRPCStatus(
		pkgErr.NewErrorInvalidArgNotMatchFormat(
			pkgErr.ExperimentPackageName,
			"rule variation is not a variation of the feature flag",
			"RuleVariationId",
		).WithMessageKey("RuleVariationUnknown"))
)

// bindEnrollmentTarget applies the enrollment target of a create request to
// the new experiment.
//
// With a target, the variations of the experiment become the ones the bound
// strategy serves. The experiment counts only the users that strategy
// enrolled, so another variation of the flag never gets a user: it would be
// an arm without data in every result, and the calculation of the goal
// values, which waits for every arm to have a conversion, would never run.
//
// Without a target the experiment gets no enrollment, keeps every variation
// of the flag and counts every evaluation of the flag version.
//
// The period is not checked here. It is checked in the transaction that
// inserts the experiment, under the lock of the flag, because another
// experiment of the flag may have an enrollment. The error it returns is the
// one to return to the caller.
func bindEnrollmentTarget(
	experiment *domain.Experiment,
	feature *featureproto.Feature,
	req *proto.CreateExperimentRequest,
) error {
	enrollment, err := newEnrollment(feature, req.EnrollmentTarget, req.BaseVariationId)
	if err != nil {
		return err
	}
	if enrollment != nil {
		experiment.Enrollment = enrollment
		experiment.Variations = servedVariations(feature, enrollment.RolloutStrategy)
	}
	return nil
}

// checkExperimentPeriodChange checks the period of an updated experiment
// against the other experiments of the flag. It does nothing when the update
// leaves the period as it was.
//
// Starting an experiment by hand changes its period: it starts now. The
// caller holds the lock of the flag then and passes the connection of the
// transaction, so the check sees an experiment written while this one waited
// for the lock.
func (s *experimentService) checkExperimentPeriodChange(
	ctx context.Context,
	current, updated *domain.Experiment,
	environmentID string,
) error {
	if current.StartAt == updated.StartAt && current.StopAt == updated.StopAt {
		return nil
	}
	return s.checkExperimentPeriodOverlap(ctx, updated.Experiment, environmentID)
}

// checkExperimentPeriodOverlap returns statusExperimentPeriodOverlap when
// another experiment of the flag that is not finished has a period that
// overlaps the period of the experiment, and one of the two has an
// enrollment.
//
// It runs on the connection of the transaction that writes the experiment,
// after the row of the flag is locked. Which experiments are compared is the
// waiting and running experiments of the flag.
//
// The rows of an evaluation carry the flag version and no experiment ID. An
// experiment with an enrollment counts the rows of its window, so the rows of
// another experiment in that window would be counted as its users, and its
// rows as the users of the other.
func (s *experimentService) checkExperimentPeriodOverlap(
	ctx context.Context,
	experiment *proto.Experiment,
	environmentID string,
) error {
	others, _, _, err := s.experimentStorage.ListExperiments(ctx, v2es.ListExperimentsParams{
		EnvironmentID: environmentID,
		FeatureID:     experiment.FeatureId,
		// An experiment that is not finished is waiting or running.
		Statuses: []proto.Experiment_Status{
			proto.Experiment_WAITING,
			proto.Experiment_RUNNING,
		},
		// The internal experiment of a holdout group is not an experiment of a flag.
		Kinds: []proto.Experiment_Kind{proto.Experiment_KIND_EXPERIMENT},
	})
	if err != nil {
		return err
	}
	if overlapsExperimentWithEnrollment(experiment, others) {
		return statusExperimentPeriodOverlap.Err()
	}
	return nil
}

// newEnrollment returns the enrollment of an experiment created with the
// target. A rollout on the target is the audience and the split the
// experiment runs with: it is checked against the flag, and the variations
// of the flag that it does not list are added with weight 0. A target without
// a rollout takes the rollout of the bound strategy, which then has to be a
// rollout. The sampling seed is the seed the flag has now; the start reads
// it again. Creating writes nothing to the flag.
//
// It returns nil for a nil target, which creates an experiment without an
// enrollment.
func newEnrollment(
	feature *featureproto.Feature,
	target *proto.EnrollmentTarget,
	baseVariationID string,
) (*proto.Enrollment, error) {
	if target == nil {
		return nil, nil
	}
	strategy, ok := enrollmentTargetStrategy(feature, target.RuleId)
	if !ok {
		return nil, statusEnrollmentRuleNotFound.Err()
	}
	var rollout *featureproto.RolloutStrategy
	if target.RolloutStrategy != nil {
		var err error
		rollout, err = rolloutForFlag(feature, target.RolloutStrategy, baseVariationID)
		if err != nil {
			return nil, err
		}
	} else {
		// A target without a rollout takes the rollout the flag has now.
		// The checks are the ones a created experiment has always had.
		if strategy.GetType() != featureproto.Strategy_ROLLOUT || strategy.GetRolloutStrategy() == nil {
			return nil, statusEnrollmentStrategyNotRollout.Err()
		}
		if len(servedVariations(feature, strategy.RolloutStrategy)) < 2 {
			return nil, statusEnrollmentRolloutServesOneVariation.Err()
		}
		if !servesVariation(strategy.RolloutStrategy, baseVariationID) {
			return nil, statusEnrollmentBaseVariationNotInRollout.Err()
		}
		rollout = pb.Clone(strategy.RolloutStrategy).(*featureproto.RolloutStrategy)
	}
	return &proto.Enrollment{
		RuleId:          target.RuleId,
		SamplingSeed:    feature.GetSamplingSeed(),
		RolloutStrategy: rollout,
	}, nil
}

// enrollmentTargetStrategy returns the strategy the rule ID selects: the
// default strategy of the flag for an empty ID, the strategy of the rule
// otherwise. The second value is false when the flag has no rule with the ID.
func enrollmentTargetStrategy(feature *featureproto.Feature, ruleID string) (*featureproto.Strategy, bool) {
	if ruleID == "" {
		return feature.GetDefaultStrategy(), true
	}
	for _, rule := range feature.GetRules() {
		if rule.GetId() == ruleID {
			return rule.GetStrategy(), true
		}
	}
	return nil, false
}

// servesVariation reports whether the rollout lists the variation with a
// weight above 0.
func servesVariation(rollout *featureproto.RolloutStrategy, variationID string) bool {
	for _, v := range rollout.GetVariations() {
		if v.GetVariation() == variationID && v.GetWeight() > 0 {
			return true
		}
	}
	return false
}

// servedVariations returns the variations of the flag that the rollout lists
// with a weight above 0, in the order the flag has them. They are the arms
// of an experiment bound to the rollout.
func servedVariations(
	feature *featureproto.Feature,
	rollout *featureproto.RolloutStrategy,
) []*featureproto.Variation {
	served := make([]*featureproto.Variation, 0, len(feature.GetVariations()))
	for _, v := range feature.GetVariations() {
		if servesVariation(rollout, v.GetId()) {
			served = append(served, v)
		}
	}
	return served
}

// overlapsExperimentWithEnrollment reports whether the period of the
// experiment overlaps the period of one of the others, when the experiment or
// that other has an enrollment. Two experiments without an enrollment may
// overlap, as they always could.
//
// Both ends of a period are part of it: an experiment that starts at the
// second another stops overlaps it.
func overlapsExperimentWithEnrollment(experiment *proto.Experiment, others []*proto.Experiment) bool {
	for _, other := range others {
		if other.Id == experiment.Id {
			continue
		}
		if !domain.HasEnrollment(experiment) && !domain.HasEnrollment(other) {
			continue
		}
		if experiment.StartAt <= other.StopAt && other.StartAt <= experiment.StopAt {
			return true
		}
	}
	return false
}
