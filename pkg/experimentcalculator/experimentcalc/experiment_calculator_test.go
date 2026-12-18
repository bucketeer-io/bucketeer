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
	"errors"
	"math"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	envclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client/mock"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/stan"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2/mock"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	metricsmock "github.com/bucketeer-io/bucketeer/v2/pkg/metrics/mock"
	"github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	jpLocation = time.FixedZone("Asia/Tokyo", 9*60*60)
)

const (
	stanModelID = "y3qsnd7m"
)

func creatExperimentCalculator(mockController *gomock.Controller) *ExperimentCalculator {
	registerer := metricsmock.NewMockRegisterer(mockController)
	registerer.EXPECT().MustRegister(gomock.Any()).Return().AnyTimes() // Allow any number of calls for metrics registration
	return NewExperimentCalculator(
		stan.NewStan("localhost", "8080", registerer, zap.NewNop()),
		stanModelID,
		envclient.NewMockClient(mockController),
		ecclient.NewMockClient(mockController),
		experimentclient.NewMockClient(mockController),
		featureclient.NewMockClient(mockController),
		storagemock.NewMockExperimentResultStorage(mockController),
		registerer,
		jpLocation,
		zap.NewNop(),
	)
}

func TestExperimentCalculatorBinomialModelSample(t *testing.T) {
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	experimentCalculator := creatExperimentCalculator(mockController)
	experiment := &experimentproto.Experiment{
		BaseVariationId: "vid1",
		Variations: []*featureproto.Variation{
			{
				Id: "vid1",
			},
			{
				Id: "vid2",
			},
		},
	}
	assert.NotNil(t, experimentCalculator, "ExperimentCalculator should not be nil")
	ctx := context.TODO()
	vrs, err := experimentCalculator.binomialModelSample(
		ctx,
		[]string{"vid1", "vid2"},
		[]int64{38, 51},
		[]int64{101, 99},
		0,
		experiment,
	)

	assert.NoError(t, err, "BinomialModelSample should not be error")

	assert.GreaterOrEqual(t, vrs["vid1"].CvrProb.Mean, 0.37)
	assert.LessOrEqual(t, vrs["vid1"].CvrProb.Mean, 0.38)
	assert.GreaterOrEqual(t, vrs["vid1"].CvrProb.Sd, 0.045)
	assert.LessOrEqual(t, vrs["vid1"].CvrProb.Sd, 0.05)
	assert.GreaterOrEqual(t, vrs["vid1"].CvrProb.Rhat, 0.9)
	assert.LessOrEqual(t, vrs["vid1"].CvrProb.Rhat, 1.1)
	assert.Equal(t, len(vrs["vid1"].CvrProb.Histogram.Hist), 100)
	assert.Equal(t, len(vrs["vid1"].CvrProb.Histogram.Bins), 101)
	assert.GreaterOrEqual(t, vrs["vid1"].CvrProbBest.Mean, 0.023)
	assert.LessOrEqual(t, vrs["vid1"].CvrProbBest.Mean, 0.026)
	assert.GreaterOrEqual(t, vrs["vid1"].CvrProbBest.Sd, 0.15)
	assert.LessOrEqual(t, vrs["vid1"].CvrProbBest.Sd, 0.16)
	assert.GreaterOrEqual(t, vrs["vid1"].CvrProbBest.Rhat, 0.9)
	assert.LessOrEqual(t, vrs["vid1"].CvrProbBest.Rhat, 1.1)
	assert.Equal(t, vrs["vid1"].CvrProbBeatBaseline.Mean, 0.0)
	assert.Equal(t, vrs["vid1"].CvrProbBeatBaseline.Sd, 0.0)
	assert.Equal(t, vrs["vid1"].CvrProbBeatBaseline.Rhat, 0.0)

	assert.GreaterOrEqual(t, vrs["vid2"].CvrProb.Mean, 0.49)
	assert.LessOrEqual(t, vrs["vid2"].CvrProb.Mean, 0.52)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProb.Sd, 0.045)
	assert.LessOrEqual(t, vrs["vid2"].CvrProb.Sd, 0.05)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProb.Rhat, 0.9)
	assert.LessOrEqual(t, vrs["vid2"].CvrProb.Rhat, 1.1)
	assert.Equal(t, len(vrs["vid2"].CvrProb.Histogram.Hist), 100)
	assert.Equal(t, len(vrs["vid2"].CvrProb.Histogram.Bins), 101)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBest.Mean, 0.97)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBest.Mean, 0.98)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBest.Sd, 0.15)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBest.Sd, 0.16)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBest.Rhat, 0.9)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBest.Rhat, 1.1)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Mean, 0.97)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Mean, 0.98)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Sd, 0.15)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Sd, 0.16)
	assert.GreaterOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Rhat, 0.9)
	assert.LessOrEqual(t, vrs["vid2"].CvrProbBeatBaseline.Rhat, 1.1)

}

