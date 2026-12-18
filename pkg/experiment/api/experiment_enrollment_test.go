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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	pb "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// expectNoOtherExperiment answers the list of the experiments of the flag
// that are not finished with an empty list, once.
func expectNoOtherExperiment(s *experimentService) {
	expectNoOtherExperimentCall(s)
}

// expectNoOtherExperimentCall is expectNoOtherExperiment for a test that
// orders the call, so the lock of the flag comes before it.
func expectNoOtherExperimentCall(s *experimentService) *gomock.Call {
	return s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return(nil, 0, int64(0), nil)
}

// expectOtherExperiments answers the list of the experiments of the flag
// that are not finished, once.
func expectOtherExperiments(s *experimentService, others ...*experimentproto.Experiment) {
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return(others, len(others), int64(len(others)), nil)
}

// expectExperimentsUnderFlagLock is the transaction of a creation that
// reaches the period check. It locks the flag at the version the experiment
// was built from, and then lists the experiments of the flag. The experiment
// is not written.
func expectExperimentsUnderFlagLock(
	s *experimentService,
	others []*experimentproto.Experiment,
	listErr error,
) {
	expectCreateTransaction(s)
	lock := expectFlagLock(s, "fid", "ns0").Return(lockedFlag(newEnrollmentFeature().Version), nil)
	list := s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).After(lock)
	if listErr != nil {
		list.Return(nil, 0, int64(0), listErr)
		return
	}
	list.Return(others, len(others), int64(len(others)), nil)
}

func newEnrollmentRollout(percentage int32) *featureproto.RolloutStrategy {
	s := &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-a-id", Weight: 70000},
			{Variation: "variation-b-id", Weight: 30000},
			{Variation: "variation-c-id", Weight: 0},
		},
	}
	if percentage > 0 {
		s.Audience = &featureproto.Audience{Percentage: percentage, DefaultVariation: "variation-c-id"}
	}
	return s
}

// newEnrollmentFeature is a flag whose default strategy is a rollout, with a
// rule that is a rollout, a rule that serves one variation, and two rules
// whose rollout gives a weight to one variation only.
func newEnrollmentFeature() *featureproto.Feature {
	return &featureproto.Feature{
		Id:           "fid",
		Version:      3,
		Enabled:      true,
		SamplingSeed: "flag-seed",
		Variations: []*featureproto.Variation{
			{Id: "variation-a-id"},
			{Id: "variation-b-id"},
			{Id: "variation-c-id"},
			{Id: "variation-d-id"},
		},
		Rules: []*featureproto.Rule{
			{
				Id: "rule-rollout",
				Strategy: &featureproto.Strategy{
					Type:            featureproto.Strategy_ROLLOUT,
					RolloutStrategy: newEnrollmentRollout(10),
				},
			},
			{
				Id: "rule-fixed",
				Strategy: &featureproto.Strategy{
					Type:          featureproto.Strategy_FIXED,
					FixedStrategy: &featureproto.FixedStrategy{Variation: "variation-a-id"},
				},
			},
			{
				Id: "rule-one-weight",
				Strategy: &featureproto.Strategy{
					Type: featureproto.Strategy_ROLLOUT,
					RolloutStrategy: &featureproto.RolloutStrategy{
						Variations: []*featureproto.RolloutStrategy_Variation{
							{Variation: "variation-a-id", Weight: 100000},
							{Variation: "variation-b-id", Weight: 0},
						},
					},
				},
			},
			{
				Id: "rule-one-variation-twice",
				Strategy: &featureproto.Strategy{
					Type: featureproto.Strategy_ROLLOUT,
					RolloutStrategy: &featureproto.RolloutStrategy{
						Variations: []*featureproto.RolloutStrategy_Variation{
							{Variation: "variation-a-id", Weight: 50000},
							{Variation: "variation-a-id", Weight: 50000},
						},
					},
				},
			},
		},
		DefaultStrategy: &featureproto.Strategy{
			Type:            featureproto.Strategy_ROLLOUT,
			RolloutStrategy: newEnrollmentRollout(0),
		},
	}
}

func enrollmentVariationIDs(variations []*featureproto.Variation) []string {
	ids := make([]string, 0, len(variations))
	for _, v := range variations {
		ids = append(ids, v.Id)
	}
	return ids
}

