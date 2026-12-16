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

package domain

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	enrollmentTestFeatureID      = "feature-1"
	enrollmentTestFeatureVersion = int32(7)
	enrollmentTestSeed           = "seed-1"
	enrollmentTestRuleID         = "rule-1"
	enrollmentTestStartAt        = int64(1000)
	enrollmentTestStopAt         = int64(2000)
	// With the feature ID and the seed above, the first user is just inside an
	// audience of 50 percent and the second one just outside it.
	// TestEnrollmentTestUsers holds that.
	enrollmentTestUserIn  = "user-63962"
	enrollmentTestUserOut = "user-108559"
)

func enrollmentTestStrategy(percentage int32) *featureproto.RolloutStrategy {
	strategy := &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-a", Weight: 50000},
			{Variation: "variation-b", Weight: 50000},
		},
	}
	if percentage > 0 {
		strategy.Audience = &featureproto.Audience{
			Percentage:       percentage,
			DefaultVariation: "variation-a",
		}
	}
	return strategy
}

func enrollmentTestExperiment(enrollment *experimentproto.Enrollment) *experimentproto.Experiment {
	return &experimentproto.Experiment{
		Id:             "experiment-1",
		FeatureId:      enrollmentTestFeatureID,
		FeatureVersion: enrollmentTestFeatureVersion,
		StartAt:        enrollmentTestStartAt,
		StopAt:         enrollmentTestStopAt,
		Enrollment:     enrollment,
	}
}

func enrollmentTestRuleReason(ruleID string) *featureproto.Reason {
	return &featureproto.Reason{Type: featureproto.Reason_RULE, RuleId: ruleID}
}

func TestEnrollmentTestUsers(t *testing.T) {
	t.Parallel()
	strategy := enrollmentTestStrategy(50)
	require.True(t, evaluation.IsInAudience(
		strategy, enrollmentTestFeatureID, enrollmentTestUserIn, enrollmentTestSeed,
	))
	require.False(t, evaluation.IsInAudience(
		strategy, enrollmentTestFeatureID, enrollmentTestUserOut, enrollmentTestSeed,
	))
}

func TestHasEnrollment(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc       string
		experiment *experimentproto.Experiment
		expected   bool
	}{
		{
			desc:       "a nil experiment has none",
			experiment: nil,
			expected:   false,
		},
		{
			desc:       "an experiment without the message has none",
			experiment: enrollmentTestExperiment(nil),
			expected:   false,
		},
		{
			desc:       "an empty message is an enrollment: the default strategy of a flag with an empty seed",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{}),
			expected:   true,
		},
		{
			desc: "an enrollment bound to a rule",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{
				RuleId:          enrollmentTestRuleID,
				SamplingSeed:    enrollmentTestSeed,
				RolloutStrategy: enrollmentTestStrategy(50),
			}),
			expected: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, HasEnrollment(p.experiment))
		})
	}
}

