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
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/anypb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	aoproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	gwproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	linkedHoldoutGroupID = "hg-1"
	linkedHoldoutFlagID  = "flag-target"
	// The measured group of these tests starts at linkedHoldoutStartAt and
	// is scheduled to stop 30 days later.
	linkedHoldoutStartAt = int64(1_800_000_000)
	linkedHoldoutStopAt  = linkedHoldoutStartAt + 30*24*60*60

	linkedTestExperimentsKey   = linkedTestEnvID + ":experiment"
	linkedTestAutoOpsRulesKey  = linkedTestEnvID + ":autoOpsRule"
	linkedTestMeasuredGroupKey = linkedTestEnvID + ":holdout_measured_groups"
)

// linkedHoldoutUserIDs are user IDs picked by where they hash for
// newLinkedHoldoutHashGroup.
type linkedHoldoutUserIDs struct {
	heldOut    string
	comparison string
	outside    string
}

// newLinkedHoldoutHashGroup returns a running HASH group whose holdout range
// wraps: [95, 100) and [0, 5), with the comparison range [5, 15).
func newLinkedHoldoutHashGroup() *ftproto.HoldoutGroup {
	return &ftproto.HoldoutGroup{
		Id:             linkedHoldoutGroupID,
		EnvironmentId:  linkedTestEnvID,
		AssignmentType: ftproto.HoldoutGroup_HASH,
		SamplingSeed:   "seed",
		BucketStart:    95,
		Percentage:     10,
		Status:         ftproto.HoldoutGroup_RUNNING,
		GoalIds:        []string{"goal-holdout"},
		ExperimentId:   "exp-holdout",
		StartAt:        linkedHoldoutStartAt,
		StopAt:         linkedHoldoutStopAt,
		Features: []*ftproto.HoldoutGroupFeature{
			{FeatureId: linkedHoldoutFlagID, AddedAt: linkedHoldoutStartAt - 100},
		},
	}
}

func newLinkedHoldoutSegmentGroup() *ftproto.HoldoutGroup {
	group := newLinkedHoldoutHashGroup()
	group.AssignmentType = ftproto.HoldoutGroup_SEGMENT
	group.SegmentId = "segment-1"
	group.SamplingSeed = ""
	group.BucketStart = 0
	group.Percentage = 0
	return group
}

// newLinkedHoldoutExperiment returns the internal experiment of the group
// for its whole period.
func newLinkedHoldoutExperiment(group *ftproto.HoldoutGroup) *experimentproto.Experiment {
	return &experimentproto.Experiment{
		Id:             group.ExperimentId,
		Kind:           experimentproto.Experiment_HOLDOUT,
		FeatureId:      group.Id,
		FeatureVersion: 1,
		GoalIds:        group.GoalIds,
		StartAt:        group.StartAt,
		StopAt:         group.StopAt,
	}
}

func linkedHoldoutUsers(t testing.TB, group *ftproto.HoldoutGroup) linkedHoldoutUserIDs {
	t.Helper()
	var users linkedHoldoutUserIDs
	for i := 0; users.heldOut == "" || users.comparison == "" || users.outside == ""; i++ {
		require.Less(t, i, 10000)
		id := fmt.Sprintf("user-%d", i)
		heldOut := evaluation.IsHeldOut(group, &userproto.User{Id: id}, nil)
		comparison := evaluation.IsInHoldoutComparisonRange(group, id)
		switch {
		case heldOut && users.heldOut == "":
			users.heldOut = id
		case comparison && users.comparison == "":
			users.comparison = id
		case !heldOut && !comparison && users.outside == "":
			users.outside = id
		}
	}
	return users
}

// newLinkedHoldoutEvaluation returns an evaluation event on the target flag
// of the test group, 100 seconds after the group started, served normally.
func newLinkedHoldoutEvaluation(
	t testing.TB,
	id, userID string,
	edit func(*eventproto.EvaluationEvent),
) *eventproto.Event {
	t.Helper()
	ev := &eventproto.EvaluationEvent{
		Timestamp:      linkedHoldoutStartAt + 100,
		FeatureId:      linkedHoldoutFlagID,
		FeatureVersion: 1,
		UserId:         userID,
		VariationId:    "variation-a",
		User:           &userproto.User{Id: userID},
		Reason:         &ftproto.Reason{Type: ftproto.Reason_DEFAULT},
	}
	if edit != nil {
		edit(ev)
	}
	e, err := anypb.New(ev)
	require.NoError(t, err)
	return &eventproto.Event{Id: id, Event: e, EnvironmentId: linkedTestEnvID}
}

func newLinkedHoldoutGoal(t testing.TB, id, goalID, userID string) *eventproto.Event {
	t.Helper()
	e, err := anypb.New(&eventproto.GoalEvent{
		Timestamp: linkedHoldoutStartAt + 100,
		GoalId:    goalID,
		UserId:    userID,
		User:      &userproto.User{Id: userID},
	})
	require.NoError(t, err)
	return &eventproto.Event{Id: id, Event: e, EnvironmentId: linkedTestEnvID}
}

func linkedHoldoutReason(groupID string) *ftproto.Reason {
	return &ftproto.Reason{Type: ftproto.Reason_HOLDOUT, HoldoutGroupId: groupID}
}

func newLinkedHoldoutPublisher(m *linkedTestMocks) *LinkedEventPublisher {
	return NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: m.evalDWH, EvaluationOPS: m.evalOPS, GoalDWH: m.goalDWH, GoalOPS: m.goalOPS},
		m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
	)
}

func (m *linkedTestMocks) expectMeasuredGroups(t *testing.T, groups ...*ftproto.HoldoutGroup) {
	m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(
		marshalLinkedTest(t, &ftproto.HoldoutGroups{HoldoutGroups: groups}), nil)
}