func TestNewEnrollment(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc            string
		feature         func(f *featureproto.Feature)
		target          *experimentproto.EnrollmentTarget
		baseVariationID string
		expected        *experimentproto.Enrollment
		expectedErr     error
	}{
		{
			desc:            "no target: no enrollment",
			target:          nil,
			baseVariationID: "variation-d-id",
			expected:        nil,
		},
		{
			desc:            "a rule of the flag",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-rollout"},
			baseVariationID: "variation-a-id",
			expected: &experimentproto.Enrollment{
				RuleId:          "rule-rollout",
				SamplingSeed:    "flag-seed",
				RolloutStrategy: newEnrollmentRollout(10),
			},
		},
		{
			desc:            "the default strategy",
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-b-id",
			expected: &experimentproto.Enrollment{
				SamplingSeed:    "flag-seed",
				RolloutStrategy: newEnrollmentRollout(0),
			},
		},
		{
			desc:            "a flag without a sampling seed",
			feature:         func(f *featureproto.Feature) { f.SamplingSeed = "" },
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expected: &experimentproto.Enrollment{
				RolloutStrategy: newEnrollmentRollout(0),
			},
		},
		{
			desc:            "the rule is not a rule of the flag",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-of-another-flag"},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRuleNotFound.Err(),
		},
		{
			desc:            "the rule serves one variation",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-fixed"},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentStrategyNotRollout.Err(),
		},
		{
			desc: "the default strategy serves one variation",
			feature: func(f *featureproto.Feature) {
				f.DefaultStrategy = &featureproto.Strategy{
					Type:          featureproto.Strategy_FIXED,
					FixedStrategy: &featureproto.FixedStrategy{Variation: "variation-a-id"},
				}
			},
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentStrategyNotRollout.Err(),
		},
		{
			desc:            "the flag has no default strategy",
			feature:         func(f *featureproto.Feature) { f.DefaultStrategy = nil },
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentStrategyNotRollout.Err(),
		},
		{
			desc: "a rollout type without a rollout",
			feature: func(f *featureproto.Feature) {
				f.DefaultStrategy = &featureproto.Strategy{Type: featureproto.Strategy_ROLLOUT}
			},
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentStrategyNotRollout.Err(),
		},
		{
			desc:            "the rollout gives a weight to one variation",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-one-weight"},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc:            "the rollout gives a weight to one variation, and the base variation has none",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-one-weight"},
			baseVariationID: "variation-b-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc:            "a variation the rollout lists twice is one variation",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-one-variation-twice"},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc: "the rollout gives a weight to no variation",
			feature: func(f *featureproto.Feature) {
				for _, v := range f.DefaultStrategy.RolloutStrategy.Variations {
					v.Weight = 0
				}
			},
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc: "the rollout lists no variation",
			feature: func(f *featureproto.Feature) {
				f.DefaultStrategy.RolloutStrategy.Variations = nil
			},
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc: "the second variation with a weight is not a variation of the flag",
			feature: func(f *featureproto.Feature) {
				f.DefaultStrategy.RolloutStrategy.Variations = []*featureproto.RolloutStrategy_Variation{
					{Variation: "variation-a-id", Weight: 50000},
					{Variation: "variation-of-another-flag", Weight: 50000},
				}
			},
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-a-id",
			expectedErr:     statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc:            "the base variation has a weight of 0 in the rollout",
			target:          &experimentproto.EnrollmentTarget{RuleId: "rule-rollout"},
			baseVariationID: "variation-c-id",
			expectedErr:     statusEnrollmentBaseVariationNotInRollout.Err(),
		},
		{
			desc:            "the base variation is not in the rollout",
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: "variation-d-id",
			expectedErr:     statusEnrollmentBaseVariationNotInRollout.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			feature := newEnrollmentFeature()
			if p.feature != nil {
				p.feature(feature)
			}
			actual, err := newEnrollment(feature, p.target, p.baseVariationID)
			assert.Equal(t, p.expectedErr, err)
			if p.expected == nil {
				// Nil is what tells an experiment without an enrollment apart.
				assert.Nil(t, actual)
				return
			}
			assert.True(t, pb.Equal(p.expected, actual), "expected %v, got %v", p.expected, actual)
		})
	}
}