func TestIsEnrolled(t *testing.T) {
	t.Parallel()
	ruleEnrollment := func(percentage int32) *experimentproto.Enrollment {
		return &experimentproto.Enrollment{
			RuleId:          enrollmentTestRuleID,
			SamplingSeed:    enrollmentTestSeed,
			RolloutStrategy: enrollmentTestStrategy(percentage),
		}
	}
	defaultEnrollment := func(percentage int32) *experimentproto.Enrollment {
		return &experimentproto.Enrollment{
			SamplingSeed:    enrollmentTestSeed,
			RolloutStrategy: enrollmentTestStrategy(percentage),
		}
	}
	// An evaluation every test of the rule passes for an experiment bound to
	// the rule with an audience of 50 percent. Each pattern changes one thing.
	enrolled := func(change func(*EvaluationFacts)) *EvaluationFacts {
		facts := &EvaluationFacts{
			FeatureID:      enrollmentTestFeatureID,
			FeatureVersion: enrollmentTestFeatureVersion,
			Timestamp:      1500,
			Reason:         enrollmentTestRuleReason(enrollmentTestRuleID),
			UserID:         enrollmentTestUserIn,
		}
		if change != nil {
			change(facts)
		}
		return facts
	}
	patterns := []struct {
		desc       string
		enrollment *experimentproto.Enrollment
		facts      *EvaluationFacts
		expected   bool
		// outsideWindow is set when the window is the only test that fails.
		// CanEnroll leaves the window out, and reports true for it.
		outsideWindow bool
	}{
		{
			desc:       "enrolled: every test passes",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(nil),
			expected:   true,
		},
		// Without an enrollment.
		{
			desc:       "an experiment without an enrollment enrolls nothing",
			enrollment: nil,
			facts:      enrolled(nil),
			expected:   false,
		},
		{
			desc:       "no evaluation",
			enrollment: ruleEnrollment(50),
			facts:      nil,
			expected:   false,
		},
		// 1. The flag version.
		{
			desc:       "another flag",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.FeatureID = "feature-2" }),
			expected:   false,
		},
		{
			desc:       "an earlier version of the flag",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.FeatureVersion = enrollmentTestFeatureVersion - 1 }),
			expected:   false,
		},
		{
			desc:       "a later version of the flag",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.FeatureVersion = enrollmentTestFeatureVersion + 1 }),
			expected:   false,
		},
		// 2. The window.
		{
			desc:          "one second before the start",
			enrollment:    ruleEnrollment(50),
			facts:         enrolled(func(f *EvaluationFacts) { f.Timestamp = enrollmentTestStartAt - 1 }),
			expected:      false,
			outsideWindow: true,
		},
		{
			desc:       "at the start",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Timestamp = enrollmentTestStartAt }),
			expected:   true,
		},
		{
			desc:       "at the stop",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Timestamp = enrollmentTestStopAt }),
			expected:   true,
		},
		{
			desc:          "one second after the stop",
			enrollment:    ruleEnrollment(50),
			facts:         enrolled(func(f *EvaluationFacts) { f.Timestamp = enrollmentTestStopAt + 1 }),
			expected:      false,
			outsideWindow: true,
		},
		// 3. The reason, for an experiment bound to a rule.
		{
			desc:       "bound to a rule: served by another rule",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Reason = enrollmentTestRuleReason("rule-2") }),
			expected:   false,
		},
		{
			desc:       "bound to a rule: a RULE reason without a rule ID",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Reason = enrollmentTestRuleReason("") }),
			expected:   false,
		},
		{
			desc:       "bound to a rule: served by the default strategy",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_DEFAULT}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: served by an individual target",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_TARGET}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: served the off variation",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_OFF_VARIATION}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: served by a prerequisite",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_PREREQUISITE}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: held out",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_HOLDOUT}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: a HOLDOUT reason that carries the bound rule ID",
			enrollment: ruleEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_HOLDOUT, RuleId: enrollmentTestRuleID}
			}),
			expected: false,
		},
		{
			desc:       "bound to a rule: no reason",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Reason = nil }),
			expected:   false,
		},
		// 3. The reason, for an experiment bound to the default strategy.
		{
			desc:       "bound to the default strategy: served by it",
			enrollment: defaultEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_DEFAULT}
			}),
			expected: true,
		},
		{
			desc:       "bound to the default strategy: a DEFAULT reason that carries a rule ID",
			enrollment: defaultEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_DEFAULT, RuleId: enrollmentTestRuleID}
			}),
			expected: true,
		},
		{
			desc:       "bound to the default strategy: served by a rule",
			enrollment: defaultEnrollment(50),
			facts:      enrolled(nil),
			expected:   false,
		},
		{
			desc:       "bound to the default strategy: a RULE reason without a rule ID",
			enrollment: defaultEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Reason = enrollmentTestRuleReason("") }),
			expected:   false,
		},
		{
			desc:       "bound to the default strategy: served by an individual target",
			enrollment: defaultEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_TARGET}
			}),
			expected: false,
		},
		{
			desc:       "bound to the default strategy: served the off variation",
			enrollment: defaultEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_OFF_VARIATION}
			}),
			expected: false,
		},
		{
			desc:       "bound to the default strategy: held out",
			enrollment: defaultEnrollment(50),
			facts: enrolled(func(f *EvaluationFacts) {
				f.Reason = &featureproto.Reason{Type: featureproto.Reason_HOLDOUT}
			}),
			expected: false,
		},
		{
			desc:       "bound to the default strategy: no reason",
			enrollment: defaultEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.Reason = nil }),
			expected:   false,
		},
		// 4. The audience.
		{
			desc:       "a user outside the audience",
			enrollment: ruleEnrollment(50),
			facts:      enrolled(func(f *EvaluationFacts) { f.UserID = enrollmentTestUserOut }),
			expected:   false,
		},
		{
			desc:       "the same user when the strategy has no audience",
			enrollment: ruleEnrollment(0),
			facts:      enrolled(func(f *EvaluationFacts) { f.UserID = enrollmentTestUserOut }),
			expected:   true,
		},
		{
			desc:       "the same user when the audience is 100 percent",
			enrollment: ruleEnrollment(100),
			facts:      enrolled(func(f *EvaluationFacts) { f.UserID = enrollmentTestUserOut }),
			expected:   true,
		},
		{
			desc: "the gate uses the seed of the enrollment",
			enrollment: &experimentproto.Enrollment{
				RuleId:          enrollmentTestRuleID,
				SamplingSeed:    "seed-2",
				RolloutStrategy: enrollmentTestStrategy(50),
			},
			// In the audience with seed-1, outside it with seed-2.
			facts:    enrolled(func(f *EvaluationFacts) { f.UserID = "user-6" }),
			expected: false,
		},
		{
			desc: "an enrollment without a strategy has no gate",
			enrollment: &experimentproto.Enrollment{
				RuleId:       enrollmentTestRuleID,
				SamplingSeed: enrollmentTestSeed,
			},
			facts:    enrolled(func(f *EvaluationFacts) { f.UserID = enrollmentTestUserOut }),
			expected: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			experiment := enrollmentTestExperiment(p.enrollment)
			assert.Equal(t, p.expected, IsEnrolled(experiment, p.facts))
			// Without the window, the answer is the same for every other test.
			assert.Equal(t, p.expected || p.outsideWindow, CanEnroll(experiment, p.facts))
		})
	}
}

