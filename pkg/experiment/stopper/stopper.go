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

// Package stopper stops the running experiments of a feature flag whose
// state was changed by something that an experiment does not block.
//
// A running experiment locks its flag against updates from the console and
// the API, but a flag trigger and an auto operation still enable and disable
// it: they exist to react to an incident and must not be held back. An
// experiment whose flag was switched under it no longer measures what it was
// set up to measure, so it is stopped instead. A waiting experiment has not
// started measuring and is left as it is.
//
// A progressive rollout is different: it cannot be created on a flag that
// has a waiting or running experiment, and such an experiment cannot be
// created on a flag that has a progressive rollout. The two checks are not
// made in one step with the writes, though, so a rollout and an experiment
// that are created at the same moment can end up on the same flag. A step of
// such a rollout changes the flag under the experiment, which is then stopped
// for the same reason.
package stopper

import (
	"context"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"

	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// Cause is what changed the flag.
type Cause int

const (
	// CauseFlagTrigger is a flag trigger called through its webhook URL.
	CauseFlagTrigger Cause = iota
	// CauseAutoOperation is an auto operation: a schedule or an event rate rule.
	CauseAutoOperation
	// CauseProgressiveRollout is a step of a progressive rollout, which
	// changes the default strategy of the flag and can enable the flag.
	CauseProgressiveRollout
)

const (
	// The comments are recorded in the audit log entry of the stop, where they
	// tell a stop caused by a flag change from a stop requested by a user.
	commentFlagTrigger        = "Stopped because a flag trigger changed the feature flag"
	commentAutoOperation      = "Stopped because an auto operation changed the feature flag"
	commentProgressiveRollout = "Stopped because a progressive rollout changed the feature flag"

	// stopTimeout bounds the whole stop. The flag change is already committed
	// when the stop starts, so the caller's own deadline no longer applies.
	stopTimeout = 15 * time.Second
)

func (c Cause) comment() string {
	switch c {
	case CauseFlagTrigger:
		return commentFlagTrigger
	case CauseProgressiveRollout:
		return commentProgressiveRollout
	default:
		return commentAutoOperation
	}
}

func (c Cause) label() string {
	switch c {
	case CauseFlagTrigger:
		return causeLabelFlagTrigger
	case CauseProgressiveRollout:
		return causeLabelProgressiveRollout
	default:
		return causeLabelAutoOperation
	}
}

// ExperimentClient is the part of the experiment service client that the stop
// uses.
type ExperimentClient interface {
	ListExperiments(
		ctx context.Context,
		in *experimentproto.ListExperimentsRequest,
		opts ...grpc.CallOption,
	) (*experimentproto.ListExperimentsResponse, error)
	UpdateExperiment(
		ctx context.Context,
		in *experimentproto.UpdateExperimentRequest,
		opts ...grpc.CallOption,
	) (*experimentproto.UpdateExperimentResponse, error)
}

// FlagChange is a committed change of a feature flag.
type FlagChange struct {
	EnvironmentID string
	FeatureID     string
	// Version is the version of the flag after the change.
	Version int32
	Cause   Cause
}

// Stop force-stops every running experiment that the flag had when it
// changed, the same way a user stops an experiment before its end. A waiting
// experiment is left waiting.
//
// Call it only after the flag change is committed, and only when the change
// was a real one: a write that left the flag as it was stops nothing.
//
// It returns nothing on purpose. The flag change is the operation that was
// asked for and it is already done, so a failure here must neither fail nor
// undo it. A failure is logged and counted, and the experiment keeps running
// until someone stops it.
//
// Two kinds of experiment are left alone:
//   - An experiment whose kind is HOLDOUT. It is internal to a holdout group,
//     which spans many flags and owns the lifecycle of that experiment.
//   - An experiment that holds the version the change committed, or a later
//     one. A running experiment holds the version its start took, so one at
//     this version or later started after the change and the flag did not
//     change under it.
func Stop(
	ctx context.Context,
	client ExperimentClient,
	logger *zap.Logger,
	change FlagChange,
) {
	environmentID, featureID, cause := change.EnvironmentID, change.FeatureID, change.Cause
	// The request that changed the flag may be cancelled right after its
	// commit. The stop still has to run.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()

	resp, err := client.ListExperiments(ctx, &experimentproto.ListExperimentsRequest{
		FeatureId:     featureID,
		EnvironmentId: environmentID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	})
	if err != nil {
		stopFailedCounter.WithLabelValues(cause.label(), stepList).Inc()
		logger.Error(
			"Failed to list the experiments to stop after a flag change. They keep running",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", featureID),
				zap.String("cause", cause.label()),
			)...,
		)
		return
	}
	for _, e := range resp.Experiments {
		// The list is already filtered. The kind and the status are checked
		// again so that a holdout experiment or a finished experiment is never
		// touched, whatever the list returns.
		if e.Kind != experimentproto.Experiment_KIND_EXPERIMENT {
			continue
		}
		if e.Status != experimentproto.Experiment_RUNNING {
			continue
		}
		// A running experiment holds the flag version its start took. One at
		// the version of this change, or a later one, started after it.
		if e.FeatureVersion >= change.Version {
			continue
		}
		_, err := client.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
			Id:            e.Id,
			EnvironmentId: environmentID,
			Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
				Status: experimentproto.Experiment_FORCE_STOPPED,
			},
			Comment: cause.comment(),
		})
		if err != nil {
			// One failure does not keep the other experiments from being stopped.
			stopFailedCounter.WithLabelValues(cause.label(), stepStop).Inc()
			logger.Error(
				"Failed to stop the experiment after a flag change. It keeps running",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", environmentID),
					zap.String("featureId", featureID),
					zap.String("experimentId", e.Id),
					zap.String("cause", cause.label()),
				)...,
			)
			continue
		}
		logger.Info(
			"Stopped the experiment after a flag change",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("environmentId", environmentID),
				zap.String("featureId", featureID),
				zap.String("experimentId", e.Id),
				zap.String("cause", cause.label()),
			)...,
		)
	}
}