// Creating copies the rollout of the bound strategy. The start reads the
// flag again.
func TestNewEnrollmentCopiesTheStrategy(t *testing.T) {
	t.Parallel()
	feature := newEnrollmentFeature()
	enrollment, err := newEnrollment(
		feature, &experimentproto.EnrollmentTarget{RuleId: "rule-rollout"}, "variation-a-id",
	)
	require.NoError(t, err)
	rollout := feature.Rules[0].Strategy.RolloutStrategy
	rollout.Audience.Percentage = 90
	rollout.Variations[0].Weight = 1
	feature.SamplingSeed = "another-seed"
	assert.True(t, pb.Equal(&experimentproto.Enrollment{
		RuleId:          "rule-rollout",
		SamplingSeed:    "flag-seed",
		RolloutStrategy: newEnrollmentRollout(10),
	}, enrollment), "got %v", enrollment)
}

func TestServedVariations(t *testing.T) {
	t.Parallel()
	weights := func(pairs ...any) *featureproto.RolloutStrategy {
		rollout := &featureproto.RolloutStrategy{}
		for i := 0; i < len(pairs); i += 2 {
			rollout.Variations = append(rollout.Variations, &featureproto.RolloutStrategy_Variation{
				Variation: pairs[i].(string), Weight: int32(pairs[i+1].(int)),
			})
		}
		return rollout
	}
	patterns := []struct {
		desc     string
		rollout  *featureproto.RolloutStrategy
		expected []string
	}{
		{
			desc:     "the variations with a weight, without the one that has none and the one that is not listed",
			rollout:  newEnrollmentRollout(10),
			expected: []string{"variation-a-id", "variation-b-id"},
		},
		{
			desc: "in the order of the flag, not of the rollout",
			rollout: weights(
				"variation-d-id", 10000, "variation-b-id", 20000, "variation-a-id", 30000, "variation-c-id", 40000,
			),
			expected: []string{"variation-a-id", "variation-b-id", "variation-c-id", "variation-d-id"},
		},
		{
			desc:     "a variation listed twice is one variation",
			rollout:  weights("variation-a-id", 0, "variation-b-id", 50000, "variation-a-id", 50000),
			expected: []string{"variation-a-id", "variation-b-id"},
		},
		{
			desc:     "a variation that is not one of the flag is left out",
			rollout:  weights("variation-a-id", 50000, "variation-of-another-flag", 50000),
			expected: []string{"variation-a-id"},
		},
		{
			desc: "the default variation of the audience is not served by the weights",
			rollout: func() *featureproto.RolloutStrategy {
				rollout := weights("variation-a-id", 50000, "variation-b-id", 50000)
				rollout.Audience = &featureproto.Audience{Percentage: 10, DefaultVariation: "variation-c-id"}
				return rollout
			}(),
			expected: []string{"variation-a-id", "variation-b-id"},
		},
		{
			desc:     "no weight",
			rollout:  weights("variation-a-id", 0, "variation-b-id", 0),
			expected: []string{},
		},
		{
			desc:     "no rollout",
			rollout:  nil,
			expected: []string{},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			feature := newEnrollmentFeature()
			served := servedVariations(feature, p.rollout)
			assert.Equal(t, p.expected, enrollmentVariationIDs(served))
			// The variations are the ones of the flag, as the flag has them.
			for _, v := range served {
				assert.Contains(t, feature.Variations, v)
			}
		})
	}
}

