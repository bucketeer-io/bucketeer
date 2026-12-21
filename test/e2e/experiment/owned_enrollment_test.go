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
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// A waiting experiment does not lock the flag. A change of a clause is
// applied, and deleting the bound rule, deleting a variation the experiment
// uses, or archiving the flag is rejected. Once the experiment is running,
// an update of the flag is rejected.
func TestWaitingExperimentLocksOnlyWhatItUses(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	created := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	featureClient := newFeatureClient(t)
	defer featureClient.Close()

	rule := proto.Clone(s.feature.Rules[0]).(*featureproto.Rule)
	rule.Clauses[0].Values = []string{"gamma"}
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "change the clause while the experiment is waiting",
		RuleChanges: []*featureproto.RuleChange{{
			ChangeType: featureproto.ChangeType_UPDATE,
			Rule:       rule,
		}},
	})
	changed := getFeature(ctx, t, s.feature.Id)
	require.Equal(t, []string{"gamma"}, changed.Rules[0].Clauses[0].Values)
	require.Greater(t, changed.Version, s.feature.Version)

	_, err := featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "delete the bound rule",
		RuleChanges: []*featureproto.RuleChange{{
			ChangeType: featureproto.ChangeType_DELETE,
			Rule:       &featureproto.Rule{Id: s.ruleID},
		}},
	})
	requireFailedPrecondition(t, err, "WaitingExperimentBlocksRuleDeletion")

	_, err = featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "delete a variation the experiment serves",
		VariationChanges: []*featureproto.VariationChange{{
			ChangeType: featureproto.ChangeType_DELETE,
			Variation:  &featureproto.Variation{Id: s.variationB},
		}},
	})
	requireFailedPrecondition(t, err, "VariationInUseByExperimentError")

	_, err = featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "archive the flag",
		Archived:      wrapperspb.Bool(true),
	})
	requireFailedPrecondition(t, err, "WaitingExperimentBlocksArchive")

	startOwnedExperiment(ctx, t, s, created.Id)
	_, err = featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "rename the flag while the experiment is running",
		Name:          wrapperspb.String("renamed"),
	})
	requireFailedPrecondition(t, err, "HasRunningExperiment")
}

// The rollout replaced while the experiment is waiting is the one the start
// writes onto the rule. Replacing it once the experiment is running is rejected.
func TestWaitingExperimentRolloutIsWhatTheStartWrites(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	created := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	before := getFeature(ctx, t, s.feature.Id)
	rollout := &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: s.variationA, Weight: 70000},
			{Variation: s.variationB, Weight: 30000},
		},
		Audience: &featureproto.Audience{
			Percentage:       enrollmentAudiencePercentage,
			DefaultVariation: s.variationA,
		},
	}
	_, err := s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            created.Id,
		EnvironmentId: *environmentID,
		EnrollmentTarget: &experimentproto.EnrollmentTarget{
			RuleId:          s.ruleID,
			RolloutStrategy: rollout,
		},
	})
	require.NoError(t, err)
	// Replacing the rollout writes nothing to the flag.
	require.Equal(t, before.Version, getFeature(ctx, t, s.feature.Id).Version)

	running := startOwnedExperiment(ctx, t, s, created.Id)
	flag := getFeature(ctx, t, s.feature.Id)
	require.Greater(t, flag.Version, before.Version)
	require.Equal(t, flag.Version, running.FeatureVersion)
	require.Equal(t, featureproto.Strategy_ROLLOUT, flag.Rules[0].Strategy.Type)
	require.True(t, proto.Equal(rollout, flag.Rules[0].Strategy.RolloutStrategy))
	require.Equal(t, flag.SamplingSeed, running.Enrollment.SamplingSeed)

	_, err = s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            created.Id,
		EnvironmentId: *environmentID,
		EnrollmentTarget: &experimentproto.EnrollmentTarget{
			RuleId:          s.ruleID,
			RolloutStrategy: rollout,
		},
	})
	requireFailedPrecondition(t, err, "EnrollmentNotReplaceable")
}

// An experiment bound to a rule that serves one variation writes its rollout
// onto that rule when it starts, and counts the users the rollout enrolls.
func TestExperimentOwnsTheRolloutOfAFixedStrategy(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	owned := proto.Clone(s.feature.Rules[0].Strategy.RolloutStrategy).(*featureproto.RolloutStrategy)
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	fixed := proto.Clone(s.feature.Rules[0]).(*featureproto.Rule)
	fixed.Strategy = &featureproto.Strategy{
		Type:          featureproto.Strategy_FIXED,
		FixedStrategy: &featureproto.FixedStrategy{Variation: s.variationA},
	}
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "the rule serves one variation",
		RuleChanges: []*featureproto.RuleChange{{
			ChangeType: featureproto.ChangeType_UPDATE,
			Rule:       fixed,
		}},
	})
	before := getFeature(ctx, t, s.feature.Id)
	require.Equal(t, featureproto.Strategy_FIXED, before.Rules[0].Strategy.Type)

	created := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{
		RuleId:          s.ruleID,
		RolloutStrategy: owned,
	})
	require.Equal(t, before.Version, created.FeatureVersion)
	running := startOwnedExperiment(ctx, t, s, created.Id)
	flag := getFeature(ctx, t, s.feature.Id)
	require.Greater(t, flag.Version, before.Version)
	require.Equal(t, flag.Version, running.FeatureVersion)
	require.True(t, proto.Equal(owned, flag.Rules[0].Strategy.RolloutStrategy))

	for i, user := range s.users {
		if user.kind != servedByRule && user.kind != servedByDefaultStrategy {
			continue
		}
		s.users[i].evaluation = s.evaluate(t, flag, user.user)
	}
	s.feature = flag
	s.requireCounts(t, running, func(u enrollmentUser) bool {
		return u.kind == servedByRule && u.inAudience
	})
}

