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
	"fmt"
	"sort"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	aoproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	linkedBoundFlagID = "flag-bound"
	linkedBoundRuleID = "rule-1"
	linkedBoundSeed   = "flag-seed"
	linkedBoundGoalID = "goal-bound"
	// linkedBoundAudience is the percentage of the audience of the bound
	// strategy in these tests.
	linkedBoundAudience = int32(30)
)

func newLinkedBoundStrategy(percentage int32) *ftproto.RolloutStrategy {
	strategy := &ftproto.RolloutStrategy{
		Variations: []*ftproto.RolloutStrategy_Variation{
			{Variation: "variation-a", Weight: 50000},
			{Variation: "variation-b", Weight: 50000},
		},
	}
	if percentage > 0 {
		strategy.Audience = &ftproto.Audience{Percentage: percentage, DefaultVariation: "variation-a"}
	}
	return strategy
}

// newLinkedBoundExperiment returns an experiment bound to a rule of its
// flag, or to the default strategy when ruleID is empty. Its window is the
// one of the measured group of the holdout tests.
func newLinkedBoundExperiment(ruleID string) *experimentproto.Experiment {
	return &experimentproto.Experiment{
		Id:             "exp-bound",
		FeatureId:      linkedBoundFlagID,
		FeatureVersion: 1,
		GoalIds:        []string{linkedBoundGoalID},
		StartAt:        linkedHoldoutStartAt,
		StopAt:         linkedHoldoutStopAt,
		Enrollment: &experimentproto.Enrollment{
			RuleId:          ruleID,
			SamplingSeed:    linkedBoundSeed,
			RolloutStrategy: newLinkedBoundStrategy(linkedBoundAudience),
		},
	}
}

// isInLinkedBoundAudience tells whether the user is in the audience of the
// strategy newLinkedBoundExperiment is bound to.
func isInLinkedBoundAudience(userID string) bool {
	return evaluation.IsInAudience(
		newLinkedBoundStrategy(linkedBoundAudience), linkedBoundFlagID, userID, linkedBoundSeed,
	)
}

// linkedBoundUser returns the first user ID that the test accepts.
func linkedBoundUser(t testing.TB, accept func(userID string) bool) string {
	t.Helper()
	for i := 0; i < 100000; i++ {
		id := fmt.Sprintf("user-%d", i)
		if accept(id) {
			return id
		}
	}
	require.FailNow(t, "no user ID was accepted")
	return ""
}

func linkedRuleReason(ruleID string) *ftproto.Reason {
	return &ftproto.Reason{Type: ftproto.Reason_RULE, RuleId: ruleID}
}

// newLinkedBoundEvaluation returns an evaluation event on the flag of the
// bound experiment, in its window, served by the bound rule.
func newLinkedBoundEvaluation(
	t testing.TB,
	id, userID string,
	edit func(*eventproto.EvaluationEvent),
) *eventproto.Event {
	t.Helper()
	return newLinkedHoldoutEvaluation(t, id, userID, func(e *eventproto.EvaluationEvent) {
		e.FeatureId = linkedBoundFlagID
		e.Reason = linkedRuleReason(linkedBoundRuleID)
		if edit != nil {
			edit(e)
		}
	})
}

func mustLinkedAny(t testing.TB, m proto.Message) *anypb.Any {
	t.Helper()
	a, err := anypb.New(m)
	require.NoError(t, err)
	return a
}

func sortedLinkedIDs(ids []string) []string {
	sorted := append([]string{}, ids...)
	sort.Strings(sorted)
	return sorted
}