func TestOverlapsExperimentWithEnrollment(t *testing.T) {
	t.Parallel()
	bound := &experimentproto.Enrollment{}
	newExperiment := func(id string, startAt, stopAt int64, enrollment *experimentproto.Enrollment) *experimentproto.Experiment {
		return &experimentproto.Experiment{Id: id, StartAt: startAt, StopAt: stopAt, Enrollment: enrollment}
	}
	patterns := []struct {
		desc       string
		experiment *experimentproto.Experiment
		others     []*experimentproto.Experiment
		expected   bool
	}{
		{
			desc:       "no other experiment",
			experiment: newExperiment("new", 100, 200, bound),
			expected:   false,
		},
		{
			desc:       "neither has an enrollment: they may overlap",
			experiment: newExperiment("new", 100, 200, nil),
			others:     []*experimentproto.Experiment{newExperiment("other", 100, 200, nil)},
			expected:   false,
		},
		{
			desc:       "the experiment has an enrollment",
			experiment: newExperiment("new", 100, 200, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 150, 250, nil)},
			expected:   true,
		},
		{
			desc:       "the other has an enrollment",
			experiment: newExperiment("new", 100, 200, nil),
			others:     []*experimentproto.Experiment{newExperiment("other", 150, 250, bound)},
			expected:   true,
		},
		{
			desc:       "both have an enrollment",
			experiment: newExperiment("new", 100, 200, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 50, 150, bound)},
			expected:   true,
		},
		{
			desc:       "the other is inside the experiment",
			experiment: newExperiment("new", 100, 200, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 120, 130, nil)},
			expected:   true,
		},
		{
			desc:       "the experiment is inside the other",
			experiment: newExperiment("new", 120, 130, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 100, 200, nil)},
			expected:   true,
		},
		{
			desc:       "the experiment starts at the second the other stops",
			experiment: newExperiment("new", 200, 300, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 100, 200, nil)},
			expected:   true,
		},
		{
			desc:       "the experiment stops at the second the other starts",
			experiment: newExperiment("new", 100, 200, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 200, 300, nil)},
			expected:   true,
		},
		{
			desc:       "the experiment starts one second after the other stops",
			experiment: newExperiment("new", 201, 300, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 100, 200, bound)},
			expected:   false,
		},
		{
			desc:       "the experiment stops one second before the other starts",
			experiment: newExperiment("new", 100, 199, bound),
			others:     []*experimentproto.Experiment{newExperiment("other", 200, 300, bound)},
			expected:   false,
		},
		{
			desc:       "the experiment itself is not another experiment",
			experiment: newExperiment("same", 100, 200, bound),
			others:     []*experimentproto.Experiment{newExperiment("same", 50, 150, bound)},
			expected:   false,
		},
		{
			desc:       "one of several overlaps",
			experiment: newExperiment("new", 100, 200, nil),
			others: []*experimentproto.Experiment{
				newExperiment("before", 10, 20, bound),
				newExperiment("not-bound", 100, 200, nil),
				newExperiment("bound", 190, 400, bound),
			},
			expected: true,
		},
		{
			desc:       "the one that overlaps has no enrollment, the one that has does not overlap",
			experiment: newExperiment("new", 100, 200, nil),
			others: []*experimentproto.Experiment{
				newExperiment("bound", 10, 20, bound),
				newExperiment("not-bound", 100, 200, nil),
			},
			expected: false,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, overlapsExperimentWithEnrollment(p.experiment, p.others))
		})
	}
}

// createEnrollmentExperimentService is createExperimentService with a flag
// that has rollout strategies. The flag is enabled and has no progressive
// rollout, so that it accepts one new experiment.
func createEnrollmentExperimentService(c *gomock.Controller) *experimentService {
	s := createExperimentService(c, nil, nil, nil)
	featureClient := featureclientmock.NewMockClient(c)
	featureClient.EXPECT().GetFeature(gomock.Any(), gomock.Any()).Return(
		&featureproto.GetFeatureResponse{Feature: newEnrollmentFeature()}, nil,
	).AnyTimes()
	s.featureClient = featureClient
	expectNoProgressiveRollout(s)
	return s
}

