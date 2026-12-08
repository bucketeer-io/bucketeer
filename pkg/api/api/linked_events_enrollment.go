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
	"fmt"

	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	// codeEnrollmentNotEnrolled counts the evaluation events kept off the
	// dedicated topic that have the flag version of an experiment bound to
	// a strategy: no experiment of that flag version can count them, and no
	// holdout group needs them. codeEnrollmentOutOfAudience counts the goal
	// events the audience of the bound strategies kept off the dedicated
	// topic.
	codeEnrollmentNotEnrolled   = "NotEnrolled"
	codeEnrollmentOutOfAudience = "OutOfAudience"
)

// linkedEnrollmentTargets is the part of the experiment targets that links
// events to the experiments that are bound to one strategy of their flag.
//
// Such an experiment counts only the users its strategy enrolled, so it does
// not need every evaluation event of its flag version, nor every goal event
// of its goals. It is nil when the environment has no such experiment, and
// the events are then linked as they were before an experiment could be
// bound.
//
// The subscriber decides what an event counts for. This rule only has to
// publish every event the subscriber writes a row for. It asks what the
// subscriber asks, with the functions the subscriber asks it with, and
// publishes where it has no answer.
//
// It does not test the window of an experiment. The window can change while
// the experiment runs, and the experiments this rule is built from are a copy
// that is refreshed after the subscriber may have read the change. An event
// in the part of the window this copy does not have yet would be kept off the
// topic, and lost. The subscriber tests the window.
type linkedEnrollmentTargets struct {
	// features holds the bound experiments by featureID:featureVersion.
	features map[string][]*experimentproto.Experiment
	// goals holds, by goal ID, who has a goal that a bound experiment has.
	goals map[string]*linkedEnrollmentGoal
}

// linkedEnrollmentGoal is a goal that a bound experiment has.
type linkedEnrollmentGoal struct {
	// experiments are the bound experiments that have the goal.
	experiments []*experimentproto.Experiment
	// open tells that an experiment of a flag that is not bound has the
	// goal too. It needs the goal events of every user.
	open bool
	// internal tells that an internal experiment of a holdout group has the
	// goal too. The holdout rule knows which users it needs.
	internal bool
}

// linkedGoalSkip is why a goal event is kept off the dedicated topic.
type linkedGoalSkip int

const (
	// linkedGoalNotSkipped is a goal event that is published.
	linkedGoalNotSkipped linkedGoalSkip = iota
	// linkedGoalOutOfRange is a goal that only internal experiments of HASH
	// holdout groups have, of a user in the ranges of none of them.
	linkedGoalOutOfRange
	// linkedGoalOutOfAudience is a goal that a bound experiment has, of a
	// user no experiment that has the goal can count.
	linkedGoalOutOfAudience
)

func linkedFeatureKey(featureID string, featureVersion int32) string {
	return fmt.Sprintf("%s:%d", featureID, featureVersion)
}

// buildEnrollmentTargets builds the rule from the experiments of an
// environment. It returns nil when none of them is bound to a strategy.
func buildEnrollmentTargets(experiments []*experimentproto.Experiment) *linkedEnrollmentTargets {
	t := &linkedEnrollmentTargets{
		features: make(map[string][]*experimentproto.Experiment),
		goals:    make(map[string]*linkedEnrollmentGoal),
	}
	for _, exp := range experiments {
		if !isLinkedBoundExperiment(exp) {
			continue
		}
		key := linkedFeatureKey(exp.FeatureId, exp.FeatureVersion)
		t.features[key] = append(t.features[key], exp)
		for _, goalID := range exp.GoalIds {
			goal, ok := t.goals[goalID]
			if !ok {
				goal = &linkedEnrollmentGoal{}
				t.goals[goalID] = goal
			}
			goal.experiments = append(goal.experiments, exp)
		}
	}
	if len(t.features) == 0 {
		return nil
	}
	for _, exp := range experiments {
		if isLinkedBoundExperiment(exp) {
			continue
		}
		for _, goalID := range exp.GoalIds {
			goal, ok := t.goals[goalID]
			if !ok {
				continue
			}
			if exp.Kind == experimentproto.Experiment_HOLDOUT {
				goal.internal = true
			} else {
				goal.open = true
			}
		}
	}
	return t
}

// isLinkedBoundExperiment reports whether the experiment is the experiment of
// a flag that is bound to one strategy of the flag. The internal experiment
// of a holdout group is never one.
func isLinkedBoundExperiment(exp *experimentproto.Experiment) bool {
	return exp.Kind != experimentproto.Experiment_HOLDOUT && experimentdomain.HasEnrollment(exp)
}

// hasBoundExperiment reports whether a bound experiment has the flag version.
func (t *linkedTargets) hasBoundExperiment(key string) bool {
	if t == nil || t.enrollment == nil {
		return false
	}
	return len(t.enrollment.features[key]) > 0
}

// enrollsEvaluation reports whether a bound experiment of the flag version
// can count the evaluation event: its strategy served the user, who is in
// its audience. The subscriber writes the row of the event when one of them
// does and the event is in its window, which is not tested here.
func (t *linkedTargets) enrollsEvaluation(key string, e *eventproto.EvaluationEvent) bool {
	if t == nil || t.enrollment == nil {
		return false
	}
	bound := t.enrollment.features[key]
	if len(bound) == 0 {
		return false
	}
	facts := experimentdomain.NewEvaluationFacts(e)
	for _, exp := range bound {
		if experimentdomain.CanEnroll(exp, facts) {
			return true
		}
	}
	return false
}

// skipsGoal reports whether the goal event is kept off the dedicated topic,
// and why: every experiment that has its goal is unable to count its user.
//
// An experiment that is not bound and is not internal counts every user, so
// a goal it has is never skipped. A bound experiment cannot count a user
// outside the audience of its strategy. The internal experiments of a HASH
// holdout group cannot count a user in neither of the ranges of the group,
// which the holdout rule tests. The internal experiment of any other group,
// and a group that could not be read, can count any user.
//
// A goal that no bound experiment has is decided by the holdout rule alone,
// as it was before an experiment could be bound. A goal event without a user
// ID is never skipped.
func (t *linkedTargets) skipsGoal(e *eventproto.GoalEvent) linkedGoalSkip {
	if t == nil {
		return linkedGoalNotSkipped
	}
	var goal *linkedEnrollmentGoal
	if t.enrollment != nil {
		goal = t.enrollment.goals[e.GoalId]
	}
	if goal == nil {
		if t.skipsHoldoutGoal(e) {
			return linkedGoalOutOfRange
		}
		return linkedGoalNotSkipped
	}
	if goal.open {
		return linkedGoalNotSkipped
	}
	userID := e.UserId
	if userID == "" {
		userID = e.GetUser().GetId()
	}
	if userID == "" {
		return linkedGoalNotSkipped
	}
	for _, exp := range goal.experiments {
		if experimentdomain.IsInEnrollmentAudience(exp, userID) {
			return linkedGoalNotSkipped
		}
	}
	if goal.internal && !t.skipsHoldoutGoal(e) {
		return linkedGoalNotSkipped
	}
	return linkedGoalOutOfAudience
}