func TestLinkedEventPublisherEnrollmentEvaluations(t *testing.T) {
	t.Parallel()
	in := linkedBoundUser(t, isInLinkedBoundAudience)
	out := linkedBoundUser(t, func(id string) bool { return !isInLinkedBoundAudience(id) })
	// One event for each way an event can fail to be enrolled. The events
	// outside the window of the experiment are published all the same: the
	// window is left to the subscriber, which may hold a newer one.
	events := func() []publisher.Message {
		return []publisher.Message{
			newLinkedBoundEvaluation(t, "enrolled", in, nil),
			newLinkedBoundEvaluation(t, "at-start", in, func(e *eventproto.EvaluationEvent) {
				e.Timestamp = linkedHoldoutStartAt
			}),
			newLinkedBoundEvaluation(t, "at-stop", in, func(e *eventproto.EvaluationEvent) {
				e.Timestamp = linkedHoldoutStopAt
			}),
			newLinkedBoundEvaluation(t, "user-of-the-event-only", in, func(e *eventproto.EvaluationEvent) {
				e.User = nil
			}),
			newLinkedBoundEvaluation(t, "user-of-the-user-only", in, func(e *eventproto.EvaluationEvent) {
				e.UserId = ""
			}),
			newLinkedBoundEvaluation(t, "before-start", in, func(e *eventproto.EvaluationEvent) {
				e.Timestamp = linkedHoldoutStartAt - 1
			}),
			newLinkedBoundEvaluation(t, "after-stop", in, func(e *eventproto.EvaluationEvent) {
				e.Timestamp = linkedHoldoutStopAt + 1
			}),
			newLinkedBoundEvaluation(t, "other-rule", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = linkedRuleReason("rule-2")
			}),
			newLinkedBoundEvaluation(t, "default", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_DEFAULT}
			}),
			newLinkedBoundEvaluation(t, "target", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_TARGET}
			}),
			newLinkedBoundEvaluation(t, "off", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_OFF_VARIATION}
			}),
			newLinkedBoundEvaluation(t, "held-out", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = linkedHoldoutReason(linkedHoldoutGroupID)
			}),
			newLinkedBoundEvaluation(t, "no-reason", in, func(e *eventproto.EvaluationEvent) {
				e.Reason = nil
			}),
			newLinkedBoundEvaluation(t, "out", out, nil),
			newLinkedBoundEvaluation(t, "out-default", out, func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_DEFAULT}
			}),
			newLinkedBoundEvaluation(t, "other-version", in, func(e *eventproto.EvaluationEvent) {
				e.FeatureVersion = 2
			}),
			newLinkedBoundEvaluation(t, "other-flag", in, func(e *eventproto.EvaluationEvent) {
				e.FeatureId = "flag-other"
			}),
		}
	}
	allOfTheFlagVersion := []string{
		"enrolled", "at-start", "at-stop", "user-of-the-event-only", "user-of-the-user-only",
		"before-start", "after-stop", "other-rule", "default", "target", "off", "held-out", "no-reason",
		"out", "out-default",
	}
	notBound := func() *experimentproto.Experiment {
		e := newLinkedBoundExperiment(linkedBoundRuleID)
		e.Id = "exp-not-bound"
		e.Enrollment = nil
		return e
	}
	patterns := []struct {
		desc        string
		experiments []*experimentproto.Experiment
		expected    []string
	}{
		{
			desc:        "bound to a rule: the events the rule enrolled",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment(linkedBoundRuleID)},
			expected: []string{
				"enrolled", "at-start", "at-stop", "user-of-the-event-only", "user-of-the-user-only",
				"before-start", "after-stop",
			},
		},
		{
			desc:        "bound to the default strategy: the events the default strategy enrolled",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment("")},
			expected:    []string{"default"},
		},
		{
			desc: "bound to a strategy without an audience: every user the rule served",
			experiments: []*experimentproto.Experiment{
				func() *experimentproto.Experiment {
					e := newLinkedBoundExperiment(linkedBoundRuleID)
					e.Enrollment.RolloutStrategy = newLinkedBoundStrategy(0)
					return e
				}(),
			},
			expected: []string{
				"enrolled", "at-start", "at-stop", "user-of-the-event-only", "user-of-the-user-only",
				"before-start", "after-stop", "out",
			},
		},
		{
			desc:        "not bound: every event of the flag version",
			experiments: []*experimentproto.Experiment{notBound()},
			expected:    allOfTheFlagVersion,
		},
		{
			desc: "an empty enrollment is an enrollment: the default strategy, without a gate",
			experiments: []*experimentproto.Experiment{
				func() *experimentproto.Experiment {
					e := newLinkedBoundExperiment("")
					e.Enrollment = &experimentproto.Enrollment{}
					return e
				}(),
			},
			expected: []string{"default", "out-default"},
		},
		{
			desc: "two bound experiments on the flag version: what either enrolled",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID),
				func() *experimentproto.Experiment {
					e := newLinkedBoundExperiment("rule-2")
					e.Id = "exp-bound-2"
					return e
				}(),
			},
			expected: []string{
				"enrolled", "at-start", "at-stop", "user-of-the-event-only", "user-of-the-user-only",
				"before-start", "after-stop", "other-rule",
			},
		},
		{
			desc: "a bound experiment and one that is not, on the flag version: every event",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID), notBound(),
			},
			expected: allOfTheFlagVersion,
		},
		{
			desc: "a bound experiment on another version of the flag",
			experiments: []*experimentproto.Experiment{
				func() *experimentproto.Experiment {
					e := newLinkedBoundExperiment(linkedBoundRuleID)
					e.FeatureVersion = 2
					return e
				}(),
			},
			expected: []string{"other-version"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			m := newLinkedTestMocks(gomock.NewController(t))
			m.expectRedis(t, &experimentproto.Experiments{Experiments: p.experiments}, &aoproto.AutoOpsRules{})
			m.expectPublish(nil)
			lp := newLinkedHoldoutPublisher(m)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, events()))
			assert.Equal(t, sortedLinkedIDs(p.expected), m.published[topicEvaluationDWH])
			assert.Empty(t, m.published[topicEvaluationOPS])
		})
	}
}

