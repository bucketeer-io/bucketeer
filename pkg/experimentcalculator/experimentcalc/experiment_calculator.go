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
//

package experimentcalc

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-gota/gota/dataframe"
	"go.uber.org/zap"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	envclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/stan"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	"github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	errFailedToSample                = errors.New("calculator: failed to get all the samples")
	errFailedToGetEvalVariationCount = errors.New("calculator: failed to get eval variation count")
	errFailedToGetGoalEventCount     = errors.New("calculator: failed to get goal event count")
)

const (
	day         = 24 * 60 * 60
	numOfChains = 5
)

type ExperimentCalculator struct {
	httpStan    *stan.Stan
	stanModelID string

	environmentClient       envclient.Client
	eventCounterClient      ecclient.Client
	experimentClient        experimentclient.Client
	featureClient           featureclient.Client
	experimentResultStorage v2es.ExperimentResultStorage
	metrics                 metrics.Registerer

	location *time.Location
	logger   *zap.Logger
}

func NewExperimentCalculator(
	httpStan *stan.Stan,
	stanModelID string,
	environmentClient envclient.Client,
	eventCounterClient ecclient.Client,
	experimentClient experimentclient.Client,
	featureClient featureclient.Client,
	experimentResultStorage v2es.ExperimentResultStorage,
	metrics metrics.Registerer,
	loc *time.Location,
	logger *zap.Logger,
) *ExperimentCalculator {
	registerMetrics(metrics)
	return &ExperimentCalculator{
		httpStan:                httpStan,
		stanModelID:             stanModelID,
		environmentClient:       environmentClient,
		eventCounterClient:      eventCounterClient,
		experimentClient:        experimentClient,
		featureClient:           featureClient,
		experimentResultStorage: experimentResultStorage,
		metrics:                 metrics,
		location:                loc,

		logger: logger.Named("experiment-calculator"),
	}
}

func (e ExperimentCalculator) Run(ctx context.Context, request *domain.ExperimentCalculatorReq) error {
	// Each run is independent, so a failed one does not stop the others.
	var firstErr error
	for _, run := range iterationRuns(request.Experiment, time.Now().In(e.location).Unix()) {
		if err := e.runOne(ctx, request.EnvironmentId, run); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// iterationLateEventWindow is how long a stopped iteration is still calculated,
// so late events are counted.
const iterationLateEventWindow = 2 * day

type iterationRun struct {
	experiment *experiment.Experiment
	resultID   string
}

// iterationRuns returns one run per iteration with its period, flag version
// and enrollment. Iteration 1 shares the experiment ID, so its result is the
// experiment's. An experiment without iterations is calculated as it is.
func iterationRuns(exp *experiment.Experiment, now int64) []iterationRun {
	if len(exp.Iterations) == 0 {
		return []iterationRun{{experiment: exp, resultID: exp.Id}}
	}
	var runs []iterationRun
	for _, it := range exp.Iterations {
		stopAt := it.StopAt
		// A running iteration may carry MaxInt64 as its stopped time.
		if it.StoppedAt > 0 {
			stopAt = min(it.StopAt, it.StoppedAt)
			if stopAt < now-iterationLateEventWindow {
				continue
			}
		}
		c := proto.Clone(exp).(*experiment.Experiment)
		c.StartAt = it.StartAt
		c.StopAt = stopAt
		c.FeatureVersion = it.FeatureVersion
		c.Enrollment = it.Enrollment
		if it.FeatureSnapshot != nil {
			c.Variations = iterationArms(it)
		}
		runs = append(runs, iterationRun{experiment: c, resultID: it.Id})
	}
	return runs
}

// iterationArms returns the variations of the iteration's flag snapshot,
// only those its enrollment rollout serves when it has one.
func iterationArms(it *experiment.ExperimentIteration) []*featureproto.Variation {
	rollout := it.GetEnrollment().GetRolloutStrategy()
	if rollout == nil {
		return it.FeatureSnapshot.Variations
	}
	served := make(map[string]bool)
	for _, v := range rollout.Variations {
		if v.Weight > 0 {
			served[v.Variation] = true
		}
	}
	var arms []*featureproto.Variation
	for _, v := range it.FeatureSnapshot.Variations {
		if served[v.Id] {
			arms = append(arms, v)
		}
	}
	return arms
}

func (e ExperimentCalculator) runOne(ctx context.Context, environmentID string, run iterationRun) error {
	request := &domain.ExperimentCalculatorReq{EnvironmentId: environmentID, Experiment: run.experiment}
	startTime := time.Now()
	experimentResult, calculationErr := e.createExperimentResult(ctx, request.EnvironmentId, request.Experiment)
	if calculationErr != nil {
		e.logger.Error("ExperimentCalculator failed to calculate experiment result",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("environmentId", request.EnvironmentId),
				zap.Any("experiment", request.Experiment),
				zap.Error(calculationErr),
			)...,
		)
		return calculationErr
	}
	experimentResult.Id = run.resultID
	if err := e.experimentResultStorage.
		UpdateExperimentResult(ctx, request.EnvironmentId, &domain.ExperimentResult{
			ExperimentResult: experimentResult,
		}); err != nil {
		e.logger.Error("ExperimentCalculator failed to update experiment result",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("environmentId", request.EnvironmentId),
				zap.Any("experiment", request.Experiment),
				zap.Any("experimentResult", experimentResult),
				zap.Error(err),
			)...,
		)
		return err
	}
	e.logger.Info("ExperimentCalculator calculated successfully",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.String("environmentId", request.EnvironmentId),
			zap.Any("experiment", request.Experiment),
			zap.Duration("elapsedTime", time.Since(startTime)),
		)...,
	)
	return nil
}