func TestLinkedEventPublisherHoldoutEvaluations(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	group.Features = append(group.Features,
		// Removed, then added again.
		&ftproto.HoldoutGroupFeature{
			FeatureId: "flag-readded", AddedAt: linkedHoldoutStartAt - 100, RemovedAt: linkedHoldoutStartAt + 1000,
		},
		&ftproto.HoldoutGroupFeature{FeatureId: "flag-readded", AddedAt: linkedHoldoutStartAt + 2000},
		// Added after the group started.
		&ftproto.HoldoutGroupFeature{FeatureId: "flag-late", AddedAt: linkedHoldoutStartAt + 5000},
		// A target that has an experiment of its own for version 2.
		&ftproto.HoldoutGroupFeature{FeatureId: "flag-experiment", AddedAt: linkedHoldoutStartAt - 100},
	)
	users := linkedHoldoutUsers(t, group)
	experiments := &experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
		{Id: "exp-flag", FeatureId: "flag-experiment", FeatureVersion: 2},
		newLinkedHoldoutExperiment(group),
	}}
	rules := &aoproto.AutoOpsRules{AutoOpsRules: []*aoproto.AutoOpsRule{
		newLinkedTestRule(t, linkedHoldoutFlagID, "variation-a", "goal-ops", aoproto.AutoOpsStatus_RUNNING),
	}}
	at := func(flagID string, timestamp int64) func(*eventproto.EvaluationEvent) {
		return func(e *eventproto.EvaluationEvent) {
			e.FeatureId = flagID
			e.Timestamp = timestamp
			e.VariationId = "variation-b"
		}
	}
	patterns := []struct {
		id     string
		userID string
		edit   func(*eventproto.EvaluationEvent)
		dwh    bool
		ops    bool
	}{
		{
			id: "held out, with the reason of the group", userID: users.heldOut,
			edit: func(e *eventproto.EvaluationEvent) { e.Reason = linkedHoldoutReason(linkedHoldoutGroupID) },
			dwh:  true, ops: true,
		},
		// An SDK that holds the user out and reports another reason.
		{id: "held out, with another reason", userID: users.heldOut, dwh: true, ops: true},
		{id: "comparison range", userID: users.comparison, dwh: true, ops: true},
		// The auto ops rule of the flag is matched apart from the ranges.
		{id: "outside both ranges", userID: users.outside, dwh: false, ops: true},
		{
			id: "outside both ranges, with the reason of the group", userID: users.outside,
			edit: func(e *eventproto.EvaluationEvent) { e.Reason = linkedHoldoutReason(linkedHoldoutGroupID) },
			dwh:  true, ops: true,
		},
		{
			id: "outside both ranges, with the reason of another group", userID: users.outside,
			edit: func(e *eventproto.EvaluationEvent) { e.Reason = linkedHoldoutReason("hg-other") },
			dwh:  false, ops: true,
		},
		{
			id: "the user ID is in the user only", userID: users.comparison,
			edit: func(e *eventproto.EvaluationEvent) { e.UserId = "" },
			dwh:  true, ops: true,
		},
		{
			id: "no user ID", userID: "",
			dwh: false, ops: true,
		},
		{id: "not a target", userID: users.heldOut, edit: at("flag-other", linkedHoldoutStartAt+100)},
		{id: "before the start", userID: users.heldOut, edit: at(linkedHoldoutFlagID, linkedHoldoutStartAt-1)},
		{id: "at the start", userID: users.heldOut, edit: at(linkedHoldoutFlagID, linkedHoldoutStartAt), dwh: true},
		{id: "before the stop", userID: users.heldOut, edit: at(linkedHoldoutFlagID, linkedHoldoutStopAt-1), dwh: true},
		{id: "at the stop", userID: users.heldOut, edit: at(linkedHoldoutFlagID, linkedHoldoutStopAt)},
		{id: "before it was added", userID: users.heldOut, edit: at("flag-late", linkedHoldoutStartAt+4999)},
		{id: "when it was added", userID: users.heldOut, edit: at("flag-late", linkedHoldoutStartAt+5000), dwh: true},
		{id: "before it was removed", userID: users.heldOut, edit: at("flag-readded", linkedHoldoutStartAt+999), dwh: true},
		{id: "when it was removed", userID: users.heldOut, edit: at("flag-readded", linkedHoldoutStartAt+1000)},
		{id: "when it was added again", userID: users.heldOut, edit: at("flag-readded", linkedHoldoutStartAt+2000), dwh: true},
		// The experiment of the flag links the event whatever the ranges.
		{
			id: "experiment of the flag, outside both ranges", userID: users.outside,
			edit: func(e *eventproto.EvaluationEvent) { e.FeatureId, e.FeatureVersion = "flag-experiment", 2 },
			dwh:  true,
		},
		// The flag version has no experiment, and the flag is a target.
		{
			id: "other version of the flag, held out", userID: users.heldOut,
			edit: func(e *eventproto.EvaluationEvent) { e.FeatureId = "flag-experiment" },
			dwh:  true,
		},
		{
			id: "other version of the flag, outside both ranges", userID: users.outside,
			edit: func(e *eventproto.EvaluationEvent) { e.FeatureId = "flag-experiment" },
		},
	}
	var evaluations []publisher.Message
	expected := map[string][]string{}
	for _, p := range patterns {
		evaluations = append(evaluations, newLinkedHoldoutEvaluation(t, p.id, p.userID, p.edit))
		if p.dwh {
			expected[topicEvaluationDWH] = append(expected[topicEvaluationDWH], p.id)
		}
		if p.ops {
			expected[topicEvaluationOPS] = append(expected[topicEvaluationOPS], p.id)
		}
	}
	ctrl := gomock.NewController(t)
	m := newLinkedTestMocks(ctrl)
	m.expectRedis(t, experiments, rules)
	m.expectMeasuredGroups(t, group)
	m.expectPublish(nil)
	lp := newLinkedHoldoutPublisher(m)
	assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
	for topic := range expected {
		assert.ElementsMatch(t, expected[topic], m.published[topic], topic)
	}
	assert.Len(t, m.published, len(expected))
}

