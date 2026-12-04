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

package processor

import (
	"errors"
	"fmt"
)

var (
	errAuditLogInvalidConfig                     = errors.New("auditLog: invalid config")
	ErrSegmentInvalidConfig                      = errors.New("segment: invalid config")
	ErrSegmentExceededMaxUserIDLength            = fmt.Errorf("segment: max user id length allowed is %d", maxUserIDLength) //nolint:lll
	ErrEvaluationCountInvalidConfig              = errors.New("evaluation count: invalid config")
	ErrEventsDWHPersisterInvalidConfig           = errors.New("eventpersister: invalid config")
	ErrEventsOPSPersisterInvalidConfig           = errors.New("eventpersister: invalid config")
	ErrExperimentNotFound                        = errors.New("eventpersister: experiment not found")
	ErrReasonNil                                 = errors.New("eventpersister: reason is nil")
	ErrEvaluationsAreEmpty                       = errors.New("eventpersister: evaluations are empty")
	ErrEvaluationEventIssuedAfterExperimentEnded = errors.New("eventpersister: evaluation event issued after experiment ended") //nolint:lll
	// ErrEvaluationEventHeldOut is returned when the evaluation event has the
	// HOLDOUT reason. The experiment of the flag does not count such a user.
	ErrEvaluationEventHeldOut = errors.New("eventpersister: evaluation event of a held-out user")
	// ErrEvaluationEventNotEnrolled is returned when the only experiments that
	// have the flag version of the evaluation event are bound to one strategy
	// of the flag, and none of them counts the event: another strategy served
	// the user, the user is outside the audience of the bound strategy, or
	// the event is outside the window of the experiment.
	ErrEvaluationEventNotEnrolled = errors.New("eventpersister: evaluation event is not enrolled in an experiment")
	// errMeasuredHoldoutGroupsChanged is returned when the measured holdout
	// groups read from the storage were replaced in the cache by a list read
	// later, and that list cannot be used either. The events are retried.
	errMeasuredHoldoutGroupsChanged = errors.New(
		"eventpersister: the measured holdout groups changed while they were read",
	)
	// errGoalEventEvaluationNotFound is returned for a goal event that was
	// linked to nothing yet and is stored for the retry processor.
	errGoalEventEvaluationNotFound = errors.New(
		"eventpersister: no evaluation found to link the goal event, it is stored for a retry")
	ErrFailedToEvaluateUser   = errors.New("eventpersister: failed to evaluate user")
	ErrAutoOpsRuleNotFound    = errors.New("eventpersister: auto ops rule not found")
	ErrFeatureEmptyList       = errors.New("eventpersister: list feature returned empty")
	ErrFeatureVersionNotFound = errors.New("eventpersister: feature version not found")
	ErrUnknownEvent           = errors.New("metricsevent persister: unknown metrics event")
	ErrInvalidDuration        = errors.New("metricsevent persister: invalid duration")
	ErrUnknownApiId           = errors.New("metricsevent persister: unknown api id")
)
