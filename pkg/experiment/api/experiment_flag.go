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
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// replaceWaitingRollout sets the rollout and the variations of a waiting
// experiment from the target. The rule stays the one the experiment has.
// The caller holds the lock of the flag, which is the flag the checks read.
func replaceWaitingRollout(
	feature *featuredomain.Feature,
	current, updated *domain.Experiment,
	target *experimentproto.EnrollmentTarget,
) error {
	if current.Status != experimentproto.Experiment_WAITING || !domain.HasEnrollment(current.Experiment) {
		return statusEnrollmentNotReplaceable.Err()
	}
	if target.GetRuleId() != current.Enrollment.GetRuleId() {
		return statusEnrollmentRuleDiffers.Err()
	}
	if target.GetRolloutStrategy() == nil {
		return statusEnrollmentRolloutRequired.Err()
	}
	if feature == nil || feature.Deleted {
		return statusFeatureNotFound.Err()
	}
	rollout, err := rolloutForFlag(feature.Feature, target.RolloutStrategy, updated.BaseVariationId)
	if err != nil {
		return err
	}
	updated.Enrollment = proto.Clone(updated.Enrollment).(*experimentproto.Enrollment)
	updated.Enrollment.RolloutStrategy = rollout
	updated.Variations = servedVariations(feature.Feature, rollout)
	return nil
}

// startOnFlag records the flag the experiment starts on.
//
// An experiment with an enrollment writes its rollout onto the bound
// strategy, then takes the flag version that write produced, the variations
// the rollout serves, and the sampling seed of the flag. An experiment
// without an enrollment writes nothing and takes the version and the
// variations of the locked flag.
//
// A disabled flag rejects the start and the experiment stays waiting. The
// returned event is the flag event to publish after the commit. It is nil
// when the flag was not changed.
func (s *experimentService) startOnFlag(
	ctx context.Context,
	editor *eventproto.Editor,
	feature *featuredomain.Feature,
	updated *domain.Experiment,
	environmentID string,
) (*eventproto.Event, error) {
	// A deleted experiment is absent from the flag lock and the evaluation
	// cache. Starting it would change the flag with nothing to track the write.
	if updated.GetDeleted() {
		return nil, statusExperimentNotFound.Err()
	}
	// An archived experiment is left out of the analytics caches, so a start
	// would install the rollout and lock the flag without counting anyone.
	if updated.GetArchived() {
		return nil, experimentArchived(updated)
	}
	// A waiting experiment whose stop time has passed ends without running.
	// Starting it would set the start at now, after the stop, and write its
	// rollout onto the flag for a window that has no evaluations.
	if updated.StopAt > 0 && updated.StartAt >= updated.StopAt {
		return nil, experimentPeriodEnded(updated)
	}
	if feature == nil || feature.Deleted {
		return nil, statusFeatureNotFound.Err()
	}
	if !feature.Enabled {
		return nil, statusFeatureDisabled.Err()
	}
	if !flagHasVariation(feature.Feature, updated.BaseVariationId) {
		return nil, domain.ErrBaseVariationNotFound
	}
	if !domain.HasEnrollment(updated.Experiment) {
		updated.FeatureVersion = feature.Version
		updated.Variations = feature.Variations
		return nil, nil
	}
	if _, ok := enrollmentTargetStrategy(feature.Feature, updated.Enrollment.RuleId); !ok {
		return nil, statusEnrollmentRuleNotFound.Err()
	}
	rollout, err := alignRollout(feature.Feature, updated.Enrollment.RolloutStrategy)
	if err != nil {
		return nil, err
	}
	if err := acceptRollout(feature.Feature, rollout, updated.BaseVariationId); err != nil {
		return nil, err
	}
	// A new flag version would leave another running experiment, whose window
	// has not ended, counting evaluations that no longer match its version.
	next, err := replaceStrategy(feature, updated.Enrollment.RuleId, rolloutStrategy(rollout))
	if err != nil {
		return nil, err
	}
	if next.Version != feature.Version {
		if err := s.runningExperimentNeedsTheFlagVersion(ctx, updated, environmentID); err != nil {
			return nil, err
		}
	}
	written, event, err := s.writeBoundStrategy(
		ctx, editor, feature, environmentID, updated.Enrollment.RuleId,
		rolloutStrategy(rollout),
		fmt.Sprintf("Experiment %q (%s) started", updated.Name, updated.Id),
	)
	if err != nil {
		return nil, err
	}
	updated.Enrollment = proto.Clone(updated.Enrollment).(*experimentproto.Enrollment)
	updated.Enrollment.RolloutStrategy = rollout
	updated.Enrollment.SamplingSeed = written.GetSamplingSeed()
	updated.FeatureVersion = written.Version
	updated.Variations = servedVariations(written.Feature, rollout)
	return event, nil
}

