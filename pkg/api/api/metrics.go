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
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/stream"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
)

const (
	callerGatewayService = "GatewayService"

	methodGetEvaluations  = "GetEvaluations"
	methodGetEvaluation   = "GetEvaluation"
	methodRegisterEvents  = "RegisterEvents"
	methodTrack           = "Track"
	methodGetFeatureFlags = "GetFeatureFlags"
	methodGetSegmentUsers = "GetSegmentUsers"

	methodGetGoal    = "Goal"
	methodListGoals  = "ListGoals"
	methodCreateGoal = "CreateGoal"
	methodUpdateGoal = "UpdateGoal"
	methodDeleteGoal = "DeleteGoal"

	methodGetExperiment    = "Experiment"
	methodListExperiments  = "ListExperiments"
	methodCreateExperiment = "CreateExperiment"
	methodUpdateExperiment = "UpdateExperiment"

	methodGetExperimentEvaluationResult = "GetExperimentEvaluationResult"
	methodGetEvaluationTimeseriesCount  = "GetEvaluationTimeseriesCount"
	methodGetExperimentResult           = "GetExperimentResult"
	methodListExperimentResults         = "ListExperimentResults"
	methodGetExperimentGoalCount        = "GetExperimentGoalCount"
	methodGetOpsEvaluationUserCount     = "GetOpsEvaluationUserCount"
	methodGetOpsGoalUserCount           = "GetOpsGoalUserCount"

	methodCreateAccountV2             = "CreateAccountV2"
	methodUpdateAccountV2             = "UpdateAccountV2"
	methodGetAccountV2                = "GetAccountV2"
	methodGetAccountV2ByEnvironmentID = "GetAccountV2ByEnvironmentID"
	methodGetMe                       = "GetMe"
	methodListAccountsV2              = "ListAccountsV2"

	methodGetAuditLog        = "GetAuditLog"
	methodListAuditLogs      = "ListAuditLogs"
	methodListFeatureHistory = "ListFeatureHistory"
	methodGetAutoOpsRule     = "GetAutoOpsRule"
	methodCreateAutoOpsRule  = "CreateAutoOpsRule"
	methodListAutoOpsRules   = "ListAutoOpsRules"
	methodStopAutoOpsRule    = "StopAutoOpsRule"
	methodDeleteAutoOpsRule  = "DeleteAutoOpsRule"
	methodUpdateAutoOpsRule  = "UpdateAutoOpsRule"
	methodExecuteAutoOps     = "ExecuteAutoOps"

	methodGetCodeReference    = "GetCodeReference"
	methodListCodeReferences  = "ListCodeReferences"
	methodCreateCodeReference = "CreateCodeReference"
	methodUpdateCodeReference = "UpdateCodeReference"
	methodDeleteCodeReference = "DeleteCodeReference"

	methodDebugEvaluateFeatures = "DebugEvaluateFeatures"
	methodCreateFeature         = "CreateFeature"
	methodGetFeature            = "GetFeature"
	methodUpdateFeature         = "UpdateFeature"
	methodListFeatures          = "ListFeatures"

	methodCreateFlagTrigger = "CreateFlagTrigger"
	methodGetFlagTrigger    = "GetFlagTrigger"
	methodListFlagTriggers  = "ListFlagTriggers"
	methodUpdateFlagTrigger = "UpdateFlagTrigger"
	methodDeleteFlagTrigger = "DeleteFlagTrigger"

	methodGetSubscription    = "GetSubscription"
	methodListSubscriptions  = "ListSubscriptions"
	methodCreateSubscription = "CreateSubscription"
	methodUpdateSubscription = "UpdateSubscription"
	methodDeleteSubscription = "DeleteSubscription"

	methodCreateProgressiveRollout  = "CreateProgressiveRollout"
	methodGetProgressiveRollout     = "GetProgressiveRollout"
	methodListProgressiveRollouts   = "ListProgressiveRollouts"
	methodStopProgressiveRollout    = "StopProgressiveRollout"
	methodExecuteProgressiveRollout = "ExecuteProgressiveRollout"
	methodDeleteProgressiveRollout  = "DeleteProgressiveRollout"

	methodListPushes = "ListPushes"
	methodGetPush    = "GetPush"
	methodCreatePush = "CreatePush"
	methodUpdatePush = "UpdatePush"

	methodCreateTag  = "CreateTag"
	methodDeleteTag  = "DeleteTag"
	methodListTags   = "ListTags"
	methodCreateTeam = "CreateTeam"
	methodDeleteTeam = "DeleteTeam"
	methodListTeams  = "ListTeams"

	methodCreateSegment          = "CreateSegment"
	methodGetSegment             = "GetSegment"
	methodUpdateSegment          = "UpdateSegment"
	methodListSegments           = "ListSegments"
	methodDeleteSegment          = "DeleteSegment"
	methodBulkUploadSegmentUsers = "BulkUploadSegmentUsers"

	methodGetEnvironmentV2   = "GetEnvironmentV2"
	methodListEnvironmentsV2 = "ListEnvironmentsV2"
	methodGetProject         = "GetProject"
	methodListProjects       = "ListProjects"

	typeFeatures      = "Features"
	typeSegmentUsers  = "SegmentUsers"
	typeAPIKey        = "APIKey"
	typeRegisterEvent = "RegisterEvent"
	typeEvaluation    = "Evaluation"
	typeGoal          = "Goal"
	typeMetrics       = "Metrics"
	typeUnknown       = "Unknown"
	typeTrack         = "Track"

	cacheLayerInMemory = "InMemory"
	cacheLayerExternal = "External"

	codeHit  = "Hit"
	codeMiss = "Miss"

	codeOK                      = "OK"
	codeInvalidID               = "InvalidID"
	codeInvalidTimestamp        = "InvalidTimestamp"
	codeInvalidTimestampRequest = "InvalidTimestampRequest"
	codeUnmarshalFailed         = "UnmarshalFailed"
	codeMarshalAnyFailed        = "MarshalAnyFailed"
	codeInvalidType             = "InvalidType"
	codeNonRepeatableError      = "NonRepeatableError"
	codeRepeatableError         = "RepeatableError"
	codeInvalidURLParams        = "InvalidURLParams"
	codeEmptyField              = "EmptyField"

	codeAll           = "All"
	codeForceAll      = "ForceAll"
	codeDiff          = "Diff"
	codeHoldoutDiff   = "HoldoutDiff"
	codeNone          = "None"
	codeNoFeatures    = "NoFeatures"
	codeNoSegments    = "NoSegments"
	codeOld           = "Old"
	codeInternalError = "InternalError"
	codeBadRequest    = "BadRequest"
	codeCanceled      = "Canceled"
)

