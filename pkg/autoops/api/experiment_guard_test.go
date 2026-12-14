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

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	mockAutoOpsStorage "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2/mock"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	mockExperimentStorage "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	ftdomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	mockFeatureStorage "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// errGuardStorage is what a storage returns when it fails in the tests of
// this file.
var errGuardStorage = errors.New("storage")

// commentStoppedByAutoOperation is the comment that the audit log entry of a
// stop caused by an auto operation carries.
const commentStoppedByAutoOperation = "Stopped because an auto operation changed the feature flag"

// expectFlagLock expects the transaction to take the row lock of the flag.
func expectFlagLock(s *AutoOpsService, featureID, environmentID any) *gomock.Call {
	return s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
		gomock.Any(), featureID, environmentID,
	).Return(&ftdomain.Feature{Feature: &featureproto.Feature{Id: "fid"}}, nil)
}

// expectExperimentsUnderFlagLock is what the transaction of a schedule does
// before anything else: it locks the flag, and only then reads the waiting
// and running experiments of the flag. It returns the read, for a test to
// order what comes after it.
func expectExperimentsUnderFlagLock(
	s *AutoOpsService,
	featureID, environmentID string,
	experiments ...*experimentproto.Experiment,
) *gomock.Call {
	lock := expectFlagLock(s, featureID, environmentID)
	list := s.experimentStorage.(*mockExperimentStorage.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), waitingOrRunningExperimentsParams(featureID, environmentID),
	).Return(experiments, len(experiments), int64(len(experiments)), nil)
	gomock.InOrder(lock, list)
	return list
}

// expectNoExperiment makes the flag, once locked, have no waiting or running
// experiment.
func expectNoExperiment(s *AutoOpsService) {
	lock := expectFlagLock(s, gomock.Any(), gomock.Any())
	list := s.experimentStorage.(*mockExperimentStorage.MockExperimentStorage).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return(nil, 0, int64(0), nil)
	gomock.InOrder(lock, list)
}

// expectNoExperimentToStop makes the flag have no waiting or running
// experiment when an executed operation looks for the ones to stop.
func expectNoExperimentToStop(s *AutoOpsService) {
	s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
		gomock.Any(), gomock.Any(),
	).Return(&experimentproto.ListExperimentsResponse{}, nil)
}

// waitingOrRunningExperimentsParams is the list that the schedule check
// makes: the waiting and running experiments of the flag in the environment,
// without the ones that belong to a holdout group.
func waitingOrRunningExperimentsParams(featureID, environmentID string) v2es.ListExperimentsParams {
	return v2es.ListExperimentsParams{
		EnvironmentID: environmentID,
		FeatureID:     featureID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	}
}

// waitingOrRunningExperimentsRequest is the list that a progressive rollout
// check makes: the waiting and running experiments of the flag, without the
// ones that belong to a holdout group.
func waitingOrRunningExperimentsRequest(featureID, environmentID string) *experimentproto.ListExperimentsRequest {
	return &experimentproto.ListExperimentsRequest{
		FeatureId:     featureID,
		EnvironmentId: environmentID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_WAITING,
			experimentproto.Experiment_RUNNING,
		},
		Kinds: []experimentproto.Experiment_Kind{
			experimentproto.Experiment_KIND_EXPERIMENT,
		},
	}
}

func newScheduleRule(t *testing.T, clauses ...*autoopsproto.DatetimeClause) *domain.AutoOpsRule {
	t.Helper()
	rule, err := domain.NewAutoOpsRule("fid", autoopsproto.OpsType_SCHEDULE, nil, clauses)
	require.NoError(t, err)
	return rule
}

func newEventRateRule(t *testing.T) *domain.AutoOpsRule {
	t.Helper()
	rule, err := domain.NewAutoOpsRule(
		"fid",
		autoopsproto.OpsType_EVENT_RATE,
		[]*autoopsproto.OpsEventRateClause{{
			VariationId:     "vid",
			GoalId:          "gid",
			MinCount:        10,
			ThreadsholdRate: 0.5,
			Operator:        autoopsproto.OpsEventRateClause_GREATER_OR_EQUAL,
			ActionType:      autoopsproto.ActionType_DISABLE,
		}},
		nil,
	)
	require.NoError(t, err)
	return rule
}