func TestListEndAt(t *testing.T) {
	type args struct {
		startAt int64
		endAt   int64
		now     int64
	}
	tests := []struct {
		name string
		args args
		want []int64
	}{
		{
			name: "3 days 18 hours",
			args: args{
				startAt: 1614848400, // 2021-03-04 09:00:00Z
				endAt:   1615086000, // 2021-03-07 03:00:00Z
				now:     32508810000,
			},
			want: []int64{1614934800, 1615021200, 1615086000},
		},
		{
			name: "now is earlier than end_at",
			args: args{
				startAt: 1614848400, // 2021-03-04 09:00:00Z
				endAt:   1615086000, // 2021-03-07 03:00:00Z
				now:     1614967200, // 2021-03-06 03:00:00Z
			},
			want: []int64{1614934800, 1614967200},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, listEndAt(tt.args.startAt, tt.args.endAt, tt.args.now),
				"listEndAt(%v, %v, %v)", tt.args.startAt, tt.args.endAt, tt.args.now)
		})
	}
}

// TestCalculateExpectedLoss tests the calculateExpectedLoss function with various scenarios
func TestCalculateExpectedLoss(t *testing.T) {
	logger := zap.NewNop()

	tests := []struct {
		name           string
		variations     []*eventcounter.VariationResult
		expectModified bool               // whether we expect the variations to be modified
		expected       map[string]float64 // expected expectedLoss values by variation ID
	}{
		{
			name: "basic expected loss calculation",
			variations: []*eventcounter.VariationResult{
				{
					VariationId: "var1",
					CvrSamples:  []float64{0.1, 0.2, 0.3},
				},
				{
					VariationId: "var2",
					CvrSamples:  []float64{0.2, 0.1, 0.4},
				},
			},
			expectModified: true,
			expected: map[string]float64{
				"var1": ((0.2 - 0.1) + (0.2 - 0.2) + (0.4 - 0.3)) * 100 / 3, // (0.1 + 0 + 0.1) * 100 / 3 = 6.67
				"var2": ((0.2 - 0.2) + (0.2 - 0.1) + (0.4 - 0.4)) * 100 / 3, // (0 + 0.1 + 0) * 100 / 3 = 3.33
			},
		},
		{
			name: "three variations with ties",
			variations: []*eventcounter.VariationResult{
				{
					VariationId: "var1",
					CvrSamples:  []float64{0.5, 0.5, 0.5},
				},
				{
					VariationId: "var2",
					CvrSamples:  []float64{0.5, 0.6, 0.4},
				},
				{
					VariationId: "var3",
					CvrSamples:  []float64{0.4, 0.4, 0.6},
				},
			},
			expectModified: true,
			expected: map[string]float64{
				"var1": ((0.5 - 0.5) + (0.6 - 0.5) + (0.6 - 0.5)) * 100 / 3, // (0 + 0.1 + 0.1) * 100 / 3 = 6.67
				"var2": ((0.5 - 0.5) + (0.6 - 0.6) + (0.6 - 0.4)) * 100 / 3, // (0 + 0 + 0.2) * 100 / 3 = 6.67
				"var3": ((0.5 - 0.4) + (0.6 - 0.4) + (0.6 - 0.6)) * 100 / 3, // (0.1 + 0.2 + 0) * 100 / 3 = 10.0
			},
		},
		{
			name: "single variation",
			variations: []*eventcounter.VariationResult{
				{VariationId: "solo", CvrSamples: []float64{0.1, 0.4, 0.3}},
			},
			expectModified: true, // we do run through the code and set ExpectedLoss to 0
			expected: map[string]float64{
				"solo": 0.0,
			},
		},
		{
			name:           "empty variations array",
			variations:     []*eventcounter.VariationResult{},
			expectModified: false,
			expected:       map[string]float64{},
		},
		{
			name: "inconsistent sample lengths",
			variations: []*eventcounter.VariationResult{
				{
					VariationId: "var1",
					CvrSamples:  []float64{0.1, 0.2, 0.3},
				},
				{
					VariationId: "var2",
					CvrSamples:  []float64{0.2, 0.1}, // Missing a sample
				},
			},
			expectModified: false,
			expected: map[string]float64{
				"var1": 0.0,
				"var2": 0.0,
			},
		},
		{
			name: "variation with no samples",
			variations: []*eventcounter.VariationResult{
				{
					VariationId: "var1",
					CvrSamples:  []float64{0.1, 0.2, 0.3},
				},
				{
					VariationId: "var2",
					CvrSamples:  []float64{}, // Empty samples
				},
			},
			expectModified: false,
			expected: map[string]float64{
				"var1": 0.0,
				"var2": 0.0,
			},
		},
	}

	// Helper function to capture initial expectedLoss values before calculation
	saveInitialValues := func(variations []*eventcounter.VariationResult) map[string]float64 {
		result := make(map[string]float64)
		for _, v := range variations {
			result[v.VariationId] = v.ExpectedLoss
		}
		return result
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create calculator with test logger
			calculator := ExperimentCalculator{
				logger: logger,
			}

			// Save initial values
			initialValues := saveInitialValues(tt.variations)

			// Run the calculation
			calculator.calculateExpectedLoss(tt.variations)

			// Check expected modifications
			for _, variation := range tt.variations {
				if tt.expectModified {
					// For cases where we expect modification, check against calculated values
					expected := tt.expected[variation.VariationId]
					assert.InDelta(t, expected, variation.ExpectedLoss, 0.01,
						"Expected loss for %s should be %f, got %f",
						variation.VariationId, expected, variation.ExpectedLoss)
				} else {
					// For cases where we don't expect modification, values should be unchanged
					assert.Equal(t, initialValues[variation.VariationId], variation.ExpectedLoss,
						"Expected loss should not change for %s", variation.VariationId)
				}
			}
		})
	}
}