// The holdout rule publishes the events it needs on its own: an event that
// is not enrolled is published when a measured group needs it, and an event
// the group does not need is published when it is enrolled.
func TestLinkedEventPublisherEnrollmentAndHoldoutEvaluations(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	group.Features = []*ftproto.HoldoutGroupFeature{
		{FeatureId: linkedBoundFlagID, AddedAt: linkedHoldoutStartAt - 100},
	}
	measured := func(id string) bool {
		return evaluation.IsHeldOut(group, &userproto.User{Id: id}, nil) ||
			evaluation.IsInHoldoutComparisonRange(group, id)
	}
	measuredIn := linkedBoundUser(t, func(id string) bool { return measured(id) && isInLinkedBoundAudience(id) })
	measuredOut := linkedBoundUser(t, func(id string) bool { return measured(id) && !isInLinkedBoundAudience(id) })
	outsideIn := linkedBoundUser(t, func(id string) bool { return !measured(id) && isInLinkedBoundAudience(id) })
	outsideOut := linkedBoundUser(t, func(id string) bool { return !measured(id) && !isInLinkedBoundAudience(id) })
	byDefault := func(e *eventproto.EvaluationEvent) { e.Reason = &ftproto.Reason{Type: ftproto.Reason_DEFAULT} }
	evaluations := []publisher.Message{
		newLinkedBoundEvaluation(t, "measured-enrolled", measuredIn, nil),
		newLinkedBoundEvaluation(t, "measured-other-strategy", measuredIn, byDefault),
		newLinkedBoundEvaluation(t, "measured-out", measuredOut, nil),
		newLinkedBoundEvaluation(t, "outside-enrolled", outsideIn, nil),
		newLinkedBoundEvaluation(t, "outside-other-strategy", outsideIn, byDefault),
		newLinkedBoundEvaluation(t, "outside-out", outsideOut, nil),
	}

	t.Run("the measured groups are read", func(t *testing.T) {
		t.Parallel()
		m := newLinkedTestMocks(gomock.NewController(t))
		m.expectRedis(t, &experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
			newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(group),
		}}, &aoproto.AutoOpsRules{})
		m.expectMeasuredGroups(t, group)
		m.expectPublish(nil)
		lp := newLinkedHoldoutPublisher(m)
		assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
		assert.Equal(t, sortedLinkedIDs([]string{
			"measured-enrolled", "measured-other-strategy", "measured-out", "outside-enrolled",
		}), m.published[topicEvaluationDWH])
	})

	t.Run("the measured groups are not read: every event", func(t *testing.T) {
		t.Parallel()
		m := newLinkedTestMocks(gomock.NewController(t))
		m.expectRedis(t, &experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
			newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(group),
		}}, &aoproto.AutoOpsRules{})
		m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
		m.expectPublish(nil)
		lp := newLinkedHoldoutPublisher(m)
		assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
		assert.Len(t, m.published[topicEvaluationDWH], len(evaluations))
	})
}