// Stopping with a variation sets the bound rule to that variation, and the
// flag can be updated again. Stopping without one leaves the rollout.
func TestStopExperimentWithAVariation(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	left := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	running := startOwnedExperiment(ctx, t, s, left.Id)
	stopExperiment(ctx, t, s.experimentClient, left.Id)
	flag := getFeature(ctx, t, s.feature.Id)
	require.Equal(t, featureproto.Strategy_ROLLOUT, flag.Rules[0].Strategy.Type)
	stopped, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id: left.Id, EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	require.Equal(t, running.FeatureVersion, stopped.Experiment.FeatureVersion)

	// The cleanup of startOwnedExperiment stops this one too. Stopping an
	// experiment that is already stopped is rejected, so the cleanup stops
	// only when it is still running: see stopOwnedExperiment.
	second := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{})
	startOwnedExperiment(ctx, t, s, second.Id)
	_, err = s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            second.Id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_FORCE_STOPPED,
		},
		RuleVariationId: wrapperspb.String(s.variationB),
		Comment:         "stop on one variation",
	})
	require.NoError(t, err)
	flag = getFeature(ctx, t, s.feature.Id)
	require.Equal(t, featureproto.Strategy_FIXED, flag.DefaultStrategy.Type)
	require.Equal(t, s.variationB, flag.DefaultStrategy.FixedStrategy.Variation)
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "the flag can be updated once the experiment has stopped",
		Name:          wrapperspb.String("renamed-after-stop"),
	})
}

// A second experiment on the flag starts after the first has stopped.
func TestTwoExperimentsQueuedOnOneFlag(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	first := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	startOwnedExperiment(ctx, t, s, first.Id)
	stopExperiment(ctx, t, s.experimentClient, first.Id)

	second := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	running := startOwnedExperiment(ctx, t, s, second.Id)
	require.Equal(t, experimentproto.Experiment_RUNNING, running.Status)
	require.NotEqual(t, first.Id, running.Id)
}

// A start is rejected while the flag is disabled, and the experiment stays
// waiting. It starts once the flag is enabled again.
func TestStartIsRejectedWhileTheFlagIsDisabled(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	created := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "disable the flag while the experiment is waiting",
		Enabled:       wrapperspb.Bool(false),
	})
	_, err := s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            created.Id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	requireFailedPrecondition(t, err, "ExperimentFeatureFlagDisabled")
	got, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id: created.Id, EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	require.Equal(t, experimentproto.Experiment_WAITING, got.Experiment.Status)

	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "enable the flag again",
		Enabled:       wrapperspb.Bool(true),
	})
	running := startOwnedExperiment(ctx, t, s, created.Id)
	require.Equal(t, experimentproto.Experiment_RUNNING, running.Status)
}

// A flag trigger that turns the flag off while the experiment is waiting
// leaves the experiment waiting. The experiment starts once the flag is on.
func TestFlagTriggerWhileWaitingLeavesTheExperimentWaiting(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	created := createOwnedExperiment(ctx, t, s, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	triggerURL := createFlagTrigger(ctx, t, featureClient, s.feature.Id, featureproto.FlagTrigger_Action_OFF)
	callFlagTrigger(t, triggerURL)
	flag := getFeature(ctx, t, s.feature.Id)
	require.False(t, flag.Enabled)
	got, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id: created.Id, EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	require.Equal(t, experimentproto.Experiment_WAITING, got.Experiment.Status)

	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            s.feature.Id,
		EnvironmentId: *environmentID,
		Comment:       "enable the flag after the trigger",
		Enabled:       wrapperspb.Bool(true),
	})
	running := startOwnedExperiment(ctx, t, s, created.Id)
	require.Equal(t, experimentproto.Experiment_RUNNING, running.Status)
}

func createOwnedExperiment(
	ctx context.Context,
	t *testing.T,
	s *enrollmentScenario,
	target *experimentproto.EnrollmentTarget,
) *experimentproto.Experiment {
	t.Helper()
	now := time.Now()
	created, err := s.experimentClient.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
		EnvironmentId:    *environmentID,
		FeatureId:        s.feature.Id,
		GoalIds:          []string{s.goalID},
		Name:             fmt.Sprintf("%s-owned-%s", prefixTestName, newUUID(t)),
		StartAt:          now.Add(time.Hour).Unix(),
		StopAt:           now.Add(2 * time.Hour).Unix(),
		BaseVariationId:  s.variationA,
		EnrollmentTarget: target,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		stopOwnedExperiment(t, s, created.Experiment.Id)
	})
	return created.Experiment
}

func startOwnedExperiment(
	ctx context.Context,
	t *testing.T,
	s *enrollmentScenario,
	id string,
) *experimentproto.Experiment {
	t.Helper()
	_, err := s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	require.NoError(t, err)
	resp, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id: id, EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	require.Equal(t, experimentproto.Experiment_RUNNING, resp.Experiment.Status)
	refreshExperimentCache(t)
	return resp.Experiment
}

// stopOwnedExperiment stops the experiment when the test ends and it is
// still waiting or running. A test that already stopped it leaves it as it is.
func stopOwnedExperiment(t *testing.T, s *enrollmentScenario, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	got, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id: id, EnvironmentId: *environmentID,
	})
	if err != nil ||
		(got.Experiment.Status != experimentproto.Experiment_WAITING &&
			got.Experiment.Status != experimentproto.Experiment_RUNNING) {
		return
	}
	stopExperiment(ctx, t, s.experimentClient, id)
}
