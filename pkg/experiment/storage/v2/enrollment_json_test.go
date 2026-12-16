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

package v2

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	goproto "google.golang.org/protobuf/proto"

	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestEnrollmentJSONValue(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc       string
		enrollment *proto.Enrollment
		// expected is the JSON written, or empty for NULL.
		expected string
	}{
		{
			desc:       "no enrollment is written as NULL",
			enrollment: nil,
			expected:   "",
		},
		{
			desc:       "an enrollment whose fields are all empty is still written",
			enrollment: &proto.Enrollment{},
			expected:   `{}`,
		},
		{
			desc: "an enrollment on a rule",
			enrollment: &proto.Enrollment{
				RuleId:       "rule-1",
				SamplingSeed: "seed-1",
				RolloutStrategy: &featureproto.RolloutStrategy{
					Variations: []*featureproto.RolloutStrategy_Variation{
						{Variation: "variation-a", Weight: 30000},
						{Variation: "variation-b", Weight: 70000},
					},
					Audience: &featureproto.Audience{Percentage: 10, DefaultVariation: "variation-a"},
				},
			},
			expected: `{
				"rule_id": "rule-1",
				"sampling_seed": "seed-1",
				"rollout_strategy": {
					"variations": [
						{"variation": "variation-a", "weight": 30000},
						{"variation": "variation-b", "weight": 70000}
					],
					"audience": {"percentage": 10, "default_variation": "variation-a"}
				}
			}`,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			value, err := EnrollmentJSON{Val: p.enrollment}.Value()
			require.NoError(t, err)
			if p.expected == "" {
				assert.Nil(t, value)
				return
			}
			bytes, ok := value.([]byte)
			require.True(t, ok)
			assert.True(t, json.Valid(bytes))
			assert.JSONEq(t, p.expected, string(bytes))
		})
	}
}

func TestEnrollmentJSONScanner(t *testing.T) {
	t.Parallel()
	enrollment := &proto.Enrollment{
		RuleId:       "rule-1",
		SamplingSeed: "seed-1",
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a", Weight: 30000},
				{Variation: "variation-b", Weight: 70000},
			},
			Audience: &featureproto.Audience{Percentage: 10, DefaultVariation: "variation-a"},
		},
	}
	written, err := EnrollmentJSON{Val: enrollment}.Value()
	require.NoError(t, err)

	patterns := []struct {
		desc        string
		src         interface{}
		expected    *proto.Enrollment
		expectedErr bool
	}{
		{
			desc:     "NULL is no enrollment",
			src:      nil,
			expected: nil,
		},
		{
			desc:     "an empty object is an enrollment",
			src:      []byte(`{}`),
			expected: &proto.Enrollment{},
		},
		{
			desc:     "what was written is read back",
			src:      written,
			expected: enrollment,
		},
		{
			desc:     "a string source",
			src:      string(written.([]byte)),
			expected: enrollment,
		},
		{
			desc:     "a field that is not known is ignored",
			src:      []byte(`{"rule_id": "rule-1", "added_later": true}`),
			expected: &proto.Enrollment{RuleId: "rule-1"},
		},
		{
			desc:        "a source of another type",
			src:         1,
			expectedErr: true,
		},
		{
			desc:        "a source that is not JSON",
			src:         []byte(`{`),
			expectedErr: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			// A value from a row scanned before must not be kept.
			actual := &proto.Enrollment{RuleId: "from-another-row"}
			err := EnrollmentJSONScanner{Val: &actual}.Scan(p.src)
			if p.expectedErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			if p.expected == nil {
				assert.Nil(t, actual)
				return
			}
			assert.True(t, goproto.Equal(p.expected, actual), "expected %v, actual %v", p.expected, actual)
		})
	}
}