func TestCheckScheduleAgainstExperiments(t *testing.T) {
	t.Parallel()
	now := time.Now()
	day := func(n int) int64 { return now.AddDate(0, 0, n).Unix() }
	oneTime := func(at int64) *autoopsproto.DatetimeClause {
		return &autoopsproto.DatetimeClause{Time: at, ActionType: autoopsproto.ActionType_DISABLE}
	}
	// daily is a schedule that runs every day from startDate on. Its first
	// execution is on that day or on the next one.
	daily := func(startDate, endDate int64) *autoopsproto.DatetimeClause {
		return &autoopsproto.DatetimeClause{
			Time:       60, // 00:01, as seconds since midnight
			ActionType: autoopsproto.ActionType_DISABLE,
			Recurrence: &autoopsproto.RecurrenceRule{
				Frequency: autoopsproto.RecurrenceRule_DAILY,
				StartDate: startDate,
				EndDate:   endDate,
				Timezone:  "UTC",
			},
		}
	}
	experimentStoppingAt := func(stopAt int64) *experimentproto.Experiment {
		return &experimentproto.Experiment{Id: "eid", StopAt: stopAt, Status: experimentproto.Experiment_RUNNING}
	}

	patterns := []struct {
		desc string
		rule func(t *testing.T) *domain.AutoOpsRule
		// experiments are the waiting and running experiments of the flag.
		// When listed is false the flag must not be locked and the
		// experiments must not be listed at all: the mocks reject a call they
		// do not expect.
		listed      bool
		experiments []*experimentproto.Experiment
		// setup replaces the lock and the list of a case that is listed.
		setup       func(s *AutoOpsService)
		expectedErr error
	}{
		{
			desc:        "success: an event rate rule is never checked",
			rule:        newEventRateRule,
			listed:      false,
			expectedErr: nil,
		},
		{
			desc: "success: no experiment",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(1)))
			},
			listed:      true,
			expectedErr: nil,
		},
		{
			desc: "err: the schedule runs before the experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(1)))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: the schedule runs exactly when the experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(7)))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "success: the schedule runs after the experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(7)+1))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: nil,
		},
		{
			desc: "err: the earliest clause decides, whatever the order of the clauses",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(10)), oneTime(day(1)))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: the schedule is after one experiment and before another",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(5)))
			},
			listed: true,
			experiments: []*experimentproto.Experiment{
				experimentStoppingAt(day(3)),
				experimentStoppingAt(day(7)),
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "success: a clause before the stop time is already executed",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				rule := newScheduleRule(t, oneTime(day(1)), oneTime(day(10)))
				// The clauses are sorted by time, so the first one is day 1.
				rule.Clauses[0].ExecutedAt = now.Unix()
				return rule
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: nil,
		},
		{
			desc: "err: a recurring schedule starts before the experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, daily(day(1), 0))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "success: a recurring schedule starts after the experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, daily(day(10), 0))
			},
			listed:      true,
			experiments: []*experimentproto.Experiment{experimentStoppingAt(day(7))},
			expectedErr: nil,
		},
		{
			// The recurrence ends before its first execution, so the rule has
			// nothing pending and there is nothing to compare.
			desc: "success: a recurring schedule that never runs",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				start := time.Date(now.Year()+1, 1, 1, 12, 0, 0, 0, time.UTC)
				return newScheduleRule(t, daily(start.Unix(), start.Add(time.Hour).Unix()))
			},
			listed:      false,
			expectedErr: nil,
		},
		{
			desc: "err: the flag cannot be locked, the experiments are not listed",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(1)))
			},
			setup: func(s *AutoOpsService) {
				expectFlagLock(s, "fid", "ns0").Return(nil, errGuardStorage)
			},
			expectedErr: errGuardStorage,
		},
		{
			// No experiment can be on a flag that does not exist.
			desc: "success: the flag does not exist, the experiments are not listed",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(1)))
			},
			setup: func(s *AutoOpsService) {
				expectFlagLock(s, "fid", "ns0").Return(nil, v2fs.ErrFeatureNotFound)
			},
			expectedErr: nil,
		},
		{
			desc: "err: the experiments cannot be listed",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				return newScheduleRule(t, oneTime(day(1)))
			},
			setup: func(s *AutoOpsService) {
				lock := expectFlagLock(s, "fid", "ns0")
				list := s.experimentStorage.(*mockExperimentStorage.MockExperimentStorage).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), errGuardStorage)
				gomock.InOrder(lock, list)
			},
			expectedErr: errGuardStorage,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createAutoOpsService(mockController)
			switch {
			case p.setup != nil:
				p.setup(s)
			case p.listed:
				expectExperimentsUnderFlagLock(s, "fid", "ns0", p.experiments...)
			}

			err := s.checkScheduleAgainstExperiments(context.Background(), p.rule(t), "ns0")
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// A rejected rule is never written and no event is published: the mocks of
// the storage and of the publisher have no expectation for it.
func TestCreateAutoOpsRuleWithExperiment(t *testing.T) {
	t.Parallel()
	ctx := createContextWithTokenRoleOwner(t)
	stopAt := time.Now().AddDate(0, 0, 7).Unix()
	running := &experimentproto.Experiment{Id: "eid", StopAt: stopAt, Status: experimentproto.Experiment_RUNNING}
	expectTransaction := func(s *AutoOpsService) {
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
	}
	// expectWrite expects the rule to be written and its event published.
	// It returns the write, for a test to order it.
	expectWrite := func(s *AutoOpsService) *gomock.Call {
		write := s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().CreateAutoOpsRule(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil)
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		return write
	}
	newSchedule := func(at int64) *autoopsproto.CreateAutoOpsRuleRequest {
		return &autoopsproto.CreateAutoOpsRuleRequest{
			FeatureId:     "fid",
			EnvironmentId: "ns0",
			OpsType:       autoopsproto.OpsType_SCHEDULE,
			DatetimeClauses: []*autoopsproto.DatetimeClause{
				{Time: at, ActionType: autoopsproto.ActionType_DISABLE},
			},
		}
	}

	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.CreateAutoOpsRuleRequest
		expectedErr error
	}{
		{
			desc: "err: a schedule before the stop time of a running experiment",
			setup: func(s *AutoOpsService) {
				expectTransaction(s)
				expectExperimentsUnderFlagLock(s, "fid", "ns0", running)
			},
			req:         newSchedule(stopAt - 60),
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			// The lock is what keeps an experiment from being created between
			// the check and the write, so the rule is written under it.
			desc: "success: a schedule after the stop time of a running experiment, written under the lock of the flag",
			setup: func(s *AutoOpsService) {
				expectTransaction(s)
				gomock.InOrder(
					expectExperimentsUnderFlagLock(s, "fid", "ns0", running),
					expectWrite(s),
				)
			},
			req:         newSchedule(stopAt + 60),
			expectedErr: nil,
		},
		{
			desc: "err: the flag cannot be locked",
			setup: func(s *AutoOpsService) {
				expectTransaction(s)
				expectFlagLock(s, "fid", "ns0").Return(nil, errGuardStorage)
			},
			req:         newSchedule(stopAt + 60),
			expectedErr: api.NewGRPCStatus(errGuardStorage).Err(),
		},
		{
			// The flag is not locked and its experiments are not listed.
			desc: "success: an event rate rule is created whatever the experiments of the flag",
			setup: func(s *AutoOpsService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().GetGoal(
					gomock.Any(), gomock.Any(),
				).Return(&experimentproto.GetGoalResponse{}, nil)
				expectTransaction(s)
				expectWrite(s)
			},
			req: &autoopsproto.CreateAutoOpsRuleRequest{
				FeatureId:     "fid",
				EnvironmentId: "ns0",
				OpsType:       autoopsproto.OpsType_EVENT_RATE,
				OpsEventRateClauses: []*autoopsproto.OpsEventRateClause{{
					VariationId:     "vid",
					GoalId:          "gid",
					MinCount:        10,
					ThreadsholdRate: 0.5,
					Operator:        autoopsproto.OpsEventRateClause_GREATER_OR_EQUAL,
					ActionType:      autoopsproto.ActionType_DISABLE,
				}},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createAutoOpsService(mockController)
			p.setup(s)

			_, err := s.CreateAutoOpsRule(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateAutoOpsRuleWithExperiment(t *testing.T) {
	t.Parallel()
	ctx := createContextWithTokenRoleOwner(t)
	stopAt := time.Now().AddDate(0, 0, 7).Unix()

	// The stored rule runs twice, after the experiment stops.
	storedRule := func(t *testing.T) *domain.AutoOpsRule {
		rule := newScheduleRule(t,
			&autoopsproto.DatetimeClause{Time: stopAt + 3600, ActionType: autoopsproto.ActionType_DISABLE},
			&autoopsproto.DatetimeClause{Time: stopAt + 86400, ActionType: autoopsproto.ActionType_ENABLE},
		)
		rule.AutoOpsStatus = autoopsproto.AutoOpsStatus_WAITING
		return rule
	}
	// moveFirstClause moves the first clause of the rule to the given time.
	moveFirstClause := func(at int64) func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
		return func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
			return &autoopsproto.UpdateAutoOpsRuleRequest{
				Id:            rule.Id,
				EnvironmentId: "ns0",
				DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
					Id:         rule.Clauses[0].Id,
					ChangeType: autoopsproto.ChangeType_UPDATE,
					Clause: &autoopsproto.DatetimeClause{
						Time:       at,
						ActionType: autoopsproto.ActionType_DISABLE,
					},
				}},
			}
		}
	}
	running := &experimentproto.Experiment{Id: "eid", StopAt: stopAt, Status: experimentproto.Experiment_RUNNING}
	// expectReadBeforeTransaction is the read that tells, before the
	// transaction starts, which flag it has to lock.
	expectReadBeforeTransaction := func(s *AutoOpsService, rule *domain.AutoOpsRule, err error) {
		s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(rule, err)
	}
	// expectTransaction is the transaction of the update and its own read of
	// the rule. It returns the read, for a test to order it.
	expectTransaction := func(s *AutoOpsService, rule *domain.AutoOpsRule, err error) *gomock.Call {
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		return s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(rule, err)
	}
	// expectLockedTransaction is the transaction of an update of a schedule.
	// It locks the flag and reads the experiments of the flag before it
	// reads the rule: a transaction that read first could not see an
	// experiment, or another update of the rule, committed while it waited
	// for the lock.
	expectLockedTransaction := func(
		s *AutoOpsService, rule *domain.AutoOpsRule, experiments ...*experimentproto.Experiment,
	) {
		gomock.InOrder(
			expectExperimentsUnderFlagLock(s, "fid", "ns0", experiments...),
			expectTransaction(s, rule, nil),
		)
	}
	// expectWrite expects the rule to be written and its event published.
	expectWrite := func(s *AutoOpsService) {
		s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().UpdateAutoOpsRule(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil)
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	}

	patterns := []struct {
		desc string
		rule func(t *testing.T) *domain.AutoOpsRule
		// changes builds the clause changes from the stored rule.
		changes func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest
		// setup holds every call the update may make: the mocks reject a call
		// they do not expect. A case that does not lock the flag asserts that
		// the experiments are not read, and a case without a transaction
		// that the update is rejected before it starts one.
		setup       func(s *AutoOpsService, rule *domain.AutoOpsRule)
		expectedErr error
	}{
		{
			desc:    "err: a clause is moved before the stop time of a running experiment",
			rule:    storedRule,
			changes: moveFirstClause(stopAt - 3600),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: a clause is added before the stop time of a running experiment",
			rule: storedRule,
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
						ChangeType: autoopsproto.ChangeType_CREATE,
						Clause: &autoopsproto.DatetimeClause{
							Time:       stopAt - 3600,
							ActionType: autoopsproto.ActionType_ENABLE,
						},
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc:    "err: the rule cannot be read before the transaction",
			rule:    storedRule,
			changes: moveFirstClause(stopAt - 3600),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, nil, errGuardStorage)
			},
			expectedErr: api.NewGRPCStatus(errGuardStorage).Err(),
		},
		{
			desc:    "err: the flag cannot be locked, the rule is not read in the transaction",
			rule:    storedRule,
			changes: moveFirstClause(stopAt + 7200),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				expectFlagLock(s, "fid", "ns0").Return(nil, errGuardStorage)
			},
			expectedErr: api.NewGRPCStatus(errGuardStorage).Err(),
		},
		{
			desc:    "err: the experiments cannot be listed, the rule is not read in the transaction",
			rule:    storedRule,
			changes: moveFirstClause(stopAt + 7200),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				expectFlagLock(s, "fid", "ns0")
				s.experimentStorage.(*mockExperimentStorage.MockExperimentStorage).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), errGuardStorage)
			},
			expectedErr: api.NewGRPCStatus(errGuardStorage).Err(),
		},
		{
			// The experiment is not what is wrong with this request.
			desc: "err: an invalid update is reported as invalid, whatever the experiments of the flag",
			rule: storedRule,
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
						ChangeType: autoopsproto.ChangeType_CREATE,
						Clause: &autoopsproto.DatetimeClause{
							Time:       36000,
							ActionType: autoopsproto.ActionType_ENABLE,
							Recurrence: &autoopsproto.RecurrenceRule{
								Frequency: autoopsproto.RecurrenceRule_DAILY,
								Timezone:  "UTC",
								StartDate: time.Now().Add(24 * time.Hour).Unix(),
							},
						},
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
			},
			expectedErr: statusCannotMixRecurringAndOneTime.Err(),
		},
		{
			desc:    "success: a clause is moved and stays after the stop time of a running experiment",
			rule:    storedRule,
			changes: moveFirstClause(stopAt + 7200),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
				expectWrite(s)
			},
			expectedErr: nil,
		},
		{
			// An update writes all the clauses of the rule, so it must read
			// them under the lock, whatever it changes.
			desc: "success: a clause is deleted, the flag is locked before the rule is read",
			rule: storedRule,
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
						Id:         rule.Clauses[1].Id,
						ChangeType: autoopsproto.ChangeType_DELETE,
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
				expectWrite(s)
			},
			expectedErr: nil,
		},
		{
			// Deleting a clause cannot make the schedule run earlier, and it
			// is how a schedule that runs before the experiment stops is taken
			// out of the way.
			desc: "success: a clause is deleted from a schedule that runs before a running experiment stops",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				rule := newScheduleRule(t,
					&autoopsproto.DatetimeClause{Time: stopAt - 7200, ActionType: autoopsproto.ActionType_DISABLE},
					&autoopsproto.DatetimeClause{Time: stopAt - 3600, ActionType: autoopsproto.ActionType_ENABLE},
				)
				rule.AutoOpsStatus = autoopsproto.AutoOpsStatus_WAITING
				return rule
			},
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
						Id:         rule.Clauses[1].Id,
						ChangeType: autoopsproto.ChangeType_DELETE,
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
				expectWrite(s)
			},
			expectedErr: nil,
		},
		{
			// A change next to the deletion can make the schedule run earlier.
			desc: "err: a clause is deleted and another is moved before the stop time of a running experiment",
			rule: storedRule,
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				req := moveFirstClause(stopAt - 3600)(rule)
				req.DatetimeClauseChanges = append(req.DatetimeClauseChanges, &autoopsproto.DatetimeClauseChange{
					Id:         rule.Clauses[1].Id,
					ChangeType: autoopsproto.ChangeType_DELETE,
				})
				return req
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "success: an event rate rule is updated whatever the experiments of the flag",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				rule := newEventRateRule(t)
				rule.AutoOpsStatus = autoopsproto.AutoOpsStatus_WAITING
				return rule
			},
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					OpsEventRateClauseChanges: []*autoopsproto.OpsEventRateClauseChange{{
						Id:         rule.Clauses[0].Id,
						ChangeType: autoopsproto.ChangeType_UPDATE,
						Clause: &autoopsproto.OpsEventRateClause{
							VariationId:     "vid",
							GoalId:          "gid",
							MinCount:        20,
							ThreadsholdRate: 0.5,
							Operator:        autoopsproto.OpsEventRateClause_GREATER_OR_EQUAL,
							ActionType:      autoopsproto.ActionType_DISABLE,
						},
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().GetGoal(
					gomock.Any(), gomock.Any(),
				).Return(&experimentproto.GetGoalResponse{
					Goal: &experimentproto.Goal{Id: "gid", ConnectionType: experimentproto.Goal_OPERATION},
				}, nil)
				// The rule is read before the transaction, and is not a
				// schedule: the flag is not locked.
				expectReadBeforeTransaction(s, rule, nil)
				expectTransaction(s, rule, nil)
				expectWrite(s)
			},
			expectedErr: nil,
		},
		{
			desc: "err: a clause of a schedule on an event rate rule, the flag is not locked and the transaction reports it",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				rule := newEventRateRule(t)
				rule.AutoOpsStatus = autoopsproto.AutoOpsStatus_WAITING
				return rule
			},
			changes: func(rule *domain.AutoOpsRule) *autoopsproto.UpdateAutoOpsRuleRequest {
				return &autoopsproto.UpdateAutoOpsRuleRequest{
					Id:            rule.Id,
					EnvironmentId: "ns0",
					DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
						ChangeType: autoopsproto.ChangeType_CREATE,
						Clause: &autoopsproto.DatetimeClause{
							Time:       stopAt - 3600,
							ActionType: autoopsproto.ActionType_ENABLE,
						},
					}},
				}
			},
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectTransaction(s, rule, nil)
			},
			expectedErr: statusIncompatibleOpsType.Err(),
		},
		{
			desc:    "err: the rule does not exist, the flag is not locked and the transaction reports it",
			rule:    storedRule,
			changes: moveFirstClause(stopAt - 3600),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, nil, v2as.ErrAutoOpsRuleNotFound)
				expectTransaction(s, nil, v2as.ErrAutoOpsRuleNotFound)
			},
			expectedErr: statusAutoOpsRuleNotFound.Err(),
		},
		{
			desc: "err: the rule is finished, the transaction reports it",
			rule: func(t *testing.T) *domain.AutoOpsRule {
				rule := storedRule(t)
				rule.AutoOpsStatus = autoopsproto.AutoOpsStatus_FINISHED
				return rule
			},
			changes: moveFirstClause(stopAt - 3600),
			setup: func(s *AutoOpsService, rule *domain.AutoOpsRule) {
				expectReadBeforeTransaction(s, rule, nil)
				expectLockedTransaction(s, rule, running)
			},
			expectedErr: statusAutoOpsRuleCompleted.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createAutoOpsService(mockController)
			rule := p.rule(t)
			p.setup(s, rule)

			_, err := s.UpdateAutoOpsRule(ctx, p.changes(rule))
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// newExecutableRule returns a running schedule with one clause that is still
// to be executed and that enables or disables the flag.
func newExecutableRule(actionType autoopsproto.ActionType) *domain.AutoOpsRule {
	return &domain.AutoOpsRule{
		AutoOpsRule: &autoopsproto.AutoOpsRule{
			Id:            "aid1",
			FeatureId:     "fid",
			OpsType:       autoopsproto.OpsType_SCHEDULE,
			AutoOpsStatus: autoopsproto.AutoOpsStatus_RUNNING,
			Clauses: []*autoopsproto.Clause{
				{Id: "testClauseId", ActionType: actionType, Clause: &anypb.Any{}},
			},
		},
	}
}

func newFeature(enabled bool) *ftdomain.Feature {
	feature := newDisabledFeature()
	feature.Enabled = enabled
	return feature
}

func TestExecuteAutoOpsStopsExperiments(t *testing.T) {
	t.Parallel()
	ctx := createContextWithTokenRoleOwner(t)
	errStop := errors.New("unavailable")

	stopRequest := func(id string) *experimentproto.UpdateExperimentRequest {
		return &experimentproto.UpdateExperimentRequest{
			Id:            id,
			EnvironmentId: "ns0",
			Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
				Status: experimentproto.Experiment_FORCE_STOPPED,
			},
			Comment: commentStoppedByAutoOperation,
		}
	}
	// versionBefore is the version of the flag before the operation changes
	// it. The change commits the next one.
	versionBefore := newFeature(true).Version
	// experimentBeforeChange is an experiment that the flag had before the
	// operation changed it.
	experimentBeforeChange := func(
		id string,
		status experimentproto.Experiment_Status,
	) *experimentproto.Experiment {
		return &experimentproto.Experiment{Id: id, Status: status, FeatureVersion: versionBefore}
	}
	// expectFlagChange makes the operation change the flag and commit. It
	// returns the commit and the publish of the two events, the one of the
	// flag and then the one of the rule, so that a case can place the stop
	// after them.
	expectFlagChange := func(
		s *AutoOpsService,
		actionType autoopsproto.ActionType,
		eventType eventproto.Event_Type,
	) (commit, publishFlag, publishRule *gomock.Call) {
		s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(newExecutableRule(actionType), nil).AnyTimes()
		commit = s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(newFeature(actionType == autoopsproto.ActionType_DISABLE), nil)
		if actionType == autoopsproto.ActionType_DISABLE {
			// Disabling also stops the progressive rollouts of the flag.
			s.prStorage.(*mockAutoOpsStorage.MockProgressiveRolloutStorage).EXPECT().ListProgressiveRollouts(
				gomock.Any(), gomock.Any(),
			).Return(nil, int64(0), 0, nil)
		}
		s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().UpdateFeature(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil)
		s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().UpdateAutoOpsRule(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil)
		publishFlag = s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
			gomock.Any(), eventOfType(eventType),
		).Return(nil)
		publishRule = s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
			gomock.Any(), eventOfType(eventproto.Event_AUTOOPS_RULE_OPS_STATUS_CHANGED),
		).Return(nil)
		return commit, publishFlag, publishRule
	}
	listExperiments := func(s *AutoOpsService, experiments ...*experimentproto.Experiment) *gomock.Call {
		return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
			gomock.Any(), &experimentproto.ListExperimentsRequest{
				FeatureId:     "fid",
				EnvironmentId: "ns0",
				Statuses: []experimentproto.Experiment_Status{
					experimentproto.Experiment_RUNNING,
				},
				Kinds: []experimentproto.Experiment_Kind{
					experimentproto.Experiment_KIND_EXPERIMENT,
				},
			},
		).Return(&experimentproto.ListExperimentsResponse{Experiments: experiments}, nil)
	}
	stopExperiment := func(s *AutoOpsService, id string, err error) *gomock.Call {
		return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().UpdateExperiment(
			gomock.Any(), stopRequest(id),
		).Return(&experimentproto.UpdateExperimentResponse{}, err)
	}

	patterns := []struct {
		desc  string
		setup func(*AutoOpsService)
		// expectedErr is the error of the operation itself. A failure of the
		// stop is never one.
		expectedErr error
	}{
		{
			// The stop comes last, so that it cannot delay the events.
			desc: "disabling the flag stops the running experiment and leaves the waiting one, after the commit and the events",
			setup: func(s *AutoOpsService) {
				commit, publishFlag, publishRule := expectFlagChange(
					s, autoopsproto.ActionType_DISABLE, eventproto.Event_FEATURE_DISABLED,
				)
				gomock.InOrder(
					commit,
					publishFlag,
					publishRule,
					listExperiments(s,
						experimentBeforeChange("waiting", experimentproto.Experiment_WAITING),
						experimentBeforeChange("running", experimentproto.Experiment_RUNNING),
					),
					stopExperiment(s, "running", nil),
				)
			},
		},
		{
			desc: "enabling the flag stops the experiment too",
			setup: func(s *AutoOpsService) {
				commit, publishFlag, publishRule := expectFlagChange(
					s, autoopsproto.ActionType_ENABLE, eventproto.Event_FEATURE_ENABLED,
				)
				gomock.InOrder(
					commit,
					publishFlag,
					publishRule,
					listExperiments(s,
						experimentBeforeChange("running", experimentproto.Experiment_RUNNING),
					),
					stopExperiment(s, "running", nil),
				)
			},
		},
		{
			// The flag change is committed whether or not its event is
			// published, so the experiment is stopped all the same. The
			// failure of the event is still returned.
			desc: "the flag event cannot be published: the experiment is still stopped",
			setup: func(s *AutoOpsService) {
				_, publishFlag, _ := expectFlagChange(
					s, autoopsproto.ActionType_DISABLE, eventproto.Event_FEATURE_DISABLED,
				)
				publishFlag.Return(errStop)
				listExperiments(s,
					experimentBeforeChange("running", experimentproto.Experiment_RUNNING),
				)
				stopExperiment(s, "running", nil)
			},
			expectedErr: statusInternal.Err(),
		},
		{
			// An experiment can be created between the commit and the stop.
			// It has the version that the operation committed, so the flag
			// did not change under it: the mock has no expectation for its
			// stop.
			desc: "an experiment created on the changed flag is not stopped",
			setup: func(s *AutoOpsService) {
				expectFlagChange(s, autoopsproto.ActionType_ENABLE, eventproto.Event_FEATURE_ENABLED)
				listExperiments(s,
					experimentBeforeChange("created-before", experimentproto.Experiment_RUNNING),
					&experimentproto.Experiment{
						Id:             "created-after",
						Status:         experimentproto.Experiment_RUNNING,
						FeatureVersion: versionBefore + 1,
					},
				)
				stopExperiment(s, "created-before", nil)
			},
		},
		{
			// The operation still succeeds and both events are still published.
			desc: "the stop fails: the flag change stands and the next experiment is still stopped",
			setup: func(s *AutoOpsService) {
				expectFlagChange(s, autoopsproto.ActionType_DISABLE, eventproto.Event_FEATURE_DISABLED)
				listExperiments(s,
					experimentBeforeChange("first", experimentproto.Experiment_RUNNING),
					experimentBeforeChange("second", experimentproto.Experiment_RUNNING),
				)
				stopExperiment(s, "first", errStop)
				stopExperiment(s, "second", nil)
			},
		},
		{
			desc: "the experiments cannot be listed: the flag change stands",
			setup: func(s *AutoOpsService) {
				expectFlagChange(s, autoopsproto.ActionType_DISABLE, eventproto.Event_FEATURE_DISABLED)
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
			setup: func(s *AutoOpsService) {
				expectFlagChange(s, autoopsproto.ActionType_DISABLE, eventproto.Event_FEATURE_DISABLED)
				listExperiments(s, &experimentproto.Experiment{
					Id:             "holdout",
					Status:         experimentproto.Experiment_RUNNING,
					Kind:           experimentproto.Experiment_HOLDOUT,
					FeatureVersion: versionBefore,
				})
			},
		},
		{
			// The flag is already enabled, so its version does not change. The
			// experiments are not listed and none is stopped: the mock of the
			// experiment client has no expectation.
			desc: "an operation that leaves the flag as it is stops nothing",
			setup: func(s *AutoOpsService) {
				s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(newExecutableRule(autoopsproto.ActionType_ENABLE), nil).AnyTimes()
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
					gomock.Any(), "fid", "ns0",
				).Return(newFeature(true), nil)
				s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().UpdateAutoOpsRule(
					gomock.Any(), gomock.Any(), "ns0",
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), eventOfType(eventproto.Event_AUTOOPS_RULE_OPS_STATUS_CHANGED),
				).Return(nil)
			},
		},
		{
			// The flag change is rolled back, so there is nothing to react to.
			desc: "a flag change that is not committed stops nothing",
			setup: func(s *AutoOpsService) {
				s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(newExecutableRule(autoopsproto.ActionType_ENABLE), nil).AnyTimes()
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
					gomock.Any(), "fid", "ns0",
				).Return(newFeature(false), nil)
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().UpdateFeature(
					gomock.Any(), gomock.Any(), "ns0",
				).Return(nil)
				s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().UpdateAutoOpsRule(
					gomock.Any(), gomock.Any(), "ns0",
				).Return(nil)
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := createAutoOpsService(mockController)
			p.setup(s)

			resp, err := s.ExecuteAutoOps(ctx, &autoopsproto.ExecuteAutoOpsRequest{
				Id:            "aid1",
				EnvironmentId: "ns0",
				ClauseId:      "testClauseId",
			})
			if p.expectedErr != nil {
				// The failures of the events come back joined into one error.
				assert.ErrorIs(t, err, p.expectedErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, resp)
			assert.False(t, resp.AlreadyTriggered)
		})
	}
}

