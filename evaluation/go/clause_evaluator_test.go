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
	"testing"

	"github.com/stretchr/testify/assert"

	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

func TestGreaterFloat(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Non-finite values
		{
			targetValue: "1",
			values:      []string{"-Inf"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"-Inf", "NaN"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"-Inf", "0"},
			expected:    true,
		},
		// Int
		{
			targetValue: "1",
			values:      []string{"1"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"1", "2", "3"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"a", "1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"0a", "1a"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0.0", "1.0", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0.9", "1.0", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0", "1", "2"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "0", "1.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "0", "1"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0a", "0"},
			expected:    true,
		},
		// Float
		{
			targetValue: "1.0",
			values:      []string{"1.0", "2.0", "3.0"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"1", "2", "3"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"0", "1.0", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "0.0", "1.0"},
			expected:    true,
		},
		{
			targetValue: "1.2",
			values:      []string{"a", "1.1", "2.0"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestGreaterSemver(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.0", "0.0", "1.0.1"},
			expected:    false,
		},
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.0", "1.0.1", "v0.0.7"},
			expected:    true, // 1.0.0 > v0.0.7 (normalized to 0.0.7) = true
		},
		{
			targetValue: "0.0.8",
			values:      []string{"1.0.0", "0.0.9", "1.0.1"},
			expected:    false,
		},
		{
			targetValue: "1.1.0",
			values:      []string{"1.1.0", "v1.0.9", "1.1.1"},
			expected:    true, // 1.1.0 > v1.0.9 (normalized to 1.0.9) = true
		},
		{
			targetValue: "2.1.0",
			values:      []string{"2.1.0", "v2.0.9", "2.1.1"},
			expected:    true, // 2.1.0 > v2.0.9 (normalized to 2.0.9) = true
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.1", "1.0.0", "v0.0.7"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.1", "v1.0.9", "1.1.0"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.1", "v2.0.9", "2.1.0"},
			expected:    true,
		},
		// with 'v' prefix
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0", "v0.0", "v1.0.1"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0", "v1.0.1", "0.0.7"},
			expected:    true, // v1.0.0 > 0.0.7 = true
		},
		{
			targetValue: "v0.0.8",
			values:      []string{"v1.0.0", "v0.0.9", "v1.0.1"},
			expected:    false,
		},
		{
			targetValue: "v1.1.0",
			values:      []string{"v1.1.0", "1.0.9", "v1.1.1"},
			expected:    true, // v1.1.0 > 1.0.9 = true
		},
		{
			targetValue: "v2.1.0",
			values:      []string{"v2.1.0", "2.0.9", "v2.1.1"},
			expected:    true, // v2.1.0 > 2.0.9 = true
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.1", "v1.0.0", "0.0.7"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.1", "1.0.9", "v1.1.0"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.1", "2.0.9", "v2.1.0"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestGreaterString(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "b",
			values:      []string{"c", "d", "e"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v2.0.0", "v1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "b",
			values:      []string{"1", "a", "2.0"},
			expected:    true,
		},
		{
			targetValue: "b",
			values:      []string{"c", "d", "a"},
			expected:    true,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0", "v1.0.9", "v0.0.9"},
			expected:    true,
		},
		{
			targetValue: "Nan",
			values:      []string{"M"},
			expected:    true,
		},
		{
			targetValue: "inf",
			values:      []string{"a"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestGreaterOrEqualFloat(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Int
		{
			targetValue: "1",
			values:      []string{"2"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"2", "3", "4"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"2.0", "3.0", "4.0"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"a", "2", "3.0"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"0a", "1a"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"1"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0", "1", "2"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0.0", "1.0", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"1.0", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"1", "2", "3"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "0", "1.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "0", "1"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "1", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"a", "1.0", "2"},
			expected:    true,
		},
		{
			targetValue: "1",
			values:      []string{"0a", "0"},
			expected:    true,
		},
		// Float
		{
			targetValue: "1.0",
			values:      []string{"2.0", "3.0", "4.0"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"2", "3", "4"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "1.1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "1.0",
			values:      []string{"0.9", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "1.0",
			values:      []string{"a", "0", "2.0"},
			expected:    true,
		},
		{
			targetValue: "1.1",
			values:      []string{"1", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "1.1",
			values:      []string{"1.1", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "1.1",
			values:      []string{"a", "1.0", "2.0"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestGreaterOrEqualSemver(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.1", "0.0", "1.0.2"},
			expected:    false,
		},
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.1", "1.0.2", "v0.0.7"},
			expected:    true, // 1.0.0 >= v0.0.7 (normalized to 0.0.7) = true
		},
		{
			targetValue: "0.0.8",
			values:      []string{"1.0.0", "0.0.9", "1.0.1"},
			expected:    false,
		},
		{
			targetValue: "1.1.0",
			values:      []string{"1.1.1", "v1.0.9", "1.1.2"},
			expected:    true, // 1.1.0 >= v1.0.9 (normalized to 1.0.9) = true
		},
		{
			targetValue: "2.1.0",
			values:      []string{"2.1.1", "v2.0.9", "2.1.2"},
			expected:    true, // 2.1.0 >= v2.0.9 (normalized to 2.0.9) = true
		},
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.1", "1.0.0", "v0.0.7"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.2", "v1.0.9", "1.1.1"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.2", "v2.0.9", "2.1.1"},
			expected:    true,
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.2", "1.0.1", "v0.0.7"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.2", "v1.0.9", "1.1.0"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.2", "v2.0.9", "2.1.0"},
			expected:    true,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.1", "v0.0", "v1.0.2"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.1", "v1.0.2", "0.0.7"},
			expected:    true, // v1.0.0 >= 0.0.7 = true
		},
		{
			targetValue: "v0.0.8",
			values:      []string{"v1.0.0", "v0.0.9", "v1.0.1"},
			expected:    false,
		},
		{
			targetValue: "v1.1.0",
			values:      []string{"v1.1.1", "1.0.9", "v1.1.2"},
			expected:    true, // v1.1.0 >= 1.0.9 = true
		},
		{
			targetValue: "v2.1.0",
			values:      []string{"v2.1.1", "2.0.9", "v2.1.2"},
			expected:    true, // v2.1.0 >= 2.0.9 = true
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.1", "v1.0.0", "0.0.7"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.2", "1.0.9", "v1.1.1"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.2", "2.0.9", "v2.1.1"},
			expected:    true,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.2", "v1.0.1", "0.0.7"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.2", "1.0.9", "v1.1.0"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.2", "2.0.9", "v2.1.0"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestGreaterOrEqualString(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "b",
			values:      []string{"c", "d", "e"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v2.0.0", "v1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "b",
			values:      []string{"1", "a", "2.0"},
			expected:    true,
		},
		{
			targetValue: "b",
			values:      []string{"d", "c", "b"},
			expected:    true,
		},
		{
			targetValue: "b",
			values:      []string{"c", "d", "a"},
			expected:    true,
		},
		{
			targetValue: "b",
			values:      []string{"d", "c", "b"},
			expected:    true,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.8", "v1.0.9", "v1.0.0"},
			expected:    true,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.8", "v1.0.9", "v0.0.9"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_GREATER_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessThanSemver(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.0", "0.0", "0.0.9"},
			expected:    false,
		},
		{
			targetValue: "1.0.0",
			values:      []string{"1.0.0", "v0.0.8", "0.0.7"},
			expected:    false,
		},
		{
			targetValue: "0.0.8",
			values:      []string{"0.0.8", "0.0.7", "v0.0.9"},
			expected:    true, // 0.0.8 < v0.0.9 (normalized to 0.0.9) = true
		},
		{
			targetValue: "1.1.0",
			values:      []string{"1.1.0", "v1.0.9", "1.0.8"},
			expected:    false,
		},
		{
			targetValue: "2.1.0",
			values:      []string{"2.1.0", "v2.0.9", "2.0.9"},
			expected:    false,
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.1", "v0.0.7", "1.0.2"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.1", "v1.0.9", "1.1.2"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.1", "v2.0.9", "2.1.2"},
			expected:    true,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0", "v0.0", "v0.0.9"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0", "0.0.8", "v0.0.7"},
			expected:    false,
		},
		{
			targetValue: "v0.0.8",
			values:      []string{"v0.0.8", "v0.0.7", "0.0.9"},
			expected:    true, // v0.0.8 < 0.0.9 = true
		},
		{
			targetValue: "v1.1.0",
			values:      []string{"v1.1.0", "1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "v2.1.0",
			values:      []string{"v2.1.0", "2.0.9", "v2.0.9"},
			expected:    false,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.1", "0.0.7", "v1.0.2"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.1", "1.0.9", "v1.1.2"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.1", "2.0.9", "v2.1.2"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessFloat(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Non-finite values
		{
			targetValue: "1",
			values:      []string{"Inf"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"Inf", "NaN"},
			expected:    false,
		},
		{
			targetValue: "1",
			values:      []string{"Inf", "2"},
			expected:    true,
		},
		// Int
		{
			targetValue: "3",
			values:      []string{"3"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"1", "2", "3"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"a", "1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"0a", "1a"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"2.0", "3.0", "4.0"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"1.0", "2.0", "3.1"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"2", "3", "4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"d", "3", "3.5"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"a", "0", "4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"4a", "4"},
			expected:    true,
		},
		// Float
		{
			targetValue: "3.0",
			values:      []string{"1.0", "2.0", "3.0"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"1", "2", "3"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"2", "3.0", "3.1"},
			expected:    true,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "0.0", "3.9"},
			expected:    true,
		},
		{
			targetValue: "3.2",
			values:      []string{"a", "1.1", "3.5"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessString(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "c",
			values:      []string{"c", "b", "a"},
			expected:    false,
		},
		{
			targetValue: "c",
			values:      []string{"1", "a", "2.0"},
			expected:    false,
		},
		{
			targetValue: "v2.0.0",
			values:      []string{"v2.0.0", "v1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "c",
			values:      []string{"b", "c", "d"},
			expected:    true,
		},
		{
			targetValue: "c",
			values:      []string{"3", "1.0", "d"},
			expected:    true,
		},
		{
			targetValue: "v2.0.0",
			values:      []string{"v1.0.0", "v1.0.9", "v2.1.0"},
			expected:    true,
		},
		{
			targetValue: "nan",
			values:      []string{"z"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessOrEqualFloat(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Int
		{
			targetValue: "3",
			values:      []string{"2"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"0", "1", "2"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"0", "1.0", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"a", "1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"3a", "4a"},
			expected:    false,
		},
		{
			targetValue: "3",
			values:      []string{"3"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"2", "3", "4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"1.0", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"1.0", "2.0", "3.1"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"1", "2", "4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"a", "0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"a", "1.0", "4"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"a", "1", "3.5"},
			expected:    true,
		},
		{
			targetValue: "3",
			values:      []string{"3a", "3"},
			expected:    true,
		},
		// Float
		{
			targetValue: "3.0",
			values:      []string{"0", "1.0", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"0", "1", "2"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "1.1", "2.0"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "3.0",
			values:      []string{"0.9", "2.0", "3.0"},
			expected:    true,
		},
		{
			targetValue: "3.0",
			values:      []string{"a", "0", "3.1"},
			expected:    true,
		},
		{
			targetValue: "3.1",
			values:      []string{"1", "2.0", "3.9"},
			expected:    true,
		},
		{
			targetValue: "3.1",
			values:      []string{"1.1", "2.0", "4"},
			expected:    true,
		},
		{
			targetValue: "3.1",
			values:      []string{"a", "1.0", "3.1"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessThanOrEqualSemver(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.0", "0.0", "0.0.9"},
			expected:    false,
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.0", "v0.0.8", "0.0.7"},
			expected:    false,
		},
		{
			targetValue: "0.0.9",
			values:      []string{"0.0.8", "0.0.7", "v0.0.9"},
			expected:    true, // 0.0.9 <= v0.0.9 (normalized to 0.0.9) = true
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.0", "v1.0.9", "1.0.8"},
			expected:    false,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.0", "v2.0.9", "2.0.9"},
			expected:    false,
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.1", "v0.0.7", "1.0.0"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.1", "v1.0.9", "1.1.0"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.1", "v2.0.9", "2.1.0"},
			expected:    true,
		},
		{
			targetValue: "1.0.1",
			values:      []string{"1.0.0", "v0.0.7", "1.0.2"},
			expected:    true,
		},
		{
			targetValue: "1.1.1",
			values:      []string{"1.1.0", "v1.0.9", "1.1.2"},
			expected:    true,
		},
		{
			targetValue: "2.1.1",
			values:      []string{"2.1.0", "v2.0.9", "2.1.2"},
			expected:    true,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.0", "v0.0", "v0.0.9"},
			expected:    false,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.0", "0.0.8", "v0.0.7"},
			expected:    false,
		},
		{
			targetValue: "v0.0.9",
			values:      []string{"v0.0.8", "v0.0.7", "0.0.9"},
			expected:    true, // v0.0.9 <= 0.0.9 = true
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.0", "1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.0", "2.0.9", "v2.0.9"},
			expected:    false,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.1", "0.0.7", "v1.0.0"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.1", "1.0.9", "v1.1.0"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.1", "2.0.9", "v2.1.0"},
			expected:    true,
		},
		{
			targetValue: "v1.0.1",
			values:      []string{"v1.0.0", "0.0.7", "v1.0.2"},
			expected:    true,
		},
		{
			targetValue: "v1.1.1",
			values:      []string{"v1.1.0", "1.0.9", "v1.1.2"},
			expected:    true,
		},
		{
			targetValue: "v2.1.1",
			values:      []string{"v2.1.0", "2.0.9", "v2.1.2"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestLessOrEqualString(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		{
			targetValue: "d",
			values:      []string{"a", "b", "c"},
			expected:    false,
		},
		{
			targetValue: "c",
			values:      []string{"1", "a", "2.0"},
			expected:    false,
		},
		{
			targetValue: "v2.0.0",
			values:      []string{"v1.0.0", "v1.0.9", "v1.0.8"},
			expected:    false,
		},
		{
			targetValue: "c",
			values:      []string{"3.0", "c", "b"},
			expected:    true,
		},
		{
			targetValue: "c",
			values:      []string{"c", "b", "a"},
			expected:    true,
		},
		{
			targetValue: "c",
			values:      []string{"a", "b", "d"},
			expected:    true,
		},
		{
			targetValue: "v2.0.0",
			values:      []string{"v1.0.0", "v1.0.9", "v2.0.0"},
			expected:    true,
		},
		{
			targetValue: "v2.0.0",
			values:      []string{"v1.0.0", "v1.0.9", "v2.0.1"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_LESS_OR_EQUAL,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestBeforeInt(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Int
		{
			targetValue: "1519223320",
			values:      []string{"1419223320"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1619223320"},
			expected:    true,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519200000"},
			expected:    false,
		},
		// Strings
		{
			targetValue: "15192XXX23320",
			values:      []string{"1519223330", "1519223311", "1519223300"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519200000", "15192XXX23300"},
			expected:    false,
		},
		// Float
		{
			targetValue: "15192233.30",
			values:      []string{"1519223330", "1519223311", "1519223300"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519200000", "15192233.00"},
			expected:    false,
		},
	}

	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_BEFORE,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestAfterInt(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// Int
		{
			targetValue: "1519223320",
			values:      []string{"1419223320"},
			expected:    true,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1619223320"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519223319"},
			expected:    true,
		},
		// Strings
		{
			targetValue: "15192XXX23320",
			values:      []string{"1519223330", "1519223311", "1519223300"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519200000", "15192XXX23300"},
			expected:    true,
		},
		// Float
		{
			targetValue: "15192233.30",
			values:      []string{"1519223330", "1519223311", "1519223300"},
			expected:    false,
		},
		{
			targetValue: "1519223320",
			values:      []string{"1519223320", "1519200000", "15192233.00"},
			expected:    true,
		},
	}

	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_AFTER,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

func TestNotEquals(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		targetValue string
		values      []string
		expected    bool
	}{
		// String equality tests
		{
			targetValue: "value1",
			values:      []string{"value1"},
			expected:    false, // NOT_EQUALS should return false when values are equal
		},
		{
			targetValue: "value1",
			values:      []string{"value2"},
			expected:    true, // NOT_EQUALS should return true when values are different
		},
		{
			targetValue: "value1",
			values:      []string{"value1", "value2"},
			expected:    false, // NOT_EQUALS should return false when any value matches
		},
		{
			targetValue: "value1",
			values:      []string{"value2", "value3"},
			expected:    true, // NOT_EQUALS should return true when no values match
		},
		// Numeric tests
		{
			targetValue: "10",
			values:      []string{"10"},
			expected:    false,
		},
		{
			targetValue: "10",
			values:      []string{"20"},
			expected:    true,
		},
		{
			targetValue: "10.5",
			values:      []string{"10.5"},
			expected:    false,
		},
		{
			targetValue: "10.5",
			values:      []string{"20.5"},
			expected:    true,
		},
		// Semantic version tests
		{
			targetValue: "v1.0.0",
			values:      []string{"v1.0.0"},
			expected:    false,
		},
		{
			targetValue: "v1.0.0",
			values:      []string{"v2.0.0"},
			expected:    true,
		},
		// Empty tests
		{
			targetValue: "",
			values:      []string{""},
			expected:    false,
		},
		{
			targetValue: "",
			values:      []string{"non-empty"},
			expected:    true,
		},
		{
			targetValue: "non-empty",
			values:      []string{},
			expected:    true, // NOT_EQUALS with empty values should return true
		},
	}

	clauseEvaluator := &clauseEvaluator{}
	for i, tc := range testcases {
		clause := &featureproto.Clause{
			Operator: featureproto.Clause_NOT_EQUALS,
			Values:   tc.values,
		}
		des := fmt.Sprintf("index: %d", i)
		res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
		assert.Equal(t, tc.expected, res, des)
	}
}

// TestSemverVPrefixNormalization tests that semver comparisons work correctly
// regardless of whether target or values have "v" prefix.
// This matches the behavior of the npm semver package used in TypeScript.
func TestSemverVPrefixNormalization(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		desc        string
		operator    featureproto.Clause_Operator
		targetValue string
		values      []string
		expected    bool
	}{
		// GREATER_OR_EQUAL: target with v, value without v
		{
			desc:        "gte: target v10.154.2 >= value 10.154.2 (equal)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "v10.154.2",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "gte: target v10.154.3 >= value 10.154.2 (greater)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "v10.154.3",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "gte: target v10.154.1 >= value 10.154.2 (less)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "v10.154.1",
			values:      []string{"10.154.2"},
			expected:    false,
		},
		// GREATER_OR_EQUAL: target without v, value with v
		{
			desc:        "gte: target 10.154.2 >= value v10.154.2 (equal)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "10.154.2",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "gte: target 10.154.3 >= value v10.154.2 (greater)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "10.154.3",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "gte: target 10.154.1 >= value v10.154.2 (less)",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "10.154.1",
			values:      []string{"v10.154.2"},
			expected:    false,
		},
		// GREATER: target with v, value without v
		{
			desc:        "gt: target v10.154.3 > value 10.154.2",
			operator:    featureproto.Clause_GREATER,
			targetValue: "v10.154.3",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "gt: target v10.154.2 > value 10.154.2 (equal, should be false)",
			operator:    featureproto.Clause_GREATER,
			targetValue: "v10.154.2",
			values:      []string{"10.154.2"},
			expected:    false,
		},
		// GREATER: target without v, value with v
		{
			desc:        "gt: target 10.154.3 > value v10.154.2",
			operator:    featureproto.Clause_GREATER,
			targetValue: "10.154.3",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "gt: target 10.154.2 > value v10.154.2 (equal, should be false)",
			operator:    featureproto.Clause_GREATER,
			targetValue: "10.154.2",
			values:      []string{"v10.154.2"},
			expected:    false,
		},
		// LESS: target with v, value without v
		{
			desc:        "lt: target v10.154.1 < value 10.154.2",
			operator:    featureproto.Clause_LESS,
			targetValue: "v10.154.1",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "lt: target v10.154.2 < value 10.154.2 (equal, should be false)",
			operator:    featureproto.Clause_LESS,
			targetValue: "v10.154.2",
			values:      []string{"10.154.2"},
			expected:    false,
		},
		// LESS: target without v, value with v
		{
			desc:        "lt: target 10.154.1 < value v10.154.2",
			operator:    featureproto.Clause_LESS,
			targetValue: "10.154.1",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "lt: target 10.154.2 < value v10.154.2 (equal, should be false)",
			operator:    featureproto.Clause_LESS,
			targetValue: "10.154.2",
			values:      []string{"v10.154.2"},
			expected:    false,
		},
		// LESS_OR_EQUAL: target with v, value without v
		{
			desc:        "lte: target v10.154.2 <= value 10.154.2 (equal)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "v10.154.2",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "lte: target v10.154.1 <= value 10.154.2 (less)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "v10.154.1",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "lte: target v10.154.3 <= value 10.154.2 (greater)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "v10.154.3",
			values:      []string{"10.154.2"},
			expected:    false,
		},
		// LESS_OR_EQUAL: target without v, value with v
		{
			desc:        "lte: target 10.154.2 <= value v10.154.2 (equal)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "10.154.2",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "lte: target 10.154.1 <= value v10.154.2 (less)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "10.154.1",
			values:      []string{"v10.154.2"},
			expected:    true,
		},
		{
			desc:        "lte: target 10.154.3 <= value v10.154.2 (greater)",
			operator:    featureproto.Clause_LESS_OR_EQUAL,
			targetValue: "10.154.3",
			values:      []string{"v10.154.2"},
			expected:    false,
		},
		// Mixed values array (some with v, some without)
		{
			desc:        "gte: target v10.154.2 with mixed values array",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "v10.154.2",
			values:      []string{"v10.154.3", "10.154.2", "v10.154.1"},
			expected:    true, // matches 10.154.2 and v10.154.1
		},
		{
			desc:        "gte: target 10.154.2 with mixed values array",
			operator:    featureproto.Clause_GREATER_OR_EQUAL,
			targetValue: "10.154.2",
			values:      []string{"v10.154.3", "10.154.2", "v10.154.1"},
			expected:    true, // matches 10.154.2 and v10.154.1
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for _, tc := range testcases {
		t.Run(tc.desc, func(t *testing.T) {
			clause := &featureproto.Clause{
				Operator: tc.operator,
				Values:   tc.values,
			}
			res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
			assert.Equal(t, tc.expected, res)
		})
	}
}

func TestEqualsAndInSemverVPrefixNormalization(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		desc        string
		operator    featureproto.Clause_Operator
		targetValue string
		values      []string
		expected    bool
	}{
		// EQUALS with v-prefix normalization
		{
			desc:        "equals: v26.115.0 = 26.115.0 (target has v, value doesn't)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "v26.115.0",
			values:      []string{"26.115.0"},
			expected:    true,
		},
		{
			desc:        "equals: 26.115.0 = v26.115.0 (target no v, value has v)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "26.115.0",
			values:      []string{"v26.115.0"},
			expected:    true,
		},
		{
			desc:        "equals: v26.115.0 = v26.115.0 (both have v)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "v26.115.0",
			values:      []string{"v26.115.0"},
			expected:    true,
		},
		{
			desc:        "equals: 26.115.0 = 26.115.0 (neither has v)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "26.115.0",
			values:      []string{"26.115.0"},
			expected:    true,
		},
		{
			desc:        "equals: v26.115.0 != 26.115.1 (different versions)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "v26.115.0",
			values:      []string{"26.115.1"},
			expected:    false,
		},
		{
			desc:        "equals: v10.154.2 = 10.154.2 (android case)",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "v10.154.2",
			values:      []string{"10.154.2"},
			expected:    true,
		},
		{
			desc:        "equals: plain string exact match still works",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "hello",
			values:      []string{"hello"},
			expected:    true,
		},
		{
			desc:        "equals: plain string no match",
			operator:    featureproto.Clause_EQUALS,
			targetValue: "hello",
			values:      []string{"world"},
			expected:    false,
		},
		// IN with v-prefix normalization
		{
			desc:        "in: v26.115.0 in [26.115.0, 26.116.0]",
			operator:    featureproto.Clause_IN,
			targetValue: "v26.115.0",
			values:      []string{"26.115.0", "26.116.0"},
			expected:    true,
		},
		{
			desc:        "in: 26.115.0 in [v26.115.0, v26.116.0]",
			operator:    featureproto.Clause_IN,
			targetValue: "26.115.0",
			values:      []string{"v26.115.0", "v26.116.0"},
			expected:    true,
		},
		{
			desc:        "in: v26.115.0 not in [26.117.0, 26.116.0]",
			operator:    featureproto.Clause_IN,
			targetValue: "v26.115.0",
			values:      []string{"26.117.0", "26.116.0"},
			expected:    false,
		},
		{
			desc:        "in: plain string in list still works",
			operator:    featureproto.Clause_IN,
			targetValue: "hello",
			values:      []string{"hello", "world"},
			expected:    true,
		},
		// NOT_EQUALS (uses equals internally)
		{
			desc:        "not_equals: v26.115.0 != 26.115.0 should be false (they are equal)",
			operator:    featureproto.Clause_NOT_EQUALS,
			targetValue: "v26.115.0",
			values:      []string{"26.115.0"},
			expected:    false,
		},
		{
			desc:        "not_equals: v26.115.0 != 26.115.1 should be true (different)",
			operator:    featureproto.Clause_NOT_EQUALS,
			targetValue: "v26.115.0",
			values:      []string{"26.115.1"},
			expected:    true,
		},
	}
	clauseEvaluator := &clauseEvaluator{}
	for _, tc := range testcases {
		t.Run(tc.desc, func(t *testing.T) {
			clause := &featureproto.Clause{
				Operator: tc.operator,
				Values:   tc.values,
			}
			res, _ := clauseEvaluator.Evaluate(tc.targetValue, clause, &userproto.User{Id: "userId"}, nil, nil, nil)
			assert.Equal(t, tc.expected, res)
		})
	}
}