func (e ExperimentCalculator) createExperimentResult(
	ctx context.Context,
	envNamespace string,
	experiment *experiment.Experiment,
) (*eventcounter.ExperimentResult, error) {
	experimentResult := &eventcounter.ExperimentResult{
		Id:           experiment.Id,
		ExperimentId: experiment.Id,
		UpdatedAt:    time.Now().In(e.location).Unix(),
	}
	var variationIDs []string
	for _, variation := range experiment.Variations {
		variationIDs = append(variationIDs, variation.Id)
	}
	endAts := listEndAt(experiment.StartAt, experiment.StopAt, time.Now().In(e.location).Unix())
	for _, goalID := range experiment.GoalIds {
		goalResult := &eventcounter.GoalResult{
			GoalId:  goalID,
			Summary: &eventcounter.Summary{},
		}
		for _, v := range experiment.Variations {
			goalResult.VariationResults = append(goalResult.VariationResults, &eventcounter.VariationResult{
				VariationId: v.Id,
			})
		}
		for _, timestamp := range endAts {
			evalVc, evalErr := e.getEvaluationCount(ctx, &eventcounter.GetExperimentEvaluationCountRequest{
				EnvironmentId:  envNamespace,
				StartAt:        experiment.StartAt,
				EndAt:          timestamp,
				FeatureId:      experiment.FeatureId,
				FeatureVersion: experiment.FeatureVersion,
				VariationIds:   variationIDs,
			})
			if evalErr != nil {
				e.logger.Error("ExperimentCalculator failed to get evaluation count",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.String("namespace", envNamespace),
						zap.Any("experiment", experiment),
						zap.Error(evalErr),
					)...,
				)
				return nil, errFailedToGetEvalVariationCount
			}
			goalVc, goalErr := e.getGoalCount(ctx, &eventcounter.GetExperimentGoalCountRequest{
				EnvironmentId:  envNamespace,
				StartAt:        experiment.StartAt,
				EndAt:          timestamp,
				GoalId:         goalID,
				FeatureId:      experiment.FeatureId,
				FeatureVersion: experiment.FeatureVersion,
				VariationIds:   variationIDs,
			})
			if goalErr != nil {
				e.logger.Error("ExperimentCalculator failed to get goal count",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.String("namespace", envNamespace),
						zap.Any("experiment", experiment),
						zap.Error(goalErr),
					)...,
				)
				return nil, errFailedToGetGoalEventCount
			}
			gr, err := e.calcGoalResult(ctx, evalVc, goalVc, experiment)
			if err != nil {
				// Keep the previous result instead of storing empty distributions.
				e.logger.Error("ExperimentCalculator skipped updating the experiment result because the calculation failed",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.String("namespace", envNamespace),
						zap.String("featureId", experiment.FeatureId),
						zap.String("experimentId", experiment.Id),
						zap.String("goalId", goalID),
						zap.Int64("endAt", timestamp),
						zap.Error(err),
					)...,
				)
				return nil, err
			}
			gr.GoalId = goalID
			e.appendVariationResult(ctx, timestamp, goalResult, gr.VariationResults)
		}

		// Calculate conversion rate for each variation after all timestamps have been processed
		for _, vr := range goalResult.VariationResults {
			if vr.EvaluationCount != nil && vr.EvaluationCount.UserCount > 0 {
				vr.ConversionRate = float64(vr.ExperimentCount.UserCount) / float64(vr.EvaluationCount.UserCount) * 100
			}
		}

		// Calculate expected loss for each variation
		e.calculateExpectedLoss(goalResult.VariationResults)

		// Clear CvrSamples to reduce database storage
		for _, vr := range goalResult.VariationResults {
			// Clear samples after calculation to save storage space
			vr.CvrSamples = nil
		}

		// Compute sequential Bayes Factors using the final accumulated
		// sufficient statistics, then derive the safe-to-stop flags.
		fillSequentialBayesFactors(goalResult.VariationResults, experiment.BaseVariationId)

		// Calculate Summary for this goal result
		e.calculateSummary(ctx, goalResult, experiment.BaseVariationId)

		experimentResult.GoalResults = append(experimentResult.GoalResults, goalResult)
	}

	// Calculate total evaluation user count (only using the first goal since all goals have the same evaluation users)
	var totalEvaluationUserCount int64

	// For evaluation user count, we only need to count from one goal since it's the same users
	// who were evaluated in the experiment
	if len(experimentResult.GoalResults) > 0 {
		firstGoalResult := experimentResult.GoalResults[0]
		for _, vr := range firstGoalResult.VariationResults {
			if vr.EvaluationCount != nil {
				totalEvaluationUserCount += vr.EvaluationCount.UserCount
			}
		}
	}

	experimentResult.TotalEvaluationUserCount = totalEvaluationUserCount

	// Compute Sample Ratio Mismatch (SRM) against the feature's intended
	// rollout weights. SRM is naturally per-experiment, not per-goal, since
	// evaluation user counts are shared across goals; reuse the first goal
	// result's variation breakdown.
	experimentResult.SrmResult = e.computeExperimentSRM(ctx, envNamespace, experiment, experimentResult.GoalResults)

	return experimentResult, nil
}

