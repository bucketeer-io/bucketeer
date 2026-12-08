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
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc"

	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	testEnvironmentID = "env-id"
	testFeatureID     = "feature-id"
	// The version of the flag after the change. The experiments of the tests
	// have no version, which stands for any version before the change.
	testFeatureVersion = int32(5)
)

// flagChange is a change that left the flag at testFeatureVersion.
func flagChange(cause Cause) FlagChange {
	return FlagChange{
		EnvironmentID: testEnvironmentID,
		FeatureID:     testFeatureID,
		Version:       testFeatureVersion,
		Cause:         cause,
	}
}

// listRequest is the only list the stop may make: the waiting and running
// experiments of the flag in the environment, without the holdout ones.
func listRequest() *experimentproto.ListExperimentsRequest {
	return &experimentproto.ListExperimentsRequest{
		FeatureId:     testFeatureID,
		EnvironmentId: testEnvironmentID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	}
}

// stopRequest is the request that stops one experiment: a forced stop, as a
// user makes it, with the comment that names the cause.
func stopRequest(id, comment string) *experimentproto.UpdateExperimentRequest {
	return &experimentproto.UpdateExperimentRequest{
		Id:            id,
		EnvironmentId: testEnvironmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_FORCE_STOPPED,
		},
		Comment: comment,
	}
}

func failures(cause, step string) float64 {
	return testutil.ToFloat64(stopFailedCounter.WithLabelValues(cause, step))
}

func TestStop(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		cause       Cause
		experiments []*experimentproto.Experiment
		// stopped lists the experiments that must be stopped, in order. An
		// experiment that is not listed must not be touched: the mock rejects
		// a call it does not expect.
		stopped []string
		comment string
	}{
		{
			desc:        "no experiment: nothing is stopped",
			cause:       CauseFlagTrigger,
			experiments: nil,
			stopped:     nil,
		},
		{
			desc:  "a flag trigger stops the waiting and the running experiment",
			cause: CauseFlagTrigger,
			experiments: []*experimentproto.Experiment{
				{Id: "waiting", Status: experimentproto.Experiment_WAITING},
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			},
			stopped: []string{"waiting", "running"},
			comment: "Stopped because a flag trigger changed the feature flag",
		},
		{
			desc:  "an auto operation stops the experiment and is named as the cause",
			cause: CauseAutoOperation,
			experiments: []*experimentproto.Experiment{
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			},
			stopped: []string{"running"},
			comment: "Stopped because an auto operation changed the feature flag",
		},
		{
			desc:  "a progressive rollout stops the experiment and is named as the cause",
			cause: CauseProgressiveRollout,
			experiments: []*experimentproto.Experiment{
				{Id: "waiting", Status: experimentproto.Experiment_WAITING},
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			},
			stopped: []string{"waiting", "running"},
			comment: "Stopped because a progressive rollout changed the feature flag",
		},
		{
			// The list is asked for flag experiments only. Should a holdout
			// experiment come back all the same, it is still left alone.
			desc:  "a holdout experiment is never stopped",
			cause: CauseFlagTrigger,
			experiments: []*experimentproto.Experiment{
				{
					Id:     "holdout",
					Status: experimentproto.Experiment_RUNNING,
					Kind:   experimentproto.Experiment_HOLDOUT,
				},
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			},
			stopped: []string{"running"},
			comment: "Stopped because a flag trigger changed the feature flag",
		},
		{
			// An experiment can be created between the commit of the change
			// and the stop. It has the version that the change committed, so
			// the flag did not change under it.
			desc:  "an experiment created on the changed flag is not stopped",
			cause: CauseFlagTrigger,
			experiments: []*experimentproto.Experiment{
				{
					Id:             "created-before",
					Status:         experimentproto.Experiment_RUNNING,
					FeatureVersion: testFeatureVersion - 1,
				},
				{
					Id:             "created-after",
					Status:         experimentproto.Experiment_WAITING,
					FeatureVersion: testFeatureVersion,
				},
				{
					Id:             "created-after-a-later-change",
					Status:         experimentproto.Experiment_WAITING,
					FeatureVersion: testFeatureVersion + 1,
				},
			},
			stopped: []string{"created-before"},
			comment: "Stopped because a flag trigger changed the feature flag",
		},
		{
			desc:  "an experiment that is already stopped is not stopped again",
			cause: CauseAutoOperation,
			experiments: []*experimentproto.Experiment{
				{Id: "stopped", Status: experimentproto.Experiment_STOPPED},
				{Id: "force-stopped", Status: experimentproto.Experiment_FORCE_STOPPED},
			},
			stopped: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			client := experimentclientmock.NewMockClient(mockController)
			client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(
				&experimentproto.ListExperimentsResponse{Experiments: p.experiments}, nil,
			)
			var calls []any
			for _, id := range p.stopped {
				calls = append(calls, client.EXPECT().UpdateExperiment(
					gomock.Any(), stopRequest(id, p.comment),
				).Return(&experimentproto.UpdateExperimentResponse{}, nil))
			}
			gomock.InOrder(calls...)

			Stop(context.Background(), client, zap.NewNop(), flagChange(p.cause))
		})
	}
}