func TestExecuteAutoOpsReadsTheRuleUnderTheFlagLock(t *testing.T) {
	t.Parallel()
	ctx := createContextWithTokenRoleOwner(t)
	req := &autoopsproto.ExecuteAutoOpsRequest{
		Id:            "aid1",
		EnvironmentId: "ns0",
		ClauseId:      "testClauseId",
	}
	// ruleWithSecondClause is a running schedule that enables the flag with
	// the clause that the request executes, and has a second clause.
	ruleWithSecondClause := func(secondClauseID string) *domain.AutoOpsRule {
		rule := newExecutableRule(autoopsproto.ActionType_ENABLE)
		rule.Clauses = append(rule.Clauses, &autoopsproto.Clause{
			Id:         secondClauseID,
			ActionType: autoopsproto.ActionType_DISABLE,
			Clause:     &anypb.Any{},
		})
		return rule
	}
	readRule := func(s *AutoOpsService, rule *domain.AutoOpsRule) *gomock.Call {
		return s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
			gomock.Any(), "aid1", "ns0",
		).Return(rule, nil)
	}
	expectTransaction := func(s *AutoOpsService) *gomock.Call {
		return s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
	}
	lockFlag := func(s *AutoOpsService) *gomock.Call {
		// The flag is already enabled, so the operation leaves it as it is
		// and no experiment is looked up.
		return s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(newFeature(true), nil)
	}

	// An update of the schedule that is committed while the execution waits
	// for the lock of the flag replaces the second clause. The execution must
	// write the clauses of that update, and not the ones that it read before
	// it had the lock.
	t.Run("the rule that is written is the one read under the lock", func(t *testing.T) {
		t.Parallel()
		s := createAutoOpsService(gomock.NewController(t))
		var written *domain.AutoOpsRule
		gomock.InOrder(
			readRule(s, ruleWithSecondClause("clauseBeforeUpdate")),
			expectTransaction(s),
			lockFlag(s),
			readRule(s, ruleWithSecondClause("clauseAfterUpdate")),
			s.autoOpsStorage.(*mockAutoOpsStorage.MockAutoOpsRuleStorage).EXPECT().UpdateAutoOpsRule(
				gomock.Any(), gomock.Any(), "ns0",
			).DoAndReturn(func(_ context.Context, rule *domain.AutoOpsRule, _ string) error {
				written = rule
				return nil
			}),
			s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
				gomock.Any(), eventOfType(eventproto.Event_AUTOOPS_RULE_OPS_STATUS_CHANGED),
			).Return(nil),
		)

		resp, err := s.ExecuteAutoOps(ctx, req)
		require.NoError(t, err)
		assert.False(t, resp.AlreadyTriggered)
		require.NotNil(t, written)
		require.Len(t, written.Clauses, 2)
		assert.Equal(t, "testClauseId", written.Clauses[0].Id)
		assert.NotZero(t, written.Clauses[0].ExecutedAt)
		assert.Equal(t, "clauseAfterUpdate", written.Clauses[1].Id)
	})

	// A rule can end while the execution waits for the lock of the flag. An
	// experiment can then be accepted because the rule has ended, so the rule
	// must not change the flag and must not be put back to running. The mocks
	// have no expectation for a write, an event or a stop.
	ended := []struct {
		desc string
		end  func(*domain.AutoOpsRule)
	}{
		{
			desc: "stopped",
			end:  func(r *domain.AutoOpsRule) { r.AutoOpsStatus = autoopsproto.AutoOpsStatus_STOPPED },
		},
		{
			desc: "finished",
			end:  func(r *domain.AutoOpsRule) { r.AutoOpsStatus = autoopsproto.AutoOpsStatus_FINISHED },
		},
		{
			desc: "deleted",
			end:  func(r *domain.AutoOpsRule) { r.Deleted = true },
		},
	}
	for _, p := range ended {
		t.Run("a rule that was "+p.desc+" before the lock was taken is not executed", func(t *testing.T) {
			t.Parallel()
			s := createAutoOpsService(gomock.NewController(t))
			endedRule := newExecutableRule(autoopsproto.ActionType_DISABLE)
			p.end(endedRule)
			gomock.InOrder(
				readRule(s, newExecutableRule(autoopsproto.ActionType_DISABLE)),
				expectTransaction(s),
				lockFlag(s),
				readRule(s, endedRule),
			)

			resp, err := s.ExecuteAutoOps(ctx, req)
			require.NoError(t, err)
			assert.True(t, resp.AlreadyTriggered)
		})
	}

	// A rule that the transaction does not find is reported as not found.
	t.Run("the rule is gone when the lock is taken", func(t *testing.T) {
		t.Parallel()
		s := createAutoOpsService(gomock.NewController(t))
		gomock.InOrder(
			readRule(s, newExecutableRule(autoopsproto.ActionType_DISABLE)),
			expectTransaction(s),
			lockFlag(s),
			readRule(s, nil).Return(nil, v2as.ErrAutoOpsRuleNotFound),
		)

		_, err := s.ExecuteAutoOps(ctx, req)
		assert.Equal(t, statusAutoOpsRuleNotFound.Err(), err)
	})
}

