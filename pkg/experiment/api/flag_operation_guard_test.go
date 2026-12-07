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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	autoopsclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// guardStopAt is the stop time of the experiment in the tests of this file.
// The schedules are placed around it.
const guardStopAt = int64(1000)

// expectNoProgressiveRollout makes the flag have no progressive rollout.
func expectNoProgressiveRollout(s *experimentService) {
	s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListProgressiveRollouts(
		gomock.Any(), gomock.Any(),
	).Return(&autoopsproto.ListProgressiveRolloutsResponse{}, nil)
}

// expectNoAutoOpsRule makes the flag have no auto ops rule.
func expectNoAutoOpsRule(s *experimentService) {
	s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListAutoOpsRules(
		gomock.Any(), gomock.Any(),
	).Return(&autoopsproto.ListAutoOpsRulesResponse{}, nil)
}

// expectPeriodCheck is what UpdateExperiment does before its transaction when
// the request changes the period: it reads the experiment and finds no
// schedule on its flag.
func expectPeriodCheck(s *experimentService, id string) {
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
		gomock.Any(), id, gomock.Any(),
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{Id: id}}, nil)
	expectNoAutoOpsRule(s)
}

// expectFlagWithoutOperations makes the flag pass the checks that every new
// experiment goes through after the flag is found enabled.
func expectFlagWithoutOperations(s *experimentService) {
	expectNoProgressiveRollout(s)
	expectNoAutoOpsRule(s)
}

// newTestClause wraps a datetime clause the way the auto ops service stores it.
func newTestClause(t *testing.T, id string, executedAt int64, dc *autoopsproto.DatetimeClause) *autoopsproto.Clause {
	t.Helper()
	c, err := anypb.New(dc)
	require.NoError(t, err)
	return &autoopsproto.Clause{
		Id:          id,
		Clause:      c,
		ActionType:  dc.ActionType,
		ExecutedAt:  executedAt,
		IsRecurring: dc.Recurrence != nil && dc.Recurrence.Frequency != autoopsproto.RecurrenceRule_ONCE,
	}
}

// oneTimeClause is a clause that runs once at the given time.
func oneTimeClause(t *testing.T, id string, at, executedAt int64) *autoopsproto.Clause {
	t.Helper()
	return newTestClause(t, id, executedAt, &autoopsproto.DatetimeClause{
		Time:       at,
		ActionType: autoopsproto.ActionType_DISABLE,
	})
}

// recurringClause is a daily clause whose next execution is at the given
// time. A next execution of zero means the recurrence has ended.
func recurringClause(t *testing.T, id string, nextExecutionAt int64) *autoopsproto.Clause {
	t.Helper()
	return newTestClause(t, id, 0, &autoopsproto.DatetimeClause{
		// The time of a recurring clause is the time of day, not a timestamp.
		Time:            60,
		ActionType:      autoopsproto.ActionType_DISABLE,
		Recurrence:      &autoopsproto.RecurrenceRule{Frequency: autoopsproto.RecurrenceRule_DAILY, StartDate: 1},
		NextExecutionAt: nextExecutionAt,
	})
}

func scheduleRule(status autoopsproto.AutoOpsStatus, clauses ...*autoopsproto.Clause) *autoopsproto.AutoOpsRule {
	return &autoopsproto.AutoOpsRule{
		Id:            "rule-id",
		FeatureId:     "fid",
		OpsType:       autoopsproto.OpsType_SCHEDULE,
		AutoOpsStatus: status,
		Clauses:       clauses,
	}
}

func eventRateRule(t *testing.T) *autoopsproto.AutoOpsRule {
	t.Helper()
	c, err := anypb.New(&autoopsproto.OpsEventRateClause{
		GoalId:     "gid",
		ActionType: autoopsproto.ActionType_DISABLE,
	})
	require.NoError(t, err)
	return &autoopsproto.AutoOpsRule{
		Id:            "rule-id",
		FeatureId:     "fid",
		OpsType:       autoopsproto.OpsType_EVENT_RATE,
		AutoOpsStatus: autoopsproto.AutoOpsStatus_RUNNING,
		Clauses:       []*autoopsproto.Clause{{Id: "c", Clause: c, ActionType: autoopsproto.ActionType_DISABLE}},
	}
}