// computeExperimentSRM fetches the feature definition for `experiment` and runs
// the chi-square SRM check against the first goal's variation evaluation
// counts. Always returns a non-nil result so the UI can render a meaningful
// diagnostic; on a feature-fetch error or missing goal data, the result is
// SKIPPED with an explanatory reason rather than nil.
//
// The feature is not fetched for an experiment that is bound to one strategy
// of its flag, nor for the internal experiment of a holdout group: neither
// takes its expected split from the default strategy of a flag.
func (e ExperimentCalculator) computeExperimentSRM(
	ctx context.Context,
	environmentID string,
	experiment *experiment.Experiment,
	goalResults []*eventcounter.GoalResult,
) *eventcounter.SrmResult {
	if len(goalResults) == 0 {
		return &eventcounter.SrmResult{
			Status:     eventcounter.SrmResult_SKIPPED,
			Threshold:  DefaultSRMThreshold,
			SkipReason: "no goal results available to derive observed traffic split",
		}
	}
	if isHoldoutExperiment(experiment) {
		return e.computeHoldoutExperimentSRM(ctx, environmentID, experiment, goalResults)
	}
	// An experiment bound to one strategy of its flag holds the split it
	// runs with. The flag is not read: it may have changed since the
	// experiment stopped.
	if experiment.GetEnrollment() != nil {
		return computeEnrollmentSRM(goalResults[0].VariationResults, experiment.Enrollment, DefaultSRMThreshold)
	}
	feature, err := e.getFeatureForSRM(ctx, environmentID, experiment)
	if err != nil {
		// Log at warn level — the SRM check is best-effort diagnostic
		// metadata, not the primary calculator output, and we gracefully
		// degrade to a SKIPPED SrmResult so the failure does not block
		// experiment results. Error would falsely inflate the calculator's
		// error-rate metric; Info would hide a recurring misconfiguration
		// (stale feature_version, auth/network issue, etc.) that an
		// operator should investigate.
		e.logger.Warn("SRM check: failed to fetch feature, marking SKIPPED",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("environmentId", environmentID),
				zap.String("featureId", experiment.FeatureId),
				zap.Int32("featureVersion", experiment.FeatureVersion),
				zap.Error(err),
			)...,
		)
		// Generic message — skip_reason is exposed via the API. The
		// underlying gRPC error can carry internal backend details (status
		// metadata, stack hints, etc.) that we don't want to leak to API
		// consumers; the full error is already in the Warn log above.
		return &eventcounter.SrmResult{
			Status:     eventcounter.SrmResult_SKIPPED,
			Threshold:  DefaultSRMThreshold,
			SkipReason: "could not fetch feature definition",
		}
	}
	return computeSRM(goalResults[0].VariationResults, feature, DefaultSRMThreshold)
}

// isHoldoutExperiment reports whether e is the internal experiment of a
// holdout group.
func isHoldoutExperiment(e *experiment.Experiment) bool {
	return e.Kind == experiment.Experiment_HOLDOUT
}

// computeHoldoutExperimentSRM is computeExperimentSRM for the internal
// experiment of a holdout group. The feature ID of such an experiment is the
// ID of the group and no flag has it, so the expected split is read from the
// group. A group that cannot be fetched gives SKIPPED, like a flag that
// cannot be fetched.
func (e ExperimentCalculator) computeHoldoutExperimentSRM(
	ctx context.Context,
	environmentID string,
	experiment *experiment.Experiment,
	goalResults []*eventcounter.GoalResult,
) *eventcounter.SrmResult {
	resp, err := e.featureClient.GetHoldoutGroup(ctx, &featureproto.GetHoldoutGroupRequest{
		Id:            experiment.FeatureId,
		EnvironmentId: environmentID,
	})
	if err != nil {
		e.logger.Warn("SRM check: failed to fetch holdout group, marking SKIPPED",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("environmentId", environmentID),
				zap.String("holdoutGroupId", experiment.FeatureId),
				zap.String("experimentId", experiment.Id),
				zap.Error(err),
			)...,
		)
		// Generic message for the same reason as in computeExperimentSRM.
		return &eventcounter.SrmResult{
			Status:     eventcounter.SrmResult_SKIPPED,
			Threshold:  DefaultSRMThreshold,
			SkipReason: "could not fetch holdout group",
		}
	}
	return computeHoldoutSRM(goalResults[0].VariationResults, resp.HoldoutGroup, DefaultSRMThreshold)
}

func (e ExperimentCalculator) getFeatureForSRM(
	ctx context.Context,
	environmentID string,
	experiment *experiment.Experiment,
) (*featureproto.Feature, error) {
	resp, err := e.featureClient.GetFeature(ctx, buildGetFeatureRequestForSRM(environmentID, experiment))
	if err != nil {
		return nil, err
	}
	return resp.Feature, nil
}