// TestExpectedLossWithBinomialModelSamples tests the expected loss calculation with real CVR samples from binomialModelSample
func TestExpectedLossWithBinomialModelSamples(t *testing.T) {
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	experimentCalculator := creatExperimentCalculator(mockController)
	experiment := &experimentproto.Experiment{
		BaseVariationId: "vid1",
		Variations: []*featureproto.Variation{
			{
				Id: "vid1",
			},
			{
				Id: "vid2",
			},
		},
	}
	ctx := context.TODO()

	// Get variation results with CVR samples from binomialModelSample
	vrs, err := experimentCalculator.binomialModelSample(
		ctx,
		[]string{"vid1", "vid2"},
		[]int64{38, 51},
		[]int64{101, 99},
		0,
		experiment,
	)
	assert.NoError(t, err, "BinomialModelSample should not return an error")

	// Convert map to slice for calculateExpectedLoss
	variationResults := []*eventcounter.VariationResult{
		vrs["vid1"],
		vrs["vid2"],
	}

	// Ensure we have CVR samples before calculation
	assert.True(t, len(variationResults[0].CvrSamples) > 0, "vid1 should have CVR samples")
	assert.True(t, len(variationResults[1].CvrSamples) > 0, "vid2 should have CVR samples")

	// Calculate expected loss
	experimentCalculator.calculateExpectedLoss(variationResults)

	// Verify expected loss calculation
	// Since vid2 has higher conversion rate (around 0.5) than vid1 (around 0.37),
	// the expected loss for vid1 should be higher and vid2 should be lower
	assert.Greater(t, variationResults[0].ExpectedLoss, variationResults[1].ExpectedLoss,
		"Expected loss for vid1 should be greater than vid2")

	// Expected loss for vid1 should be positive (around 10-13%)
	assert.Greater(t, variationResults[0].ExpectedLoss, 0.0,
		"Expected loss for vid1 should be positive")

	// Expected loss for vid2 (best variation) should be close to 0
	assert.InDelta(t, 0.0, variationResults[1].ExpectedLoss, 1.0,
		"Expected loss for vid2 should be close to 0")

	// Log the actual values for reference
	t.Logf("vid1 expected loss: %.2f%%", variationResults[0].ExpectedLoss)
	t.Logf("vid2 expected loss: %.2f%%", variationResults[1].ExpectedLoss)
}