func TestCheckFeatureAcceptsExperiment(t *testing.T) {
	t.Parallel()
	errList := errors.New("list failed")
	enabled := &featureproto.Feature{Id: "fid", Enabled: true}

	patterns := []struct {
		desc    string
		feature *featureproto.Feature
		// rollouts and rules are what the auto ops service returns for the flag.
		// A nil listRollouts means the rollouts must not be listed at all, and
		// likewise for listRules.
		listRollouts func() (*autoopsproto.ListProgressiveRolloutsResponse, error)
		listRules    func() (*autoopsproto.ListAutoOpsRulesResponse, error)
		expectedErr  error
	}{
		{
			desc:        "err: the flag is disabled, nothing else is looked up",
			feature:     &featureproto.Feature{Id: "fid", Enabled: false},
			expectedErr: statusFeatureDisabled.Err(),
		},
		{
			desc:    "err: a waiting progressive rollout",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return &autoopsproto.ListProgressiveRolloutsResponse{
					ProgressiveRollouts: []*autoopsproto.ProgressiveRollout{
						{Id: "pr", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_WAITING},
					},
				}, nil
			},
			expectedErr: statusWaitingOrRunningProgressiveRolloutExists.Err(),
		},
		{
			desc:    "err: a running progressive rollout after a finished one",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return &autoopsproto.ListProgressiveRolloutsResponse{
					ProgressiveRollouts: []*autoopsproto.ProgressiveRollout{
						{Id: "pr0", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_FINISHED},
						{Id: "pr1", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_RUNNING},
					},
				}, nil
			},
			expectedErr: statusWaitingOrRunningProgressiveRolloutExists.Err(),
		},
		{
			desc:    "err: the progressive rollouts cannot be listed",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return nil, errList
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc:    "success: finished and stopped progressive rollouts do not count",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return &autoopsproto.ListProgressiveRolloutsResponse{
					ProgressiveRollouts: []*autoopsproto.ProgressiveRollout{
						{Id: "pr0", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_FINISHED},
						{Id: "pr1", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_STOPPED},
					},
				}, nil
			},
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "err: a schedule runs before the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt-1, 0)),
				}}, nil
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: a schedule runs exactly when the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt, 0)),
				}}, nil
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: a running schedule still has a clause before the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(
						autoopsproto.AutoOpsStatus_RUNNING,
						oneTimeClause(t, "c0", guardStopAt-100, guardStopAt-100),
						oneTimeClause(t, "c1", guardStopAt-1, 0),
					),
				}}, nil
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: a recurring schedule runs next before the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", guardStopAt-1)),
				}}, nil
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: the second rule is the one that runs before the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c0", guardStopAt+1, 0)),
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c1", guardStopAt-1, 0)),
				}}, nil
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: the auto ops rules cannot be listed",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return nil, errList
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc:    "success: a schedule runs after the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt+1, 0)),
				}}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "success: the clause before the stop time is already executed",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(
						autoopsproto.AutoOpsStatus_RUNNING,
						oneTimeClause(t, "c0", guardStopAt-100, guardStopAt-100),
						oneTimeClause(t, "c1", guardStopAt+1, 0),
					),
				}}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "success: a recurring schedule runs next after the experiment stops",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", guardStopAt+1)),
				}}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "success: a recurring schedule that has ended",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", 0)),
				}}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "success: finished and stopped schedules do not count",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_FINISHED, oneTimeClause(t, "c0", guardStopAt-1, 0)),
					scheduleRule(autoopsproto.AutoOpsStatus_STOPPED, oneTimeClause(t, "c1", guardStopAt-1, 0)),
				}}, nil
			},
			expectedErr: nil,
		},
		{
			desc:    "success: an event rate rule is never rejected",
			feature: enabled,
			listRules: func() (*autoopsproto.ListAutoOpsRulesResponse, error) {
				return &autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					eventRateRule(t),
				}}, nil
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createExperimentService(mockController, nil, nil, nil)
			autoOpsClient := s.autoOpsClient.(*autoopsclientmock.MockClient)
			listRollouts := p.listRollouts
			if listRollouts == nil && p.listRules != nil {
				listRollouts = func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
					return &autoopsproto.ListProgressiveRolloutsResponse{}, nil
				}
			}
			if listRollouts != nil {
				// Both lists are scoped to the flag and to the environment.
				autoOpsClient.EXPECT().ListProgressiveRollouts(
					gomock.Any(),
					&autoopsproto.ListProgressiveRolloutsRequest{EnvironmentId: "ns0", FeatureIds: []string{"fid"}},
				).Return(listRollouts())
			}
			if p.listRules != nil {
				autoOpsClient.EXPECT().ListAutoOpsRules(
					gomock.Any(),
					&autoopsproto.ListAutoOpsRulesRequest{EnvironmentId: "ns0", FeatureIds: []string{"fid"}},
				).Return(p.listRules())
			}

			err := s.checkFeatureAcceptsExperiment(context.Background(), p.feature, "ns0", guardStopAt)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// A rejected experiment is never written and no event is published: the mocks
