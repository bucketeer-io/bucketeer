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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	featurestoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	experimentFlagClauseID = "3d67f9c9-5196-4bed-8d78-719ab6228717"
	experimentFlagRuleID   = "11111111-1111-4111-8111-111111111111"
)

func experimentFlagRollout() *featureproto.RolloutStrategy {
	return &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-a-id", Weight: 60000},
			{Variation: "variation-b-id", Weight: 40000},
		},
	}
}

// experimentFlagWithFixedRule is an enabled flag whose rule and default
// strategy each serve one variation.
func experimentFlagWithFixedRule() *featureproto.Feature {
	fixed := &featureproto.Strategy{
		Type:          featureproto.Strategy_FIXED,
		FixedStrategy: &featureproto.FixedStrategy{Variation: "variation-a-id"},
	}
	return &featureproto.Feature{
		Id:           "fid",
		Version:      4,
		Enabled:      true,
		SamplingSeed: "flag-seed",
		Variations: []*featureproto.Variation{
			{Id: "variation-a-id"},
			{Id: "variation-b-id"},
			{Id: "variation-c-id"},
		},
		DefaultStrategy: proto.Clone(fixed).(*featureproto.Strategy),
		Rules: []*featureproto.Rule{{
			Id: experimentFlagRuleID,
			Clauses: []*featureproto.Clause{{
				Id:        experimentFlagClauseID,
				Attribute: "attr",
				Operator:  featureproto.Clause_EQUALS,
				Values:    []string{"x"},
			}},
			Strategy: fixed,
		}},
	}
}

func TestAlignRolloutKeepsTheStoredOrder(t *testing.T) {
	t.Parallel()
	feature := experimentFlagWithFixedRule()
	rollout := &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-b-id", Weight: 40000},
			{Variation: "gone", Weight: 0},
			{Variation: "variation-a-id", Weight: 60000},
			{Variation: "still-served", Weight: 1},
		},
	}
	aligned, err := alignRollout(feature, rollout)
	require.NoError(t, err)
	require.True(t, proto.Equal(&featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-b-id", Weight: 40000},
			{Variation: "variation-a-id", Weight: 60000},
			{Variation: "still-served", Weight: 1},
			{Variation: "variation-c-id", Weight: 0},
		},
	}, aligned))
}

func TestNewEnrollmentOnAFixedStrategy(t *testing.T) {
	t.Parallel()
	feature := experimentFlagWithFixedRule()
	// A rollout sent with the target is the one the experiment runs with,
	// on a rule that serves one variation. The variations of the flag that
	// it does not list are added with weight 0.
	got, err := newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RuleId:          experimentFlagRuleID,
		RolloutStrategy: experimentFlagRollout(),
	}, "variation-a-id")
	require.NoError(t, err)
	require.True(t, proto.Equal(&experimentproto.Enrollment{
		RuleId:       experimentFlagRuleID,
		SamplingSeed: "flag-seed",
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a-id", Weight: 60000},
				{Variation: "variation-b-id", Weight: 40000},
				{Variation: "variation-c-id", Weight: 0},
			},
		},
	}, got))
	// The readers decide from this enrollment. The rule of the flag still
	// serves one variation, and they do not read it.
	assert.True(t, domain.IsEnrolled(&experimentproto.Experiment{
		FeatureId:      feature.Id,
		FeatureVersion: feature.Version,
		StartAt:        1,
		StopAt:         10,
		Enrollment:     got,
	}, &domain.EvaluationFacts{
		FeatureID:      feature.Id,
		FeatureVersion: feature.Version,
		Timestamp:      5,
		Reason: &featureproto.Reason{
			Type:   featureproto.Reason_RULE,
			RuleId: experimentFlagRuleID,
		},
		UserID: "user-1",
	}))

	// The same rule without a rollout is still rejected: there is no rollout
	// to take from the flag.
	_, err = newEnrollment(feature, &experimentproto.EnrollmentTarget{RuleId: experimentFlagRuleID}, "variation-a-id")
	assert.Equal(t, statusEnrollmentStrategyNotRollout.Err(), err)

	// The default strategy can be bound the same way.
	got, err = newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RolloutStrategy: experimentFlagRollout(),
	}, "variation-b-id")
	require.NoError(t, err)
	assert.Empty(t, got.RuleId)
	assert.Equal(t, "flag-seed", got.SamplingSeed)
}

