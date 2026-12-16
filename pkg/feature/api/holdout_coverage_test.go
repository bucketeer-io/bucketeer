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
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/wrapperspb"

	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// coverageTest is a holdout service whose collaborators fail the test when
// they are reached without an expectation: the holdout storage, the
// experiment storage, the experiment service, the holdout serving cache and
// both publishers.
type coverageTest struct {
	service *FeatureService
	storage *holdoutmock.MockHoldoutStorage
	// domain is the publisher of the audit log events.
	domain *publishermock.MockPublisher
	// event is the event the service published, when expectEvent was called.
	event *eventproto.Event
}

func newCoverageTest(t *testing.T) *coverageTest {
	t.Helper()
	controller := gomock.NewController(t)
	service, storage := newHoldoutService(t, controller)
	service.experimentClient = experimentclientmock.NewMockClient(controller)
	service.holdoutGroupCache = cachev3mock.NewMockHoldoutGroupCache(controller)
	service.segmentUsersPublisher = publishermock.NewMockPublisher(controller)
	domain := publishermock.NewMockPublisher(controller)
	service.domainPublisher = domain
	return &coverageTest{service: service, storage: storage, domain: domain}
}

// expectLockedGroup expects the transaction of a dismissal or a restore to
// lock the environment and load the group.
func (c *coverageTest) expectLockedGroup(group *holdoutdomain.HoldoutGroup) {
	expectTx(c.service)
	c.storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
	c.storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "hg", "ns0").Return(group, nil)
}

// expectEvent expects exactly one event to be published and keeps it.
func (c *coverageTest) expectEvent(t *testing.T, eventType eventproto.Event_Type) {
	t.Helper()
	c.domain.EXPECT().PublishMulti(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, messages []publisher.Message) map[string]error {
			require.Len(t, messages, 1)
			c.event = messages[0].(*eventproto.Event)
			assert.Equal(t, eventType, c.event.Type)
			assert.Equal(t, eventproto.Event_HOLDOUT_GROUP, c.event.EntityType)
			assert.Equal(t, "hg", c.event.EntityId)
			assert.Equal(t, "ns0", c.event.EnvironmentId)
			return nil
		},
	)
}

// expectStoredFailure expects the stored scheduled-transition failure of the
// group to be read once, and returns stored for it, or no row when stored is
// nil.
func (c *coverageTest) expectStoredFailure(stored *holdoutdomain.ScheduledTransitionFailure) {
	var rows []*holdoutdomain.ScheduledTransitionFailure
	if stored != nil {
		rows = append(rows, stored)
	}
	c.storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(rows, nil)
}

// neverStartedHoldout is a group that was stopped at its scheduled stop
// while it was still waiting.
func neverStartedHoldout(now int64) *holdoutdomain.HoldoutGroup {
	group := waitingHoldout(now)
	group.Status = featureproto.HoldoutGroup_STOPPED
	group.StartAt = now - 500
	group.StopAt = now - 100
	group.StoppedAt = now - 40
	return group
}

// missedStartRows are the rows the stop of a group that never started can
// leave: with and without a failed start.
func missedStartRows(group *holdoutdomain.HoldoutGroup) map[string]*holdoutdomain.ScheduledTransitionFailure {
	return map[string]*holdoutdomain.ScheduledTransitionFailure{
		"no start was tried": holdoutdomain.MarkScheduledStartMissed(nil, group.HoldoutGroup),
		"the start failed": holdoutdomain.MarkScheduledStartMissed(&holdoutdomain.ScheduledTransitionFailure{
			HoldoutGroupID: group.Id,
			EnvironmentID:  group.EnvironmentId,
			Transition:     holdoutdomain.ScheduledStart,
			Reason:         featureproto.HoldoutGroupScheduledTransitionFailure_SERVING_GROUP_EXISTS,
			ScheduledAt:    group.StartAt,
			FirstFailedAt:  group.StartAt + 10,
			LastFailedAt:   group.StopAt - 10,
			Count:          7,
		}, group.HoldoutGroup),
	}
}

func runningHoldout(now int64) *holdoutdomain.HoldoutGroup {
	group := waitingHoldout(now)
	group.Status = featureproto.HoldoutGroup_RUNNING
	group.StartAt = now - 100
	return group
}