// of the storage and of the publisher have no expectation.
func TestCreateExperimentRejectedByFlagOperation(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()

	patterns := []struct {
		desc        string
		enabled     bool
		setup       func(*experimentService)
		expectedErr error
	}{
		{
			desc:        "err: the flag is disabled",
			enabled:     false,
			expectedErr: statusFeatureDisabled.Err(),
		},
		{
			desc:    "err: the flag has a running progressive rollout",
			enabled: true,
			setup: func(s *experimentService) {
				s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListProgressiveRollouts(
					gomock.Any(), gomock.Any(),
				).Return(&autoopsproto.ListProgressiveRolloutsResponse{
					ProgressiveRollouts: []*autoopsproto.ProgressiveRollout{
						{Id: "pr", FeatureId: "fid", Status: autoopsproto.ProgressiveRollout_RUNNING},
					},
				}, nil)
			},
			expectedErr: statusWaitingOrRunningProgressiveRolloutExists.Err(),
		},
		{
			desc:    "err: the flag has a schedule before the stop time of the request",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListAutoOpsRules(
					gomock.Any(), gomock.Any(),
				).Return(&autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt, 0)),
				}}, nil)
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createExperimentService(mockController, nil, nil, nil)
			featureClient := featureclientmock.NewMockClient(mockController)
			featureClient.EXPECT().GetFeature(gomock.Any(), gomock.Any()).Return(&featureproto.GetFeatureResponse{
				Feature: &featureproto.Feature{
					Id:         "fid",
					Version:    1,
					Enabled:    p.enabled,
					Variations: []*featureproto.Variation{{Id: "variation-a-id"}, {Id: "variation-b-id"}},
				},
			}, nil)
			s.featureClient = featureClient
			if p.setup != nil {
				p.setup(s)
			}

			_, err := s.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
				FeatureId:       "fid",
				GoalIds:         []string{"goalId"},
				Name:            "exp0",
				StartAt:         1,
				StopAt:          guardStopAt,
				EnvironmentId:   "ns0",
				BaseVariationId: "variation-b-id",
			})
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateExperimentScheduleCheck(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()
	errStorage := errors.New("storage")

	// The stored experiment has started and stops in the future. The schedule
	// of the flag runs at scheduleAt, after the experiment.
	now := time.Now().Unix()
	startAt := now - 100
	stopAt := now + 500
	scheduleAt := now + 1000
	newExperiment := func(status experimentproto.Experiment_Status) *domain.Experiment {
		return &domain.Experiment{Experiment: &experimentproto.Experiment{
			Id:        "id-1",
			FeatureId: "fid",
			StartAt:   startAt,
			StopAt:    stopAt,
			Status:    status,
		}}
	}
	// expectRead is one read of the stored experiment.
	expectRead := func(s *experimentService, experiment *domain.Experiment, err error) {
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
			gomock.Any(), "id-1", "ns0",
		).Return(experiment, err)
	}
	scheduleAfterExperiment := func(s *experimentService) {
		s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListAutoOpsRules(
			gomock.Any(),
			&autoopsproto.ListAutoOpsRulesRequest{EnvironmentId: "ns0", FeatureIds: []string{"fid"}},
		).Return(&autoopsproto.ListAutoOpsRulesResponse{AutoOpsRules: []*autoopsproto.AutoOpsRule{
			scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", scheduleAt, 0)),
		}}, nil)
	}
	// expectTransaction is the transaction of the update and its own read of
	// the experiment.
	expectTransaction := func(s *experimentService, experiment *domain.Experiment, err error) {
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		expectRead(s, experiment, err)
	}
	// expectUpdate makes the update run its transaction, reach the storage
	// and publish its event. An update that moves the period also lists the
	// other experiments of the flag in its transaction: see
	// expectNoOtherExperiment.
	expectUpdate := func(s *experimentService, status experimentproto.Experiment_Status) {
		expectTransaction(s, newExperiment(status), nil)
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil)
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	}

	patterns := []struct {
		desc string
		// setup holds every call the update may make: the mocks reject a call
		// they do not expect. A case without ListAutoOpsRules asserts that the
		// schedules are not looked up, a case without a transaction that the
		// update is rejected before it starts one, and a case with one read
		// only that the experiment is not read for the check.
		setup       func(*experimentService)
		req         *experimentproto.UpdateExperimentRequest
		expectedErr error
	}{
		{
			desc: "err: the new stop time is after a schedule of the flag",
			setup: func(s *experimentService) {
				expectRead(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				scheduleAfterExperiment(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt + 1),
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: the new stop time is the time of a schedule of the flag",
			setup: func(s *experimentService) {
				expectRead(s, newExperiment(experimentproto.Experiment_WAITING), nil)
				scheduleAfterExperiment(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt),
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: the experiment cannot be read for the check",
			setup: func(s *experimentService) {
				expectRead(s, nil, errStorage)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt + 1),
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "success: the new stop time is still before the schedule",
			setup: func(s *experimentService) {
				expectRead(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				scheduleAfterExperiment(s)
				expectUpdate(s, experimentproto.Experiment_RUNNING)
				expectNoOtherExperiment(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt - 1),
			},
			expectedErr: nil,
		},
		{
			desc: "success: the request repeats the stored period, the schedules are not looked up",
			setup: func(s *experimentService) {
				expectRead(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectUpdate(s, experimentproto.Experiment_RUNNING)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Name:          wrapperspb.String("new-name"),
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(stopAt),
			},
			expectedErr: nil,
		},
		{
			desc: "success: the request has no period, the schedules are not looked up",
			setup: func(s *experimentService) {
				expectUpdate(s, experimentproto.Experiment_RUNNING)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Name:          wrapperspb.String("new-name"),
			},
			expectedErr: nil,
		},
		{
			// Starting an experiment moves its start time to now. That is not a
			// period set by the request, so it must not be checked: a schedule
			// would otherwise keep the experiment from ever starting.
			desc: "success: starting the experiment, the schedules are not looked up",
			setup: func(s *experimentService) {
				expectUpdate(s, experimentproto.Experiment_WAITING)
				expectNoOtherExperiment(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_RUNNING,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: the request also stops the experiment, the schedules are not looked up",
			setup: func(s *experimentService) {
				expectRead(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectUpdate(s, experimentproto.Experiment_RUNNING)
				expectNoOtherExperiment(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt + 1),
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
			},
			expectedErr: nil,
		},
		{
			// The check only answers whether a schedule is in the way. What
			// else is wrong with the request is for the transaction to say.
			desc: "err: the experiment does not exist, the transaction reports it",
			setup: func(s *experimentService) {
				expectRead(s, nil, v2es.ErrExperimentNotFound)
				expectTransaction(s, nil, v2es.ErrExperimentNotFound)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt + 1),
			},
			expectedErr: statusExperimentNotFound.Err(),
		},
		{
			desc: "err: the experiment belongs to a holdout group, the transaction reports it",
			setup: func(s *experimentService) {
				holdout := func() *domain.Experiment {
					e := newExperiment(experimentproto.Experiment_RUNNING)
					e.Kind = experimentproto.Experiment_HOLDOUT
					return e
				}
				expectRead(s, holdout(), nil)
				expectTransaction(s, holdout(), nil)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt + 1),
			},
			expectedErr: statusExperimentOwnedByHoldoutGroup.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createExperimentService(mockController, nil, nil, nil)
			p.setup(s)

			_, err := s.UpdateExperiment(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// The comment of the request is what tells, in the audit log, a stop caused by
// a flag trigger or by an auto operation from a stop requested by a user.
func TestUpdateExperimentRecordsComment(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()

	patterns := []struct {
		desc    string
		comment string
	}{
		{desc: "a comment is recorded on the event", comment: "Stopped because a flag trigger changed the feature flag"},
		{desc: "no comment", comment: ""},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createExperimentService(mockController, nil, nil, nil)
			s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
				gomock.Any(), gomock.Any(),
			).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
				return fn(ctx)
			})
			s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
				gomock.Any(), gomock.Any(), gomock.Any(),
			).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
				Id:        "id-1",
				FeatureId: "fid",
				StartAt:   1,
				StopAt:    500,
				Status:    experimentproto.Experiment_RUNNING,
			}}, nil)
			var stored *domain.Experiment
			s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
				gomock.Any(), gomock.Any(), gomock.Any(),
			).DoAndReturn(func(_ context.Context, e *domain.Experiment, _ string) error {
				stored = e
				return nil
			})
			var published *eventproto.Event
			s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
				gomock.Any(), gomock.Any(),
			).DoAndReturn(func(_ context.Context, msg publisher.Message) error {
				published = msg.(*eventproto.Event)
				return nil
			})

			_, err := s.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
				Comment: p.comment,
			})
			require.NoError(t, err)
			require.NotNil(t, stored)
			assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, stored.Status)
			assert.NotZero(t, stored.StoppedAt)
			require.NotNil(t, published)
			assert.Equal(t, eventproto.Event_EXPERIMENT_UPDATED, published.Type)
			assert.Equal(t, p.comment, published.Options.Comment)
		})
	}
}