// stopOnVariation sets the bound strategy to one variation and leaves the
// experiment on the flag version it ran with. running is the locked row
// before this request changes the period. The caller has already checked
// that the experiment is running and has an enrollment. The returned event
// is nil when the flag already served that variation.
func (s *experimentService) stopOnVariation(
	ctx context.Context,
	editor *eventproto.Editor,
	feature *featuredomain.Feature,
	running, updated *domain.Experiment,
	variationID, environmentID string,
) (*eventproto.Event, error) {
	if running.GetDeleted() {
		return nil, statusExperimentNotFound.Err()
	}
	if feature == nil || feature.Deleted {
		return nil, statusFeatureNotFound.Err()
	}
	if !flagHasVariation(feature.Feature, variationID) {
		return nil, statusRuleVariationUnknown.Err()
	}
	// A later experiment on this flag is counted on the version its start
	// stored. Setting a variation increments that version. The request can
	// move the period, so the boundary is the row as it was locked.
	if err := s.laterExperimentOwnsTheStrategy(ctx, running, environmentID); err != nil {
		return nil, err
	}
	_, event, err := s.writeBoundStrategy(
		ctx, editor, feature, environmentID, updated.Enrollment.RuleId,
		fixedStrategy(variationID),
		fmt.Sprintf("Experiment %q (%s) stopped", updated.Name, updated.Id),
	)
	return event, err
}

// writeBoundStrategy replaces the bound strategy and saves the flag when the
// strategy changed. The version stays when the strategy was already the one
// asked for, and then no event is returned.
func (s *experimentService) writeBoundStrategy(
	ctx context.Context,
	editor *eventproto.Editor,
	feature *featuredomain.Feature,
	environmentID, ruleID string,
	strategy *featureproto.Strategy,
	comment string,
) (*featuredomain.Feature, *eventproto.Event, error) {
	updated, err := replaceStrategy(feature, ruleID, strategy)
	if err != nil {
		return nil, nil, err
	}
	if updated.Version == feature.Version {
		return feature, nil, nil
	}
	if err := s.featureStorage.UpdateFeature(ctx, updated, environmentID); err != nil {
		return nil, nil, err
	}
	event, err := domainevent.NewEvent(
		editor,
		eventproto.Event_FEATURE,
		updated.Id,
		eventproto.Event_FEATURE_UPDATED,
		&eventproto.FeatureUpdatedEvent{Id: updated.Id},
		environmentID,
		updated.Feature,
		feature.Feature,
		domainevent.WithComment(comment),
		domainevent.WithNewVersion(updated.Version),
	)
	if err != nil {
		return nil, nil, err
	}
	return updated, event, nil
}

// runningExperimentNeedsTheFlagVersion rejects a start that would change
// the flag while another running experiment has not reached its stop time.
// That experiment is counted on the version stored for its run.
func (s *experimentService) runningExperimentNeedsTheFlagVersion(
	ctx context.Context,
	starting *domain.Experiment,
	environmentID string,
) error {
	others, _, _, err := s.experimentStorage.ListExperiments(ctx, v2es.ListExperimentsParams{
		EnvironmentID: environmentID,
		FeatureID:     starting.FeatureId,
		Statuses:      []experimentproto.Experiment_Status{experimentproto.Experiment_RUNNING},
		Kinds:         []experimentproto.Experiment_Kind{experimentproto.Experiment_KIND_EXPERIMENT},
	})
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, other := range others {
		if other.GetDeleted() || other.GetId() == starting.Id || other.GetStopAt() <= now {
			continue
		}
		return statusLaterExperimentOwnsTheStrategy(other)
	}
	return nil
}