func coverageEntry(featureID string, dismissal *featureproto.HoldoutGroupCoverageDismissal) *holdoutdomain.CoverageEntry {
	return &holdoutdomain.CoverageEntry{HoldoutGroupCoverageEntry: &featureproto.HoldoutGroupCoverageEntry{
		FeatureId:   featureID,
		FeatureName: featureID,
		Dismissal:   dismissal,
	}}
}

func storedDismissal(featureID, note string) *featureproto.HoldoutGroupCoverageDismissal {
	return &featureproto.HoldoutGroupCoverageDismissal{
		HoldoutGroupId: "hg",
		FeatureId:      featureID,
		EnvironmentId:  "ns0",
		Note:           note,
		DismissedBy:    "someone@example.com",
		DismissedAt:    1,
	}
}

func TestGetHoldoutGroupCoverageReport(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	request := func() *featureproto.GetHoldoutGroupCoverageReportRequest {
		return &featureproto.GetHoldoutGroupCoverageReportRequest{Id: "hg", EnvironmentId: "ns0"}
	}

	t.Run("unauthenticated", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		_, err := c.service.GetHoldoutGroupCoverageReport(context.Background(), request())
		assert.Equal(t, statusUnauthenticated.Err(), err)
	})

	t.Run("viewer reads the report of a serving group", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_VIEWER,
		)
		storage := holdoutmock.NewMockHoldoutStorage(controller)
		service.holdoutStorage = storage
		group := runningHoldout(now)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).DoAndReturn(
			func(
				_ context.Context,
				params v2hs.ListCoverageEntriesParams,
			) ([]*holdoutdomain.CoverageEntry, int, int64, error) {
				assert.Equal(t, "ns0", params.EnvironmentID)
				assert.Equal(t, "hg", params.GroupID)
				// A serving group is covered from its start up to now.
				assert.Equal(t, group.StartAt, params.CreatedFrom)
				assert.GreaterOrEqual(t, params.CreatedBefore, now)
				assert.Less(t, params.CreatedBefore, group.StopAt)
				assert.Nil(t, params.Dismissed)
				assert.Equal(t, maxPageSizePerRequest, params.PageSize)
				assert.Equal(t, "", params.Cursor)
				return []*holdoutdomain.CoverageEntry{
					coverageEntry("open", nil),
					coverageEntry("dismissed", storedDismissal("dismissed", "internal tool")),
					coverageEntry("elsewhere", nil),
				}, 3, 7, nil
			},
		)
		storage.EXPECT().ListActiveGroups(gomock.Any(), "ns0").Return([]holdoutdomain.GroupSnapshot{
			{ID: "hg", Name: "holdout", Status: featureproto.HoldoutGroup_RUNNING},
			{ID: "next", Name: "next holdout", Status: featureproto.HoldoutGroup_WAITING},
		}, nil)
		storage.EXPECT().ListCurrentFeatures(gomock.Any(), "ns0", []string{"next"}).Return(
			[]*holdoutdomain.HoldoutGroupFeature{{
				HoldoutGroupFeature: &featureproto.HoldoutGroupFeature{
					HoldoutGroupId: "next", FeatureId: "elsewhere", HoldoutVariationId: "var",
				},
			}}, nil,
		)

		resp, err := service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		assert.Equal(t, group.StartAt, resp.PeriodStartAt)
		assert.GreaterOrEqual(t, resp.PeriodEndAt, now)
		assert.Equal(t, "3", resp.Cursor)
		assert.Equal(t, int64(7), resp.TotalCount)
		require.Len(t, resp.Entries, 3)
		assert.Equal(t, "open", resp.Entries[0].FeatureId)
		assert.Nil(t, resp.Entries[0].Dismissal)
		assert.Empty(t, resp.Entries[0].OtherHoldoutGroupId)
		assert.Equal(t, "internal tool", resp.Entries[1].Dismissal.Note)
		assert.Equal(t, "next", resp.Entries[2].OtherHoldoutGroupId)
		assert.Equal(t, "next holdout", resp.Entries[2].OtherHoldoutGroupName)
	})

	t.Run("page, cursor and filter are passed to the storage", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(runningHoldout(now), nil)
		c.storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).DoAndReturn(
			func(
				_ context.Context,
				params v2hs.ListCoverageEntriesParams,
			) ([]*holdoutdomain.CoverageEntry, int, int64, error) {
				assert.Equal(t, 20, params.PageSize)
				assert.Equal(t, "40", params.Cursor)
				require.NotNil(t, params.Dismissed)
				assert.False(t, *params.Dismissed)
				// The page is empty, so the other groups are not read.
				return nil, 40, 40, nil
			},
		)
		req := request()
		req.PageSize = 20
		req.Cursor = "40"
		req.Dismissed = wrapperspb.Bool(false)
		resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), req)
		require.NoError(t, err)
		assert.Empty(t, resp.Entries)
		assert.Equal(t, "40", resp.Cursor)
		assert.Equal(t, int64(40), resp.TotalCount)
	})

	t.Run("the targets of other groups are not read when there is no other group", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(runningHoldout(now), nil)
		c.storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).Return(
			[]*holdoutdomain.CoverageEntry{coverageEntry("open", nil)}, 1, int64(1), nil,
		)
		c.storage.EXPECT().ListActiveGroups(gomock.Any(), "ns0").Return([]holdoutdomain.GroupSnapshot{
			{ID: "hg", Name: "holdout", Status: featureproto.HoldoutGroup_RUNNING},
		}, nil)
		resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		require.Len(t, resp.Entries, 1)
		assert.Empty(t, resp.Entries[0].OtherHoldoutGroupId)
	})

	t.Run("a group that has not started has an empty report and reads no flag", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		group := waitingHoldout(now)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		assert.Equal(t, group.StartAt, resp.PeriodStartAt)
		assert.Equal(t, group.StartAt, resp.PeriodEndAt)
		assert.Empty(t, resp.Entries)
		assert.Equal(t, "0", resp.Cursor)
		assert.Equal(t, int64(0), resp.TotalCount)
	})

	t.Run("the period of a stopped group ends where the group stopped", func(t *testing.T) {
		t.Parallel()
		patterns := []struct {
			desc     string
			group    func() *holdoutdomain.HoldoutGroup
			expected int64
		}{
			{
				desc: "scheduled stop",
				group: func() *holdoutdomain.HoldoutGroup {
					group := runningHoldout(now)
					group.Status = featureproto.HoldoutGroup_STOPPED
					group.StartAt = now - 500
					group.StopAt = now - 100
					group.StoppedAt = now - 40
					return group
				},
				expected: now - 100,
			},
			{
				desc: "manual stop",
				group: func() *holdoutdomain.HoldoutGroup {
					group := runningHoldout(now)
					group.Status = featureproto.HoldoutGroup_FORCE_STOPPED
					group.StartAt = now - 500
					group.StoppedAt = now - 200
					return group
				},
				expected: now - 200,
			},
			{
				desc: "stop time passed and the stop is not carried out yet",
				group: func() *holdoutdomain.HoldoutGroup {
					group := runningHoldout(now)
					group.Status = featureproto.HoldoutGroup_ANALYSIS
					group.StartAt = now - 500
					group.StopAt = now - 10
					return group
				},
				expected: now - 10,
			},
		}
		for _, p := range patterns {
			t.Run(p.desc, func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				group := p.group()
				c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
				// Only a group stopped at its scheduled stop can have missed
				// its start, and no row is stored for one that started.
				if group.Status == featureproto.HoldoutGroup_STOPPED {
					c.expectStoredFailure(nil)
				}
				c.storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).DoAndReturn(
					func(
						_ context.Context,
						params v2hs.ListCoverageEntriesParams,
					) ([]*holdoutdomain.CoverageEntry, int, int64, error) {
						assert.Equal(t, group.StartAt, params.CreatedFrom)
						assert.Equal(t, p.expected, params.CreatedBefore)
						return nil, 0, 0, nil
					},
				)
				resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
				require.NoError(t, err)
				assert.Equal(t, p.expected, resp.PeriodEndAt)
			})
		}
	})

	t.Run("a group that was stopped without having started has an empty report and reads no flag", func(t *testing.T) {
		t.Parallel()
		for desc, stored := range missedStartRows(neverStartedHoldout(now)) {
			t.Run(desc, func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				group := neverStartedHoldout(now)
				c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
				c.expectStoredFailure(stored)
				resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
				require.NoError(t, err)
				assert.Equal(t, group.StartAt, resp.PeriodStartAt)
				assert.Equal(t, group.StartAt, resp.PeriodEndAt)
				assert.Empty(t, resp.Entries)
				assert.Equal(t, "0", resp.Cursor)
				assert.Equal(t, int64(0), resp.TotalCount)
			})
		}
	})

	t.Run("a stored failure that is not a missed start leaves the period of a stopped group", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		group := neverStartedHoldout(now)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(group, nil)
		// The failure of the scheduled stop of a group that started.
		c.expectStoredFailure(&holdoutdomain.ScheduledTransitionFailure{
			HoldoutGroupID: group.Id,
			EnvironmentID:  group.EnvironmentId,
			Transition:     holdoutdomain.ScheduledStop,
			ScheduledAt:    group.StopAt,
			FirstFailedAt:  group.StopAt + 5,
			LastFailedAt:   group.StopAt + 5,
			Count:          1,
		})
		c.storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), nil)
		resp, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		assert.Equal(t, group.StartAt, resp.PeriodStartAt)
		assert.Equal(t, group.StopAt, resp.PeriodEndAt)
	})

	t.Run("a failed read of the stored failure fails the request", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(neverStartedHoldout(now), nil)
		c.storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
			nil, errors.New("storage is down"),
		)
		_, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("invalid requests are rejected before the storage is read", func(t *testing.T) {
		t.Parallel()
		patterns := []struct {
			desc     string
			change   func(*featureproto.GetHoldoutGroupCoverageReportRequest)
			expected codes.Code
		}{
			{
				desc:     "id is required",
				change:   func(r *featureproto.GetHoldoutGroupCoverageReportRequest) { r.Id = "" },
				expected: codes.InvalidArgument,
			},
			{
				desc: "page size above the maximum",
				change: func(r *featureproto.GetHoldoutGroupCoverageReportRequest) {
					r.PageSize = int64(maxPageSizePerRequest + 1)
				},
				expected: codes.InvalidArgument,
			},
			{
				desc:     "cursor is not a number",
				change:   func(r *featureproto.GetHoldoutGroupCoverageReportRequest) { r.Cursor = "next" },
				expected: codes.InvalidArgument,
			},
			{
				desc:     "cursor is negative",
				change:   func(r *featureproto.GetHoldoutGroupCoverageReportRequest) { r.Cursor = "-1" },
				expected: codes.InvalidArgument,
			},
		}
		for _, p := range patterns {
			t.Run(p.desc, func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				req := request()
				p.change(req)
				_, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), req)
				assert.Equal(t, p.expected, status.Code(err))
			})
		}
	})

	t.Run("group not found", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(nil, v2hs.ErrHoldoutGroupNotFound)
		_, err := c.service.GetHoldoutGroupCoverageReport(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.NotFound, status.Code(err))
	})
}