// The request that changed the flag may be cancelled as soon as the change is
// committed. The stop must still reach the experiment service.
func TestStopRunsAfterTheCallerIsCancelled(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	client := experimentclientmock.NewMockClient(mockController)
	client.EXPECT().ListExperiments(gomock.Any(), listRequest()).DoAndReturn(
		func(
			ctx context.Context,
			_ *experimentproto.ListExperimentsRequest,
			_ ...grpc.CallOption,
		) (*experimentproto.ListExperimentsResponse, error) {
			require.NoError(t, ctx.Err())
			return &experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			}}, nil
		},
	)
	client.EXPECT().UpdateExperiment(gomock.Any(), gomock.Any()).DoAndReturn(
		func(
			ctx context.Context,
			_ *experimentproto.UpdateExperimentRequest,
			_ ...grpc.CallOption,
		) (*experimentproto.UpdateExperimentResponse, error) {
			require.NoError(t, ctx.Err())
			// The stop is still bounded by its own deadline.
			_, ok := ctx.Deadline()
			assert.True(t, ok)
			return &experimentproto.UpdateExperimentResponse{}, nil
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	Stop(ctx, client, zap.NewNop(), flagChange(CauseFlagTrigger))
}

// The tests below read the failure counter, which is shared by the package,
// so they do not run in parallel with each other.

// Stop returns nothing, so a failure cannot reach the caller and cannot fail
// the flag change. What is left to check is that the failure is counted and
// that nothing is stopped blindly.
func TestStopCountsAListFailure(t *testing.T) {
	mockController := gomock.NewController(t)
	client := experimentclientmock.NewMockClient(mockController)
	client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(nil, errors.New("unavailable"))
	// No experiment is known, so UpdateExperiment must not be called.

	listBefore := failures(causeLabelAutoOperation, stepList)
	stopBefore := failures(causeLabelAutoOperation, stepStop)
	otherCauseBefore := failures(causeLabelFlagTrigger, stepList)

	Stop(context.Background(), client, zap.NewNop(), flagChange(CauseAutoOperation))

	assert.Equal(t, listBefore+1, failures(causeLabelAutoOperation, stepList))
	assert.Equal(t, stopBefore, failures(causeLabelAutoOperation, stepStop))
	assert.Equal(t, otherCauseBefore, failures(causeLabelFlagTrigger, stepList))
}

// One experiment that cannot be stopped does not keep the next one running.
func TestStopCountsAStopFailureAndGoesOn(t *testing.T) {
	mockController := gomock.NewController(t)
	client := experimentclientmock.NewMockClient(mockController)
	client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(
		&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{
			{Id: "first", Status: experimentproto.Experiment_RUNNING},
			{Id: "second", Status: experimentproto.Experiment_WAITING},
			{Id: "third", Status: experimentproto.Experiment_RUNNING},
		}}, nil,
	)
	comment := "Stopped because a flag trigger changed the feature flag"
	gomock.InOrder(
		client.EXPECT().UpdateExperiment(gomock.Any(), stopRequest("first", comment)).
			Return(nil, errors.New("unavailable")),
		client.EXPECT().UpdateExperiment(gomock.Any(), stopRequest("second", comment)).
			Return(&experimentproto.UpdateExperimentResponse{}, nil),
		client.EXPECT().UpdateExperiment(gomock.Any(), stopRequest("third", comment)).
			Return(nil, errors.New("unavailable")),
	)

	listBefore := failures(causeLabelFlagTrigger, stepList)
	stopBefore := failures(causeLabelFlagTrigger, stepStop)

	Stop(context.Background(), client, zap.NewNop(), flagChange(CauseFlagTrigger))

	assert.Equal(t, listBefore, failures(causeLabelFlagTrigger, stepList))
	assert.Equal(t, stopBefore+2, failures(causeLabelFlagTrigger, stepStop))
}