func TestNewEnrollmentRejectsARolloutTheFlagDoesNotAccept(t *testing.T) {
	t.Parallel()
	feature := experimentFlagWithFixedRule()
	_, err := newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RuleId: experimentFlagRuleID,
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a-id", Weight: 60000},
				{Variation: "missing", Weight: 40000},
			},
		},
	}, "variation-a-id")
	assert.Equal(t, statusEnrollmentRolloutInvalid.Err(), err)

	_, err = newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RuleId: experimentFlagRuleID,
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a-id", Weight: 60000},
				{Variation: "variation-a-id", Weight: 40000},
			},
		},
	}, "variation-a-id")
	assert.Equal(t, statusEnrollmentRolloutInvalid.Err(), err)

	_, err = newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RuleId:          "missing-rule",
		RolloutStrategy: experimentFlagRollout(),
	}, "variation-a-id")
	assert.Equal(t, statusEnrollmentRuleNotFound.Err(), err)

	// 60000 + 60000 + -20000 is 100000, and two variations have a weight above
	// 0. A negative weight is still not a rollout the flag accepts.
	_, err = newEnrollment(feature, &experimentproto.EnrollmentTarget{
		RuleId: experimentFlagRuleID,
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a-id", Weight: 60000},
				{Variation: "variation-b-id", Weight: 60000},
				{Variation: "variation-c-id", Weight: -20000},
			},
		},
	}, "variation-a-id")
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestStartOnFlagWritesTheRollout(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	service := createExperimentService(controller, nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	var saved *featuredomain.Feature
	service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().UpdateFeature(
		gomock.Any(), gomock.Any(), "ns0",
	).DoAndReturn(func(_ context.Context, updated *featuredomain.Feature, _ string) error {
		saved = updated
		return nil
	})
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{}, 0, int64(0), nil)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		BaseVariationId: "variation-a-id",
		Enrollment: &experimentproto.Enrollment{
			RuleId:          experimentFlagRuleID,
			RolloutStrategy: experimentFlagRollout(),
		},
	}}
	event, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{Email: "editor@example.com"}, feature, experiment, "ns0",
	)
	require.NoError(t, err)
	require.NotNil(t, event)
	assert.Equal(t, `Experiment "launch" (exp-id) started`, event.Options.Comment)
	assert.Equal(t, int32(5), experiment.FeatureVersion)
	assert.Equal(t, "flag-seed", experiment.Enrollment.SamplingSeed)
	require.Len(t, experiment.Variations, 2)
	assert.Equal(t, "variation-a-id", experiment.Variations[0].Id)
	assert.Equal(t, "variation-b-id", experiment.Variations[1].Id)
	require.NotNil(t, saved)
	assert.Equal(t, featureproto.Strategy_ROLLOUT, saved.Rules[0].Strategy.Type)
	assert.Equal(t, featureproto.Strategy_FIXED, saved.DefaultStrategy.Type)
	assert.True(t, proto.Equal(experiment.Enrollment.RolloutStrategy, saved.Rules[0].Strategy.RolloutStrategy))
}

func TestStartOnFlagLeavesARunningExperimentWhoseWindowHasNotEnded(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:      "tomorrow",
		Name:    "moved",
		StopAt:  time.Now().Unix() + 86400,
		Status:  experimentproto.Experiment_RUNNING,
		StartAt: time.Now().Unix() + 3600,
	}}, 0, int64(0), nil)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		BaseVariationId: "variation-a-id",
		Enrollment: &experimentproto.Enrollment{
			RuleId:          experimentFlagRuleID,
			RolloutStrategy: experimentFlagRollout(),
		},
	}}
	_, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{}, feature, experiment, "ns0",
	)
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, featureproto.Strategy_FIXED, feature.Rules[0].Strategy.Type)
	assert.Equal(t, int32(0), experiment.FeatureVersion)
}