func TestLinkedEventPublisherHoldoutGroupKinds(t *testing.T) {
	t.Parallel()
	hashUsers := linkedHoldoutUsers(t, newLinkedHoldoutHashGroup())
	stoppedAt := linkedHoldoutStartAt + 5000
	event := func(id, userID string, timestamp int64) *eventproto.Event {
		return newLinkedHoldoutEvaluation(t, id, userID, func(e *eventproto.EvaluationEvent) {
			e.Timestamp = timestamp
		})
	}
	patterns := []struct {
		desc        string
		group       func() *ftproto.HoldoutGroup
		evaluations []publisher.Message
		expected    []string
	}{
		{
			desc:  "a SEGMENT group has no range: every event on a target flag is published",
			group: newLinkedHoldoutSegmentGroup,
			evaluations: []publisher.Message{
				event("e-1", hashUsers.heldOut, linkedHoldoutStartAt+100),
				event("e-2", hashUsers.outside, linkedHoldoutStartAt+100),
				newLinkedHoldoutEvaluation(t, "e-holdout", hashUsers.outside, func(e *eventproto.EvaluationEvent) {
					e.Reason = linkedHoldoutReason(linkedHoldoutGroupID)
				}),
				event("e-at-stop", hashUsers.heldOut, linkedHoldoutStopAt),
				newLinkedHoldoutEvaluation(t, "e-not-target", hashUsers.heldOut, func(e *eventproto.EvaluationEvent) {
					e.FeatureId = "flag-other"
				}),
			},
			expected: []string{"e-1", "e-2", "e-holdout"},
		},
		{
			desc: "a manual stop ends the window at stopped_at",
			group: func() *ftproto.HoldoutGroup {
				group := newLinkedHoldoutHashGroup()
				group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
				group.StoppedAt = stoppedAt
				return group
			},
			evaluations: []publisher.Message{
				event("e-before", hashUsers.heldOut, stoppedAt-1),
				event("e-at", hashUsers.heldOut, stoppedAt),
			},
			expected: []string{"e-before"},
		},
		{
			desc: "a scheduled stop ends the window at stop_at, not at the time the job ran",
			group: func() *ftproto.HoldoutGroup {
				group := newLinkedHoldoutHashGroup()
				group.Status = ftproto.HoldoutGroup_STOPPED
				group.StoppedAt = linkedHoldoutStopAt + 60
				return group
			},
			evaluations: []publisher.Message{
				event("e-before", hashUsers.heldOut, linkedHoldoutStopAt-1),
				event("e-at", hashUsers.heldOut, linkedHoldoutStopAt),
				event("e-before-the-job", hashUsers.heldOut, linkedHoldoutStopAt+30),
			},
			expected: []string{"e-before"},
		},
		{
			desc: "an assignment type this version does not know is treated as having no range",
			group: func() *ftproto.HoldoutGroup {
				group := newLinkedHoldoutHashGroup()
				group.AssignmentType = ftproto.HoldoutGroup_AssignmentType(99)
				return group
			},
			evaluations: []publisher.Message{event("e-1", hashUsers.outside, linkedHoldoutStartAt+100)},
			expected:    []string{"e-1"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			group := p.group()
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
				Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
			}), nil)
			m.expectMeasuredGroups(t, group)
			m.expectPublish(nil)
			lp := NewLinkedEventPublisher(
				LinkedEventTopics{EvaluationDWH: m.evalDWH}, m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
			)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, p.evaluations))
			assert.ElementsMatch(t, p.expected, m.published[topicEvaluationDWH])
		})
	}
}