// A failure after a progressive rollout is counted under its own cause, for
// the list and for the stop.
func TestStopCountsTheFailuresOfAProgressiveRolloutUnderItsCause(t *testing.T) {
	mockController := gomock.NewController(t)
	client := experimentclientmock.NewMockClient(mockController)
	gomock.InOrder(
		client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(nil, errors.New("unavailable")),
		client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(
			&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{
				{Id: "running", Status: experimentproto.Experiment_RUNNING},
			}}, nil,
		),
		client.EXPECT().UpdateExperiment(
			gomock.Any(),
			stopRequest("running", "Stopped because a progressive rollout changed the feature flag"),
		).Return(nil, errors.New("unavailable")),
	)

	listBefore := failures(causeLabelProgressiveRollout, stepList)
	stopBefore := failures(causeLabelProgressiveRollout, stepStop)
	autoOperationListBefore := failures(causeLabelAutoOperation, stepList)
	autoOperationStopBefore := failures(causeLabelAutoOperation, stepStop)
	flagTriggerListBefore := failures(causeLabelFlagTrigger, stepList)
	flagTriggerStopBefore := failures(causeLabelFlagTrigger, stepStop)

	// The first call cannot list the experiments, the second cannot stop one.
	Stop(context.Background(), client, zap.NewNop(), flagChange(CauseProgressiveRollout))
	Stop(context.Background(), client, zap.NewNop(), flagChange(CauseProgressiveRollout))

	assert.Equal(t, listBefore+1, failures(causeLabelProgressiveRollout, stepList))
	assert.Equal(t, stopBefore+1, failures(causeLabelProgressiveRollout, stepStop))
	assert.Equal(t, autoOperationListBefore, failures(causeLabelAutoOperation, stepList))
	assert.Equal(t, autoOperationStopBefore, failures(causeLabelAutoOperation, stepStop))
	assert.Equal(t, flagTriggerListBefore, failures(causeLabelFlagTrigger, stepList))
	assert.Equal(t, flagTriggerStopBefore, failures(causeLabelFlagTrigger, stepStop))
}

// The label is what dashboards and alerts filter on.
func TestCauseLabels(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "flag_trigger", CauseFlagTrigger.label())
	assert.Equal(t, "auto_operation", CauseAutoOperation.label())
	assert.Equal(t, "progressive_rollout", CauseProgressiveRollout.label())
}

func TestStopCountsNothingOnSuccess(t *testing.T) {
	mockController := gomock.NewController(t)
	client := experimentclientmock.NewMockClient(mockController)
	client.EXPECT().ListExperiments(gomock.Any(), listRequest()).Return(
		&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{
			{Id: "running", Status: experimentproto.Experiment_RUNNING},
		}}, nil,
	)
	client.EXPECT().UpdateExperiment(gomock.Any(), gomock.Any()).
		Return(&experimentproto.UpdateExperimentResponse{}, nil)

	listBefore := failures(causeLabelAutoOperation, stepList)
	stopBefore := failures(causeLabelAutoOperation, stepStop)

	Stop(context.Background(), client, zap.NewNop(), flagChange(CauseAutoOperation))

	assert.Equal(t, listBefore, failures(causeLabelAutoOperation, stepList))
	assert.Equal(t, stopBefore, failures(causeLabelAutoOperation, stepStop))
}

func TestRegisterMetrics(t *testing.T) {
	t.Parallel()
	registry := prometheus.NewRegistry()
	RegisterMetrics(registry)
	// A second call must not panic on a collector that is already registered.
	RegisterMetrics(registry)
	RegisterMetrics(prometheus.NewRegistry())
}

// The name is what dashboards and alerts refer to.
func TestFailureCounterName(t *testing.T) {
	registry := prometheus.NewRegistry()
	require.NoError(t, registry.Register(stopFailedCounter))
	// Reading a label creates its series.
	failures(causeLabelFlagTrigger, stepStop)
	count, err := testutil.GatherAndCount(registry, "bucketeer_experiment_stop_on_flag_change_failed_total")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, 1)
}