func TestCreateExperimentWithEnrollmentTarget(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()
	// expectCreated expects the experiment to be stored and published. The
	// transaction that stores it first locks the flag and finds no schedule
	// on it.
	expectCreated := func(s *experimentService, stored **domain.Experiment) {
		expectNoScheduleUnderFlagLock(s, newEnrollmentFeature().Version)
		s.goalStorage.(*storagemock.MockGoalStorage).EXPECT().GetGoal(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(&domain.Goal{
			Goal: &experimentproto.Goal{Id: "goalId", ConnectionType: experimentproto.Goal_EXPERIMENT},
		}, nil)
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().CreateExperimentIteration(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().CreateExperiment(
			gomock.Any(), gomock.Any(), "ns0",
		).DoAndReturn(func(_ context.Context, e *domain.Experiment, _ string) error {
			*stored = e
			return nil
		})
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	}
	newRequest := func(target *experimentproto.EnrollmentTarget, baseVariationID string) *experimentproto.CreateExperimentRequest {
		return &experimentproto.CreateExperimentRequest{
			EnvironmentId:    "ns0",
			FeatureId:        "fid",
			GoalIds:          []string{"goalId"},
			Name:             "exp0",
			StartAt:          1000,
			StopAt:           2000,
			BaseVariationId:  baseVariationID,
			EnrollmentTarget: target,
		}
	}
	bound := &experimentproto.Enrollment{RolloutStrategy: newEnrollmentRollout(0)}
	// Nothing is listed, stored or published where no expectation is set.
	patterns := []struct {
		desc        string
		setup       func(s *experimentService, stored **domain.Experiment)
		req         *experimentproto.CreateExperimentRequest
		expected    *experimentproto.Enrollment
		expectedErr error
	}{
		{
			desc:        "the rollout of the rule gives a weight to one variation",
			req:         newRequest(&experimentproto.EnrollmentTarget{RuleId: "rule-one-weight"}, "variation-a-id"),
			expectedErr: statusEnrollmentRolloutServesOneVariation.Err(),
		},
		{
			desc: "a rule: the experiment keeps the strategy of the rule",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectNoOtherExperiment(s)
				expectCreated(s, stored)
			},
			req: newRequest(&experimentproto.EnrollmentTarget{RuleId: "rule-rollout"}, "variation-a-id"),
			expected: &experimentproto.Enrollment{
				RuleId:          "rule-rollout",
				SamplingSeed:    "flag-seed",
				RolloutStrategy: newEnrollmentRollout(10),
			},
		},
		{
			desc: "the default strategy: the experiment keeps the default strategy",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectNoOtherExperiment(s)
				expectCreated(s, stored)
			},
			req: newRequest(&experimentproto.EnrollmentTarget{}, "variation-b-id"),
			expected: &experimentproto.Enrollment{
				SamplingSeed:    "flag-seed",
				RolloutStrategy: newEnrollmentRollout(0),
			},
		},
		{
			desc: "no target: the experiment has no enrollment",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectNoOtherExperiment(s)
				expectCreated(s, stored)
			},
			// A base variation no rollout serves is accepted without a target.
			req:      newRequest(nil, "variation-d-id"),
			expected: nil,
		},
		{
			desc: "no target, beside an experiment without an enrollment in the same period: created",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectOtherExperiments(s, &experimentproto.Experiment{Id: "other", StartAt: 1000, StopAt: 2000})
				expectCreated(s, stored)
			},
			req:      newRequest(nil, "variation-a-id"),
			expected: nil,
		},
		{
			desc: "a target, beside an experiment in another period: created",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectOtherExperiments(s,
					&experimentproto.Experiment{Id: "other", StartAt: 2001, StopAt: 3000, Enrollment: bound},
				)
				expectCreated(s, stored)
			},
			req: newRequest(&experimentproto.EnrollmentTarget{}, "variation-a-id"),
			expected: &experimentproto.Enrollment{
				SamplingSeed:    "flag-seed",
				RolloutStrategy: newEnrollmentRollout(0),
			},
		},
		{
			desc:        "the rule is not a rule of the flag",
			req:         newRequest(&experimentproto.EnrollmentTarget{RuleId: "rule-unknown"}, "variation-a-id"),
			expectedErr: statusEnrollmentRuleNotFound.Err(),
		},
		{
			desc:        "the rule serves one variation",
			req:         newRequest(&experimentproto.EnrollmentTarget{RuleId: "rule-fixed"}, "variation-a-id"),
			expectedErr: statusEnrollmentStrategyNotRollout.Err(),
		},
		{
			desc:        "the base variation has a weight of 0 in the rollout",
			req:         newRequest(&experimentproto.EnrollmentTarget{RuleId: "rule-rollout"}, "variation-c-id"),
			expectedErr: statusEnrollmentBaseVariationNotInRollout.Err(),
		},
		{
			desc:        "the base variation is not in the rollout",
			req:         newRequest(&experimentproto.EnrollmentTarget{}, "variation-d-id"),
			expectedErr: statusEnrollmentBaseVariationNotInRollout.Err(),
		},
		{
			desc: "a target, in the period of an experiment without an enrollment",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectExperimentsUnderFlagLock(s, []*experimentproto.Experiment{
					{Id: "other", StartAt: 2000, StopAt: 3000},
				}, nil)
			},
			req:         newRequest(&experimentproto.EnrollmentTarget{}, "variation-a-id"),
			expectedErr: statusExperimentPeriodOverlap.Err(),
		},
		{
			desc: "no target, in the period of an experiment with an enrollment",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectExperimentsUnderFlagLock(s, []*experimentproto.Experiment{
					{Id: "other", StartAt: 500, StopAt: 1000, Enrollment: bound},
				}, nil)
			},
			req:         newRequest(nil, "variation-a-id"),
			expectedErr: statusExperimentPeriodOverlap.Err(),
		},
		{
			desc: "the experiments of the flag cannot be listed",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectExperimentsUnderFlagLock(s, nil, errStorage)
			},
			req:         newRequest(&experimentproto.EnrollmentTarget{}, "variation-a-id"),
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := createEnrollmentExperimentService(gomock.NewController(t))
			var stored *domain.Experiment
			if p.setup != nil {
				p.setup(s, &stored)
			}
			resp, err := s.CreateExperiment(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
			if p.expectedErr != nil {
				assert.Nil(t, resp)
				assert.Nil(t, stored)
				return
			}
			require.NotNil(t, stored)
			if p.expected == nil {
				// Nil is what tells an experiment without an enrollment apart.
				assert.Nil(t, stored.Enrollment)
				assert.Nil(t, resp.Experiment.Enrollment)
			} else {
				assert.True(t, pb.Equal(p.expected, stored.Enrollment), "stored %v", stored.Enrollment)
				assert.True(t, pb.Equal(p.expected, resp.Experiment.Enrollment), "returned %v", resp.Experiment.Enrollment)
			}
			assert.Equal(t, int32(3), stored.FeatureVersion)
			assert.Equal(t, p.req.BaseVariationId, stored.BaseVariationId)
			// An experiment bound to a strategy has the variations the
			// strategy serves: both rollouts of the flag give a weight to
			// the first two. An experiment that is not bound has every
			// variation of the flag, as it always had.
			variations := []string{"variation-a-id", "variation-b-id", "variation-c-id", "variation-d-id"}
			if p.expected != nil {
				variations = variations[:2]
			}
			assert.Equal(t, variations, enrollmentVariationIDs(stored.Variations))
			assert.Equal(t, variations, enrollmentVariationIDs(resp.Experiment.Variations))
		})
	}
}

