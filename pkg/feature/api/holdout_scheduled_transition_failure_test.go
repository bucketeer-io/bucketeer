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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	featurestoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	databasemock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	failureStart         = featureproto.HoldoutGroupScheduledTransitionFailure_START
	failureStartAnalysis = featureproto.HoldoutGroupScheduledTransitionFailure_START_ANALYSIS
	failureStop          = featureproto.HoldoutGroupScheduledTransitionFailure_STOP

	failureInternal           = featureproto.HoldoutGroupScheduledTransitionFailure_INTERNAL
	failureSegmentNotFound    = featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND
	failureSegmentUploading   = featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_UPLOADING
	failureSegmentTooLarge    = featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_TOO_LARGE
	failureServingGroupExists = featureproto.HoldoutGroupScheduledTransitionFailure_SERVING_GROUP_EXISTS
	failurePeriodOverlap      = featureproto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP
	failureTimedOut           = featureproto.HoldoutGroupScheduledTransitionFailure_TIMED_OUT
)

// scheduledFailureTest is a holdout service in which everything a failed
// transition must leave alone is a mock without expectations: the domain
// event publisher, the holdout cache and the experiment storage. A test that
// passes proves that the failed transition published no event, wrote no
// serving snapshot and touched no experiment. The holdout storage is a mock
// too, so every statement on it is one the test names: there is no
// UpdateHoldoutGroup unless the test expects it.
type scheduledFailureTest struct {
	service  *FeatureService
	storage  *holdoutmock.MockHoldoutStorage
	recorded *holdoutdomain.ScheduledTransitionFailure
}

func newScheduledFailureTest(t *testing.T) *scheduledFailureTest {
	t.Helper()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	service.domainPublisher = publishermock.NewMockPublisher(controller)
	service.segmentUsersPublisher = publishermock.NewMockPublisher(controller)
	service.holdoutGroupCache = cachev3mock.NewMockHoldoutGroupCache(controller)
	return &scheduledFailureTest{service: service, storage: storage}
}

// expectFailedTx runs the transaction with a context that is marked, so a
// call can be told to be inside or outside of it. When txErr is not nil the
// transaction fails with it before its callback runs.
func (h *scheduledFailureTest) expectFailedTx(txErr error) {
	h.service.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		if txErr != nil {
			return txErr
		}
		return fn(context.WithValue(ctx, holdoutTxKey{}, true))
	})
}

// expectRead expects the transaction to lock the environment and read the
// group and the active groups.
func (h *scheduledFailureTest) expectRead(
	group *holdoutdomain.HoldoutGroup,
	active []holdoutdomain.GroupSnapshot,
) {
	h.storage.EXPECT().LockEnvironment(inHoldoutTx(), "ns0").Return(nil)
	h.storage.EXPECT().GetHoldoutGroupForUpdate(inHoldoutTx(), "hg", "ns0").Return(group, nil)
	h.storage.EXPECT().ListActiveGroups(inHoldoutTx(), "ns0").Return(active, nil)
}

// expectRecord expects the one write of the failure. It must be outside the
// transaction, which is rolled back, and on a context that is still alive
// and has a deadline of its own.
func (h *scheduledFailureTest) expectRecord(t *testing.T, writeErr error) {
	t.Helper()
	h.storage.EXPECT().RecordScheduledTransitionFailure(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, failure *holdoutdomain.ScheduledTransitionFailure) error {
			marked, _ := ctx.Value(holdoutTxKey{}).(bool)
			assert.False(t, marked, "the failure is written outside the transaction")
			assert.NoError(t, ctx.Err(), "the context of the write is alive")
			deadline, ok := ctx.Deadline()
			assert.True(t, ok, "the write has a deadline")
			assert.LessOrEqual(t, time.Until(deadline), scheduledTransitionFailureWriteTimeout)
			h.recorded = failure
			return writeErr
		},
	)
}

func (h *scheduledFailureTest) expectSegment(segment *featureproto.Segment, err error) {
	var found *featuredomain.Segment
	if segment != nil {
		found = &featuredomain.Segment{Segment: segment}
	}
	h.service.segmentStorage.(*featurestoragemock.MockSegmentStorage).EXPECT().GetSegmentForUpdate(
		inHoldoutTx(), "seg", "ns0",
	).Return(found, nil, err)
}

func scheduledStart(ctx context.Context, service *FeatureService) error {
	_, err := service.StartHoldoutGroup(ctx, &featureproto.StartHoldoutGroupRequest{
		Id: "hg", EnvironmentId: "ns0", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
	})
	return err
}

