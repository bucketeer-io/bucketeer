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

package stopper

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
)

const (
	causeLabelFlagTrigger        = "flag_trigger"
	causeLabelAutoOperation      = "auto_operation"
	causeLabelProgressiveRollout = "progressive_rollout"

	// stepList is a failure to list the experiments of the flag: none of them
	// was stopped.
	stepList = "list"
	// stepStop is a failure to stop one experiment.
	stepStop = "stop"
)

var (
	registerOnce sync.Once

	// stopFailedCounter counts the failures that left an experiment running
	// after a flag trigger, an auto operation or a progressive rollout
	// changed its flag. Such a failure is not reported to the caller, so this
	// counter and the error log are the only places where it shows.
	stopFailedCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "experiment",
			Name:      "stop_on_flag_change_failed_total",
			Help:      "Total number of failures to stop an experiment after its feature flag was changed",
		}, []string{"cause", "step"})
)

// RegisterMetrics registers the stopper metrics. Safe to call more than once.
func RegisterMetrics(r metrics.Registerer) {
	registerOnce.Do(func() {
		r.MustRegister(stopFailedCounter)
	})
}