func TestLinkedEventPublisherEnrollmentGoals(t *testing.T) {
	t.Parallel()
	hashGroup := newLinkedHoldoutHashGroup()
	hashGroup.GoalIds = []string{linkedBoundGoalID}
	segmentGroup := newLinkedHoldoutSegmentGroup()
	segmentGroup.GoalIds = []string{linkedBoundGoalID}
	measured := func(id string) bool {
		return evaluation.IsHeldOut(hashGroup, &userproto.User{Id: id}, nil) ||
			evaluation.IsInHoldoutComparisonRange(hashGroup, id)
	}
	// The second bound experiment is on another flag, so its audience is
	// another set of users.
	const otherFlagID = "flag-bound-2"
	otherBound := func() *experimentproto.Experiment {
		e := newLinkedBoundExperiment(linkedBoundRuleID)
		e.Id = "exp-bound-2"
		e.FeatureId = otherFlagID
		return e
	}
	isInOtherAudience := func(id string) bool {
		return evaluation.IsInAudience(newLinkedBoundStrategy(linkedBoundAudience), otherFlagID, id, linkedBoundSeed)
	}
	// The users of these tests are in the audience of neither bound
	// experiment unless their name says so, and outside the ranges of the
	// HASH group unless their name says so.
	users := map[string]string{
		"in": linkedBoundUser(t, func(id string) bool {
			return isInLinkedBoundAudience(id) && !isInOtherAudience(id) && !measured(id)
		}),
		"in-other": linkedBoundUser(t, func(id string) bool {
			return !isInLinkedBoundAudience(id) && isInOtherAudience(id) && !measured(id)
		}),
		"out": linkedBoundUser(t, func(id string) bool {
			return !isInLinkedBoundAudience(id) && !isInOtherAudience(id) && !measured(id)
		}),
		"out-measured": linkedBoundUser(t, func(id string) bool {
			return !isInLinkedBoundAudience(id) && !isInOtherAudience(id) && measured(id)
		}),
	}
	goals := func() []publisher.Message {
		messages := []publisher.Message{
			// A goal event without a user ID is never kept off the topic.
			newLinkedHoldoutGoal(t, "no-user", linkedBoundGoalID, ""),
			// The user ID is read from the user when the event has none.
			func() *eventproto.Event {
				e := &eventproto.GoalEvent{GoalId: linkedBoundGoalID, User: &userproto.User{Id: users["out"]}}
				return &eventproto.Event{Id: "out-user-only", Event: mustLinkedAny(t, e), EnvironmentId: linkedTestEnvID}
			}(),
			newLinkedHoldoutGoal(t, "other-goal", "goal-other", users["out"]),
		}
		for name, userID := range users {
			messages = append(messages, newLinkedHoldoutGoal(t, name, linkedBoundGoalID, userID))
		}
		return messages
	}
	everyUser := []string{"in", "in-other", "out", "out-measured", "no-user", "out-user-only"}
	notBound := func() *experimentproto.Experiment {
		return &experimentproto.Experiment{
			Id: "exp-not-bound", FeatureId: "flag-not-bound", FeatureVersion: 1, GoalIds: []string{linkedBoundGoalID},
		}
	}
	patterns := []struct {
		desc        string
		experiments []*experimentproto.Experiment
		// groups is nil when the measured groups are not read from the cache.
		groups []*ftproto.HoldoutGroup
		// groupsNotRead makes the read of the measured groups fail.
		groupsNotRead bool
		expected      []string
	}{
		{
			desc:        "only a bound experiment has the goal: the users of its audience",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment(linkedBoundRuleID)},
			expected:    []string{"in", "no-user"},
		},
		{
			desc:        "bound to the default strategy: the users of its audience",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment("")},
			expected:    []string{"in", "no-user"},
		},
		{
			desc: "a bound experiment without an audience: every user",
			experiments: []*experimentproto.Experiment{
				func() *experimentproto.Experiment {
					e := newLinkedBoundExperiment(linkedBoundRuleID)
					e.Enrollment.RolloutStrategy = newLinkedBoundStrategy(0)
					return e
				}(),
			},
			expected: everyUser,
		},
		{
			desc:        "two bound experiments have the goal: the users of either audience",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment(linkedBoundRuleID), otherBound()},
			expected:    []string{"in", "in-other", "no-user"},
		},
		{
			desc:        "an experiment that is not bound has the goal too: every user",
			experiments: []*experimentproto.Experiment{newLinkedBoundExperiment(linkedBoundRuleID), notBound()},
			expected:    everyUser,
		},
		{
			desc:        "an experiment that is not bound has the goal too, listed first: every user",
			experiments: []*experimentproto.Experiment{notBound(), newLinkedBoundExperiment(linkedBoundRuleID)},
			expected:    everyUser,
		},
		{
			desc: "a HASH group has the goal too: the users of the audience and of the two ranges",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(hashGroup),
			},
			groups:   []*ftproto.HoldoutGroup{hashGroup},
			expected: []string{"in", "out-measured", "no-user"},
		},
		{
			desc: "a HASH group has the goal too, listed first",
			experiments: []*experimentproto.Experiment{
				newLinkedHoldoutExperiment(hashGroup), newLinkedBoundExperiment(linkedBoundRuleID),
			},
			groups:   []*ftproto.HoldoutGroup{hashGroup},
			expected: []string{"in", "out-measured", "no-user"},
		},
		{
			desc: "a SEGMENT group has the goal too: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(segmentGroup),
			},
			groups:   []*ftproto.HoldoutGroup{segmentGroup},
			expected: everyUser,
		},
		{
			desc: "a HASH group has the goal too and the measured groups are not read: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(hashGroup),
			},
			groupsNotRead: true,
			expected:      everyUser,
		},
		{
			desc: "a HASH group has another goal: the audience decides alone",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID),
				func() *experimentproto.Experiment {
					e := newLinkedHoldoutExperiment(hashGroup)
					e.GoalIds = []string{"goal-holdout"}
					return e
				}(),
			},
			groups:   []*ftproto.HoldoutGroup{hashGroup},
			expected: []string{"in", "no-user"},
		},
		{
			desc: "a HASH group, a bound experiment and one that is not: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(hashGroup), notBound(),
			},
			groups:   []*ftproto.HoldoutGroup{hashGroup},
			expected: everyUser,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			m := newLinkedTestMocks(gomock.NewController(t))
			m.expectRedis(t, &experimentproto.Experiments{Experiments: p.experiments}, &aoproto.AutoOpsRules{})
			switch {
			case p.groupsNotRead:
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
			case p.groups != nil:
				m.expectMeasuredGroups(t, p.groups...)
			}
			m.expectPublish(nil)
			lp := newLinkedHoldoutPublisher(m)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals(), nil))
			assert.Equal(t, sortedLinkedIDs(p.expected), m.published[topicGoalDWH])
			assert.Empty(t, m.published[topicGoalOPS])
		})
	}
}