func TestIsEnrolledNilExperiment(t *testing.T) {
	t.Parallel()
	assert.False(t, IsEnrolled(nil, &EvaluationFacts{}))
	assert.False(t, CanEnroll(nil, &EvaluationFacts{}))
}

// The window of an experiment can change while it runs. CanEnroll gives the
// same answer for an evaluation whatever the window is, and IsEnrolled gives
// that answer inside the window only.
func TestCanEnrollIgnoresTheWindow(t *testing.T) {
	t.Parallel()
	experiment := enrollmentTestExperiment(&experimentproto.Enrollment{
		RuleId:          enrollmentTestRuleID,
		SamplingSeed:    enrollmentTestSeed,
		RolloutStrategy: enrollmentTestStrategy(50),
	})
	facts := func(userID string, timestamp int64) *EvaluationFacts {
		return &EvaluationFacts{
			FeatureID:      enrollmentTestFeatureID,
			FeatureVersion: enrollmentTestFeatureVersion,
			Timestamp:      timestamp,
			Reason:         enrollmentTestRuleReason(enrollmentTestRuleID),
			UserID:         userID,
		}
	}
	after := enrollmentTestStopAt + 60
	assert.True(t, CanEnroll(experiment, facts(enrollmentTestUserIn, after)))
	assert.False(t, IsEnrolled(experiment, facts(enrollmentTestUserIn, after)))
	assert.False(t, CanEnroll(experiment, facts(enrollmentTestUserOut, after)))

	// The experiment is extended: the same evaluation is now enrolled.
	experiment.StopAt = after
	assert.True(t, CanEnroll(experiment, facts(enrollmentTestUserIn, after)))
	assert.True(t, IsEnrolled(experiment, facts(enrollmentTestUserIn, after)))
	assert.False(t, CanEnroll(experiment, facts(enrollmentTestUserOut, after)))
}

func TestIsInEnrollmentAudience(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc       string
		experiment *experimentproto.Experiment
		userID     string
		expected   bool
	}{
		{
			desc:       "a nil experiment has no gate",
			experiment: nil,
			userID:     enrollmentTestUserOut,
			expected:   true,
		},
		{
			desc:       "an experiment without an enrollment has no gate",
			experiment: enrollmentTestExperiment(nil),
			userID:     enrollmentTestUserOut,
			expected:   true,
		},
		{
			desc: "a user inside the audience",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{
				RuleId:          enrollmentTestRuleID,
				SamplingSeed:    enrollmentTestSeed,
				RolloutStrategy: enrollmentTestStrategy(50),
			}),
			userID:   enrollmentTestUserIn,
			expected: true,
		},
		{
			desc: "a user outside the audience",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{
				RuleId:          enrollmentTestRuleID,
				SamplingSeed:    enrollmentTestSeed,
				RolloutStrategy: enrollmentTestStrategy(50),
			}),
			userID:   enrollmentTestUserOut,
			expected: false,
		},
		{
			desc: "a user outside the audience of an experiment bound to the default strategy",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{
				SamplingSeed:    enrollmentTestSeed,
				RolloutStrategy: enrollmentTestStrategy(50),
			}),
			userID:   enrollmentTestUserOut,
			expected: false,
		},
		{
			desc: "a strategy without an audience has no gate",
			experiment: enrollmentTestExperiment(&experimentproto.Enrollment{
				RuleId:          enrollmentTestRuleID,
				SamplingSeed:    enrollmentTestSeed,
				RolloutStrategy: enrollmentTestStrategy(0),
			}),
			userID:   enrollmentTestUserOut,
			expected: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, IsInEnrollmentAudience(p.experiment, p.userID))
		})
	}
}