func scheduledStartAnalysis(ctx context.Context, service *FeatureService) error {
	_, err := service.StartHoldoutGroupAnalysis(ctx, &featureproto.StartHoldoutGroupAnalysisRequest{
		Id: "hg", EnvironmentId: "ns0", Mode: featureproto.StartHoldoutGroupAnalysisRequest_SCHEDULED,
	})
	return err
}

func scheduledStop(ctx context.Context, service *FeatureService) error {
	_, err := service.StopHoldoutGroup(ctx, &featureproto.StopHoldoutGroupRequest{
		Id: "hg", EnvironmentId: "ns0", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
	})
	return err
}

// dueSegmentHoldout is a WAITING SEGMENT group whose start_at has passed.
func dueSegmentHoldout(now int64, goalIDs []string) *holdoutdomain.HoldoutGroup {
	group := waitingHoldout(now)
	group.AssignmentType = featureproto.HoldoutGroup_SEGMENT
	group.SegmentId = "seg"
	group.Percentage = 0
	group.SamplingSeed = ""
	group.StartAt = now - 60
	group.GoalIds = goalIDs
	group.UpdatedAt = now - 3_600
	return group
}

// A scheduled transition that fails leaves which transition failed, when and
// why, and nothing else: the group is not written, so its updated_at stays,
// no event is published and the holdout cache is not written. The caller
// gets the error of the transition unchanged.
func TestScheduledTransitionFailureIsRecorded(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	other := holdoutdomain.GroupSnapshot{ID: "other", Name: "other holdout"}

	patterns := []struct {
		desc string
		// group is the group the transaction reads.
		group func() *holdoutdomain.HoldoutGroup
		setup func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup)
		run   func(ctx context.Context, service *FeatureService) error

		code        codes.Code
		transition  holdoutdomain.ScheduledTransition
		reason      holdoutdomain.ScheduledTransitionFailureReason
		scheduledAt func(group *holdoutdomain.HoldoutGroup) int64
	}{
		{
			desc:  "start: the segment is deleted",
			group: func() *holdoutdomain.HoldoutGroup { return dueSegmentHoldout(now, []string{}) },
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.expectSegment(&featureproto.Segment{Id: "seg", Deleted: true}, nil)
			},
			run:         scheduledStart,
			code:        codes.NotFound,
			transition:  failureStart,
			reason:      failureSegmentNotFound,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc:  "start: users are being uploaded to the segment",
			group: func() *holdoutdomain.HoldoutGroup { return dueSegmentHoldout(now, []string{"goal-1"}) },
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.expectSegment(&featureproto.Segment{Id: "seg", Status: featureproto.Segment_UPLOADING}, nil)
			},
			run:         scheduledStart,
			code:        codes.FailedPrecondition,
			transition:  failureStart,
			reason:      failureSegmentUploading,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc:  "start: the segment grew past the limit",
			group: func() *holdoutdomain.HoldoutGroup { return dueSegmentHoldout(now, []string{}) },
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.expectSegment(&featureproto.Segment{Id: "seg"}, nil)
				h.storage.EXPECT().CountSegmentUsers(
					inHoldoutTx(), "seg", "ns0", int64(holdoutdomain.MaxSegmentUsers+1),
				).Return(int64(holdoutdomain.MaxSegmentUsers+1), nil)
			},
			run:         scheduledStart,
			code:        codes.FailedPrecondition,
			transition:  failureStart,
			reason:      failureSegmentTooLarge,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc: "start: another group is serving",
			group: func() *holdoutdomain.HoldoutGroup {
				group := waitingHoldout(now)
				group.StartAt = now - 60
				return group
			},
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				serving := other
				serving.Status = featureproto.HoldoutGroup_RUNNING
				serving.StartAt, serving.StopAt = now-1_000, now-100
				h.expectRead(group, []holdoutdomain.GroupSnapshot{serving})
			},
			run:         scheduledStart,
			code:        codes.FailedPrecondition,
			transition:  failureStart,
			reason:      failureServingGroupExists,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc: "start: the period overlaps another waiting group",
			group: func() *holdoutdomain.HoldoutGroup {
				group := waitingHoldout(now)
				group.StartAt = now - 60
				return group
			},
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				waiting := other
				waiting.Status = featureproto.HoldoutGroup_WAITING
				waiting.StartAt, waiting.StopAt = now+500, now+5_000
				h.expectRead(group, []holdoutdomain.GroupSnapshot{waiting})
			},
			run:         scheduledStart,
			code:        codes.FailedPrecondition,
			transition:  failureStart,
			reason:      failurePeriodOverlap,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc:  "start: the copy of the segment users fails",
			group: func() *holdoutdomain.HoldoutGroup { return dueSegmentHoldout(now, []string{}) },
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.expectSegment(&featureproto.Segment{Id: "seg"}, nil)
				h.storage.EXPECT().CountSegmentUsers(inHoldoutTx(), "seg", "ns0", gomock.Any()).Return(int64(3), nil)
				h.storage.EXPECT().CreateSegmentUserSnapshot(inHoldoutTx(), "hg", "seg", "ns0").
					Return(int64(0), errors.New("Error 1205 (HY000): Lock wait timeout exceeded"))
			},
			run:         scheduledStart,
			code:        codes.Unknown,
			transition:  failureStart,
			reason:      failureInternal,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAt },
		},
		{
			desc: "start analysis: the write of the group fails",
			group: func() *holdoutdomain.HoldoutGroup {
				group := waitingHoldout(now)
				group.Status = featureproto.HoldoutGroup_RUNNING
				group.StartAt = now - 500
				group.StartAnalysisAt = now - 60
				return group
			},
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.storage.EXPECT().UpdateHoldoutGroup(inHoldoutTx(), gomock.Any()).Return(errors.New("db"))
			},
			run:         scheduledStartAnalysis,
			code:        codes.Unknown,
			transition:  failureStartAnalysis,
			reason:      failureInternal,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StartAnalysisAt },
		},
		{
			desc: "stop: the write of the group fails",
			group: func() *holdoutdomain.HoldoutGroup {
				group := waitingHoldout(now)
				group.Status = featureproto.HoldoutGroup_ANALYSIS
				group.StartAt = now - 500
				group.StopAt = now - 60
				return group
			},
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.storage.EXPECT().UpdateHoldoutGroup(inHoldoutTx(), gomock.Any()).Return(errors.New("db"))
			},
			run:         scheduledStop,
			code:        codes.Unknown,
			transition:  failureStop,
			reason:      failureInternal,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StopAt },
		},
		{
			desc: "stop of a waiting group whose window was missed: marking its start failure fails",
			group: func() *holdoutdomain.HoldoutGroup {
				group := waitingHoldout(now)
				group.StartAt = now - 500
				group.StopAt = now - 60
				return group
			},
			setup: func(h *scheduledFailureTest, group *holdoutdomain.HoldoutGroup) {
				h.expectRead(group, nil)
				h.storage.EXPECT().MarkScheduledStartMissed(inHoldoutTx(), "ns0", "hg", group.StartAt).
					Return(errors.New("db"))
			},
			run:         scheduledStop,
			code:        codes.Unknown,
			transition:  failureStop,
			reason:      failureInternal,
			scheduledAt: func(group *holdoutdomain.HoldoutGroup) int64 { return group.StopAt },
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			h := newScheduledFailureTest(t)
			group := p.group()
			stored := group.Clone()
			h.expectFailedTx(nil)
			p.setup(h, group)
			h.expectRecord(t, nil)

			before := time.Now().Unix()
			err := p.run(createContextWithTokenRoleUnassigned(), h.service)
			after := time.Now().Unix()

			assert.Equal(t, p.code, status.Code(err))
			require.NotNil(t, h.recorded)
			assert.GreaterOrEqual(t, h.recorded.LastFailedAt, before)
			assert.LessOrEqual(t, h.recorded.LastFailedAt, after)
			assert.Equal(t, &holdoutdomain.ScheduledTransitionFailure{
				HoldoutGroupID: "hg",
				EnvironmentID:  "ns0",
				Transition:     p.transition,
				Reason:         p.reason,
				ScheduledAt:    p.scheduledAt(stored),
				FirstFailedAt:  h.recorded.LastFailedAt,
				LastFailedAt:   h.recorded.LastFailedAt,
				Count:          1,
			}, h.recorded)
		})
	}
}

