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

package authz

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
)

// Outcomes of a shadow decision, compared with what the handler answered.
const (
	outcomeAgree      = "agree"
	outcomeWouldDeny  = "would_deny"
	outcomeWouldAllow = "would_allow"
	outcomeNoRule     = "no_rule"
	outcomeFailed     = "failed"
)

var (
	registerMetricsOnce sync.Once

	// shadowDecisionsCounter counts the shadow decisions by method and outcome,
	// so that a service is enforced once its would_deny and would_allow stay at zero.
	shadowDecisionsCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "bucketeer",
			Subsystem: "authz",
			Name:      "shadow_decisions_total",
			Help: "Total number of shadow authorization decisions by method and outcome: " +
				"agree, would_deny, would_allow, no_rule or failed.",
		}, []string{"method", "outcome"})
)

// RegisterMetrics registers the authz metrics. Safe to call more than once.
func RegisterMetrics(r metrics.Registerer) {
	registerMetricsOnce.Do(func() {
		r.MustRegister(shadowDecisionsCounter)
	})
}
