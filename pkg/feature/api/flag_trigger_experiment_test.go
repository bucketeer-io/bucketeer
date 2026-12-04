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

package api

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/stopper"
	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	databasemock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	triggerTestFeatureID = "feature-id"
	triggerTestEnvID     = "env-id"
	// triggerTestVersionBefore is the version of the flag before the trigger
	// changes it. The change commits the next one.
	triggerTestVersionBefore = int32(3)

	// commentStoppedByFlagTrigger is the comment that the audit log entry of
	// a stop caused by a flag trigger carries.
	commentStoppedByFlagTrigger = "Stopped because a flag trigger changed the feature flag"
)

// experimentsOfTriggeredFlagRequest is the only list the trigger may make:
// the waiting and running experiments of the flag in the environment,
// without the ones that belong to a holdout group.
func experimentsOfTriggeredFlagRequest() *experimentproto.ListExperimentsRequest {
	return &experimentproto.ListExperimentsRequest{
		FeatureId:     triggerTestFeatureID,
		EnvironmentId: triggerTestEnvID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	}
}

func expectExperimentsOfTriggeredFlag(s *FeatureService, experiments ...*experimentproto.Experiment) *gomock.Call {
	return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
		gomock.Any(), experimentsOfTriggeredFlagRequest(),
	).Return(&experimentproto.ListExperimentsResponse{Experiments: experiments}, nil)
}

// expectStopByFlagTrigger expects the forced stop of one experiment, as a
// user makes it, with the comment that names the flag trigger as the cause.
func expectStopByFlagTrigger(s *FeatureService, id string, err error) *gomock.Call {
	return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().UpdateExperiment(
		gomock.Any(),
		&experimentproto.UpdateExperimentRequest{
			Id:            id,
			EnvironmentId: triggerTestEnvID,
			Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
				Status: experimentproto.Experiment_FORCE_STOPPED,
			},
			Comment: commentStoppedByFlagTrigger,
		},
	).Return(&experimentproto.UpdateExperimentResponse{}, err)
}

func newTriggeredFeature(enabled bool) *domain.Feature {
	f := makeFeature(triggerTestFeatureID)
	f.Version = triggerTestVersionBefore
	f.Enabled = enabled
	return f
}

// experimentOfTriggeredFlag is an experiment that the flag had before the
// trigger changed it.
func experimentOfTriggeredFlag(id string, status experimentproto.Experiment_Status) *experimentproto.Experiment {
	return &experimentproto.Experiment{Id: id, Status: status, FeatureVersion: triggerTestVersionBefore}
}

// expectTriggeredFlagChange makes the trigger change the flag from the given
// state and commit. It returns the commit and the publish of the flag event,
// so that a case can place the stop after them.
func expectTriggeredFlagChange(s *FeatureService, enabledBefore bool) (commit, publish *gomock.Call) {
	commit = s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
	s.featureStorage.(*mock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
		gomock.Any(), triggerTestFeatureID, triggerTestEnvID,
	).Return(newTriggeredFeature(enabledBefore), nil)
	s.featureStorage.(*mock.MockFeatureStorage).EXPECT().UpdateFeature(
		gomock.Any(), gomock.Any(), triggerTestEnvID,
	).Return(nil)
	publish = s.domainPublisher.(*publishermock.MockPublisher).EXPECT().Publish(
		gomock.Any(), gomock.Any(),
	).Return(nil)
	return commit, publish
}

// expectTriggeredFlagChangeNotCommitted makes the trigger write the flag and
// then fail to commit.
func expectTriggeredFlagChangeNotCommitted(s *FeatureService, commitErr error) {
	s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		if err := fn(ctx); err != nil {
			return err
		}
		return commitErr
	})
	s.featureStorage.(*mock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
		gomock.Any(), triggerTestFeatureID, triggerTestEnvID,
	).Return(newTriggeredFeature(true), nil)
	s.featureStorage.(*mock.MockFeatureStorage).EXPECT().UpdateFeature(
		gomock.Any(), gomock.Any(), triggerTestEnvID,
	).Return(nil)
}

