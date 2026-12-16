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

package experimentcalc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// enrollmentRollout is a rollout strategy with the given weights, in the
// unit of the flag: 100000 is 100 percent. A percentage of 0 gives a strategy
// without an audience.
func enrollmentRollout(
	audiencePercentage int32,
	defaultVariation string,
	weights ...*featureproto.RolloutStrategy_Variation,
) *featureproto.RolloutStrategy {
	strategy := &featureproto.RolloutStrategy{Variations: weights}
	if audiencePercentage > 0 {
		strategy.Audience = &featureproto.Audience{
			Percentage:       audiencePercentage,
			DefaultVariation: defaultVariation,
		}
	}
	return strategy
}

func rolloutWeight(variationID string, weight int32) *featureproto.RolloutStrategy_Variation {
	return &featureproto.RolloutStrategy_Variation{Variation: variationID, Weight: weight}
}

func TestEnrollmentExpectedFractions(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc       string
		enrollment *experimentproto.Enrollment
		expected   map[string]float64
		expectErr  error
	}{
		{desc: "no enrollment", enrollment: nil, expectErr: errSRMEnrollmentStrategyMissing},
		{
			desc:       "an enrollment without a strategy",
			enrollment: &experimentproto.Enrollment{RuleId: "rule-1"},
			expectErr:  errSRMEnrollmentStrategyMissing,
		},
		{
			desc:       "a strategy without variations",
			enrollment: &experimentproto.Enrollment{RolloutStrategy: enrollmentRollout(0, "")},
			expectErr:  errSRMNoRolloutVariations,
		},
		{
			desc: "every weight is zero",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(0, "", rolloutWeight("vid1", 0), rolloutWeight("vid2", 0)),
			},
			expectErr: errSRMAllWeightsZero,
		},
		{
			desc: "an even split without an audience",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(0, "", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000)),
			},
			expected: map[string]float64{"vid1": 0.5, "vid2": 0.5},
		},
		{
			desc: "an uneven split",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(0, "", rolloutWeight("vid1", 70000), rolloutWeight("vid2", 30000)),
			},
			expected: map[string]float64{"vid1": 0.7, "vid2": 0.3},
		},
		{
			// The users the audience left out are served vid1, and are not
			// in the rows of the experiment. The split of the rows is the
			// split of the weights.
			desc: "an audience adds nothing to its default variation",
			enrollment: &experimentproto.Enrollment{
				RuleId: "rule-1",
				RolloutStrategy: enrollmentRollout(
					10, "vid1", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000),
				),
			},
			expected: map[string]float64{"vid1": 0.5, "vid2": 0.5},
		},
		{
			desc: "an audience whose default variation is not in the rollout",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(
					10, "vid3", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000),
				),
			},
			expected: map[string]float64{"vid1": 0.5, "vid2": 0.5},
		},
		{
			desc: "a variation with a weight of zero expects no user",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(
					0, "", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000), rolloutWeight("vid3", 0),
				),
			},
			expected: map[string]float64{"vid1": 0.5, "vid2": 0.5, "vid3": 0},
		},
		{
			desc: "weights that do not sum to 100 percent are normalized",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(0, "", rolloutWeight("vid1", 1), rolloutWeight("vid2", 3)),
			},
			expected: map[string]float64{"vid1": 0.25, "vid2": 0.75},
		},
		{
			desc: "a variation listed twice has the sum of its weights",
			enrollment: &experimentproto.Enrollment{
				RolloutStrategy: enrollmentRollout(
					0, "", rolloutWeight("vid1", 25000), rolloutWeight("vid2", 50000), rolloutWeight("vid1", 25000),
				),
			},
			expected: map[string]float64{"vid1": 0.5, "vid2": 0.5},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			got, err := enrollmentExpectedFractions(p.enrollment)
			if p.expectErr != nil {
				assert.ErrorIs(t, err, p.expectErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, len(p.expected))
			sum := 0.0
			for id, fraction := range p.expected {
				assert.InDelta(t, fraction, got[id], 1e-9, id)
				sum += got[id]
			}
			assert.InDelta(t, 1.0, sum, 1e-9)
		})
	}
}