// buildGetFeatureRequestForSRM constructs the GetFeature request for an SRM
// check. FeatureVersion is left nil — meaning "the current version" — when
// the experiment carries no explicit version (legacy / unset). Sending an
// explicit wrapperspb.Int32(0) would force a lookup for version 0, which
// does not exist and would NotFound the request, needlessly degrading SRM
// to SKIPPED.
func buildGetFeatureRequestForSRM(
	environmentID string,
	experiment *experiment.Experiment,
) *featureproto.GetFeatureRequest {
	req := &featureproto.GetFeatureRequest{
		Id:            experiment.FeatureId,
		EnvironmentId: environmentID,
	}
	if experiment.FeatureVersion > 0 {
		req.FeatureVersion = wrapperspb.Int32(experiment.FeatureVersion)
	}
	return req
}

func (e ExperimentCalculator) getEvaluationCount(
	ctx context.Context,
	req *eventcounter.GetExperimentEvaluationCountRequest,
) (map[string]*eventcounter.VariationCount, error) {
	variationCounts := make(map[string]*eventcounter.VariationCount)
	evaluationCount, err := e.eventCounterClient.GetExperimentEvaluationCount(ctx, req)
	if err != nil {
		return variationCounts, err
	}
	for _, variationCount := range evaluationCount.VariationCounts {
		variationCounts[variationCount.VariationId] = variationCount
	}
	return variationCounts, nil
}

func (e ExperimentCalculator) getGoalCount(
	ctx context.Context,
	req *eventcounter.GetExperimentGoalCountRequest,
) (map[string]*eventcounter.VariationCount, error) {
	variationCounts := make(map[string]*eventcounter.VariationCount)
	goalCount, err := e.eventCounterClient.GetExperimentGoalCount(ctx, req)
	if err != nil {
		return variationCounts, err
	}
	for _, variationCount := range goalCount.VariationCounts {
		variationCounts[variationCount.VariationId] = variationCount
	}
	return variationCounts, nil
}

func (e ExperimentCalculator) calcGoalResult(
	ctx context.Context,
	evalVariationCounts,
	goalVariationCounts map[string]*eventcounter.VariationCount,
	experiment *experiment.Experiment,
) (*eventcounter.GoalResult, error) {
	goalResult := &eventcounter.GoalResult{}
	length := len(goalVariationCounts)
	vids := make([]string, 0, length)
	goalUc, evalUc := make([]int64, 0, length), make([]int64, 0, length)
	vrs := make(map[string]*eventcounter.VariationResult, length)
	valueMeans, valueVars := make([]float64, 0, length), make([]float64, 0, length)
	baseLineIdx, loopIdx := 0, 0

	for vid, goalVariationCount := range goalVariationCounts {
		if _, ok := evalVariationCounts[vid]; !ok {
			calculationExceptionCounter.WithLabelValues(evalVariationCountNotFound).Inc()
			e.logger.Error("Variation not found in evaluation count",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.String("variation_id", vid),
					zap.Any("experiment", experiment),
				)...,
			)
			return goalResult, nil
		}
		vids = append(vids, vid)
		evalVariationCount := evalVariationCounts[vid]
		vr := &eventcounter.VariationResult{
			VariationId:     vid,
			ExperimentCount: copyVariationCount(goalVariationCount),
			EvaluationCount: copyVariationCount(evalVariationCount),
		}
		evalUc = append(evalUc, evalVariationCount.UserCount)
		goalUc = append(goalUc, goalVariationCount.UserCount)
		valueMeans = append(valueMeans, goalVariationCount.ValueSumPerUserMean)
		valueVars = append(valueVars, goalVariationCount.ValueSumPerUserVariance)

		goalResult.VariationResults = append(goalResult.VariationResults, vr)
		vrs[vid] = vr
		if vid == experiment.BaseVariationId {
			baseLineIdx = loopIdx
		}
		loopIdx++
	}
	// Skip the calculation if evaluation count is less than goal count.
	for i := 0; i < len(evalUc); i++ {
		if evalUc[i] < goalUc[i] {
			calculationExceptionCounter.WithLabelValues(evaluationCountLessThanGoalEvent).Inc()
			e.logger.Error("Evaluation count is less than goal count",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.String("variation_id", vids[i]),
					zap.Int64("evaluation_count", evalUc[i]),
					zap.Int64("goal_count", goalUc[i]),
					zap.Any("experiment", experiment),
				)...,
			)
			return goalResult, nil
		}
	}

	cvrResult, sampleErr := e.binomialModelSample(ctx, vids, goalUc, evalUc, baseLineIdx, experiment)
	if sampleErr != nil {
		calculationCounter.WithLabelValues(calculationFail).Inc()
		e.logger.Error("BinomialModelSample error",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(sampleErr),
				zap.Any("experiment", experiment),
				zap.Strings("variation_ids", vids),
				zap.Int64s("goal_user_counts", goalUc),
				zap.Int64s("eval_user_counts", evalUc),
			)...,
		)
		return nil, sampleErr
	}
	for vid, vr := range cvrResult {
		vrs[vid].CvrProb = copyDistributionSummary(vr.CvrProb)
		vrs[vid].CvrProbBest = copyDistributionSummary(vr.CvrProbBest)
		vrs[vid].CvrProbBeatBaseline = copyDistributionSummary(vr.CvrProbBeatBaseline)

		// Copy CvrSamples for expected loss calculation
		if len(vr.CvrSamples) > 0 {
			vrs[vid].CvrSamples = make([]float64, len(vr.CvrSamples))
			copy(vrs[vid].CvrSamples, vr.CvrSamples)
		}
	}
	// Skip the calculation if values are zero.
	for i := 0; i < len(vids); i++ {
		if goalUc[i] == 0 || valueMeans[i] == 0 || valueVars[i] == 0 {
			calculationExceptionCounter.WithLabelValues(valuesAreZero).Inc()
			// skip it if the value is zero
			return goalResult, nil
		}
	}
	// nil src uses the global RNG; tests inject a seeded source for determinism.
	valueResult := normalInverseGamma(nil, vids, valueMeans, valueVars, goalUc, baseLineIdx, 25000)
	for vid, vr := range valueResult {
		vrs[vid].GoalValueSumPerUserProb = copyDistributionSummary(vr.GoalValueSumPerUserProb)
		vrs[vid].GoalValueSumPerUserProbBest = copyDistributionSummary(vr.GoalValueSumPerUserProbBest)
		vrs[vid].GoalValueSumPerUserProbBeatBaseline = copyDistributionSummary(vr.GoalValueSumPerUserProbBeatBaseline)
	}
	calculationCounter.WithLabelValues(calculationSuccess).Inc()
	return goalResult, nil
}