// TestBuildGetFeatureRequestForSRM verifies that the GetFeature request used
// to fetch the feature definition for the SRM check only pins FeatureVersion
// when the experiment carries an explicit positive version. Sending an
// explicit wrapperspb.Int32(0) on a legacy/unset experiment would force a
// lookup for "version 0", which does not exist, NotFound the request, and
// needlessly degrade the SRM result to SKIPPED.
func TestBuildGetFeatureRequestForSRM(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		experiment         *experimentproto.Experiment
		wantFeatureVersion *int32 // nil → request must omit FeatureVersion
	}{
		{
			name: "explicit positive version is forwarded as a wrapped value",
			experiment: &experimentproto.Experiment{
				FeatureId:      "feature-1",
				FeatureVersion: 3,
			},
			wantFeatureVersion: int32Ptr(3),
		},
		{
			name: "zero version is treated as unset (request omits FeatureVersion → fetch current)",
			experiment: &experimentproto.Experiment{
				FeatureId:      "feature-1",
				FeatureVersion: 0,
			},
			wantFeatureVersion: nil,
		},
		{
			name: "negative version (defensive: should never happen, but must not be forwarded)",
			experiment: &experimentproto.Experiment{
				FeatureId:      "feature-1",
				FeatureVersion: -1,
			},
			wantFeatureVersion: nil,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := buildGetFeatureRequestForSRM("env-1", tt.experiment)
			assert.Equal(t, "feature-1", req.Id)
			assert.Equal(t, "env-1", req.EnvironmentId)
			if tt.wantFeatureVersion == nil {
				assert.Nil(t, req.FeatureVersion,
					"FeatureVersion must be nil when experiment version is non-positive, "+
						"otherwise we force a lookup for an explicit version that doesn't exist")
				return
			}
			if assert.NotNil(t, req.FeatureVersion) {
				assert.Equal(t, *tt.wantFeatureVersion, req.FeatureVersion.Value)
			}
		})
	}
}

func int32Ptr(v int32) *int32 { return &v }

// TestComputeExperimentSRM_NoGoalResults_ReturnsSkippedWithReason covers the
// early-return path in computeExperimentSRM when the calculator hands it an
// empty []*GoalResult (e.g. every goal produced an empty per-variation list,
// or the calculator hit one of the early-skip branches in calcGoalResult for
// every goal). The SRM result must still be non-nil with a stable, exact
// skip_reason — the dashboard renders this string verbatim, so it's
// effectively part of the API contract and any change should be a deliberate
// test update.
func TestComputeExperimentSRM_NoGoalResults_ReturnsSkippedWithReason(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	calc := creatExperimentCalculator(mockController)
	// No EXPECT on the feature client — the empty-goalResults branch must
	// short-circuit before calling it.
	exp := &experimentproto.Experiment{Id: "exp-1", FeatureId: "feature-1", FeatureVersion: 3}

	res := calc.computeExperimentSRM(context.Background(), "env-1", exp, nil)

	if assert.NotNil(t, res) {
		assert.Equal(t, eventcounter.SrmResult_SKIPPED, res.Status)
		assert.Equal(t,
			"no goal results available to derive observed traffic split",
			res.SkipReason,
			"skip_reason for the empty-goalResults early-return must be a "+
				"stable, exact string — the UI renders it verbatim")
		assert.InDelta(t, DefaultSRMThreshold, res.Threshold, 1e-9)
		assert.Empty(t, res.Variations,
			"no goal results → no per-variation breakdown to surface")
	}
}