// The expected split of an experiment bound to a strategy is read from the
// experiment. The mock of the feature client has no expectation on
// GetFeature, so a read of the flag fails the test.
func TestComputeExperimentSRM_ExperimentWithEnrollment(t *testing.T) {
	t.Parallel()
	// An audience of 10 percent whose other users are served vid1.
	strategy := func() *featureproto.RolloutStrategy {
		return enrollmentRollout(10, "vid1", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000))
	}
	experiment := func(enrollment *experimentproto.Enrollment) *experimentproto.Experiment {
		return &experimentproto.Experiment{
			Id:             "exp-1",
			FeatureId:      "feature-1",
			FeatureVersion: 3,
			Enrollment:     enrollment,
		}
	}
	goalResults := func(vid1, vid2 int64) []*eventcounter.GoalResult {
		return []*eventcounter.GoalResult{{
			VariationResults: []*eventcounter.VariationResult{vr("vid1", vid1), vr("vid2", vid2)},
		}}
	}

	t.Run("enrolled users split by the weights are OK", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		exp := experiment(&experimentproto.Enrollment{RuleId: "rule-1", SamplingSeed: "seed", RolloutStrategy: strategy()})
		res := calc.computeExperimentSRM(context.Background(), "env-1", exp, goalResults(5000, 4950))
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_OK, res.Status)
		require.Len(t, res.Variations, 2)
		assert.Equal(t, "vid1", res.Variations[0].VariationId)
		assert.InDelta(t, 0.5, res.Variations[0].ExpectedWeight, 1e-9)
		assert.InDelta(t, 0.5, res.Variations[1].ExpectedWeight, 1e-9)

		// The same strategy as the default strategy of a flag expects 95
		// percent of the users on vid1: the users the audience left out are
		// in the rows of an experiment that is not bound.
		flag := &featureproto.Feature{
			Id: "feature-1",
			DefaultStrategy: &featureproto.Strategy{
				Type:            featureproto.Strategy_ROLLOUT,
				RolloutStrategy: strategy(),
			},
		}
		notBound := computeSRM(goalResults(5000, 4950)[0].VariationResults, flag, DefaultSRMThreshold)
		assert.Equal(t, eventcounter.SrmResult_MISMATCH, notBound.Status)
		assert.InDelta(t, 0.95, notBound.Variations[0].ExpectedWeight, 1e-9)
	})

	t.Run("an experiment bound to the default strategy", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		exp := experiment(&experimentproto.Enrollment{SamplingSeed: "seed", RolloutStrategy: strategy()})
		res := calc.computeExperimentSRM(context.Background(), "env-1", exp, goalResults(5000, 4950))
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_OK, res.Status)
	})

	t.Run("an empty enrollment is still an enrollment", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		res := calc.computeExperimentSRM(
			context.Background(), "env-1", experiment(&experimentproto.Enrollment{}), goalResults(5000, 4950),
		)
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_SKIPPED, res.Status)
		assert.Equal(t, errSRMEnrollmentStrategyMissing.Error(), res.SkipReason)
	})

	t.Run("enrolled users that are not split by the weights are a MISMATCH", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		exp := experiment(&experimentproto.Enrollment{RuleId: "rule-1", RolloutStrategy: strategy()})
		res := calc.computeExperimentSRM(context.Background(), "env-1", exp, goalResults(5300, 4700))
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_MISMATCH, res.Status)
	})

	t.Run("an uneven split of the weights", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		exp := experiment(&experimentproto.Enrollment{
			RuleId:          "rule-1",
			RolloutStrategy: enrollmentRollout(0, "", rolloutWeight("vid1", 70000), rolloutWeight("vid2", 30000)),
		})
		res := calc.computeExperimentSRM(context.Background(), "env-1", exp, goalResults(7000, 3020))
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_OK, res.Status)
		assert.InDelta(t, 0.7, res.Variations[0].ExpectedWeight, 1e-9)
		assert.InDelta(t, 0.3, res.Variations[1].ExpectedWeight, 1e-9)
	})

	t.Run("without goal results the check is SKIPPED", func(t *testing.T) {
		t.Parallel()
		calc, _ := newHoldoutSRMCalculator(t)
		exp := experiment(&experimentproto.Enrollment{RuleId: "rule-1", RolloutStrategy: strategy()})
		res := calc.computeExperimentSRM(context.Background(), "env-1", exp, nil)
		require.NotNil(t, res)
		assert.Equal(t, eventcounter.SrmResult_SKIPPED, res.Status)
	})
}

// An experiment that is not bound reads the flag, as before an experiment
// could be bound, and gets what the default strategy of the flag expects.
func TestComputeExperimentSRM_ExperimentWithoutEnrollmentReadsTheFlag(t *testing.T) {
	t.Parallel()
	calc, client := newHoldoutSRMCalculator(t)
	exp := &experimentproto.Experiment{Id: "exp-1", FeatureId: "feature-1", FeatureVersion: 3}
	flag := &featureproto.Feature{
		Id:      "feature-1",
		Version: 3,
		DefaultStrategy: &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: enrollmentRollout(
				10, "vid1", rolloutWeight("vid1", 50000), rolloutWeight("vid2", 50000),
			),
		},
	}
	request := &featureproto.GetFeatureRequest{
		Id:             "feature-1",
		EnvironmentId:  "env-1",
		FeatureVersion: wrapperspb.Int32(3),
	}
	client.EXPECT().GetFeature(gomock.Any(), gomock.Cond(func(req *featureproto.GetFeatureRequest) bool {
		return proto.Equal(request, req)
	})).Return(&featureproto.GetFeatureResponse{Feature: flag}, nil).Times(1)
	results := []*eventcounter.VariationResult{vr("vid1", 9500), vr("vid2", 480)}

	res := calc.computeExperimentSRM(
		context.Background(), "env-1", exp, []*eventcounter.GoalResult{{VariationResults: results}},
	)

	require.NotNil(t, res)
	expected := computeSRM(results, flag, DefaultSRMThreshold)
	assert.True(t, proto.Equal(expected, res), "expected %v, got %v", expected, res)
	assert.Equal(t, eventcounter.SrmResult_OK, res.Status)
	assert.InDelta(t, 0.95, res.Variations[0].ExpectedWeight, 1e-9)
}
