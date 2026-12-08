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
	"fmt"

	"github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

type strategyEvaluator struct {
}

func (e *strategyEvaluator) Evaluate(
	strategy *feature.Strategy,
	userID string,
	variations []*feature.Variation,
	featureID string,
	samplingSeed string,
) (*feature.Variation, error) {
	switch strategy.Type {
	case feature.Strategy_FIXED:
		return findVariation(strategy.FixedStrategy.Variation, variations)
	case feature.Strategy_ROLLOUT:
		variationID, err := e.rollout(strategy.RolloutStrategy, featureID, userID, samplingSeed)
		if err != nil {
			return nil, err
		}
		return findVariation(variationID, variations)
	}
	return nil, ErrUnsupportedStrategy
}

func (e *strategyEvaluator) rollout(
	strategy *feature.RolloutStrategy,
	featureID, userID, samplingSeed string,
) (string, error) {
	// A user outside the audience is served the default variation of the audience
	if !IsInAudience(strategy, featureID, userID, samplingSeed) {
		defaultVariation := strategy.GetAudience().GetDefaultVariation()
		if defaultVariation == "" {
			return "", ErrVariationNotFound
		}
		return defaultVariation, nil
	}

	b := bucketeer{}
	bucket := b.bucket(fmt.Sprintf("%s-%s-%s", featureID, userID, samplingSeed))
	// Iterate through the variant and increment the threshold by the percentage of each variant.
	// return the first variant where the bucket is smaller than the threshold.
	rangeEnd := 0.0
	for i := range strategy.Variations {
		rangeEnd += float64(strategy.Variations[i].Weight) / 100000.0
		if bucket < rangeEnd {
			return strategy.Variations[i].Variation, nil
		}
	}
	return "", ErrVariationNotFound
}

// IsInAudience reports whether the user is in the audience of the rollout
// strategy: the share of the users, audience.percentage, that the rollout
// splits between its variations. A user outside it is served
// audience.default_variation.
//
// The audience is a gate only when its percentage is between 1 and 99. A
// strategy without an audience, or with a percentage of 0 or of 100 or more,
// has every user in it.
//
// The user is placed by the hash of "traffic-{featureID}-{userID}-{samplingSeed}".
// That input differs from the one that splits the users between the
// variations, so the two do not depend on each other.
//
// This is the one implementation of the gate. The evaluator serves by it, and
// anything that has to find again which users a rollout put in its audience
// must call it with the feature ID, the user ID and the sampling seed the
// evaluation had.
func IsInAudience(
	strategy *feature.RolloutStrategy,
	featureID, userID, samplingSeed string,
) bool {
	percentage := strategy.GetAudience().GetPercentage()
	if percentage <= 0 || percentage >= 100 {
		return true
	}
	b := bucketeer{}
	trafficBucket := b.bucket(fmt.Sprintf("traffic-%s-%s-%s", featureID, userID, samplingSeed))
	trafficThreshold := float64(percentage) / 100.0
	return trafficBucket < trafficThreshold
}