func TestStartOnFlagWritesWhenTheOtherRunningExperimentHasEnded(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:     "ended",
		Name:   "previous",
		StopAt: time.Now().Unix() - 60,
		Status: experimentproto.Experiment_RUNNING,
	}}, 0, int64(0), nil)
	service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().UpdateFeature(
		gomock.Any(), gomock.Any(), "ns0",
	).Return(nil)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		BaseVariationId: "variation-a-id",
		Enrollment: &experimentproto.Enrollment{
			RuleId:          experimentFlagRuleID,
			RolloutStrategy: experimentFlagRollout(),
		},
	}}
	event, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{}, feature, experiment, "ns0",
	)
	require.NoError(t, err)
	require.NotNil(t, event)
	assert.Equal(t, int32(5), experiment.FeatureVersion)
}

func TestRequestsFlagWrite(t *testing.T) {
	t.Parallel()
	waiting := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Status: experimentproto.Experiment_WAITING,
	}}
	running := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Status: experimentproto.Experiment_RUNNING,
	}}
	start := &experimentproto.UpdateExperimentRequest{
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	}
	stop := &experimentproto.UpdateExperimentRequest{
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_STOPPED,
		},
	}
	variation := &experimentproto.UpdateExperimentRequest{
		RuleVariationId: wrapperspb.String("variation-b-id"),
	}
	assert.True(t, requestsFlagWrite(waiting, start))
	assert.False(t, requestsFlagWrite(running, start))
	assert.False(t, requestsFlagWrite(waiting, stop))
	assert.True(t, requestsFlagWrite(running, variation))
}

func TestStartOnFlagRejectsADeletedOrArchivedExperiment(t *testing.T) {
	t.Parallel()
	enrollment := &experimentproto.Enrollment{
		RuleId:          experimentFlagRuleID,
		RolloutStrategy: experimentFlagRollout(),
	}
	for _, tt := range []struct {
		name string
		set  func(*experimentproto.Experiment)
		code codes.Code
	}{
		{name: "deleted", set: func(e *experimentproto.Experiment) { e.Deleted = true }, code: codes.NotFound},
		{name: "archived", set: func(e *experimentproto.Experiment) { e.Archived = true }, code: codes.FailedPrecondition},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
			service := createExperimentService(gomock.NewController(t), nil, nil, nil)
			experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
				Id:              "exp-id",
				Name:            "launch",
				BaseVariationId: "variation-a-id",
				Enrollment:      enrollment,
			}}
			tt.set(experiment.Experiment)
			_, err := service.startOnFlag(
				context.Background(), &eventproto.Editor{}, feature, experiment, "ns0",
			)
			assert.Equal(t, tt.code, status.Code(err))
			assert.Equal(t, featureproto.Strategy_FIXED, feature.Rules[0].Strategy.Type)
			assert.Equal(t, int32(0), experiment.FeatureVersion)
		})
	}
}

func TestStopOnVariationRejectsADeletedExperiment(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:        "exp-id",
		Name:      "launch",
		Deleted:   true,
		FeatureId: "fid",
		Enrollment: &experimentproto.Enrollment{
			RuleId:          experimentFlagRuleID,
			RolloutStrategy: experimentFlagRollout(),
		},
	}}
	_, err := service.stopOnVariation(
		context.Background(), &eventproto.Editor{}, feature, experiment, experiment, "variation-b-id", "ns0",
	)
	assert.Equal(t, codes.NotFound, status.Code(err))
	assert.Equal(t, featureproto.Strategy_FIXED, feature.Rules[0].Strategy.Type)
}

func TestStartOnFlagSkipsAnUnchangedStrategy(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	service := createExperimentService(controller, nil, nil, nil)
	feature := lockedFlag(guardFlagVersion)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		BaseVariationId: "variation-a-id",
		Enrollment: &experimentproto.Enrollment{
			RolloutStrategy: newEnrollmentRollout(0),
		},
	}}
	event, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{Email: "editor@example.com"}, feature, experiment, "ns0",
	)
	require.NoError(t, err)
	assert.Nil(t, event)
	assert.Equal(t, guardFlagVersion, experiment.FeatureVersion)
	assert.Empty(t, experiment.Enrollment.SamplingSeed)
}

func TestStartOnFlagWithoutEnrollmentTakesTheLockedFlag(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := lockedFlag(guardFlagVersion)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		BaseVariationId: "variation-b-id",
	}}
	event, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{}, feature, experiment, "ns0",
	)
	require.NoError(t, err)
	assert.Nil(t, event)
	assert.Equal(t, guardFlagVersion, experiment.FeatureVersion)
	require.Len(t, experiment.Variations, len(feature.Variations))
	for i := range feature.Variations {
		assert.Equal(t, feature.Variations[i].Id, experiment.Variations[i].Id)
	}
}