func TestLinkedEventPublisherHoldoutGoals(t *testing.T) {
	t.Parallel()
	hashGroup := newLinkedHoldoutHashGroup()
	hashGroup.GoalIds = []string{"goal-holdout", "goal-shared", "goal-ops"}
	users := linkedHoldoutUsers(t, hashGroup)
	rules := &aoproto.AutoOpsRules{AutoOpsRules: []*aoproto.AutoOpsRule{
		newLinkedTestRule(t, linkedHoldoutFlagID, "variation-a", "goal-ops", aoproto.AutoOpsStatus_RUNNING),
	}}
	goals := func(goalID string) []publisher.Message {
		return []publisher.Message{
			newLinkedHoldoutGoal(t, goalID+":held-out", goalID, users.heldOut),
			newLinkedHoldoutGoal(t, goalID+":comparison", goalID, users.comparison),
			newLinkedHoldoutGoal(t, goalID+":outside", goalID, users.outside),
		}
	}
	all := func(goalID string) []string {
		return []string{goalID + ":held-out", goalID + ":comparison", goalID + ":outside"}
	}
	patterns := []struct {
		desc        string
		experiments []*experimentproto.Experiment
		// groups is nil when the measured groups are not read from the cache.
		groups      []*ftproto.HoldoutGroup
		goals       []publisher.Message
		expectedDWH []string
		expectedOPS []string
	}{
		{
			desc:        "only the internal experiments of a HASH group have the goal: the users of the two ranges",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       goals("goal-holdout"),
			expectedDWH: []string{"goal-holdout:held-out", "goal-holdout:comparison"},
		},
		{
			desc: "both internal experiments of the group have the goal",
			experiments: []*experimentproto.Experiment{
				newLinkedHoldoutExperiment(hashGroup),
				{
					Id: "exp-analysis", Kind: experimentproto.Experiment_HOLDOUT,
					FeatureId: linkedHoldoutGroupID, GoalIds: hashGroup.GoalIds,
				},
			},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       goals("goal-holdout"),
			expectedDWH: []string{"goal-holdout:held-out", "goal-holdout:comparison"},
		},
		{
			desc: "a flag experiment has the goal too: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedHoldoutExperiment(hashGroup),
				{Id: "exp-flag", FeatureId: "flag-experiment", FeatureVersion: 1, GoalIds: []string{"goal-shared"}},
			},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       append(goals("goal-shared"), goals("goal-holdout")...),
			expectedDWH: append(all("goal-shared"), "goal-holdout:held-out", "goal-holdout:comparison"),
		},
		{
			desc:        "the auto ops rule of the goal is matched apart from the ranges",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       goals("goal-ops"),
			expectedDWH: []string{"goal-ops:held-out", "goal-ops:comparison"},
			expectedOPS: all("goal-ops"),
		},
		{
			desc: "a SEGMENT group has no range: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedHoldoutExperiment(newLinkedHoldoutSegmentGroup()),
			},
			groups:      []*ftproto.HoldoutGroup{newLinkedHoldoutSegmentGroup()},
			goals:       goals("goal-holdout"),
			expectedDWH: all("goal-holdout"),
		},
		{
			desc: "a HASH group and a SEGMENT group have the goal: every user",
			experiments: []*experimentproto.Experiment{
				newLinkedHoldoutExperiment(hashGroup),
				{
					Id: "exp-segment", Kind: experimentproto.Experiment_HOLDOUT,
					FeatureId: "hg-segment", GoalIds: []string{"goal-holdout"},
				},
			},
			groups: []*ftproto.HoldoutGroup{
				hashGroup,
				{Id: "hg-segment", AssignmentType: ftproto.HoldoutGroup_SEGMENT},
			},
			goals:       goals("goal-holdout"),
			expectedDWH: all("goal-holdout"),
		},
		{
			desc:        "the group of the internal experiment is not in the measured groups: every user",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			groups:      []*ftproto.HoldoutGroup{},
			goals:       goals("goal-holdout"),
			expectedDWH: all("goal-holdout"),
		},
		{
			desc:        "the measured groups cannot be read: every user",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			goals:       goals("goal-holdout"),
			expectedDWH: all("goal-holdout"),
		},
		{
			desc:        "a goal event without a user ID is published",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       []publisher.Message{newLinkedHoldoutGoal(t, "g-no-user", "goal-holdout", "")},
			expectedDWH: []string{"g-no-user"},
		},
		{
			desc:        "a goal that no experiment has is not published",
			experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(hashGroup)},
			groups:      []*ftproto.HoldoutGroup{hashGroup},
			goals:       goals("goal-other"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			m.expectRedis(t, &experimentproto.Experiments{Experiments: p.experiments}, rules)
			if p.groups == nil {
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
			} else {
				m.expectMeasuredGroups(t, p.groups...)
			}
			m.expectPublish(nil)
			lp := newLinkedHoldoutPublisher(m)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, p.goals, nil))
			assert.ElementsMatch(t, p.expectedDWH, m.published[topicGoalDWH])
			assert.ElementsMatch(t, p.expectedOPS, m.published[topicGoalOPS])
		})
	}
}

// A group without goals has no internal experiment. Its environment reads no
// measured groups, and the events on its target flags reach no dedicated
// topic.
func TestLinkedEventPublisherGroupWithoutGoalsAddsNothing(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	group.GoalIds = nil
	group.ExperimentId = ""
	users := linkedHoldoutUsers(t, group)
	evaluations := []publisher.Message{
		newLinkedHoldoutEvaluation(t, "e-held-out", users.heldOut, func(e *eventproto.EvaluationEvent) {
			e.Reason = linkedHoldoutReason(linkedHoldoutGroupID)
		}),
		newLinkedHoldoutEvaluation(t, "e-comparison", users.comparison, nil),
		newLinkedHoldoutEvaluation(t, "e-outside", users.outside, nil),
		newLinkedHoldoutEvaluation(t, "e-flag-experiment", users.outside, func(e *eventproto.EvaluationEvent) {
			e.FeatureId = "flag-experiment"
		}),
	}
	goals := []publisher.Message{
		newLinkedHoldoutGoal(t, "g-held-out", "goal-holdout", users.heldOut),
		newLinkedHoldoutGoal(t, "g-comparison", "goal-holdout", users.comparison),
		newLinkedHoldoutGoal(t, "g-flag-experiment", "goal-flag", users.outside),
	}
	patterns := []struct {
		desc        string
		experiments []*experimentproto.Experiment
		expected    map[string][]string
	}{
		{
			desc:        "no experiment in the environment",
			experiments: nil,
			expected:    map[string][]string{},
		},
		{
			desc: "only the events of the experiment of another flag are published",
			experiments: []*experimentproto.Experiment{
				{Id: "exp-flag", FeatureId: "flag-experiment", FeatureVersion: 1, GoalIds: []string{"goal-flag"}},
			},
			expected: map[string][]string{
				topicEvaluationDWH: {"e-flag-experiment"},
				topicGoalDWH:       {"g-flag-experiment"},
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			// The mock fails the test on any other read, which the measured
			// groups would be.
			m.expectRedis(t, &experimentproto.Experiments{Experiments: p.experiments}, &aoproto.AutoOpsRules{})
			m.expectPublish(nil)
			lp := newLinkedHoldoutPublisher(m)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals, evaluations))
			assert.Equal(t, p.expected, m.published)
			targets := lp.targets[linkedTargetsKey(linkedTestEnvID, linkedTargetsExperiments)]
			require.NotNil(t, targets)
			assert.Nil(t, targets.holdout)
		})
	}
}

