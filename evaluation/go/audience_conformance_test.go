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

const audienceConformanceFixturePath = "../testdata/audience_conformance.json"

const (
	audienceConformanceVariationA       = "variation-a"
	audienceConformanceVariationB       = "variation-b"
	audienceConformanceVariationDefault = "variation-default"
)

type audienceConformanceCase struct {
	Desc         string `json:"desc"`
	FeatureID    string `json:"featureId"`
	SamplingSeed string `json:"samplingSeed"`
	UserID       string `json:"userId"`
	// Percentage is the percentage of the audience. A case without it has a
	// rollout strategy without an audience.
	Percentage *int32 `json:"percentage"`
	Expected   bool   `json:"expected"`
}

type audienceConformanceFixture struct {
	Cases []audienceConformanceCase `json:"cases"`
}

func loadAudienceConformanceFixture(t *testing.T) *audienceConformanceFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(audienceConformanceFixturePath))
	require.NoError(t, err)
	fixture := &audienceConformanceFixture{}
	require.NoError(t, json.Unmarshal(data, fixture))
	require.NotEmpty(t, fixture.Cases)
	return fixture
}

// audienceConformanceStrategy splits the audience between two variations, and
// serves a third one to the users outside the audience, so that the variation
// served tells on which side of the gate the evaluator put the user.
func audienceConformanceStrategy(tc audienceConformanceCase) *ftproto.RolloutStrategy {
	strategy := &ftproto.RolloutStrategy{
		Variations: []*ftproto.RolloutStrategy_Variation{
			{Variation: audienceConformanceVariationA, Weight: 50000},
			{Variation: audienceConformanceVariationB, Weight: 50000},
		},
	}
	if tc.Percentage != nil {
		strategy.Audience = &ftproto.Audience{
			Percentage:       *tc.Percentage,
			DefaultVariation: audienceConformanceVariationDefault,
		}
	}
	return strategy
}

// TestAudienceConformance reads the cases shared with evaluation/typescript,
// so that both implementations of the audience gate give the same answer for
// the same user.
func TestAudienceConformance(t *testing.T) {
	t.Parallel()
	fixture := loadAudienceConformanceFixture(t)
	variations := []*ftproto.Variation{
		{Id: audienceConformanceVariationA},
		{Id: audienceConformanceVariationB},
		{Id: audienceConformanceVariationDefault},
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Desc, func(t *testing.T) {
			t.Parallel()
			strategy := audienceConformanceStrategy(tc)

			assert.Equal(t, tc.Expected, IsInAudience(strategy, tc.FeatureID, tc.UserID, tc.SamplingSeed))

			// The evaluator serves by the same gate.
			evaluator := &strategyEvaluator{}
			served, err := evaluator.Evaluate(
				&ftproto.Strategy{Type: ftproto.Strategy_ROLLOUT, RolloutStrategy: strategy},
				tc.UserID,
				variations,
				tc.FeatureID,
				tc.SamplingSeed,
			)
			require.NoError(t, err)
			if tc.Expected {
				assert.Contains(
					t,
					[]string{audienceConformanceVariationA, audienceConformanceVariationB},
					served.Id,
				)
			} else {
				assert.Equal(t, audienceConformanceVariationDefault, served.Id)
			}
		})
	}
}

// TestAudienceConformanceFixtureCoversBothSides guards the fixture itself: a
// fixture where every case has the same answer would pass against a gate that
// always gives that answer.
func TestAudienceConformanceFixtureCoversBothSides(t *testing.T) {
	t.Parallel()
	fixture := loadAudienceConformanceFixture(t)
	var in, out int
	for _, tc := range fixture.Cases {
		if tc.Expected {
			in++
		} else {
			out++
		}
	}
	assert.NotZero(t, in)
	assert.NotZero(t, out)
}

func TestIsInAudienceNilStrategy(t *testing.T) {
	t.Parallel()
	assert.True(t, IsInAudience(nil, "feature-1", "user-1", "seed-1"))
}