func TestDismissHoldoutGroupCoverageEntry(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	request := func() *featureproto.DismissHoldoutGroupCoverageEntryRequest {
		return &featureproto.DismissHoldoutGroupCoverageEntryRequest{
			Id: "hg", EnvironmentId: "ns0", FeatureId: "flag", Note: "  internal tool  ",
		}
	}

	t.Run("org member is denied", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_EDITOR,
		)
		_, err := service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, statusPermissionDenied.Err(), err)
	})

	t.Run("invalid requests are rejected before the transaction", func(t *testing.T) {
		t.Parallel()
		patterns := []struct {
			desc   string
			change func(*featureproto.DismissHoldoutGroupCoverageEntryRequest)
		}{
			{desc: "id is required", change: func(r *featureproto.DismissHoldoutGroupCoverageEntryRequest) { r.Id = "" }},
			{
				desc:   "feature id is required",
				change: func(r *featureproto.DismissHoldoutGroupCoverageEntryRequest) { r.FeatureId = "" },
			},
			{desc: "note is required", change: func(r *featureproto.DismissHoldoutGroupCoverageEntryRequest) { r.Note = " \n " }},
			{
				desc: "note is too long",
				change: func(r *featureproto.DismissHoldoutGroupCoverageEntryRequest) {
					r.Note = strings.Repeat("あ", holdoutdomain.MaxCoverageNoteLength+1)
				},
			},
		}
		for _, p := range patterns {
			t.Run(p.desc, func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				req := request()
				p.change(req)
				_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), req)
				assert.Equal(t, codes.InvalidArgument, status.Code(err))
			})
		}
	})

	t.Run("an open entry is dismissed", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		group := runningHoldout(now)
		c.expectLockedGroup(group)
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, params v2hs.GetCoverageEntryParams) (*holdoutdomain.CoverageEntry, error) {
				assert.Equal(t, "ns0", params.EnvironmentID)
				assert.Equal(t, "hg", params.GroupID)
				assert.Equal(t, "flag", params.FeatureID)
				assert.Equal(t, group.StartAt, params.CreatedFrom)
				assert.GreaterOrEqual(t, params.CreatedBefore, now)
				return coverageEntry("flag", nil), nil
			},
		)
		var stored *featureproto.HoldoutGroupCoverageDismissal
		c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, dismissal *holdoutdomain.CoverageDismissal) error {
				stored = dismissal.HoldoutGroupCoverageDismissal
				return nil
			},
		)
		c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED)

		resp, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		require.NotNil(t, stored)
		assert.Equal(t, "hg", stored.HoldoutGroupId)
		assert.Equal(t, "ns0", stored.EnvironmentId)
		assert.Equal(t, "flag", stored.FeatureId)
		assert.Equal(t, "internal tool", stored.Note)
		assert.Equal(t, "email", stored.DismissedBy)
		assert.GreaterOrEqual(t, stored.DismissedAt, now)
		assert.Equal(t, stored, resp.Dismissal)

		payload := &eventproto.HoldoutGroupCoverageEntryDismissedEvent{}
		require.NoError(t, c.event.Data.UnmarshalTo(payload))
		assert.Equal(t, "hg", payload.Id)
		assert.Equal(t, "flag", payload.FeatureId)
		assert.Equal(t, "internal tool", payload.Note)
		var current featureproto.HoldoutGroupCoverageDismissal
		require.NoError(t, protojson.Unmarshal([]byte(c.event.EntityData), &current))
		assert.Equal(t, "internal tool", current.Note)
		assert.Empty(t, c.event.PreviousEntityData)
	})

	t.Run("the dismissal carries the stored id of the group", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		expectTx(c.service)
		c.storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
		c.storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "HG", "ns0").Return(runningHoldout(now), nil)
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, params v2hs.GetCoverageEntryParams) (*holdoutdomain.CoverageEntry, error) {
				assert.Equal(t, "hg", params.GroupID)
				return coverageEntry("flag", nil), nil
			},
		)
		c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, dismissal *holdoutdomain.CoverageDismissal) error {
				assert.Equal(t, "hg", dismissal.HoldoutGroupId)
				return nil
			},
		)
		c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED)

		req := request()
		req.Id = "HG"
		resp, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), req)
		require.NoError(t, err)
		assert.Equal(t, "hg", resp.Dismissal.HoldoutGroupId)
		var current featureproto.HoldoutGroupCoverageDismissal
		require.NoError(t, protojson.Unmarshal([]byte(c.event.EntityData), &current))
		assert.Equal(t, "hg", current.HoldoutGroupId)
		assert.Equal(t, "hg", c.event.EntityId)
	})

	t.Run("a second dismissal replaces the note", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(
			coverageEntry("flag", storedDismissal("flag", "first note")), nil,
		)
		c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).Return(nil)
		c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED)

		resp, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		require.NoError(t, err)
		assert.Equal(t, "internal tool", resp.Dismissal.Note)
		var previous featureproto.HoldoutGroupCoverageDismissal
		require.NoError(t, protojson.Unmarshal([]byte(c.event.PreviousEntityData), &previous))
		assert.Equal(t, "first note", previous.Note)
		assert.Equal(t, "someone@example.com", previous.DismissedBy)
	})

	t.Run("allowed at every status of a group that is not archived", func(t *testing.T) {
		t.Parallel()
		for _, groupStatus := range []featureproto.HoldoutGroup_Status{
			featureproto.HoldoutGroup_RUNNING,
			featureproto.HoldoutGroup_ANALYSIS,
			featureproto.HoldoutGroup_STOPPED,
			featureproto.HoldoutGroup_FORCE_STOPPED,
		} {
			t.Run(groupStatus.String(), func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				group := runningHoldout(now)
				group.Status = groupStatus
				group.StoppedAt = now - 10
				c.expectLockedGroup(group)
				if groupStatus == featureproto.HoldoutGroup_STOPPED {
					c.expectStoredFailure(nil)
				}
				c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(coverageEntry("flag", nil), nil)
				c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).Return(nil)
				c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED)
				_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
				require.NoError(t, err)
			})
		}
	})

	t.Run("a flag that is not an entry of the report is not found", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(nil, v2hs.ErrCoverageEntryNotFound)
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("a group that has not started has no entry to dismiss", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(waitingHoldout(now))
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("a group that was stopped without having started has no entry to dismiss", func(t *testing.T) {
		t.Parallel()
		for desc, stored := range missedStartRows(neverStartedHoldout(now)) {
			t.Run(desc, func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				c.expectLockedGroup(neverStartedHoldout(now))
				c.expectStoredFailure(stored)
				_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
				assert.Equal(t, codes.NotFound, status.Code(err))
			})
		}
	})

	t.Run("a failed read of the stored failure fails the request", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(neverStartedHoldout(now))
		c.storage.EXPECT().ListScheduledTransitionFailures(gomock.Any(), "ns0", []string{"hg"}).Return(
			nil, errors.New("storage is down"),
		)
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.Unknown, status.Code(err))
	})

	t.Run("noncanonical feature id is rejected", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		// A case-insensitive collation matches the flag under another spelling.
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(coverageEntry("flag", nil), nil)
		req := request()
		req.FeatureId = "FLAG"
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("archived group is rejected", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		group := runningHoldout(now)
		group.Status = featureproto.HoldoutGroup_STOPPED
		group.Archived = true
		c.expectLockedGroup(group)
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("group not found", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		expectTx(c.service)
		c.storage.EXPECT().LockEnvironment(gomock.Any(), "ns0").Return(nil)
		c.storage.EXPECT().GetHoldoutGroupForUpdate(gomock.Any(), "hg", "ns0").Return(nil, v2hs.ErrHoldoutGroupNotFound)
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("a failed publish is an internal error", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(coverageEntry("flag", nil), nil)
		c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).Return(nil)
		c.domain.EXPECT().PublishMulti(gomock.Any(), gomock.Any()).Return(map[string]error{"id": assert.AnError})
		_, err := c.service.DismissHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, statusInternal.Err(), err)
	})
}

