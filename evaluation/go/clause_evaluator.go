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
	"math"
	"strconv"
	"strings"

	"github.com/blang/semver"

	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

type clauseEvaluator struct {
	segmentEvaluator
	dependencyEvaluator
}

func (c *clauseEvaluator) Evaluate(
	targetValue string,
	clause *featureproto.Clause,
	user *userproto.User,
	segmentUsers []*featureproto.SegmentUser,
	segments map[string]*featureproto.Segment,
	flagVariations map[string]string,
) (bool, error) {
	switch clause.Operator {
	case featureproto.Clause_EQUALS:
		// TODO: this should only be one value or equals makes no sense.
		return c.equals(targetValue, clause.Values), nil
	case featureproto.Clause_IN:
		return c.in(targetValue, clause.Values), nil
	case featureproto.Clause_STARTS_WITH:
		return c.startsWith(targetValue, clause.Values), nil
	case featureproto.Clause_ENDS_WITH:
		return c.endsWith(targetValue, clause.Values), nil
	case featureproto.Clause_SEGMENT:
		return c.segmentEvaluator.Evaluate(clause.Values, user, segments, segmentUsers)
	case featureproto.Clause_GREATER:
		return c.greater(targetValue, clause.Values), nil
	case featureproto.Clause_GREATER_OR_EQUAL:
		return c.greaterOrEqual(targetValue, clause.Values), nil
	case featureproto.Clause_LESS:
		return c.less(targetValue, clause.Values), nil
	case featureproto.Clause_LESS_OR_EQUAL:
		return c.lessOrEqual(targetValue, clause.Values), nil
	case featureproto.Clause_BEFORE:
		return c.before(targetValue, clause.Values), nil
	case featureproto.Clause_AFTER:
		return c.after(targetValue, clause.Values), nil
	case featureproto.Clause_FEATURE_FLAG:
		// flagVariations is nil when evaluating segment rules:
		// fail closed instead of returning an error.
		if flagVariations == nil {
			return false, nil
		}
		return c.dependencyEvaluator.Evaluate(clause.Attribute, clause.Values, flagVariations)
	case featureproto.Clause_PARTIALLY_MATCH:
		return c.partiallyMatches(targetValue, clause.Values), nil
	case featureproto.Clause_NOT_EQUALS:
		return !c.equals(targetValue, clause.Values), nil
	}
	return false, nil
}

func (c *clauseEvaluator) equals(targetValue string, values []string) bool {
	// First try semver comparison (with v-prefix normalization)
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.EQ(value) {
				return true
			}
		}
		// Target parsed as semver; if no values parsed or none matched, return false
		// (consistent with greaterOrEqual, greater, less, lessOrEqual behavior)
		return false
	}
	// Fall back to exact string comparison only when target fails to parse as semver
	for i := range values {
		if targetValue == values[i] {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) partiallyMatches(targetValue string, values []string) bool {
	for i := range values {
		if strings.Contains(targetValue, values[i]) {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) in(targetValue string, values []string) bool {
	// First try semver comparison (with v-prefix normalization)
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.EQ(value) {
				return true
			}
		}
		// Target parsed as semver; if no values parsed or none matched, return false
		// (consistent with greaterOrEqual, greater, less, lessOrEqual behavior)
		return false
	}
	// Fall back to exact string comparison only when target fails to parse as semver
	for i := range values {
		if targetValue == values[i] {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) startsWith(targetValue string, values []string) bool {
	for i := range values {
		if strings.HasPrefix(targetValue, values[i]) {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) endsWith(targetValue string, values []string) bool {
	for i := range values {
		if strings.HasSuffix(targetValue, values[i]) {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) greater(targetValue string, values []string) bool {
	floatTarget, floatValues, err := c.parseFloat(targetValue, values)
	if err == nil {
		for _, value := range floatValues {
			if floatTarget > value {
				return true
			}
		}
		return false
	}
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.GT(value) {
				return true
			}
		}
		return false
	}
	for _, value := range values {
		if targetValue > value {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) greaterOrEqual(targetValue string, values []string) bool {
	floatTarget, floatValues, err := c.parseFloat(targetValue, values)
	if err == nil {
		for _, value := range floatValues {
			if floatTarget >= value {
				return true
			}
		}
		return false
	}
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.GTE(value) {
				return true
			}
		}
		return false
	}
	for _, value := range values {
		if targetValue >= value {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) less(targetValue string, values []string) bool {
	floatTarget, floatValues, err := c.parseFloat(targetValue, values)
	if err == nil {
		for _, value := range floatValues {
			if floatTarget < value {
				return true
			}
		}
		return false
	}
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.LT(value) {
				return true
			}
		}
		return false
	}
	for _, value := range values {
		if targetValue < value {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) lessOrEqual(targetValue string, values []string) bool {
	floatTarget, floatValues, err := c.parseFloat(targetValue, values)
	if err == nil {
		for _, value := range floatValues {
			if floatTarget <= value {
				return true
			}
		}
		return false
	}
	semverTarget, semverValues, err := c.parseSemver(targetValue, values)
	if err == nil {
		for _, value := range semverValues {
			if semverTarget.LTE(value) {
				return true
			}
		}
		return false
	}
	for _, value := range values {
		if targetValue <= value {
			return true
		}
	}
	return false
}

func (c *clauseEvaluator) before(targetValue string, values []string) bool {
	intTarget, intValues, err := c.parseInt(targetValue, values)
	if err == nil {
		for _, value := range intValues {
			if intTarget < value {
				return true
			}
		}
	}
	return false
}

func (c *clauseEvaluator) after(targetValue string, values []string) bool {
	intTarget, intValues, err := c.parseInt(targetValue, values)
	if err == nil {
		for _, value := range intValues {
			if intTarget > value {
				return true
			}
		}
	}
	return false
}

func (c *clauseEvaluator) parseInt(targetValue string, values []string) (int64, []int64, error) {
	intTarget, err := strconv.ParseInt(targetValue, 10, 64)
	if err != nil {
		return -1, nil, err
	}
	intValues := make([]int64, 0, len(values))
	for _, value := range values {
		v, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			intValues = append(intValues, v)
		}
	}
	return intTarget, intValues, nil
}

func (c *clauseEvaluator) parseFloat(targetValue string, values []string) (float64, []float64, error) {
	floatTarget, err := parseFiniteFloat(targetValue)
	if err != nil {
		return -1, nil, err
	}
	floatValues := make([]float64, 0, len(values))
	for _, value := range values {
		v, err := parseFiniteFloat(value)
		if err == nil {
			floatValues = append(floatValues, v)
		}

	}
	return floatTarget, floatValues, nil
}

func parseFiniteFloat(value string) (float64, error) {
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, strconv.ErrSyntax
	}
	return v, nil
}

func (c *clauseEvaluator) parseSemver(targetValue string, values []string) (semver.Version, []semver.Version, error) {
	// Normalize target value by stripping "v" prefix if present
	// This matches the behavior of the npm semver package used in TypeScript
	targetValueNormalized, _ := strings.CutPrefix(targetValue, "v")
	versionTarget, err := semver.Parse(targetValueNormalized)
	if err != nil {
		return semver.Version{}, nil, err
	}
	versionValues := make([]semver.Version, 0, len(values))
	for _, value := range values {
		// Normalize each value by stripping "v" prefix if present
		valueNormalized, _ := strings.CutPrefix(value, "v")
		v, err := semver.Parse(valueNormalized)
		if err == nil {
			versionValues = append(versionValues, v)
		}
	}
	return versionTarget, versionValues, nil
}