var (
	registerOnce sync.Once
	cacheCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_cache_requests_total",
			Help:      "Total number of cache requests",
		}, []string{"caller", "type", "layer", "code"})
	eventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_register_events_total",
			Help:      "Total number of registered events",
		}, []string{"caller", "type", "code"})
	linkedEventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_linked_events_total",
			Help:      "Total number of events published to the dedicated linked event topics",
		}, []string{"topic", "code"})
	linkedHoldoutEventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_linked_holdout_events_total",
			Help: "Total number of events the holdout rule of the linked event publisher decided on: " +
				"evaluation events only that rule published, and goal events it kept off the dedicated topic",
		}, []string{"type", "code"})
	linkedEnrollmentEventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_linked_enrollment_events_total",
			Help: "Total number of events the linked event publisher kept off the dedicated topics " +
				"for the experiments bound to one strategy of their flag: evaluation events that are " +
				"not enrolled, and goal events of users outside the audience",
		}, []string{"type", "code"})
	metricsQueueDepthGauge = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_metrics_queue_depth",
			Help:      "Current number of queued metrics event batches.",
		})
	metricsWorkerPanicCounter = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_metrics_worker_panic_total",
			Help:      "Total number of recovered metrics worker panics.",
		})
	metricsOverflowCounter = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_metrics_overflow_total",
			Help: "Total number of metrics event batches processed outside the normal " +
				"worker pool path. This includes overflow goroutines spawned when the " +
				"queue is full, and synchronous fallback when the pool has not yet " +
				"started or has already been shut down. Events are still processed " +
				"(not lost); sustained rates during normal operation indicate the pool " +
				"is undersized for current load.",
		})
	holdoutEvaluationsCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_holdout_evaluations_total",
			Help:      "Total number of GetEvaluations requests served while a live holdout group has target features",
		}, []string{"source_id"})
	evaluationsCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_evaluations_total",
			Help:      "Total number of evaluations",
		}, []string{"environment_id", "environment_url_code", "tag", "evaluation_type", "source_id"})
	getFeatureFlagsCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_get_feature_flags_total",
			Help:      "Total number of get feature flags",
			// TODO: Remove project_id.
		}, []string{
			"project_id", "project_url_code",
			"environment_id", "environment_url_code", "tag", "response_type",
		})
	getSegmentUsersCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_get_segment_users_total",
			Help:      "Total number of get segment users api requests",
			// TODO: Remove project_id.
		}, []string{
			"project_id", "project_url_code", "environment_id", "environment_url_code",
			"source_id", "sdk_version", "response_type",
		})
	maintainerReadDeniedCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_maintainer_read_denied_total",
			Help:      "Total number of public API reads that would be denied as the API key maintainer",
		}, []string{"organization_id", "environment_id", "method", "reason"})
	requestTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_request_total",
			Help:      "Total number of request",
			// TODO: Remove project_id.
		}, []string{
			"organization_id", "project_id", "project_url_code",
			"environment_id", "environment_url_code", "method", "source_id",
		})
	// TODO: Remove after deleting api-gateway REST server
	restCacheCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_rest_cache_requests_total",
			Help:      "Total number of cache requests",
		}, []string{"caller", "type", "layer", "code"})
	// TODO: Remove after deleting api-gateway REST server
	restEventCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_rest_register_events_total",
			Help:      "Total number of registered events",
		}, []string{"caller", "type", "code"})
	handledSecondsHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_handling_seconds",
			Help:      "Histogram of response latency (seconds)",
			Buckets:   prometheus.DefBuckets,
		}, []string{"environment_id", "source_id", "method"})
	apiErrorCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_error_total",
			Help:      "Total number of internal API errors",
		}, []string{"environment_id", "source_id", "method"})
	// TODO: Remove after deleting api-gateway REST server
	sdkGetEvaluationsLatencyHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_get_evaluations_handling_seconds",
			Help:      "Histogram of get evaluations response latency (seconds).",
			Buckets:   prometheus.DefBuckets,
		}, []string{"environment_id", "tag", "state"})
	// TODO: Remove after deleting api-gateway REST server
	sdkGetEvaluationsSizeHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_get_evaluations_size",
			Help:      "Histogram of get evaluations response size (byte).",
			Buckets:   prometheus.DefBuckets,
		}, []string{"environment_id", "tag", "state"})
	// TODO: Remove after deleting api-gateway REST server
	sdkTimeoutErrorCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_timeout_error_total",
			Help:      "Total number of sdk timeout errors",
		}, []string{"environment_id", "tag"})
	// TODO: Remove after deleting api-gateway REST server
	sdkInternalErrorCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_internal_error_total",
			Help:      "Total number of sdk internal errors",
		}, []string{"environment_id", "tag"})
	sdkLatencyHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_api_handling_seconds",
			Help:      "Histogram of get evaluations response latency (seconds).",
			Buckets:   prometheus.DefBuckets,
		}, []string{"project_id", "environment_id", "tag", "api", "sdk_version", "source_id"})
	sdkSizeHistogram = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_api_response_size",
			Help:      "Histogram of get evaluations response size (byte).",
			Buckets:   prometheus.DefBuckets,
		}, []string{"project_id", "environment_id", "tag", "api", "sdk_version", "source_id"})
	sdkErrorCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "metrics_event",
			Name:      "sdk_api_error_total",
			Help:      "Total number of sdk errors",
		}, []string{"project_id", "environment_id", "tag", "error_type", "api", "sdk_version", "source_id"})
	// evaluationEventErrorReasonCounter counts evaluation events where the user received
	// the default value due to an error (e.g., flag not found, cache miss).
	evaluationEventErrorReasonCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_evaluation_event_error_reason_total",
			Help:      "Total number of evaluation events with error reasons (user received default value)",
		}, []string{"project_id", "environment_id", "tag", "reason_type", "sdk_version", "source_id"})
	cacheInvalidationCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "gateway",
			Name:      "api_cache_invalidation_total",
			Help:      "Total number of in-memory cache invalidations triggered by domain events",
		}, []string{"entity_type", "event_type", "environment_id"})
)

func registerMetrics(r metrics.Registerer) {
	registerOnce.Do(func() {
		stream.RegisterMetrics(r)
		r.MustRegister(
			cacheCounter,
			eventCounter,
			linkedEventCounter,
			linkedHoldoutEventCounter,
			linkedEnrollmentEventCounter,
			metricsQueueDepthGauge,
			metricsWorkerPanicCounter,
			metricsOverflowCounter,
			evaluationsCounter,
			holdoutEvaluationsCounter,
			getFeatureFlagsCounter,
			getSegmentUsersCounter,
			requestTotal,
			maintainerReadDeniedCounter,
			sdkGetEvaluationsLatencyHistogram,
			sdkGetEvaluationsSizeHistogram,
			sdkTimeoutErrorCounter,
			sdkInternalErrorCounter,
			sdkLatencyHistogram,
			sdkSizeHistogram,
			sdkErrorCounter,
			evaluationEventErrorReasonCounter,
			handledSecondsHistogram,
			apiErrorCounter,
			cacheInvalidationCounter,
		)
	})
}