// laterExperimentOwnsTheStrategy rejects a variation stop when another
// running experiment on the same flag has this flag version or a newer one.
// The write gives the flag a new version, and that experiment is counted on
// the version its start stored, whether or not it has an enrollment and
// whichever strategy it is bound to. The start time is not the boundary: a
// period update can move it past the other experiment.
func (s *experimentService) laterExperimentOwnsTheStrategy(
	ctx context.Context,
	running *domain.Experiment,
	environmentID string,
) error {
	if !domain.HasEnrollment(running.Experiment) {
		return nil
	}
	others, _, _, err := s.experimentStorage.ListExperiments(ctx, v2es.ListExperimentsParams{
		EnvironmentID: environmentID,
		FeatureID:     running.FeatureId,
		Statuses:      []experimentproto.Experiment_Status{experimentproto.Experiment_RUNNING},
		Kinds:         []experimentproto.Experiment_Kind{experimentproto.Experiment_KIND_EXPERIMENT},
	})
	if err != nil {
		return err
	}
	for _, other := range others {
		if other.GetDeleted() || other.GetId() == running.Id {
			continue
		}
		if other.GetFeatureVersion() < running.FeatureVersion {
			continue
		}
		return statusLaterExperimentOwnsTheStrategy(other)
	}
	return nil
}

func experimentArchived(experiment *domain.Experiment) error {
	return api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		fmt.Sprintf(
			"experiment %q (%s) is archived and cannot start",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("ExperimentArchived").WithEmbeddedKeyValues(experimentKeyValues(experiment.Experiment))).Err()
}

func experimentPeriodEnded(experiment *domain.Experiment) error {
	return api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		fmt.Sprintf(
			"experiment %q (%s) is still waiting after its stop time",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("ExperimentPeriodEnded").WithEmbeddedKeyValues(experimentKeyValues(experiment.Experiment))).Err()
}

func statusLaterExperimentOwnsTheStrategy(experiment *experimentproto.Experiment) error {
	return api.NewGRPCStatus(pkgErr.NewErrorFailedPrecondition(
		pkgErr.ExperimentPackageName,
		fmt.Sprintf(
			"the flag cannot be changed while experiment %q (%s) is running",
			experiment.Name, experiment.Id,
		),
	).WithMessageKey("LaterExperimentOwnsTheStrategy").WithEmbeddedKeyValues(experimentKeyValues(experiment))).Err()
}

func experimentKeyValues(experiment *experimentproto.Experiment) map[string]string {
	return map[string]string{
		"experimentId":   experiment.GetId(),
		"experimentName": experiment.GetName(),
	}
}

func replaceStrategy(
	feature *featuredomain.Feature,
	ruleID string,
	strategy *featureproto.Strategy,
) (*featuredomain.Feature, error) {
	if ruleID == "" {
		return feature.Update(
			nil, nil, nil, nil, nil,
			strategy,
			nil, false,
			nil, nil, nil, nil, nil, nil, nil, nil,
		)
	}
	var rule *featureproto.Rule
	for _, candidate := range feature.Rules {
		if candidate.GetId() == ruleID {
			rule = proto.Clone(candidate).(*featureproto.Rule)
			break
		}
	}
	if rule == nil {
		return nil, statusEnrollmentRuleNotFound.Err()
	}
	rule.Strategy = strategy
	return feature.Update(
		nil, nil, nil, nil, nil,
		nil,
		nil, false,
		nil, nil,
		[]*featureproto.RuleChange{{
			ChangeType: featureproto.ChangeType_UPDATE,
			Rule:       rule,
		}},
		nil, nil, nil, nil, nil,
	)
}

func rolloutStrategy(rollout *featureproto.RolloutStrategy) *featureproto.Strategy {
	return &featureproto.Strategy{
		Type:            featureproto.Strategy_ROLLOUT,
		RolloutStrategy: proto.Clone(rollout).(*featureproto.RolloutStrategy),
	}
}

func fixedStrategy(variationID string) *featureproto.Strategy {
	return &featureproto.Strategy{
		Type:          featureproto.Strategy_FIXED,
		FixedStrategy: &featureproto.FixedStrategy{Variation: variationID},
	}
}

