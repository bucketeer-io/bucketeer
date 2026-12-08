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

package evaluation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const rolloutVariationConformanceFixturePath = "../testdata/rollout_variation_conformance.json"

type rolloutVariationConformanceVariation struct {
	ID     string `json:"id"`
	Weight int32  `json:"weight"`
}

type rolloutVariationConformanceCase struct {
	Desc         string `json:"desc"`
	FeatureID    string `json:"featureId"`
	SamplingSeed string `json:"samplingSeed"`
	UserID       string `json:"userId"`
	Expected     string `json:"expected"`
}

type rolloutVariationConformanceFixture struct {
	Variations []rolloutVariationConformanceVariation `json:"variations"`
	Cases      []rolloutVariationConformanceCase      `json:"cases"`
}

func loadRolloutVariationConformanceFixture(t *testing.T) *rolloutVariationConformanceFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(rolloutVariationConformanceFixturePath))
	require.NoError(t, err)
	fixture := &rolloutVariationConformanceFixture{}
	require.NoError(t, json.Unmarshal(data, fixture))
	require.NotEmpty(t, fixture.Cases)
	require.NotEmpty(t, fixture.Variations)
	return fixture
}

// rolloutVariationConformanceStrategy is an even split with no audience, so the
// served variation is the hash of "{featureID}-{userID}-{samplingSeed}".
func rolloutVariationConformanceStrategy(
	fixture *rolloutVariationConformanceFixture,
) *ftproto.RolloutStrategy {
	variations := make([]*ftproto.RolloutStrategy_Variation, 0, len(fixture.Variations))
	for _, variation := range fixture.Variations {
		variations = append(variations, &ftproto.RolloutStrategy_Variation{
			Variation: variation.ID,
			Weight:    variation.Weight,
		})
	}
	return &ftproto.RolloutStrategy{Variations: variations}
}

func rolloutVariationConformanceVariations(
	fixture *rolloutVariationConformanceFixture,
) []*ftproto.Variation {
	variations := make([]*ftproto.Variation, 0, len(fixture.Variations))
	for _, variation := range fixture.Variations {
		variations = append(variations, &ftproto.Variation{Id: variation.ID})
	}
	return variations
}

// TestRolloutVariationConformance reads the cases shared with
// evaluation/typescript, so both implementations pick the same variation.
func TestRolloutVariationConformance(t *testing.T) {
	t.Parallel()
	fixture := loadRolloutVariationConformanceFixture(t)
	strategy := rolloutVariationConformanceStrategy(fixture)
	variations := rolloutVariationConformanceVariations(fixture)
	for _, tc := range fixture.Cases {
		t.Run(tc.Desc, func(t *testing.T) {
			t.Parallel()
			evaluator := &strategyEvaluator{}
			served, err := evaluator.Evaluate(
				&ftproto.Strategy{Type: ftproto.Strategy_ROLLOUT, RolloutStrategy: strategy},
				tc.UserID,
				variations,
				tc.FeatureID,
				tc.SamplingSeed,
			)
			require.NoError(t, err)
			assert.Equal(t, tc.Expected, served.Id)
		})
	}
}

// TestRolloutVariationConformanceFixtureCoversBothSides guards the fixture
// itself: a fixture where every case expects the same variation would pass
// against an evaluator that always serves that variation.
func TestRolloutVariationConformanceFixtureCoversBothSides(t *testing.T) {
	t.Parallel()
	fixture := loadRolloutVariationConformanceFixture(t)
	seen := map[string]int{}
	for _, tc := range fixture.Cases {
		seen[tc.Expected]++
	}
	assert.GreaterOrEqual(t, len(seen), 2)
}