// TestComputeExperimentSRM_FeatureFetchFailure_DoesNotLeakError verifies that
// when the feature client returns an error (network, NotFound, auth, etc.),
// the SRM result returned to the API does NOT echo the raw error string. The
// underlying error can carry internal backend details (gRPC status metadata,
// internal error chains, stack hints) that we must not expose to external API
// consumers; the detailed error is logged at Warn level instead.
func TestComputeExperimentSRM_FeatureFetchFailure_DoesNotLeakError(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	registerer := metricsmock.NewMockRegisterer(mockController)
	registerer.EXPECT().MustRegister(gomock.Any()).Return().AnyTimes()

	mockFeatureClient := featureclient.NewMockClient(mockController)
	// Sensitive-looking internal error string we must not echo back.
	internalErr := status.Error(codes.Internal,
		"internal: backend db connection refused (host=db-internal-01:3306, user=admin)")
	mockFeatureClient.EXPECT().
		GetFeature(gomock.Any(), gomock.Any()).
		Return(nil, internalErr).
		Times(1)

	calc := NewExperimentCalculator(
		stan.NewStan("localhost", "8080", registerer, zap.NewNop()),
		stanModelID,
		envclient.NewMockClient(mockController),
		ecclient.NewMockClient(mockController),
		experimentclient.NewMockClient(mockController),
		mockFeatureClient,
		storagemock.NewMockExperimentResultStorage(mockController),
		registerer,
		jpLocation,
		zap.NewNop(),
	)

	// Minimum-viable experiment + a single goal result so the path reaches
	// the feature fetch (computeExperimentSRM early-returns when goalResults
	// is empty before calling the feature client).
	exp := &experimentproto.Experiment{
		Id:             "exp-1",
		FeatureId:      "feature-1",
		FeatureVersion: 3,
	}
	goalResults := []*eventcounter.GoalResult{{
		VariationResults: []*eventcounter.VariationResult{
			{VariationId: "vid1", EvaluationCount: &eventcounter.VariationCount{UserCount: 5000}},
			{VariationId: "vid2", EvaluationCount: &eventcounter.VariationCount{UserCount: 5000}},
		},
	}}

	res := calc.computeExperimentSRM(context.Background(), "env-1", exp, goalResults)

	if assert.NotNil(t, res) {
		assert.Equal(t, eventcounter.SrmResult_SKIPPED, res.Status)
		assert.Equal(t, "could not fetch feature definition", res.SkipReason,
			"skip_reason must be a fixed generic string — the raw gRPC error "+
				"can carry internal backend detail and must not be exposed via the API")
		// Defense-in-depth: explicitly assert that none of the sensitive
		// substrings from the internal error leaked into the API field.
		for _, leak := range []string{"db-internal-01", "admin", "connection refused", "Internal"} {
			assert.False(t,
				strings.Contains(res.SkipReason, leak),
				"skip_reason must not leak internal error substring %q (got %q)",
				leak, res.SkipReason)
		}
		assert.InDelta(t, DefaultSRMThreshold, res.Threshold, 1e-9)
	}
}

func TestPickBestVariations(t *testing.T) {
	t.Parallel()

	// CVR favors vid2; value-per-user favors vid1. Asserting both lists
	// independently confirms the banner can stay metric-aware.
	variationResults := []*eventcounter.VariationResult{
		{
			VariationId:                         "vid1",
			CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.90},
			GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.99},
		},
		{
			VariationId:                         "vid2",
			CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.97},
			GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.50},
		},
		{
			// nil summaries must be skipped, not panic.
			VariationId: "vid3",
		},
	}

	cvrBest := pickBestVariations(variationResults, func(vr *eventcounter.VariationResult) *eventcounter.DistributionSummary {
		return vr.CvrProbBeatBaseline
	})
	if assert.Len(t, cvrBest, 1) {
		assert.Equal(t, "vid2", cvrBest[0].Id)
		assert.True(t, cvrBest[0].IsBest)
		assert.InDelta(t, 0.97, cvrBest[0].Probability, 1e-9)
	}

	valueBest := pickBestVariations(variationResults, func(vr *eventcounter.VariationResult) *eventcounter.DistributionSummary {
		return vr.GoalValueSumPerUserProbBeatBaseline
	})
	if assert.Len(t, valueBest, 1) {
		assert.Equal(t, "vid1", valueBest[0].Id)
		assert.True(t, valueBest[0].IsBest)
		assert.InDelta(t, 0.99, valueBest[0].Probability, 1e-9)
	}
}

func TestPickBestVariations_NoneAboveThreshold(t *testing.T) {
	t.Parallel()

	variationResults := []*eventcounter.VariationResult{
		{VariationId: "vid1", CvrProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.80}},
		{VariationId: "vid2", CvrProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.95}},
	}

	best := pickBestVariations(variationResults, func(vr *eventcounter.VariationResult) *eventcounter.DistributionSummary {
		return vr.CvrProbBeatBaseline
	})
	assert.Empty(t, best, "0.95 is not strictly greater than the 0.95 threshold")
}