// rolloutForFlag checks a rollout sent by a caller and returns it with every
// variation of the flag. The entries keep the order they were stored in.
// A variation the rollout does not list is appended with weight 0, in the
// order of the flag.
func rolloutForFlag(
	feature *featureproto.Feature,
	rollout *featureproto.RolloutStrategy,
	baseVariationID string,
) (*featureproto.RolloutStrategy, error) {
	if err := acceptRollout(feature, rollout, baseVariationID); err != nil {
		return nil, err
	}
	return alignRollout(feature, rollout)
}

// acceptRollout is the part of a rollout check that reads the flag: the
// rollout is one the flag accepts, it serves at least two variations, and
// the base variation is one of them.
func acceptRollout(
	feature *featureproto.Feature,
	rollout *featureproto.RolloutStrategy,
	baseVariationID string,
) error {
	if err := featuredomain.ValidateRolloutStrategy(rollout, feature.GetVariations()); err != nil {
		if api.NewGRPCStatus(err).Code() == codes.NotFound {
			return statusEnrollmentRolloutInvalid.Err()
		}
		return api.NewGRPCStatus(err).Err()
	}
	if duplicateRolloutVariation(rollout) {
		return statusEnrollmentRolloutInvalid.Err()
	}
	if len(servedVariations(feature, rollout)) < 2 {
		return statusEnrollmentRolloutServesOneVariation.Err()
	}
	if !servesVariation(rollout, baseVariationID) {
		return statusEnrollmentBaseVariationNotInRollout.Err()
	}
	return nil
}

// alignRollout keeps the stored entry order. Evaluation assigns buckets in
// that order, so the entries are not sorted into the order of the flag.
// A variation with weight 0 that the flag no longer has is dropped. A
// variation with a weight above 0 that the flag no longer has is kept, so
// the rollout check rejects it. A variation of the flag that the rollout
// does not list is appended with weight 0, in the order of the flag.
func alignRollout(
	feature *featureproto.Feature,
	rollout *featureproto.RolloutStrategy,
) (*featureproto.RolloutStrategy, error) {
	onFlag := make(map[string]struct{}, len(feature.GetVariations()))
	for _, variation := range feature.GetVariations() {
		onFlag[variation.GetId()] = struct{}{}
	}
	aligned := &featureproto.RolloutStrategy{}
	if rollout.GetAudience() != nil {
		aligned.Audience = proto.Clone(rollout.Audience).(*featureproto.Audience)
	}
	listed := make(map[string]struct{}, len(rollout.GetVariations()))
	for _, v := range rollout.GetVariations() {
		if _, ok := onFlag[v.GetVariation()]; !ok && v.GetWeight() == 0 {
			continue
		}
		aligned.Variations = append(aligned.Variations, proto.Clone(v).(*featureproto.RolloutStrategy_Variation))
		listed[v.GetVariation()] = struct{}{}
	}
	for _, variation := range feature.GetVariations() {
		if _, ok := listed[variation.GetId()]; ok {
			continue
		}
		aligned.Variations = append(aligned.Variations, &featureproto.RolloutStrategy_Variation{
			Variation: variation.GetId(),
		})
	}
	return aligned, nil
}

func duplicateRolloutVariation(rollout *featureproto.RolloutStrategy) bool {
	seen := make(map[string]struct{}, len(rollout.GetVariations()))
	for _, v := range rollout.GetVariations() {
		if _, ok := seen[v.GetVariation()]; ok {
			return true
		}
		seen[v.GetVariation()] = struct{}{}
	}
	return false
}

func flagHasVariation(feature *featureproto.Feature, variationID string) bool {
	for _, v := range feature.GetVariations() {
		if v.GetId() == variationID {
			return true
		}
	}
	return false
}

// updateNeedsFlagLock reports whether the transaction has to lock the flag
// before it reads the experiment. A period that can move does. So does a
// rollout replacement, and a stop that sets the variation of the bound
// strategy: each of them reads the flag under the lock.
func updateNeedsFlagLock(req *experimentproto.UpdateExperimentRequest) bool {
	if req.EnrollmentTarget != nil || req.RuleVariationId != nil {
		return true
	}
	return updateCanMovePeriod(req)
}
