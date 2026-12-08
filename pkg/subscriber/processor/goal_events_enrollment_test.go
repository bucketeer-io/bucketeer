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

package processor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

// goalBoundExperiment is boundExperiment with the goal of these tests.
func goalBoundExperiment(ruleID string) *exproto.Experiment {
	e := boundExperiment(ruleID)
	e.GoalIds = []string{holdoutGoalID}
	return e
}

// withoutServingGroup makes the serving snapshot have no holdout group. The
// linker reads it for a goal event that has no evaluation.
func (h *goalWriterHarness) withoutServingGroup() *goalWriterHarness {
	h.servingCache.EXPECT().Get(exposureEnvID).Return(nil, cache.ErrNotFound).AnyTimes()
	return h
}

// A goal event of a user outside the audience of the bound strategy costs
// nothing: the harness expects no call of Redis, so a retry message stored
// for it fails the test, and the evaluation of the user is not looked up.
func TestGoalEvtWriterUserOutsideTheAudience(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)

	for name, ruleID := range map[string]string{
		"bound to a rule":               enrollmentRuleID,
		"bound to the default strategy": "",
	} {
		t.Run("received: not looked up, not written, not retried, "+name, func(t *testing.T) {
			t.Parallel()
			h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(ruleID)).withAppend(nil, nil)
			// Even a row of the user is not linked: it could only be the row
			// of another experiment on the flag version.
			h.evaluations.addFlag(users.out)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.out, holdoutGoalAt)})
			// Acknowledged.
			assert.Empty(t, fails)
			assert.Empty(t, h.evaluations.queries)
			assert.Empty(t, h.rows())
			assert.Empty(t, h.stored)
			assert.Equal(t, float64(1), h.handled(codeGoalEventOutOfAudience))
			assert.Zero(t, h.handled(codeUserEvaluationNotFound))
			assert.Zero(t, h.handled(codeLinked))
		})
	}

	t.Run("received: the user ID is read from the user when the event has none", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(enrollmentRuleID)).withAppend(nil, nil)
		event := holdoutGoal(users.out, holdoutGoalAt)
		event.UserId = ""
		assert.Empty(t, h.write(eventDWHMap{holdoutGoalEvent: event}))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, float64(1), h.handled(codeGoalEventOutOfAudience))
	})

	t.Run("retried: the message is deleted without a lookup", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(enrollmentRuleID)).withRetryStore()
		h.retry(h.retryMessage(holdoutGoal(users.out, holdoutGoalAt), "exp-bound"))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
		assert.Equal(t, float64(1), h.handled(codeGoalEventOutOfAudience))
		assert.Equal(t, float64(1), h.handled(codeRetryMessageNoGoalEvents))
	})

	// A message stored by a version that did not name its pending links is
	// linked to everything that has the goal, and skipped the same way.
	t.Run("retried: a message without pending links is deleted without a lookup", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(enrollmentRuleID)).withRetryStore()
		h.retry(h.retryMessage(holdoutGoal(users.out, holdoutGoalAt)))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	// The experiment had no enrollment when the message was stored. This
	// cannot happen, because an enrollment is set at creation only, but the
	// retry follows the experiment as it is now in any case.
	t.Run("retried: the gate is the one the experiment has now", func(t *testing.T) {
		t.Parallel()
		experiment := goalBoundExperiment(enrollmentRuleID)
		experiment.Id = "exp-flag"
		h := newGoalWriterHarness(t).withExperiments(experiment).withRetryStore()
		h.retry(h.retryMessage(holdoutGoal(users.out, holdoutGoalAt), "exp-flag"))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})
}

