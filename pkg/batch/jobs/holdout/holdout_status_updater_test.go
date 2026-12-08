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

package holdout

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	envmock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	fcmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestUpdateStatus(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	past := time.Date(2019, 12, 25, 0, 0, 0, 0, time.UTC).Unix()
	future := time.Date(2100, 12, 25, 0, 0, 0, 0, time.UTC).Unix()

	patterns := []struct {
		desc     string
		setup    func(t *testing.T, u *statusUpdater)
		input    *featureproto.HoldoutGroup
		expected error
	}{
		{
			desc: "waiting group is not due",
			input: &featureproto.HoldoutGroup{
				Id:      "hg",
				Status:  featureproto.HoldoutGroup_WAITING,
				StartAt: future,
				StopAt:  future + 100,
			},
		},
		{
			desc: "waiting group starts",
			setup: func(t *testing.T, u *statusUpdater) {
				u.featureClient.(*fcmock.MockClient).EXPECT().
					StartHoldoutGroup(gomock.Any(), &featureproto.StartHoldoutGroupRequest{
						Id:            "hg",
						EnvironmentId: "env",
						Mode:          featureproto.StartHoldoutGroupRequest_SCHEDULED,
					}).
					Return(&featureproto.StartHoldoutGroupResponse{}, nil)
			},
			input: &featureproto.HoldoutGroup{
				Id:      "hg",
				Status:  featureproto.HoldoutGroup_WAITING,
				StartAt: past,
				StopAt:  future,
			},
		},
		{
			desc: "start failure is returned",
			setup: func(t *testing.T, u *statusUpdater) {
				u.featureClient.(*fcmock.MockClient).EXPECT().
					StartHoldoutGroup(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("start failed"))
			},
			input: &featureproto.HoldoutGroup{
				Id:      "hg",
				Status:  featureproto.HoldoutGroup_WAITING,
				StartAt: past,
				StopAt:  future,
			},
			expected: errors.New("start failed"),
		},
		{
			desc: "running group starts analysis",
			setup: func(t *testing.T, u *statusUpdater) {
				u.featureClient.(*fcmock.MockClient).EXPECT().
					StartHoldoutGroupAnalysis(gomock.Any(), &featureproto.StartHoldoutGroupAnalysisRequest{
						Id:            "hg",
						EnvironmentId: "env",
						Mode:          featureproto.StartHoldoutGroupAnalysisRequest_SCHEDULED,
					}).
					Return(&featureproto.StartHoldoutGroupAnalysisResponse{}, nil)
			},
			input: &featureproto.HoldoutGroup{
				Id:              "hg",
				Status:          featureproto.HoldoutGroup_RUNNING,
				StartAt:         past,
				StartAnalysisAt: past,
				StopAt:          future,
			},
		},
		{
			desc: "running group stops when stop_at has passed",
			setup: func(t *testing.T, u *statusUpdater) {
				u.featureClient.(*fcmock.MockClient).EXPECT().
					StopHoldoutGroup(gomock.Any(), &featureproto.StopHoldoutGroupRequest{
						Id:            "hg",
						EnvironmentId: "env",
						Mode:          featureproto.StopHoldoutGroupRequest_SCHEDULED,
					}).
					Return(&featureproto.StopHoldoutGroupResponse{}, nil)
			},
			input: &featureproto.HoldoutGroup{
				Id:              "hg",
				Status:          featureproto.HoldoutGroup_RUNNING,
				StartAt:         past,
				StartAnalysisAt: past,
				StopAt:          past,
			},
		},
		{
			desc: "analysis group stops when stop_at has passed",
			setup: func(t *testing.T, u *statusUpdater) {
				u.featureClient.(*fcmock.MockClient).EXPECT().
					StopHoldoutGroup(gomock.Any(), gomock.Any()).
					Return(&featureproto.StopHoldoutGroupResponse{}, nil)
			},
			input: &featureproto.HoldoutGroup{
				Id:      "hg",
				Status:  featureproto.HoldoutGroup_ANALYSIS,
				StartAt: past,
				StopAt:  past,
			},
		},
		{
			desc: "running group is not due",
			input: &featureproto.HoldoutGroup{
				Id:      "hg",
				Status:  featureproto.HoldoutGroup_RUNNING,
				StartAt: past,
				StopAt:  future,
			},
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			updater := newMockStatusUpdater(t, mockController)
			if p.setup != nil {
				p.setup(t, updater)
			}
			err := updater.updateStatus(context.Background(), "env", p.input, time.Now())
			assert.Equal(t, p.expected, err)
		})
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	past := time.Date(2019, 12, 25, 0, 0, 0, 0, time.UTC).Unix()
	future := time.Date(2100, 12, 25, 0, 0, 0, 0, time.UTC).Unix()

	t.Run("environment list failure", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(nil, errors.New("list failed"))
		assert.EqualError(t, updater.Run(context.Background()), "list failed")
	})

	t.Run("starts a due waiting group", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), &environmentproto.ListEnvironmentsV2Request{
				PageSize: environmentListPageSize,
				Archived: &wrapperspb.BoolValue{Value: false},
			},
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env"}},
		}, nil)
		updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
			gomock.Any(), gomock.Any(),
		).Return(&featureproto.ListHoldoutGroupsResponse{
			HoldoutGroups: []*featureproto.HoldoutGroup{
				{Id: "later", Status: featureproto.HoldoutGroup_WAITING, StartAt: future, StopAt: future + 10},
				{Id: "due", Status: featureproto.HoldoutGroup_WAITING, StartAt: past, StopAt: future},
			},
		}, nil)
		updater.featureClient.(*fcmock.MockClient).EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "due", EnvironmentId: "env", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StartHoldoutGroupResponse{}, nil)
		assert.NoError(t, updater.Run(context.Background()))
	})

	t.Run("skips the legacy environment with an empty ID", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: ""}, {Id: "env"}},
		}, nil)
		// ListHoldoutGroups rejects an empty environment_id, so the legacy
		// environment must not be queried; the other environments still are.
		updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
			gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, req *featureproto.ListHoldoutGroupsRequest, _ ...grpc.CallOption) (*featureproto.ListHoldoutGroupsResponse, error) {
			assert.Equal(t, "env", req.EnvironmentId)
			return &featureproto.ListHoldoutGroupsResponse{}, nil
		}).Times(1)
		assert.NoError(t, updater.Run(context.Background()))
	})

	t.Run("group list failure is returned", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env"}},
		}, nil)
		updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
			gomock.Any(), gomock.Any(),
		).Return(nil, errors.New("groups failed"))
		assert.EqualError(t, updater.Run(context.Background()), "groups failed")
	})

	t.Run("stops an expired predecessor before starting the successor listed first", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env"}},
		}, nil)
		updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
			gomock.Any(), gomock.Any(),
		).Return(&featureproto.ListHoldoutGroupsResponse{
			HoldoutGroups: []*featureproto.HoldoutGroup{
				{Id: "successor", Status: featureproto.HoldoutGroup_WAITING, StartAt: past, StopAt: future},
				{Id: "predecessor", Status: featureproto.HoldoutGroup_RUNNING, StartAt: past - 100, StopAt: past},
				{Id: "missed", Status: featureproto.HoldoutGroup_WAITING, StartAt: past - 200, StopAt: past},
			},
		}, nil)
		stopPredecessor := updater.featureClient.(*fcmock.MockClient).EXPECT().StopHoldoutGroup(
			gomock.Any(), &featureproto.StopHoldoutGroupRequest{
				Id: "predecessor", EnvironmentId: "env", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StopHoldoutGroupResponse{}, nil)
		stopMissed := updater.featureClient.(*fcmock.MockClient).EXPECT().StopHoldoutGroup(
			gomock.Any(), &featureproto.StopHoldoutGroupRequest{
				Id: "missed", EnvironmentId: "env", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StopHoldoutGroupResponse{}, nil)
		startSuccessor := updater.featureClient.(*fcmock.MockClient).EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "successor", EnvironmentId: "env", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StartHoldoutGroupResponse{}, nil)
		gomock.InOrder(stopPredecessor, stopMissed, startSuccessor)
		assert.NoError(t, updater.Run(context.Background()))
	})

	t.Run("a group whose transition failed is tried again on every run", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		const runs = 3
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env"}},
		}, nil).Times(runs)
		// The feature service returns the group with the failure of the
		// run before. The job does not read it: the group is due, so it is
		// started again, and the other group is not held back by it.
		updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
			gomock.Any(), gomock.Any(),
		).Return(&featureproto.ListHoldoutGroupsResponse{
			HoldoutGroups: []*featureproto.HoldoutGroup{
				{
					Id: "failing", Status: featureproto.HoldoutGroup_WAITING, StartAt: past, StopAt: future,
					LastScheduledTransitionFailure: &featureproto.HoldoutGroupScheduledTransitionFailure{
						Transition:    featureproto.HoldoutGroupScheduledTransitionFailure_START,
						Reason:        featureproto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP,
						FirstFailedAt: past + 10,
						LastFailedAt:  past + 20,
						Count:         2,
					},
				},
				{Id: "expired", Status: featureproto.HoldoutGroup_ANALYSIS, StartAt: past - 100, StopAt: past},
			},
		}, nil).Times(runs)
		startFailed := status.Error(codes.FailedPrecondition, "period overlaps holdout group")
		updater.featureClient.(*fcmock.MockClient).EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "failing", EnvironmentId: "env", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).Return(nil, startFailed).Times(runs)
		updater.featureClient.(*fcmock.MockClient).EXPECT().StopHoldoutGroup(
			gomock.Any(), &featureproto.StopHoldoutGroupRequest{
				Id: "expired", EnvironmentId: "env", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StopHoldoutGroupResponse{}, nil).Times(runs)
		for run := 0; run < runs; run++ {
			assert.Equal(t, startFailed, updater.Run(context.Background()))
		}
	})

	t.Run("starts a SEGMENT group after the transitions of every environment", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env-segment"}, {Id: "env-stop"}, {Id: "env-hash"}},
		}, nil)
		groups := map[string][]*featureproto.HoldoutGroup{
			"env-segment": {
				{
					Id: "segment", Status: featureproto.HoldoutGroup_WAITING, StartAt: past, StopAt: future,
					AssignmentType: featureproto.HoldoutGroup_SEGMENT,
				},
				{
					Id: "analysis", Status: featureproto.HoldoutGroup_RUNNING, StartAt: past - 100,
					StartAnalysisAt: past, StopAt: future,
				},
			},
			"env-stop": {
				{
					Id: "expired", Status: featureproto.HoldoutGroup_RUNNING, StartAt: past - 100, StopAt: past,
					AssignmentType: featureproto.HoldoutGroup_SEGMENT,
				},
			},
			"env-hash": {
				{Id: "hash", Status: featureproto.HoldoutGroup_WAITING, StartAt: past, StopAt: future},
			},
		}
		client := updater.featureClient.(*fcmock.MockClient)
		client.EXPECT().ListHoldoutGroups(gomock.Any(), gomock.Any()).DoAndReturn(
			func(
				_ context.Context, req *featureproto.ListHoldoutGroupsRequest, _ ...grpc.CallOption,
			) (*featureproto.ListHoldoutGroupsResponse, error) {
				return &featureproto.ListHoldoutGroupsResponse{HoldoutGroups: groups[req.EnvironmentId]}, nil
			}).Times(3)
		startAnalysis := client.EXPECT().StartHoldoutGroupAnalysis(
			gomock.Any(), &featureproto.StartHoldoutGroupAnalysisRequest{
				Id: "analysis", EnvironmentId: "env-segment",
				Mode: featureproto.StartHoldoutGroupAnalysisRequest_SCHEDULED,
			},
		).Return(&featureproto.StartHoldoutGroupAnalysisResponse{}, nil)
		stopExpired := client.EXPECT().StopHoldoutGroup(
			gomock.Any(), &featureproto.StopHoldoutGroupRequest{
				Id: "expired", EnvironmentId: "env-stop", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StopHoldoutGroupResponse{}, nil)
		startHash := client.EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "hash", EnvironmentId: "env-hash", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StartHoldoutGroupResponse{}, nil)
		startSegment := client.EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "segment", EnvironmentId: "env-segment", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).Return(&featureproto.StartHoldoutGroupResponse{}, nil)
		gomock.InOrder(startAnalysis, stopExpired, startHash, startSegment)
		assert.NoError(t, updater.Run(context.Background()))
	})

	t.Run("a group that becomes due during an earlier transition waits for the next run", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		listed := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		current := listed
		updater.now = func() time.Time { return current }
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env"}},
		}, nil)
		client := updater.featureClient.(*fcmock.MockClient)
		client.EXPECT().ListHoldoutGroups(gomock.Any(), gomock.Any()).Return(&featureproto.ListHoldoutGroupsResponse{
			HoldoutGroups: []*featureproto.HoldoutGroup{
				{
					Id: "segment", Status: featureproto.HoldoutGroup_WAITING,
					StartAt: listed.Unix() + 10, StopAt: listed.Unix() + 1000,
					AssignmentType: featureproto.HoldoutGroup_SEGMENT,
				},
				{
					Id: "hash", Status: featureproto.HoldoutGroup_WAITING,
					StartAt: listed.Unix() + 10, StopAt: listed.Unix() + 1000,
				},
				{
					Id: "expired", Status: featureproto.HoldoutGroup_RUNNING,
					StartAt: listed.Unix() - 100, StopAt: listed.Unix() - 10,
				},
			},
		}, nil)
		// The stop takes long enough for the start_at of the waiting groups
		// to pass. Neither was due when the run read the clock for the
		// environment, so neither is started: a SEGMENT start decided after
		// that would not have been set aside, and would run with the whole
		// time of the run. StartHoldoutGroup has no expectation.
		client.EXPECT().StopHoldoutGroup(
			gomock.Any(), &featureproto.StopHoldoutGroupRequest{
				Id: "expired", EnvironmentId: "env", Mode: featureproto.StopHoldoutGroupRequest_SCHEDULED,
			},
		).DoAndReturn(func(
			context.Context, *featureproto.StopHoldoutGroupRequest, ...grpc.CallOption,
		) (*featureproto.StopHoldoutGroupResponse, error) {
			current = listed.Add(20 * time.Second)
			return &featureproto.StopHoldoutGroupResponse{}, nil
		})
		assert.NoError(t, updater.Run(context.Background()))
	})

	t.Run("a SEGMENT start that uses up its share leaves the others their time", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		updater := newStatusUpdater(t, controller)
		timeout := time.Second
		updater.opts = &jobs.Options{Timeout: timeout}
		updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
			gomock.Any(), gomock.Any(),
		).Return(&environmentproto.ListEnvironmentsV2Response{
			Environments: []*environmentproto.EnvironmentV2{{Id: "env-slow"}, {Id: "env-other"}},
		}, nil)
		client := updater.featureClient.(*fcmock.MockClient)
		client.EXPECT().ListHoldoutGroups(gomock.Any(), gomock.Any()).DoAndReturn(
			func(
				_ context.Context, req *featureproto.ListHoldoutGroupsRequest, _ ...grpc.CallOption,
			) (*featureproto.ListHoldoutGroupsResponse, error) {
				return &featureproto.ListHoldoutGroupsResponse{HoldoutGroups: []*featureproto.HoldoutGroup{{
					Id: "group-" + req.EnvironmentId, Status: featureproto.HoldoutGroup_WAITING,
					StartAt: past, StopAt: future, AssignmentType: featureproto.HoldoutGroup_SEGMENT,
				}}}, nil
			}).Times(2)
		begin := time.Now()
		// The first start never answers, like a copy of a segment that is too
		// large: it must be cut off after half of the run, not at its end.
		slow := client.EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "group-env-slow", EnvironmentId: "env-slow", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).DoAndReturn(func(
			ctx context.Context, _ *featureproto.StartHoldoutGroupRequest, _ ...grpc.CallOption,
		) (*featureproto.StartHoldoutGroupResponse, error) {
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			assert.LessOrEqual(t, deadline.Sub(begin), timeout/2+50*time.Millisecond)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		other := client.EXPECT().StartHoldoutGroup(
			gomock.Any(), &featureproto.StartHoldoutGroupRequest{
				Id: "group-env-other", EnvironmentId: "env-other", Mode: featureproto.StartHoldoutGroupRequest_SCHEDULED,
			},
		).DoAndReturn(func(
			ctx context.Context, _ *featureproto.StartHoldoutGroupRequest, _ ...grpc.CallOption,
		) (*featureproto.StartHoldoutGroupResponse, error) {
			// The last start has all the time that is left.
			assert.NoError(t, ctx.Err())
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			assert.Greater(t, time.Until(deadline), timeout/4)
			return &featureproto.StartHoldoutGroupResponse{}, nil
		})
		gomock.InOrder(slow, other)
		assert.ErrorIs(t, updater.Run(context.Background()), context.DeadlineExceeded)
	})
}