func TestStartOnFlagRejectsADisabledFlagAndAMissingBaseVariation(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	disabled := lockedFlag(guardFlagVersion)
	disabled.Enabled = false
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		BaseVariationId: "variation-a-id",
	}}
	_, err := service.startOnFlag(context.Background(), &eventproto.Editor{}, disabled, experiment, "ns0")
	assert.Equal(t, statusFeatureDisabled.Err(), err)
	assert.Equal(t, experimentproto.Experiment_WAITING, experiment.Status)

	enabled := lockedFlag(guardFlagVersion)
	experiment.BaseVariationId = "missing"
	_, err = service.startOnFlag(context.Background(), &eventproto.Editor{}, enabled, experiment, "ns0")
	assert.Equal(t, codes.NotFound, api.NewGRPCStatus(err).Code())
}

func TestReplaceWaitingRollout(t *testing.T) {
	t.Parallel()
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	current := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Status:          experimentproto.Experiment_WAITING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID, SamplingSeed: "old-seed"},
		Variations:      []*featureproto.Variation{{Id: "variation-a-id"}},
	}}
	updated := &domain.Experiment{
		Experiment: proto.Clone(current.Experiment).(*experimentproto.Experiment),
	}
	err := replaceWaitingRollout(feature, current, updated, &experimentproto.EnrollmentTarget{
		RuleId:          experimentFlagRuleID,
		RolloutStrategy: experimentFlagRollout(),
	})
	require.NoError(t, err)
	assert.Equal(t, "old-seed", updated.Enrollment.SamplingSeed)
	assert.Equal(t, int32(60000), updated.Enrollment.RolloutStrategy.Variations[0].Weight)
	require.Len(t, updated.Variations, 2)
	assert.Empty(t, current.Enrollment.RolloutStrategy.GetVariations())

	running := proto.Clone(current.Experiment).(*experimentproto.Experiment)
	running.Status = experimentproto.Experiment_RUNNING
	err = replaceWaitingRollout(feature, &domain.Experiment{Experiment: running}, updated, &experimentproto.EnrollmentTarget{
		RuleId:          experimentFlagRuleID,
		RolloutStrategy: experimentFlagRollout(),
	})
	assert.Equal(t, statusEnrollmentNotReplaceable.Err(), err)

	err = replaceWaitingRollout(feature, current, updated, &experimentproto.EnrollmentTarget{
		RuleId:          "other-rule",
		RolloutStrategy: experimentFlagRollout(),
	})
	assert.Equal(t, statusEnrollmentRuleDiffers.Err(), err)

	err = replaceWaitingRollout(feature, current, updated, &experimentproto.EnrollmentTarget{RuleId: experimentFlagRuleID})
	assert.Equal(t, statusEnrollmentRolloutRequired.Err(), err)
}

func TestStopOnVariationSetsAFixedStrategy(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	service := createExperimentService(controller, nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
	service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().UpdateFeature(
		gomock.Any(), gomock.Any(), "ns0",
	).Return(nil)
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:         "earlier",
		Name:       "previous",
		StartAt:    1,
		Status:     experimentproto.Experiment_RUNNING,
		Enrollment: &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}, 0, int64(0), nil)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		FeatureVersion:  4,
		StartAt:         10,
		Status:          experimentproto.Experiment_RUNNING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}
	event, err := service.stopOnVariation(
		context.Background(), &eventproto.Editor{Email: "editor@example.com"},
		feature, experiment, experiment, "variation-c-id", "ns0",
	)
	require.NoError(t, err)
	require.NotNil(t, event)
	assert.Equal(t, `Experiment "launch" (exp-id) stopped`, event.Options.Comment)
	assert.Equal(t, int32(4), experiment.FeatureVersion)

	_, err = service.stopOnVariation(
		context.Background(), &eventproto.Editor{}, feature, experiment, experiment, "missing", "ns0",
	)
	assert.Equal(t, statusRuleVariationUnknown.Err(), err)
}