func TestGoalEvtWriterUserInsideTheAudience(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)

	t.Run("received: a user with an evaluation is linked as for an experiment that is not bound", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(enrollmentRuleID)).withAppend(nil, nil)
		h.evaluations.addFlag(users.in)
		assert.Empty(t, h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.in, holdoutGoalAt)}))
		rows := h.rows()
		require.Len(t, rows, 1)
		assert.Len(t, h.evaluations.queried(exposureFlagID), 1)
		assert.Equal(t, float64(1), h.handled(codeLinked))
		assert.Zero(t, h.handled(codeGoalEventOutOfAudience))

		notBound := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withAppend(nil, nil)
		notBound.evaluations.addFlag(users.in)
		assert.Empty(t, notBound.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.in, holdoutGoalAt)}))
		expected := notBound.rows()
		require.Len(t, expected, 1)
		assert.True(
			t, proto.Equal(expected[holdoutGoalEvent], rows[holdoutGoalEvent]),
			"expected %v, got %v", expected[holdoutGoalEvent], rows[holdoutGoalEvent],
		)
		// The lookup is the same one.
		assert.Equal(t, notBound.evaluations.queries, h.evaluations.queries)
	})

	// The bound strategy may not have served the user, or the evaluation may
	// not have arrived yet. The goal event cannot tell which, so it waits.
	t.Run("received: a user without an evaluation is retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID)).
			withAppend(nil, nil).
			withRetryStore().
			withoutServingGroup()
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.in, holdoutGoalAt)})
		assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
		assert.Empty(t, h.rows())
		assert.Equal(t, map[string][]string{holdoutGoalEvent: {"exp-bound"}}, h.pendingByEvent())
		assert.Equal(t, float64(1), h.handled(codeUserEvaluationNotFound))
		assert.Zero(t, h.handled(codeGoalEventOutOfAudience))
	})

	t.Run("retried: a user without an evaluation is stored again", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID)).
			withRetryStore().
			withoutServingGroup()
		h.retry(h.retryMessage(holdoutGoal(users.in, holdoutGoalAt), "exp-bound"))
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		assert.Equal(t, 2, h.stored[0].RetryCount)
		assert.Equal(t, []string{"exp-bound"}, h.stored[0].PendingLinks)
	})

	t.Run("retried: a user whose evaluation arrived is linked", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID)).
			withAppend(nil, nil).
			withRetryStore()
		h.evaluations.addFlag(users.in)
		h.retry(h.retryMessage(holdoutGoal(users.in, holdoutGoalAt), "exp-bound"))
		rows := h.rows()
		require.Len(t, rows, 1)
		assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})
}

// The test of the audience runs first. A user inside the audience who has no
// evaluation still goes through the test for a user a holdout group held out
// of the flag.
func TestGoalEvtWriterBoundExperimentAndHoldoutGroup(t *testing.T) {
	t.Parallel()
	group := exposureHashGroup()
	isHeldOut := func(id string) bool { return evaluation.IsHeldOut(group, &userproto.User{Id: id}, nil) }
	heldOutIn := enrollmentUser(t, func(id string) bool { return isHeldOut(id) && isInBoundAudience(id) })
	heldOutOut := enrollmentUser(t, func(id string) bool { return isHeldOut(id) && !isInBoundAudience(id) })
	servedIn := enrollmentUser(t, func(id string) bool { return !isHeldOut(id) && isInBoundAudience(id) })

	t.Run("a held-out user inside the audience is not retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID)).
			withAppend(nil, nil).
			withServingGroup(groupWithoutGoals(exposureHashGroup()))
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(heldOutIn, holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.rows())
		assert.Len(t, h.evaluations.queried(exposureFlagID), 1)
		assert.Equal(t, float64(1), h.handled(codeGoalEventHeldOut))
		assert.Zero(t, h.handled(codeGoalEventOutOfAudience))
	})

	// The harness expects no read of the serving group: the audience decides
	// before the lookup.
	t.Run("a held-out user outside the audience is left out by the audience", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalBoundExperiment(enrollmentRuleID)).withAppend(nil, nil)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(heldOutOut, holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, float64(1), h.handled(codeGoalEventOutOfAudience))
		assert.Zero(t, h.handled(codeGoalEventHeldOut))
	})

	t.Run("a user inside the audience who is not held out is retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID)).
			withAppend(nil, nil).
			withRetryStore().
			withServingGroup(groupWithoutGoals(exposureHashGroup()))
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(servedIn, holdoutGoalAt)})
		assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
		assert.Equal(t, map[string][]string{holdoutGoalEvent: {"exp-bound"}}, h.pendingByEvent())
	})

	// A measured group and a bound experiment that have the same goal: each
	// link is decided on its own.
	t.Run("the link to a holdout group does not depend on the audience", func(t *testing.T) {
		t.Parallel()
		inComparison := func(id string) bool { return evaluation.IsInHoldoutComparisonRange(group, id) }
		comparisonOut := enrollmentUser(t, func(id string) bool { return inComparison(id) && !isInBoundAudience(id) })
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID), goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).
			withAppend(nil, nil)
		h.evaluations.addExposure(comparisonOut, "not-in-holdout")
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(comparisonOut, holdoutGoalAt)})
		assert.Empty(t, fails)
		// Only the group was looked up, and only its row is written.
		assert.Empty(t, h.evaluations.queried(exposureFlagID))
		assert.Len(t, h.evaluations.queried(exposureGroupID), 1)
		rows := h.rows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, holdoutGoalEvent+":"+exposureGroupID)
		assert.Equal(t, float64(1), h.handled(codeGoalEventOutOfAudience))
	})
}