// TestCalculateSummary_SafeToStopFlags verifies that calculateSummary correctly
// derives CvrSafeToStop and ValueSafeToStop from the BFs already populated by
// fillSequentialBayesFactors, and that the baseline is excluded.
func TestCalculateSummary_SafeToStopFlags(t *testing.T) {
	t.Parallel()
	logger := zap.NewNop()
	calc := ExperimentCalculator{logger: logger}

	t.Run("safe_to_stop_true_when_treatment_bf_above_threshold", func(t *testing.T) {
		t.Parallel()
		goalResult := &eventcounter.GoalResult{
			Summary: &eventcounter.Summary{},
			VariationResults: []*eventcounter.VariationResult{
				{
					VariationId:                         "baseline",
					CvrSequentialBayesFactor:            1.0,
					ValueSequentialBayesFactor:          1.0,
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.0},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.0},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
				{
					VariationId:                         "treatment",
					CvrSequentialBayesFactor:            25.0,  // above threshold
					ValueSequentialBayesFactor:          100.0, // above threshold
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.98},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.99},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
			},
		}
		calc.calculateSummary(context.Background(), goalResult, "baseline")

		assert.True(t, goalResult.Summary.CvrSafeToStop,
			"CvrSafeToStop must be true when treatment CVR BF >= threshold")
		assert.True(t, goalResult.Summary.ValueSafeToStop,
			"ValueSafeToStop must be true when treatment value BF >= threshold")
	})

	t.Run("safe_to_stop_false_when_bf_below_threshold", func(t *testing.T) {
		t.Parallel()
		goalResult := &eventcounter.GoalResult{
			Summary: &eventcounter.Summary{},
			VariationResults: []*eventcounter.VariationResult{
				{
					VariationId:                         "baseline",
					CvrSequentialBayesFactor:            1.0,
					ValueSequentialBayesFactor:          1.0,
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.0},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.0},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
				{
					VariationId:                         "treatment",
					CvrSequentialBayesFactor:            3.0, // below threshold
					ValueSequentialBayesFactor:          5.0, // below threshold
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.90},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.85},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
			},
		}
		calc.calculateSummary(context.Background(), goalResult, "baseline")

		assert.False(t, goalResult.Summary.CvrSafeToStop,
			"CvrSafeToStop must be false when all treatment CVR BFs < threshold")
		assert.False(t, goalResult.Summary.ValueSafeToStop,
			"ValueSafeToStop must be false when all treatment value BFs < threshold")
	})

	t.Run("baseline_bf_never_triggers_safe_to_stop", func(t *testing.T) {
		t.Parallel()
		// Even with an artificially high baseline BF, safe-to-stop must be false
		// because the baseline is excluded from the check.
		goalResult := &eventcounter.GoalResult{
			Summary: &eventcounter.Summary{},
			VariationResults: []*eventcounter.VariationResult{
				{
					VariationId:                         "baseline",
					CvrSequentialBayesFactor:            9999.0, // must be ignored
					ValueSequentialBayesFactor:          9999.0,
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.0},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.0},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
			},
		}
		calc.calculateSummary(context.Background(), goalResult, "baseline")

		assert.False(t, goalResult.Summary.CvrSafeToStop,
			"baseline-only result must have CvrSafeToStop=false")
		assert.False(t, goalResult.Summary.ValueSafeToStop,
			"baseline-only result must have ValueSafeToStop=false")
	})

	t.Run("safe_to_stop_false_when_prob_high_but_bf_below_threshold", func(t *testing.T) {
		t.Parallel()
		// This sub-test exercises the dual-signal UX intent: ProbBeatBaseline can
		// be high (e.g. 0.97) while safe_to_stop is false (BF < 20) — the banner
		// should show "trending, continue monitoring" in that state. Conversely,
		// when BF >= 20 the banner shows "safe to decide".
		goalResult := &eventcounter.GoalResult{
			Summary: &eventcounter.Summary{},
			VariationResults: []*eventcounter.VariationResult{
				{
					VariationId:                         "baseline",
					CvrSequentialBayesFactor:            1.0,
					ValueSequentialBayesFactor:          1.0,
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.0},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.0},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
				{
					VariationId:                         "treatment",
					CvrSequentialBayesFactor:            12.0, // high prob, but BF < 20
					ValueSequentialBayesFactor:          1.5,
					CvrProbBeatBaseline:                 &eventcounter.DistributionSummary{Mean: 0.97},
					GoalValueSumPerUserProbBeatBaseline: &eventcounter.DistributionSummary{Mean: 0.60},
					ExperimentCount:                     &eventcounter.VariationCount{},
				},
			},
		}
		calc.calculateSummary(context.Background(), goalResult, "baseline")

		// Prob is high enough for BestVariations but BF is below threshold.
		assert.Len(t, goalResult.Summary.BestVariations, 1,
			"treatment with prob>0.95 should appear in BestVariations")
		assert.False(t, goalResult.Summary.CvrSafeToStop,
			"CVR BF=12 < 20: safe_to_stop must be false even though prob=0.97")
	})
}