func TestListPagination(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	updater := newStatusUpdater(t, controller)

	environments := make([]*environmentproto.EnvironmentV2, int(environmentListPageSize))
	for i := range environments {
		environments[i] = &environmentproto.EnvironmentV2{Id: "env"}
	}
	updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
		gomock.Any(), gomock.Any(),
	).Return(&environmentproto.ListEnvironmentsV2Response{Environments: environments, Cursor: "next"}, nil)
	updater.environmentClient.(*envmock.MockClient).EXPECT().ListEnvironmentsV2(
		gomock.Any(), gomock.Any(),
	).Return(&environmentproto.ListEnvironmentsV2Response{
		Environments: []*environmentproto.EnvironmentV2{{Id: "last"}},
	}, nil)
	listed, err := updater.listEnvironments(context.Background())
	require.NoError(t, err)
	assert.Len(t, listed, int(environmentListPageSize)+1)

	groups := make([]*featureproto.HoldoutGroup, int(holdoutListPageSize))
	for i := range groups {
		groups[i] = &featureproto.HoldoutGroup{Id: "g"}
	}
	updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
		gomock.Any(), gomock.Any(),
	).Return(&featureproto.ListHoldoutGroupsResponse{HoldoutGroups: groups, Cursor: "next"}, nil)
	updater.featureClient.(*fcmock.MockClient).EXPECT().ListHoldoutGroups(
		gomock.Any(), gomock.Any(),
	).Return(&featureproto.ListHoldoutGroupsResponse{
		HoldoutGroups: []*featureproto.HoldoutGroup{{Id: "last"}},
	}, nil)
	listedGroups, err := updater.listGroups(context.Background(), "env")
	require.NoError(t, err)
	assert.Len(t, listedGroups, int(holdoutListPageSize)+1)
}

func newStatusUpdater(t *testing.T, controller *gomock.Controller) *statusUpdater {
	t.Helper()
	return &statusUpdater{
		environmentClient: envmock.NewMockClient(controller),
		featureClient:     fcmock.NewMockClient(controller),
		opts:              &jobs.Options{Timeout: 5 * time.Second},
		logger:            zap.NewNop(),
		now:               time.Now,
	}
}

func newMockStatusUpdater(t *testing.T, c *gomock.Controller) *statusUpdater {
	t.Helper()
	return &statusUpdater{
		featureClient: fcmock.NewMockClient(c),
		opts: &jobs.Options{
			Timeout: 5 * time.Second,
		},
		logger: zap.NewNop(),
		now:    time.Now,
	}
}