func TestStartOnFlagRejectsAnExperimentWhosePeriodHasEnded(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		StartAt:         20,
		StopAt:          10,
		BaseVariationId: "variation-a-id",
		Enrollment: &experimentproto.Enrollment{
			RuleId:          experimentFlagRuleID,
			RolloutStrategy: experimentFlagRollout(),
		},
	}}
	_, err := service.startOnFlag(
		context.Background(), &eventproto.Editor{}, feature, experiment, "ns0",
	)
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, int32(0), experiment.FeatureVersion)
}

func TestStopOnVariationLeavesALaterExperimentOnTheSameStrategy(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:         "later",
		Name:       "next",
		StartAt:    30,
		Status:     experimentproto.Experiment_RUNNING,
		Enrollment: &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}, 0, int64(0), nil)
	experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		StartAt:         10,
		Status:          experimentproto.Experiment_RUNNING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}
	_, err := service.stopOnVariation(
		context.Background(), &eventproto.Editor{}, feature, experiment, experiment, "variation-b-id", "ns0",
	)
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, featureproto.Strategy_ROLLOUT, feature.Rules[0].Strategy.Type)
}

func TestStopOnVariationLeavesALaterExperimentOnTheFlag(t *testing.T) {
	t.Parallel()
	laterExperiments := []*experimentproto.Experiment{
		{
			Id:         "later-rule",
			Name:       "other rule",
			StartAt:    30,
			Status:     experimentproto.Experiment_RUNNING,
			Enrollment: &experimentproto.Enrollment{RuleId: "22222222-2222-4222-8222-222222222222"},
		},
		{
			Id:      "later-plain",
			Name:    "no enrollment",
			StartAt: 30,
			Status:  experimentproto.Experiment_RUNNING,
		},
	}
	for _, later := range laterExperiments {
		t.Run(later.Id, func(t *testing.T) {
			service := createExperimentService(gomock.NewController(t), nil, nil, nil)
			feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
			feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
				gomock.Any(), gomock.Any(),
			).Return([]*experimentproto.Experiment{later}, 0, int64(0), nil)
			experiment := &domain.Experiment{Experiment: &experimentproto.Experiment{
				Id:              "exp-id",
				Name:            "launch",
				FeatureId:       "fid",
				StartAt:         10,
				Status:          experimentproto.Experiment_RUNNING,
				BaseVariationId: "variation-a-id",
				Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
			}}
			_, err := service.stopOnVariation(
				context.Background(), &eventproto.Editor{}, feature, experiment, experiment, "variation-b-id", "ns0",
			)
			st, ok := status.FromError(err)
			require.True(t, ok)
			assert.Equal(t, codes.FailedPrecondition, st.Code())
			assert.Equal(t, featureproto.Strategy_ROLLOUT, feature.Rules[0].Strategy.Type)
		})
	}
}

func TestStopOnVariationKeepsTheRunItStartedWith(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:             "later-version",
		Name:           "next",
		FeatureVersion: 6,
		StartAt:        1,
		Status:         experimentproto.Experiment_RUNNING,
	}}, 0, int64(0), nil)
	running := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		FeatureVersion:  4,
		StartAt:         100,
		Status:          experimentproto.Experiment_RUNNING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}
	// The same request moves the period to after the later experiment.
	// The stop is still judged from the run that is locked.
	moved := &domain.Experiment{Experiment: proto.Clone(running.Experiment).(*experimentproto.Experiment)}
	moved.StartAt = 200
	_, err := service.stopOnVariation(
		context.Background(), &eventproto.Editor{}, feature, running, moved, "variation-b-id", "ns0",
	)
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, featureproto.Strategy_ROLLOUT, feature.Rules[0].Strategy.Type)
}

func TestStopOnVariationLeavesAnExperimentOnTheSameFlagVersion(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:             "same-version",
		Name:           "next",
		FeatureVersion: 4,
		StartAt:        30,
		Status:         experimentproto.Experiment_RUNNING,
	}}, 0, int64(0), nil)
	// A previous update moved this period past the other experiment.
	running := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "exp-id",
		Name:            "launch",
		FeatureId:       "fid",
		FeatureVersion:  4,
		StartAt:         200,
		Status:          experimentproto.Experiment_RUNNING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}
	_, err := service.stopOnVariation(
		context.Background(), &eventproto.Editor{}, feature, running, running, "variation-b-id", "ns0",
	)
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, featureproto.Strategy_ROLLOUT, feature.Rules[0].Strategy.Type)
}