// commentStoppedByProgressiveRollout is the comment that the audit log entry
// of a stop caused by a progressive rollout carries.
const commentStoppedByProgressiveRollout = "Stopped because a progressive rollout changed the feature flag"

// newExecutableProgressiveRollout returns a waiting progressive rollout of the
// flag "fid" that moves the users from "vid-1" to "vid-2" in two steps, 30%
// and then 100%, and the ID of its first step.
func newExecutableProgressiveRollout(t *testing.T) (*domain.ProgressiveRollout, string) {
	t.Helper()
	rollout, err := domain.NewProgressiveRollout(
		"fid",
		&autoopsproto.ProgressiveRolloutManualScheduleClause{
			ControlVariationId: "vid-1",
			TargetVariationId:  "vid-2",
			Schedules: []*autoopsproto.ProgressiveRolloutSchedule{
				{Weight: 30000},
				{Weight: 100000},
			},
		},
		nil,
	)
	require.NoError(t, err)
	schedules, err := rollout.ExtractSchedules()
	require.NoError(t, err)
	return rollout, schedules[0].ScheduleId
}

// strategyOfFirstStep is the default strategy that the first step of
// newExecutableProgressiveRollout gives to the flag.
func strategyOfFirstStep() *featureproto.Strategy {
	return &featureproto.Strategy{
		Type: featureproto.Strategy_ROLLOUT,
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "vid-1", Weight: 70000},
				{Variation: "vid-2", Weight: 30000},
			},
		},
	}
}

