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
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	autoopsclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	autoopsstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	featurestoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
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

// guardFlagVersion is the version of the flag that createExperimentService
// serves, and that a new experiment is built from in the tests of this file.
const guardFlagVersion = int32(1)

// lockedFlag is the flag as a transaction finds it under the lock.
func lockedFlag(version int32) *featuredomain.Feature {
	return &featuredomain.Feature{Feature: &featureproto.Feature{
		Id:      "fid",
		Version: version,
		Enabled: true,
		Variations: []*featureproto.Variation{
			{Id: "variation-a-id"},
			{Id: "variation-b-id"},
			{Id: "variation-c-id"},
		},
		// The same rollout the enrollment tests bind, so a start that writes
		// it changes nothing and publishes no flag event.
		DefaultStrategy: &featureproto.Strategy{
			Type:            featureproto.Strategy_ROLLOUT,
			RolloutStrategy: newEnrollmentRollout(0),
		},
	}}
}

// deletedFlag is lockedFlag for a flag that was deleted: its row is still
// there and is marked as deleted.
func deletedFlag(version int32) *featuredomain.Feature {
	flag := lockedFlag(version)
	flag.Deleted = true
	return flag
}

// expectFlagLock expects a transaction to lock the flag, and finds it at
// guardFlagVersion. It returns the call, for a test to order it, to make it
// fail, or to return the flag at another version.
func expectFlagLock(s *experimentService, featureID, environmentID any) *gomock.Call {
	return s.featureStorage.(*featurestoragemock.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
		gomock.Any(), featureID, environmentID,
	).Return(lockedFlag(guardFlagVersion), nil)
}

// expectAutoOpsRules expects a transaction to read the auto ops rules of the
// flag "fid", and answers with the rules. It returns the call, for a test to
// order it or to make it fail.
func expectAutoOpsRules(s *experimentService, rules ...*autoopsproto.AutoOpsRule) *gomock.Call {
	return s.autoOpsRuleStorage.(*autoopsstoragemock.MockAutoOpsRuleStorage).EXPECT().ListAutoOpsRules(
		gomock.Any(),
		v2as.ListAutoOpsRulesParams{EnvironmentID: "ns0", FeatureIDs: []string{"fid"}},
	).Return(rules, len(rules), nil)
}

// expectNoAutoOpsRule makes the flag have no auto ops rule when a transaction
// reads them, whatever the flag.
func expectNoAutoOpsRule(s *experimentService) *gomock.Call {
	return s.autoOpsRuleStorage.(*autoopsstoragemock.MockAutoOpsRuleStorage).EXPECT().ListAutoOpsRules(
		gomock.Any(), gomock.Any(),
	).Return(nil, 0, nil)
}

// expectNoScheduleUnderFlagLock is what a transaction does before it writes
// an experiment: it locks the flag, which it finds at the version, and then
// finds no schedule on it.
func expectNoScheduleUnderFlagLock(s *experimentService, version int32) {
	gomock.InOrder(
		expectFlagLock(s, gomock.Any(), gomock.Any()).Return(lockedFlag(version), nil),
		expectNoAutoOpsRule(s),
	)
}

// expectPeriodCheck is what UpdateExperiment does when the request changes
// the period: it reads the experiment before its transaction, to know which
// flag to lock, and its transaction locks the flag and finds no schedule on
// it.
func expectPeriodCheck(s *experimentService, id string) {
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
		gomock.Any(), id, gomock.Any(),
	).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{Id: id}}, nil)
	expectNoScheduleUnderFlagLock(s, guardFlagVersion)
}

