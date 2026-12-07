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
	"github.com/prometheus/client_golang/prometheus"

	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
)

const (
	subscriberAuditLog              = "AuditLog"
	subscriberDomainEvent           = "DomainEvent"
	subscriberEmailSender           = "EmailSender"
	subscriberEvaluationCount       = "EvaluationCount"
	subscriberEvaluationEventDWH    = "EvaluationEventDWH"
	subscriberEvaluationEventOPS    = "EvaluationEventOPS"
	subscriberGoalEventDWH          = "GoalEventDWH"
	subscriberGoalEventOPS          = "GoalEventOPS"
	subscriberMetricsEvent          = "MetricsEvent"
	subscriberPushSender            = "PushSender"
	subscriberSegmentUser           = "SegmentUser"
	subscriberDemoOrganizationEvent = "DemoOrganizationEvent"
	subscriberCacheRefresher        = "CacheRefresher"
	// Labels for the persisters consuming the dedicated DWH/OPS topics
	subscriberDedicatedEvaluationEventDWH = "DedicatedEvaluationEventDWH"
	subscriberDedicatedEvaluationEventOPS = "DedicatedEvaluationEventOPS"
	subscriberDedicatedGoalEventDWH       = "DedicatedGoalEventDWH"
	subscriberDedicatedGoalEventOPS       = "DedicatedGoalEventOPS"
)

const (
	codeAutoOpsRuleNotFound                 = "ErrAutoOpsRuleNotFound"
	codeFailedToExtractOpsEventRateClauses  = "FailedToExtractOpsEventRateClauses"
	codeFailedToGetFeatures                 = "FailedToGetFeatures"
	codeFailedToFindFeatureVersion          = "FailedToFindFeatureVersion"
	codeFailedToListAutoOpsRules            = "FailedToListAutoOpsRules"
	codeFailedToUpdateUserCount             = "FailedToUpdateUserCount"
	codeFailedToGetUserEvaluation           = "FailedToGetUserEvaluation"
	codeFailedToStoreRetryMessage           = "FailedToStoreRetryMessage"
	codeRetryMessageAppendSuccess           = "RetryMessageAppendSuccess"
	codeRetryMessageNoGoalEvents            = "RetryMessageNoGoalEvents"
	codeRetryMessageNoExperiments           = "RetryMessageNoExperiments"
	codeGetFeaturesReturnedEmpty            = "GetFeaturesReturnedEmpty"
	codeEvaluationsAreEmpty                 = "EvaluationsAreEmpty"
	codeEventIssuedAfterExperimentEnded     = "EventIssuedAfterExperimentEnded"
	codeGoalEventIssuedBeforeEvaluation     = "GoalEventIssuedBeforeEvaluation"
	codeEventOlderThanExperiment            = "EventOlderThanExperiment"
	codeExperimentNotFound                  = "ExperimentNotFound"
	codeUserEvaluationNotFound              = "UserEvaluationNotFound"
	codeGoalEventIssuedAfterExperimentEnded = "GoalEventIssuedAfterExperimentEnded"
	codeFailedToEvaluateUser                = "FailedToEvaluateUser"
	codeFailedToListExperiments             = "FailedToListExperiments"
	codeFailedToAppendEvaluationEvents      = "FailedToAppendEvaluationEvents"
	codeFailedToAppendGoalEvents            = "FailedToAppendGoalEvents"
	codeLinked                              = "Linked"
	appVersion                              = "app_version"
	// Codes of the DWH persisters for an experiment that is bound to one
	// strategy of its flag.
	//
	// EvaluationEventNotEnrolled: the evaluation event has the flag version of
	// such an experiment and the experiment does not count it. No row is
	// written for the experiment.
	codeEvaluationEventNotEnrolled = "EvaluationEventNotEnrolled"
	// GoalEventOutOfAudience: the user of the goal event is outside the
	// audience of the strategy the experiment is bound to, so the experiment
	// can never count the user. The event is not retried for that experiment.
	codeGoalEventOutOfAudience = "GoalEventOutOfAudience"
	// Codes of the evaluation event DWH persisters for holdout groups.
	codeEvaluationEventHeldOut             = "EvaluationEventHeldOut"
	codeHoldoutExposureLinked              = "HoldoutExposureLinked"
	codeFailedToListMeasuredHoldoutGroups  = "FailedToListMeasuredHoldoutGroups"
	codeFailedToDeduplicateHoldoutExposure = "FailedToDeduplicateHoldoutExposure"
	codeExperimentsOlderThanHoldoutGroup   = "ExperimentsOlderThanHoldoutGroup"
	// Codes of the goal event DWH persisters for holdout groups.
	//
	// GoalEventHeldOut: the goal event has no evaluation for the experiment
	// of a flag because a holdout group held the user out of the flag. The
	// event is not retried for that experiment.
	codeGoalEventHeldOut = "GoalEventHeldOut"
	// HoldoutGoalLinked: a goal_event row was written for a holdout group.
	// It is counted after the write, for the rows that were not reported
	// as failed.
	codeHoldoutGoalLinked = "HoldoutGoalLinked"
	// GoalEventNotMeasuredByHoldout: the user of the goal event is in
	// neither variation of the internal experiments of a holdout group. The
	// event is not retried for the group.
	codeGoalEventNotMeasuredByHoldout = "GoalEventNotMeasuredByHoldout"
	// HoldoutExposureNotFound: the user of the goal event has no row yet
	// under the ID of a holdout group. The event is retried for the group.
	codeHoldoutExposureNotFound = "HoldoutExposureNotFound"
	// RetryMessageStillPending: the retry processor wrote the rows of a goal
	// event and stored the event again for the links that have no evaluation
	// yet.
	codeRetryMessageStillPending       = "RetryMessageStillPending"
	codeFailedToGetServingHoldoutGroup = "FailedToGetServingHoldoutGroup"
	codeFailedToGetHoldoutMembership   = "FailedToGetHoldoutMembership"
)

var (
	subscriberReceivedCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "subscriber",
			Name:      "received_total",
			Help:      "Total number of received messages",
		}, []string{"subscriber"})

	subscriberHandledCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "subscriber",
			Name:      "handled_total",
			Help:      "Total number of handled messages",
		}, []string{"subscriber", "code"})

	subscriberHandledHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "subscriber",
			Name:      "handled_seconds",
			Help:      "Histogram of message handling duration (seconds)",
			Buckets:   prometheus.DefBuckets,
		}, []string{"subscriber", "code"})

	evaluationEventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "subscriber",
			Name:      "evaluation_event_total",
			Help:      "Total number of evaluation events",
		}, []string{"environment_id", "source_id", "feature_id", "variation_id"})
)

func registerMetrics(r metrics.Registerer) {
	r.MustRegister(
		subscriberReceivedCounter,
		subscriberHandledCounter,
		subscriberHandledHistogram,
		evaluationEventCounter,
	)
}