func TestUpdateExperimentEndsAWaitingExperimentWithoutRunning(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:      "id-1",
		Name:    "missed",
		StartAt: time.Now().Unix() - 7200,
		StopAt:  time.Now().Unix() - 3600,
		Status:  experimentproto.Experiment_WAITING,
	}}, nil)
	var stored *domain.Experiment
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
		gomock.Any(), gomock.Any(), "ns0",
	).DoAndReturn(func(_ context.Context, e *domain.Experiment, _ string) error {
		stored = e
		return nil
	})
	service.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
		gomock.Any(), gomock.Any(),
	).Return(nil)

	_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_STOPPED,
		},
	})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, stored.Status)
}

func TestUpdateExperimentDoesNotEndAnExperimentWhosePeriodWasExtended(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:      "id-1",
		Name:    "extended",
		StartAt: time.Now().Unix() - 60,
		StopAt:  time.Now().Unix() + 3600,
		Status:  experimentproto.Experiment_WAITING,
	}}, nil)

	_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_STOPPED,
		},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestUpdateExperimentStopsAnExperimentThatStartedAfterTheList(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:      "id-1",
		Name:    "started",
		StartAt: time.Now().Unix() - 60,
		StopAt:  time.Now().Unix() - 30,
		Status:  experimentproto.Experiment_RUNNING,
	}}, nil)
	var stored *domain.Experiment
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
		gomock.Any(), gomock.Any(), "ns0",
	).DoAndReturn(func(_ context.Context, e *domain.Experiment, _ string) error {
		stored = e
		return nil
	})
	service.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
		gomock.Any(), gomock.Any(),
	).Return(nil)

	_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_STOPPED,
		},
	})
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, experimentproto.Experiment_STOPPED, stored.Status)
}

func TestUpdateExperimentLeavesAnExperimentThatWasExtendedAndStarted(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:      "id-1",
		Name:    "extended and started",
		StartAt: time.Now().Unix() - 60,
		StopAt:  time.Now().Unix() + 3600,
		Status:  experimentproto.Experiment_RUNNING,
	}}, nil)

	_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_STOPPED,
		},
	})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestUpdateExperimentStopWithAMovedPeriodLeavesTheLaterExperiment(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
	feature.Rules[0].Strategy = rolloutStrategy(experimentFlagRollout())
	current := &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:              "id-1",
		Name:            "older",
		FeatureId:       "fid",
		FeatureVersion:  4,
		StartAt:         now - 300,
		StopAt:          now - 200,
		Status:          experimentproto.Experiment_RUNNING,
		BaseVariationId: "variation-a-id",
		Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
	}}
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
		gomock.Any(), "id-1", "ns0",
	).Return(current, nil)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
		gomock.Any(), "fid", "ns0",
	).Return(feature, nil)
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(current, nil)
	service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return([]*experimentproto.Experiment{{
		Id:             "later",
		Name:           "next",
		FeatureId:      "fid",
		FeatureVersion: 4,
		StartAt:        now - 100,
		StopAt:         now - 50,
		Status:         experimentproto.Experiment_RUNNING,
		Enrollment:     &experimentproto.Enrollment{RuleId: "22222222-2222-4222-8222-222222222222"},
	}}, 0, int64(0), nil).Times(2)

	_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		StartAt:       wrapperspb.Int64(now + 10),
		StopAt:        wrapperspb.Int64(now + 3600),
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_FORCE_STOPPED,
		},
		RuleVariationId: wrapperspb.String("variation-b-id"),
	})
	st, ok := status.FromError(err)
	require.True(t, ok)
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	assert.Equal(t, featureproto.Strategy_ROLLOUT, feature.Rules[0].Strategy.Type)
}