// When the measured groups cannot be read, or are not from the same state
// as the experiments, every evaluation event of the environment that has a
// user ID is published, whatever its flag, its user and its timestamp, and
// nothing fails.
func TestLinkedEventPublisherMeasuredGroupsNotRead(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, group)
	other := newLinkedHoldoutHashGroup()
	other.Id = "hg-other"
	analysing := newLinkedHoldoutHashGroup()
	analysing.Status = ftproto.HoldoutGroup_ANALYSIS
	analysing.AnalysisExperimentId = "exp-analysis"
	evaluations := []publisher.Message{
		newLinkedHoldoutEvaluation(t, "e-target-outside", users.outside, nil),
		newLinkedHoldoutEvaluation(t, "e-not-target", users.outside, func(e *eventproto.EvaluationEvent) {
			e.FeatureId = "flag-other"
		}),
		// The window of the internal experiment in the experiments list is
		// not applied: that list can be older than the group as well.
		newLinkedHoldoutEvaluation(t, "e-before-the-window", users.outside, func(e *eventproto.EvaluationEvent) {
			e.Timestamp = linkedHoldoutStartAt - 1
		}),
		newLinkedHoldoutEvaluation(t, "e-after-the-window", users.outside, func(e *eventproto.EvaluationEvent) {
			e.Timestamp = linkedHoldoutStopAt
		}),
		newLinkedHoldoutEvaluation(t, "e-no-user", "", nil),
	}
	withUser := []string{"e-target-outside", "e-not-target", "e-before-the-window", "e-after-the-window"}
	patterns := []struct {
		desc     string
		setup    func(*linkedTestMocks)
		expected []string
		// unread tells that the targets are kept for the shorter time.
		unread bool
	}{
		{
			desc: "the cache cannot be read",
			setup: func(m *linkedTestMocks) {
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
			},
			expected: withUser,
			unread:   true,
		},
		{
			desc: "the cache has no entry",
			setup: func(m *linkedTestMocks) {
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, cache.ErrNotFound)
			},
			expected: withUser,
			unread:   true,
		},
		{
			desc: "the entry cannot be decoded",
			setup: func(m *linkedTestMocks) {
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return([]byte{0xff}, nil)
			},
			expected: withUser,
			unread:   true,
		},
		{
			desc:     "the empty list written after a failed read",
			setup:    func(m *linkedTestMocks) { m.expectMeasuredGroups(t) },
			expected: withUser,
			unread:   true,
		},
		{
			desc:     "a list from before the group had an internal experiment",
			setup:    func(m *linkedTestMocks) { m.expectMeasuredGroups(t, other) },
			expected: withUser,
			unread:   true,
		},
		{
			desc:     "the group has an internal experiment that the experiments lack",
			setup:    func(m *linkedTestMocks) { m.expectMeasuredGroups(t, analysing) },
			expected: withUser,
			unread:   true,
		},
		{
			desc:     "the group is read: only its target flags and its ranges",
			setup:    func(m *linkedTestMocks) { m.expectMeasuredGroups(t, group) },
			expected: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
				Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
			}), nil)
			p.setup(m)
			m.expectPublish(nil)
			lp := NewLinkedEventPublisher(
				LinkedEventTopics{EvaluationDWH: m.evalDWH}, m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
			)
			now := time.Unix(linkedHoldoutStartAt+100, 0)
			lp.now = func() time.Time { return now }
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
			assert.ElementsMatch(t, p.expected, m.published[topicEvaluationDWH])
			targets := lp.targets[linkedTargetsKey(linkedTestEnvID, linkedTargetsExperiments)]
			require.NotNil(t, targets)
			expectedTTL := linkedEventsMemoryCacheTTL
			if p.unread {
				expectedTTL = linkedHoldoutUnreadMemoryCacheTTL
			}
			assert.Equal(t, now.Add(expectedTTL), targets.expiresAt)
		})
	}
}

// A list of measured groups that lacks the group of an internal experiment
// is older than the experiments. It is not relied on for the groups it has
// either: their targets and their stop may have changed since it was
// written.
func TestLinkedEventPublisherMeasuredGroupsOlderThanExperiments(t *testing.T) {
	t.Parallel()
	// The list is from before "flag-added" became a target of the group and
	// from before the next group, which starts after the group stopped, had
	// an internal experiment.
	listed := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, listed)
	next := newLinkedHoldoutHashGroup()
	next.Id = "hg-next"
	next.ExperimentId = "exp-next"
	next.GoalIds = []string{"goal-next"}
	next.StartAt, next.StopAt = linkedHoldoutStopAt+1000, linkedHoldoutStopAt+2000
	experiments := &experimentproto.Experiments{Experiments: []*experimentproto.Experiment{
		newLinkedHoldoutExperiment(listed),
		newLinkedHoldoutExperiment(next),
	}}
	onAddedFlag := func(e *eventproto.EvaluationEvent) { e.FeatureId = "flag-added" }
	evaluations := []publisher.Message{
		// Inside the window of the listed group only.
		newLinkedHoldoutEvaluation(t, "e-added-target", users.outside, onAddedFlag),
		newLinkedHoldoutEvaluation(t, "e-listed-target", users.comparison, nil),
		newLinkedHoldoutEvaluation(t, "e-next-window", users.outside, func(e *eventproto.EvaluationEvent) {
			e.Timestamp = next.StartAt
		}),
		// The stop of the listed group may have been moved since.
		newLinkedHoldoutEvaluation(t, "e-after-the-listed-stop", users.outside, func(e *eventproto.EvaluationEvent) {
			onAddedFlag(e)
			e.Timestamp = linkedHoldoutStopAt
		}),
		newLinkedHoldoutEvaluation(t, "e-no-user", "", nil),
	}
	goals := []publisher.Message{
		newLinkedHoldoutGoal(t, "g-listed-outside", "goal-holdout", users.outside),
		newLinkedHoldoutGoal(t, "g-next-outside", "goal-next", users.outside),
	}
	ctrl := gomock.NewController(t)
	m := newLinkedTestMocks(ctrl)
	m.expectRedis(t, experiments, &aoproto.AutoOpsRules{})
	m.expectMeasuredGroups(t, listed)
	m.expectPublish(nil)
	lp := newLinkedHoldoutPublisher(m)
	now := time.Unix(linkedHoldoutStartAt+100, 0)
	lp.now = func() time.Time { return now }
	assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals, evaluations))
	assert.ElementsMatch(t,
		[]string{"e-added-target", "e-listed-target", "e-next-window", "e-after-the-listed-stop"},
		m.published[topicEvaluationDWH],
	)
	assert.ElementsMatch(t, []string{"g-listed-outside", "g-next-outside"}, m.published[topicGoalDWH])
	targets := lp.targets[linkedTargetsKey(linkedTestEnvID, linkedTargetsExperiments)]
	require.NotNil(t, targets)
	assert.Equal(t, now.Add(linkedHoldoutUnreadMemoryCacheTTL), targets.expiresAt)
}