func (e ExperimentCalculator) appendVariationResult(
	ctx context.Context,
	timestamp int64,
	goalResult *eventcounter.GoalResult,
	srcVrs []*eventcounter.VariationResult,
) {
	for i := 0; i < len(goalResult.VariationResults); i++ {
		variationResult := getVariationResult(srcVrs, goalResult.VariationResults[i].VariationId)
		if variationResult == nil {
			e.logger.Error("Variation result not found",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.String("variation_id", goalResult.VariationResults[i].VariationId),
				)...,
			)
			continue
		}
		goalResult.VariationResults[i].ExperimentCount = copyVariationCount(variationResult.ExperimentCount)
		goalResult.VariationResults[i].EvaluationCount = copyVariationCount(variationResult.EvaluationCount)

		goalResult.VariationResults[i].CvrProb = copyDistributionSummary(variationResult.CvrProb)
		goalResult.VariationResults[i].CvrProbBest = copyDistributionSummary(variationResult.CvrProbBest)
		goalResult.VariationResults[i].CvrProbBeatBaseline = copyDistributionSummary(variationResult.CvrProbBeatBaseline)

		// Copy raw CVR samples for expected loss calculation
		if len(variationResult.CvrSamples) > 0 {
			goalResult.VariationResults[i].CvrSamples = make([]float64, len(variationResult.CvrSamples))
			copy(goalResult.VariationResults[i].CvrSamples, variationResult.CvrSamples)
		}

		goalResult.VariationResults[i].GoalValueSumPerUserProb =
			copyDistributionSummary(variationResult.GoalValueSumPerUserProb)
		goalResult.VariationResults[i].GoalValueSumPerUserProbBest =
			copyDistributionSummary(variationResult.GoalValueSumPerUserProbBest)
		goalResult.VariationResults[i].GoalValueSumPerUserProbBeatBaseline =
			copyDistributionSummary(variationResult.GoalValueSumPerUserProbBeatBaseline)

		// Append to EvaluationUserCountTimeseries
		goalResult.VariationResults[i].EvaluationUserCountTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].EvaluationUserCountTimeseries,
			timestamp,
			float64(goalResult.VariationResults[i].EvaluationCount.UserCount),
		)

		// Append to EvaluationEventCountTimeseries
		goalResult.VariationResults[i].EvaluationEventCountTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].EvaluationEventCountTimeseries,
			timestamp,
			float64(goalResult.VariationResults[i].EvaluationCount.EventCount),
		)

		// Append to GoalUserCountTimeseries
		goalResult.VariationResults[i].GoalUserCountTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalUserCountTimeseries,
			timestamp,
			float64(goalResult.VariationResults[i].ExperimentCount.UserCount),
		)

		// Append to GoalEventCountTimeseries
		goalResult.VariationResults[i].GoalEventCountTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalEventCountTimeseries,
			timestamp,
			float64(goalResult.VariationResults[i].ExperimentCount.EventCount),
		)

		// Append to GoalValueSumTimeseries
		goalResult.VariationResults[i].GoalValueSumTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalValueSumTimeseries,
			timestamp,
			goalResult.VariationResults[i].ExperimentCount.ValueSum,
		)

		// Append to CvrMedianTimeseries
		goalResult.VariationResults[i].CvrMedianTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].CvrMedianTimeseries,
			timestamp,
			goalResult.VariationResults[i].CvrProb.Median,
		)

		// Append to CvrPercentile025Timeseries
		goalResult.VariationResults[i].CvrPercentile025Timeseries = appendToTimeseries(
			goalResult.VariationResults[i].CvrPercentile025Timeseries,
			timestamp,
			goalResult.VariationResults[i].CvrProb.Percentile025,
		)

		// Append to CvrPercentile975Timeseries
		goalResult.VariationResults[i].CvrPercentile975Timeseries = appendToTimeseries(
			goalResult.VariationResults[i].CvrPercentile975Timeseries,
			timestamp,
			goalResult.VariationResults[i].CvrProb.Percentile975,
		)

		// Calculate CVR
		cvr := 0.0
		if goalResult.VariationResults[i].EvaluationCount.UserCount != 0 {
			cvr = float64(goalResult.VariationResults[i].ExperimentCount.UserCount) /
				float64(goalResult.VariationResults[i].EvaluationCount.UserCount)
		}

		// Append to CvrTimeseries
		goalResult.VariationResults[i].CvrTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].CvrTimeseries,
			timestamp,
			cvr,
		)

		// Calculate valuePerUser
		valuePerUser := 0.0
		if goalResult.VariationResults[i].ExperimentCount.UserCount != 0 {
			valuePerUser = goalResult.VariationResults[i].ExperimentCount.ValueSum /
				float64(goalResult.VariationResults[i].ExperimentCount.UserCount)
		}

		// Append to GoalValueSumPerUserTimeseries
		goalResult.VariationResults[i].GoalValueSumPerUserTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalValueSumPerUserTimeseries,
			timestamp,
			valuePerUser,
		)

		// Append to GoalValueSumPerUserMedianTimeseries
		goalResult.VariationResults[i].GoalValueSumPerUserMedianTimeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalValueSumPerUserMedianTimeseries,
			timestamp,
			goalResult.VariationResults[i].GoalValueSumPerUserProb.Median,
		)

		// Append to GoalValueSumPerUserPercentile025Timeseries
		goalResult.VariationResults[i].GoalValueSumPerUserPercentile025Timeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalValueSumPerUserPercentile025Timeseries,
			timestamp,
			goalResult.VariationResults[i].GoalValueSumPerUserProb.Percentile025,
		)

		// Append to GoalValueSumPerUserPercentile975Timeseries
		goalResult.VariationResults[i].GoalValueSumPerUserPercentile975Timeseries = appendToTimeseries(
			goalResult.VariationResults[i].GoalValueSumPerUserPercentile975Timeseries,
			timestamp,
			goalResult.VariationResults[i].GoalValueSumPerUserProb.Percentile975,
		)
	}
}