func TestExecuteProgressiveRolloutStopsExperiments(t *testing.T) {
	t.Parallel()
	ctx := createContextWithTokenRoleOwner(t)
	errStop := errors.New("unavailable")

	// versionBefore is the version of the flag before the rollout changes it.
	// The change commits the next one.
	versionBefore := newFeature(true).Version
	experimentBeforeChange := func(
		id string,
		status experimentproto.Experiment_Status,
	) *experimentproto.Experiment {
		return &experimentproto.Experiment{Id: id, Status: status, FeatureVersion: versionBefore}
	}
	expectTransaction := func(s *AutoOpsService) *gomock.Call {
		return s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
	}
	// expectRead makes the transaction read the rollout and lock the flag.
	expectRead := func(s *AutoOpsService, rollout *domain.ProgressiveRollout, feature *ftdomain.Feature) {
		s.prStorage.(*mockAutoOpsStorage.MockProgressiveRolloutStorage).EXPECT().GetProgressiveRollout(
			gomock.Any(), rollout.Id, "ns0",
		).Return(rollout, nil)
		s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(feature, nil)
	}
	expectRolloutWrite := func(s *AutoOpsService) {
		s.prStorage.(*mockAutoOpsStorage.MockProgressiveRolloutStorage).EXPECT().UpdateProgressiveRollout(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil)
	}
	// expectFlagChange makes the step change the flag and commit. It returns
	// the commit and the publish of the events, so that a case can place the
	// stop after them.
	expectFlagChange := func(
		s *AutoOpsService,
		rollout *domain.ProgressiveRollout,
	) (commit, publish *gomock.Call) {
		commit = expectTransaction(s)
		expectRead(s, rollout, newFeature(true))
		expectRolloutWrite(s)
		s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().UpdateFeature(
			gomock.Any(), gomock.Any(), "ns0",
		).DoAndReturn(func(_ context.Context, updated *ftdomain.Feature, _ string) error {
			// The step changed the flag: it has the next version.
			assert.Equal(t, versionBefore+1, updated.Version)
			return nil
		})
		publish = s.publisher.(*publishermock.MockPublisher).EXPECT().PublishMulti(
			gomock.Any(), gomock.Any(),
		).Return(nil)
		return commit, publish
	}
	listExperiments := func(s *AutoOpsService, experiments ...*experimentproto.Experiment) *gomock.Call {
		return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
			gomock.Any(), &experimentproto.ListExperimentsRequest{
				FeatureId:     "fid",
				EnvironmentId: "ns0",
				Statuses: []experimentproto.Experiment_Status{
					experimentproto.Experiment_RUNNING,
				},
				Kinds: []experimentproto.Experiment_Kind{
					experimentproto.Experiment_KIND_EXPERIMENT,
				},
			},
		).Return(&experimentproto.ListExperimentsResponse{Experiments: experiments}, nil)
	}
	stopExperiment := func(s *AutoOpsService, id string, err error) *gomock.Call {
		return s.experimentClient.(*experimentclientmock.MockClient).EXPECT().UpdateExperiment(
			gomock.Any(), &experimentproto.UpdateExperimentRequest{
				Id:            id,
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
				Comment: commentStoppedByProgressiveRollout,
			},
		).Return(&experimentproto.UpdateExperimentResponse{}, err)
	}

	patterns := []struct {
		desc  string
		setup func(*AutoOpsService, *domain.ProgressiveRollout, string)
		// expectedErr is the error of the rollout itself. A failure of the
		// stop is never one.
		expectedErr error
	}{
		{
			// The stop comes last, so that it cannot delay the events, and it
			// names the progressive rollout as its cause.
			desc: "a step that changes the flag stops the running experiment and leaves the waiting one, after the commit and the events",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				commit, publish := expectFlagChange(s, rollout)
				gomock.InOrder(
					commit,
					publish,
					listExperiments(s,
						experimentBeforeChange("waiting", experimentproto.Experiment_WAITING),
						experimentBeforeChange("running", experimentproto.Experiment_RUNNING),
					),
					stopExperiment(s, "running", nil),
				)
			},
		},
		{
			// The first step of a rollout enables a disabled flag.
			desc: "a step that enables the flag stops the experiment too",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				expectTransaction(s)
				disabled := newFeature(false)
				disabled.DefaultStrategy = strategyOfFirstStep()
				expectRead(s, rollout, disabled)
				expectRolloutWrite(s)
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().UpdateFeature(
					gomock.Any(), gomock.Any(), "ns0",
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().PublishMulti(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				listExperiments(s, experimentBeforeChange("running", experimentproto.Experiment_RUNNING))
				stopExperiment(s, "running", nil)
			},
		},
		{
			// An experiment created between the commit and the stop has the
			// version that the step committed, so the flag did not change
			// under it: the mock has no expectation for its stop.
			desc: "an experiment created on the changed flag is not stopped",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				expectFlagChange(s, rollout)
				listExperiments(s,
					experimentBeforeChange("created-before", experimentproto.Experiment_RUNNING),
					&experimentproto.Experiment{
						Id:             "created-after",
						Status:         experimentproto.Experiment_RUNNING,
						FeatureVersion: versionBefore + 1,
					},
				)
				stopExperiment(s, "created-before", nil)
			},
		},
		{
			// The rollout still succeeds, and the next experiment is still
			// stopped.
			desc: "the stop fails: the rollout succeeds",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				expectFlagChange(s, rollout)
				listExperiments(s,
					experimentBeforeChange("first", experimentproto.Experiment_RUNNING),
					experimentBeforeChange("second", experimentproto.Experiment_RUNNING),
				)
				stopExperiment(s, "first", errStop)
				stopExperiment(s, "second", nil)
			},
		},
		{
			desc: "the experiments cannot be listed: the rollout succeeds",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				expectFlagChange(s, rollout)
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, errStop)
			},
		},
		{
			// The flag change is committed whether or not its events are
			// published, so the experiment is stopped all the same. The
			// failure of the events is still returned.
			desc: "the events cannot be published: the experiment is still stopped",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				_, publish := expectFlagChange(s, rollout)
				publish.Return(map[string]error{"id": errStop})
				listExperiments(s, experimentBeforeChange("running", experimentproto.Experiment_RUNNING))
				stopExperiment(s, "running", nil)
			},
			expectedErr: statusInternal.Err(),
		},
		{
			// The flag already has the strategy of the step and is enabled, so
			// the flag is not written and its version does not change. The
			// experiments are not listed and none is stopped: the mock of the
			// experiment client has no expectation.
			desc: "a step that leaves the flag as it is stops nothing",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				expectTransaction(s)
				unchanged := newFeature(true)
				unchanged.DefaultStrategy = strategyOfFirstStep()
				expectRead(s, rollout, unchanged)
				expectRolloutWrite(s)
			},
		},
		{
			desc: "a step that was already triggered stops nothing",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, scheduleID string) {
				require.NoError(t, rollout.SetTriggeredAt(scheduleID))
				expectTransaction(s)
				expectRead(s, rollout, newFeature(true))
			},
		},
		{
			desc: "a rollout that was stopped stops nothing",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				require.NoError(t, rollout.Stop(autoopsproto.ProgressiveRollout_USER))
				expectTransaction(s)
				expectRead(s, rollout, newFeature(true))
			},
		},
		{
			// The flag change is rolled back, so there is nothing to react to.
			desc: "a flag change that is not committed stops nothing",
			setup: func(s *AutoOpsService, rollout *domain.ProgressiveRollout, _ string) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
				expectRead(s, rollout, newFeature(true))
				expectRolloutWrite(s)
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().UpdateFeature(
					gomock.Any(), gomock.Any(), "ns0",
				).Return(nil)
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := createAutoOpsService(gomock.NewController(t))
			rollout, scheduleID := newExecutableProgressiveRollout(t)
			p.setup(s, rollout, scheduleID)

			resp, err := s.ExecuteProgressiveRollout(ctx, &autoopsproto.ExecuteProgressiveRolloutRequest{
				Id:            rollout.Id,
				EnvironmentId: "ns0",
				ScheduleId:    scheduleID,
			})
			if p.expectedErr != nil {
				assert.Equal(t, p.expectedErr, err)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, resp)
		})
	}
}
