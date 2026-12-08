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
	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// EvaluationFacts is what the enrollment rule reads of an evaluation event.
type EvaluationFacts struct {
	FeatureID      string
	FeatureVersion int32
	// Timestamp is when the SDK evaluated the flag, in Unix seconds.
	Timestamp int64
	Reason    *featureproto.Reason
	// UserID is the ID the flag was evaluated for.
	UserID string
}

// NewEvaluationFacts returns what the enrollment rule reads of the evaluation
// event. The user ID is the one the row of the event is written with: the ID
// of the event, or the ID of its user when the event has none.
//
// The subscriber and the gateway both read an event through this function,
// so that they test the same user.
func NewEvaluationFacts(event *eventproto.EvaluationEvent) *EvaluationFacts {
	userID := event.GetUserId()
	if userID == "" {
		userID = event.GetUser().GetId()
	}
	return &EvaluationFacts{
		FeatureID:      event.GetFeatureId(),
		FeatureVersion: event.GetFeatureVersion(),
		Timestamp:      event.GetTimestamp(),
		Reason:         event.GetReason(),
		UserID:         userID,
	}
}

// HasEnrollment reports whether the experiment is bound to one strategy of its
// flag. The presence of the message is the switch: an empty rule ID is the
// default strategy and a flag may have an empty sampling seed, so neither can
// tell that the experiment has no enrollment.
//
// An experiment without an enrollment counts every evaluation of its flag
// version, and none of the functions of this file changes that.
func HasEnrollment(experiment *experimentproto.Experiment) bool {
	return experiment.GetEnrollment() != nil
}

// IsEnrolled reports whether the experiment counts the evaluation: the bound
// strategy of the experiment served the user, in the window of the experiment,
// and the user is in the audience of that strategy. The four tests are:
//
//  1. The evaluation is of the flag version of the experiment.
//  2. Its timestamp is inside the window of the experiment, start and stop
//     included. The start is tested so that the experiment takes no evaluation
//     from the window of an earlier experiment on the same flag version.
//  3. Its reason names the bound strategy: RULE with the bound rule ID, or
//     DEFAULT when the experiment is bound to the default strategy. Every
//     other way to serve a user (an individual target, the off variation, a
//     prerequisite, a holdout group) gives another reason.
//  4. Its user is in the audience of the bound rollout strategy.
//
// It tests against the copy of the strategy and of the sampling seed the
// experiment took when it was created, and never reads the flag: the flag can
// change after the experiment stops, while its late events are still linked.
//
// It reports false for an experiment without an enrollment. Nothing is
// enrolled in such an experiment, and its caller must keep the test it has for
// it. Test with HasEnrollment first.
//
// The evaluation event subscriber decides by this function what it writes.
func IsEnrolled(experiment *experimentproto.Experiment, facts *EvaluationFacts) bool {
	if !CanEnroll(experiment, facts) {
		return false
	}
	return facts.Timestamp >= experiment.StartAt && facts.Timestamp <= experiment.StopAt
}

// CanEnroll is IsEnrolled without the test of the window: tests 1, 3 and 4.
// It reports whether the experiment counts the evaluation if its timestamp is
// inside the window of the experiment.
//
// What it tests is set when the experiment is created and never changes. The
// window can change while the experiment runs, and a reader that holds an
// older copy of the experiment holds an older window. The gateway is such a
// reader: it decides by this function which events to publish, and leaves the
// window to the subscriber, so that it never holds back an event that the
// subscriber, with a newer window, writes.
//
// Like IsEnrolled, it reports false for an experiment without an enrollment.
func CanEnroll(experiment *experimentproto.Experiment, facts *EvaluationFacts) bool {
	enrollment := experiment.GetEnrollment()
	if enrollment == nil || facts == nil {
		return false
	}
	if experiment.FeatureId != facts.FeatureID ||
		experiment.FeatureVersion != facts.FeatureVersion {
		return false
	}
	if !namesBoundStrategy(enrollment, facts.Reason) {
		return false
	}
	return IsInEnrollmentAudience(experiment, facts.UserID)
}

// IsInEnrollmentAudience is the fourth test of IsEnrolled alone: it reports
// whether the user is in the audience of the strategy the experiment is bound
// to. It is the gate the evaluator serves by.
//
// The answer depends only on the user ID and the experiment, so it is final:
// a user outside the audience can never be enrolled, whatever is evaluated
// later. That lets a goal event, which carries no reason, be dropped for such
// a user without waiting for an evaluation.
//
// An experiment without an enrollment has no gate, and every user is in.
func IsInEnrollmentAudience(experiment *experimentproto.Experiment, userID string) bool {
	enrollment := experiment.GetEnrollment()
	if enrollment == nil {
		return true
	}
	return evaluation.IsInAudience(
		enrollment.RolloutStrategy,
		experiment.FeatureId,
		userID,
		enrollment.SamplingSeed,
	)
}

func namesBoundStrategy(enrollment *experimentproto.Enrollment, reason *featureproto.Reason) bool {
	if enrollment.RuleId == "" {
		return reason.GetType() == featureproto.Reason_DEFAULT
	}
	return reason.GetType() == featureproto.Reason_RULE && reason.GetRuleId() == enrollment.RuleId
}