// A transition cut off by the deadline of its request is recorded too: the
// write does not use the context that ended.
func TestScheduledTransitionFailureIsRecordedAfterTheRequestEnded(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()

	t.Run("the deadline passed during the copy of the segment users", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		ctx, cancel := context.WithCancel(createContextWithTokenRoleUnassigned())
		defer cancel()
		group := dueSegmentHoldout(now, []string{})
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		h.expectSegment(&featureproto.Segment{Id: "seg"}, nil)
		h.storage.EXPECT().CountSegmentUsers(inHoldoutTx(), "seg", "ns0", gomock.Any()).Return(int64(3), nil)
		h.storage.EXPECT().CreateSegmentUserSnapshot(inHoldoutTx(), "hg", "seg", "ns0").DoAndReturn(
			func(context.Context, string, string, string) (int64, error) {
				cancel()
				// The driver reports a closed connection, not the context.
				return 0, errors.New("invalid connection")
			},
		)
		h.expectRecord(t, nil)

		err := scheduledStart(ctx, h.service)

		assert.Equal(t, codes.Unknown, status.Code(err))
		require.NotNil(t, h.recorded)
		assert.Equal(t, failureStart, h.recorded.Transition)
		assert.Equal(t, failureTimedOut, h.recorded.Reason)
		assert.Equal(t, group.StartAt, h.recorded.ScheduledAt)
	})

	t.Run("the deadline passed before the transaction read the group", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		ctx, cancel := context.WithCancel(createContextWithTokenRoleUnassigned())
		cancel()
		group := dueSegmentHoldout(now, []string{})
		h.expectFailedTx(context.Canceled)
		h.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").DoAndReturn(
			func(ctx context.Context, _, _ string) (*holdoutdomain.HoldoutGroup, error) {
				assert.NoError(t, ctx.Err(), "the context of the read is alive")
				return group, nil
			},
		)
		h.expectRecord(t, nil)

		err := scheduledStart(ctx, h.service)

		assert.Error(t, err)
		require.NotNil(t, h.recorded)
		assert.Equal(t, failureStart, h.recorded.Transition)
		assert.Equal(t, failureTimedOut, h.recorded.Reason)
		assert.Equal(t, group.StartAt, h.recorded.ScheduledAt)
	})

	t.Run("a known reason is kept when the request has ended as well", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		ctx, cancel := context.WithCancel(createContextWithTokenRoleUnassigned())
		defer cancel()
		h.expectFailedTx(nil)
		h.expectRead(dueSegmentHoldout(now, []string{}), nil)
		h.service.segmentStorage.(*featurestoragemock.MockSegmentStorage).EXPECT().GetSegmentForUpdate(
			inHoldoutTx(), "seg", "ns0",
		).DoAndReturn(func(context.Context, string, string) (*featuredomain.Segment, []string, error) {
			cancel()
			return &featuredomain.Segment{Segment: &featureproto.Segment{Id: "seg", Deleted: true}}, nil, nil
		})
		h.expectRecord(t, nil)

		err := scheduledStart(ctx, h.service)

		assert.Equal(t, codes.NotFound, status.Code(err))
		require.NotNil(t, h.recorded)
		assert.Equal(t, failureSegmentNotFound, h.recorded.Reason)
	})
}