func TestRunDoesNotWriteResultWhenSamplingFails(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	registerer := metricsmock.NewMockRegisterer(mockController)
	registerer.EXPECT().MustRegister(gomock.Any()).Return().AnyTimes()

	// A closed server makes every httpstan call fail, like an httpstan restart.
	srv := httptest.NewServer(nil)
	host, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	assert.NoError(t, err)
	srv.Close()

	ecClient := ecclient.NewMockClient(mockController)
	ecClient.EXPECT().GetExperimentEvaluationCount(gomock.Any(), gomock.Any()).Return(
		&eventcounter.GetExperimentEvaluationCountResponse{
			VariationCounts: []*eventcounter.VariationCount{
				{VariationId: "vid1", UserCount: 100},
				{VariationId: "vid2", UserCount: 100},
			},
		}, nil).AnyTimes()
	ecClient.EXPECT().GetExperimentGoalCount(gomock.Any(), gomock.Any()).Return(
		&eventcounter.GetExperimentGoalCountResponse{
			VariationCounts: []*eventcounter.VariationCount{
				{VariationId: "vid1", UserCount: 10},
				{VariationId: "vid2", UserCount: 20},
			},
		}, nil).AnyTimes()
	storage := storagemock.NewMockExperimentResultStorage(mockController)
	storage.EXPECT().UpdateExperimentResult(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

	calc := NewExperimentCalculator(
		stan.NewStan(host, port, registerer, zap.NewNop()),
		stanModelID,
		envclient.NewMockClient(mockController),
		ecClient,
		experimentclient.NewMockClient(mockController),
		featureclient.NewMockClient(mockController),
		storage,
		registerer,
		jpLocation,
		zap.NewNop(),
	)
	now := time.Now().Unix()
	err = calc.Run(context.Background(), &domain.ExperimentCalculatorReq{
		EnvironmentId: "env-1",
		Experiment: &experimentproto.Experiment{
			Id:              "exp-1",
			FeatureId:       "feature-1",
			FeatureVersion:  1,
			GoalIds:         []string{"goal-1"},
			BaseVariationId: "vid1",
			Variations: []*featureproto.Variation{
				{Id: "vid1"},
				{Id: "vid2"},
			},
			StartAt: now - 3600,
			StopAt:  now + 3600,
		},
	})
	assert.ErrorIs(t, err, errFailedToSample)
}

func TestRunStoresEachIterationResult(t *testing.T) {
	t.Parallel()
	errStorage := errors.New("storage error")
	now := time.Now().Unix()
	exp := &experimentproto.Experiment{
		Id:      "exp-1",
		StartAt: now - 7200,
		StopAt:  now + 3600,
		Iterations: []*experimentproto.ExperimentIteration{
			{Id: "exp-1", StartAt: now - 7200, StopAt: now + 3600, StoppedAt: now - 3600},
			{Id: "it-2", StartAt: now - 3600, StopAt: now + 3600},
		},
	}
	patterns := []struct {
		desc        string
		failFirst   bool
		expectedErr error
	}{
		{desc: "success: every run is stored with its own id"},
		{desc: "failed run does not stop the next", failFirst: true, expectedErr: errStorage},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			registerer := metricsmock.NewMockRegisterer(mockController)
			registerer.EXPECT().MustRegister(gomock.Any()).Return().AnyTimes()
			storage := storagemock.NewMockExperimentResultStorage(mockController)
			var stored []string
			storage.EXPECT().UpdateExperimentResult(gomock.Any(), "env-1", gomock.Any()).DoAndReturn(
				func(_ context.Context, _ string, r *domain.ExperimentResult) error {
					assert.Equal(t, "exp-1", r.ExperimentId)
					stored = append(stored, r.Id)
					if p.failFirst && len(stored) == 1 {
						return errStorage
					}
					return nil
				}).Times(2)
			calc := NewExperimentCalculator(
				nil,
				stanModelID,
				envclient.NewMockClient(mockController),
				ecclient.NewMockClient(mockController),
				experimentclient.NewMockClient(mockController),
				featureclient.NewMockClient(mockController),
				storage,
				registerer,
				jpLocation,
				zap.NewNop(),
			)
			err := calc.Run(context.Background(), &domain.ExperimentCalculatorReq{EnvironmentId: "env-1", Experiment: exp})
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, []string{"exp-1", "it-2"}, stored)
		})
	}
}