// The groups are read again once the shorter time has passed, and the rule
// is then the one of the group.
func TestLinkedEventPublisherReadsMeasuredGroupsAgain(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, group)
	experiments := marshalLinkedTest(t, &experimentproto.Experiments{
		Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
	})
	ctrl := gomock.NewController(t)
	m := newLinkedTestMocks(ctrl)
	gomock.InOrder(
		m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(experiments, nil),
		m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error")),
		m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(experiments, nil),
		m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(
			marshalLinkedTest(t, &ftproto.HoldoutGroups{HoldoutGroups: []*ftproto.HoldoutGroup{group}}), nil),
	)
	m.expectPublish(nil)
	lp := NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: m.evalDWH}, m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
	)
	now := time.Unix(linkedHoldoutStartAt+100, 0)
	lp.now = func() time.Time { return now }
	publish := func(id string) {
		evaluations := []publisher.Message{newLinkedHoldoutEvaluation(t, id, users.outside, nil)}
		assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
	}
	publish("e-not-read")
	now = now.Add(linkedHoldoutUnreadMemoryCacheTTL - time.Second)
	publish("e-still-not-read")
	now = now.Add(time.Second)
	publish("e-read")
	now = now.Add(linkedEventsMemoryCacheTTL - time.Second)
	publish("e-still-read")
	assert.Equal(t, []string{"e-not-read", "e-still-not-read"}, m.published[topicEvaluationDWH])
}

// The measured groups are read for the topics that use them only.
func TestLinkedEventPublisherHoldoutTopics(t *testing.T) {
	t.Parallel()
	group := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, group)
	evaluations := []publisher.Message{newLinkedHoldoutEvaluation(t, "e-1", users.heldOut, nil)}
	goals := []publisher.Message{newLinkedHoldoutGoal(t, "g-1", "goal-holdout", users.heldOut)}
	patterns := []struct {
		desc               string
		topics             func(*linkedTestMocks) LinkedEventTopics
		readsExperiments   bool
		readsAutoOpsRules  bool
		expectedPublished  map[string][]string
		expectedNoInstance bool
	}{
		{
			desc:               "no dedicated topic: there is no publisher",
			topics:             func(*linkedTestMocks) LinkedEventTopics { return LinkedEventTopics{} },
			expectedNoInstance: true,
		},
		{
			desc: "only the topics of the auto ops rules: the experiments and the groups are not read",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationOPS: m.evalOPS, GoalOPS: m.goalOPS}
			},
			readsAutoOpsRules: true,
			expectedPublished: map[string][]string{},
		},
		{
			desc: "only the evaluation topic of the experiments",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH}
			},
			readsExperiments:  true,
			expectedPublished: map[string][]string{topicEvaluationDWH: {"e-1"}},
		},
		{
			desc: "only the goal topic of the experiments",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{GoalDWH: m.goalDWH}
			},
			readsExperiments:  true,
			expectedPublished: map[string][]string{topicGoalDWH: {"g-1"}},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			lp := NewLinkedEventPublisher(p.topics(m), m.cache, m.expClient, m.autoOpsClient, zap.NewNop())
			if p.expectedNoInstance {
				assert.Nil(t, lp)
				return
			}
			if p.readsExperiments {
				m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
					Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
				}), nil)
				m.expectMeasuredGroups(t, group)
			}
			if p.readsAutoOpsRules {
				m.cache.EXPECT().Get(linkedTestAutoOpsRulesKey).Return(marshalLinkedTest(t, &aoproto.AutoOpsRules{}), nil)
			}
			m.expectPublish(nil)
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals, evaluations))
			assert.Equal(t, p.expectedPublished, m.published)
		})
	}
}