// appendToTimeseries appends a new timestamp and value to the timeseries and increments total_counts
func appendToTimeseries(ts *eventcounter.Timeseries, timestamp int64, value float64) *eventcounter.Timeseries {
	// If timeseries doesn't exist, create a new one
	if ts == nil {
		return &eventcounter.Timeseries{
			Timestamps:  []int64{timestamp},
			Values:      []float64{value},
			Unit:        eventcounter.Timeseries_DAY,
			TotalCounts: 1,
		}
	}

	// Append the new timestamp and value
	ts.Timestamps = append(ts.Timestamps, timestamp)
	ts.Values = append(ts.Values, value)

	// Increment the total_counts
	ts.TotalCounts++
	return ts
}

func (e ExperimentCalculator) binomialModelSample(
	ctx context.Context,
	vids []string,
	goalUc, evalUc []int64,
	baseLineIdx int,
	experiment *experiment.Experiment,
) (map[string]*eventcounter.VariationResult, error) {
	// The index starts from 1 in PyStan.
	startTime := time.Now()
	baseLineIdx++
	samplesChan := make(chan dataframe.DataFrame)
	wg := sync.WaitGroup{}
	wg.Add(numOfChains)
	for i := 1; i <= numOfChains; i++ {
		go func(chain int) {
			defer wg.Done()
			req := stan.CreateFitReq{
				Chain: chain,
				Data: map[string]interface{}{
					"g": len(goalUc),
					"x": goalUc,
					"n": evalUc,
				},
				Function:   stan.HmcNUTSFunction,
				NumSamples: 21000,
				NumWarmup:  1000,
				RandomSeed: 1234,
			}
			fitResp, err := e.httpStan.CreateFit(ctx, e.stanModelID, req)
			if err != nil {
				e.logger.Error("Failed to create fit",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.String("modelId", e.stanModelID),
						zap.Error(err),
						zap.Any("experiment", experiment),
						zap.Strings("variation_ids", vids),
						zap.Int64s("goal_user_counts", goalUc),
						zap.Int64s("eval_user_counts", evalUc),
					)...,
				)
				return
			}
			fitId := fitResp[len("operations/"):]
			for {
				details, err := e.httpStan.GetOperationDetails(ctx, fitId)
				if err != nil {
					e.logger.Error("Failed to get operation details",
						log.FieldsFromIncomingContext(ctx).AddFields(
							zap.String("fitId", fitId),
							zap.Error(err),
							zap.Any("experiment", experiment),
							zap.Strings("variation_ids", vids),
							zap.Int64s("goal_user_counts", goalUc),
							zap.Int64s("eval_user_counts", evalUc),
						)...,
					)
					return
				}
				if details.Done {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			result, err := e.httpStan.GetFitResult(ctx, e.stanModelID, fitId)
			if err != nil {
				e.logger.Error("Failed to get fit result",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.String("fitId", fitId),
						zap.Error(err),
						zap.Any("experiment", experiment),
						zap.Strings("variation_ids", vids),
						zap.Int64s("goal_user_counts", goalUc),
						zap.Int64s("eval_user_counts", evalUc),
					)...,
				)
				return
			}
			fit := e.httpStan.ExtractFromFitResult(ctx, result)
			constrainedNames, _ := e.httpStan.StanParams(ctx, e.stanModelID, req.Data)
			samplesChan <- fit.Select(constrainedNames)
		}(i)
	}
	go func() {
		wg.Wait()
		close(samplesChan)
	}()

	samples := make([]dataframe.DataFrame, 0, numOfChains)
	for sample := range samplesChan {
		samples = append(samples, sample)
	}

	if len(samples) != numOfChains {
		e.logger.Error("Failed to get all samples",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Int("numOfChains", numOfChains),
				zap.Int("numOfSamples", len(samples)),
				zap.Any("experiment", experiment),
				zap.Strings("variation_ids", vids),
				zap.Int64s("goal_user_counts", goalUc),
				zap.Int64s("eval_user_counts", evalUc),
			)...,
		)
		return nil, errFailedToSample
	}

	variationResults := e.convertFitSamples(ctx, samples, vids, baseLineIdx)

	calculationHistogram.WithLabelValues(binomialModelSampleMethod).Observe(time.Since(startTime).Seconds())
	return variationResults, nil
}