// The experiments a new experiment is checked against are the experiments of
// its flag that are waiting or running. The list runs under the lock of the
// flag, and the experiment is not written when the periods overlap.
func TestCreateExperimentListsTheExperimentsOfTheFlag(t *testing.T) {
	t.Parallel()
	s := createEnrollmentExperimentService(gomock.NewController(t))
	expectCreateTransaction(s)
	lock := expectFlagLock(s, "fid", "ns0").Return(lockedFlag(newEnrollmentFeature().Version), nil)
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(),
		v2es.ListExperimentsParams{
			EnvironmentID: "ns0",
			FeatureID:     "fid",
			Statuses: []experimentproto.Experiment_Status{
				experimentproto.Experiment_WAITING,
				experimentproto.Experiment_RUNNING,
			},
			Kinds: []experimentproto.Experiment_Kind{experimentproto.Experiment_KIND_EXPERIMENT},
		},
	).Return([]*experimentproto.Experiment{{
		Id: "other", StartAt: 1, StopAt: 5000, Enrollment: &experimentproto.Enrollment{},
	}}, 1, int64(1), nil).After(lock)
	_, err := s.CreateExperiment(createContextWithToken(), &experimentproto.CreateExperimentRequest{
		EnvironmentId:   "ns0",
		FeatureId:       "fid",
		GoalIds:         []string{"goalId"},
		Name:            "exp0",
		StartAt:         1000,
		StopAt:          2000,
		BaseVariationId: "variation-a-id",
	})
	assert.Equal(t, statusExperimentPeriodOverlap.Err(), err)
}