func TestIterationRuns(t *testing.T) {
	t.Parallel()
	now := int64(1_000_000)
	exp := &experimentproto.Experiment{Id: "exp-1", StartAt: 100, StopAt: 2_000_000, FeatureVersion: 3}
	type run struct {
		resultID       string
		startAt        int64
		stopAt         int64
		featureVersion int32
	}
	patterns := []struct {
		desc       string
		iterations []*experimentproto.ExperimentIteration
		expected   []run
	}{
		{
			desc:     "no iterations: the experiment",
			expected: []run{{"exp-1", 100, 2_000_000, 3}},
		},
		{
			desc: "each iteration in its own period and flag version",
			iterations: []*experimentproto.ExperimentIteration{
				{Id: "exp-1", StartAt: 100, StopAt: 2_000_000, StoppedAt: now - 10, FeatureVersion: 1},
				{Id: "it-2", StartAt: now - 5, StopAt: 1_500_000, FeatureVersion: 2},
			},
			expected: []run{
				{"exp-1", 100, now - 10, 1},
				{"it-2", now - 5, 1_500_000, 2},
			},
		},
		{
			desc: "an iteration stopped before the late-event window is skipped",
			iterations: []*experimentproto.ExperimentIteration{
				{Id: "exp-1", StartAt: 100, StopAt: 2_000_000, StoppedAt: now - 2*day - 1, FeatureVersion: 1},
				{Id: "it-2", StartAt: now - 5, StopAt: 2_000_000, FeatureVersion: 3},
			},
			expected: []run{{"it-2", now - 5, 2_000_000, 3}},
		},
		{
			desc: "a running iteration with MaxInt64 as its stopped time ends at its stop time",
			iterations: []*experimentproto.ExperimentIteration{
				{Id: "exp-1", StartAt: 100, StopAt: 2_000_000, StoppedAt: math.MaxInt64, FeatureVersion: 3},
			},
			expected: []run{{"exp-1", 100, 2_000_000, 3}},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			e := proto.Clone(exp).(*experimentproto.Experiment)
			e.Iterations = p.iterations
			var actual []run
			for _, r := range iterationRuns(e, now) {
				actual = append(actual, run{r.resultID, r.experiment.StartAt, r.experiment.StopAt, r.experiment.FeatureVersion})
				assert.Equal(t, "exp-1", r.experiment.Id)
			}
			assert.Equal(t, p.expected, actual)
			assert.Equal(t, int64(100), e.StartAt)
		})
	}
}

func TestIterationArms(t *testing.T) {
	t.Parallel()
	snapshot := &experimentproto.FeatureSnapshot{
		Variations: []*featureproto.Variation{{Id: "a"}, {Id: "b"}, {Id: "c"}},
	}
	patterns := []struct {
		desc       string
		enrollment *experimentproto.Enrollment
		expected   []string
	}{
		{desc: "every flag variation without an enrollment", expected: []string{"a", "b", "c"}},
		{
			desc: "only the served arms of the rollout",
			enrollment: &experimentproto.Enrollment{RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: "a", Weight: 50000},
					{Variation: "b", Weight: 0},
					{Variation: "c", Weight: 50000},
				},
			}},
			expected: []string{"a", "c"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			var actual []string
			for _, v := range iterationArms(&experimentproto.ExperimentIteration{
				FeatureSnapshot: snapshot,
				Enrollment:      p.enrollment,
			}) {
				actual = append(actual, v.Id)
			}
			assert.Equal(t, p.expected, actual)
		})
	}
}