// expectFlagWithoutOperations makes the flag pass the checks that every new
// experiment goes through after the flag is found enabled: it has no
// progressive rollout, and the transaction finds it unchanged and with no
// schedule on it.
func expectFlagWithoutOperations(s *experimentService) {
	expectNoProgressiveRollout(s)
	expectNoScheduleUnderFlagLock(s, guardFlagVersion)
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
		// listRollouts is what the auto ops service returns for the flag. Nil
		// means the rollouts must not be listed at all.
		listRollouts func() (*autoopsproto.ListProgressiveRolloutsResponse, error)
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
			// MySQL matches an ID without regard to case, so the list of the
			// flag "fid" returns a rollout stored for "FID". It is a rollout
			// of the same flag.
			desc:    "err: a running progressive rollout whose flag ID differs in case from the one of the flag",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return &autoopsproto.ListProgressiveRolloutsResponse{
					ProgressiveRollouts: []*autoopsproto.ProgressiveRollout{
						{Id: "pr", FeatureId: "FID", Status: autoopsproto.ProgressiveRollout_RUNNING},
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
			expectedErr: nil,
		},
		{
			desc:    "success: the flag has no progressive rollout",
			feature: enabled,
			listRollouts: func() (*autoopsproto.ListProgressiveRolloutsResponse, error) {
				return &autoopsproto.ListProgressiveRolloutsResponse{}, nil
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			// The schedules of the flag are not read here: the mock of their
			// storage has no expectation.
			s := createExperimentService(mockController, nil, nil, nil)
			if p.listRollouts != nil {
				// The list is scoped to the flag and to the environment.
				s.autoOpsClient.(*autoopsclientmock.MockClient).EXPECT().ListProgressiveRollouts(
					gomock.Any(),
					&autoopsproto.ListProgressiveRolloutsRequest{EnvironmentId: "ns0", FeatureIds: []string{"fid"}},
				).Return(p.listRollouts())
			}

			err := s.checkFeatureAcceptsExperiment(context.Background(), p.feature, "ns0")
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestCheckNoScheduleBeforeStop(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc string
		// rules is what the storage holds for the flag.
		rules       func(t *testing.T) []*autoopsproto.AutoOpsRule
		listErr     error
		expectedErr error
	}{
		{
			desc: "err: a schedule runs before the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt-1, 0)),
				}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: a schedule runs exactly when the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt, 0)),
				}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: a running schedule still has a clause before the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(
						autoopsproto.AutoOpsStatus_RUNNING,
						oneTimeClause(t, "c0", guardStopAt-100, guardStopAt-100),
						oneTimeClause(t, "c1", guardStopAt-1, 0),
					),
				}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: a recurring schedule runs next before the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", guardStopAt-1)),
				}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "err: the second rule is the one that runs before the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c0", guardStopAt+1, 0)),
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c1", guardStopAt-1, 0)),
				}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			// The caller logs the error and converts it.
			desc:        "err: the auto ops rules cannot be read, the error is returned as it is",
			listErr:     errStorage,
			expectedErr: errStorage,
		},
		{
			desc:        "success: the flag has no auto ops rule",
			expectedErr: nil,
		},
		{
			desc: "success: a schedule runs after the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt+1, 0)),
				}
			},
			expectedErr: nil,
		},
		{
			desc: "success: the clause before the stop time is already executed",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(
						autoopsproto.AutoOpsStatus_RUNNING,
						oneTimeClause(t, "c0", guardStopAt-100, guardStopAt-100),
						oneTimeClause(t, "c1", guardStopAt+1, 0),
					),
				}
			},
			expectedErr: nil,
		},
		{
			desc: "success: a recurring schedule runs next after the experiment stops",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", guardStopAt+1)),
				}
			},
			expectedErr: nil,
		},
		{
			desc: "success: a recurring schedule that has ended",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_RUNNING, recurringClause(t, "c", 0)),
				}
			},
			expectedErr: nil,
		},
		{
			desc: "success: finished and stopped schedules do not count",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{
					scheduleRule(autoopsproto.AutoOpsStatus_FINISHED, oneTimeClause(t, "c0", guardStopAt-1, 0)),
					scheduleRule(autoopsproto.AutoOpsStatus_STOPPED, oneTimeClause(t, "c1", guardStopAt-1, 0)),
				}
			},
			expectedErr: nil,
		},
		{
			desc: "success: a deleted schedule does not count",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				rule := scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt-1, 0))
				rule.Deleted = true
				return []*autoopsproto.AutoOpsRule{rule}
			},
			expectedErr: nil,
		},
		{
			// MySQL matches an ID without regard to case, so the list of the
			// flag "fid" returns a schedule stored for "FID". It is a
			// schedule of the same flag.
			desc: "err: a schedule whose flag ID differs in case from the one of the experiment",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				rule := scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt-1, 0))
				rule.FeatureId = "FID"
				return []*autoopsproto.AutoOpsRule{rule}
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			desc: "success: an event rate rule is never rejected",
			rules: func(t *testing.T) []*autoopsproto.AutoOpsRule {
				return []*autoopsproto.AutoOpsRule{eventRateRule(t)}
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			// The rules are read from the storage and not from the auto ops
			// service: the mock of its client has no expectation.
			s := createExperimentService(mockController, nil, nil, nil)
			var rules []*autoopsproto.AutoOpsRule
			if p.rules != nil {
				rules = p.rules(t)
			}
			// The read is scoped to the flag and to the environment.
			read := expectAutoOpsRules(s, rules...)
			if p.listErr != nil {
				read.Return(nil, 0, p.listErr)
			}

			err := s.checkNoScheduleBeforeStop(context.Background(), "fid", "ns0", guardStopAt)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestLockFlag(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc        string
		lockErr     error
		expected    *featuredomain.Feature
		expectedErr error
	}{
		{
			desc:     "success: the flag is locked and returned as it is under the lock",
			expected: lockedFlag(guardFlagVersion),
		},
		{
			// The caller logs the error and converts it.
			desc:        "err: the flag cannot be locked, the error is returned as it is",
			lockErr:     errStorage,
			expectedErr: errStorage,
		},
		{
			desc:        "success: a flag that does not exist has nothing to lock",
			lockErr:     v2fs.ErrFeatureNotFound,
			expected:    nil,
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := createExperimentService(gomock.NewController(t), nil, nil, nil)
			// The lock is the row lock of that flag in that environment.
			lock := expectFlagLock(s, "fid", "ns0")
			if p.lockErr != nil {
				lock.Return(nil, p.lockErr)
			}

			feature, err := s.lockFlag(context.Background(), "fid", "ns0")
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, feature)
		})
	}
}