func TestUpdateExperimentRejectsCombinedEnrollmentFields(t *testing.T) {
	t.Parallel()
	service := createExperimentService(gomock.NewController(t), nil, nil, nil)
	ctx := createContextWithToken()
	_, err := service.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
		EnrollmentTarget: &experimentproto.EnrollmentTarget{RuleId: experimentFlagRuleID},
	})
	assert.Equal(t, statusEnrollmentAndStatus.Err(), err)

	_, err = service.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:              "id-1",
		EnvironmentId:   "ns0",
		RuleVariationId: wrapperspb.String("variation-a-id"),
	})
	assert.Equal(t, statusRuleVariationStatus.Err(), err)

	_, err = service.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_FORCE_STOPPED,
		},
		RuleVariationId: wrapperspb.String(""),
	})
	assert.Equal(t, statusRuleVariationUnknown.Err(), err)
}

func TestUpdateExperimentRejectsAVariationUnlessTheExperimentIsRunning(t *testing.T) {
	t.Parallel()
	for _, experimentStatus := range []experimentproto.Experiment_Status{
		experimentproto.Experiment_WAITING,
		experimentproto.Experiment_RUNNING,
	} {
		service := createExperimentService(gomock.NewController(t), nil, nil, nil)
		current := &domain.Experiment{Experiment: &experimentproto.Experiment{
			Id:              "id-1",
			FeatureId:       "fid",
			Status:          experimentStatus,
			BaseVariationId: "variation-a-id",
		}}
		if experimentStatus == experimentproto.Experiment_WAITING {
			current.Enrollment = &experimentproto.Enrollment{RuleId: experimentFlagRuleID}
		}
		service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
			gomock.Any(), "id-1", "ns0",
		).Return(current, nil)
		service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(lockedFlag(guardFlagVersion), nil)
		service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
			gomock.Any(), "id-1", "ns0",
		).Return(current, nil)
		_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
			Id:            "id-1",
			EnvironmentId: "ns0",
			Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
				Status: experimentproto.Experiment_FORCE_STOPPED,
			},
			RuleVariationId: wrapperspb.String("variation-a-id"),
		})
		assert.Equal(t, statusRuleVariationNotAccepted.Err(), err)
	}
}

// A stop that sets a variation publishes the experiment event and then the
// flag event. The flag event is still published when the experiment event
// fails, and a failure of either event is returned.
func TestUpdateExperimentPublishesBothEventsWhenOneFails(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc      string
		failFirst bool
	}{
		{desc: "the experiment event fails and the flag event is still published", failFirst: true},
		{desc: "the flag event fails", failFirst: false},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := createExperimentService(gomock.NewController(t), nil, nil, nil)
			feature := &featuredomain.Feature{Feature: experimentFlagWithFixedRule()}
			current := &domain.Experiment{Experiment: &experimentproto.Experiment{
				Id:              "id-1",
				Name:            "launch",
				FeatureId:       "fid",
				FeatureVersion:  4,
				Status:          experimentproto.Experiment_RUNNING,
				BaseVariationId: "variation-a-id",
				Enrollment:      &experimentproto.Enrollment{RuleId: experimentFlagRuleID},
			}}
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
				gomock.Any(), "id-1", "ns0",
			).Return(current, nil)
			service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
				gomock.Any(), gomock.Any(),
			).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
				return fn(ctx)
			})
			service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
				gomock.Any(), "fid", "ns0",
			).Return(feature, nil)
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
				gomock.Any(), "id-1", "ns0",
			).Return(current, nil)
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
				gomock.Any(), gomock.Any(),
			).Return([]*experimentproto.Experiment{}, 0, int64(0), nil)
			service.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().UpdateFeature(
				gomock.Any(), gomock.Any(), "ns0",
			).Return(nil)
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
			service.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
				gomock.Any(), gomock.Any(), "ns0",
			).Return(nil)
			var published []eventproto.Event_Type
			service.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
				gomock.Any(), gomock.Any(),
			).DoAndReturn(func(_ context.Context, msg publisher.Message) error {
				published = append(published, msg.(*eventproto.Event).Type)
				if p.failFirst == (len(published) == 1) {
					return errors.New("publish failed")
				}
				return nil
			}).Times(2)

			_, err := service.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
				RuleVariationId: wrapperspb.String("variation-b-id"),
			})
			assert.Equal(t, codes.Internal, status.Code(err))
			assert.Equal(t, []eventproto.Event_Type{
				eventproto.Event_EXPERIMENT_UPDATED,
				eventproto.Event_FEATURE_UPDATED,
			}, published)
		})
	}
}