// The auto ops rules are matched apart from the experiments: an event the
// enrollment keeps off the topics of the experiments still reaches theirs.
func TestLinkedEventPublisherEnrollmentLeavesAutoOpsRulesAlone(t *testing.T) {
	t.Parallel()
	out := linkedBoundUser(t, func(id string) bool { return !isInLinkedBoundAudience(id) })
	m := newLinkedTestMocks(gomock.NewController(t))
	m.expectRedis(t,
		&experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
			newLinkedBoundExperiment(linkedBoundRuleID),
		}},
		&aoproto.AutoOpsRules{AutoOpsRules: []*aoproto.AutoOpsRule{
			newLinkedTestRule(t, linkedBoundFlagID, "variation-a", linkedBoundGoalID, aoproto.AutoOpsStatus_RUNNING),
		}},
	)
	m.expectPublish(nil)
	lp := newLinkedHoldoutPublisher(m)
	errs := lp.Publish(context.Background(), linkedTestEnvID,
		[]publisher.Message{newLinkedHoldoutGoal(t, "goal", linkedBoundGoalID, out)},
		[]publisher.Message{newLinkedBoundEvaluation(t, "evaluation", out, nil)},
	)
	assert.Empty(t, errs)
	assert.Empty(t, m.published[topicEvaluationDWH])
	assert.Empty(t, m.published[topicGoalDWH])
	assert.Equal(t, []string{"evaluation"}, m.published[topicEvaluationOPS])
	assert.Equal(t, []string{"goal"}, m.published[topicGoalOPS])
}