// The counters of the holdout rule count what it decided for a topic that is
// configured. The experiments are also loaded for a batch that needs them
// for the other kind of event only, and the rule decides nothing then.
//
// The test is not parallel: the counters are shared by every test of the
// package, and the parallel ones run after it.
func TestLinkedEventPublisherHoldoutCounters(t *testing.T) {
	group := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, group)
	evaluations := []publisher.Message{
		newLinkedHoldoutEvaluation(t, "e-held-out", users.heldOut, nil),
		newLinkedHoldoutEvaluation(t, "e-comparison", users.comparison, nil),
		newLinkedHoldoutEvaluation(t, "e-outside", users.outside, nil),
	}
	goals := []publisher.Message{
		newLinkedHoldoutGoal(t, "g-held-out", "goal-holdout", users.heldOut),
		newLinkedHoldoutGoal(t, "g-outside", "goal-holdout", users.outside),
	}
	patterns := []struct {
		desc       string
		topics     func(*linkedTestMocks) LinkedEventTopics
		groupRead  bool
		linked     float64
		notRead    float64
		outOfRange float64
	}{
		{
			desc: "both topics of the experiments",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalDWH: m.goalDWH}
			},
			groupRead:  true,
			linked:     2,
			outOfRange: 1,
		},
		{
			desc: "both topics of the experiments, the measured groups are not read",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalDWH: m.goalDWH}
			},
			linked:  3,
			notRead: 3,
		},
		{
			desc: "no evaluation topic of the experiments: no evaluation event is counted",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{GoalDWH: m.goalDWH, EvaluationOPS: m.evalOPS}
			},
			groupRead:  true,
			outOfRange: 1,
		},
		{
			desc: "no goal topic of the experiments: no goal event is counted",
			topics: func(m *linkedTestMocks) LinkedEventTopics {
				return LinkedEventTopics{EvaluationDWH: m.evalDWH, GoalOPS: m.goalOPS}
			},
			groupRead: true,
			linked:    2,
		},
	}
	linked := linkedHoldoutEventCounter.WithLabelValues(typeEvaluation, codeHoldoutLinked)
	notRead := linkedHoldoutEventCounter.WithLabelValues(typeEvaluation, codeHoldoutGroupNotRead)
	outOfRange := linkedHoldoutEventCounter.WithLabelValues(typeGoal, codeHoldoutOutOfRange)
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			m := newLinkedTestMocks(ctrl)
			m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
				Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
			}), nil)
			// Read only with a topic of the auto ops rules.
			m.cache.EXPECT().Get(linkedTestAutoOpsRulesKey).Return(
				marshalLinkedTest(t, &aoproto.AutoOpsRules{}), nil).AnyTimes()
			if p.groupRead {
				m.expectMeasuredGroups(t, group)
			} else {
				m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
			}
			m.expectPublish(nil)
			lp := NewLinkedEventPublisher(p.topics(m), m.cache, m.expClient, m.autoOpsClient, zap.NewNop())
			before := []float64{testutil.ToFloat64(linked), testutil.ToFloat64(notRead), testutil.ToFloat64(outOfRange)}
			assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, goals, evaluations))
			assert.Equal(t, p.linked, testutil.ToFloat64(linked)-before[0], "linked")
			assert.Equal(t, p.notRead, testutil.ToFloat64(notRead)-before[1], "group not read")
			assert.Equal(t, p.outOfRange, testutil.ToFloat64(outOfRange)-before[2], "out of range")
		})
	}
}

// A HOLDOUT_GROUP event drops the targets of the environment, so the next
// event is linked with the groups as they are after the change.
func TestCacheInvalidatorHoldoutGroupEventReloadsLinkedTargets(t *testing.T) {
	t.Parallel()
	before := newLinkedHoldoutHashGroup()
	users := linkedHoldoutUsers(t, before)
	after := newLinkedHoldoutHashGroup()
	after.Features = append(after.Features, &ftproto.HoldoutGroupFeature{
		FeatureId: "flag-added", AddedAt: linkedHoldoutStartAt + 50,
	})
	experiments := marshalLinkedTest(t, &experimentproto.Experiments{
		Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(before)},
	})
	ctrl := gomock.NewController(t)
	m := newLinkedTestMocks(ctrl)
	gomock.InOrder(
		m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(experiments, nil),
		m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(
			marshalLinkedTest(t, &ftproto.HoldoutGroups{HoldoutGroups: []*ftproto.HoldoutGroup{before}}), nil),
		m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(experiments, nil),
		m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(
			marshalLinkedTest(t, &ftproto.HoldoutGroups{HoldoutGroups: []*ftproto.HoldoutGroup{after}}), nil),
	)
	m.expectPublish(nil)
	lp := NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: m.evalDWH}, m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
	)
	ci := NewCacheInvalidator(nil, nil, nil, nil, lp, nil, zap.NewNop())
	publish := func(id string) {
		evaluations := []publisher.Message{
			newLinkedHoldoutEvaluation(t, id, users.heldOut, func(e *eventproto.EvaluationEvent) {
				e.FeatureId = "flag-added"
			}),
		}
		assert.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
	}
	publish("e-before-the-event")
	// The event of another environment leaves the targets in place.
	require.NoError(t, ci.evict(&domaineventproto.Event{
		EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
		EnvironmentId: "env-other",
		Type:          domaineventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
	}))
	publish("e-other-environment")
	require.NoError(t, ci.evict(&domaineventproto.Event{
		EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
		EnvironmentId: linkedTestEnvID,
		Type:          domaineventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
	}))
	publish("e-after-the-event")
	assert.Equal(t, []string{"e-after-the-event"}, m.published[topicEvaluationDWH])
}