// convertFitSamples extracts data from Stan model output and creates VariationResult objects
func (e ExperimentCalculator) convertFitSamples(
	ctx context.Context,
	samples []dataframe.DataFrame,
	vids []string,
	baseLineIdx int,
) map[string]*eventcounter.VariationResult {
	// 1) Merge all chains
	allSample := contactSamples(samples)

	// 2) Build parameter names using the correct Stan column pattern: "p.1", "p.2", etc.
	pNames := make([]string, len(vids))
	for i := range vids {
		pNames[i] = fmt.Sprintf("p.%d", i+1)
	}

	// Get all column names for checking
	colNames := allSample.Names()

	e.logger.Debug("Available columns in Stan samples",
		zap.Strings("columnNames", colNames),
		zap.Strings("expectedColumns", pNames),
	)

	// 3) Extract each p-column into a []float64
	draws := make(map[string][]float64, len(vids))
	for i, name := range pNames {
		// Check if the column exists in the dataframe
		colExists := false
		for _, colName := range colNames {
			if colName == name {
				colExists = true
				break
			}
		}

		if colExists {
			col := allSample.Col(name)
			draws[vids[i]] = col.Float() // Extract samples for this variation
		} else {
			// Log warning if column not found
			e.logger.Warn("Column not found in Stan samples",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.String("columnName", name),
					zap.String("variationId", vids[i]),
				)...,
			)
		}
	}

	// 4) Build your VariationResult map
	variationResults := make(map[string]*eventcounter.VariationResult, len(vids))
	for i, vid := range vids {
		idx := i + 1
		vr := &eventcounter.VariationResult{
			VariationId:         vid,
			CvrProb:             createCvrProb(allSample, samples, idx),
			CvrProbBest:         createCvrProbBest(allSample, samples, idx),
			CvrProbBeatBaseline: createCvrProbBeatBaseline(allSample, samples, baseLineIdx, idx),
		}

		// Add the raw CVR samples if available
		if samples, ok := draws[vid]; ok {
			vr.CvrSamples = samples
		}

		variationResults[vid] = vr
	}

	return variationResults
}

//-------------------------------------utility functions----------------------------------------------

func listEndAt(startAt, endAt, now int64) []int64 {
	var timestamps []int64
	if endAt >= now {
		endAt = now
	}
	for ts := startAt + day; ts < endAt; ts += day {
		timestamps = append(timestamps, ts)
	}
	timestamps = append(timestamps, endAt)
	return timestamps
}

func getVariationResult(vcs []*eventcounter.VariationResult, id string) *eventcounter.VariationResult {
	for _, vc := range vcs {
		if vc.VariationId == id {
			return vc
		}
	}
	return nil
}

func copyVariationCount(from *eventcounter.VariationCount) *eventcounter.VariationCount {
	return &eventcounter.VariationCount{
		VariationId:             from.VariationId,
		UserCount:               from.UserCount,
		EventCount:              from.EventCount,
		ValueSum:                from.ValueSum,
		CreatedAt:               from.CreatedAt,
		VariationValue:          from.VariationValue,
		ValueSumPerUserMean:     from.ValueSumPerUserMean,
		ValueSumPerUserVariance: from.ValueSumPerUserVariance,
	}

}

func copyDistributionSummary(from *eventcounter.DistributionSummary) *eventcounter.DistributionSummary {
	if from == nil {
		return &eventcounter.DistributionSummary{}
	}
	e := &eventcounter.DistributionSummary{
		Mean:          from.Mean,
		Sd:            from.Sd,
		Rhat:          from.Rhat,
		Median:        from.Median,
		Percentile025: from.Percentile025,
		Percentile975: from.Percentile975,
	}
	if from.Histogram != nil {
		hist := make([]int64, 0, len(from.Histogram.Hist))
		bins := make([]float64, 0, len(from.Histogram.Bins))
		copy(hist, from.Histogram.Hist)
		copy(bins, from.Histogram.Bins)
		e.Histogram = &eventcounter.Histogram{
			Hist: hist,
			Bins: bins,
		}
	}
	return e
}

func contactSamples(samples []dataframe.DataFrame) dataframe.DataFrame {
	var df dataframe.DataFrame
	for _, sample := range samples {
		df = df.Concat(sample)
	}
	return df
}