func TestLockUnchangedFlag(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc string
		// locked is the flag under the lock. Nil means it does not exist.
		locked      *featuredomain.Feature
		lockErr     error
		expectedErr error
	}{
		{
			desc:        "success: the flag is at the version the experiment was built from",
			locked:      lockedFlag(guardFlagVersion),
			expectedErr: nil,
		},
		{
			desc:        "err: the flag was changed since it was read",
			locked:      lockedFlag(guardFlagVersion + 1),
			expectedErr: statusFeatureChanged.Err(),
		},
		{
			desc:        "err: the flag does not exist any more",
			lockErr:     v2fs.ErrFeatureNotFound,
			expectedErr: statusFeatureNotFound.Err(),
		},
		{
			// Deleting a flag marks its row and leaves the version as it is.
			desc:        "err: the flag is marked as deleted, at the same version",
			locked:      deletedFlag(guardFlagVersion),
			expectedErr: statusFeatureNotFound.Err(),
		},
		{
			desc:        "err: the flag is marked as deleted and was changed before",
			locked:      deletedFlag(guardFlagVersion + 1),
			expectedErr: statusFeatureNotFound.Err(),
		},
		{
			// The caller logs the error and converts it.
			desc:        "err: the flag cannot be locked, the error is returned as it is",
			lockErr:     errStorage,
			expectedErr: errStorage,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := createExperimentService(gomock.NewController(t), nil, nil, nil)
			expectFlagLock(s, "fid", "ns0").Return(p.locked, p.lockErr)

			err := s.lockUnchangedFlag(context.Background(), "fid", "ns0", guardFlagVersion)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// expectCreateTransaction makes CreateExperiment run its transaction.
func expectCreateTransaction(s *experimentService) {
	s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	})
}