// The counters are shared by the package, so this test is not parallel.
func TestLinkedEventPublisherEnrollmentCounters(t *testing.T) {
	in := linkedBoundUser(t, isInLinkedBoundAudience)
	out := linkedBoundUser(t, func(id string) bool { return !isInLinkedBoundAudience(id) })
	evaluations := []publisher.Message{
		newLinkedBoundEvaluation(t, "e-enrolled", in, nil),
		newLinkedBoundEvaluation(t, "e-other-rule", in, func(e *eventproto.EvaluationEvent) {
			e.Reason = linkedRuleReason("rule-2")
		}),
		newLinkedBoundEvaluation(t, "e-out", out, nil),
		// No experiment has this flag: it is not an event the enrollment
		// kept off the topic.
		newLinkedBoundEvaluation(t, "e-other-flag", in, func(e *eventproto.EvaluationEvent) {
			e.FeatureId = "flag-other"
		}),
	}
	goals := []publisher.Message{
		newLinkedHoldoutGoal(t, "g-in", linkedBoundGoalID, in),
		newLinkedHoldoutGoal(t, "g-out", linkedBoundGoalID, out),
		newLinkedHoldoutGoal(t, "g-other-goal", "goal-other", out),
	}
	patterns := []struct {
		desc          string
		topics        func(*linkedTestMocks) LinkedEventTopics
		experiment    *experimentproto.Experiment
		notEnrolled   float64
		outOfAudience float64
	}{
		{
			desc: "both topics of the experiments",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalDWH: m.goalDWH}
			},
			experiment:    newLinkedBoundExperiment(linkedBoundRuleID),
			notEnrolled:   2,
			outOfAudience: 1,
		},
		{
			desc: "no evaluation topic of the experiments: no evaluation event is counted",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{GoalDWH: m.goalDWH, EvaluationOPS: m.evalOPS}
			},
			experiment:    newLinkedBoundExperiment(linkedBoundRuleID),
			outOfAudience: 1,
		},
		{
			desc: "no goal topic of the experiments: no goal event is counted",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalOPS: m.goalOPS}
			},
			experiment:  newLinkedBoundExperiment(linkedBoundRuleID),
			notEnrolled: 2,
		},
		{
			desc: "an experiment that is not bound: nothing is counted",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalDWH: m.goalDWH}
			},
			experiment: func() *experimentproto.Experiment {
				e := newLinkedBoundExperiment(linkedBoundRuleID)
				e.Enrollment = nil
				return e
			}(),
		},
	}
	notEnrolled := linkedEnrollmentEventCounter.WithLabelValues(typeEvaluation, codeEnrollmentNotEnrolled)
	outOfAudience := linkedEnrollmentEventCounter.WithLabelValues(typeGoal, codeEnrollmentOutOfAudience)
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			m := newLinkedTestMocks(gomock.NewController(t))
			m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
				Experiments: []*experimentproto.Experiment{p.experiment},
			}), nil)
			// Read only with a topic of the auto ops rules.
			m.cache.EXPECT().Get(linkedTestAutoOpsRulesKey).Return(
				marshalLinkedTest(t, &aoproto.AutoOpsRules{}), nil).AnyTimes()
			m.expectPublish(nil)
			lp := NewLinkedEventPublisher(p.topics(m), m.cache, m.expClient, m.autoOpsClient, zap.NewNop())
			before := []float64{testutil.ToFloat64(notEnrolled), testutil.ToFloat64(outOfAudience)}
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals, evaluations))
			assert.Equal(t, p.notEnrolled, testutil.ToFloat64(notEnrolled)-before[0], "not enrolled")
			assert.Equal(t, p.outOfAudience, testutil.ToFloat64(outOfAudience)-before[1], "out of audience")
		})
	}
}