// calculateSummary sets the Summary field of the GoalResult, including the
// metric-aware best-variation lists and the sequential safe-to-stop flags.
//
// baselineVariationID identifies the control arm so it is excluded from the
// safe-to-stop check (the baseline's BF is 1 by construction).
func (e ExperimentCalculator) calculateSummary(
	ctx context.Context,
	goalResult *eventcounter.GoalResult,
	baselineVariationID string,
) {
	if len(goalResult.VariationResults) == 0 {
		return
	}

	// Build a best-variations list per metric so the confidence banner can stay
	// metric-aware: CVR drives the conversion-rate chart, value-per-user drives
	// the value charts (Value/User and Value/Total).
	cvrBestVariations := pickBestVariations(
		goalResult.VariationResults,
		func(vr *eventcounter.VariationResult) *eventcounter.DistributionSummary {
			return vr.CvrProbBeatBaseline
		},
	)
	valueBestVariations := pickBestVariations(
		goalResult.VariationResults,
		func(vr *eventcounter.VariationResult) *eventcounter.DistributionSummary {
			return vr.GoalValueSumPerUserProbBeatBaseline
		},
	)

	// Calculate total goal user count by summing across all variations
	var totalGoalUserCount int64
	for _, vr := range goalResult.VariationResults {
		if vr.ExperimentCount != nil {
			totalGoalUserCount += vr.ExperimentCount.UserCount
		}
	}

	// Derive the sequential always-valid stopping signals from the BFs
	// computed by fillSequentialBayesFactors. A true flag means the
	// sequential evidence criterion has been met for that metric — the
	// result is robust to peeking. A false flag means more data are needed;
	// it does NOT mean the experiment is inconclusive.
	cvrSafeToStop := computeSafeToStop(
		goalResult.VariationResults,
		func(vr *eventcounter.VariationResult) float64 { return vr.CvrSequentialBayesFactor },
		baselineVariationID,
		DefaultSequentialBFThreshold,
	)
	valueSafeToStop := computeSafeToStop(
		goalResult.VariationResults,
		func(vr *eventcounter.VariationResult) float64 { return vr.ValueSequentialBayesFactor },
		baselineVariationID,
		DefaultSequentialBFThreshold,
	)

	// Set the summary values
	goalResult.Summary.BestVariations = cvrBestVariations
	goalResult.Summary.BestVariationsValue = valueBestVariations
	goalResult.Summary.GoalUserCount = totalGoalUserCount
	goalResult.Summary.CvrSafeToStop = cvrSafeToStop
	goalResult.Summary.ValueSafeToStop = valueSafeToStop
}

// pickBestVariations returns the variations whose probability-to-beat-baseline
// (selected by probFn) exceeds 95%, marking the single highest-probability one
// as the best. The per-metric probFn lets the same selection logic serve both
// the CVR and value-per-user posteriors.
func pickBestVariations(
	variationResults []*eventcounter.VariationResult,
	probFn func(*eventcounter.VariationResult) *eventcounter.DistributionSummary,
) []*eventcounter.Summary_Variation {
	var bestVariations []*eventcounter.Summary_Variation
	var maxProbability float64
	var maxProbabilityVariationID string

	for _, vr := range variationResults {
		prob := probFn(vr)
		if prob != nil && prob.Mean > 0.95 {
			probability := prob.Mean
			bestVar := &eventcounter.Summary_Variation{
				Id:          vr.VariationId,
				Probability: probability,
				IsBest:      false,
			}

			if probability > maxProbability {
				maxProbability = probability
				maxProbabilityVariationID = vr.VariationId
			}

			bestVariations = append(bestVariations, bestVar)
		}
	}

	for _, bestVar := range bestVariations {
		if bestVar.Id == maxProbabilityVariationID {
			bestVar.IsBest = true
		}
	}

	return bestVariations
}

// calculateExpectedLoss computes the posterior expected loss (regret) for each variation
// using a Monte Carlo approach over raw CVR samples (vr.CvrSamples).
func (e ExperimentCalculator) calculateExpectedLoss(variationResults []*eventcounter.VariationResult) {
	if len(variationResults) == 0 {
		return
	}

	// 1) Ensure every variation has CVR samples
	for _, vr := range variationResults {
		if len(vr.CvrSamples) == 0 {
			e.logger.Warn("No CVR samples available for expected loss calculation",
				zap.String("variationId", vr.VariationId),
			)
			return
		}
	}

	// 2) Enforce equal sample counts across all variations
	numDraws := len(variationResults[0].CvrSamples)
	for _, vr := range variationResults {
		if len(vr.CvrSamples) != numDraws {
			e.logger.Error("Inconsistent CVR sample lengths",
				zap.String("variationId", vr.VariationId),
				zap.Int("expectedDraws", numDraws),
				zap.Int("actualDraws", len(vr.CvrSamples)),
			)
			return
		}
	}

	// 3) Monte Carlo accumulation of regret
	regretSum := make(map[string]float64, len(variationResults))
	for t := 0; t < numDraws; t++ {
		// find best CVR in this draw
		best := variationResults[0].CvrSamples[t]
		for _, vr := range variationResults[1:] {
			if s := vr.CvrSamples[t]; s > best {
				best = s
			}
		}
		// accumulate (best - this) for each variation
		for _, vr := range variationResults {
			regretSum[vr.VariationId] += best - vr.CvrSamples[t]
		}
	}

	// 4) Average and assign expected loss (×100 to match percent scale)
	for _, vr := range variationResults {
		avgRegret := regretSum[vr.VariationId] / float64(numDraws)
		vr.ExpectedLoss = avgRegret * 100
	}

	e.logger.Debug("Calculated expected loss using Monte Carlo",
		zap.Int("numVariations", len(variationResults)),
		zap.Int("numDraws", numDraws),
	)
}
