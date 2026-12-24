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

const clauseConformanceFixturePath = "../testdata/clause_conformance.json"

type clauseConformanceCase struct {
	Desc        string   `json:"desc"`
	Operator    string   `json:"operator"`
	TargetValue string   `json:"targetValue"`
	Values      []string `json:"values"`
	Expected    bool     `json:"expected"`
}

type clauseConformanceFixture struct {
	Cases []clauseConformanceCase `json:"cases"`
}

func loadClauseConformanceFixture(t *testing.T) *clauseConformanceFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(clauseConformanceFixturePath))
	require.NoError(t, err)
	fixture := &clauseConformanceFixture{}
	require.NoError(t, json.Unmarshal(data, fixture))
	require.NotEmpty(t, fixture.Cases)
	return fixture
}

// TestClauseConformance reads the cases shared with evaluation/typescript, so
// both implementations read the same strings as numbers.
func TestClauseConformance(t *testing.T) {
	t.Parallel()
	fixture := loadClauseConformanceFixture(t)
	for _, tc := range fixture.Cases {
		t.Run(tc.Desc, func(t *testing.T) {
			t.Parallel()
			operator, ok := ftproto.Clause_Operator_value[tc.Operator]
			require.True(t, ok, "unknown operator %q", tc.Operator)
			evaluator := &clauseEvaluator{}
			actual, err := evaluator.Evaluate(
				tc.TargetValue,
				&ftproto.Clause{Operator: ftproto.Clause_Operator(operator), Values: tc.Values},
				nil,
				nil,
				nil,
				nil,
			)
			require.NoError(t, err)
			assert.Equal(t, tc.Expected, actual)
		})
	}
}

// TestClauseConformanceFixtureCoversBothSides guards the fixture itself: a
// fixture where every case expects the same result would pass against an
// evaluator that always returns that result.
func TestClauseConformanceFixtureCoversBothSides(t *testing.T) {
	t.Parallel()
	fixture := loadClauseConformanceFixture(t)
	seen := map[bool]int{}
	for _, tc := range fixture.Cases {
		seen[tc.Expected]++
	}
	assert.Len(t, seen, 2)
}