// updateEnableFeature does not stop the experiments itself: the mock of the
// experiment client has no expectation in these cases. It reports the change
// it committed, and the webhook stops the experiments with it.
func TestUpdateEnableFeatureReportsTheFlagChange(t *testing.T) {
	t.Parallel()
	errStorage := errors.New("storage")
	errPublish := errors.New("publish")
	committedChange := &stopper.FlagChange{
		EnvironmentID: triggerTestEnvID,
		FeatureID:     triggerTestFeatureID,
		Version:       triggerTestVersionBefore + 1,
		Cause:         stopper.CauseFlagTrigger,
	}

	patterns := []struct {
		desc  string
		setup func(s *FeatureService)
		// enabled is the state the trigger asks for.
		enabled        bool
		expectedChange *stopper.FlagChange
		expectedErr    error
	}{
		{
			desc: "turning the flag off reports the change with the version it committed",
			setup: func(s *FeatureService) {
				expectTriggeredFlagChange(s, true)
			},
			enabled:        false,
			expectedChange: committedChange,
		},
		{
			desc: "turning the flag on reports the change too",
			setup: func(s *FeatureService) {
				expectTriggeredFlagChange(s, false)
			},
			enabled:        true,
			expectedChange: committedChange,
		},
		{
			// The flag change is committed whether or not its event is
			// published, so the change is reported with the error.
			desc: "the flag event cannot be published: the change is still reported",
			setup: func(s *FeatureService) {
				_, publish := expectTriggeredFlagChange(s, true)
				publish.Return(errPublish)
			},
			enabled:        false,
			expectedChange: committedChange,
			expectedErr:    errPublish,
		},
		{
			// The flag is already in the state the trigger asks for, so its
			// version does not change.
			desc: "a trigger that leaves the flag as it is reports no change",
			setup: func(s *FeatureService) {
				s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.featureStorage.(*mock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
					gomock.Any(), triggerTestFeatureID, triggerTestEnvID,
				).Return(newTriggeredFeature(false), nil)
			},
			enabled: false,
		},
		{
			// The flag change is rolled back, so there is nothing to react to.
			desc: "a flag change that is not written reports no change",
			setup: func(s *FeatureService) {
				s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.featureStorage.(*mock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
					gomock.Any(), triggerTestFeatureID, triggerTestEnvID,
				).Return(newTriggeredFeature(true), nil)
				s.featureStorage.(*mock.MockFeatureStorage).EXPECT().UpdateFeature(
					gomock.Any(), gomock.Any(), triggerTestEnvID,
				).Return(errStorage)
			},
			enabled:     false,
			expectedErr: errStorage,
		},
		{
			desc: "a flag change that is not committed reports no change",
			setup: func(s *FeatureService) {
				expectTriggeredFlagChangeNotCommitted(s, errStorage)
			},
			enabled:     false,
			expectedErr: errStorage,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createFeatureServiceNew(mockController)
			p.setup(s)

			change, err := s.updateEnableFeature(
				context.Background(), triggerTestFeatureID, triggerTestEnvID, p.enabled,
			)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expectedChange, change)
		})
	}
}