// Two experiments that have the goal, on two flags. The audience of the bound
// one leaves the other as it is.
func TestGoalEvtWriterBoundExperimentBesideOneThatIsNotBound(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)
	const otherFlagID = "flag-2"
	otherFlagExperiment := func() *exproto.Experiment {
		e := goalFlagExperiment()
		e.FeatureId = otherFlagID
		return e
	}

	t.Run("a user outside the audience is linked to the experiment that is not bound", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID), otherFlagExperiment()).
			withAppend(nil, nil)
		h.evaluations.add(otherFlagID, exposureFlagVersion, users.out, "variation-served", holdoutExposedAt)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.out, holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queried(exposureFlagID))
		rows := h.rows()
		require.Len(t, rows, 1)
		assert.Equal(t, otherFlagID, rows[holdoutGoalEvent].FeatureId)
		assert.Empty(t, h.stored)
	})

	t.Run("a user outside the audience is retried for the experiment that is not bound only", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalBoundExperiment(enrollmentRuleID), otherFlagExperiment()).
			withAppend(nil, nil).
			withRetryStore().
			withoutServingGroup()
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.out, holdoutGoalAt)})
		assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
		assert.Equal(t, map[string][]string{holdoutGoalEvent: {"exp-flag"}}, h.pendingByEvent())
		assert.Empty(t, h.evaluations.queried(exposureFlagID))
	})
}

// An experiment that is not bound has no audience to test: a user is looked
// up and retried whatever the user ID, as before an experiment could be
// bound.
func TestGoalEvtWriterExperimentThatIsNotBoundIsUnchanged(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)

	t.Run("received: every user without an evaluation is retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalFlagExperiment()).
			withAppend(nil, nil).
			withRetryStore().
			withoutServingGroup()
		fails := h.write(eventDWHMap{
			"in":  holdoutGoal(users.in, holdoutGoalAt),
			"out": holdoutGoal(users.out, holdoutGoalAt),
		})
		assert.Equal(t, map[string]bool{"in": false, "out": false}, fails)
		assert.Equal(t, map[string][]string{"in": {"exp-flag"}, "out": {"exp-flag"}}, h.pendingByEvent())
		assert.Len(t, h.evaluations.queried(exposureFlagID), 2)
		assert.Zero(t, h.handled(codeGoalEventOutOfAudience))
		assert.Equal(t, float64(2), h.handled(codeUserEvaluationNotFound))
	})

	t.Run("received: every user with an evaluation is linked", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withAppend(nil, nil)
		h.evaluations.addFlag(users.in)
		h.evaluations.addFlag(users.out)
		fails := h.write(eventDWHMap{
			"in":  holdoutGoal(users.in, holdoutGoalAt),
			"out": holdoutGoal(users.out, holdoutGoalAt),
		})
		assert.Empty(t, fails)
		assert.Len(t, h.rows(), 2)
		assert.Zero(t, h.handled(codeGoalEventOutOfAudience))
	})

	t.Run("retried: a user without an evaluation is stored again", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withRetryStore().withoutServingGroup()
		h.retry(h.retryMessage(holdoutGoal(users.out, holdoutGoalAt), "exp-flag"))
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		assert.Equal(t, []string{"exp-flag"}, h.stored[0].PendingLinks)
		assert.Len(t, h.evaluations.queried(exposureFlagID), 1)
	})
}