// The transaction can fail before it has read the group. The group is then
// read on its own to learn whether the transition was due.
func TestScheduledTransitionFailureWhenTheTransactionDidNotReadTheGroup(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()

	t.Run("the transaction cannot begin", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := dueSegmentHoldout(now, []string{})
		h.expectFailedTx(errors.New("client: begin tx: too many connections"))
		h.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		h.expectRecord(t, nil)

		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

		assert.Equal(t, codes.Unknown, status.Code(err))
		require.NotNil(t, h.recorded)
		assert.Equal(t, failureStart, h.recorded.Transition)
		assert.Equal(t, failureInternal, h.recorded.Reason)
		assert.Equal(t, group.StartAt, h.recorded.ScheduledAt)
	})

	t.Run("the lock on the environment fails and the transition is not due", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		h.expectFailedTx(nil)
		h.storage.EXPECT().LockEnvironment(inHoldoutTx(), "ns0").Return(errors.New("db"))
		h.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(waitingHoldout(now), nil)
		// start_at has not passed: nothing is recorded.

		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("the group does not exist", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		h.expectFailedTx(nil)
		h.storage.EXPECT().LockEnvironment(inHoldoutTx(), "ns0").Return(nil)
		h.storage.EXPECT().GetHoldoutGroupForUpdate(inHoldoutTx(), "hg", "ns0").
			Return(nil, v2hs.ErrHoldoutGroupNotFound)
		h.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(nil, v2hs.ErrHoldoutGroupNotFound)

		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("the group cannot be read either", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		h.expectFailedTx(errors.New("client: begin tx: too many connections"))
		h.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(nil, errors.New("db"))

		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

		assert.Equal(t, codes.Unknown, status.Code(err))
	})
}