func TestUpdateExperimentPeriodOverlap(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()
	now := time.Now().Unix()
	const day = int64(24 * 60 * 60)
	bound := &experimentproto.Enrollment{RolloutStrategy: newEnrollmentRollout(0)}
	// The experiment that is updated waits for a period that starts tomorrow.
	newCurrent := func(enrollment *experimentproto.Enrollment) *experimentproto.Experiment {
		return &experimentproto.Experiment{
			Id:              "id-1",
			FeatureId:       "fid",
			Name:            "name",
			Status:          experimentproto.Experiment_WAITING,
			StartAt:         now + day,
			StopAt:          now + 2*day,
			BaseVariationId: "variation-a-id",
			Enrollment:      enrollment,
		}
	}
	expectRead := func(s *experimentService, current *experimentproto.Experiment) {
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
			gomock.Any(), "id-1", "ns0",
		).Return(&domain.Experiment{Experiment: current}, nil)
	}
	// expectReadBeforeTransaction is what a request that can move the period
	// does more: it reads the experiment before the transaction, to know
	// which flag the transaction locks. A period set by the request that
	// moves is then checked against the schedules of the flag, after the
	// other experiments. A start locks the flag and does not read the
	// schedules.
	expectReadBeforeTransaction := func(s *experimentService, current *experimentproto.Experiment) {
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
			gomock.Any(), "id-1", "ns0",
		).Return(&domain.Experiment{Experiment: current}, nil)
		expectFlagLock(s, "fid", "ns0")
	}
	expectUpdated := func(s *experimentService, stored **domain.Experiment) {
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
			gomock.Any(), gomock.Any(), "ns0",
		).DoAndReturn(func(_ context.Context, e *domain.Experiment, _ string) error {
			*stored = e
			return nil
		})
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	}
	newPeriod := &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		StartAt:       wrapperspb.Int64(now + 3*day),
		StopAt:        wrapperspb.Int64(now + 4*day),
	}
	// An experiment in the new period, and one in the period of today.
	inNewPeriod := func(enrollment *experimentproto.Enrollment) *experimentproto.Experiment {
		return &experimentproto.Experiment{
			Id: "other", FeatureId: "fid", StartAt: now + 4*day, StopAt: now + 5*day, Enrollment: enrollment,
		}
	}
	// Nothing is listed, stored or published where no expectation is set.
	patterns := []struct {
		desc  string
		setup func(s *experimentService, stored **domain.Experiment)
		req   *experimentproto.UpdateExperimentRequest
		// The enrollment of the experiment that is stored.
		enrollment  *experimentproto.Enrollment
		expectedErr error
	}{
		{
			desc: "the period does not change: the experiments of the flag are not read",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectRead(s, newCurrent(bound))
				expectUpdated(s, stored)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Name:          wrapperspb.String("new-name"),
			},
			enrollment: bound,
		},
		{
			desc: "the period is sent as it is: the experiments of the flag are not read",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectRead(s, newCurrent(bound))
				expectUpdated(s, stored)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(now + day),
				StopAt:        wrapperspb.Int64(now + 2*day),
			},
			enrollment: bound,
		},
		{
			desc: "the experiment is stopped: the experiments of the flag are not read",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectRead(s, newCurrent(bound))
				expectUpdated(s, stored)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
			},
			enrollment: bound,
		},
		{
			desc: "a new period with no other experiment",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectNoAutoOpsRule(s)
				expectRead(s, newCurrent(bound))
				// The list holds the experiment itself.
				expectOtherExperiments(s, newCurrent(bound))
				expectUpdated(s, stored)
			},
			req:        newPeriod,
			enrollment: bound,
		},
		{
			desc: "a new period beside an experiment, neither with an enrollment: updated",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(nil))
				expectNoAutoOpsRule(s)
				expectRead(s, newCurrent(nil))
				expectOtherExperiments(s, newCurrent(nil), inNewPeriod(nil))
				expectUpdated(s, stored)
			},
			req: newPeriod,
		},
		{
			desc: "a new period in the period of an experiment with an enrollment",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(nil))
				expectRead(s, newCurrent(nil))
				expectOtherExperiments(s, newCurrent(nil), inNewPeriod(bound))
			},
			req:         newPeriod,
			expectedErr: statusExperimentPeriodOverlap.Err(),
		},
		{
			desc: "a new period of an experiment with an enrollment, in the period of another",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectRead(s, newCurrent(bound))
				expectOtherExperiments(s, newCurrent(bound), inNewPeriod(nil))
			},
			req:         newPeriod,
			expectedErr: statusExperimentPeriodOverlap.Err(),
		},
		{
			desc: "started by hand, which starts it now, in the period of another",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectRead(s, newCurrent(bound))
				expectOtherExperiments(s, newCurrent(bound), &experimentproto.Experiment{
					Id: "other", FeatureId: "fid", StartAt: now - day, StopAt: now + day - 1,
				})
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_RUNNING,
				},
			},
			expectedErr: statusExperimentPeriodOverlap.Err(),
		},
		{
			desc: "started by hand with no other experiment",
			setup: func(s *experimentService, stored **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectRead(s, newCurrent(bound))
				expectOtherExperiments(s, newCurrent(bound))
				expectUpdated(s, stored)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_RUNNING,
				},
			},
			enrollment: bound,
		},
		{
			desc: "the experiments of the flag cannot be listed",
			setup: func(s *experimentService, _ **domain.Experiment) {
				expectReadBeforeTransaction(s, newCurrent(bound))
				expectRead(s, newCurrent(bound))
				s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), errStorage)
			},
			req:         newPeriod,
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := createExperimentService(gomock.NewController(t), nil, nil, nil)
			var stored *domain.Experiment
			p.setup(s, &stored)
			resp, err := s.UpdateExperiment(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
			if p.expectedErr != nil {
				assert.Nil(t, resp)
				assert.Nil(t, stored)
				return
			}
			require.NotNil(t, stored)
			// The stored enrollment is the one the case expects. A start that
			// writes the same rollout keeps it.
			if p.enrollment == nil {
				assert.Nil(t, stored.Enrollment)
			} else {
				assert.True(t, pb.Equal(p.enrollment, stored.Enrollment), "stored %v", stored.Enrollment)
			}
			assert.True(t, pb.Equal(stored.Experiment, resp.Experiment))
		})
	}
}

