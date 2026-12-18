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

package domain

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

func TestIterationsAsExperiments(t *testing.T) {
	t.Parallel()
	now := time.Unix(10*24*3600, 0)
	day := int64(24 * 3600)
	nowSec := now.Unix()
	running := func(seq, version int32, startAt int64) *experimentproto.ExperimentIteration {
		return &experimentproto.ExperimentIteration{
			Sequence: seq, FeatureVersion: version, Status: experimentproto.Experiment_RUNNING,
			StartAt: startAt, StopAt: nowSec + day,
		}
	}
	stopped := func(seq, version int32, startAt, stoppedAt int64) *experimentproto.ExperimentIteration {
		return &experimentproto.ExperimentIteration{
			Sequence: seq, FeatureVersion: version, Status: experimentproto.Experiment_FORCE_STOPPED,
			StartAt: startAt, StopAt: nowSec + day, StoppedAt: stoppedAt,
		}
	}
	type expectedExperiment struct {
		version         int32
		startAt, stopAt int64
	}
	patterns := []struct {
		desc       string
		iterations []*experimentproto.ExperimentIteration
		expected   []expectedExperiment
		same       bool
	}{
		{
			desc:     "no iterations",
			expected: []expectedExperiment{{3, nowSec - 5*day, nowSec + day}},
			same:     true,
		},
		{
			desc:       "one iteration like the experiment",
			iterations: []*experimentproto.ExperimentIteration{running(1, 3, nowSec-5*day)},
			expected:   []expectedExperiment{{3, nowSec - 5*day, nowSec + day}},
			same:       true,
		},
		{
			desc: "each iteration, newest first",
			iterations: []*experimentproto.ExperimentIteration{
				stopped(1, 1, nowSec-5*day, nowSec-day),
				running(2, 3, nowSec-day),
			},
			expected: []expectedExperiment{
				{3, nowSec - day, nowSec + day},
				{1, nowSec - 5*day, nowSec - day},
			},
		},
		{
			desc: "a running iteration with MaxInt64 as its stopped time ends at its stop time",
			iterations: []*experimentproto.ExperimentIteration{
				stopped(1, 1, nowSec-5*day, nowSec-day),
				{
					Sequence: 2, FeatureVersion: 3, Status: experimentproto.Experiment_RUNNING,
					StartAt: nowSec - day, StopAt: nowSec + day, StoppedAt: math.MaxInt64,
				},
			},
			expected: []expectedExperiment{
				{3, nowSec - day, nowSec + day},
				{1, nowSec - 5*day, nowSec - day},
			},
		},
		{
			desc: "an iteration stopped before the late-event window is left out",
			iterations: []*experimentproto.ExperimentIteration{
				stopped(1, 1, nowSec-5*day, nowSec-3*day),
				running(2, 3, nowSec-3*day),
			},
			expected: []expectedExperiment{{3, nowSec - 3*day, nowSec + day}},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			exp := &experimentproto.Experiment{
				Id: "exp-1", FeatureVersion: 3, StartAt: nowSec - 5*day, StopAt: nowSec + day,
				Iterations: p.iterations,
			}
			actual := IterationsAsExperiments(exp, now)
			require.Len(t, actual, len(p.expected))
			for i, e := range p.expected {
				assert.Equal(t, e, expectedExperiment{actual[i].FeatureVersion, actual[i].StartAt, actual[i].StopAt}, "experiment %d", i)
				assert.Equal(t, "exp-1", actual[i].Id)
			}
			if p.same {
				assert.Same(t, exp, actual[0])
			} else {
				assert.Empty(t, actual[0].Iterations)
			}
		})
	}
}