// When the failure cannot be written, the caller still gets the error of the
// transition, with its code.
func TestScheduledTransitionFailureWriteErrorKeepsTheErrorOfTheTransition(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	h := newScheduledFailureTest(t)
	h.expectFailedTx(nil)
	h.expectRead(dueSegmentHoldout(now, []string{}), nil)
	h.expectSegment(&featureproto.Segment{Id: "seg", Deleted: true}, nil)
	h.expectRecord(t, errors.New("db"))

	err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

	assert.Equal(t, codes.NotFound, status.Code(err))
	// The details of a status are not in a fixed order, so the messages
	// are compared.
	assert.Equal(
		t,
		status.Convert(holdoutStatus(holdoutdomain.ErrSegmentNotFound)).Message(),
		status.Convert(err).Message(),
	)
}

// Only a transition of the schedule leaves a failure. The holdout storage has
// no expectation for RecordScheduledTransitionFailure in these cases.
func TestScheduledTransitionFailureIsNotRecorded(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()

	t.Run("a manual start that fails", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		h.expectFailedTx(nil)
		h.expectRead(dueSegmentHoldout(now, []string{}), nil)
		h.expectSegment(&featureproto.Segment{Id: "seg", Deleted: true}, nil)
		_, err := h.service.StartHoldoutGroup(
			createContextWithTokenRoleUnassigned(),
			&featureproto.StartHoldoutGroupRequest{Id: "hg", EnvironmentId: "ns0"},
		)
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("a manual stop that fails", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 500
		group.StopAt = now - 60
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		h.storage.EXPECT().UpdateHoldoutGroup(inHoldoutTx(), gomock.Any()).Return(errors.New("db"))
		_, err := h.service.StopHoldoutGroup(
			createContextWithTokenRoleUnassigned(),
			&featureproto.StopHoldoutGroupRequest{Id: "hg", EnvironmentId: "ns0"},
		)
		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("an archive that fails", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_STOPPED
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		h.storage.EXPECT().UpdateHoldoutGroup(inHoldoutTx(), gomock.Any()).Return(errors.New("db"))
		_, err := h.service.ArchiveHoldoutGroup(
			createContextWithTokenRoleUnassigned(),
			&featureproto.ArchiveHoldoutGroupRequest{Id: "hg", EnvironmentId: "ns0"},
		)
		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("a scheduled start of a group whose start_at has not passed", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		h.expectFailedTx(nil)
		h.expectRead(waitingHoldout(now), nil)
		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("a scheduled start of a group that another request has started", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 60
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("a scheduled analysis of a group without start_analysis_at", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 60
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		err := scheduledStartAnalysis(createContextWithTokenRoleUnassigned(), h.service)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("a scheduled stop of a group whose stop_at has not passed", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 60
		h.expectFailedTx(nil)
		h.expectRead(group, nil)
		err := scheduledStop(createContextWithTokenRoleUnassigned(), h.service)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("a scheduled start from an account that is not an organization admin", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_EDITOR,
		)
		// No transaction and no statement are expected.
		service.holdoutStorage = holdoutmock.NewMockHoldoutStorage(controller)
		err := scheduledStart(createContextWithTokenRoleUnassigned(), service)
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("a scheduled start without a group id", func(t *testing.T) {
		t.Parallel()
		h := newScheduledFailureTest(t)
		_, err := h.service.StartHoldoutGroup(
			createContextWithTokenRoleUnassigned(),
			&featureproto.StartHoldoutGroupRequest{
				EnvironmentId: "ns0", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}

// A group without goals whose scheduled start keeps failing adds nothing to
// the analytics pipeline: every run reads the group and writes its failure,
// and neither reads nor writes an experiment, publishes nothing and writes
// no cache. The mocks of newScheduledFailureTest have no expectations for
// those.
func TestScheduledTransitionFailureOfAGroupWithoutGoalsAddsNothing(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	h := newScheduledFailureTest(t)
	for run := 0; run < 3; run++ {
		h.expectFailedTx(nil)
		h.expectRead(dueSegmentHoldout(now, []string{}), nil)
		h.expectSegment(nil, v2fs.ErrSegmentNotFound)
		h.expectRecord(t, nil)

		err := scheduledStart(createContextWithTokenRoleUnassigned(), h.service)

		assert.Equal(t, codes.NotFound, status.Code(err))
		require.NotNil(t, h.recorded)
		assert.Equal(t, failureSegmentNotFound, h.recorded.Reason)
		h.recorded = nil
	}
}

// The scheduled stop of a group that never started keeps the failure of its
// start: the stop marks it in its own transaction, and the group it returns
// carries it.
func TestScheduledStopOfAGroupThatNeverStartedKeepsItsStartFailure(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	group := waitingHoldout(now)
	group.StartAt = now - 500
	group.StopAt = now - 60
	startAt := group.StartAt

	service.dbClient.(*databasemock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(context.WithValue(ctx, holdoutTxKey{}, true))
	})
	expectHoldoutEvents(t, service, controller, 1, eventproto.Event_HOLDOUT_GROUP_STOPPED)
	storage.EXPECT().LockEnvironment(inHoldoutTx(), "ns0").Return(nil)
	storage.EXPECT().GetHoldoutGroupForUpdate(inHoldoutTx(), "hg", "ns0").Return(group, nil)
	storage.EXPECT().ListActiveGroups(inHoldoutTx(), "ns0").Return(nil, nil)
	marked := storage.EXPECT().MarkScheduledStartMissed(inHoldoutTx(), "ns0", "hg", startAt).Return(nil)
	storage.EXPECT().UpdateHoldoutGroup(inHoldoutTx(), gomock.Any()).Return(nil).After(marked)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
		[]*holdoutdomain.ScheduledTransitionFailure{{
			HoldoutGroupID: "hg",
			EnvironmentID:  "ns0",
			Transition:     failureStart,
			Reason:         failureSegmentNotFound,
			ScheduledAt:    startAt,
			FirstFailedAt:  now - 400,
			LastFailedAt:   now - 100,
			Count:          6,
			StartMissed:    true,
		}}, nil,
	)

	resp, err := service.StopHoldoutGroup(createContextWithTokenRoleUnassigned(), &featureproto.StopHoldoutGroupRequest{
		Id: "hg", EnvironmentId: "ns0", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
	})

	require.NoError(t, err)
	assert.Equal(t, featureproto.HoldoutGroup_STOPPED, resp.HoldoutGroup.Status)
	assert.True(t, proto.Equal(&featureproto.HoldoutGroupScheduledTransitionFailure{
		Transition:    failureStart,
		Reason:        failureSegmentNotFound,
		FirstFailedAt: now - 400,
		LastFailedAt:  now - 100,
		Count:         6,
	}, resp.HoldoutGroup.LastScheduledTransitionFailure), "got %v", resp.HoldoutGroup.LastScheduledTransitionFailure)
}

// Only the stop of a group that never started marks a start failure. The
// holdout storage of expectTransition has no expectation for
// MarkScheduledStartMissed.
func TestOtherTransitionsDoNotMarkAStartFailure(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()

	t.Run("scheduled stop of a running group", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service, storage := newHoldoutService(t, controller)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 500
		group.StopAt = now - 60
		expectTransition(t, service, storage, controller, group, nil, eventproto.Event_HOLDOUT_GROUP_STOPPED)
		require.NoError(t, scheduledStop(createContextWithTokenRoleUnassigned(), service))
	})

	t.Run("scheduled start", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service, storage := newHoldoutService(t, controller)
		group := waitingHoldout(now)
		group.StartAt = now - 60
		expectTransition(t, service, storage, controller, group, nil, eventproto.Event_HOLDOUT_GROUP_STARTED)
		require.NoError(t, scheduledStart(createContextWithTokenRoleUnassigned(), service))
	})
}

func storedStartFailure(groupID string, scheduledAt, now int64) *holdoutdomain.ScheduledTransitionFailure {
	return &holdoutdomain.ScheduledTransitionFailure{
		HoldoutGroupID: groupID,
		EnvironmentID:  "ns0",
		Transition:     failureStart,
		Reason:         failurePeriodOverlap,
		ScheduledAt:    scheduledAt,
		FirstFailedAt:  now - 400,
		LastFailedAt:   now - 100,
		Count:          6,
	}
}

func TestGetHoldoutGroupReturnsTheLastScheduledTransitionFailure(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	// Reading a group needs the viewer role, and so does reading its failure.
	viewer := func(t *testing.T) (*FeatureService, *holdoutmock.MockHoldoutStorage) {
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_VIEWER,
		)
		storage := holdoutmock.NewMockHoldoutStorage(controller)
		service.holdoutStorage = storage
		return service, storage
	}
	get := func(service *FeatureService) (*featureproto.HoldoutGroup, error) {
		resp, err := service.GetHoldoutGroup(
			createContextWithTokenRoleUnassigned(),
			&featureproto.GetHoldoutGroupRequest{Id: "hg", EnvironmentId: "ns0"},
		)
		if err != nil {
			return nil, err
		}
		return resp.HoldoutGroup, nil
	}

	t.Run("the failure applies to the group", func(t *testing.T) {
		t.Parallel()
		service, storage := viewer(t)
		group := waitingHoldout(now)
		group.StartAt = now - 500
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
			[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
		)
		got, err := get(service)
		require.NoError(t, err)
		assert.True(t, proto.Equal(&featureproto.HoldoutGroupScheduledTransitionFailure{
			Transition:    failureStart,
			Reason:        failurePeriodOverlap,
			FirstFailedAt: now - 400,
			LastFailedAt:  now - 100,
			Count:         6,
		}, got.LastScheduledTransitionFailure), "got %v", got.LastScheduledTransitionFailure)
	})

	t.Run("the start was rescheduled since the failure", func(t *testing.T) {
		t.Parallel()
		service, storage := viewer(t)
		group := waitingHoldout(now)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
			[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
		)
		got, err := get(service)
		require.NoError(t, err)
		assert.Nil(t, got.LastScheduledTransitionFailure)
	})

	t.Run("the group has started since the failure", func(t *testing.T) {
		t.Parallel()
		service, storage := viewer(t)
		group := waitingHoldout(now)
		group.Status = featureproto.HoldoutGroup_RUNNING
		group.StartAt = now - 500
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
			[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
		)
		got, err := get(service)
		require.NoError(t, err)
		assert.Nil(t, got.LastScheduledTransitionFailure)
	})

	t.Run("no stored failure", func(t *testing.T) {
		t.Parallel()
		service, storage := viewer(t)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(waitingHoldout(now), nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		got, err := get(service)
		require.NoError(t, err)
		assert.Nil(t, got.LastScheduledTransitionFailure)
	})

	t.Run("the failure cannot be read", func(t *testing.T) {
		t.Parallel()
		service, storage := viewer(t)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(waitingHoldout(now), nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
		storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).
			Return(nil, errors.New("db"))
		_, err := get(service)
		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("an account without a role in the environment reads neither", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_UNASSIGNED,
		)
		service.holdoutStorage = holdoutmock.NewMockHoldoutStorage(controller)
		_, err := get(service)
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
	})
}

func TestListHoldoutGroupsReturnsTheLastScheduledTransitionFailures(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	group := func(id string, status featureproto.HoldoutGroup_Status, startAt int64) *holdoutdomain.HoldoutGroup {
		g := waitingHoldout(now)
		g.Id = id
		g.Status = status
		g.StartAt = startAt
		return g
	}
	failing := group("failing", featureproto.HoldoutGroup_WAITING, now-500)
	rescheduled := group("rescheduled", featureproto.HoldoutGroup_WAITING, now+500)
	started := group("started", featureproto.HoldoutGroup_RUNNING, now-500)
	never := group("never", featureproto.HoldoutGroup_WAITING, now-500)
	ids := []string{"failing", "rescheduled", "started", "never"}
	storage.EXPECT().ListHoldoutGroups(gomock.Any(), gomock.Any()).Return(
		[]*holdoutdomain.HoldoutGroup{failing, rescheduled, started, never}, 4, int64(4), nil,
	)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", ids).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", ids).Return(
		[]*holdoutdomain.ScheduledTransitionFailure{
			storedStartFailure("started", now-500, now),
			storedStartFailure("failing", now-500, now),
			storedStartFailure("rescheduled", now-500, now),
			storedStartFailure("not-listed", now-500, now),
		}, nil,
	)

	resp, err := service.ListHoldoutGroups(
		createContextWithTokenRoleUnassigned(),
		&featureproto.ListHoldoutGroupsRequest{EnvironmentId: "ns0"},
	)

	require.NoError(t, err)
	require.Len(t, resp.HoldoutGroups, 4)
	require.NotNil(t, resp.HoldoutGroups[0].LastScheduledTransitionFailure)
	assert.Equal(t, failurePeriodOverlap, resp.HoldoutGroups[0].LastScheduledTransitionFailure.Reason)
	assert.Equal(t, int32(6), resp.HoldoutGroups[0].LastScheduledTransitionFailure.Count)
	assert.Nil(t, resp.HoldoutGroups[1].LastScheduledTransitionFailure)
	assert.Nil(t, resp.HoldoutGroups[2].LastScheduledTransitionFailure)
	assert.Nil(t, resp.HoldoutGroups[3].LastScheduledTransitionFailure)
}

func TestListHoldoutGroupsFailsWhenTheFailuresCannotBeRead(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	storage.EXPECT().ListHoldoutGroups(gomock.Any(), gomock.Any()).Return(
		[]*holdoutdomain.HoldoutGroup{waitingHoldout(now)}, 1, int64(1), nil,
	)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).
		Return(nil, errors.New("db"))
	_, err := service.ListHoldoutGroups(
		createContextWithTokenRoleUnassigned(),
		&featureproto.ListHoldoutGroupsRequest{EnvironmentId: "ns0"},
	)
	assert.Equal(t, codes.Unknown, status.Code(err))
}

// An edit that does not reschedule the failed transition returns the group
// with its failure, and the audit log entry of the edit does not carry it:
// the entry is built from the stored group.
func TestUpdateHoldoutGroupKeepsTheFailureOutOfTheAuditLog(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	group := waitingHoldout(now)
	group.StartAt = now - 500
	expectTx(service)
	var event *eventproto.Event
	pub := publishermock.NewMockPublisher(controller)
	service.domainPublisher = pub
	pub.EXPECT().PublishMulti(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, messages []publisher.Message) map[string]error {
			require.Len(t, messages, 1)
			event = messages[0].(*eventproto.Event)
			return nil
		},
	)
	storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
	storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "hg", "ns0").Return(group, nil)
	storage.EXPECT().UpdateHoldoutGroup(gomock.Any(), gomock.Any()).Return(nil)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
		[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
	)

	resp, err := service.UpdateHoldoutGroup(createContextWithTokenRoleUnassigned(), &featureproto.UpdateHoldoutGroupRequest{
		Id:            "hg",
		EnvironmentId: "ns0",
		Name:          wrapperspb.String("renamed"),
	})

	require.NoError(t, err)
	require.NotNil(t, resp.HoldoutGroup.LastScheduledTransitionFailure)
	assert.Equal(t, failurePeriodOverlap, resp.HoldoutGroup.LastScheduledTransitionFailure.Reason)
	require.NotNil(t, event)
	for _, data := range []string{event.EntityData, event.PreviousEntityData} {
		var logged featureproto.HoldoutGroup
		require.NoError(t, protojson.Unmarshal([]byte(data), &logged))
		assert.Equal(t, "hg", logged.Id)
		assert.Nil(t, logged.LastScheduledTransitionFailure)
	}
}

// An edit of the time the failed transition is scheduled for returns the
// group without the failure.
func TestUpdateHoldoutGroupOfTheScheduledTimeClearsTheFailure(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	group := waitingHoldout(now)
	group.StartAt = now - 500
	expectTx(service)
	expectHoldoutEvents(t, service, controller, 1, eventproto.Event_HOLDOUT_GROUP_UPDATED)
	storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
	storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "hg", "ns0").Return(group, nil)
	storage.EXPECT().ListActiveGroups(gomock.Any(), "ns0").Return(nil, nil)
	storage.EXPECT().UpdateHoldoutGroup(gomock.Any(), gomock.Any()).Return(nil)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
		[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
	)

	resp, err := service.UpdateHoldoutGroup(createContextWithTokenRoleUnassigned(), &featureproto.UpdateHoldoutGroupRequest{
		Id:            "hg",
		EnvironmentId: "ns0",
		StartAt:       wrapperspb.Int64(now + 200),
	})

	require.NoError(t, err)
	assert.Equal(t, now+200, resp.HoldoutGroup.StartAt)
	assert.Nil(t, resp.HoldoutGroup.LastScheduledTransitionFailure)
}

// A manual start of a group whose scheduled start failed returns the group
// without the failure.
func TestManualStartClearsTheFailureOfTheScheduledStart(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	group := waitingHoldout(now)
	group.StartAt = now - 500
	expectTx(service)
	expectHoldoutEvents(t, service, controller, 1, eventproto.Event_HOLDOUT_GROUP_STARTED)
	storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
	storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "hg", "ns0").Return(group, nil)
	storage.EXPECT().ListActiveGroups(gomock.Any(), "ns0").Return(nil, nil)
	storage.EXPECT().UpdateHoldoutGroup(gomock.Any(), gomock.Any()).Return(nil)
	storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"hg"}).Return(nil, nil)
	storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
		[]*holdoutdomain.ScheduledTransitionFailure{storedStartFailure("hg", now-500, now)}, nil,
	)

	resp, err := service.StartHoldoutGroup(createContextWithTokenRoleUnassigned(), &featureproto.StartHoldoutGroupRequest{
		Id: "hg", EnvironmentId: "ns0",
	})

	require.NoError(t, err)
	assert.Equal(t, featureproto.HoldoutGroup_RUNNING, resp.HoldoutGroup.Status)
	assert.Equal(t, now-500, resp.HoldoutGroup.StartAt)
	assert.Nil(t, resp.HoldoutGroup.LastScheduledTransitionFailure)
}