// The webhook is what a caller of a flag trigger sees. It must answer with a
// success when the flag changed, whatever happened to the experiments.
func TestFlagTriggerWebhookStopsExperiments(t *testing.T) {
	t.Parallel()
	errStop := errors.New("unavailable")
	errStorage := errors.New("storage")
	errPublish := errors.New("publish")

	newTrigger := func(action proto.FlagTrigger_Action) *domain.FlagTrigger {
		return &domain.FlagTrigger{FlagTrigger: &proto.FlagTrigger{
			Id:            "trigger-id",
			FeatureId:     triggerTestFeatureID,
			EnvironmentId: triggerTestEnvID,
			Type:          proto.FlagTrigger_Type_WEBHOOK,
			Action:        action,
			Token:         "test-token",
		}}
	}
	// expectTrigger makes the webhook find the trigger and the flag in the
	// given state.
	expectTrigger := func(s *FeatureService, action proto.FlagTrigger_Action, enabled bool) {
		s.flagTriggerStorage.(*mock.MockFlagTriggerStorage).EXPECT().GetFlagTriggerByToken(
			gomock.Any(), gomock.Any(),
		).Return(newTrigger(action), nil)
		s.featureStorage.(*mock.MockFeatureStorage).EXPECT().GetFeature(
			gomock.Any(), triggerTestFeatureID, triggerTestEnvID,
		).Return(newTriggeredFeature(enabled), nil)
	}
	// expectUsageRecorded makes the webhook record the use of the trigger. It
	// returns the publish of the usage event, which is the last thing the
	// webhook does before the stop.
	expectUsageRecorded := func(s *FeatureService) *gomock.Call {
		s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		s.flagTriggerStorage.(*mock.MockFlagTriggerStorage).EXPECT().UpdateFlagTrigger(
			gomock.Any(), gomock.Any(),
		).Return(nil)
		return s.domainPublisher.(*publishermock.MockPublisher).EXPECT().Publish(
			gomock.Any(), gomock.Any(),
		).Return(nil)
	}

	patterns := []struct {
		desc  string
		setup func(s *FeatureService)
		// expectedErr is the error of the trigger itself. A failure of the
		// stop is never one.
		expectedErr error
	}{
		{
			// The stop comes last. It waits for the experiment service, and
			// it must not delay the flag event or the record of the usage.
			desc: "turning the flag off stops the waiting and the running experiment, after everything else",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				commit, publish := expectTriggeredFlagChange(s, true)
				gomock.InOrder(
					commit,
					publish,
					expectUsageRecorded(s),
					expectExperimentsOfTriggeredFlag(s,
						experimentOfTriggeredFlag("waiting", experimentproto.Experiment_WAITING),
						experimentOfTriggeredFlag("running", experimentproto.Experiment_RUNNING),
					),
					expectStopByFlagTrigger(s, "waiting", nil),
					expectStopByFlagTrigger(s, "running", nil),
				)
			},
		},
		{
			desc: "turning the flag on stops the experiment too",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_ON, false)
				commit, publish := expectTriggeredFlagChange(s, false)
				gomock.InOrder(
					commit,
					publish,
					expectUsageRecorded(s),
					expectExperimentsOfTriggeredFlag(s,
						experimentOfTriggeredFlag("running", experimentproto.Experiment_RUNNING),
					),
					expectStopByFlagTrigger(s, "running", nil),
				)
			},
		},
		{
			desc: "the stop fails: the webhook still succeeds and the next experiment is still stopped",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				expectTriggeredFlagChange(s, true)
				expectUsageRecorded(s)
				expectExperimentsOfTriggeredFlag(s,
					experimentOfTriggeredFlag("first", experimentproto.Experiment_RUNNING),
					experimentOfTriggeredFlag("second", experimentproto.Experiment_RUNNING),
				)
				expectStopByFlagTrigger(s, "first", errStop)
				expectStopByFlagTrigger(s, "second", nil)
			},
		},
		{
			desc: "the experiments cannot be listed: the webhook still succeeds",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				expectTriggeredFlagChange(s, true)
				expectUsageRecorded(s)
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, errStop)
			},
		},
		{
			// The list asks for flag experiments only. Should a holdout
			// experiment come back all the same, it is not stopped: the mock
			// has no expectation for it.
			desc: "a holdout experiment is never stopped",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				expectTriggeredFlagChange(s, true)
				expectUsageRecorded(s)
				expectExperimentsOfTriggeredFlag(s, &experimentproto.Experiment{
					Id:             "holdout",
					Status:         experimentproto.Experiment_RUNNING,
					Kind:           experimentproto.Experiment_HOLDOUT,
					FeatureVersion: triggerTestVersionBefore,
				})
			},
		},
		{
			// An experiment can be created between the commit and the stop.
			// It has the version that the trigger committed, so the flag did
			// not change under it: the mock has no expectation for its stop.
			desc: "an experiment created on the changed flag is not stopped",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_ON, false)
				expectTriggeredFlagChange(s, false)
				expectUsageRecorded(s)
				expectExperimentsOfTriggeredFlag(s,
					experimentOfTriggeredFlag("created-before", experimentproto.Experiment_RUNNING),
					&experimentproto.Experiment{
						Id:             "created-after",
						Status:         experimentproto.Experiment_WAITING,
						FeatureVersion: triggerTestVersionBefore + 1,
					},
				)
				expectStopByFlagTrigger(s, "created-before", nil)
			},
		},
		{
			// The flag change is committed whether or not its event is
			// published, so the experiment is stopped all the same. The
			// webhook fails before it records the usage.
			desc: "the flag event cannot be published: the experiment is still stopped",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				_, publish := expectTriggeredFlagChange(s, true)
				publish.Return(errPublish)
				expectExperimentsOfTriggeredFlag(s,
					experimentOfTriggeredFlag("running", experimentproto.Experiment_RUNNING),
				)
				expectStopByFlagTrigger(s, "running", nil)
			},
			expectedErr: statusTriggerDisableFailed.Err(),
		},
		{
			desc: "the usage cannot be recorded: the experiment is still stopped",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				expectTriggeredFlagChange(s, true)
				s.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(errStorage)
				expectExperimentsOfTriggeredFlag(s,
					experimentOfTriggeredFlag("running", experimentproto.Experiment_RUNNING),
				)
				expectStopByFlagTrigger(s, "running", nil)
			},
			expectedErr: statusTriggerUsageUpdateFailed.Err(),
		},
		{
			// The flag is already off. The flag is not written, and the
			// experiments are not listed: the mock of the experiment client
			// has no expectation.
			desc: "a trigger that changes nothing stops nothing",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, false)
				expectUsageRecorded(s)
			},
		},
		{
			// The flag change is rolled back, so there is nothing to react to.
			desc: "a flag change that is not committed stops nothing",
			setup: func(s *FeatureService) {
				expectTrigger(s, proto.FlagTrigger_Action_OFF, true)
				expectTriggeredFlagChangeNotCommitted(s, errStorage)
			},
			expectedErr: statusTriggerDisableFailed.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createFeatureServiceNew(mockController)
			p.setup(s)

			resp, err := s.FlagTriggerWebhook(
				context.Background(),
				&proto.FlagTriggerWebhookRequest{Token: "test-token"},
			)
			assert.Equal(t, p.expectedErr, err)
			if p.expectedErr == nil {
				assert.NotNil(t, resp)
			}
		})
	}
}