// The gate is the one of the evaluator: a user the evaluator serves a variation
// of the split is in, and a user it serves the default variation of the
// audience is out.
func TestIsInEnrollmentAudienceMatchesEvaluator(t *testing.T) {
	t.Parallel()
	const defaultVariation = "variation-default"
	strategy := &featureproto.RolloutStrategy{
		Variations: []*featureproto.RolloutStrategy_Variation{
			{Variation: "variation-a", Weight: 50000},
			{Variation: "variation-b", Weight: 50000},
		},
		Audience: &featureproto.Audience{Percentage: 30, DefaultVariation: defaultVariation},
	}
	feature := &featureproto.Feature{
		Id:      enrollmentTestFeatureID,
		Version: enrollmentTestFeatureVersion,
		Enabled: true,
		Variations: []*featureproto.Variation{
			{Id: "variation-a"}, {Id: "variation-b"}, {Id: defaultVariation},
		},
		DefaultStrategy: &featureproto.Strategy{
			Type:            featureproto.Strategy_ROLLOUT,
			RolloutStrategy: strategy,
		},
		OffVariation: "variation-a",
		SamplingSeed: enrollmentTestSeed,
	}
	experiment := enrollmentTestExperiment(&experimentproto.Enrollment{
		SamplingSeed:    feature.SamplingSeed,
		RolloutStrategy: strategy,
	})
	var in, out int
	for i := 0; i < 500; i++ {
		user := &userproto.User{Id: fmt.Sprintf("user-%d", i)}
		evaluations, err := evaluation.NewEvaluator().EvaluateFeatures(
			[]*featureproto.Feature{feature}, user, nil, nil, "",
		)
		require.NoError(t, err)
		require.Len(t, evaluations.Evaluations, 1)
		served := evaluations.Evaluations[0]
		require.Equal(t, featureproto.Reason_DEFAULT, served.Reason.Type)
		if IsInEnrollmentAudience(experiment, user.Id) {
			in++
			assert.NotEqual(t, defaultVariation, served.VariationId, user.Id)
		} else {
			out++
			assert.Equal(t, defaultVariation, served.VariationId, user.Id)
		}
	}
	assert.NotZero(t, in)
	assert.NotZero(t, out)
}

func TestNewEvaluationFacts(t *testing.T) {
	t.Parallel()
	reason := enrollmentTestRuleReason(enrollmentTestRuleID)
	patterns := []struct {
		desc     string
		event    *eventproto.EvaluationEvent
		expected *EvaluationFacts
	}{
		{
			desc:     "no event",
			event:    nil,
			expected: &EvaluationFacts{},
		},
		{
			desc: "the user ID of the event",
			event: &eventproto.EvaluationEvent{
				FeatureId:      enrollmentTestFeatureID,
				FeatureVersion: enrollmentTestFeatureVersion,
				Timestamp:      1500,
				Reason:         reason,
				UserId:         "user-1",
				User:           &userproto.User{Id: "user-2"},
			},
			expected: &EvaluationFacts{
				FeatureID:      enrollmentTestFeatureID,
				FeatureVersion: enrollmentTestFeatureVersion,
				Timestamp:      1500,
				Reason:         reason,
				UserID:         "user-1",
			},
		},
		{
			desc: "the ID of the user when the event has no user ID",
			event: &eventproto.EvaluationEvent{
				FeatureId: enrollmentTestFeatureID,
				User:      &userproto.User{Id: "user-2"},
			},
			expected: &EvaluationFacts{FeatureID: enrollmentTestFeatureID, UserID: "user-2"},
		},
		{
			desc:     "an event without a user",
			event:    &eventproto.EvaluationEvent{FeatureId: enrollmentTestFeatureID},
			expected: &EvaluationFacts{FeatureID: enrollmentTestFeatureID},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, NewEvaluationFacts(p.event))
		})
	}
}