func TestRestoreHoldoutGroupCoverageEntry(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	request := func() *featureproto.RestoreHoldoutGroupCoverageEntryRequest {
		return &featureproto.RestoreHoldoutGroupCoverageEntryRequest{Id: "hg", EnvironmentId: "ns0", FeatureId: "flag"}
	}
	dismissal := func() *holdoutdomain.CoverageDismissal {
		return &holdoutdomain.CoverageDismissal{HoldoutGroupCoverageDismissal: storedDismissal("flag", "internal tool")}
	}

	t.Run("org member is denied", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		service := createFeatureServiceWithGetAccountByEnvironmentMock(
			controller,
			accountproto.AccountV2_Role_Organization_MEMBER,
			accountproto.AccountV2_Role_Environment_EDITOR,
		)
		_, err := service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, statusPermissionDenied.Err(), err)
	})

	t.Run("feature id is required", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		req := request()
		req.FeatureId = ""
		_, err := c.service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("a dismissal is deleted", func(t *testing.T) {
		t.Parallel()
		for _, groupStatus := range []featureproto.HoldoutGroup_Status{
			featureproto.HoldoutGroup_RUNNING,
			featureproto.HoldoutGroup_ANALYSIS,
			featureproto.HoldoutGroup_STOPPED,
			featureproto.HoldoutGroup_FORCE_STOPPED,
		} {
			t.Run(groupStatus.String(), func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				group := runningHoldout(now)
				group.Status = groupStatus
				c.expectLockedGroup(group)
				c.storage.EXPECT().GetCoverageDismissal(gomock.Any(), "ns0", "hg", "flag").Return(dismissal(), nil)
				c.storage.EXPECT().DeleteCoverageDismissals(gomock.Any(), "ns0", "hg", []string{"flag"}).Return(nil)
				c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED)

				_, err := c.service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
				require.NoError(t, err)
				payload := &eventproto.HoldoutGroupCoverageEntryRestoredEvent{}
				require.NoError(t, c.event.Data.UnmarshalTo(payload))
				assert.Equal(t, "hg", payload.Id)
				assert.Equal(t, "flag", payload.FeatureId)
				assert.Empty(t, c.event.EntityData)
				var previous featureproto.HoldoutGroupCoverageDismissal
				require.NoError(t, protojson.Unmarshal([]byte(c.event.PreviousEntityData), &previous))
				assert.Equal(t, "internal tool", previous.Note)
			})
		}
	})

	t.Run("a flag that is not dismissed is not found", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		c.storage.EXPECT().GetCoverageDismissal(gomock.Any(), "ns0", "hg", "flag").
			Return(nil, v2hs.ErrCoverageDismissalNotFound)
		_, err := c.service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("noncanonical feature id is rejected", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		c.expectLockedGroup(runningHoldout(now))
		c.storage.EXPECT().GetCoverageDismissal(gomock.Any(), "ns0", "hg", "FLAG").Return(dismissal(), nil)
		req := request()
		req.FeatureId = "FLAG"
		_, err := c.service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("archived group is rejected", func(t *testing.T) {
		t.Parallel()
		c := newCoverageTest(t)
		group := runningHoldout(now)
		group.Status = featureproto.HoldoutGroup_STOPPED
		group.Archived = true
		c.expectLockedGroup(group)
		_, err := c.service.RestoreHoldoutGroupCoverageEntry(createContextWithTokenRoleUnassigned(), request())
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})
}

// The coverage report is read from the flag and holdout tables when it is
// asked for, and a dismissal is a row of its own. Neither creates or reads an
// internal experiment, writes the group row, rewrites the serving snapshot
// or publishes anything but the audit log event, for a group with goals and
// for a group without: the collaborators of coverageTest have no expectation
// beyond the calls listed here, so any other call fails the test.
func TestHoldoutCoverageTouchesNeitherExperimentsNorServing(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	groups := map[string]func() *holdoutdomain.HoldoutGroup{
		"without goals": func() *holdoutdomain.HoldoutGroup {
			return runningHoldout(now)
		},
		"with goals": func() *holdoutdomain.HoldoutGroup {
			group := runningHoldout(now)
			group.GoalIds = []string{"goal-1"}
			group.ExperimentId = "experiment"
			return group
		},
		"with goals in analysis": func() *holdoutdomain.HoldoutGroup {
			group := runningHoldout(now)
			group.Status = featureproto.HoldoutGroup_ANALYSIS
			group.GoalIds = []string{"goal-1"}
			group.ExperimentId = "experiment"
			group.AnalysisExperimentId = "analysis-experiment"
			group.AnalysisStartedAt = now - 50
			return group
		},
	}
	for desc, newGroup := range groups {
		t.Run(desc, func(t *testing.T) {
			t.Parallel()

			t.Run("read", func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				c.storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "ns0").Return(newGroup(), nil)
				c.storage.EXPECT().ListCoverageEntries(gomock.Any(), gomock.Any()).Return(
					[]*holdoutdomain.CoverageEntry{coverageEntry("flag", nil)}, 1, int64(1), nil,
				)
				c.storage.EXPECT().ListActiveGroups(gomock.Any(), "ns0").Return(nil, nil)
				_, err := c.service.GetHoldoutGroupCoverageReport(
					createContextWithTokenRoleUnassigned(),
					&featureproto.GetHoldoutGroupCoverageReportRequest{Id: "hg", EnvironmentId: "ns0"},
				)
				require.NoError(t, err)
			})

			t.Run("dismiss", func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				c.expectLockedGroup(newGroup())
				c.storage.EXPECT().GetCoverageEntry(gomock.Any(), gomock.Any()).Return(coverageEntry("flag", nil), nil)
				c.storage.EXPECT().UpsertCoverageDismissal(gomock.Any(), gomock.Any()).Return(nil)
				c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED)
				_, err := c.service.DismissHoldoutGroupCoverageEntry(
					createContextWithTokenRoleUnassigned(),
					&featureproto.DismissHoldoutGroupCoverageEntryRequest{
						Id: "hg", EnvironmentId: "ns0", FeatureId: "flag", Note: "internal tool",
					},
				)
				require.NoError(t, err)
			})

			t.Run("restore", func(t *testing.T) {
				t.Parallel()
				c := newCoverageTest(t)
				c.expectLockedGroup(newGroup())
				c.storage.EXPECT().GetCoverageDismissal(gomock.Any(), "ns0", "hg", "flag").Return(
					&holdoutdomain.CoverageDismissal{
						HoldoutGroupCoverageDismissal: storedDismissal("flag", "internal tool"),
					}, nil,
				)
				c.storage.EXPECT().DeleteCoverageDismissals(gomock.Any(), "ns0", "hg", []string{"flag"}).Return(nil)
				c.expectEvent(t, eventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED)
				_, err := c.service.RestoreHoldoutGroupCoverageEntry(
					createContextWithTokenRoleUnassigned(),
					&featureproto.RestoreHoldoutGroupCoverageEntryRequest{
						Id: "hg", EnvironmentId: "ns0", FeatureId: "flag",
					},
				)
				require.NoError(t, err)
			})
		})
	}
}