// A rejected experiment is never written and no event is published: the mocks
// of the storage and of the publisher have no expectation.
func TestCreateExperimentRejectedByFlagOperation(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()

	patterns := []struct {
		desc    string
		enabled bool
		// setup holds every call the creation may make: the mocks reject a
		// call they do not expect. A case without a transaction asserts that
		// the experiment is rejected before one starts.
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
				expectCreateTransaction(s)
				// The other experiments and the schedules are read under the
				// lock of the flag, the experiments first.
				gomock.InOrder(
					expectFlagLock(s, "fid", "ns0"),
					expectNoOtherExperimentCall(s),
					expectAutoOpsRules(s,
						scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt, 0)),
					),
				)
			},
			expectedErr: statusScheduleBeforeExperimentStop.Err(),
		},
		{
			// A flag trigger or an auto operation that changed the flag after
			// it was read has already looked for the experiments to stop.
			// The experiments of the flag are not listed: the version differs.
			desc:    "err: the flag was changed after it was read, its schedules are not read",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				expectCreateTransaction(s)
				expectFlagLock(s, "fid", "ns0").Return(lockedFlag(guardFlagVersion+1), nil)
			},
			expectedErr: statusFeatureChanged.Err(),
		},
		{
			desc:    "err: the flag does not exist any more when it is locked",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				expectCreateTransaction(s)
				expectFlagLock(s, "fid", "ns0").Return(nil, v2fs.ErrFeatureNotFound)
			},
			expectedErr: statusFeatureNotFound.Err(),
		},
		{
			// Deleting a flag does not change its version, so the flag under
			// the lock is at the version that was read. The experiments of
			// the flag are not listed.
			desc:    "err: the flag is marked as deleted when it is locked, its schedules are not read",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				expectCreateTransaction(s)
				expectFlagLock(s, "fid", "ns0").Return(deletedFlag(guardFlagVersion), nil)
			},
			expectedErr: statusFeatureNotFound.Err(),
		},
		{
			desc:    "err: the flag cannot be locked, its schedules are not read",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				expectCreateTransaction(s)
				expectFlagLock(s, "fid", "ns0").Return(nil, errStorage)
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc:    "err: the schedules of the flag cannot be read",
			enabled: true,
			setup: func(s *experimentService) {
				expectNoProgressiveRollout(s)
				expectCreateTransaction(s)
				gomock.InOrder(
					expectFlagLock(s, "fid", "ns0"),
					expectNoOtherExperimentCall(s),
				)
				expectAutoOpsRules(s).Return(nil, 0, errStorage)
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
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
					Version:    guardFlagVersion,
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

// The lock of the flag is what makes the period check, the schedule check
// and the write of the experiment one step. The transaction takes it before
// anything else, lists the other experiments of the flag under it, and writes
// the experiment only after it has read the schedules.
func TestCreateExperimentChecksThePeriodAndTheSchedulesUnderTheFlagLock(t *testing.T) {
	t.Parallel()
	s := createExperimentService(gomock.NewController(t), nil, nil, nil)
	expectNoProgressiveRollout(s)
	expectCreateTransaction(s)
	gomock.InOrder(
		expectFlagLock(s, "fid", "ns0"),
		expectNoOtherExperimentCall(s),
		expectAutoOpsRules(s,
			scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", guardStopAt+1, 0)),
		),
		s.goalStorage.(*storagemock.MockGoalStorage).EXPECT().GetGoal(
			gomock.Any(), "goalId", "ns0",
		).Return(&domain.Goal{
			Goal: &experimentproto.Goal{Id: "goalId", ConnectionType: experimentproto.Goal_EXPERIMENT},
		}, nil),
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().CreateExperiment(
			gomock.Any(), gomock.Any(), "ns0",
		).Return(nil),
	)
	s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().CreateExperimentIteration(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
	s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)

	_, err := s.CreateExperiment(createContextWithToken(), &experimentproto.CreateExperimentRequest{
		FeatureId:       "fid",
		GoalIds:         []string{"goalId"},
		Name:            "exp0",
		StartAt:         1,
		StopAt:          guardStopAt,
		EnvironmentId:   "ns0",
		BaseVariationId: "variation-b-id",
	})
	assert.NoError(t, err)
}

func TestUpdateExperimentScheduleCheck(t *testing.T) {
	t.Parallel()
	ctx := createContextWithToken()

	// The stored experiment has started and stops in the future. The schedule
	// of the flag runs at scheduleAt, after the experiment.
	now := time.Now().Unix()
	startAt := now - 100
	stopAt := now + 500
	scheduleAt := now + 1000
	newExperiment := func(status experimentproto.Experiment_Status) *domain.Experiment {
		return &domain.Experiment{Experiment: &experimentproto.Experiment{
			Id:              "id-1",
			FeatureId:       "fid",
			StartAt:         startAt,
			StopAt:          stopAt,
			Status:          status,
			BaseVariationId: "variation-a-id",
		}}
	}
	// expectReadBeforeTransaction is the read that tells, before the
	// transaction starts, which flag it has to lock. It takes no lock.
	expectReadBeforeTransaction := func(s *experimentService, experiment *domain.Experiment, err error) {
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperiment(
			gomock.Any(), "id-1", "ns0",
		).Return(experiment, err)
	}
	// expectTransaction is the transaction of the update and its own read of
	// the experiment, which locks the row of the experiment: an update that
	// read without the lock could write back what another update has just
	// changed. It returns the read, for a test to order it.
	expectTransaction := func(s *experimentService, experiment *domain.Experiment, err error) *gomock.Call {
		s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
		return s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
			gomock.Any(), "id-1", "ns0",
		).Return(experiment, err)
	}
	// expectLockedTransaction is the transaction of an update that sets a
	// period. It locks the flag before it locks and reads the experiment: a
	// transaction that read first could not see a schedule committed while
	// it waited for the lock, and every write that takes both locks takes
	// them in that order.
	expectLockedTransaction := func(s *experimentService, experiment *domain.Experiment) *gomock.Call {
		read := expectTransaction(s, experiment, nil)
		gomock.InOrder(expectFlagLock(s, "fid", "ns0"), read)
		return read
	}
	// expectScheduleAfterExperiment is the read of the schedules of the
	// flag, which the transaction makes after it has read the experiment.
	expectScheduleAfterExperiment := func(s *experimentService, read *gomock.Call) *gomock.Call {
		return expectAutoOpsRules(s,
			scheduleRule(autoopsproto.AutoOpsStatus_WAITING, oneTimeClause(t, "c", scheduleAt, 0)),
		).After(read)
	}
	// expectWrite expects the experiment to be written, after the calls, and
	// its event published.
	expectWrite := func(s *experimentService, after ...*gomock.Call) {
		s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
		write := s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().UpdateExperiment(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil)
		for _, call := range after {
			write.After(call)
		}
		s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	}

	patterns := []struct {
		desc string
		// setup holds every call the update may make: the mocks reject a call
		// they do not expect. A case that does not read the auto ops rules
		// asserts that the schedules are not looked up, a case that does not
		// lock the flag that the update needs no lock, and a case without a
		// transaction that the update is rejected before it starts one. An
		// update that moves the period also lists the other experiments of
		// the flag in its transaction: see expectNoOtherExperiment.
		setup       func(*experimentService)
		req         *experimentproto.UpdateExperimentRequest
		expectedErr error
	}{
		{
			desc: "err: the new stop time is after a schedule of the flag",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				read := expectLockedTransaction(s, newExperiment(experimentproto.Experiment_RUNNING))
				expectNoOtherExperiment(s)
				expectScheduleAfterExperiment(s, read)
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
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_WAITING), nil)
				read := expectLockedTransaction(s, newExperiment(experimentproto.Experiment_WAITING))
				expectNoOtherExperiment(s)
				expectScheduleAfterExperiment(s, read)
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
			desc: "err: the experiment cannot be read before the transaction",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, nil, errStorage)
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
			desc: "err: the flag cannot be locked, the experiment is not read in the transaction",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				expectFlagLock(s, "fid", "ns0").Return(nil, errStorage)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt - 1),
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "err: the schedules of the flag cannot be read, the experiment is not written",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectLockedTransaction(s, newExperiment(experimentproto.Experiment_RUNNING))
				expectNoOtherExperiment(s)
				expectAutoOpsRules(s).Return(nil, 0, errStorage)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				StartAt:       wrapperspb.Int64(startAt),
				StopAt:        wrapperspb.Int64(scheduleAt - 1),
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "success: the new stop time is still before the schedule",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				read := expectLockedTransaction(s, newExperiment(experimentproto.Experiment_RUNNING))
				expectNoOtherExperiment(s)
				// The experiment is written after the schedules are read.
				expectWrite(s, expectScheduleAfterExperiment(s, read))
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
			// Whether the period really moves is known under the lock only.
			desc: "success: the request repeats the stored period, the flag is locked and the schedules are not looked up",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectLockedTransaction(s, newExperiment(experimentproto.Experiment_RUNNING))
				expectWrite(s)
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
			desc: "success: the request has no period, the flag is not locked",
			setup: func(s *experimentService) {
				expectTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectWrite(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Name:          wrapperspb.String("new-name"),
			},
			expectedErr: nil,
		},
		{
			// Starting an experiment moves its start time to now. The flag is
			// locked so the period check and the write are one step. The
			// schedules are not looked up: a schedule would otherwise keep
			// the experiment from ever starting.
			desc: "success: starting the experiment locks the flag and does not look up the schedules",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_WAITING), nil)
				read := expectLockedTransaction(s, newExperiment(experimentproto.Experiment_WAITING))
				list := expectNoOtherExperimentCall(s).After(read)
				expectWrite(s, list)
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
			// The batch starts an experiment that it listed as waiting. When
			// the experiment was stopped in the meantime, the update reads
			// it stopped under the lock of its row, and does not start it.
			// The flag is still locked first: the request asks to start it.
			desc: "err: starting an experiment that another update has just stopped, the experiment is not written",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_WAITING), nil)
				expectLockedTransaction(s, newExperiment(experimentproto.Experiment_FORCE_STOPPED))
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_RUNNING,
				},
			},
			expectedErr: api.NewGRPCStatus(domain.ErrExperimentStatusInvalid).Err(),
		},
		{
			// Stopping an experiment is how an auto operation and a flag
			// trigger end it once they have changed the flag. It must never
			// wait for the lock of the flag.
			desc: "success: stopping the experiment, the flag is not locked",
			setup: func(s *experimentService) {
				expectTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectWrite(s)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_FORCE_STOPPED,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: the request also stops the experiment, the schedules are not looked up",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, newExperiment(experimentproto.Experiment_RUNNING), nil)
				expectLockedTransaction(s, newExperiment(experimentproto.Experiment_RUNNING))
				expectNoOtherExperiment(s)
				expectWrite(s)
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
			// The read before the transaction only tells which flag to lock.
			// What is wrong with the request is for the transaction to say.
			desc: "err: the experiment does not exist, the flag is not locked and the transaction reports it",
			setup: func(s *experimentService) {
				expectReadBeforeTransaction(s, nil, v2es.ErrExperimentNotFound)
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
			desc: "err: the experiment belongs to a holdout group, the flag is not locked and the transaction reports it",
			setup: func(s *experimentService) {
				holdout := func() *domain.Experiment {
					e := newExperiment(experimentproto.Experiment_RUNNING)
					e.Kind = experimentproto.Experiment_HOLDOUT
					return e
				}
				expectReadBeforeTransaction(s, holdout(), nil)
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
		{
			// A start can move the period, but an experiment of a holdout
			// group has no flag, so the transaction takes no lock.
			desc: "err: starting an experiment of a holdout group, the flag is not locked",
			setup: func(s *experimentService) {
				holdout := func() *domain.Experiment {
					e := newExperiment(experimentproto.Experiment_WAITING)
					e.Kind = experimentproto.Experiment_HOLDOUT
					return e
				}
				expectReadBeforeTransaction(s, holdout(), nil)
				expectTransaction(s, holdout(), nil)
			},
			req: &experimentproto.UpdateExperimentRequest{
				Id:            "id-1",
				EnvironmentId: "ns0",
				Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
					Status: experimentproto.Experiment_RUNNING,
				},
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
			// The code and the message tell the statuses apart. The details
			// of a status are not compared: the order of their metadata is
			// not stable.
			assert.Equal(t, status.Code(p.expectedErr), status.Code(err))
			assert.Equal(t, status.Convert(p.expectedErr).Message(), status.Convert(err).Message())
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
			s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().GetExperimentForUpdate(
				gomock.Any(), gomock.Any(), gomock.Any(),
			).Return(&domain.Experiment{Experiment: &experimentproto.Experiment{
				Id:        "id-1",
				FeatureId: "fid",
				StartAt:   1,
				StopAt:    500,
				Status:    experimentproto.Experiment_RUNNING,
			}}, nil)
			var stored *domain.Experiment
			s.experimentStorage.(*storagemock.MockExperimentStorage).EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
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