// An event that is not enrolled and that the holdout rule publishes is not
// kept off the topic, and is not counted as one. The counters are shared by
// the package, so this test is not parallel.
func TestLinkedEventPublisherEnrollmentCounterLeavesOutWhatTheHoldoutRulePublishes(t *testing.T) {
	group := newLinkedHoldoutHashGroup()
	group.Features = []*ftproto.HoldoutGroupFeature{
		{FeatureId: linkedBoundFlagID, AddedAt: linkedHoldoutStartAt - 100},
	}
	measured := func(id string) bool {
		return evaluation.IsHeldOut(group, &userproto.User{Id: id}, nil) ||
			evaluation.IsInHoldoutComparisonRange(group, id)
	}
	measuredIn := linkedBoundUser(t, func(id string) bool { return measured(id) && isInLinkedBoundAudience(id) })
	outsideIn := linkedBoundUser(t, func(id string) bool { return !measured(id) && isInLinkedBoundAudience(id) })
	byDefault := func(e *eventproto.EvaluationEvent) { e.Reason = &ftproto.Reason{Type: ftproto.Reason_DEFAULT} }
	evaluations := []publisher.Message{
		newLinkedBoundEvaluation(t, "measured-enrolled", measuredIn, nil),
		newLinkedBoundEvaluation(t, "measured-other-strategy", measuredIn, byDefault),
		newLinkedBoundEvaluation(t, "outside-enrolled", outsideIn, nil),
		newLinkedBoundEvaluation(t, "outside-other-strategy", outsideIn, byDefault),
	}
	m := newLinkedTestMocks(gomock.NewController(t))
	m.expectRedis(t, &experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
		newLinkedBoundExperiment(linkedBoundRuleID), newLinkedHoldoutExperiment(group),
	}}, &aoproto.AutoOpsRules{})
	m.expectMeasuredGroups(t, group)
	m.expectPublish(nil)
	lp := newLinkedHoldoutPublisher(m)
	notEnrolled := linkedEnrollmentEventCounter.WithLabelValues(typeEvaluation, codeEnrollmentNotEnrolled)
	before := testutil.ToFloat64(notEnrolled)
	assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
	assert.Equal(t, sortedLinkedIDs([]string{
		"measured-enrolled", "measured-other-strategy", "outside-enrolled",
	}), m.published[topicEvaluationDWH])
	// Only the event that was not published is counted.
	assert.Equal(t, float64(1), testutil.ToFloat64(notEnrolled)-before)
}

func TestBuildEnrollmentTargets(t *testing.T) {
	t.Parallel()
	notBound := &experimentproto.Experiment{
		Id: "exp-not-bound", FeatureId: "flag-not-bound", FeatureVersion: 1, GoalIds: []string{"goal-shared", "goal-open"},
	}
	internal := &experimentproto.Experiment{
		Id: "exp-internal", Kind: experimentproto.Experiment_HOLDOUT, FeatureId: "hg-1",
		GoalIds: []string{"goal-internal", "goal-holdout"},
	}
	// An internal experiment is never bound, whatever it carries.
	internalWithEnrollment := &experimentproto.Experiment{
		Id: "exp-internal-2", Kind: experimentproto.Experiment_HOLDOUT, FeatureId: "hg-2",
		GoalIds: []string{"goal-holdout"}, Enrollment: &experimentproto.Enrollment{},
	}
	bound := newLinkedBoundExperiment(linkedBoundRuleID)
	bound.GoalIds = []string{linkedBoundGoalID, "goal-shared", "goal-internal"}

	t.Run("no bound experiment: no rule", func(t *testing.T) {
		t.Parallel()
		assert.Nil(t, buildEnrollmentTargets(nil))
		assert.Nil(t, buildEnrollmentTargets([]*experimentproto.Experiment{notBound, internal, internalWithEnrollment}))
	})

	t.Run("the goals of the bound experiments, with who else has them", func(t *testing.T) {
		t.Parallel()
		for _, experiments := range [][]*experimentproto.Experiment{
			{bound, notBound, internal, internalWithEnrollment},
			{internalWithEnrollment, internal, notBound, bound},
		} {
			targets := buildEnrollmentTargets(experiments)
			require.NotNil(t, targets)
			assert.Equal(t, map[string][]*experimentproto.Experiment{
				linkedFeatureKey(linkedBoundFlagID, 1): {bound},
			}, targets.features)
			assert.Equal(t, map[string]*linkedEnrollmentGoal{
				linkedBoundGoalID: {experiments: []*experimentproto.Experiment{bound}},
				"goal-shared":     {experiments: []*experimentproto.Experiment{bound}, open: true},
				"goal-internal":   {experiments: []*experimentproto.Experiment{bound}, internal: true},
			}, targets.goals)
		}
	})
}