// A failed read of the measured groups is not an error of RegisterEvents:
// the events are accepted and reach the topics.
func TestGrpcRegisterEventsMeasuredGroupsNotRead(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	m := newLinkedTestMocks(ctrl)
	gs := newGrpcGatewayServiceWithMock(t, ctrl)
	group := newLinkedHoldoutHashGroup()
	now := time.Now().Unix()
	group.StartAt, group.StopAt = now-3600, now+3600
	group.Features[0].AddedAt = group.StartAt
	users := linkedHoldoutUsers(t, group)
	gs.environmentAPIKeyCache.(*cachev3mock.MockEnvironmentAPIKeyCache).EXPECT().Get(gomock.Any()).Return(
		&accountproto.EnvironmentAPIKey{
			Environment: &environmentproto.EnvironmentV2{Id: linkedTestEnvID},
			ApiKey:      &accountproto.APIKey{Id: "id-0", Role: accountproto.APIKey_SDK_SERVER},
		}, nil)
	m.cache.EXPECT().Get(linkedTestExperimentsKey).Return(marshalLinkedTest(t, &experimentproto.Experiments{
		Experiments: []*experimentproto.Experiment{newLinkedHoldoutExperiment(group)},
	}), nil)
	m.cache.EXPECT().Get(linkedTestMeasuredGroupKey).Return(nil, errors.New("redis error"))
	m.expectPublish(nil)
	var mainPublished []string
	gs.evaluationPublisher.(*publishermock.MockPublisher).EXPECT().PublishMulti(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, messages []publisher.Message) map[string]error {
			for _, msg := range messages {
				mainPublished = append(mainPublished, msg.GetId())
			}
			return nil
		})
	gs.goalPublisher.(*publishermock.MockPublisher).EXPECT().PublishMulti(gomock.Any(), gomock.Any()).Return(nil)
	opts := *gs.opts
	opts.linkedEventPublisher = NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: m.evalDWH}, m.cache, m.expClient, m.autoOpsClient, zap.NewNop(),
	)
	gs.opts = &opts
	id := newUUID(t)
	event := newLinkedHoldoutEvaluation(t, id, users.outside, func(e *eventproto.EvaluationEvent) {
		e.Timestamp = now
		e.Tag = "tag"
	})
	actual, err := gs.RegisterEvents(
		metadata.NewIncomingContext(context.Background(), metadata.MD{"authorization": []string{"api-key"}}),
		&gwproto.RegisterEventsRequest{Events: []*eventproto.Event{{Id: id, Event: event.Event}}},
	)
	require.NoError(t, err)
	assert.Empty(t, actual.Errors)
	assert.Equal(t, []string{id}, mainPublished)
	assert.Equal(t, []string{id}, m.published[topicEvaluationDWH])
}

// BenchmarkLinkedEventPublisherLinkEvaluations measures what linking one
// evaluation event costs, with and without the holdout rule.
func BenchmarkLinkedEventPublisherLinkEvaluations(b *testing.B) {
	const users = 1024
	hashGroup := newLinkedHoldoutHashGroup()
	segmentGroup := newLinkedHoldoutSegmentGroup()
	flagExperiment := &experimentproto.Experiment{Id: "exp-flag", FeatureId: "flag-experiment", FeatureVersion: 1}
	lp := NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: publishermock.NewMockPublisher(gomock.NewController(b))},
		nil, nil, nil, zap.NewNop(),
	)
	targets := func(group *ftproto.HoldoutGroup) *linkedTargets {
		t := &linkedTargets{
			features: map[string]struct{}{"flag-experiment:1": {}},
			goals:    map[string]struct{}{},
		}
		if group == nil {
			return t
		}
		experiments := []*experimentproto.Experiment{flagExperiment, newLinkedHoldoutExperiment(group)}
		lp.holdoutMeasuredGroupsRedisCache = linkedBenchmarkGroups{group}
		t.holdout = lp.buildHoldoutTargets(linkedTestEnvID, experiments)
		return t
	}
	events := func(flagID string, reason *ftproto.Reason) ([]*eventproto.EvaluationEvent, [][]publisher.Message) {
		decoded := make([]*eventproto.EvaluationEvent, 0, users)
		messages := make([][]publisher.Message, 0, users)
		for i := range users {
			m := newLinkedHoldoutEvaluation(b, fmt.Sprintf("e-%d", i), fmt.Sprintf("user-%d", i),
				func(e *eventproto.EvaluationEvent) {
					e.FeatureId = flagID
					e.Reason = reason
				})
			e := &eventproto.EvaluationEvent{}
			require.NoError(b, m.Event.UnmarshalTo(e))
			decoded = append(decoded, e)
			messages = append(messages, []publisher.Message{m})
		}
		return decoded, messages
	}
	defaultReason := &ftproto.Reason{Type: ftproto.Reason_DEFAULT}
	patterns := []struct {
		desc    string
		targets *linkedTargets
		flagID  string
		reason  *ftproto.Reason
	}{
		{desc: "no internal experiment", targets: targets(nil), flagID: linkedHoldoutFlagID, reason: defaultReason},
		{desc: "HASH group, flag is not a target", targets: targets(hashGroup), flagID: "flag-other", reason: defaultReason},
		{desc: "HASH group, target flag", targets: targets(hashGroup), flagID: linkedHoldoutFlagID, reason: defaultReason},
		{
			desc: "HASH group, target flag, reason of the group", targets: targets(hashGroup),
			flagID: linkedHoldoutFlagID, reason: linkedHoldoutReason(linkedHoldoutGroupID),
		},
		{desc: "SEGMENT group, target flag", targets: targets(segmentGroup), flagID: linkedHoldoutFlagID, reason: defaultReason},
	}
	for _, p := range patterns {
		decoded, messages := events(p.flagID, p.reason)
		// The rule alone, on an event that is already decoded.
		b.Run("rule/"+p.desc, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				p.targets.matchHoldoutEvaluation(decoded[i%users])
			}
		})
		// The whole step of Publish that decodes the event and links it.
		b.Run("link/"+p.desc, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				lp.linkEvaluations(p.targets, nil, linkedTestEnvID, messages[i%users])
			}
		})
	}
}

// linkedBenchmarkGroups is a measured groups cache that holds the groups.
type linkedBenchmarkGroups []*ftproto.HoldoutGroup

func (g linkedBenchmarkGroups) Get(string) (*ftproto.HoldoutGroups, error) {
	return &ftproto.HoldoutGroups{HoldoutGroups: g}, nil
}

func (g linkedBenchmarkGroups) PutIfNewer(*ftproto.HoldoutGroups, string, int64) (bool, error) {
	return true, nil
}

func (g linkedBenchmarkGroups) Evict(string) error {
	return nil
}