// The experiments an updated experiment is checked against are the
// experiments of its flag that are waiting or running.
func TestUpdateExperimentListsTheExperimentsOfTheFlag(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	s := createExperimentService(gomock.NewController(t), nil, nil, nil)
	s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	// The experiment is read before the transaction, to know which flag the
	// transaction locks, and again inside it, under the lock of its row.
	current := func() *domain.Experiment {
		return &domain.Experiment{Experiment: &experimentproto.Experiment{
			Id: "id-1", FeatureId: "fid", StartAt: now + 10, StopAt: now + 20,
		}}
	}
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
		gomock.Any(), "id-1", "ns0",
	).Return(current(), nil)
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
		gomock.Any(), "id-1", "ns0",
	).Return(current(), nil)
	expectFlagLock(s, "fid", "ns0")
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(),
		v2es.ListExperimentsParams{
			EnvironmentID: "ns0",
			FeatureID:     "fid",
			Statuses: []experimentproto.Experiment_Status{
				experimentproto.Experiment_WAITING,
				experimentproto.Experiment_RUNNING,
			},
			Kinds: []experimentproto.Experiment_Kind{experimentproto.Experiment_KIND_EXPERIMENT},
		},
	).Return([]*experimentproto.Experiment{{
		Id: "other", StartAt: now + 100, StopAt: now + 200, Enrollment: &experimentproto.Enrollment{},
	}}, 1, int64(1), nil)
	_, err := s.UpdateExperiment(createContextWithToken(), &experimentproto.UpdateExperimentRequest{
		Id:            "id-1",
		EnvironmentId: "ns0",
		StartAt:       wrapperspb.Int64(now + 150),
		StopAt:        wrapperspb.Int64(now + 300),
	})
	assert.Equal(t, statusExperimentPeriodOverlap.Err(), err)
}
