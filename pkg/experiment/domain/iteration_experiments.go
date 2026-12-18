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
	"time"

	pb "google.golang.org/protobuf/proto"

	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// IterationsAsExperiments returns the experiment once per iteration whose events may
// still arrive, newest first, each with the flag version, period and
// enrollment of that iteration. Late events of an earlier iteration keep
// linking after a new one changed the flag version. An experiment whose
// iterations are not listed is returned as it is.
func IterationsAsExperiments(exp *experimentproto.Experiment, now time.Time) []*experimentproto.Experiment {
	if len(exp.Iterations) == 0 {
		return []*experimentproto.Experiment{exp}
	}
	oldest := now.Add(-StoppedExperimentEventWindow).Unix()
	result := make([]*experimentproto.Experiment, 0, len(exp.Iterations))
	for i := len(exp.Iterations) - 1; i >= 0; i-- {
		it := exp.Iterations[i]
		stopAt := it.StopAt
		// A running iteration may carry MaxInt64 as its stopped time.
		if it.StoppedAt > 0 {
			stopAt = min(it.StopAt, it.StoppedAt)
			if stopAt < oldest {
				continue
			}
		}
		if sameAsExperiment(exp, it, stopAt) {
			result = append(result, exp)
			continue
		}
		copied := pb.Clone(exp).(*experimentproto.Experiment)
		copied.Iterations = nil
		copied.FeatureVersion = it.FeatureVersion
		copied.StartAt = it.StartAt
		copied.StopAt = stopAt
		copied.Enrollment = it.Enrollment
		result = append(result, copied)
	}
	return result
}

func sameAsExperiment(exp *experimentproto.Experiment, it *experimentproto.ExperimentIteration, stopAt int64) bool {
	return exp.FeatureVersion == it.FeatureVersion &&
		exp.StartAt == it.StartAt &&
		exp.StopAt == stopAt &&
		pb.Equal(exp.Enrollment, it.Enrollment)
}

// FlattenIterationsAsExperiments is IterationsAsExperiments of each experiment, in one list.
func FlattenIterationsAsExperiments(exps []*experimentproto.Experiment, now time.Time) []*experimentproto.Experiment {
	result := make([]*experimentproto.Experiment, 0, len(exps))
	for _, exp := range exps {
		result = append(result, IterationsAsExperiments(exp, now)...)
	}
	return result
}
