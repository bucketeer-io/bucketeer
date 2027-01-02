// Copyright 2027 The Bucketeer Authors.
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
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const yamlConformanceFixturePath = "../testdata/yaml_conformance.json"

type yamlConformanceCase struct {
	Desc     string `json:"desc"`
	YAML     string `json:"yaml"`
	Expected any    `json:"expected"`
}

type yamlConformanceFixture struct {
	Cases []yamlConformanceCase `json:"cases"`
}

func loadYAMLConformanceFixture(t *testing.T) *yamlConformanceFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(yamlConformanceFixturePath))
	require.NoError(t, err)
	fixture := &yamlConformanceFixture{}
	require.NoError(t, json.Unmarshal(data, fixture))
	require.NotEmpty(t, fixture.Cases)
	return fixture
}

// TestYAMLConformance reads the cases shared with evaluation/typescript, so
// both implementations convert YAML variations to the same JSON values.
func TestYAMLConformance(t *testing.T) {
	t.Parallel()
	fixture := loadYAMLConformanceFixture(t)
	for _, tc := range fixture.Cases {
		t.Run(tc.Desc, func(t *testing.T) {
			t.Parallel()
			feature := &ftproto.Feature{
				Id:            "yaml-conformance-feature",
				Name:          "YAML Conformance Feature",
				Version:       1,
				Enabled:       true,
				VariationType: ftproto.Feature_YAML,
				Variations: []*ftproto.Variation{
					{
						Id:    "yaml-var",
						Name:  "YAML Variation",
						Value: tc.YAML,
					},
				},
				DefaultStrategy: &ftproto.Strategy{
					Type: ftproto.Strategy_FIXED,
					FixedStrategy: &ftproto.FixedStrategy{
						Variation: "yaml-var",
					},
				},
			}
			evaluator := NewEvaluator()
			res, err := evaluator.EvaluateFeatures(
				[]*ftproto.Feature{feature},
				&userproto.User{Id: "user-1"},
				map[string][]*ftproto.SegmentUser{},
				nil,
				"",
			)
			require.NoError(t, err)
			require.Len(t, res.Evaluations, 1)

			var actual any
			require.NoError(t, json.Unmarshal([]byte(res.Evaluations[0].VariationValue), &actual))
			assert.Equal(t, tc.Expected, actual)
			assert.Equal(t, res.Evaluations[0].VariationValue, res.Evaluations[0].Variation.Value)
		})
	}
}
